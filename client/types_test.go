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
	version, next := counted(7), counted(8)
	good := typeTable(t, adscodec.DataType{Name: "T", Type: "INT", DataType: 2, Size: 2})
	deep := typeTable(t, adscodec.DataType{Name: "D", Type: "INT", DataType: 2, Size: 2, Dimensions: make([]adscodec.Dimension, 4)})
	cycle := typeTable(t, adscodec.DataType{Name: "A", Type: "B", Size: 2}, adscodec.DataType{Name: "B", Type: "A", Size: 2})
	for name, c := range map[string]struct {
		answers [][]byte
		types   int
		err     error
	}{
		"none":            {[][]byte{version, info(0, 0), version}, 0, nil},
		"one":             {[][]byte{version, info(1, len(good)), counted(good...), version}, 1, nil},
		"info":            {[][]byte{version, refused}, 0, adscodec.CodeBusy},
		"short info":      {[][]byte{version, counted(1)}, 0, ErrInvalidAnswer},
		"upload":          {[][]byte{version, info(1, len(good)), refused}, 0, adscodec.CodeBusy},
		"short":           {[][]byte{version, info(1, len(good)), counted(good[:9]...)}, 0, ErrInvalidAnswer},
		"cycle":           {[][]byte{version, info(2, len(cycle)), counted(cycle...)}, 0, ErrInvalidAnswer},
		"too many":        {[][]byte{version, info(3, 10)}, 0, ErrLimit},
		"too much":        {[][]byte{version, info(1, 5000)}, 0, ErrLimit},
		"too deep":        {[][]byte{version, info(1, len(deep)), counted(deep...)}, 0, ErrLimit},
		"wrong count":     {[][]byte{version, info(2, len(good)), counted(good...)}, 0, ErrInvalidAnswer},
		"no version":      {[][]byte{refused}, 0, adscodec.CodeBusy},
		"long version":    {[][]byte{counted()}, 0, ErrInvalidAnswer},
		"changed":         {[][]byte{version, info(1, len(good)), counted(good...), next}, 0, ErrStaleTypes},
		"no last version": {[][]byte{version, info(0, 0), refused}, 0, adscodec.CodeBusy},
	} {
		run(t, []Option{WithLimits(Limits{Types: 2, TypeDepth: 3, FrameData: 4096})}, func(t *testing.T, cl *Client, d *device) {
			go func() {
				for _, a := range c.answers {
					h, _ := d.next()
					d.send(answerTo(h), a)
				}
			}()
			types, err := cl.Device(plcAddr).Types(t.Context())
			if !errors.Is(err, c.err) || (types == nil) != (c.err != nil) {
				t.Errorf("%s: %+v, %v", name, types, err)
			}
			if types != nil && len(types.List()) != c.types {
				t.Errorf("%s: %+v", name, types.List())
			}
		})
	}
}

