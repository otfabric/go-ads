// SPDX-License-Identifier: MIT

package client

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/otfabric/go-ads/adscodec"
)

// Types is the type table of one device, read over one connection. It does not
// change, and any number of goroutines may use it.
type Types struct {
	table   *adscodec.Types
	d       Device
	version uint8 // of the symbol table
}

// codec returns the table; a nil *Types has none.
func (t *Types) codec() *adscodec.Types {
	if t == nil {
		return nil
	}
	return t.table
}

// List returns a copy of the entries, in the order of the device.
func (t *Types) List() []adscodec.DataType { return clone(t.codec().List()) }

// Lookup returns a copy of the entry of a type; see [adscodec.Types.Lookup].
func (t *Types) Lookup(name string) (adscodec.DataType, bool) {
	e, ok := t.codec().Lookup(name)
	return clone([]adscodec.DataType{e})[0], ok
}

// SizeOf returns the size of a type in bytes.
func (t *Types) SizeOf(typ string) (int, error) { return t.codec().SizeOf(typ) }

// EnumName returns the name of a value of an enumeration; see
// [adscodec.Types.EnumName].
func (t *Types) EnumName(typ string, v any) (string, bool) { return t.codec().EnumName(typ, v) }

// Decode converts bytes that were read, for example a [Sample]; see
// [adscodec.Types.Decode].
func (t *Types) Decode(typ string, b []byte) (any, error) { return t.codec().Decode(typ, b) }

// Encode converts a value to bytes, and sends nothing; see
// [adscodec.Types.Encode]. [Device.WriteTyped] also checks that the table is
// still that of the device.
func (t *Types) Encode(typ string, v any) ([]byte, error) { return t.codec().Encode(typ, v) }

// clone copies entries with all they hold, so that nobody can change the table.
func clone(list []adscodec.DataType) []adscodec.DataType {
	list = slices.Clone(list)
	for i := range list {
		e := &list[i]
		e.Dimensions, e.Members, e.Enum = slices.Clone(e.Dimensions), clone(e.Members), slices.Clone(e.Enum)
	}
	return list
}

// Types reads the type table of the device, which [Handle.ReadTyped] and
// [Handle.WriteTyped] need. It can be large: the answer has to fit one frame,
// see [Limits].
//
// The table describes the PLC program that runs now. After an online change or
// a download, read it again: a structure may have the same name and size and
// other members. The application has to know when that happens, because the
// device may not tell: see [Types.Check]. Types runs that check on the table it
// read, and fails with [ErrStaleTypes] when the symbol version changed
// meanwhile.
func (d *Device) Types(ctx context.Context) (*Types, error) {
	version, err := d.symbolVersion(ctx)
	if err != nil {
		return nil, err
	}
	table, err := d.typeTable(ctx)
	if err != nil {
		return nil, err
	}
	t := &Types{table, *d, version}
	if err := t.Check(ctx); err != nil {
		return nil, err
	}
	return t, nil
}

func (d *Device) symbolVersion(ctx context.Context) (uint8, error) {
	b, err := d.Read(ctx, adscodec.GroupSymbolVersion, 0, 1)
	if err != nil {
		return 0, err
	}
	if len(b) != 1 {
		return 0, d.invalid("read symbol version", fmt.Errorf("%w: %d bytes, want 1", adscodec.ErrMalformed, len(b)))
	}
	return b[0], nil
}

// Check asks the device for its symbol version, and returns [ErrStaleTypes]
// when it is not the one the table was read with. It sends one request.
//
// An error means that the table is outdated. No error does not mean that it is
// current: according to Beckhoff, an online change of a PLC program does not
// change the symbol version. The version is also one byte, so 256 changes look
// like none.
func (t *Types) Check(ctx context.Context) error {
	if t.codec() == nil {
		return fmt.Errorf("%w: no table", ErrStaleTypes)
	}
	version, err := t.d.symbolVersion(ctx)
	if err != nil {
		return err
	}
	if version != t.version {
		return fmt.Errorf("types of %s: %w: symbol version %d, now %d", t.d.addr, ErrStaleTypes, t.version, version)
	}
	return nil
}

