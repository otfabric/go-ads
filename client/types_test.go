// SPDX-License-Identifier: MIT

package client

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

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
					if bytes.Equal(a, version) || bytes.Equal(a, next) { // asked for twice
						h, _ = d.next()
						d.send(answerTo(h), a)
					}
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
				// The check before opening comes first.
				answers := [][]byte{counted(7), counted(7), counted(1, 0, 0, 0), counted(entry...)}
				if c.sent && c.write == nil {
					answers = append(answers, counted(append([]byte{1, 0, 0xFF, 0xFF}, make([]byte, c.size-4)...)...))
					if c.err == nil {
						answers = append(answers, counted(7), counted(7)) // the check after reading
					}
				} else if c.sent {
					answers = append(answers, counted(7), counted(7), ok())
				}
				for i, a := range append(answers, ok()) {
					h, b := d.next()
					if i == 6 && c.sent && c.write != nil && !bytes.HasSuffix(b, []byte{4, 0, 0, 0, 1, 0, 0xFF, 0xFF}) {
						t.Errorf("%s: sent %x", name, b)
					}
					d.send(answerTo(h), a)
				}
			}()
			dev := cl.Device(plcAddr)
			types := &Types{table, *dev, Revision{SymbolVersion: 7}}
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
		types := &Types{table, *dev, Revision{SymbolVersion: 7}}
		_, err := dev.ReadTyped(t.Context(), types, "x")
		want(t, err, adscodec.CodeBusy)
		want(t, dev.WriteTyped(t.Context(), types, "x", value), adscodec.CodeBusy)
	})
	run(t, nil, func(t *testing.T, cl *Client, d *device) {
		entry, _ := adscodec.Symbol{Name: "x", Type: "S", Size: 4}.Append(nil)
		go func() {
			for _, a := range [][]byte{counted(7), counted(7), counted(1, 0, 0, 0), counted(entry...), {8, 7, 0, 0}, ok()} {
				h, _ := d.next()
				d.send(answerTo(h), a)
			}
		}()
		dev := cl.Device(plcAddr)
		_, err := dev.ReadTyped(t.Context(), &Types{table, *dev, Revision{SymbolVersion: 7}}, "x")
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
		"changed":        {func(d *Device) *Types { return &Types{table, *d, Revision{SymbolVersion: 7}} }, counted(8), ErrStaleTypes, true},
		"refused":        {func(d *Device) *Types { return &Types{table, *d, Revision{SymbolVersion: 7}} }, []byte{8, 7, 0, 0}, adscodec.CodeBusy, true},
		"invalid":        {func(d *Device) *Types { return &Types{table, *d, Revision{SymbolVersion: 7}} }, counted(1, 2), ErrInvalidAnswer, true},
		"another device": {func(d *Device) *Types { return &Types{table, *d.c.Device(other), Revision{SymbolVersion: 7}} }, nil, ErrStaleTypes, true},
		"another client": {func(d *Device) *Types { return &Types{table, Device{&Client{}, d.addr}, Revision{SymbolVersion: 7}} }, nil, ErrStaleTypes, true},
		"no table":       {func(*Device) *Types { return nil }, nil, ErrStaleTypes, true},
		"the zero value": {func(*Device) *Types { return &Types{} }, nil, ErrStaleTypes, true},
	} {
		run(t, nil, func(t *testing.T, cl *Client, d *device) {
			var answers [][]byte // nothing is sent when the table is from elsewhere
			if c.version != nil {
				answers = [][]byte{counted(7), counted(7), counted(1, 0, 0, 0), counted(entry...), c.version}
				if errors.Is(c.err, ErrStaleTypes) {
					answers = append(answers, c.version)
				}
				answers = append(answers, ok())
			}
			done := make(chan struct{})
			go func() {
				defer close(done)
				for _, a := range answers {
					h, b := d.next()
					if h.Command == adscodec.CmdWrite && !bytes.HasPrefix(b, []byte{6, 0xF0, 0, 0}) { // 0xF006 releases the handle
						t.Errorf("%s: wrote %x", name, b)
					}
					d.send(answerTo(h), a)
				}
			}()
			dev := cl.Device(plcAddr)
			err := dev.WriteTyped(t.Context(), c.types(dev), "x", value)
			if !errors.Is(err, c.err) || errors.Is(err, ErrNotSent) != c.notSent || errors.Is(err, ErrOutcomeUnknown) {
				t.Errorf("%s: %v", name, err)
			}
			<-done
		})
	}
	run(t, nil, func(t *testing.T, cl *Client, d *device) {
		_, err := cl.Device(plcAddr).ReadTyped(t.Context(), &Types{table, *cl.Device(other), Revision{SymbolVersion: 7}}, "x")
		want(t, err, ErrStaleTypes, ErrNotSent)
	})
}

