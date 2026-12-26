// SPDX-License-Identifier: MIT

package client

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/otfabric/go-ads/adscodec"
)

// MethodHandle is a method of a function block instance, open for calls. It
// keeps the type table that describes the method, both from one [Revision] of
// the PLC program as far as the device tells. [Device.OpenMethod] makes one. Its
// [Types] become stale as those of a [TypedHandle] do. Any number of goroutines
// may use it.
//
// Method calls are experimental: they were tested with the ADS server of
// Beckhoff's .NET packages, and not with a TwinCAT device.
type MethodHandle struct {
	t     *TypedHandle // on "instance#method"
	codec *adscodec.MethodCodec
	check func(inputs []byte) error // or nil
}

// MethodResult is what a method returned.
type MethodResult struct {
	Return  any            // nil for a method without a return value
	Outputs map[string]any // by name
}

// MethodOption changes how a method is opened.
type MethodOption func(*methodConfig)

type methodConfig struct {
	undetected bool
	check      func(inputs []byte) error
}

// AllowUndetectedOnlineChange lets a method be opened on a device without
// [Revision.HasOnlineChanges]. After an online change that nothing reports, a
// call can then run a method with wrong inputs, and the device may answer with a
// success.
func AllowUndetectedOnlineChange() MethodOption {
	return func(c *methodConfig) { c.undetected = true }
}

// WithInputCheck runs check for each call on the encoded inputs, before the call
// is sent. They are the very bytes that go out: a value that the caller changes
// meanwhile can no longer change them. When check returns an error, nothing is
// sent, and the call fails with [ErrNotSent] and that error. It comes on top of
// the checks of [MethodHandle.Call] and replaces none.
//
// check gets a copy. It must not use the handle.
func WithInputCheck(check func(inputs []byte) error) MethodOption {
	return func(c *methodConfig) { c.check = check }
}

// OpenMethod opens a method of a function block instance, such as "Main.pump"
// and "Start". The PLC program has to allow calls of it, with the attribute
// TcRpcEnable. types is that of the same device and client; see [Device.Types].
//
// It compares the revision of the device with that of types before and after,
// as [Device.OpenTyped] does. A device without [Revision.HasOnlineChanges] fails
// with [ErrNoOnlineChangeDetection], unless [AllowUndetectedOnlineChange] is
// given.
//
// Nothing is called. A method that this package cannot call safely fails with
// [adscodec.ErrUnsupportedType]: see [adscodec.Types.MethodCodec]. One that the
// type table does not list fails with [adscodec.ErrNoMethod], and names that
// [adscodec.MethodAddress] refuses with [adscodec.ErrMalformed].
func (d *Device) OpenMethod(ctx context.Context, types *Types, instance, method string, opts ...MethodOption) (*MethodHandle, error) {
	m, err := d.openMethod(ctx, types, instance, method, opts)
	if err != nil {
		return nil, err
	}
	if err := m.Check(ctx); err != nil {
		m.t.release(ctx)
		return nil, fmt.Errorf("method %s: after it was opened: %w", m.name(), err)
	}
	return m, nil
}

// openMethod leaves the check after opening to [MethodHandle.Call], or to the
// caller.
func (d *Device) openMethod(ctx context.Context, types *Types, instance, method string, opts []MethodOption) (*MethodHandle, error) {
	var cfg methodConfig
	for _, o := range opts {
		o(&cfg)
	}
	name, err := adscodec.MethodAddress(instance, method)
	if err != nil {
		return nil, fmt.Errorf("method %q of %q: %w: %w", method, instance, ErrNotSent, err)
	}
	if err := types.from(d, name); err != nil {
		return nil, err
	}
	if !types.revision.HasOnlineChanges && !cfg.undetected {
		return nil, fmt.Errorf("method %s of %s: %w: %w", name, d.addr, ErrNotSent, ErrNoOnlineChangeDetection)
	}
	if err := types.Check(ctx); err != nil {
		return nil, fmt.Errorf("method %s: before it is opened: %w", name, err)
	}
	symbol, err := d.Symbol(ctx, instance)
	if err != nil {
		return nil, types.seen(err)
	}
	if err := types.describes(symbol); err != nil {
		return nil, err
	}
	codec, err := types.method(symbol.Type, method)
	if err != nil {
		return nil, fmt.Errorf("method %s: %w: %w", name, ErrNotSent, err)
	}
	h, err := d.getHandle(ctx, instance+"#"+codec.Method().Name) // checked above
	if err != nil {
		return nil, types.seen(err)
	}
	return &MethodHandle{&TypedHandle{h: h, types: types}, codec, cfg.check}, nil
}

func (m *MethodHandle) name() string { return m.t.h.symbol.Name }

