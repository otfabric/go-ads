// SPDX-License-Identifier: MIT

package client

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/otfabric/go-ads/adscodec"
)

// Types is the type table of one device, read over one connection, and the
// [Revision] of the PLC program it is from. [Device.Types] reads the whole table,
// and [Device.ElementaryTypes] does without it. Any number of goroutines may use
// it.
//
// The entries never change. When anything of the client finds that the program
// changed, every table of the device that was read before is stale: see
// [Types.Check].
type Types struct {
	table    *adscodec.Types
	d        Device
	revision Revision
	program  *programState
	state    uint64 // of the program when the table was read
}

func newTypes(table *adscodec.Types, d *Device, r Revision, state uint64) *Types {
	return &Types{table, *d, r, d.program(), state}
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

// Method returns a copy of the description of a method that this package can
// call: it runs the checks of [Device.OpenMethod] that need no request, and fails
// with the same errors. typ is the type of the function block.
func (t *Types) Method(typ, name string) (adscodec.Method, error) {
	c, err := t.method(typ, name)
	if err != nil {
		return adscodec.Method{}, err
	}
	return cloneMethods([]adscodec.Method{c.Method()})[0], nil
}

func (t *Types) method(typ, name string) (*adscodec.MethodCodec, error) {
	m, err := t.codec().Method(typ, name)
	if err != nil {
		return nil, err
	}
	c, err := t.codec().MethodCodec(m)
	return c, limit(err)
}

// Decode converts bytes that were read; see [adscodec.Types.Decode]. For those of a
// symbol, such as a [Sample], use [TypedHandle.Decode]: it knows the encoding of a
// STRING. Decode does not check whether the table is stale.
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
		e.Methods, e.Attributes = cloneMethods(e.Methods), slices.Clone(e.Attributes)
	}
	return list
}

