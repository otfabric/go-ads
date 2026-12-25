// SPDX-License-Identifier: MIT

package client

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
)

func sumItem(code adscodec.ReturnCode, data []byte) adscodec.SumResult {
	return adscodec.SumResult{Code: code, Data: data}
}

func entry(t *testing.T, name string) []byte {
	t.Helper()
	b, err := adscodec.Symbol{Group: 0x4020, Size: 2, Type: "INT", Name: name}.Append(nil)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func number(n uint32) []byte { return binary.LittleEndian.AppendUint32(nil, n) }

// both answers a sum read-write: a code and a length for each item, then the
// data. codes answers a sum write.
func both(items ...adscodec.SumResult) []byte {
	var head, data []byte
	for _, r := range items {
		head = append(append(head, number(uint32(r.Code))...), number(uint32(len(r.Data)))...)
		data = append(data, r.Data...)
	}
	return counted(append(head, data...)...)
}

func codes(list ...uint32) []byte {
	var b []byte
	for _, c := range list {
		b = append(b, number(c)...)
	}
	return counted(b...)
}

// step is a request the device expects, and its answer.
type step struct {
	group  uint32 // of the sum command
	items  []adscodec.ReadWriteRequest
	answer []byte
}

func gets(group uint32, length uint32, names ...string) (out []adscodec.ReadWriteRequest) {
	for _, n := range names {
		out = append(out, adscodec.ReadWriteRequest{Group: group, ReadLength: length, Data: append([]byte(n), 0)})
	}
	return out
}

func releases(handles ...uint32) (out []adscodec.ReadWriteRequest) {
	for _, h := range handles {
		out = append(out, adscodec.ReadWriteRequest{Group: adscodec.GroupReleaseHandle, Data: number(h)})
	}
	return out
}

// play checks the requests against the steps, in order, and answers them.
func (d *device) play(steps ...step) (done <-chan struct{}) {
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		for i, s := range steps {
			h, b := d.next()
			r, err := adscodec.ParseReadWriteRequest(b)
			if err != nil || r.Group != s.group || int(r.Offset) != len(s.items) {
				d.t.Errorf("request %d: %+v, %v; want %#x with %d items", i, r, err, s.group, len(s.items))
			}
			var data []byte
			if s.group == adscodec.GroupSumWrite {
				var items []adscodec.WriteRequest
				for _, w := range s.items {
					items = append(items, adscodec.WriteRequest{Group: w.Group, Offset: w.Offset, Data: w.Data})
				}
				data, err = adscodec.AppendSumWriteRequest(nil, items)
			} else {
				data, err = adscodec.AppendSumReadWriteRequest(nil, s.items)
			}
			if err != nil || !bytes.Equal(r.Data, data) {
				d.t.Errorf("request %d: %x, want %x, %v", i, r.Data, data, err)
			}
			d.send(answerTo(h), s.answer)
		}
	}()
	return ended
}

