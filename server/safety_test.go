// SPDX-License-Identifier: MIT

package server_test

import (
	"context"
	"encoding/binary"
	"errors"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/server"
)

const in, out = adscodec.ParameterFlagIn, adscodec.ParameterFlagOut

// block is a function block with one method.
func block(name string, methods ...adscodec.Method) adscodec.DataType {
	return adscodec.DataType{Name: name, DataType: 65, Size: 2, Flags: adscodec.TypeFlagMethods,
		Members: []adscodec.DataType{{Name: "i", Type: "INT", DataType: 2, Size: 2}}, Methods: methods}
}

func takes(name, typ string, id, size uint32) adscodec.Method {
	return adscodec.Method{Name: name, Parameters: []adscodec.Parameter{{Name: "v", Type: typ, DataType: id, Size: size, Flags: in}}}
}

// ran is a handler that must not run.
func ran(t *testing.T, what string) server.MethodHandler {
	return func(_ context.Context, c server.Call) (server.Result, error) {
		t.Errorf("%s: %s of %s ran with %v", what, c.Method, c.Symbol, c.Inputs)
		return server.Result{}, nil
	}
}

func add(t *testing.T, b *bench, symbol, typ string, types ...adscodec.DataType) {
	t.Helper()
	if err := b.AddTypes(types...); err != nil {
		t.Fatal(err)
	}
	if err := b.AddSymbol(server.Symbol{Name: symbol, Type: typ}); err != nil {
		t.Fatal(err)
	}
}

// try calls Main.fb as a client that has just read the types, and also without
// the checks of the client. Whatever comes back, no handler may have run.
func try(t *testing.T, b *bench, instance, method string, value any, raw []byte) {
	t.Helper()
	d := dial(t, b)
	types, err := d.Types(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if r, err := d.CallMethod(t.Context(), types, instance, method, map[string]any{"v": value}, undetected); !errors.Is(err, client.ErrNotSent) {
		t.Errorf("%s#%s: %v, %v", instance, method, r, err)
	}
	if h, err := d.ReadWrite(t.Context(), adscodec.GroupHandleByName, 0, 4, []byte(instance+"#"+method+"\x00")); err == nil {
		if out, err := d.ReadWrite(t.Context(), adscodec.GroupValueByHandle, binary.LittleEndian.Uint32(h), 100, raw); err == nil {
			t.Errorf("%s#%s: answered %x", instance, method, out)
		}
	}
	synctest.Wait()
}

// An address that only a flag tells about never reaches a method.
func TestInterfacePointerIsNoArgument(t *testing.T) {
	pointer := adscodec.DataType{Name: "IFace", Type: "ULINT", Size: 8, DataType: 21, Flags: 0x400}
	inside := adscodec.DataType{Name: "S", DataType: 65, Size: 8, Members: []adscodec.DataType{{Name: "p", Type: "IFace", DataType: 21, Size: 8}}}
	flagged := adscodec.DataType{Name: "S", DataType: 65, Size: 8, Members: []adscodec.DataType{{Name: "p", Type: "ULINT", DataType: 21, Size: 8, Flags: 0x400}}}
	for name, c := range map[string]struct {
		typ   string
		types []adscodec.DataType
		value any
	}{
		"parameter":      {"IFace", []adscodec.DataType{pointer}, 123},
		"in a structure": {"S", []adscodec.DataType{pointer, inside}, map[string]any{"p": 123}},
		"member flag":    {"S", []adscodec.DataType{flagged}, map[string]any{"p": 123}},
	} {
		t.Run(name, func(t *testing.T) {
			run(t, nil, func(t *testing.T, b *bench) {
				add(t, b, "Main.fb", "FB", append(c.types, block("FB", takes("Start", c.typ, 0, 8)))...)
				if err := b.HandleMethod("Main.fb", "Start", ran(t, name)); !errors.Is(err, adscodec.ErrUnsupportedType) {
					t.Errorf("registered: %v", err)
				}
				try(t, b, "Main.fb", "Start", c.value, []byte{123, 0, 0, 0, 0, 0, 0, 0})
			})
		})
	}
}

// A type that is added later never changes what a handler gets.
func TestTypesKeepMethods(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		s := adscodec.DataType{Name: "S", DataType: 65, Size: 4, Members: []adscodec.DataType{{Name: "x", Type: "Later", DataType: 3, Size: 4}}}
		add(t, b, "Main.fb", "FB", s, block("FB", takes("Start", "S", 65, 4)))
		if err := b.HandleMethod("Main.fb", "Start", ran(t, "a type that nothing describes")); !errors.Is(err, adscodec.ErrUnsupportedType) {
			t.Errorf("registered: %v", err)
		}
		if err := b.AddTypes(adscodec.DataType{Name: "Later", Type: "REAL", DataType: 4, Size: 4}); err != nil {
			t.Fatal(err)
		}
		d := dial(t, b)
		types, err := d.Types(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		_, err = d.CallMethod(t.Context(), types, "Main.fb", "Start", map[string]any{"v": map[string]any{"x": 1.0}}, undetected)
		code(t, "before it is registered", err, adscodec.CodeServiceNotSupported)
		// Registered now, the handler gets what the client sent.
		var got any
		if err := b.HandleMethod("Main.fb", "Start", func(_ context.Context, c server.Call) (server.Result, error) {
			got = c.Inputs["v"].(map[string]any)["x"]
			return server.Result{}, nil
		}); err != nil {
			t.Fatal(err)
		}
		if _, err = d.CallMethod(t.Context(), types, "Main.fb", "Start", map[string]any{"v": map[string]any{"x": 1.0}}, undetected); err != nil || got != 1.0 {
			t.Errorf("%v, %v", got, err)
		}
	})
}