func cloneMethods(list []adscodec.Method) []adscodec.Method {
	list = slices.Clone(list)
	for i := range list {
		list[i].Parameters = slices.Clone(list[i].Parameters)
		for j := range list[i].Parameters {
			p := &list[i].Parameters[j]
			p.Attributes = slices.Clone(p.Attributes)
		}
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
	revision, state, err := d.observe(ctx)
	if err != nil {
		return nil, stale(err)
	}
	table, err := d.typeTable(ctx)
	if err != nil {
		return nil, stale(err)
	}
	t := newTypes(table, d, revision, state)
	if err := t.Check(ctx); err != nil {
		return nil, err
	}
	return t, nil
}

// ElementaryTypes returns a table with the elementary types and strings only,
// for [Device.OpenTyped]. It reads the revision of the program and no type table,
// so it is fast. [Types.List] is empty then.
func (d *Device) ElementaryTypes(ctx context.Context) (*Types, error) {
	revision, state, err := d.observe(ctx)
	if err != nil {
		return nil, stale(err)
	}
	table, err := adscodec.NewTypes(nil, d.typeLimits())
	if err != nil {
		return nil, err
	}
	return newTypes(table, d, revision, state), nil
}

func (d *Device) typeLimits() adscodec.TypeLimits {
	l := d.c.cfg.limits
	return adscodec.TypeLimits{Depth: l.TypeDepth, Values: l.TypeValues, Bytes: l.FrameData}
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
// Once a Check or anything else found that the program changed, the table is stale
// for good: Check and every [TypedHandle] with it fail with [ErrStaleTypes] and
// [ErrNotSent], and it opens no symbol, also when the revision becomes the old one
// again. Read the types again. It does not matter with which table of the device
// and the client the change was found. What a [Handle] finds does not count.
//
// Any other error means that the revision is not known now, and leaves the table
// as it is. No error means that no change was seen: one during the check or after
// it can go unnoticed, see [Device.Revision]. A device without
// [Revision.HasOnlineChanges] does not tell about online changes.
func (t *Types) Check(ctx context.Context) error {
	if t.codec() == nil {
		return fmt.Errorf("%w: no table", ErrStaleTypes)
	}
	if err := t.usable(); err != nil {
		return err
	}
	now, state, err := t.d.observe(ctx)
	if err == nil && (now != t.revision || state != t.state) {
		err = fmt.Errorf("types of %s: %w: %v, now %v", t.d.addr, ErrStaleTypes, t.revision, now)
	}
	if err != nil {
		return t.seen(err)
	}
	return t.usable() // another goroutine may have found a change meanwhile
}

func (t *Types) usable() error {
	if t.program.now() != t.state {
		return fmt.Errorf("types of %s: %w: %w: the program changed after they were read", t.d.addr, ErrNotSent, ErrStaleTypes)
	}
	return nil
}

// seen is called with every error of the device while the table is used. It
// remembers when err says that the program changed.
func (t *Types) seen(err error) error {
	if err = stale(err); errors.Is(err, ErrStaleTypes) {
		t.program.changed(t.state)
	}
	return err
}

// stale adds ErrStaleTypes to an error that says that the program changed: the
// symbol version did, or the device answered with CodeSymbolVersionInvalid.
func stale(err error) error {
	if (errors.Is(err, adscodec.CodeSymbolVersionInvalid) || errors.Is(err, ErrProgramChanged)) && !errors.Is(err, ErrStaleTypes) {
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
	types, err := adscodec.NewTypes(list, d.typeLimits())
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

// describes checks that the table has the type of the symbol, with its size.
func (t *Types) describes(s adscodec.Symbol) error {
	n, err := t.table.SizeOf(s.Type)
	if err != nil {
		return fmt.Errorf("symbol %q: %w: %w", s.Name, ErrNotSent, err)
	}
	if uint64(n) != uint64(s.Size) {
		return fmt.Errorf("symbol %q: %w: %w: it has %d bytes, its type %s has %d", s.Name, ErrNotSent, adscodec.ErrUnsupportedType, s.Size, s.Type, n)
	}
	return nil
}

// declared adds what the declarations around a symbol say.
func (t *Types) declared(ctx context.Context, s adscodec.Symbol, name string) (adscodec.Symbol, error) {
	return t.table.Declaration(s, name, func(name string) (adscodec.Symbol, bool, error) {
		outer, err := t.d.Symbol(ctx, name)
		if errors.Is(err, adscodec.CodeSymbolNotFound) {
			return outer, false, nil // such as the name of a program
		}
		return outer, err == nil, err
	})
}

// ReadTyped reads a symbol once and converts it. It opens it as
// [Device.OpenTyped] does and reads it as [TypedHandle.Read] does: the check
// after the read is also the one after opening.
func (d *Device) ReadTyped(ctx context.Context, types *Types, name string) (any, error) {
	t, err := d.openTyped(ctx, types, name)
	if err != nil {
		return nil, err
	}
	defer t.release(ctx)
	return t.Read(ctx)
}

// WriteTyped writes a symbol once. It opens it as [Device.OpenTyped] does and
// writes it as [TypedHandle.Write] does: the check before the write is also the
// one after opening. When the symbol cannot be opened, the error matches
// [ErrNotSent] and the cause.
func (d *Device) WriteTyped(ctx context.Context, types *Types, name string, v any) error {
	t, err := d.openTyped(ctx, types, name)
	if err != nil {
		return &notDone{writes(name), "open the symbol", err}
	}
	defer t.release(ctx)
	return t.Write(ctx, v)
}

// ReadValue reads a symbol of an elementary type or a string once. It is
// [Device.ReadTyped] with [Device.ElementaryTypes]. For repeated access
// [Device.OpenTyped] is faster.
//
// Without the type table, the encoding of a STRING in a structure is not known when
// the device tells it only with the structure. So text that is not ASCII is an
// error there: [adscodec.ErrUnsupportedType].
func (d *Device) ReadValue(ctx context.Context, name string) (any, error) {
	t, err := d.openElementary(ctx, name)
	if err != nil {
		return nil, err
	}
	defer t.release(ctx)
	return t.Read(ctx)
}

// WriteValue writes a symbol of an elementary type or a string once. It is
// [Device.WriteTyped] with [Device.ElementaryTypes].
//
// Without the type table, it cannot see when only the structure around a member
// says that the member is an address. Use [Device.WriteTyped] for a member that
// could be one. For text see [Device.ReadValue].
func (d *Device) WriteValue(ctx context.Context, name string, v any) error {
	t, err := d.openElementary(ctx, name)
	if err != nil {
		return &notDone{writes(name), "open the symbol", err}
	}
	defer t.release(ctx)
	return t.Write(ctx, v)
}

// openElementary is openTyped with a revision that was just read.
func (d *Device) openElementary(ctx context.Context, name string) (*TypedHandle, error) {
	types, err := d.ElementaryTypes(ctx)
	if err != nil {
		return nil, fmt.Errorf("symbol %q: before it is opened: %w", name, err)
	}
	return d.bind(ctx, types, name)
}
