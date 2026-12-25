// SPDX-License-Identifier: MIT

package client

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"

	"github.com/otfabric/go-ads/adscodec"
)

// TypedHandle is an open symbol together with the type table that describes it,
// both from one [Revision] of the PLC program as far as the device tells.
// [Device.OpenTyped] makes one.
//
// When an operation finds that the program changed, the TypedHandle is of no use
// any more: Read and Write fail with [ErrStaleTypes] from then on, also if the
// revision becomes the old one again. Nothing reads the types again, opens the
// symbol again or repeats a write. Close it, read the types with
// [Device.Types], and open the symbol again.
//
// It does not make a check and a write one step: see [TypedHandle.Write]. Any
// number of goroutines may use a TypedHandle.
type TypedHandle struct {
	h     *Handle
	types *Types
	stale atomic.Bool // an operation found that the program changed
}

// OpenTyped opens a symbol for access with types, which has to come from the
// same device and client. It compares the revision of the device with that of
// types before it opens the symbol and after it has read its entry, and fails
// with [ErrStaleTypes] when one differs, also if the symbol has the same name
// and size as before. When it fails, it has released the handle.
//
// A device without [Revision.HasOnlineChanges] does not tell about online
// changes, and OpenTyped does not fail for that: ask [TypedHandle.Revision].
func (d *Device) OpenTyped(ctx context.Context, types *Types, name string) (*TypedHandle, error) {
	t, err := d.openTyped(ctx, types, name)
	if err != nil {
		return nil, err
	}
	if err := t.Check(ctx); err != nil {
		t.h.release(ctx)
		return nil, fmt.Errorf("symbol %q: after it was opened: %w", name, err)
	}
	return t, nil
}

// openTyped leaves the check after opening to the caller, who has to run
// [TypedHandle.Check] before a value is written or returned.
func (d *Device) openTyped(ctx context.Context, types *Types, name string) (*TypedHandle, error) {
	if err := types.from(d, name); err != nil {
		return nil, err
	}
	if err := types.Check(ctx); err != nil {
		return nil, fmt.Errorf("symbol %q: before it is opened: %w", name, err)
	}
	h, err := d.Open(ctx, name)
	if err != nil {
		return nil, err
	}
	if err := h.typed(types); err != nil {
		h.release(ctx)
		return nil, err
	}
	return &TypedHandle{h: h, types: types}, nil
}

// Symbol returns the entry of the symbol, as it was when it was opened.
func (t *TypedHandle) Symbol() adscodec.Symbol { return t.h.Symbol() }

// Raw returns the handle below, for access to the bytes: notifications, whose
// samples [Types.Decode] converts, and the sum commands. Nothing checks the
// revision for it: call [TypedHandle.Check] before a write. It is closed with t.
func (t *TypedHandle) Raw() *Handle { return t.h }

// Types returns the type table that the symbol was opened with.
func (t *TypedHandle) Types() *Types { return t.types }

// Revision returns the revision of the program that the types and the symbol
// are from. Without [Revision.HasOnlineChanges], an online change is not noticed,
// and the symbol and the types may be from different programs.
func (t *TypedHandle) Revision() Revision { return t.types.Revision() }

// Check runs [Types.Check]. After it found that the program changed, it fails
// with [ErrStaleTypes] without asking the device again. Any other error means
// that the revision is not known now, and leaves the TypedHandle as it is.
func (t *TypedHandle) Check(ctx context.Context) error {
	if err := t.usable(); err != nil {
		return err
	}
	if err := t.seen(t.types.Check(ctx)); err != nil {
		return err
	}
	return t.usable() // another goroutine may have found a change meanwhile
}

func (t *TypedHandle) usable() error {
	if t.stale.Load() {
		return fmt.Errorf("symbol %q: %w: %w: the program changed after it was opened", t.h.symbol.Name, ErrNotSent, ErrStaleTypes)
	}
	return nil
}

// seen remembers when err says that the program changed. The device says so with
// CodeSymbolVersionInvalid, to which it adds ErrStaleTypes.
func (t *TypedHandle) seen(err error) error {
	if code, _ := errors.AsType[adscodec.ReturnCode](err); code == adscodec.CodeSymbolVersionInvalid && !errors.Is(err, ErrStaleTypes) {
		err = fmt.Errorf("symbol %q: %w: %w", t.h.symbol.Name, ErrStaleTypes, err)
	}
	if errors.Is(err, ErrStaleTypes) {
		t.stale.Store(true)
	}
	return err
}

// Read reads the symbol and converts it with [adscodec.Types.Decode].
//
// It does not ask for the revision. A change of the program that nothing found
// yet can put a value under the name of another member: call
// [TypedHandle.Check] after Read where that matters.
func (t *TypedHandle) Read(ctx context.Context) (any, error) {
	if err := t.usable(); err != nil {
		return nil, err
	}
	b, err := t.h.Read(ctx)
	if err != nil {
		return nil, t.seen(err)
	}
	v, err := t.types.Decode(t.h.symbol.Type, b)
	if err != nil {
		return nil, fmt.Errorf("symbol %q: %w", t.h.symbol.Name, limit(err))
	}
	return v, nil
}

// Write converts v with [adscodec.Types.Encode] and writes the whole symbol with
// one request. An error of the conversion comes with [ErrNotSent].
//
// Right before each write it runs [TypedHandle.Check], and writes nothing when
// that fails: the error matches [ErrNotSent] and the cause, such as
// [ErrStaleTypes]. This is best effort and no transaction. An online change
// after that check and before the device carries out the write is not noticed,
// and neither is any online change of a device without
// [Revision.HasOnlineChanges]. The device may then refuse the handle, which gives
// [ErrStaleTypes] and [adscodec.CodeSymbolVersionInvalid] without [ErrNotSent],
// but a structure that kept its size can
// also be written with its old layout.
//
// Reading a structure, changing a member and writing it back also writes the
// other members, with values the PLC may have changed in between. To change
// one member, open that: "Main.motor.speed".
func (t *TypedHandle) Write(ctx context.Context, v any) error {
	if err := t.usable(); err != nil {
		return err
	}
	b, err := t.types.Encode(t.h.symbol.Type, v)
	if err != nil {
		return fmt.Errorf("symbol %q: %w: %w", t.h.symbol.Name, ErrNotSent, limit(err))
	}
	done, err := t.h.use() // so that Close does not release the handle after the check
	if err != nil {
		return err
	}
	defer done()
	if err := t.Check(ctx); err != nil {
		return &notWritten{t.h.symbol.Name, "check the types", err}
	}
	return t.seen(t.h.d.Write(ctx, adscodec.GroupValueByHandle, t.h.handle, b))
}

// Close releases the handle; see [Handle.Close].
func (t *TypedHandle) Close(ctx context.Context) error { return t.h.Close(ctx) }