func TestSumOpen(t *testing.T) {
	run(t, nil, func(t *testing.T, c *Client, d *device) {
		dev, ctx := c.Device(plcAddr), t.Context()
		done := d.play(
			step{adscodec.GroupSumReadWrite, gets(adscodec.GroupHandleByName, 4, "a", "no", "short", "gone", "bad", "b"),
				both(sumItem(0, number(11)), sumItem(adscodec.CodeSymbolNotFound, nil), sumItem(0, []byte{1}), sumItem(0, number(12)), sumItem(0, number(13)), sumItem(0, number(14)))},
			step{adscodec.GroupSumReadWrite, gets(adscodec.GroupInfoByNameEx, maxSymbolEntry, "a", "gone", "bad", "b"),
				both(sumItem(0, entry(t, "a")), sumItem(adscodec.CodeSymbolNotFound, nil), sumItem(0, []byte{1, 2}), sumItem(0, entry(t, "b")))},
			// The handles without an entry are of no use to the caller.
			step{adscodec.GroupSumWrite, releases(12, 13), codes(0, 0)},
		)
		got, err := dev.SumOpen(ctx, []string{"a", "no", "short", "gone", "bad", "b"})
		if err != nil || len(got) != 6 {
			t.Fatal(got, err)
		}
		<-done
		for i, target := range []error{nil, adscodec.CodeSymbolNotFound, ErrInvalidAnswer, adscodec.CodeSymbolNotFound, ErrInvalidAnswer, nil} {
			if !errors.Is(got[i].Err, target) || (got[i].Handle == nil) != (target != nil) {
				t.Errorf("%d: %+v, want %v", i, got[i], target)
			}
		}
		a, b := got[0].Handle, got[5].Handle
		if a.handle != 11 || a.Symbol().Name != "a" || b.handle != 14 || b.Symbol().Name != "b" || c.Stats().Handles != 2 {
			t.Errorf("%+v, %+v, %+v", a, b, c.Stats())
		}

		// A handle that became invalid stops its own item, not the others.
		done = d.play(step{adscodec.GroupSumWrite, []adscodec.ReadWriteRequest{
			{Group: adscodec.GroupValueByHandle, Offset: 14, Data: []byte{1, 2}}, {Group: adscodec.GroupValueByHandle, Offset: 11, Data: []byte{3, 4}}},
			codes(uint32(adscodec.CodeSymbolVersionInvalid), 0)})
		w, err := dev.SumWriteHandles(ctx, []HandleWrite{{b, []byte{1, 2}}, {a, []byte{3, 4}}})
		<-done
		if err != nil || len(w) != 2 || w[0].Code != adscodec.CodeSymbolVersionInvalid || w[1].Err() != nil {
			t.Error(w, err)
		}

		// One command, for what is still open. nil and a second time are nothing.
		done = d.play(step{adscodec.GroupSumWrite, releases(14, 11), codes(uint32(adscodec.CodeSymbolVersionInvalid), 0)})
		w, err = dev.SumClose(ctx, []*Handle{nil, b, a, b})
		<-done
		if err != nil || len(w) != 4 || w[0].Err() != nil || w[1].Code != adscodec.CodeSymbolVersionInvalid || w[2].Err() != nil || w[3].Err() != nil {
			t.Error(w, err)
		}
		if w, err = dev.SumClose(ctx, []*Handle{a, b}); err != nil || len(w) != 2 {
			t.Error(w, err)
		}
		if n := c.Stats().Handles; n != 0 {
			t.Errorf("%d handles still counted", n)
		}
	})
}

func TestSumOpenFails(t *testing.T) {
	run(t, []Option{WithLimits(Limits{SumItems: 3, Handles: 4})}, func(t *testing.T, c *Client, d *device) {
		dev, ctx := c.Device(plcAddr), t.Context()
		first := step{adscodec.GroupSumReadWrite, gets(adscodec.GroupHandleByName, 4, "a", "b"), both(sumItem(0, number(1)), sumItem(0, number(2)))}
		second := step{adscodec.GroupSumReadWrite, gets(adscodec.GroupInfoByNameEx, maxSymbolEntry, "a", "b"), number(0x701)}
		for _, s := range []struct {
			name  string
			names []string
			steps []step
			want  []error
		}{
			{"no names", nil, nil, nil},
			{"empty name", []string{"a", ""}, nil, []error{ErrNotSent}},
			{"too many items", []string{"a", "b", "c", "d"}, nil, []error{ErrNotSent, ErrLimit}},
			{"too many handles", []string{"a", "b", "c", "d", "e"}, nil, []error{ErrNotSent, ErrLimit}},
			{"no sum commands", []string{"a", "b"}, []step{{first.group, first.items, number(0x701)}}, []error{adscodec.CodeServiceNotSupported}},
			{"no entries", []string{"a", "b"}, []step{first, second, {adscodec.GroupSumWrite, releases(1, 2), codes(0, 0)}}, []error{adscodec.CodeServiceNotSupported}},
			{"no entries, no release", []string{"a", "b"}, []step{first, second, {adscodec.GroupSumWrite, releases(1, 2), codes(0, 0x710)}}, []error{adscodec.CodeServiceNotSupported}},
			{"no entries, no answer to the release", []string{"a", "b"}, []step{first, second, {adscodec.GroupSumWrite, releases(1, 2), number(0x701)}}, []error{adscodec.CodeServiceNotSupported}},
		} {
			done := d.play(s.steps...)
			got, err := dev.SumOpen(ctx, s.names)
			<-done
			if len(got) != 0 || (err == nil) != (s.want == nil) {
				t.Errorf("%s: %v, %v", s.name, got, err)
			}
			want(t, err, s.want...)
			if n := c.Stats().Handles; n != 0 {
				t.Errorf("%s: %d handles still counted", s.name, n)
			}
		}
	})
}

