// SPDX-License-Identifier: MIT

package server_test

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/server"
)

// questions notes what a [server.WriteHandler] was asked, and answers with err.
type questions struct {
	mu   sync.Mutex
	what []string
	err  error
}

func (a *questions) ask(_ context.Context, r server.Request, parts []server.WrittenPart) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if r.Command != adscodec.CmdWrite || r.Source.NetID != clientID || r.ConnID == 0 {
		a.what = append(a.what, fmt.Sprintf("the request %+v", r))
	}
	s := ""
	for i, p := range parts {
		if i > 0 {
			s += " and "
		}
		s += fmt.Sprintf("%s+%d/%x=%x", p.Name, p.Offset, p.Mask, p.Data)
	}
	a.what = append(a.what, s)
	return a.err
}

func (a *questions) take() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	was := a.what
	a.what = nil
	return was
}

// yard is plant with a bit, a symbol that shares its bytes, and a VARIANT.
func yard(t *testing.T, b *bench) {
	t.Helper()
	plant(t, b)
	if err := b.AddTypes(adscodec.DataType{Name: "INT", DataType: 2, Size: 2, GUID: [16]byte{1}}, adscodec.DataType{Name: adscodec.VariantType, DataType: 65, Size: 24},
		adscodec.DataType{Name: "ST_Bits", DataType: 65, Size: 2, Members: []adscodec.DataType{{Name: "x", Type: "BIT", DataType: 33, Size: 1, Offset: 11, Flags: adscodec.TypeFlagBitValues}}}); err != nil {
		t.Fatal(err)
	}
	for _, s := range []server.Symbol{{Name: "Q.bits", Type: "ST_Bits", Writable: true}, {Name: "P.a.speed", Type: "REAL", Writable: true}, {Name: "Q.any", Type: adscodec.VariantType, Writable: true}} {
		if err := b.AddSymbol(s); err != nil {
			t.Fatal(s.Name, err)
		}
	}
}

// variant opens the value of a VARIANT, which has no entry that a client could look up.
func variant(t *testing.T, d *client.Device, name string) (read func() ([]byte, error), write func([]byte) error) {
	t.Helper()
	b, err := d.ReadWrite(t.Context(), adscodec.GroupHandleByName, 0, 4, []byte(adscodec.VariantName(name)+"\x00"))
	if err != nil {
		t.Fatal(name, err)
	}
	h := binary.LittleEndian.Uint32(b)
	return func() ([]byte, error) { return d.Read(t.Context(), adscodec.GroupValueByHandle, h, 200) },
		func(data []byte) error { return d.Write(t.Context(), adscodec.GroupValueByHandle, h, data) }
}

func lookup(t *testing.T, b *bench, name string) adscodec.Symbol {
	t.Helper()
	s, ok := b.Lookup(name)
	if !ok {
		t.Fatal(name, "is not there")
	}
	return s
}

