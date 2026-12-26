// SPDX-License-Identifier: MIT

package server_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"reflect"
	"runtime"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/server"
)

type res = adscodec.SumResult

func rd(group, offset, n uint32) adscodec.ReadRequest {
	return adscodec.ReadRequest{Group: group, Offset: offset, Length: n}
}

func wr(group, offset uint32, data []byte) adscodec.WriteRequest {
	return adscodec.WriteRequest{Group: group, Offset: offset, Data: data}
}

func rw(group, offset, n uint32, data []byte) adscodec.ReadWriteRequest {
	return adscodec.ReadWriteRequest{Group: group, Offset: offset, ReadLength: n, Data: data}
}

func same(t *testing.T, name string, got []res, err error, want ...res) {
	t.Helper()
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%s: %+v, %v; want %+v", name, got, err, want)
	}
}

func fail(c adscodec.ReturnCode) res { return res{Code: c} }

func TestSum(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		d, ctx := dial(t, b), t.Context()
		got, err := d.SumWrite(ctx, []adscodec.WriteRequest{wr(server.SymbolGroup, 2, []byte{1, 2}), wr(1, 0, []byte{1}), wr(server.SymbolGroup, 4, []byte{3, 4, 5, 6})})
		same(t, "write", got, err, res{}, fail(adscodec.CodeInvalidIndexGroup), res{})
		got, err = d.SumRead(ctx, []adscodec.ReadRequest{rd(server.SymbolGroup, 2, 2), rd(server.SymbolGroup, 1000, 3), rd(server.SymbolGroup, 4, 4), rd(adscodec.GroupSymbolVersion, 0, 1), rd(adscodec.GroupSymbolUpload, 0, 1)})
		same(t, "read", got, err, res{Data: []byte{1, 2}}, fail(adscodec.CodeInvalidIndexOffset), res{Data: []byte{3, 4, 5, 6}}, res{Data: []byte{5}}, fail(adscodec.CodeInvalidSize))

		got, err = d.SumReadWrite(ctx, []adscodec.ReadWriteRequest{rw(adscodec.GroupHandleByName, 0, 4, []byte("Main.rw\x00")), rw(adscodec.GroupHandleByName, 0, 4, []byte("Main.nope\x00")),
			rw(adscodec.GroupValueByName, 0, 100, []byte("Main.rw2\x00")), rw(adscodec.GroupInfoByName, 0, 11, []byte("Main.rw\x00"))})
		same(t, "read-write", got, err, res{Data: []byte{1, 0, 0, 0}}, fail(adscodec.CodeSymbolNotFound), res{Data: []byte{3, 4, 5, 6}}, fail(adscodec.CodeInvalidSize))
		// The handle works in other commands. A short value is filled with zeros.
		got, err = d.SumRead(ctx, []adscodec.ReadRequest{rd(adscodec.GroupValueByHandle, 1, 4), rd(adscodec.GroupValueByHandle, 2, 1)})
		same(t, "by handle", got, err, res{Data: []byte{1, 2, 0, 0}}, fail(adscodec.CodeSymbolNotFound))
		// These two tell how short it is.
		for name, read := range map[string]func(context.Context, []adscodec.ReadRequest) ([]res, error){"with lengths": d.SumReadEx, "what is there": d.SumReadEx2} {
			got, err = read(ctx, []adscodec.ReadRequest{rd(adscodec.GroupValueByHandle, 1, 4), rd(adscodec.GroupValueByHandle, 2, 3), rd(server.SymbolGroup, 4, 4)})
			same(t, name, got, err, res{Data: []byte{1, 2}}, fail(adscodec.CodeSymbolNotFound), res{Data: []byte{3, 4, 5, 6}})
		}
		got, err = d.SumWrite(ctx, []adscodec.WriteRequest{wr(adscodec.GroupValueByHandle, 1, []byte{7}), wr(adscodec.GroupReleaseHandle, 0, []byte{1, 0, 0, 0}), wr(adscodec.GroupValueByHandle, 1, []byte{8})})
		same(t, "in order", got, err, res{}, res{}, fail(adscodec.CodeSymbolNotFound))
		if v, _ := b.Value("Main.rw"); !bytes.Equal(v, []byte{7, 2}) {
			t.Error(v)
		}

		// No sum command in another.
		got, err = d.SumReadWrite(ctx, []adscodec.ReadWriteRequest{rw(adscodec.GroupSumRead, 1, 6, rd(server.SymbolGroup, 0, 2).Append(nil)), rw(adscodec.GroupSumReadEx2, 1, 0, nil)})
		same(t, "nested", got, err, fail(adscodec.CodeServiceNotSupported), fail(adscodec.CodeServiceNotSupported))
	})
}