// The entry is read after the handle. The other way round, an online change in
// between gives a valid handle with the type the symbol had before it: a DINT
// written to what is a REAL now.
func TestOpenOrder(t *testing.T) {
	run(t, nil, func(t *testing.T, c *Client, d *device) {
		sent := make(chan []byte, 1)
		go func() {
			typ := "DINT"
			for {
				h, b := d.next()
				if h.Command == adscodec.CmdRead { // the symbol version, which does not show the change
					d.send(answerTo(h), counted(7))
					continue
				}
				if h.Command == adscodec.CmdWrite {
					if bytes.HasPrefix(b, number(adscodec.GroupValueByHandle)) {
						sent <- b[12:]
						d.send(answerTo(h), ok())
						continue
					}
					d.send(answerTo(h), ok()) // the release
					return
				}
				r, _ := adscodec.ParseReadWriteRequest(b)
				if r.Group == adscodec.GroupHandleByName {
					d.send(answerTo(h), counted(1, 0, 0, 0))
				} else {
					e, _ := adscodec.Symbol{Name: "x", Type: typ, Size: 4}.Append(nil)
					d.send(answerTo(h), counted(e...))
				}
				typ = "REAL" // the program changes after the request for the handle
			}
		}()
		if err := c.Device(plcAddr).WriteValue(t.Context(), "x", 1); err != nil {
			t.Fatal(err)
		}
		if b := <-sent; !bytes.Equal(b, []byte{0, 0, 0x80, 0x3F}) {
			t.Errorf("wrote %x", b)
		}
	})
}

// ErrNoHandle is there when the device refused the handle, and not when it gave
// one and refused the entry.
func TestErrNoHandle(t *testing.T) {
	run(t, nil, func(t *testing.T, c *Client, d *device) {
		dev, ctx := c.Device(plcAddr), t.Context()
		answers := func(all ...[]byte) {
			go func() {
				for _, a := range all {
					h, _ := d.next()
					d.send(answerTo(h), a)
				}
			}()
		}
		refused := number(0x702)
		check := func(name string, err error, noHandle bool) {
			t.Helper()
			if !errors.Is(err, adscodec.CodeInvalidIndexGroup) || errors.Is(err, ErrNoHandle) != noHandle {
				t.Errorf("%s: %v", name, err)
			}
			if n := c.Stats().Handles; n != 0 {
				t.Errorf("%s: %d handles still counted", name, n)
			}
		}
		answers(refused)
		_, err := dev.Open(ctx, "a")
		check("handle", err, true)
		answers(counted(7), counted(7), refused)
		check("handle for a write", dev.WriteValue(ctx, "a", 1), true)
		answers(counted(1, 0, 0, 0), refused, ok())
		_, err = dev.Open(ctx, "a")
		check("entry", err, false)
		answers(refused)
		_, err = dev.SumOpen(ctx, []string{"a"})
		check("sum, handles", err, true)

		get := step{adscodec.GroupSumReadWrite, gets(adscodec.GroupHandleByName, 4, "a", "b"), both(sumItem(0, number(1)), sumItem(adscodec.CodeInvalidIndexGroup, nil))}
		info := step{adscodec.GroupSumReadWrite, gets(adscodec.GroupInfoByNameEx, maxSymbolEntry, "a"), refused}
		release := step{adscodec.GroupSumWrite, releases(1), codes(0)}
		done := d.play(get, info, release)
		_, err = dev.SumOpen(ctx, []string{"a", "b"})
		<-done
		check("sum, entries", err, false)
		info.answer = both(sumItem(adscodec.CodeInvalidIndexGroup, nil))
		done = d.play(get, info, release)
		got, err := dev.SumOpen(ctx, []string{"a", "b"})
		<-done
		if err != nil || len(got) != 2 {
			t.Fatal(got, err)
		}
		check("sum, one entry", got[0].Err, false)
		check("sum, one handle", got[1].Err, true)

		// No answer says nothing about handles.
		ended, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := dev.Open(ended, "a"); err == nil || errors.Is(err, ErrNoHandle) {
			t.Error(err)
		}
	})
}