// Every way that a client has to write to a symbol asks the application first, with the
// symbol and the place in it. A refusal leaves the memory as it is.
func TestHandleWrite(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		yard(t, b)
		d, ctx := dial(t, b), t.Context()
		byHandle := func(name string, data []byte) func() error {
			h, err := d.Open(ctx, name)
			if err != nil {
				t.Fatal(name, err)
			}
			return func() error { return h.Write(ctx, data) }
		}
		byAddress := func(name string, more uint32, data []byte) func() error {
			s := lookup(t, b, name)
			return func() error { return d.Write(ctx, s.Group, s.Offset+more, data) }
		}
		five, err := b.Types().EncodeVariant(adscodec.Variant{Type: "INT", Value: int16(5)})
		if err != nil {
			t.Fatal(err)
		}
		none := lookup(t, b, "Main.rw").Offset
		ways := []struct {
			name, value string // the symbol to compare
			write       func() error
			want        string
			after       []byte
		}{
			{"by address", "Main.rw", byAddress("Main.rw", 0, []byte{1, 2}), "Main.rw+0/0=0102", []byte{1, 2}},
			{"by handle", "Main.rw", byHandle("main.RW", []byte{3, 4}), "Main.rw+0/0=0304", []byte{3, 4}},
			{"less than the symbol", "Main.rw", byHandle("Main.rw", []byte{5}), "Main.rw+0/0=05", []byte{5, 4}},
			{"the middle of a symbol", "Main.rw2", byAddress("Main.rw2", 1, []byte{7, 8}), "Main.rw2+1/0=0708", []byte{0, 7, 8, 0}},
			{"an element", "P.list[3]", byHandle("P.list[3]", []byte{9, 1}), "P.list+4/0=0901", []byte{9, 1}},
			{"a member with a symbol", "P.a.speed", byHandle("P.a.speed", []byte{1, 2, 3, 4}), "P.a+4/0=01020304", []byte{1, 2, 3, 4}},
			{"a bit by handle", "Q.bits.x", byHandle("Q.bits.x", []byte{8}), "Q.bits+1/8=01", []byte{1}},
			{"a bit by address", "Q.bits.x", byAddress("Q.bits.x", 0, []byte{0}), "Q.bits+1/8=00", []byte{0}},
			{"two symbols", "Main.rw2", func() error { return d.Write(ctx, server.SymbolGroup, none+1, []byte{6, 7}) }, "Main.rw+1/0=06 and Main.rw2+0/0=07", []byte{7, 7, 8, 0}},
			{"a sum", "Main.rw", func() error {
				got, err := d.SumWrite(ctx, []adscodec.WriteRequest{wr(server.SymbolGroup, none, []byte{1, 1})})
				if err == nil && got[0].Code != 0 {
					return got[0].Code
				}
				return err
			}, "Main.rw+0/0=0101", []byte{1, 1}},
		}
		a := &questions{}
		b.HandleWrite(a.ask)
		for _, w := range ways {
			before, err := b.Value(w.value)
			if err != nil {
				t.Fatal(err)
			}
			for _, answer := range []error{adscodec.CodeBusy, errors.New("no code"), fmt.Errorf("why: %w", adscodec.CodeInvalidData)} {
				want := adscodec.CodeDeviceError
				_ = errors.As(answer, &want)
				a.err = answer
				code(t, w.name, w.write(), want)
				if v, _ := b.Value(w.value); !slices.Equal(v, before) {
					t.Errorf("%s: refused, and the value is % x", w.name, v)
				}
			}
			a.err = nil
			a.take()
			if err := w.write(); err != nil {
				t.Errorf("%s: %v", w.name, err)
			}
			if got := a.take(); !slices.Equal(got, []string{w.want}) {
				t.Errorf("%s: asked %q, want %q", w.name, got, w.want)
			}
			if v, _ := b.Value(w.value); !slices.Equal(v, w.after) {
				t.Errorf("%s: the value is % x, want % x", w.name, v, w.after)
			}
		}

		// The value of a VARIANT is written as a whole.
		_, write := variant(t, d, "Q.any")
		a.err = adscodec.CodeBusy
		code(t, "VARIANT", write(five), adscodec.CodeBusy)
		if v, err := b.Variant("Q.any"); err != nil || v.Value != nil {
			t.Error(v, err)
		}
		a.err = nil
		if err := write(five); err != nil {
			t.Error(err)
		}
		if got, want := a.take(), fmt.Sprintf("Q.any$+0/0=%x", five); !slices.Equal(got, []string{want, want}) {
			t.Error(got, want)
		}
		if v, err := b.Variant("Q.any"); err != nil || v.Value != int64(5) {
			t.Error(v, err)
		}

		// What the server refuses itself, and what is no symbol of the memory, asks nobody.
		// Neither does the application.
		if err := errors.Join(b.AddArea(adscodec.GroupInput, 8, true), b.HandleSymbol("Q.own", "INT", nil, func(context.Context, server.Request) ([]byte, error) { return nil, nil }),
			b.HandleChange(0x4040, func(context.Context, server.Request) ([]byte, error) { return nil, nil })); err != nil {
			t.Fatal(err)
		}
		code(t, "read-only", byAddress("Main.ro", 0, []byte{1, 2})(), adscodec.CodeInvalidAccess)
		code(t, "too long", byHandle("Main.rw", []byte{1, 2, 3})(), adscodec.CodeInvalidSize)
		code(t, "nothing", byHandle("Main.rw", nil)(), adscodec.CodeInvalidSize)
		code(t, "a VARIANT without a type", write([]byte{1}), adscodec.CodeInvalidData)
		code(t, "no handle", d.Write(ctx, adscodec.GroupValueByHandle, 999, []byte{1}), adscodec.CodeSymbolNotFound)
		code(t, "outside", d.Write(ctx, server.SymbolGroup, 1<<20, []byte{1}), adscodec.CodeInvalidIndexOffset)
		if err := errors.Join(d.Write(ctx, adscodec.GroupInput, 0x1F400, []byte{1}), byHandle("Q.own", []byte{1, 2})(), d.Write(ctx, 0x4040, 0, []byte{1}), b.SetValue("Main.rw", []byte{0, 0}), b.SetValues(server.Value{Name: "Main.rw", Data: []byte{0, 0}})); err != nil {
			t.Error(err)
		}
		if got := a.take(); len(got) != 0 {
			t.Errorf("asked %q", got)
		}
		b.HandleWrite(nil)
		if err := byAddress("Main.rw", 0, []byte{1, 2})(); err != nil || len(a.take()) != 0 {
			t.Error("asked, or", err)
		}
	})
}

