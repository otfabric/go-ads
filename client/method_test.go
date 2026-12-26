// SPDX-License-Identifier: MIT

package client

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/otfabric/go-ads/adscodec"
)

var inputs = map[string]any{"speed": 1200, "ramp": true}

// methodProgram has the variable x of the type S, with a method Start.
func methodProgram(t *testing.T) *program {
	p := newProgram(t)
	in, out := adscodec.ParameterFlagIn, adscodec.ParameterFlagOut
	p.types = typeTable(t, adscodec.DataType{Name: "S", DataType: 65, Size: 4, Flags: adscodec.TypeFlagMethods,
		Members: []adscodec.DataType{{Name: "a", Type: "INT", DataType: 2, Size: 2}, {Name: "b", Type: "INT", DataType: 2, Offset: 2, Size: 2}},
		Methods: []adscodec.Method{
			{Name: "Start", ReturnType: "BOOL", ReturnSize: 1, ReturnDataType: 33, Parameters: []adscodec.Parameter{
				{Name: "ramp", Type: "BOOL", DataType: 33, Size: 1, Flags: in}, {Name: "speed", Type: "INT", DataType: 2, Size: 2, Flags: in}, {Name: "job", Type: "DINT", DataType: 3, Size: 4, Flags: out}}},
			{Name: "Address", Parameters: []adscodec.Parameter{{Name: "p", Type: "POINTER TO INT", Size: 8, Flags: in}}},
			{Name: "Interface", Parameters: []adscodec.Parameter{{Name: "p", Type: "IFace", DataType: 21, Size: 8, Flags: in}}},
			{Name: "InterfaceOut", Parameters: []adscodec.Parameter{{Name: "p", Type: "Holder", DataType: 65, Size: 8, Flags: out}}},
			{Name: "Twice"}, {Name: "TWICE"}, {Name: "In#Start"},
		}}, adscodec.DataType{Name: "IFace", Type: "ULINT", DataType: 21, Size: 8, Flags: 0x400},
		adscodec.DataType{Name: "Holder", DataType: 65, Size: 8, Members: []adscodec.DataType{{Name: "p", Type: "IFace", DataType: 21, Size: 8}}})
	p.vars["x#Start"] = nil
	p.result = func() []byte { return counted(1, 5, 0, 0, 0) }
	return p
}

