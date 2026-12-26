// SPDX-License-Identifier: MIT

package client

import (
	"context"
	"fmt"

	"github.com/otfabric/go-ads/adscodec"
)

// TypedHandle is an open symbol together with the type table that describes it,
// both from one [Revision] of the PLC program as far as the device tells.
// [Device.OpenTyped] makes one. [Handle] is the one for bytes, without checks.
//
// When an operation finds that the program changed, its [Types] are stale, and
// every TypedHandle with them is of no use any more: Read and Write fail with
// [ErrStaleTypes] from then on. Nothing reads the types again, opens the symbol
// again or repeats a write. Close it, read the types again, and open the symbol
// with them.
//
// It does not make a check and a write one step: see [TypedHandle.Write]. Any
// number of goroutines may use a TypedHandle.
type TypedHandle struct {
	h     *Handle
	types *Types
	// declared is the symbol with what the declarations around it say.
	declared adscodec.Symbol
}

// OpenTyped opens a symbol for access with types, which has to come from the
// same device and client: [Device.Types], or [Device.ElementaryTypes] when the
// symbol has an elementary type or is a string. It compares the revision of the
// device with that of types before it opens the symbol and after it has read its
// entries, and fails with [ErrStaleTypes] when one differs, also if the symbol has
// the same name and size as before. When it fails, it has released the handle.
//
// A device without [Revision.HasOnlineChanges] does not tell about online
// changes, and OpenTyped does not fail for that: ask [TypedHandle.Revision].
//
// For a member or an element it also asks for the structure or the array around it,
// up to two requests more; see [adscodec.Types.Declaration].
func (d *Device) OpenTyped(ctx context.Context, types *Types, name string) (*TypedHandle, error) {
	t, err := d.openTyped(ctx, types, name)
	if err != nil {
		return nil, err
	}
	if err := t.Check(ctx); err != nil {
		t.release(ctx)
		return nil, fmt.Errorf("symbol %q: after it was opened: %w", name, err)
	}
	return t, nil
}

// openTyped leaves the check after opening to [TypedHandle.Read] and
// [TypedHandle.Write], or to the caller.
func (d *Device) openTyped(ctx context.Context, types *Types, name string) (*TypedHandle, error) {
	if err := types.from(d, name); err != nil {
		return nil, err
	}
	if err := types.Check(ctx); err != nil {
		return nil, fmt.Errorf("symbol %q: before it is opened: %w", name, err)
	}
	return d.bind(ctx, types, name)
}

// bind opens a symbol right after the revision of types was read or checked.
func (d *Device) bind(ctx context.Context, types *Types, name string) (*TypedHandle, error) {
	h, err := d.getHandle(ctx, name) // first, as [Device.Open] does
	if err != nil {
		return nil, types.seen(err)
	}
	t := &TypedHandle{h: h, types: types}
	if h.symbol, err = d.Symbol(ctx, name); err != nil {
		h.symbol.Name = name
		err = types.seen(err)
	} else if err = types.describes(h.symbol); err == nil {
		t.declared, err = types.declared(ctx, h.symbol, name)
		err = types.seen(err)
	}
	if err != nil {
		t.release(ctx)
		return nil, err
	}
	return t, nil
}

// Symbol returns the entry of the symbol, as it was when it was opened.
func (t *TypedHandle) Symbol() adscodec.Symbol { return t.h.Symbol() }

// Decode converts bytes of the symbol, such as those of a [Sample] of
// [TypedHandle.Raw]; see [adscodec.Types.DecodeSymbol]. It sends nothing and does not
// check whether the types are stale.
func (t *TypedHandle) Decode(b []byte) (any, error) {
	return t.types.codec().DecodeSymbol(t.declared, b)
}

// Raw returns the handle below, for access to the bytes: fast reads,
// notifications and the sum commands. [TypedHandle.Decode] converts what they give.
// Nothing checks the revision for it: call [TypedHandle.Check] as often as you
// need. It is closed with t.
func (t *TypedHandle) Raw() *Handle { return t.h }

