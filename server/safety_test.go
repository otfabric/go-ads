// SPDX-License-Identifier: MIT

package server_test

import (
	"context"
	"encoding/binary"
	"errors"
	"reflect"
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

// A type that is added later never changes what a handler gets, and one that
// contradicts what refers to it is no type for a method.
func TestTypesKeepMethods(t *testing.T) {
	for name, c := range map[string]struct {
		id uint32 // of the member, whose type is a REAL in the end
		ok bool
	}{"contradiction": {3, false}, "consistent": {4, true}} {
		t.Run(name, func(t *testing.T) {
			run(t, nil, func(t *testing.T, b *bench) {
				s := adscodec.DataType{Name: "S", DataType: 65, Size: 4, Members: []adscodec.DataType{{Name: "x", Type: "Later", DataType: c.id, Size: 4}}}
				add(t, b, "Main.fb", "FB", s, block("FB", takes("Start", "S", 65, 4)))
				if err := b.HandleMethod("Main.fb", "Start", ran(t, "a type that nothing describes")); !errors.Is(err, adscodec.ErrUnsupportedType) {
					t.Errorf("registered: %v", err)
				}
				if err := b.AddTypes(adscodec.DataType{Name: "Later", Type: "REAL", DataType: 4, Size: 4}); err != nil {
					t.Fatal(err)
				}
				value := map[string]any{"x": 1.0}
				if !c.ok {
					if err := b.HandleMethod("Main.fb", "Start", ran(t, name)); !errors.Is(err, adscodec.ErrUnsupportedType) {
						t.Errorf("registered: %v", err)
					}
					try(t, b, "Main.fb", "Start", value, []byte{0, 0, 0x80, 0x3f})
					return
				}
				var got any
				if err := b.HandleMethod("Main.fb", "Start", func(_ context.Context, c server.Call) (server.Result, error) {
					got = c.Inputs["v"]
					return server.Result{}, nil
				}); err != nil {
					t.Fatal(err)
				}
				d := dial(t, b)
				types, err := d.Types(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				if _, err = d.CallMethod(t.Context(), types, "Main.fb", "Start", map[string]any{"v": value}, undetected); err != nil || !reflect.DeepEqual(got, value) {
					t.Errorf("%v, %v", got, err)
				}
			})
		})
	}
}

// What the server cannot pass on to its clients, and what makes a description
// unfit for a value, does not disappear on the way.
func TestTypesKeepTheirFlags(t *testing.T) {
	for name, c := range map[string]struct {
		flags, member uint32
	}{"copy mask": {flags: adscodec.TypeFlagCopyMask}, "member with a copy mask": {member: adscodec.TypeFlagCopyMask}, "dereferenced type": {flags: 1 << 28},
		"extended flags": {flags: 1 << 31}, "extended flags of a member": {member: 1 << 31}, "methods that cannot be read": {flags: adscodec.TypeFlagMethods}} {
		t.Run(name, func(t *testing.T) {
			run(t, nil, func(t *testing.T, b *bench) {
				s := adscodec.DataType{Name: "S", DataType: 65, Size: 4, Flags: c.flags, Members: []adscodec.DataType{{Name: "x", Type: "DINT", DataType: 3, Size: 4, Flags: c.member}}}
				if err := b.AddTypes(s, block("FB", takes("Start", "S", 65, 4))); !errors.Is(err, server.ErrType) || !errors.Is(err, adscodec.ErrUnsupportedType) {
					t.Errorf("added: %v", err)
				}
				if b.AddSymbol(server.Symbol{Name: "Main.fb", Type: "FB"}) != nil {
					return // there is no such type
				}
				_ = b.HandleMethod("Main.fb", "Start", ran(t, name))
				try(t, b, "Main.fb", "Start", map[string]any{"x": 1}, []byte{1, 0, 0, 0})
			})
		})
	}
}

// A typed write of an address is refused by whatever name, and before a write
// request is sent: the server would report one as an event.
func TestAddressIsNotWritten(t *testing.T) {
	const flag = 1 << 10
	ulint := func(name string, offset, flags uint32) adscodec.DataType {
		return adscodec.DataType{Name: name, Type: "ULINT", DataType: 21, Offset: offset, Size: 8, Flags: flags}
	}
	two := []adscodec.Dimension{{Length: 2}}
	array := adscodec.DataType{Name: "list", Type: "ULINT", DataType: 21, Offset: 16, Size: 16, Flags: flag, Dimensions: two}
	types := []adscodec.DataType{
		{Name: "IFace", Type: "ULINT", DataType: 21, Size: 8, Flags: flag},
		{Name: "Alias", Type: "IFace", DataType: 21, Size: 8},
		{Name: "List", Type: "ULINT", DataType: 21, Size: 16, Flags: flag, Dimensions: two},
		{Name: "Inner", DataType: 65, Size: 8, Members: []adscodec.DataType{ulint("n", 0, 0)}},
		{Name: "S", DataType: 65, Size: 64, Members: []adscodec.DataType{
			ulint("pointer", 0, flag), ulint("number", 8, 0), array,
			{Name: "types", Type: "List", DataType: 21, Offset: 32, Size: 16},
			{Name: "inner", Type: "Inner", DataType: 65, Offset: 48, Size: 8, Flags: flag},
			{Name: "alias", Type: "Alias", DataType: 21, Offset: 56, Size: 8},
		}},
		{Name: "Rows", Type: "S", DataType: 65, Size: 128, Dimensions: two},
	}
	run(t, nil, func(t *testing.T, b *bench) {
		if err := b.AddTypes(types...); err != nil {
			t.Fatal(err)
		}
		for name, typ := range map[string]string{"Main.s": "S", "Main.rows": "Rows", "Main.face": "IFace"} {
			if err := b.AddSymbol(server.Symbol{Name: name, Type: typ, Writable: true}); err != nil {
				t.Fatal(err)
			}
		}
		d := dial(t, b)
		all, err := d.Types(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"Main.face", "Main.s.pointer", "Main.s.list[1]", "Main.s.types[0]", "Main.s.inner.n", "Main.s.alias", "Main.rows[1].pointer", "Main.rows[0].list[0]", "Main.rows[1].inner.n"} {
			if err := d.WriteTyped(t.Context(), all, name, 123); !errors.Is(err, client.ErrNotSent) || !errors.Is(err, adscodec.ErrUnsupportedType) {
				t.Errorf("%s: %v", name, err)
			}
			if err := d.WriteValue(t.Context(), name, 123); !errors.Is(err, client.ErrNotSent) || !errors.Is(err, adscodec.ErrUnsupportedType) {
				t.Errorf("%s, elementary: %v", name, err)
			}
			if v, err := d.ReadTyped(t.Context(), all, name); err != nil || v != uint64(0) {
				t.Errorf("%s: %v, %v", name, v, err)
			}
		}
		synctest.Wait()
		if got := b.kinds()[1:]; len(got) != 0 {
			t.Errorf("events %v", got)
		}
		for _, name := range []string{"Main.s.number", "Main.rows[1].number"} {
			if err := d.WriteTyped(t.Context(), all, name, 123); err != nil {
				t.Errorf("%s: %v", name, err)
			}
		}
	})
	// The entry of the elementary type itself can have the flag.
	run(t, nil, func(t *testing.T, b *bench) {
		if err := b.AddTypes(adscodec.DataType{Name: "ULINT", DataType: 21, Size: 8, Flags: flag}); err != nil {
			t.Fatal(err)
		}
		if err := b.AddSymbol(server.Symbol{Name: "Main.n", Type: "ULINT", Writable: true}); err != nil {
			t.Fatal(err)
		}
		d := dial(t, b)
		all, err := d.Types(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, err := range []error{d.WriteTyped(t.Context(), all, "Main.n", 123), d.WriteValue(t.Context(), "Main.n", 123)} {
			if !errors.Is(err, client.ErrNotSent) || !errors.Is(err, adscodec.ErrUnsupportedType) {
				t.Error(err)
			}
		}
		synctest.Wait()
		if got := b.kinds()[1:]; len(got) != 0 {
			t.Errorf("events %v", got)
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

// A client that does not read the type table goes by what the symbol says. So a
// type that is added later must not say something else than its symbols do.
func TestLaterTypesKeepSymbols(t *testing.T) {
	const flag = 1 << 10
	later := map[string]struct {
		symbol server.Symbol
		types  []adscodec.DataType
	}{
		"flag":             {server.Symbol{Type: "ULINT"}, []adscodec.DataType{{Name: "ULINT", DataType: 21, Size: 8, Flags: flag}}},
		"flag of an alias": {server.Symbol{Type: "T", Size: 8}, []adscodec.DataType{{Name: "T", Type: "P", DataType: 65, Size: 8}, {Name: "P", Type: "ULINT", DataType: 21, Size: 8, Flags: flag}}},
		"flag below BOOL":  {server.Symbol{Type: "BOOL"}, []adscodec.DataType{{Name: "BOOL", Type: "BYTE", DataType: 33, Size: 1}, {Name: "BYTE", DataType: 17, Size: 1, Flags: flag}}},
		"size":             {server.Symbol{Type: "T", Size: 4}, []adscodec.DataType{{Name: "T", Type: "INT", DataType: 2, Size: 2}}},
		"data type":        {server.Symbol{Type: "T", Size: 2}, []adscodec.DataType{{Name: "T", Type: "INT", DataType: 2, Size: 2}}},
	}
	for name, c := range later {
		t.Run(name, func(t *testing.T) {
			run(t, nil, func(t *testing.T, b *bench) {
				c.symbol.Name, c.symbol.Writable = "Main.n", true
				if err := b.AddSymbol(c.symbol); err != nil {
					t.Fatal(err)
				}
				d := dial(t, b)
				before, err := d.Symbol(t.Context(), "Main.n")
				if err != nil {
					t.Fatal(err)
				}
				if err := b.AddTypes(c.types...); !errors.Is(err, server.ErrType) {
					t.Errorf("%s: %v", name, err)
				}
				after, err := d.Symbol(t.Context(), "Main.n")
				if err != nil || !reflect.DeepEqual(after, before) {
					t.Errorf("%s: %+v, was %+v, %v", name, after, before, err)
				}
				if all, err := d.Types(t.Context()); err != nil || len(all.List()) != 0 {
					t.Errorf("%s: a refused type was added: %v", name, err)
				}
			})
		})
	}
	// What agrees with the symbols can be added at any time.
	run(t, nil, func(t *testing.T, b *bench) {
		for _, s := range []server.Symbol{{Name: "Main.s", Type: "S", Size: 8, Writable: true}, {Name: "Main.n", Type: "ULINT", Writable: true}} {
			if err := b.AddSymbol(s); err != nil {
				t.Fatal(err)
			}
		}
		err := b.AddTypes(adscodec.DataType{Name: "ULINT", DataType: 21, Size: 8},
			adscodec.DataType{Name: "S", DataType: 65, Size: 8, Members: []adscodec.DataType{{Name: "p", Type: "ULINT", DataType: 21, Size: 8, Flags: flag}}})
		if err != nil {
			t.Fatal(err)
		}
		d := dial(t, b)
		if err := d.WriteValue(t.Context(), "Main.n", 1); err != nil {
			t.Error(err)
		}
		if err := d.WriteValue(t.Context(), "Main.s.p", 1); !errors.Is(err, client.ErrNotSent) || !errors.Is(err, adscodec.ErrUnsupportedType) {
			t.Error(err)
		}
	})
}

// An entry for an elementary type must not say that it is something else.
func TestElementaryTypesHold(t *testing.T) {
	two := []adscodec.Dimension{{Length: 2}}
	for name, types := range map[string][]adscodec.DataType{
		"pointer":     {{Name: "ULINT", Type: "POINTER TO INT", DataType: 21, Size: 8}},
		"alias":       {{Name: "ULINT", Type: "P", DataType: 21, Size: 8}, {Name: "P", Type: "PVOID", DataType: 21, Size: 8}},
		"as wide":     {{Name: "ULINT", Type: "LREAL", DataType: 21, Size: 8}},
		"data type":   {{Name: "ULINT", DataType: 5, Size: 8}},
		"array":       {{Name: "ULINT", Type: "UDINT", DataType: 21, Size: 8, Dimensions: two}},
		"structure":   {{Name: "ULINT", DataType: 21, Size: 8, Members: []adscodec.DataType{{Name: "a", Type: "PVOID", DataType: 21, Size: 8}}}},
		"other bytes": {{Name: "ULINT", DataType: 21, Size: 4}},
	} {
		t.Run(name, func(t *testing.T) {
			run(t, nil, func(t *testing.T, b *bench) {
				if err := b.AddTypes(types...); !errors.Is(err, server.ErrType) || !errors.Is(err, adscodec.ErrUnsupportedType) {
					t.Error(err)
				}
			})
		})
	}
}