func TestTyped(t *testing.T) {
	member := func(name string, offset uint32) adscodec.DataType {
		return adscodec.DataType{Name: name, Type: "INT", DataType: 2, Offset: offset, Size: 2}
	}
	table, err := adscodec.NewTypes([]adscodec.DataType{{Name: "S", DataType: 65, Size: 4, Members: []adscodec.DataType{member("a", 0), member("b", 2)}},
		{Name: "Long", DataType: 65, Size: 12, Members: []adscodec.DataType{{Name: "t", Type: "STRING(11)", DataType: 30, Size: 12}}},
		{Name: "Bad", DataType: 65, Size: 4, Members: []adscodec.DataType{member("a", 0), member("a", 2)}}}, adscodec.TypeLimits{Bytes: 11})
	if err != nil {
		t.Fatal(err)
	}
	value := map[string]any{"a": int64(1), "b": int64(-1)}
	for name, c := range map[string]struct {
		typ   string
		size  uint32
		write any
		sent  bool // reading or writing
		err   error
	}{
		"read":           {"S", 4, nil, true, nil},
		"write":          {"S", 4, value, true, nil},
		"write part":     {"S", 4, map[string]any{"a": 1}, false, adscodec.ErrValue},
		"read unknown":   {"X", 4, nil, false, adscodec.ErrUnsupportedType},
		"write unknown":  {"X", 4, value, false, adscodec.ErrUnsupportedType},
		"another size":   {"S", 6, value, false, adscodec.ErrUnsupportedType},
		"read too long":  {"Long", 12, nil, true, ErrLimit},
		"write too long": {"Long", 12, map[string]any{"t": "a"}, false, ErrLimit},
		"invalid member": {"Bad", 4, nil, true, adscodec.ErrMalformed},
	} {
		run(t, nil, func(t *testing.T, cl *Client, d *device) {
			entry, _ := adscodec.Symbol{Name: "x", Type: c.typ, Size: c.size}.Append(nil)
			go func() {
				answers := [][]byte{counted(entry...), counted(1, 0, 0, 0)}
				if c.sent && c.write == nil {
					answers = append(answers, counted(append([]byte{1, 0, 0xFF, 0xFF}, make([]byte, c.size-4)...)...))
				} else if c.sent {
					answers = append(answers, counted(7), ok())
				}
				for i, a := range append(answers, ok()) {
					h, b := d.next()
					if i == 3 && c.sent && c.write != nil && !bytes.HasSuffix(b, []byte{4, 0, 0, 0, 1, 0, 0xFF, 0xFF}) {
						t.Errorf("%s: sent %x", name, b)
					}
					d.send(answerTo(h), a)
				}
			}()
			dev := cl.Device(plcAddr)
			types := &Types{table, *dev, 7}
			var got any
			var err error
			if c.write == nil {
				got, err = dev.ReadTyped(t.Context(), types, "x")
			} else {
				err = dev.WriteTyped(t.Context(), types, "x", c.write)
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
		types := &Types{table, *dev, 7}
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
		dev := cl.Device(plcAddr)
		_, err := dev.ReadTyped(t.Context(), &Types{table, *dev, 7}, "x")
		want(t, err, adscodec.CodeBusy)
	})
}

// A structure can keep its name and size and get other members. Nothing is
// written with a table that may not be the one of the program.
func TestStaleTypes(t *testing.T) {
	table, err := adscodec.NewTypes([]adscodec.DataType{{Name: "S", DataType: 65, Size: 4, Members: []adscodec.DataType{
		{Name: "setpoint", Type: "INT", DataType: 2, Size: 2}, {Name: "limit", Type: "INT", DataType: 2, Offset: 2, Size: 2}}}}, adscodec.TypeLimits{})
	if err != nil {
		t.Fatal(err)
	}
	value := map[string]any{"setpoint": 1, "limit": 2}
	entry, _ := adscodec.Symbol{Name: "x", Type: "S", Size: 4}.Append(nil)
	other := plcAddr
	other.Port++
	for name, c := range map[string]struct {
		types   func(d *Device) *Types
		version []byte // the answer before the write; nil when none is asked for
		err     error
		notSent bool
	}{
		"changed":        {func(d *Device) *Types { return &Types{table, *d, 7} }, counted(8), ErrStaleTypes, true},
		"refused":        {func(d *Device) *Types { return &Types{table, *d, 7} }, []byte{8, 7, 0, 0}, adscodec.CodeBusy, false},
		"another device": {func(d *Device) *Types { return &Types{table, *d.c.Device(other), 7} }, nil, ErrStaleTypes, true},
		"another client": {func(d *Device) *Types { return &Types{table, Device{&Client{}, d.addr}, 7} }, nil, ErrStaleTypes, true},
		"no table":       {func(*Device) *Types { return nil }, nil, ErrStaleTypes, true},
		"the zero value": {func(*Device) *Types { return &Types{} }, nil, ErrStaleTypes, true},
	} {
		run(t, nil, func(t *testing.T, cl *Client, d *device) {
			answers := [][]byte{counted(entry...), counted(1, 0, 0, 0)}
			if c.version != nil {
				answers = append(answers, c.version)
			}
			done := make(chan struct{})
			go func() {
				defer close(done)
				for _, a := range append(answers, ok()) {
					h, b := d.next()
					if h.Command == adscodec.CmdWrite && !bytes.HasPrefix(b, []byte{6, 0xF0, 0, 0}) { // 0xF006 releases the handle
						t.Errorf("%s: wrote %x", name, b)
					}
					d.send(answerTo(h), a)
				}
			}()
			dev := cl.Device(plcAddr)
			err := dev.WriteTyped(t.Context(), c.types(dev), "x", value)
			if !errors.Is(err, c.err) || errors.Is(err, ErrNotSent) != c.notSent {
				t.Errorf("%s: %v", name, err)
			}
			<-done
		})
	}
	run(t, nil, func(t *testing.T, cl *Client, d *device) {
		go func() {
			for _, a := range [][]byte{counted(entry...), counted(1, 0, 0, 0), ok()} {
				h, _ := d.next()
				d.send(answerTo(h), a)
			}
		}()
		_, err := cl.Device(plcAddr).ReadTyped(t.Context(), &Types{table, *cl.Device(other), 7}, "x")
		want(t, err, ErrStaleTypes, ErrNotSent)
	})
}
