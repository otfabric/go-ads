// SPDX-License-Identifier: MIT

package client

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/otfabric/go-ads/adscodec"
)

func TestSum(t *testing.T) {
	run(t, nil, func(t *testing.T, c *Client, d *device) {
		dev, ctx := c.Device(plcAddr), t.Context()
		for _, s := range []struct {
			name, request string
			answer        []byte
			do            func() ([]adscodec.SumResult, error)
			want          []adscodec.SumResult
		}{
			{"read", "80f00000 02000000 0b000000 18000000" + "20400000 01000000 01000000" + "20400000 05000000 02000000",
				[]byte{0, 0, 0, 0, 3, 7, 0, 0, 7, 0, 0},
				func() ([]adscodec.SumResult, error) {
					return dev.SumRead(ctx, []adscodec.ReadRequest{{Group: 0x4020, Offset: 1, Length: 1}, {Group: 0x4020, Offset: 5, Length: 2}})
				},
				[]adscodec.SumResult{{Data: []byte{7}}, {Code: adscodec.CodeInvalidIndexOffset}}},
			{"read with lengths", "83f00000 02000000 13000000 18000000" + "20400000 01000000 01000000" + "20400000 05000000 02000000",
				[]byte{0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 7, 8, 0},
				func() ([]adscodec.SumResult, error) {
					return dev.SumReadEx(ctx, []adscodec.ReadRequest{{Group: 0x4020, Offset: 1, Length: 1}, {Group: 0x4020, Offset: 5, Length: 2}})
				},
				[]adscodec.SumResult{{Data: []byte{7}}, {Data: []byte{8}}}},
			{"read what is there", "84f00000 02000000 13000000 18000000" + "20400000 01000000 01000000" + "20400000 05000000 02000000",
				[]byte{0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 7, 8},
				func() ([]adscodec.SumResult, error) {
					return dev.SumReadEx2(ctx, []adscodec.ReadRequest{{Group: 0x4020, Offset: 1, Length: 1}, {Group: 0x4020, Offset: 5, Length: 2}})
				},
				[]adscodec.SumResult{{Data: []byte{7}}, {Data: []byte{8}}}},
			{"write", "81f00000 02000000 08000000 1b000000" + "20400000 01000000 01000000" + "20400000 05000000 02000000" + "09 0102",
				[]byte{4, 7, 0, 0, 0, 0, 0, 0},
				func() ([]adscodec.SumResult, error) {
					return dev.SumWrite(ctx, []adscodec.WriteRequest{{Group: 0x4020, Offset: 1, Data: []byte{9}}, {Group: 0x4020, Offset: 5, Data: []byte{1, 2}}})
				},
				[]adscodec.SumResult{{Code: adscodec.CodeInvalidAccess}, {}}},
			{"read-write", "82f00000 01000000 0c000000 12000000" + "03f00000 00000000 04000000 02000000" + "6100",
				[]byte{0, 0, 0, 0, 2, 0, 0, 0, 5, 6},
				func() ([]adscodec.SumResult, error) {
					return dev.SumReadWrite(ctx, []adscodec.ReadWriteRequest{{Group: 0xF003, ReadLength: 4, Data: []byte("a\x00")}})
				},
				[]adscodec.SumResult{{Data: []byte{5, 6}}}},
		} {
			go func() {
				h, b := d.next()
				if want, _ := hex.DecodeString(strings.ReplaceAll(s.request, " ", "")); h.Command != adscodec.CmdReadWrite || !bytes.Equal(b, want) {
					t.Errorf("%s: command %d, %x", s.name, h.Command, b)
				}
				d.send(answerTo(h), counted(s.answer...))
			}()
			if got, err := s.do(); err != nil || !reflect.DeepEqual(got, s.want) {
				t.Errorf("%s: %v, %v", s.name, got, err)
			}
		}
	})
}

// calls has every sum command with n items.
func sumCalls(ctx context.Context, dev *Device, n int) map[string]func() ([]adscodec.SumResult, error) {
	return map[string]func() ([]adscodec.SumResult, error){
		"read":               func() ([]adscodec.SumResult, error) { return dev.SumRead(ctx, make([]adscodec.ReadRequest, n)) },
		"read with lengths":  func() ([]adscodec.SumResult, error) { return dev.SumReadEx(ctx, make([]adscodec.ReadRequest, n)) },
		"read what is there": func() ([]adscodec.SumResult, error) { return dev.SumReadEx2(ctx, make([]adscodec.ReadRequest, n)) },
		"write":              func() ([]adscodec.SumResult, error) { return dev.SumWrite(ctx, make([]adscodec.WriteRequest, n)) },
		"read-write": func() ([]adscodec.SumResult, error) {
			return dev.SumReadWrite(ctx, make([]adscodec.ReadWriteRequest, n))
		},
	}
}