// Nothing is sent when one of the handles cannot be used, and the others stay
// usable.
func TestSumHandlesRefused(t *testing.T) {
	run(t, []Option{WithLimits(Limits{SumItems: 2})}, func(t *testing.T, c *Client, d *device) {
		dev, ctx := c.Device(plcAddr), t.Context()
		handle := func(dev *Device) *Handle {
			c.takeHandles(1)
			return &Handle{d: dev, handle: 7}
		}
		good, closed := handle(dev), handle(dev)
		closed.closed = true
		for name, s := range map[string]struct {
			bad  *Handle
			want error
		}{
			"nil":            {nil, ErrHandleClosed},
			"closed":         {closed, ErrHandleClosed},
			"another device": {handle(c.Device(ams.Addr{Port: 1})), ErrNotSent},
			"another client": {handle(&Device{&Client{}, plcAddr}), ErrNotSent},
		} {
			t.Log(name)
			_, err := dev.SumWriteHandles(ctx, []HandleWrite{{good, []byte{1}}, {s.bad, []byte{2}}})
			want(t, err, ErrNotSent, s.want)
			_, err = dev.SumReadHandles(ctx, []*Handle{good, s.bad})
			want(t, err, ErrNotSent, s.want)
			if s.bad != nil && s.bad != closed {
				_, err = dev.SumClose(ctx, []*Handle{good, s.bad})
				want(t, err, ErrNotSent)
			}
		}
		_, err := dev.SumClose(ctx, []*Handle{good, good, good})
		want(t, err, ErrNotSent, ErrLimit)
		if good.active != 0 || good.closed || c.Stats().Requests != 0 {
			t.Errorf("%d operations, closed %v, %d requests", good.active, good.closed, c.Stats().Requests)
		}
		c.releaseHandles(4)
	})
}

// SumClose waits for the operations of the handles, or gives up without a
// release.
func TestSumCloseWaits(t *testing.T) {
	run(t, nil, func(t *testing.T, c *Client, d *device) {
		dev := c.Device(plcAddr)
		for _, giveUp := range []bool{false, true} {
			idle, busy := &Handle{d: dev, handle: 1}, &Handle{d: dev, handle: 2}
			c.takeHandles(2)
			end, err := busy.use()
			if err != nil {
				t.Fatal(err)
			}
			synctest.Wait() // a request is counted after it was sent
			before := c.Stats().Requests
			ctx, cancel := context.WithCancel(t.Context())
			closed := make(chan error, 1)
			go func() { _, err := dev.SumClose(ctx, []*Handle{idle, busy}); closed <- err }()
			synctest.Wait()
			if n := c.Stats().Requests; n != before {
				t.Error("released in use")
			}
			if giveUp {
				cancel()
				want(t, <-closed, ErrNotSent, context.Canceled)
				end()
			} else {
				done := d.play(step{adscodec.GroupSumWrite, releases(1, 2), codes(0, 0)})
				end()
				<-done
				if err := <-closed; err != nil {
					t.Error(err)
				}
			}
			cancel()
			if n := c.Stats().Handles; n != 0 {
				t.Errorf("%d handles still counted", n)
			}
		}
	})
}
