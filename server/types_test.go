// SPDX-License-Identifier: MIT

package server_test

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/server"
)

func TestTypes(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		d, ctx := dial(t, b), t.Context()
		if types, err := d.Types(ctx); err != nil || len(types.List()) != 0 {
			t.Errorf("%+v, %v", types, err)
		}
		state := adscodec.DataType{Name: "E_State", Type: "INT", DataType: 2, Size: 2, Enum: []adscodec.EnumValue{{Name: "Off", Value: 0}, {Name: "On", Value: 1}}}
		motor := adscodec.DataType{Name: "ST_Motor", DataType: 65, Size: 8, Members: []adscodec.DataType{
			{Name: "state", Type: "E_State", DataType: 2, Size: 2}, {Name: "speed", Type: "REAL", DataType: 4, Offset: 4, Size: 4}}}
		motors := adscodec.DataType{Name: "ARRAY [1..2] OF ST_Motor", Type: "ST_Motor", DataType: 65, Size: 16, Dimensions: []adscodec.Dimension{{Lower: 1, Length: 2}}}
		if err := b.AddTypes(state, motor); err != nil {
			t.Fatal(err)
		}
		if err := b.AddTypes(motors); err != nil {
			t.Fatal(err)
		}
		motor.Members[0].Name = "changed" // the server has a copy
		for _, s := range []server.Symbol{{Name: "T.motors", Type: motors.Name, Writable: true}, {Name: "T.state", Type: "E_State"}} {
			if err := b.AddSymbol(s); err != nil {
				t.Fatal(err)
			}
		}
		types, err := d.Types(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if e, ok := types.Lookup("ST_Motor"); len(types.List()) != 3 || !ok || e.Members[0].Name != "state" || e.Flags != adscodec.TypeFlagDataType {
			t.Errorf("%+v", types.List())
		}
		if err := d.WriteTyped(ctx, types, "T.motors", []any{map[string]any{"state": "On", "speed": 1.5}, map[string]any{"state": 0, "speed": 0}}); err != nil {
			t.Fatal(err)
		}
		want := []any{map[string]any{"state": int64(1), "speed": 1.5}, map[string]any{"state": int64(0), "speed": 0.0}}
		if v, err := d.ReadTyped(ctx, types, "T.motors"); err != nil || !reflect.DeepEqual(v, want) {
			t.Errorf("%v, %v", v, err)
		}
		if s, err := d.Symbol(ctx, "T.state"); err != nil || s.DataType != 2 || s.Size != 2 {
			t.Errorf("%+v, %v", s, err)
		}
		code(t, "read-only", d.WriteTyped(ctx, types, "T.state", "On"), adscodec.CodeInvalidAccess)

		// The server changes: the table is not used for a write any more.
		if err := types.Check(ctx); err != nil {
			t.Error(err)
		}
		if err := b.AddTypes(adscodec.DataType{Name: "T_New", Type: "INT", DataType: 2, Size: 2}); err != nil {
			t.Fatal(err)
		}
		if err := d.WriteTyped(ctx, types, "T.motors", want); !errors.Is(err, client.ErrStaleTypes) || !errors.Is(err, client.ErrNotSent) {
			t.Error(err)
		}
		if types, err = d.Types(ctx); err != nil {
			t.Fatal(err)
		}
		if err := d.WriteTyped(ctx, types, "T.motors", want); err != nil {
			t.Error(err)
		}

		raw, err := d.ReadWrite(ctx, adscodec.GroupTypeByName, 0, 4096, []byte("e_state\x00"))
		if err != nil {
			t.Fatal(err)
		}
		if e, _, err := adscodec.ParseDataType(raw); err != nil || e.Name != "E_State" || len(e.Enum) != 2 {
			t.Errorf("%+v, %v", e, err)
		}
		_, err = d.ReadWrite(ctx, adscodec.GroupTypeByName, 0, 4096, []byte("nope\x00"))
		code(t, "unknown type", err, adscodec.CodeSymbolNotFound)
	})
}