// The items of a sum are asked one after the other, and one that is refused does not stop
// those after it. Each has its event, as without the function.
func TestHandleWriteSum(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		yard(t, b)
		d, ctx := dial(t, b), t.Context()
		rw, rw2 := lookup(t, b, "Main.rw").Offset, lookup(t, b, "Main.rw2").Offset
		h, err := d.Open(ctx, "P.list[2]")
		if err != nil {
			t.Fatal(err)
		}
		var values []string
		b.HandleWrite(func(_ context.Context, _ server.Request, parts []server.WrittenPart) error {
			v, _ := b.Value("Main.rw") // what the items before have done
			values = append(values, fmt.Sprintf("%s %x", parts[0].Name, v))
			time.Sleep(100 * time.Millisecond)
			if parts[0].Name == "Main.rw2" {
				return adscodec.CodeBusy
			}
			return nil
		})
		n := len(b.kinds())
		got, err := d.SumWrite(ctx, []adscodec.WriteRequest{wr(server.SymbolGroup, rw, []byte{1, 0}), wr(server.SymbolGroup, rw2, []byte{2, 0}), wr(server.SymbolGroup, 0, []byte{3}), wr(server.SymbolGroup, rw, []byte{4, 0})})
		same(t, "sum", got, err, res{}, fail(adscodec.CodeBusy), fail(adscodec.CodeInvalidAccess), res{})
		if want := []string{"Main.rw 0000", "Main.rw2 0100", "Main.rw 0100"}; !slices.Equal(values, want) {
			t.Errorf("%q, want %q", values, want)
		}
		if got, want := b.kinds()[n:], []string{"ChangeDone", "ChangeRefused(0x708)", "ChangeRefused(0x704)", "ChangeDone"}; !slices.Equal(got, want) {
			t.Errorf("events %q, want %q", got, want)
		}
		if got, err := d.SumWriteHandles(ctx, []client.HandleWrite{{Handle: h, Data: []byte{5, 0}}}); err != nil || got[0].Code != 0 || values[3] != "P.list 0400" {
			t.Error(got, err, values)
		}
	})
}

// While the application thinks, the client goes on, and reads the value of before. After the
// timeout the memory still takes what is accepted.
func TestHandleWriteSlow(t *testing.T) {
	run(t, []server.Option{server.WithHandlerTimeout(3 * time.Second)}, func(t *testing.T, b *bench) {
		d, ctx := dial(t, b), t.Context()
		wait := time.Second
		b.HandleWrite(func(context.Context, server.Request, []server.WrittenPart) error { time.Sleep(wait); return nil })
		rw := lookup(t, b, "Main.rw").Offset
		done := running(func() error { return d.Write(ctx, server.SymbolGroup, rw, []byte{1, 0}) })
		synctest.Wait()
		start := time.Now()
		if v, err := d.Read(ctx, server.SymbolGroup, rw, 2); err != nil || v[0] != 0 || time.Since(start) != 0 {
			t.Error(v, err, time.Since(start))
		}
		if err := <-done; err != nil || time.Since(start) != time.Second {
			t.Error(err, time.Since(start))
		}
		wait = 5 * time.Second
		code(t, "late", d.Write(ctx, server.SymbolGroup, rw, []byte{2, 0}), adscodec.CodeDeviceTimeout)
		if v, _ := b.Value("Main.rw"); v[0] != 1 {
			t.Error(v)
		}
		time.Sleep(3 * time.Second)
		if v, _ := b.Value("Main.rw"); v[0] != 2 {
			t.Error("accepted, and not taken:", v)
		}
		b.HandleWrite(func(context.Context, server.Request, []server.WrittenPart) error { panic("no") })
		code(t, "panic", d.Write(ctx, server.SymbolGroup, rw, []byte{3, 0}), adscodec.CodeDeviceError)
		if v, _ := b.Value("Main.rw"); v[0] != 2 {
			t.Error(v)
		}
	})
}