// One address stands for one method.
func TestMethodAddressIsUnambiguous(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		// Whatever of this the server accepts, no call may reach the other one.
		_ = b.AddTypes(block("FB_A", takes("Inner#Start", "DINT", 3, 4)))
		_ = b.AddTypes(block("FB_B", takes("Start", "REAL", 4, 4)))
		_ = b.AddSymbol(server.Symbol{Name: "Main.fb", Type: "FB_A"})
		_ = b.AddSymbol(server.Symbol{Name: "Main.fb#Inner", Type: "FB_B"})
		if err := b.HandleMethod("Main.fb", "Inner#Start", ran(t, "first")); err == nil {
			t.Error("the first was registered")
		}
		if err := b.HandleMethod("Main.fb#Inner", "Start", ran(t, "second")); err == nil {
			t.Error("the second was registered")
		}
		try(t, b, "Main.fb", "Inner#Start", 1, []byte{1, 0, 0, 0})
		try(t, b, "Main.fb#Inner", "Start", 1.0, []byte{0, 0, 0x80, 0x3f})
	})
}

// A server without a free place for a handler refuses a call before it converts
// the inputs.
func TestBusyServerDoesNotDecode(t *testing.T) {
	const size, calls = 500_000, 20
	run(t, []server.Option{server.WithLimits(server.Limits{Handlers: 1})}, func(t *testing.T, b *bench) {
		large := adscodec.DataType{Name: "S", DataType: 65, Size: size, Members: []adscodec.DataType{{Name: "a", Type: "SINT", DataType: 16, Size: size, Dimensions: []adscodec.Dimension{{Length: size}}}}}
		add(t, b, "Main.fb", "FB", large, block("FB", takes("Large", "S", 65, size), adscodec.Method{Name: "Wait"}))
		if err := b.HandleMethod("Main.fb", "Large", ran(t, "busy")); err != nil {
			t.Fatal(err)
		}
		release := make(chan struct{})
		if err := b.HandleMethod("Main.fb", "Wait", func(context.Context, server.Call) (server.Result, error) { <-release; return server.Result{}, nil }); err != nil {
			t.Fatal(err)
		}
		d := dial(t, b)
		handle := func(name string) uint32 {
			h, err := d.ReadWrite(t.Context(), adscodec.GroupHandleByName, 0, 4, []byte(name+"\x00"))
			if err != nil {
				t.Fatal(err)
			}
			return binary.LittleEndian.Uint32(h)
		}
		wait, call := handle("Main.fb#Wait"), handle("Main.fb#Large")
		done := make(chan error, calls+1)
		go func() {
			_, err := d.ReadWrite(t.Context(), adscodec.GroupValueByHandle, wait, 0, nil)
			done <- err
		}()
		synctest.Wait()
		input := []byte(strings.Repeat("\x80", size)) // -128: each needs memory of its own
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		results := make(chan error, calls)
		for range calls {
			go func() {
				_, err := d.ReadWrite(t.Context(), adscodec.GroupValueByHandle, call, 0, input)
				results <- err
			}()
		}
		for range calls {
			code(t, "busy", <-results, adscodec.CodeBusy)
		}
		runtime.ReadMemStats(&after)
		if used := (after.TotalAlloc - before.TotalAlloc) / calls; used > 5*size {
			t.Errorf("%d bytes for each call of %d", used, size)
		}
		close(release)
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
}

// What a server has accepted stays as it is while a method has a handler.
func TestMethodKeepsItsMeaning(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		size := uint32(2)
		outer := adscodec.DataType{Name: "Outer", DataType: 65, Size: size, Members: []adscodec.DataType{{Name: "fb", Type: "FB", DataType: 65, Size: size}}}
		other := block("Other", takes("Start", "DINT", 3, 4))
		add(t, b, "Main", "Outer", block("FB", takes("Start", "INT", 2, 2)), outer, other)
		count := 0
		fn := func(context.Context, server.Call) (server.Result, error) { count++; return server.Result{}, nil }
		if err := b.HandleMethod("main.FB", "START", fn); err != nil {
			t.Fatal(err)
		}
		d := dial(t, b)
		h, err := d.ReadWrite(t.Context(), adscodec.GroupHandleByName, 0, 4, []byte("Main.fb#Start\x00"))
		if err != nil {
			t.Fatal(err)
		}
		call := func(in ...byte) error {
			_, err := d.ReadWrite(t.Context(), adscodec.GroupValueByHandle, binary.LittleEndian.Uint32(h), 0, in)
			return err
		}
		// The longest name of a symbol wins, so this one would take the address.
		shadow := server.Symbol{Name: "Main.fb", Type: "Other"}
		if err := b.AddSymbol(shadow); !errors.Is(err, server.ErrSymbol) {
			t.Errorf("symbol: %v", err)
		}
		for name, e := range map[string]adscodec.DataType{
			"flag": {Name: "INT", DataType: 2, Size: 2, Flags: 0x400}, "size": {Name: "INT", DataType: 2, Size: 4}, "type": {Name: "INT", DataType: 18, Size: 2},
		} {
			if err := b.AddTypes(e); !errors.Is(err, server.ErrType) {
				t.Errorf("%s: %v", name, err)
			}
		}
		if err := call(1, 0); err != nil || count != 1 {
			t.Errorf("%v, %d calls", err, count)
		}
		// What changes nothing is accepted.
		if err := b.AddTypes(adscodec.DataType{Name: "INT", DataType: 2, Size: 2}); err != nil {
			t.Error(err)
		}
		if err := b.AddSymbol(server.Symbol{Name: "Main.x", Type: "INT"}); err != nil {
			t.Error(err)
		}
		// Without the handler, the symbol can take the name. The handle is still
		// that of the first instance, and the new handler is not for it.
		if err := b.HandleMethod("Main.fb", "Start", nil); err != nil {
			t.Fatal(err)
		}
		if err := b.AddSymbol(shadow); err != nil {
			t.Fatal(err)
		}
		if err := b.HandleMethod("Main.fb", "Start", ran(t, "old handle")); err != nil {
			t.Fatal(err)
		}
		code(t, "old handle", call(1, 0), adscodec.CodeSymbolVersionInvalid)
		code(t, "old handle, new size", call(1, 0, 0, 0), adscodec.CodeSymbolVersionInvalid)
		synctest.Wait()
	})
}