// Method returns a copy of the description of the method.
func (m *MethodHandle) Method() adscodec.Method {
	return cloneMethods([]adscodec.Method{m.codec.Method()})[0]
}

// Types returns the type table that the method was opened with.
func (m *MethodHandle) Types() *Types { return m.t.types }

// Revision returns the revision of the program that the types are from.
func (m *MethodHandle) Revision() Revision { return m.t.Revision() }

// Check runs [Types.Check].
func (m *MethodHandle) Check(ctx context.Context) error { return m.t.Check(ctx) }

// Close releases the handle; see [Handle.Close]. It waits for calls that are
// running.
func (m *MethodHandle) Close(ctx context.Context) error { return m.t.Close(ctx) }

// Call calls the method once. inputs has a value for each input, by its name,
// as [adscodec.Types.Encode] takes them. A missing one is an error: nothing has
// a default.
//
// A call runs code in the PLC. It is never repeated, and the error tells what is
// known about it. It matches exactly one of these:
//
//   - [ErrNotSent]: the inputs do not fit, or a check before the call failed, or
//     ctx ended before the request was sent. The method did not run.
//   - [ErrOutcomeUnknown]: the request was sent and the device did not answer
//     with a success. The method may have run. With an [adscodec.ReturnCode] the
//     device answered with that, whichever it is: no code says that the method
//     did not run.
//   - [ErrMethodResultUnavailable]: the device answered with a success, and the
//     result cannot be returned. Do not take it for a call that failed.
//
// Before you call again after the last two, look at the state of the machine. A
// method that starts something should take an identifier from the caller, so
// that the program can recognise a repetition.
//
// A result that says that something failed, such as a return value of FALSE, is
// no error. A success means that the device acknowledged the call, not that the
// machine did what the method is for.
//
// Call runs [MethodHandle.Check] right before the request, and again before it
// converts the result: up to 17 requests. This is best effort, as for
// [TypedHandle.Write]: after an online change between that check and the call,
// the device can run the method with wrong inputs. A call is no transaction
// either. Beckhoff documents that the method runs in the computing time left in
// a PLC cycle, and that does not keep other tasks from the same variables.
func (m *MethodHandle) Call(ctx context.Context, inputs map[string]any) (MethodResult, error) {
	done, err := m.t.start()
	if err != nil {
		return MethodResult{}, err
	}
	defer done()
	b, err := m.codec.EncodeInputs(inputs)
	if err != nil {
		return MethodResult{}, fmt.Errorf("call %s: %w: %w", m.name(), ErrNotSent, limit(err))
	}
	if m.check != nil {
		if err := m.check(slices.Clone(b)); err != nil {
			return MethodResult{}, fmt.Errorf("call %s: %w: %w", m.name(), ErrNotSent, err)
		}
	}
	if err := m.Check(ctx); err != nil {
		return MethodResult{}, &notDone{"call " + m.name(), "check the types", err}
	}
	d, r := m.t.h.d, adscodec.ReadWriteRequest{Group: adscodec.GroupValueByHandle, Offset: m.t.h.handle, ReadLength: uint32(m.codec.ResultSize()), Data: b}
	b, err = d.do(ctx, "call "+m.name(), adscodec.CmdReadWrite, payload{16 + len(b), r.Append}, r.ReadLength+4)
	if err != nil {
		if !errors.Is(err, ErrNotSent) && !errors.Is(err, ErrOutcomeUnknown) {
			err = fmt.Errorf("%w: %w", ErrOutcomeUnknown, err)
		}
		return MethodResult{}, m.t.types.seen(err)
	}
	// The device has answered with a success. Nothing below may hide that.
	lost := func(err error) (MethodResult, error) { return MethodResult{}, &noResult{m.name(), err} }
	if b, err = d.counted("call "+m.name(), b); err != nil {
		return lost(err)
	}
	if err := m.Check(ctx); err != nil {
		return lost(err)
	}
	var out MethodResult
	if out.Return, out.Outputs, err = m.codec.DecodeResult(b); err != nil {
		return lost(limit(err))
	}
	return out, nil
}

// CallMethod calls a method once. It opens it as [Device.OpenMethod] does and
// calls it as [MethodHandle.Call] does: the check before the call is also the
// one after opening. When the method cannot be opened, the error matches
// [ErrNotSent] and the cause.
func (d *Device) CallMethod(ctx context.Context, types *Types, instance, method string, inputs map[string]any, opts ...MethodOption) (MethodResult, error) {
	m, err := d.openMethod(ctx, types, instance, method, opts)
	if err != nil {
		return MethodResult{}, &notDone{"call " + instance + "#" + method, "open the method", err}
	}
	defer m.t.release(ctx)
	return m.Call(ctx, inputs)
}
