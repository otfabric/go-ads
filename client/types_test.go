// SPDX-License-Identifier: MIT

package client

import (
	"bytes"
	"errors"
	"reflect"
	"testing"

	"github.com/otfabric/go-ads/adscodec"
)

func typeTable(t *testing.T, types ...adscodec.DataType) []byte {
	t.Helper()
	var b []byte
	var err error
	for _, e := range types {
		if b, err = e.Append(b); err != nil {
			t.Fatal(err)
		}
	}
	return b
}

func TestTypes(t *testing.T) {
	refused := []byte{8, 7, 0, 0}
	info := func(types, size int) []byte {
		return counted(adscodec.UploadInfo{Types: uint32(types), TypeBytes: uint32(size)}.Append(nil)...)
	}
	good := typeTable(t, adscodec.DataType{Name: "T", Type: "INT", DataType: 2, Size: 2})
	deep := typeTable(t, adscodec.DataType{Name: "D", Type: "INT", DataType: 2, Size: 2, Dimensions: make([]adscodec.Dimension, 4)})
	cycle := typeTable(t, adscodec.DataType{Name: "A", Type: "B", Size: 2}, adscodec.DataType{Name: "B", Type: "A", Size: 2})
	for name, c := range map[string]struct {
		answers [][]byte
		types   int
		err     error
	}{
		"none":        {[][]byte{info(0, 0)}, 0, nil},
		"one":         {[][]byte{info(1, len(good)), counted(good...)}, 1, nil},
		"info":        {[][]byte{refused}, 0, adscodec.CodeBusy},
		"short info":  {[][]byte{counted(1)}, 0, ErrInvalidAnswer},
		"upload":      {[][]byte{info(1, len(good)), refused}, 0, adscodec.CodeBusy},
		"short":       {[][]byte{info(1, len(good)), counted(good[:9]...)}, 0, ErrInvalidAnswer},
		"cycle":       {[][]byte{info(2, len(cycle)), counted(cycle...)}, 0, ErrInvalidAnswer},
		"too many":    {[][]byte{info(3, 10)}, 0, ErrLimit},
		"too much":    {[][]byte{info(1, 5000)}, 0, ErrLimit},
		"too deep":    {[][]byte{info(1, len(deep)), counted(deep...)}, 0, ErrLimit},
		"wrong count": {[][]byte{info(2, len(good)), counted(good...)}, 0, ErrInvalidAnswer},
	} {
		run(t, []Option{WithLimits(Limits{Types: 2, TypeDepth: 3, FrameData: 4096})}, func(t *testing.T, cl *Client, d *device) {
			go func() {
				for _, a := range c.answers {
					h, _ := d.next()
					d.send(answerTo(h), a)
				}
			}()
			types, err := cl.Device(plcAddr).Types(t.Context())
			if !errors.Is(err, c.err) || (types == nil) != (c.err != nil) || len(types.List()) != c.types {
				t.Errorf("%s: %+v, %v", name, types, err)
			}
		})
	}
}

func TestTyped(t *testing.T) {
	member := func(name string, offset uint32) adscodec.DataType {
		return adscodec.DataType{Name: name, Type: "INT", DataType: 2, Offset: offset, Size: 2}
	}
	types, err := adscodec.NewTypes([]adscodec.DataType{{Name: "S", DataType: 65, Size: 4, Members: []adscodec.DataType{member("a", 0), member("b", 2)}},
		{Name: "Bad", DataType: 65, Size: 4, Members: []adscodec.DataType{member("a", 0), member("a", 2)}}}, adscodec.TypeLimits{})
	if err != nil {
		t.Fatal(err)
	}
	value := map[string]any{"a": int64(1), "b": int64(-1)}
	for name, c := range map[string]struct {
		typ   string
		size  uint32
		write any
		types *adscodec.Types
		sent  bool // reading or writing
		err   error
	}{
		"read":           {"S", 4, nil, types, true, nil},
		"write":          {"S", 4, value, types, true, nil},
		"write part":     {"S", 4, map[string]any{"a": 1}, types, false, adscodec.ErrValue},
		"read unknown":   {"X", 4, nil, types, false, adscodec.ErrUnsupportedType},
		"write unknown":  {"X", 4, value, types, false, adscodec.ErrUnsupportedType},
		"another size":   {"S", 6, value, types, false, adscodec.ErrUnsupportedType},
		"without types":  {"S", 4, value, nil, false, adscodec.ErrUnsupportedType},
		"invalid member": {"Bad", 4, nil, types, true, adscodec.ErrMalformed},
	} {
		run(t, nil, func(t *testing.T, cl *Client, d *device) {
			entry, _ := adscodec.Symbol{Name: "x", Type: c.typ, Size: c.size}.Append(nil)
			go func() {
				answers := [][]byte{counted(entry...), counted(1, 0, 0, 0)}
				if c.sent && c.write == nil {
					answers = append(answers, counted(1, 0, 0xFF, 0xFF))
				} else if c.sent {
					answers = append(answers, ok())
				}
				for i, a := range append(answers, ok()) {
					h, b := d.next()
					if i == 2 && c.sent && c.write != nil && !bytes.HasSuffix(b, []byte{4, 0, 0, 0, 1, 0, 0xFF, 0xFF}) {
						t.Errorf("%s: sent %x", name, b)
					}
					d.send(answerTo(h), a)
				}
			}()
			dev := cl.Device(plcAddr)
			var got any
			var err error
			if c.write == nil {
				got, err = dev.ReadTyped(t.Context(), c.types, "x")
			} else {
				err = dev.WriteTyped(t.Context(), c.types, "x", c.write)
			}
			if !errors.Is(err, c.err) || !c.sent && !errors.Is(err, ErrNotSent) || c.err == nil && c.write == nil && !reflect.DeepEqual(got, value) {
				t.Errorf("%s: %v, %v", name, got, err)
			}
			if n := cl.Stats().Handles; n != 0 {
				t.Errorf("%s: %d handles", name, n)
			}
		})
	}
	run(t, nil, func(t *testing.T, cl *Client, d *device) {
		go func() {
			for range 2 {
				h, _ := d.next()
				d.send(answerTo(h), []byte{8, 7, 0, 0})
			}
		}()
		dev := cl.Device(plcAddr)
		_, err := dev.ReadTyped(t.Context(), types, "x")
		want(t, err, adscodec.CodeBusy)
		want(t, dev.WriteTyped(t.Context(), types, "x", value), adscodec.CodeBusy)
	})
	run(t, nil, func(t *testing.T, cl *Client, d *device) {
		entry, _ := adscodec.Symbol{Name: "x", Type: "S", Size: 4}.Append(nil)
		go func() {
			for _, a := range [][]byte{counted(entry...), counted(1, 0, 0, 0), {8, 7, 0, 0}, ok()} {
				h, _ := d.next()
				d.send(answerTo(h), a)
			}
		}()
		_, err := cl.Device(plcAddr).ReadTyped(t.Context(), types, "x")
		want(t, err, adscodec.CodeBusy)
	})
}