// Whatever fails before the write, the write was not sent. That and the cause
// are all the error says: not that the outcome is unknown.
func TestWriteFailsBeforeIt(t *testing.T) {
	table, err := adscodec.NewTypes(nil, adscodec.TypeLimits{})
	if err != nil {
		t.Fatal(err)
	}
	entry, _ := adscodec.Symbol{Name: "x", Type: "INT", Size: 2}.Append(nil)
	good := [][]byte{counted(1, 0, 0, 0), counted(entry...), counted(7)}
	for stage, text := range []string{"open the symbol", "open the symbol", "check the types"} {
		for _, typed := range []bool{true, false} {
			if stage == 2 && !typed {
				continue // WriteValue has no such request
			}
			for name, answer := range map[string][]byte{"timeout": nil, "refused": {8, 7, 0, 0}, "invalid": counted(1, 2, 3, 4, 5)} {
				if stage == 1 && name == "invalid" || stage == 2 && name == "invalid" {
					answer = counted()
				}
				run(t, []Option{WithRequestTimeout(time.Second)}, func(t *testing.T, cl *Client, d *device) {
					done := make(chan struct{})
					go func() {
						defer close(done)
						for range 2 {
							if typed { // the check before opening
								h, _ := d.next()
								d.send(answerTo(h), counted(7))
							}
						}
						for i := 0; i <= stage; i++ {
							h, _ := d.next()
							if a := good[i]; i < stage {
								d.send(answerTo(h), a)
							} else if answer != nil {
								d.send(answerTo(h), answer)
							}
						}
						if stage > 0 { // the handle is released
							h, b := d.next()
							if !bytes.HasPrefix(b, []byte{6, 0xF0, 0, 0}) {
								t.Errorf("sent %x", b)
							}
							d.send(answerTo(h), ok())
						}
					}()
					dev := cl.Device(plcAddr)
					var err error
					if typed {
						err = dev.WriteTyped(t.Context(), &Types{table, *dev, Revision{SymbolVersion: 7}}, "x", 1)
					} else {
						err = dev.WriteValue(t.Context(), "x", 1)
					}
					if !errors.Is(err, ErrNotSent) || errors.Is(err, ErrOutcomeUnknown) || !strings.Contains(err.Error(), text) {
						t.Errorf("stage %d, %s: %v", stage, name, err)
					}
					code, refused := errors.AsType[adscodec.ReturnCode](err)
					if refused != (name == "refused") || refused && code != adscodec.CodeBusy ||
						errors.Is(err, ErrTimeout) != (name == "timeout") || errors.Is(err, context.DeadlineExceeded) != (name == "timeout") || errors.Is(err, ErrInvalidAnswer) != (name == "invalid") {
						t.Errorf("stage %d, %s: the cause is not in %v", stage, name, err)
					}
					<-done
				})
			}
		}
	}
	// A failure of the write itself keeps its outcome.
	run(t, []Option{WithRequestTimeout(time.Second)}, func(t *testing.T, cl *Client, d *device) {
		go func() {
			for _, a := range slices.Concat([][]byte{counted(7), counted(7)}, good, [][]byte{counted(7), nil, ok()}) {
				h, _ := d.next()
				if a != nil {
					d.send(answerTo(h), a)
				}
			}
		}()
		dev := cl.Device(plcAddr)
		err := dev.WriteTyped(t.Context(), &Types{table, *dev, Revision{SymbolVersion: 7}}, "x", 1)
		if want(t, err, ErrOutcomeUnknown, ErrTimeout); errors.Is(err, ErrNotSent) {
			t.Error(err)
		}
	})
}

// Nothing an application gets from the table can change it.
func TestTypesCannotChange(t *testing.T) {
	table, err := adscodec.NewTypes([]adscodec.DataType{
		{Name: "S", DataType: 65, Size: 4, Members: []adscodec.DataType{{Name: "a", Type: "INT", DataType: 2, Offset: 2, Size: 2}}},
		{Name: "L", Type: "INT", DataType: 2, Size: 4, Dimensions: []adscodec.Dimension{{Length: 2}}},
		{Name: "E", Type: "INT", DataType: 2, Size: 2, Enum: []adscodec.EnumValue{{Name: "On", Value: int64(1)}}},
	}, adscodec.TypeLimits{})
	if err != nil {
		t.Fatal(err)
	}
	types := &Types{table: table}
	before := clone(types.List())
	change := func(e adscodec.DataType) {
		for i := range e.Members {
			e.Members[i].Offset = 0
		}
		for i := range e.Dimensions {
			e.Dimensions[i].Length = 1
		}
		for i := range e.Enum {
			e.Enum[i].Name = "Off"
		}
	}
	for _, e := range types.List() {
		change(e)
		if e, ok := types.Lookup(e.Name); ok {
			change(e)
		}
	}
	if !reflect.DeepEqual(types.List(), before) {
		t.Errorf("%+v, want %+v", types.List(), before)
	}
	if name, ok := types.EnumName("E", 1); !ok || name != "On" {
		t.Error(name)
	}
	if n, err := types.SizeOf("S"); err != nil || n != 4 {
		t.Error(n, err)
	}
	if b, err := types.Encode("L", []int{1, 2}); err != nil || !bytes.Equal(b, []byte{1, 0, 2, 0}) {
		t.Errorf("%x, %v", b, err)
	}
	if v, err := types.Decode("S", []byte{1, 0, 2, 0}); err != nil || !reflect.DeepEqual(v, map[string]any{"a": int64(2)}) {
		t.Error(v, err)
	}
	for _, none := range []*Types{nil, {}} {
		if v, err := none.Decode("INT", []byte{1, 0}); v != int64(1) || none.List() != nil {
			t.Error(v, err)
		}
		if err := none.Check(t.Context()); !errors.Is(err, ErrStaleTypes) {
			t.Error(err)
		}
	}
}