// Two writes are asked at the same time, and the memory has the one that was accepted last.
// What the application sets meanwhile stays, and the rest of the write is taken.
func TestHandleWriteTogether(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		yard(t, b)
		d, ctx := dial(t, b), t.Context()
		at := lookup(t, b, "P.list").Offset
		b.HandleWrite(func(_ context.Context, _ server.Request, p []server.WrittenPart) error {
			time.Sleep(time.Duration(p[0].Data[0]) * 100 * time.Millisecond) // the first byte says how long
			return nil
		})
		write := func(data ...byte) <-chan error {
			c := running(func() error { return d.Write(ctx, server.SymbolGroup, at, data) })
			synctest.Wait()
			return c
		}
		want := func(what string, want ...byte) {
			t.Helper()
			if v, _ := b.Value("P.list"); !slices.Equal(v[:len(want)], want) {
				t.Errorf("%s: % x, want % x", what, v[:len(want)], want)
			}
		}
		slow, quick := write(3, 0), write(1, 0)
		if err := errors.Join(<-quick, <-slow); err != nil {
			t.Error(err)
		}
		want("the slow one was accepted last", 3, 0)

		one := write(1, 2, 3, 4, 5, 6)
		for range 2 {
			if err := b.SetValue("P.list[2]", []byte{8, 9}); err != nil {
				t.Fatal(err)
			}
		}
		want("before the answer", 3, 0, 8, 9, 0, 0)
		if err := <-one; err != nil {
			t.Error(err)
		}
		want("the application was later", 1, 2, 8, 9, 5, 6)
		if err := <-write(1, 2, 3, 4); err != nil {
			t.Error(err)
		}
		want("and is over", 1, 2, 3, 4, 5, 6)

		// By the address of a bit, and for a VARIANT.
		bits := lookup(t, b, "Q.bits.x")
		done := running(func() error { return d.Write(ctx, bits.Group, bits.Offset, []byte{1}) })
		synctest.Wait()
		if err := errors.Join(b.SetValue("Q.bits", []byte{0xF0, 0xF0}), <-done); err != nil {
			t.Error(err)
		}
		if v, _ := b.Value("Q.bits"); !slices.Equal(v, []byte{0xF0, 0xF0}) {
			t.Errorf("% x", v)
		}
		v, _ := b.Types().EncodeVariant(adscodec.Variant{Type: "INT", Value: int16(5)})
		_, set := variant(t, d, "Q.any")
		done = running(func() error { return set(v) })
		synctest.Wait()
		if err := errors.Join(b.SetVariant("Q.any", adscodec.Variant{Type: "INT", Value: int16(6)}), <-done); err != nil {
			t.Error(err)
		}
		if v, err := b.Variant("Q.any"); err != nil || v.Value != int64(6) {
			t.Error(v, err)
		}
	})
}

// A program that comes while the application is asked does not take the value.
func TestHandleWriteOnlineChange(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		if _, err := b.OnlineChange(before()); err != nil {
			t.Fatal(err)
		}
		d, ctx := dial(t, b), t.Context()
		h, err := d.Open(ctx, "M.kept")
		if err != nil {
			t.Fatal(err)
		}
		change := true
		b.HandleWrite(func(context.Context, server.Request, []server.WrittenPart) error {
			if !change {
				return nil
			}
			_, err := b.OnlineChange(after()) // it does not wait for the write that it is asked about
			return err
		})
		code(t, "online change", h.Write(ctx, []byte{9, 0}), adscodec.CodeSymbolVersionInvalid)
		if v, err := b.Value("M.kept"); err != nil || v[0] != 3 {
			t.Error(v, err)
		}
		change = false // the handle has gone with the symbol
		if err := h.Write(ctx, []byte{9, 0}); err != nil {
			t.Error(err)
		}
		if v, err := b.Value("M.kept"); err != nil || v[0] != 9 {
			t.Error(v, err)
		}
	})
}