// Types returns the type table that the symbol was opened with.
func (t *TypedHandle) Types() *Types { return t.types }

// Revision returns the revision of the program that the types and the symbol
// are from. Without [Revision.HasOnlineChanges], an online change is not noticed,
// and the symbol and the types may be from different programs.
func (t *TypedHandle) Revision() Revision { return t.types.Revision() }

// Check runs [Types.Check].
func (t *TypedHandle) Check(ctx context.Context) error { return t.types.Check(ctx) }

// start begins an operation, so that Close does not release the handle before
// its last request.
func (t *TypedHandle) start() (done func(), err error) {
	if err := t.types.usable(); err != nil {
		return nil, fmt.Errorf("symbol %q: %w", t.h.symbol.Name, err)
	}
	return t.h.use()
}

// Read reads the symbol and converts it with [adscodec.Types.DecodeSymbol]:
// structures, arrays and enumerations too.
//
// After it has read the bytes and before it converts them, it runs
// [TypedHandle.Check], and returns no value when that fails. That is up to eight
// requests more for each Read. To read often, use [TypedHandle.Raw] and check the
// revision now and then.
func (t *TypedHandle) Read(ctx context.Context) (any, error) {
	done, err := t.start()
	if err != nil {
		return nil, err
	}
	defer done()
	b, err := t.h.d.Read(ctx, adscodec.GroupValueByHandle, t.h.handle, int(t.h.symbol.Size))
	if err != nil {
		return nil, t.types.seen(err)
	}
	if err := t.Check(ctx); err != nil {
		return nil, fmt.Errorf("symbol %q: after it was read: %w", t.h.symbol.Name, err)
	}
	v, err := t.Decode(b)
	if err != nil {
		return nil, fmt.Errorf("symbol %q: %w", t.h.symbol.Name, limit(err))
	}
	return v, nil
}

// Write converts v with [adscodec.Types.EncodeSymbol] and writes the whole symbol
// with one request. It refuses an address, also when only a flag of the symbol, or
// of the member in the structure around it, tells. An error of the conversion comes with [ErrNotSent].
//
// Right before each write it runs [TypedHandle.Check], and writes nothing when
// that fails: the error matches [ErrNotSent] and the cause, such as
// [ErrStaleTypes]. This is best effort and no transaction. An online change
// after that check and before the device carries out the write is not noticed,
// and neither is any online change of a device without
// [Revision.HasOnlineChanges]. The device may then refuse the handle, which gives
// [ErrStaleTypes] and [adscodec.CodeSymbolVersionInvalid] without [ErrNotSent],
// but a structure that kept its size can also be written with its old layout.
//
// Reading a structure, changing a member and writing it back also writes the
// other members, with values the PLC may have changed in between. To change
// one member, open that: "Main.motor.speed".
func (t *TypedHandle) Write(ctx context.Context, v any) error {
	done, err := t.start()
	if err != nil {
		return err
	}
	defer done()
	b, err := t.types.codec().EncodeSymbol(t.declared, v)
	if err != nil {
		return fmt.Errorf("symbol %q: %w: %w", t.h.symbol.Name, ErrNotSent, limit(err))
	}
	if err := t.Check(ctx); err != nil {
		return &notDone{writes(t.h.symbol.Name), "check the types", err}
	}
	return t.types.seen(t.h.d.Write(ctx, adscodec.GroupValueByHandle, t.h.handle, b))
}

// Close releases the handle; see [Handle.Close]. The types stay of use for
// other symbols.
func (t *TypedHandle) Close(ctx context.Context) error { return t.types.seen(t.h.Close(ctx)) }

// release closes the handle even when ctx ended. Its error does not change the
// result of the operation before it. It can say that the program changed, and
// Close remembers that.
func (t *TypedHandle) release(ctx context.Context) {
	if err := t.Close(context.WithoutCancel(ctx)); err != nil {
		t.h.d.c.logRelease(err)
	}
}
