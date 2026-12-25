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
	table    *adscodec.Types
	d        Device
	revision Revision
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

// Types reads the type table of the device, which [Device.OpenTyped] needs. It
// can be large: the answer has to fit one frame, see [Limits].
//
// The table describes the PLC program that runs now. After an online change or
// a download, read it again: a structure may have the same name and size and
// other members. [Types.Check] tells whether that is needed. Types runs that
// check on the table it read, and fails with [ErrStaleTypes] when the program
// changed meanwhile.
func (d *Device) Types(ctx context.Context) (*Types, error) {
	revision, err := d.Revision(ctx)
	if err != nil {
		return nil, stale(err)
	}
	table, err := d.typeTable(ctx)
	if err != nil {
		return nil, err
	}
	t := &Types{table, *d, revision}
	if err := t.Check(ctx); err != nil {
		return nil, err
	}
	return t, nil
}

// Revision returns the state of the program that the table was read from.
// Without [Revision.HasOnlineChanges], [Types.Check] does not notice an online
// change.
func (t *Types) Revision() Revision {
	if t == nil {
		return Revision{}
	}
	return t.revision
}

// Check asks the device for its [Revision], and returns [ErrStaleTypes] when it
// is not the one the table was read with.
//
// An error means that the table is outdated, or that the revision is not known.
// No error means that no change was seen: one during the check or after it can go
// unnoticed, see [Device.Revision]. A device without
// [Revision.HasOnlineChanges] does not tell about online changes.
func (t *Types) Check(ctx context.Context) error {
	if t.codec() == nil {
		return fmt.Errorf("%w: no table", ErrStaleTypes)
	}
	now, err := t.d.Revision(ctx)
	if err != nil {
		return stale(err)
	}
	if now != t.revision {
		return fmt.Errorf("types of %s: %w: %v, now %v", t.d.addr, ErrStaleTypes, t.revision, now)
	}
	return nil
}

// stale adds ErrStaleTypes to an error about a program that changed.
func stale(err error) error {
	if errors.Is(err, ErrProgramChanged) {
		return fmt.Errorf("%w: %w", ErrStaleTypes, err)
	}
	return err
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

// limit adds ErrLimit to an error about a limit of the codec.
func limit(err error) error {
	if errors.Is(err, adscodec.ErrTypeLimit) {
		return fmt.Errorf("%w: %w", ErrLimit, err)
	}
	return err
}

// from checks that the table was read over the connection to d.
func (t *Types) from(d *Device, symbol string) error {
	if t.codec() == nil || t.d != *d {
		return fmt.Errorf("symbol %q: %w: %w: the table is not from this connection to %s", symbol, ErrNotSent, ErrStaleTypes, d.addr)
	}
	return nil
}

// typed checks that types, which is from the same connection, describes the
// symbol.
func (h *Handle) typed(types *Types) error {
	n, err := types.table.SizeOf(h.symbol.Type)
	if err != nil {
		return fmt.Errorf("symbol %q: %w: %w", h.symbol.Name, ErrNotSent, err)
	}
	if uint64(n) != uint64(h.symbol.Size) {
		return fmt.Errorf("symbol %q: %w: %w: it has %d bytes, its type %s has %d", h.symbol.Name, ErrNotSent, adscodec.ErrUnsupportedType, h.symbol.Size, h.symbol.Type, n)
	}
	return nil
}

// ReadTyped reads a symbol once and converts it: structures, arrays and
// enumerations too. It checks the revision as [Types.Check] does, before it opens
// the symbol and after it has read it, and returns no value when the program
// changed. For repeated access [Device.OpenTyped] is faster.
func (d *Device) ReadTyped(ctx context.Context, types *Types, name string) (any, error) {
	t, err := d.openTyped(ctx, types, name)
	if err != nil {
		return nil, err
	}
	defer t.h.release(ctx)
	v, err := t.Read(ctx)
	if err != nil {
		return nil, err
	}
	if err := t.Check(ctx); err != nil {
		return nil, fmt.Errorf("symbol %q: after it was read: %w", name, err)
	}
	return v, nil
}

// WriteTyped writes a symbol once. It opens it as [Device.OpenTyped] does and
// writes it as [TypedHandle.Write] does: the check before the write is also the one
// after opening. When the symbol cannot be opened, the error matches [ErrNotSent]
// and the cause.
func (d *Device) WriteTyped(ctx context.Context, types *Types, name string, v any) error {
	t, err := d.openTyped(ctx, types, name)
	if err != nil {
		return &notWritten{name, "open the symbol", err}
	}
	defer t.h.release(ctx)
	return t.Write(ctx, v)
}