// The answer to a sum read has the bytes of a failed item too, as zeros. That
// to a sum read-write has none.
func TestSumAnswerBytes(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		d, ctx := dial(t, b), t.Context()
		for _, c := range []struct {
			group uint32
			n     int
			data  []byte
			want  string
		}{
			{adscodec.GroupSumRead, 15, adscodec.AppendSumReadRequest(nil, []adscodec.ReadRequest{rd(1, 0, 3), rd(server.SymbolGroup, 0, 2)}), "0207000000000000" + "000000" + "0100"},
			{adscodec.GroupSumReadEx, 21, adscodec.AppendSumReadRequest(nil, []adscodec.ReadRequest{rd(1, 0, 3), rd(server.SymbolGroup, 0, 2)}), "0207000000000000" + "0000000002000000" + "000000" + "0100"},
			{adscodec.GroupSumReadEx2, 21, adscodec.AppendSumReadRequest(nil, []adscodec.ReadRequest{rd(1, 0, 3), rd(server.SymbolGroup, 0, 2)}), "0207000000000000" + "0000000002000000" + "0100"},
			{adscodec.GroupSumReadWrite, 100, func() []byte {
				b, _ := adscodec.AppendSumReadWriteRequest(nil, []adscodec.ReadWriteRequest{rw(1, 0, 3, nil), rw(adscodec.GroupValueByName, 0, 5, []byte("Main.ro\x00"))})
				return b
			}(), "0207000000000000" + "0000000002000000" + "0100"},
		} {
			got, err := d.ReadWrite(ctx, c.group, 2, c.n, c.data)
			if err != nil || hex.EncodeToString(got) != c.want {
				t.Errorf("%#x: %x, %v; want %s", c.group, got, err, c.want)
			}
		}
	})
}

// ADR 0003: no way around the write protection through a sum command.
func TestSumReadOnly(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		d, ctx := dial(t, b), t.Context()
		h, err := d.SumReadWrite(ctx, []adscodec.ReadWriteRequest{rw(adscodec.GroupHandleByName, 0, 4, []byte("Main.ro\x00"))})
		if err != nil {
			t.Fatal(err)
		}
		handle := binary.LittleEndian.Uint32(h[0].Data)
		no := fail(adscodec.CodeInvalidAccess)
		got, err := d.SumWrite(ctx, []adscodec.WriteRequest{wr(server.SymbolGroup, 0, []byte{9}), wr(server.SymbolGroup, 1, []byte{9, 9}), wr(adscodec.GroupValueByHandle, handle, []byte{9, 9}), wr(server.SymbolGroup, 2, []byte{5, 5})})
		same(t, "write", got, err, no, no, no, res{})
		got, err = d.SumReadWrite(ctx, []adscodec.ReadWriteRequest{rw(server.SymbolGroup, 0, 0, []byte{9}), rw(adscodec.GroupValueByHandle, handle, 0, []byte{9})})
		same(t, "read-write", got, err, fail(adscodec.CodeInvalidIndexGroup), fail(adscodec.CodeInvalidIndexGroup))
		if ro, _ := b.Value("Main.ro"); !bytes.Equal(ro, []byte{1, 0}) {
			t.Error("the symbol changed:", ro)
		}
		if v, _ := b.Value("Main.rw"); !bytes.Equal(v, []byte{5, 5}) {
			t.Error(v)
		}
		synctest.Wait()
		// One event for each item that writes.
		if k := b.kinds(); !slices.Equal(k, []string{"ConnectionAccepted", "ChangeRefused(0x704)", "ChangeRefused(0x704)", "ChangeRefused(0x704)", "ChangeDone", "ChangeRefused(0x702)", "ChangeRefused(0x702)"}) {
			t.Error(k)
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		if e := b.events[4]; e.Group != server.SymbolGroup || e.Offset != 2 || e.Command != adscodec.CmdWrite {
			t.Errorf("%+v", e)
		}
	})
}