func TestReservedNames(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		for name, e := range map[string]adscodec.DataType{
			"separator": block("FB", takes("In#Start", "INT", 2, 2)), "empty": block("FB", adscodec.Method{}), "zero": block("FB", adscodec.Method{Name: "a\x00"}),
			"twice":  block("FB", adscodec.Method{Name: "Start"}, adscodec.Method{Name: "START"}),
			"member": {Name: "S", DataType: 65, Size: 2, Members: []adscodec.DataType{{Name: "a#b", Type: "INT", DataType: 2, Size: 2}}},
		} {
			if err := b.AddTypes(e); !errors.Is(err, server.ErrType) {
				t.Errorf("%s: %v", name, err)
			}
		}
		if err := b.AddSymbol(server.Symbol{Name: "Main.a#b", Type: "INT"}); !errors.Is(err, server.ErrSymbol) {
			t.Error(err)
		}
	})
}

// The memory of the converted values is part of the limit, and comes back.
func TestMethodMemory(t *testing.T) {
	const size = 10_000
	large := adscodec.DataType{Name: "S", DataType: 65, Size: size, Members: []adscodec.DataType{{Name: "a", Type: "SINT", DataType: 16, Size: size, Dimensions: []adscodec.Dimension{{Length: size}}}}}
	fb := block("FB", takes("Start", "S", 65, size))
	fill := func(b *bench) error {
		if err := b.AddTypes(large, fb); err != nil {
			return err
		}
		return b.AddSymbol(server.Symbol{Name: "Main.fb", Type: "FB"})
	}
	run(t, []server.Option{server.WithLimits(server.Limits{Memory: 100_000})}, func(t *testing.T, b *bench) {
		if err := fill(b); err != nil {
			t.Fatal(err)
		}
		if err := b.HandleMethod("Main.fb", "Start", ran(t, "too large")); !errors.Is(err, adscodec.ErrTypeLimit) {
			t.Errorf("a method that can never run: %v", err)
		}
	})
	run(t, []server.Option{server.WithLimits(server.Limits{Memory: 500_000})}, func(t *testing.T, b *bench) {
		if err := fill(b); err != nil {
			t.Fatal(err)
		}
		running, release := 0, make(chan struct{})
		if err := b.HandleMethod("Main.fb", "Start", func(context.Context, server.Call) (server.Result, error) {
			running++ // one at a time, as the test starts them
			<-release
			return server.Result{}, nil
		}); err != nil {
			t.Fatal(err)
		}
		d := dial(t, b)
		h, err := d.ReadWrite(t.Context(), adscodec.GroupHandleByName, 0, 4, []byte("Main.fb#Start\x00"))
		if err != nil {
			t.Fatal(err)
		}
		results := make(chan error, 2)
		for range 2 {
			go func() {
				_, err := d.ReadWrite(t.Context(), adscodec.GroupValueByHandle, binary.LittleEndian.Uint32(h), 0, make([]byte, size))
				results <- err
			}()
			synctest.Wait()
		}
		code(t, "second", <-results, adscodec.CodeNoMemory)
		if n := b.Stats().Memory; n < 24*size {
			t.Errorf("%d bytes for a call that is running", n)
		}
		close(release)
		if err := <-results; err != nil || running != 1 {
			t.Errorf("%v, %d calls", err, running)
		}
		synctest.Wait()
		if s := b.Stats(); s.Memory != 0 || s.Handlers != 0 {
			t.Errorf("%d bytes and %d handlers left", s.Memory, s.Handlers)
		}
	})
}