func TestMembers(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		in := adscodec.DataType{Name: "in", DataType: 65, Size: 4, Members: []adscodec.DataType{{Name: "a", Type: "INT", DataType: 2, Size: 2}, {Name: "b", Type: "INT", Comment: "the b", DataType: 2, Offset: 2, Size: 2}}}
		if err := b.AddTypes(in, adscodec.DataType{Name: "alias", Type: "in", DataType: 65, Size: 4},
			adscodec.DataType{Name: "grid", Type: "alias", DataType: 65, Size: 24, Dimensions: []adscodec.Dimension{{Lower: -1, Length: 2}, {Lower: 1, Length: 3}}},
			adscodec.DataType{Name: "opaque", Type: "opaque", DataType: 65, Size: 4},
			adscodec.DataType{Name: "none", Type: "INT", DataType: 2, Dimensions: []adscodec.Dimension{{Length: 1 << 20}}},
			adscodec.DataType{Name: "out", DataType: 65, Size: 40, Members: []adscodec.DataType{{Name: "g", Type: "grid", DataType: 65, Offset: 4, Size: 24},
				{Name: "bit", Type: "BIT", DataType: 33, Size: 1, Flags: adscodec.TypeFlagBitValues}, {Name: "static", Type: "INT", DataType: 2, Size: 2, Flags: adscodec.TypeFlagStatic},
				{Name: "off", Type: "INT", DataType: 2, Offset: adscodec.OffsetNone, Size: 2}, {Name: "x", Type: "opaque", DataType: 65, Offset: 28, Size: 4}, {Name: "none", Type: "none", DataType: 65, Offset: 32}}}); err != nil {
			t.Fatal(err)
		}
		data := make([]byte, 40)
		for i := range data {
			data[i] = byte(i)
		}
		for _, s := range []server.Symbol{{Name: "M.o", Type: "out", Data: data, Writable: true}, {Name: "M.o.g.c", Type: "INT"}, {Name: "M.fixed", Type: "in"}} {
			if err := b.AddSymbol(s); err != nil {
				t.Fatal(err)
			}
		}
		d, ctx := dial(t, b), t.Context()
		whole, err := d.Symbol(ctx, "M.o")
		if err != nil {
			t.Fatal(err)
		}
		// Row 1 of 2, column 2 of 3: element 4, 4 bytes each, behind the 4 of the structure.
		s, err := d.Symbol(ctx, "m.O.G[0,2].B")
		if want := (adscodec.Symbol{Name: "M.o.g[0,2].b", Type: "INT", Comment: "the b", Group: server.SymbolGroup, Offset: whole.Offset + 4 + 16 + 2, Size: 2, DataType: 2}); err != nil || !reflect.DeepEqual(s, want) {
			t.Errorf("%+v, %v; want %+v", s, err, want)
		}
		if err := d.WriteValue(ctx, "M.o.g[0,2].b", 0x5A5B); err != nil {
			t.Error(err)
		}
		data[22], data[23] = 0x5B, 0x5A
		if got, err := b.Value("M.o"); err != nil || !bytes.Equal(got, data) {
			t.Errorf("%x, %v", got, err)
		}
		if err := b.SetValue("M.o.g[-1,1]", []byte{9, 9, 9, 9}); err != nil {
			t.Error(err)
		}
		if v, err := d.ReadValue(ctx, "M.o.g[-1,1].a"); err != nil || v != int64(0x0909) {
			t.Error(v, err)
		}
		if s, err := d.Symbol(ctx, "M.o.g.c"); err != nil || s.Name != "M.o.g.c" {
			t.Errorf("a symbol with a longer name: %+v, %v", s, err)
		}
		code(t, "a member of a read-only symbol", d.WriteValue(ctx, "M.fixed.a", 1), adscodec.CodeInvalidAccess)
		for _, name := range []string{"M.o.", "M.o.nope", "M.o[0]", "M.o.g[0]", "M.o.g[0,4]", "M.o.g[-2,1]", "M.o.g[1,1]", "M.o.g[0,x]", "M.o.g[0,2", "M.o.g[0,2]b", "M.o.g[0,2]..b",
			"M.o.g.b", "M.o.bit", "M.o.static", "M.o.off", "M.o.x.y", "M.o.none[0]", "M.o.g[0,2].b.c", "M.x.a", "M.", ".", "[", "M.o.g[]"} {
			_, err := d.Symbol(ctx, name)
			code(t, name, err, adscodec.CodeSymbolNotFound)
		}
	})
}