func TestSumRefused(t *testing.T) {
	limits := server.WithLimits(server.Limits{SumItems: 2, FrameData: 2000, Memory: 1500})
	run(t, []server.Option{limits}, func(t *testing.T, b *bench) {
		d, ctx := dial(t, b), t.Context()
		one := rd(server.SymbolGroup, 0, 2).Append(nil)
		for name, c := range map[string]struct {
			group, n uint32
			length   int
			data     []byte
			want     adscodec.ReturnCode
		}{
			"no items":              {adscodec.GroupSumRead, 0, 100, nil, adscodec.CodeInvalidSize},
			"data without a number": {adscodec.GroupSumRead, 0, 100, one, adscodec.CodeInvalidSize},
			"too many items":        {adscodec.GroupSumRead, 3, 100, slices.Repeat(one, 3), adscodec.CodeInvalidSize},
			"no room in the answer": {adscodec.GroupSumRead, 1, 5, one, adscodec.CodeInvalidSize},
			"longer than a frame":   {adscodec.GroupSumRead, 1, 5000, rd(server.SymbolGroup, 0, 3000).Append(nil), adscodec.CodeInvalidSize},
			"longer than memory":    {adscodec.GroupSumRead, 1, 1900, rd(server.SymbolGroup, 0, 1600).Append(nil), adscodec.CodeNoMemory},
			"malformed write":       {adscodec.GroupSumWrite, 1, 100, one, adscodec.CodeInvalidSize},
			"malformed read-write":  {adscodec.GroupSumReadWrite, 1, 100, one, adscodec.CodeInvalidSize},
			"write, no room":        {adscodec.GroupSumWrite, 1, 3, append(rd(server.SymbolGroup, 2, 1).Append(nil), 9), adscodec.CodeInvalidSize},
		} {
			_, err := d.ReadWrite(ctx, c.group, c.n, c.length, c.data)
			code(t, name, err, c.want)
		}
		if v, _ := b.Value("Main.rw"); !bytes.Equal(v, []byte{0, 0}) {
			t.Error("a refused command wrote:", v)
		}
		if n := b.Stats().Malformed; n != 4 {
			t.Error("malformed:", n)
		}
		// A sum command is no Read or Write.
		_, err := d.Read(ctx, adscodec.GroupSumRead, 1, 4)
		code(t, "read", err, adscodec.CodeServiceNotSupported)
		code(t, "write", d.Write(ctx, adscodec.GroupSumWrite, 1, one), adscodec.CodeServiceNotSupported)
	})
}

func TestSumHandlers(t *testing.T) {
	limits := server.WithLimits(server.Limits{Handlers: 1})
	run(t, []server.Option{limits, server.WithHandlerTimeout(time.Second)}, func(t *testing.T, b *bench) {
		var seen []server.Request
		gate := make(chan struct{})
		_ = b.HandleRead(1, func(_ context.Context, r server.Request) ([]byte, error) {
			seen = append(seen, r)
			switch r.Offset {
			case 1:
				panic("no")
			case 2:
				return make([]byte, r.ReadLength+1), nil
			case 3:
				runtime.Goexit()
			}
			return []byte{7}, nil
		})
		_ = b.HandleChange(1, func(_ context.Context, r server.Request) ([]byte, error) {
			seen = append(seen, r)
			if r.Offset == 9 {
				<-gate
			}
			_ = append(r.Data, 0xEE) // its own data, not that of the next item
			return []byte{8}, nil
		})
		d, ctx := dial(t, b), t.Context()

		got, err := d.SumRead(ctx, []adscodec.ReadRequest{rd(1, 0, 3), rd(1, 1, 1), rd(1, 2, 1), rd(server.SymbolGroup, 0, 2), rd(2, 0, 1)})
		same(t, "read", got, err, res{Data: []byte{7, 0, 0}}, fail(adscodec.CodeDeviceError), fail(adscodec.CodeDeviceError), res{Data: []byte{1, 0}}, fail(adscodec.CodeInvalidIndexGroup))
		if r := seen[0]; r.Command != adscodec.CmdRead || r.ReadLength != 3 || r.Source != source || r.Group != 1 {
			t.Errorf("%+v", r)
		}
		_, err = d.SumRead(ctx, []adscodec.ReadRequest{rd(1, 3, 1), rd(1, 0, 1)})
		code(t, "a handler that ends its goroutine", err, adscodec.CodeDeviceError)

		seen = nil
		got, err = d.SumWrite(ctx, []adscodec.WriteRequest{wr(1, 0, []byte{1}), wr(1, 0, []byte{2}), wr(server.SymbolGroup, 2, []byte{3})})
		same(t, "write", got, err, res{}, res{}, res{})
		if len(seen) != 2 || seen[1].Command != adscodec.CmdWrite || !bytes.Equal(seen[1].Data, []byte{2}) {
			t.Errorf("%+v", seen)
		}
		got, err = d.SumReadWrite(ctx, []adscodec.ReadWriteRequest{rw(1, 0, 4, []byte{1}), rw(1, 0, 0, []byte{1})})
		same(t, "read-write", got, err, res{Data: []byte{8}}, fail(adscodec.CodeDeviceError))

		// The second item runs into the time limit, the third is not begun.
		before := len(b.settled())
		_, err = d.SumWrite(ctx, []adscodec.WriteRequest{wr(1, 0, nil), wr(1, 9, nil), wr(server.SymbolGroup, 2, []byte{4})})
		code(t, "timeout", err, adscodec.CodeDeviceTimeout)
		_, err = d.SumWrite(ctx, []adscodec.WriteRequest{wr(1, 0, nil)})
		code(t, "the only slot is taken", err, adscodec.CodeBusy)
		if got, err := d.SumRead(ctx, []adscodec.ReadRequest{rd(server.SymbolGroup, 0, 1)}); err != nil || got[0].Err() != nil {
			t.Error("a command without a handler needs no slot:", got, err)
		}
		close(gate)
		if k := b.settled()[before:]; !slices.Equal(k, []string{"ChangeDone", "ChangeRefused(0x719)", "ChangeRefused(0x708)", "ChangeDone"}) {
			t.Error(k)
		}
		if v, _ := b.Value("Main.rw"); !bytes.Equal(v, []byte{3, 0}) {
			t.Error("an item was carried out after the time limit:", v)
		}
		if s := b.Stats(); s.HandlersLate != 1 || s.HandlersBusy != 1 {
			t.Errorf("%+v", s)
		}
	})
}