// withMethod runs test with an open method.
func withMethod(t *testing.T, test func(t *testing.T, p *program, cl *Client, m *MethodHandle)) {
	t.Helper()
	run(t, []Option{WithRequestTimeout(time.Second)}, func(t *testing.T, cl *Client, d *device) {
		p := methodProgram(t)
		go p.run(t, d, nil)
		dev := cl.Device(plcAddr)
		types, err := dev.Types(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		m, err := dev.OpenMethod(t.Context(), types, "x", "START")
		if err != nil {
			t.Fatal(err)
		}
		test(t, p, cl, m)
	})
}

// only checks that err matches exactly one of the three outcomes of a call.
func only(t *testing.T, err, target error, more ...error) {
	t.Helper()
	for _, outcome := range []error{ErrNotSent, ErrOutcomeUnknown, ErrMethodResultUnavailable} {
		if errors.Is(err, outcome) != errors.Is(target, outcome) {
			t.Errorf("%v: matches %v: %t", err, outcome, errors.Is(err, outcome))
		}
	}
	want(t, err, append(more, target)...)
}

func TestMethodCall(t *testing.T) {
	withMethod(t, func(t *testing.T, p *program, cl *Client, m *MethodHandle) {
		if got := m.Method(); got.Name != "Start" || len(got.Parameters) != 3 || m.Types().Revision() != m.Revision() {
			t.Errorf("%+v", got)
		}
		m.Method().Parameters[0].Name = "changed" // a copy
		asked := p.asked
		got, err := m.Call(t.Context(), inputs)
		if err != nil || !reflect.DeepEqual(got, MethodResult{true, map[string]any{"job": int64(5)}}) {
			t.Error(got, err)
		}
		if n := p.asked - asked; n != 17 {
			t.Errorf("%d requests", n)
		}
		if !reflect.DeepEqual(p.called, [][]byte{{1, 0xB0, 4}}) {
			t.Errorf("sent %x", p.called)
		}
		asked = p.asked
		for name, in := range map[string]map[string]any{"missing": {"ramp": true}, "unknown": {"ramp": true, "speed": 1, "job": 1}, "type": {"ramp": 1, "speed": 1}, "range": {"ramp": true, "speed": 70000}} {
			_, err := m.Call(t.Context(), in)
			t.Log(name)
			only(t, err, ErrNotSent, adscodec.ErrValue)
		}
		if err := m.Close(t.Context()); err != nil {
			t.Error(err)
		}
		_, err = m.Call(t.Context(), inputs)
		only(t, err, ErrNotSent, ErrHandleClosed)
		if p.asked != asked+1 || p.open != 0 || cl.Stats().Handles != 0 || len(p.called) != 1 {
			t.Errorf("%d requests, %d open, %d calls", p.asked-asked, p.open, len(p.called))
		}
	})
}

// What the device answers to the call itself.
func TestMethodCallOutcome(t *testing.T) {
	for name, c := range map[string]struct {
		answer  []byte
		outcome error
		more    []error
		stale   bool
	}{
		"not supported":       {codeOnly(adscodec.CodeServiceNotSupported), ErrOutcomeUnknown, []error{adscodec.CodeServiceNotSupported}, false},
		"invalid group":       {codeOnly(adscodec.CodeInvalidIndexGroup), ErrOutcomeUnknown, []error{adscodec.CodeInvalidIndexGroup}, false},
		"not found":           {codeOnly(adscodec.CodeSymbolNotFound), ErrOutcomeUnknown, []error{adscodec.CodeSymbolNotFound}, false},
		"version invalid":     {codeOnly(adscodec.CodeSymbolVersionInvalid), ErrOutcomeUnknown, []error{adscodec.CodeSymbolVersionInvalid, ErrStaleTypes}, true},
		"no answer":           {nil, ErrOutcomeUnknown, []error{ErrTimeout}, false},
		"short":               {counted(1, 5), ErrMethodResultUnavailable, []error{adscodec.ErrMalformed}, false},
		"wrong count":         {ok(5, 0, 0, 0, 1), ErrMethodResultUnavailable, []error{ErrInvalidAnswer}, false},
		"more than asked for": {counted(1, 5, 0, 0, 0, 0), ErrOutcomeUnknown, []error{ErrInvalidAnswer}, false},
	} {
		t.Run(name, func(t *testing.T) {
			withMethod(t, func(t *testing.T, p *program, _ *Client, m *MethodHandle) {
				p.result = func() []byte { return c.answer }
				got, err := m.Call(t.Context(), inputs)
				only(t, err, c.outcome, c.more...)
				synctest.Wait()
				if !reflect.DeepEqual(got, MethodResult{}) || len(p.called) != 1 {
					t.Errorf("%v, %d calls", got, len(p.called))
				}
				if _, err := m.Call(t.Context(), inputs); errors.Is(err, ErrStaleTypes) != c.stale {
					t.Error(err)
				}
				want(t, m.Close(t.Context()))
			})
		})
	}
}

// Each request of a call in turn goes wrong: before the call it was not sent,
// and after it the device had answered with a success.
func TestMethodCallChecks(t *testing.T) {
	for name, set := range map[string]struct {
		fail func(p *program, at func(n int) bool)
		more []error
	}{
		"busy":            {func(p *program, at func(int) bool) { p.fail = at }, []error{adscodec.CodeBusy}},
		"version invalid": {func(p *program, at func(int) bool) { p.invalid = at }, []error{ErrStaleTypes}},
		"timeout":         {func(p *program, at func(int) bool) { p.silent = at }, []error{ErrTimeout}},
	} {
		for step := range 17 {
			if step == 8 { // the call
				continue
			}
			withMethod(t, func(t *testing.T, p *program, _ *Client, m *MethodHandle) {
				first := p.asked
				set.fail(p, func(n int) bool { return n == first+step })
				_, err := m.Call(t.Context(), inputs)
				outcome, calls := ErrNotSent, 0
				if step > 8 {
					outcome, calls = ErrMethodResultUnavailable, 1
				}
				t.Log(name, step, err)
				only(t, err, outcome, set.more...)
				if c, found := errors.AsType[adscodec.ReturnCode](err); found != (name != "timeout") {
					t.Errorf("return code %v, %t", c, found)
				}
				if len(p.called) != calls {
					t.Errorf("%d calls", len(p.called))
				}
				_ = m.Close(t.Context())
			})
		}
	}
}

// The program changes during the call: the method ran, and its result is not
// converted with types that may be wrong.
func TestOnlineChangeDuringCall(t *testing.T) {
	withMethod(t, func(t *testing.T, p *program, _ *Client, m *MethodHandle) {
		answer := p.result
		p.result = func() []byte { p.vars[onlineChanges] = number(4); return answer() }
		_, err := m.Call(t.Context(), inputs)
		only(t, err, ErrMethodResultUnavailable, ErrStaleTypes)
		_, err = m.Call(t.Context(), inputs)
		only(t, err, ErrNotSent, ErrStaleTypes)
		want(t, m.Check(t.Context()), ErrStaleTypes)
		if len(p.called) != 1 {
			t.Errorf("%d calls", len(p.called))
		}
		want(t, m.Close(t.Context()))
	})
}

func TestMethodCallCancelled(t *testing.T) {
	withMethod(t, func(t *testing.T, p *program, _ *Client, m *MethodHandle) {
		ctx, cancel := context.WithCancel(t.Context())
		p.result = func() []byte { cancel(); return nil }
		_, err := m.Call(ctx, inputs)
		only(t, err, ErrOutcomeUnknown, context.Canceled)
		_, err = m.Call(ctx, inputs)
		only(t, err, ErrNotSent, context.Canceled)
		want(t, m.Close(t.Context()))
	})
}

// Close waits for a call that is running.
func TestMethodCloseWaits(t *testing.T) {
	withMethod(t, func(t *testing.T, p *program, _ *Client, m *MethodHandle) {
		gate, closed, called := make(chan struct{}), make(chan error, 1), make(chan error, 1)
		answer := p.result
		p.result = func() []byte { <-gate; return answer() }
		go func() { _, err := m.Call(t.Context(), inputs); called <- err }()
		synctest.Wait()
		go func() { closed <- m.Close(t.Context()) }()
		synctest.Wait()
		if len(closed) != 0 {
			t.Error("closed during a call")
		}
		close(gate)
		want(t, <-called)
		want(t, <-closed)
	})
}

func TestOpenMethodFails(t *testing.T) {
	open := func(t *testing.T, before func(p *program), test func(t *testing.T, p *program, d *Device, types *Types)) {
		t.Helper()
		run(t, []Option{WithRequestTimeout(time.Second)}, func(t *testing.T, cl *Client, d *device) {
			p := methodProgram(t)
			before(p)
			go p.run(t, d, nil)
			dev := cl.Device(plcAddr)
			types, err := dev.Types(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			test(t, p, dev, types)
			if p.open != 0 && p.invalid == nil || cl.Stats().Handles != 0 { // a release that was refused does not count
				t.Errorf("%d and %d handles left", p.open, cl.Stats().Handles)
			}
		})
	}
	same := func(*program) {}
	both := func(t *testing.T, d *Device, types *Types, name string, targets []error, opts ...MethodOption) {
		t.Helper()
		_, err := d.OpenMethod(t.Context(), types, "x", name, opts...)
		want(t, err, targets...)
		_, err = d.CallMethod(t.Context(), types, "x", name, inputs, opts...)
		only(t, err, ErrNotSent, targets...)
	}
	open(t, same, func(t *testing.T, p *program, d *Device, types *Types) {
		both(t, d, types, "Stop", []error{adscodec.ErrNoMethod, ErrNotSent})
		both(t, d, types, "Address", []error{adscodec.ErrUnsupportedType, ErrNotSent})
		// Nothing is asked of the device after the entry of the symbol: no handle.
		for name, target := range map[string]error{"Interface": adscodec.ErrUnsupportedType, "InterfaceOut": adscodec.ErrUnsupportedType, "Twice": adscodec.ErrMalformed} {
			asked := p.asked
			both(t, d, types, name, []error{target, ErrNotSent})
			if n := p.asked - asked; n != 2*(8+1) || p.open != 0 {
				t.Errorf("%s: %d requests, %d handles", name, n, p.open)
			}
		}
		for _, name := range [][2]string{{"x", "In#Start"}, {"x#In", "Start"}, {"x", ""}, {"", "Start"}, {"x\x00", "Start"}} {
			asked := p.asked
			_, err := d.CallMethod(t.Context(), types, name[0], name[1], inputs)
			only(t, err, ErrNotSent, adscodec.ErrMalformed)
			if p.asked != asked {
				t.Errorf("%q: %d requests", name, p.asked-asked)
			}
		}
		if len(p.called) != 0 {
			t.Errorf("called %x", p.called)
		}
		both(t, d, nil, "Start", []error{ErrStaleTypes, ErrNotSent})
		p.entry.Type = "INT"
		both(t, d, types, "Start", []error{adscodec.ErrUnsupportedType, ErrNotSent})
		p.entry.Size = 2
		both(t, d, types, "Start", []error{adscodec.ErrNoMethod, ErrNotSent})
	})
	open(t, func(p *program) { delete(p.vars, onlineChanges) }, func(t *testing.T, p *program, d *Device, types *Types) {
		asked := p.asked
		both(t, d, types, "Start", []error{ErrNoOnlineChangeDetection, ErrNotSent})
		if p.asked != asked {
			t.Errorf("%d requests", p.asked-asked)
		}
		if got, err := d.CallMethod(t.Context(), types, "x", "Start", inputs, AllowUndetectedOnlineChange()); err != nil || got.Return != true {
			t.Error(got, err)
		}
	})
	open(t, func(p *program) { delete(p.vars, "x#Start") }, func(t *testing.T, _ *program, d *Device, types *Types) {
		both(t, d, types, "Start", []error{ErrNoHandle, adscodec.CodeSymbolNotFound})
	})
	// A handle whose outcome is not known, before the call, is no unknown call.
	open(t, func(p *program) { p.refused = map[string]adscodec.ReturnCode{"x#Start": 0} }, func(t *testing.T, _ *program, d *Device, types *Types) {
		both(t, d, types, "Start", []error{ErrTimeout})
	})
	// The program changes with each request of OpenMethod in turn: 8 before, the
	// entry, the handle, 8 after, and the release.
	for step := range 18 {
		open(t, same, func(t *testing.T, p *program, d *Device, types *Types) {
			first := p.asked
			p.invalid = func(n int) bool { return n == first+step }
			m, err := d.OpenMethod(t.Context(), types, "x", "Start")
			if m != nil {
				t.Errorf("step %d: opened", step)
			}
			want(t, err, ErrStaleTypes)
			_, err = d.CallMethod(t.Context(), types, "x", "Start", inputs)
			only(t, err, ErrNotSent, ErrStaleTypes)
			if len(p.called) != 0 {
				t.Error("called")
			}
		})
	}
}

// An error of the release does not change the outcome of a call.
func TestCallMethodRelease(t *testing.T) {
	for _, code := range []adscodec.ReturnCode{adscodec.CodeBusy, adscodec.CodeSymbolVersionInvalid} {
		run(t, []Option{WithRequestTimeout(time.Second)}, func(t *testing.T, cl *Client, d *device) {
			p := methodProgram(t)
			p.stuck = map[string]adscodec.ReturnCode{"x#Start": code}
			go p.run(t, d, nil)
			dev := cl.Device(plcAddr)
			types, err := dev.Types(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if got, err := dev.CallMethod(t.Context(), types, "x", "Start", inputs); err != nil || got.Return != true {
				t.Error(got, err)
			}
			if err := types.Check(t.Context()); errors.Is(err, ErrStaleTypes) != (code == adscodec.CodeSymbolVersionInvalid) {
				t.Error(err)
			}
		})
	}
}

// The check gets the bytes that go out, and cannot change them.
func TestWithInputCheck(t *testing.T) {
	run(t, []Option{WithRequestTimeout(time.Second)}, func(t *testing.T, cl *Client, d *device) {
		p := methodProgram(t)
		go p.run(t, d, nil)
		dev := cl.Device(plcAddr)
		types, err := dev.Types(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		var seen []byte
		var refuse error
		check := WithInputCheck(func(b []byte) error {
			seen = slices.Clone(b)
			clear(b)
			return refuse
		})
		if _, err := dev.CallMethod(t.Context(), types, "x", "Start", inputs, check); err != nil {
			t.Fatal(err)
		}
		if want := []byte{1, 0xB0, 4}; !slices.Equal(seen, want) || len(p.called) != 1 || !slices.Equal(p.called[0], want) {
			t.Errorf("checked % x, sent % x, want % x", seen, p.called, want)
		}
		refuse = errors.New("no")
		_, err = dev.CallMethod(t.Context(), types, "x", "Start", inputs, check)
		only(t, err, ErrNotSent, refuse)
		if len(p.called) != 1 {
			t.Error("a call was sent that the check refused")
		}
	})
}

func TestTypesMethod(t *testing.T) {
	withMethod(t, func(t *testing.T, _ *program, _ *Client, open *MethodHandle) {
		types := open.Types()
		m, err := types.Method("s", "START")
		if err != nil || m.Name != "Start" {
			t.Fatal(m, err)
		}
		m.Parameters[0].Name = "changed"
		if again, _ := types.Method("S", "Start"); again.Parameters[0].Name != "ramp" {
			t.Error("the table changed")
		}
		for name, want := range map[string]error{"Address": adscodec.ErrUnsupportedType, "InterfaceOut": adscodec.ErrUnsupportedType,
			"Twice": adscodec.ErrMalformed, "None": adscodec.ErrNoMethod} {
			if _, err := types.Method("S", name); !errors.Is(err, want) {
				t.Errorf("%s: %v, want %v", name, err, want)
			}
		}
	})
}