func (d *Device) typeTable(ctx context.Context) (*adscodec.Types, error) {
	info, err := d.uploadInfo(ctx)
	if err != nil {
		return nil, err
	}
	l := d.c.cfg.limits
	if uint64(info.Types) > uint64(l.Types) || uint64(info.TypeBytes) > uint64(l.FrameData) {
		return nil, fmt.Errorf("read types %s: %w: the device has %d types in %d bytes", d.addr, ErrLimit, info.Types, info.TypeBytes)
	}
	var list []adscodec.DataType
	if info.Types > 0 {
		b, err := d.Read(ctx, adscodec.GroupTypeUpload, 0, int(info.TypeBytes))
		if err != nil {
			return nil, err
		}
		if list, err = adscodec.ParseDataTypes(b, info.Types); err != nil {
			return nil, d.invalid("read types", err)
		}
	}
	types, err := adscodec.NewTypes(list, adscodec.TypeLimits{Depth: l.TypeDepth, Values: l.TypeValues, Bytes: l.FrameData})
	if errors.Is(err, adscodec.ErrTypeLimit) {
		return nil, fmt.Errorf("read types %s: %w", d.addr, limit(err))
	}
	if err != nil {
		return nil, d.invalid("read types", err)
	}
	return types, nil
}

// ReadTyped reads the symbol and converts it with [adscodec.Types.Decode]:
// structures, arrays and enumerations too.
//
// types has to come from the same device and client, [ErrStaleTypes]
// otherwise. ReadTyped does not run [Types.Check]. After a change of the
// program, a value can end up under the name of another member.
func (h *Handle) ReadTyped(ctx context.Context, types *Types) (any, error) {
	if err := h.typed(types); err != nil {
		return nil, err
	}
	b, err := h.Read(ctx)
	if err != nil {
		return nil, err
	}
	v, err := types.Decode(h.symbol.Type, b)
	if err != nil {
		return nil, fmt.Errorf("symbol %q: %w", h.symbol.Name, limit(err))
	}
	return v, nil
}

// WriteTyped converts v with [adscodec.Types.Encode] and writes the whole
// symbol with one request. An error of the conversion comes with [ErrNotSent].
//
// Before it writes, it runs [Types.Check], and writes nothing when that fails:
// the error matches [ErrNotSent] and the cause, such as [ErrStaleTypes]. That
// check does not notice an online change. The device may then refuse the handle
// with [adscodec.CodeSymbolVersionInvalid], but a structure that kept its size
// can also be written with its old layout. So read the table again after every
// online change, before you write.
//
// Reading a structure, changing a member and writing it back also writes the
// other members, with values the PLC may have changed in between. To change
// one member, open that: "Main.motor.speed".
func (h *Handle) WriteTyped(ctx context.Context, types *Types, v any) error {
	if err := h.typed(types); err != nil {
		return err
	}
	b, err := types.Encode(h.symbol.Type, v)
	if err != nil {
		return fmt.Errorf("symbol %q: %w: %w", h.symbol.Name, ErrNotSent, limit(err))
	}
	if err := types.Check(ctx); err != nil {
		return &notWritten{h.symbol.Name, "check the types", err}
	}
	return h.Write(ctx, b)
}

// limit adds ErrLimit to an error about a limit of the codec.
func limit(err error) error {
	if errors.Is(err, adscodec.ErrTypeLimit) {
		return fmt.Errorf("%w: %w", ErrLimit, err)
	}
	return err
}

// typed checks that types describes the symbol.
func (h *Handle) typed(types *Types) error {
	if types.codec() == nil || types.d != *h.d {
		return fmt.Errorf("symbol %q: %w: %w: the table is not from this connection to %s", h.symbol.Name, ErrNotSent, ErrStaleTypes, h.d.addr)
	}
	n, err := types.table.SizeOf(h.symbol.Type)
	if err != nil {
		return fmt.Errorf("symbol %q: %w: %w", h.symbol.Name, ErrNotSent, err)
	}
	if uint64(n) != uint64(h.symbol.Size) {
		return fmt.Errorf("symbol %q: %w: %w: it has %d bytes, its type %s has %d", h.symbol.Name, ErrNotSent, adscodec.ErrUnsupportedType, h.symbol.Size, h.symbol.Type, n)
	}
	return nil
}

// ReadTyped reads a symbol once; see [Handle.ReadTyped].
func (d *Device) ReadTyped(ctx context.Context, types *Types, name string) (any, error) {
	h, err := d.Open(ctx, name)
	if err != nil {
		return nil, err
	}
	defer h.release(ctx)
	return h.ReadTyped(ctx, types)
}

// WriteTyped writes a symbol once; see [Handle.WriteTyped]. When the symbol
// cannot be opened, the error matches [ErrNotSent] and the cause.
func (d *Device) WriteTyped(ctx context.Context, types *Types, name string, v any) error {
	h, err := d.Open(ctx, name)
	if err != nil {
		return &notWritten{name, "open the symbol", err}
	}
	defer h.release(ctx)
	return h.WriteTyped(ctx, types, v)
}
