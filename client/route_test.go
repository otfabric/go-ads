// SPDX-License-Identifier: MIT

package client

import (
	"bytes"
	"errors"
	"reflect"
	"testing"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
)

func TestRoutes(t *testing.T) {
	entries := []adscodec.RouteEntry{
		{Name: "one", NetID: ams.NetID{192, 0, 2, 1, 1, 1}, Address: "192.0.2.1", Transport: 1},
		{Name: "two", NetID: ams.NetID{192, 0, 2, 2, 1, 1}, Address: "two.example", Transport: 1, Flags: adscodec.RouteFlagTemporary},
	}
	for _, end := range []adscodec.ReturnCode{adscodec.CodeNoMoreHandles, adscodec.CodeNotFound, adscodec.CodeAccessDenied} {
		run(t, nil, func(t *testing.T, c *Client, d *device) {
			go func() {
				for i := range uint32(3) {
					h, b := d.next()
					if r, err := adscodec.ParseReadRequest(b); err != nil || h.Command != adscodec.CmdRead || r != (adscodec.ReadRequest{Group: 803, Offset: i, Length: 4096}) {
						t.Errorf("%+v, %v", r, err)
					}
					if i == 2 {
						d.send(answerTo(h), adscodec.AppendResult(nil, end))
						return
					}
					e, _ := entries[i].Append(nil)
					d.send(answerTo(h), counted(e...))
				}
			}()
			got, err := c.Device(plcAddr).Routes(t.Context())
			if end == adscodec.CodeAccessDenied {
				if got != nil || !errors.Is(err, end) {
					t.Error(got, err)
				}
			} else if err != nil || !reflect.DeepEqual(got, entries) {
				t.Errorf("%v: %+v, %v", end, got, err)
			}
		})
	}
}

func TestRoutesInvalidAndEndless(t *testing.T) {
	run(t, nil, func(t *testing.T, c *Client, d *device) {
		e, _ := adscodec.RouteEntry{Name: "a", Address: "b"}.Append(nil)
		go func() {
			h, _ := d.next()
			d.send(answerTo(h), counted(1, 2, 3))
			for range maxRoutes + 1 {
				h, _ := d.next()
				d.send(answerTo(h), counted(e...))
			}
		}()
		dev := c.Device(plcAddr)
		if _, err := dev.Routes(t.Context()); !errors.Is(err, ErrInvalidAnswer) || !errors.Is(err, adscodec.ErrMalformed) {
			t.Error(err)
		}
		if got, err := dev.Routes(t.Context()); got != nil || !errors.Is(err, ErrLimit) {
			t.Error(len(got), err)
		}
	})
}

func TestChangeRoutes(t *testing.T) {
	run(t, nil, func(t *testing.T, c *Client, d *device) {
		dev, ctx := c.Device(plcAddr), t.Context()
		r := adscodec.RouteEntry{Name: "one", NetID: ams.NetID{192, 0, 2, 1, 1, 1}, Address: "192.0.2.1"}
		wire := r
		wire.Transport = adscodec.RouteTransportTCP
		entry, _ := wire.Append(nil)
		for _, code := range []adscodec.ReturnCode{adscodec.CodeOK, adscodec.CodeAccessDenied} {
			for _, s := range []struct {
				group uint32
				data  []byte
				do    func() error
			}{
				{801, entry, func() error { return dev.AddRoute(ctx, r) }},
				{802, []byte("one\x00"), func() error { return dev.RemoveRoute(ctx, "one") }},
			} {
				go func() {
					h, b := d.next()
					if w, err := adscodec.ParseWriteRequest(b); err != nil || h.Command != adscodec.CmdWrite || w.Group != s.group || w.Offset != 0 || !bytes.Equal(w.Data, s.data) {
						t.Errorf("%+v, %v", w, err)
					}
					d.send(answerTo(h), adscodec.AppendResult(nil, code))
				}()
				if err := s.do(); !errors.Is(err, code) && (err != nil || code != adscodec.CodeOK) {
					t.Errorf("%d: %v, want %v", s.group, err, code)
				}
			}
		}
		// Nothing is sent for these: the device would not answer.
		for _, err := range []error{
			dev.AddRoute(ctx, adscodec.RouteEntry{Name: "a"}), dev.AddRoute(ctx, adscodec.RouteEntry{Address: "a"}),
			dev.AddRoute(ctx, adscodec.RouteEntry{Name: "\u00e9", Address: "a"}), dev.RemoveRoute(ctx, ""), dev.RemoveRoute(ctx, "a\x00"),
		} {
			if !errors.Is(err, ErrNotSent) || !errors.Is(err, adscodec.ErrValue) {
				t.Error(err)
			}
		}
	})
}