// settled returns the events once every goroutine waits.
func (b *bench) settled() []string {
	synctest.Wait()
	return b.kinds()
}

func TestSumClientLimit(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		d := dial(t, b, client.WithLimits(client.Limits{SumItems: 1000}))
		got, err := d.SumRead(t.Context(), slices.Repeat([]adscodec.ReadRequest{rd(server.SymbolGroup, 0, 2)}, 500))
		if err != nil || len(got) != 500 || !bytes.Equal(got[499].Data, []byte{1, 0}) {
			t.Error(len(got), err)
		}
		_, err = d.SumRead(t.Context(), make([]adscodec.ReadRequest, 501))
		code(t, "more than 500", err, adscodec.CodeInvalidSize)
	})
}

// Symbols by handle: opened, written, read and closed with sum commands.
func TestSumHandles(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		d, ctx := dial(t, b), t.Context()
		opened, err := d.SumOpen(ctx, []string{"Main.rw2", "Main.nope", "Main.ro", "Main.rw"})
		if err != nil || len(opened) != 4 {
			t.Fatal(opened, err)
		}
		code(t, "unknown", opened[1].Err, adscodec.CodeSymbolNotFound)
		rw2, ro, rw := opened[0].Handle, opened[2].Handle, opened[3].Handle
		if s := rw2.Symbol(); s.Name != "Main.rw2" || s.Type != "DINT" || s.Size != 4 || rw.Symbol().Comment != "a comment" {
			t.Errorf("%+v, %+v", s, rw.Symbol())
		}
		got, err := d.SumWriteHandles(ctx, []client.HandleWrite{{Handle: rw2, Data: []byte{1, 2, 3, 4}}, {Handle: ro, Data: []byte{9, 9}}, {Handle: rw, Data: []byte{5, 6}}})
		same(t, "write", got, err, res{}, fail(adscodec.CodeInvalidAccess), res{})
		got, err = d.SumReadHandles(ctx, []*client.Handle{rw, ro, rw2})
		same(t, "read", got, err, res{Data: []byte{5, 6}}, res{Data: []byte{1, 0}}, res{Data: []byte{1, 2, 3, 4}})
		got, err = d.SumClose(ctx, []*client.Handle{rw2, nil, ro, rw})
		same(t, "close", got, err, res{}, res{}, res{}, res{})
		if _, err := d.SumWriteHandles(ctx, []client.HandleWrite{{Handle: rw, Data: []byte{0, 0}}}); !errors.Is(err, client.ErrHandleClosed) || !errors.Is(err, client.ErrNotSent) {
			t.Error(err)
		}
		// The device has forgotten them as well.
		got, err = d.SumRead(ctx, []adscodec.ReadRequest{rd(adscodec.GroupValueByHandle, 1, 2), rd(adscodec.GroupValueByHandle, 2, 2), rd(adscodec.GroupValueByHandle, 3, 2)})
		gone := fail(adscodec.CodeSymbolNotFound)
		same(t, "after", got, err, gone, gone, gone)
	})
}