func TestSumErrors(t *testing.T) {
	run(t, []Option{WithLimits(Limits{SumItems: 3, FrameData: 1000})}, func(t *testing.T, c *Client, d *device) {
		dev, ctx := c.Device(plcAddr), t.Context()
		for name, do := range sumCalls(ctx, dev, 0) { // nothing is sent: the device does not answer
			if got, err := do(); got != nil || err != nil {
				t.Errorf("%s of nothing: %v, %v", name, got, err)
			}
		}
		refused := sumCalls(ctx, dev, 4)
		refused["answer too long"] = func() ([]adscodec.SumResult, error) {
			return dev.SumRead(ctx, []adscodec.ReadRequest{{Length: 1<<32 - 1}, {Length: 9}})
		}
		refused["request too long"] = func() ([]adscodec.SumResult, error) {
			return dev.SumWrite(ctx, []adscodec.WriteRequest{{Data: make([]byte, 973)}})
		}
		for name, do := range refused {
			_, err := do()
			if !errors.Is(err, ErrLimit) || !errors.Is(err, ErrNotSent) {
				t.Errorf("%s: %v", name, err)
			}
		}
		answers := func(answer []byte, targets ...error) {
			t.Helper()
			for name, do := range sumCalls(ctx, dev, 2) {
				go func() { h, _ := d.next(); d.send(answerTo(h), answer) }()
				got, err := do()
				if got != nil {
					t.Errorf("%s: %v", name, got)
				}
				want(t, err, targets...)
			}
		}
		answers(counted(0, 0, 0, 0), ErrInvalidAnswer, ErrOutcomeUnknown) // one result for two items
		answers(ok(1), ErrInvalidAnswer, ErrOutcomeUnknown)               // no length
		answers([]byte{1, 7, 0, 0, 0, 0, 0, 0}, adscodec.CodeServiceNotSupported)
		if s := c.Stats(); s.Malformed != 10 || c.Err() != nil {
			t.Errorf("%+v, %v", s, c.Err())
		}
	})
}

// SumReadAll sends the items in as few commands as the limits allow, in order.
func TestSumReadAll(t *testing.T) {
	const frame = 100
	run(t, []Option{WithLimits(Limits{SumItems: 5, FrameData: frame})}, func(t *testing.T, c *Client, d *device) {
		dev, ctx := c.Device(plcAddr), t.Context()
		lengths := func(n ...uint32) (items []adscodec.ReadRequest) {
			for i, l := range n {
				items = append(items, adscodec.ReadRequest{Group: 1, Offset: uint32(i), Length: l})
			}
			return items
		}
		for name, s := range map[string]struct {
			items []adscodec.ReadRequest
			want  []uint32 // items of each command
		}{
			"none":               {nil, nil},
			"one command":        {lengths(1, 1, 1, 1, 1), []uint32{5}},
			"too many items":     {lengths(1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1), []uint32{5, 5, 1}},
			"long answers":       {lengths(40, 44, 40, 45, 88), []uint32{2, 1, 1, 1}},
			"the longest answer": {lengths(frame-12, 0), []uint32{1, 1}},
		} {
			go func() {
				for _, n := range s.want {
					h, b := d.next()
					r, err := adscodec.ParseReadWriteRequest(b)
					if err != nil || r.Group != adscodec.GroupSumRead || r.Offset != n {
						t.Errorf("%s: %+v, %v; want %d items", name, r, err, n)
						return
					}
					reads, _ := adscodec.ParseSumReadRequest(r.Data, n)
					answer := make([]byte, 4*n)
					for _, i := range reads {
						answer = append(answer, bytes.Repeat([]byte{byte(i.Offset)}, int(i.Length))...)
					}
					d.send(answerTo(h), counted(answer...))
				}
			}()
			got, err := dev.SumReadAll(ctx, s.items)
			if err != nil || len(got) != len(s.items) {
				t.Errorf("%s: %d results, %v", name, len(got), err)
			}
			for i, r := range got {
				if want := bytes.Repeat([]byte{byte(i)}, int(s.items[i].Length)); r.Err() != nil || !bytes.Equal(r.Data, want) {
					t.Errorf("%s, item %d: %v", name, i, r)
				}
			}
		}
		synctest.Wait() // the writer counts a request behind its answer
		sent := c.Stats().Requests
		_, err := dev.SumReadAll(ctx, lengths(1, frame-11))
		if !errors.Is(err, ErrLimit) || !errors.Is(err, ErrNotSent) || c.Stats().Requests != sent {
			t.Error(err)
		}
		go func() {
			h, _ := d.next()
			d.send(answerTo(h), counted(make([]byte, 5*5)...))
			h, _ = d.next()
			d.send(answerTo(h), codeOnly(adscodec.CodeBusy))
		}()
		if got, err := dev.SumReadAll(ctx, lengths(1, 1, 1, 1, 1, 1)); got != nil || !errors.Is(err, adscodec.CodeBusy) {
			t.Error(got, err)
		}
	})
}