func TestTypesRefused(t *testing.T) {
	s, err := server.New(plc, server.WithLimits(server.Limits{FrameData: 4096}))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddTypes(adscodec.DataType{Name: "T", Type: "INT", DataType: 2, Size: 2}); err != nil {
		t.Fatal(err)
	}
	bits := adscodec.DataType{Name: "b", Type: "BIT", DataType: 33, Offset: 15, Size: 1, Flags: adscodec.TypeFlagBitValues}
	for name, e := range map[string]adscodec.DataType{
		"no name":     {},
		"zero byte":   {Name: "a\x00"},
		"exists":      {Name: "t"},
		"member":      {Name: "a", Size: 2, Members: []adscodec.DataType{{Name: "m", Offset: 1, Size: 2}}},
		"bit":         {Name: "a", Size: 1, Members: []adscodec.DataType{bits}},
		"not Latin-1": {Name: "\u20ac"},
		"itself":      {Name: "a", Type: "b", Dimensions: []adscodec.Dimension{{Length: 1}}, Members: nil},
		"too large":   {Name: "a", Comment: strings.Repeat("x", 3000)},
	} {
		list := []adscodec.DataType{e}
		if name == "itself" {
			list = append(list, adscodec.DataType{Name: "b", Type: "a"})
		}
		if err := s.AddTypes(list...); !errors.Is(err, server.ErrType) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := s.AddTypes(adscodec.DataType{Name: "ok", Size: 2, Members: []adscodec.DataType{bits, {Name: "p", Offset: adscodec.OffsetNone, Size: 4}}}); err != nil {
		t.Errorf("after the refused ones: %v", err)
	}
	if err := s.AddSymbol(server.Symbol{Name: "x", Type: "T", Size: 4}); !errors.Is(err, server.ErrSymbol) {
		t.Error("a symbol of another size than its type")
	}
}

// A client reads text and addresses as the declarations say, wherever they are.
func TestDeclarations(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		d, ctx := dial(t, b), t.Context()
		utf8 := []adscodec.Attribute{{Name: "TcEncoding", Value: "UTF-8"}}
		names := adscodec.DataType{Name: "T_Names", Type: "STRING(7)", DataType: 30, Size: 16, Dimensions: []adscodec.Dimension{{Lower: 1, Length: 2}}}
		recipe := adscodec.DataType{Name: "ST_Recipe", DataType: 65, Size: 24, Members: []adscodec.DataType{
			{Name: "title", Type: "STRING(7)", DataType: 30, Size: 8, Attributes: utf8}, {Name: "names", Type: "T_Names", DataType: 30, Offset: 8, Size: 16, Attributes: utf8}}}
		onlyType := names // its own attribute is no declaration of a variable
		onlyType.Name, onlyType.Attributes = "T_Clear", utf8
		if err := b.AddTypes(names, onlyType, recipe); err != nil {
			t.Fatal(err)
		}
		for _, s := range []server.Symbol{
			{Name: "R.text", Type: "STRING(7)", Attributes: utf8, Writable: true}, {Name: "R.plain", Type: "STRING(7)", Writable: true},
			{Name: "R.recipe", Type: "ST_Recipe", Writable: true}, {Name: "R.names", Type: "T_Names", Attributes: utf8, Writable: true},
			{Name: "R.unclear", Type: "T_Clear", Writable: true},
		} {
			if err := b.AddSymbol(s); err != nil {
				t.Fatal(err)
			}
		}
		if typ, err := d.Type(ctx, "ST_Recipe"); err != nil || typ.Name != "ST_Recipe" || len(typ.Members) != 2 {
			t.Errorf("%+v, %v", typ, err)
		}
		if s, err := d.Symbol(ctx, "R.recipe.names[2]"); err != nil || !reflect.DeepEqual(s.Attributes, utf8) {
			t.Errorf("%+v, %v", s, err)
		}
		if s, err := d.Symbol(ctx, "R.unclear[1]"); err != nil || len(s.Attributes) != 0 {
			t.Errorf("%+v, %v", s, err)
		}
		types, err := d.Types(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := d.WriteTyped(ctx, types, "R.unclear[1]", "\u00e9"); !errors.Is(err, adscodec.ErrUnsupportedType) {
			t.Error(err)
		}
		const text = "b\u20ac\u00e9"
		for _, name := range []string{"R.text", "R.recipe.title", "R.recipe.names[2]", "R.names[1]"} {
			if err := d.WriteTyped(ctx, types, name, text); err != nil {
				t.Errorf("%s: %v", name, err)
			}
			h, err := d.OpenTyped(ctx, types, name)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := h.Raw().Read(ctx)
			if err != nil || string(raw[:6]) != text {
				t.Errorf("%s: %x, %v", name, raw, err)
			}
			if v, err := h.Decode(raw); err != nil || v != text {
				t.Errorf("%s: %v, %v", name, v, err)
			}
			if err := h.Close(ctx); err != nil {
				t.Error(err)
			}
		}
		if v, err := d.ReadTyped(ctx, types, "R.recipe"); err != nil || !reflect.DeepEqual(v, map[string]any{"title": text, "names": []any{"", text}}) {
			t.Errorf("%v, %v", v, err)
		}
		if v, err := d.ReadValue(ctx, "R.text"); err != nil || v != text {
			t.Errorf("%v, %v", v, err)
		}
		if err := d.WriteValue(ctx, "R.plain", text); !errors.Is(err, adscodec.ErrValue) || !errors.Is(err, client.ErrNotSent) {
			t.Error(err)
		}
	})
}
