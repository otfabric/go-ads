// SPDX-License-Identifier: MIT

package adscodec

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

var utf8Text = []Attribute{{"TcEncoding", "UTF-8"}}

func with(d DataType, attributes ...Attribute) DataType {
	d.Attributes = attributes
	return d
}

// The recorded table of TwinCAT has attributes, and enumerations behind them.
func TestRecordedAttributes(t *testing.T) {
	found := 0
	for _, e := range recorded(t, "testdata/types/plc4x_twincat-3.1.4026_type-upload.bin", 33).List() {
		if e.Flags&TypeFlagAttributes == 0 {
			continue
		}
		if len(e.Attributes) == 0 {
			t.Errorf("%s: no attributes", e.Name)
		}
		for _, a := range e.Attributes {
			found++
			if a.Name == "" || strings.ContainsFunc(a.Name+a.Value, func(r rune) bool { return r < ' ' || r > '~' }) {
				t.Errorf("%s: %+v", e.Name, a)
			}
		}
	}
	if found < 15 {
		t.Errorf("%d attributes", found)
	}
}

func TestAttributesRoundTrip(t *testing.T) {
	list := []Attribute{{"a", ""}, {"TcEncoding", "UTF-8"}, {"\u00e9", strings.Repeat("x", 255)}}
	e := with(structure("S", 6, with(item("s", "STRING(5)", 30, 0, 6), list...)), list...)
	e.Methods = []Method{{Name: "M", Parameters: []Parameter{{Name: "p", Type: "STRING(5)", Size: 6, DataType: 30, Flags: ParameterFlagIn, Attributes: list}}}}
	b, err := e.Append(nil)
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := ParseDataType(b)
	if err != nil || !reflect.DeepEqual(got.Attributes, list) || !reflect.DeepEqual(got.Members[0].Attributes, list) || !reflect.DeepEqual(got.Methods[0].Parameters[0].Attributes, list) {
		t.Errorf("%+v, %v", got, err)
	}
	s := Symbol{Name: "s", Type: "INT", Flags: SymbolFlagTypeGUID | 2<<16, Attributes: list}
	if b, err = s.Append(nil); err != nil {
		t.Fatal(err)
	}
	if got, _, err := ParseSymbol(b); err != nil || got.Flags != SymbolFlagAttributes || !reflect.DeepEqual(got.Attributes, list) {
		t.Errorf("%+v, %v", got, err)
	}
}

func TestAttributesThatCannotBeSent(t *testing.T) {
	for name, list := range map[string][]Attribute{
		"name": {{"\u0100", ""}}, "value": {{"a", "\u0100"}}, "long name": {{strings.Repeat("x", 256), ""}},
		"long value": {{"a", strings.Repeat("x", 256)}}, "too many": make([]Attribute, 65536),
	} {
		p := Parameter{Name: "p", Attributes: list}
		_, symbol := Symbol{Name: "s", Attributes: list}.Append(nil)
		_, typ := DataType{Name: "T", Attributes: list}.Append(nil)
		_, method := DataType{Name: "T", Methods: []Method{{Name: "M", Parameters: []Parameter{p}}}}.Append(nil)
		if symbol == nil || typ == nil || method == nil {
			t.Errorf("%s: %v, %v, %v", name, symbol, typ, method)
		}
	}
	// Those of a device that could not be read are not dropped in silence.
	_, symbol := Symbol{Name: "s", Flags: SymbolFlagAttributes}.Append(nil)
	_, method := DataType{Name: "T", Methods: []Method{{Name: "M", Parameters: []Parameter{{Name: "p", Flags: ParameterFlagAttributes}}}}}.Append(nil)
	if !errors.Is(symbol, ErrUnsupportedType) || !errors.Is(method, ErrUnsupportedType) {
		t.Errorf("%v, %v", symbol, method)
	}
}

// The entry of a symbol has dimensions and a GUID in front of the attributes.
func TestSymbolAttributes(t *testing.T) {
	entry := func(flags uint32, behind ...byte) Symbol {
		b, err := Symbol{Name: "s", Type: "INT"}.Append(nil)
		if err != nil {
			t.Fatal(err)
		}
		b = append(b, behind...)
		le.PutUint32(b, uint32(len(b)))
		le.PutUint32(b[20:], flags)
		s, _, err := ParseSymbol(b)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	one := []byte{1, 0, 1, 1, 'a', 0, 'b', 0}
	if s := entry(SymbolFlagAttributes|SymbolFlagTypeGUID|1<<16, append(make([]byte, 24), one...)...); !reflect.DeepEqual(s.Attributes, []Attribute{{"a", "b"}}) {
		t.Errorf("%+v", s)
	}
	for name, s := range map[string]Symbol{
		"cut": entry(SymbolFlagAttributes, one[:7]...), "none": entry(SymbolFlagAttributes), "no end": entry(SymbolFlagAttributes, 1, 0, 1, 1, 'a', 1, 'b', 0),
	} {
		if s.Attributes != nil {
			t.Errorf("%s: %+v", name, s)
		}
	}
}

// A string is read and written with the encoding of its own declaration.
func TestEncoding(t *testing.T) {
	const text = "\u00e9\u20ac" // the second is not in Latin-1
	array := func(name, typ string) DataType {
		return DataType{Name: name, Type: typ, DataType: 30, Size: 12, Dimensions: []Dimension{{1, 2}}}
	}
	member := func(a ...Attribute) DataType { return structure("S", 6, with(item("s", "STRING(5)", 30, 0, 6), a...)) }
	unread := member()
	unread.Members[0].Flags = TypeFlagAttributes
	unnamed := member()
	unnamed.Members[0] = with(item("s", "T_Text", 30, 0, 6), utf8Text...)
	for name, c := range map[string]struct {
		typ  string
		list []DataType
		err  error // for text that is not ASCII
	}{
		"member":              {"S", []DataType{member(utf8Text...)}, nil},
		"spelling":            {"S", []DataType{member(Attribute{"tcencoding", "utf-8"})}, nil},
		"alias":               {"T", []DataType{with(DataType{Name: "T", Type: "STRING(5)", DataType: 30, Size: 6}, utf8Text...)}, ErrUnsupportedType},
		"array":               {"A", []DataType{with(array("A", "STRING(5)"), utf8Text...)}, ErrUnsupportedType},
		"elements":            {"A", []DataType{array("A", "T"), with(DataType{Name: "T", Type: "STRING(5)", DataType: 30, Size: 6}, utf8Text...)}, ErrUnsupportedType},
		"array of a member":   {"H", []DataType{structure("H", 12, with(item("s", "A", 30, 0, 12), utf8Text...)), array("A", "STRING(5)")}, nil},
		"type by its ID":      {"S", []DataType{unnamed}, nil},
		"other encoding":      {"S", []DataType{member(Attribute{"TcEncoding", "UTF-16"})}, ErrUnsupportedType},
		"both":                {"S", []DataType{member(append(utf8Text, Attribute{"TcEncoding", "x"})...)}, ErrUnsupportedType},
		"alias contradicts":   {"S", []DataType{structure("S", 6, with(item("s", "T", 30, 0, 6), utf8Text...)), with(DataType{Name: "T", Type: "STRING(5)", DataType: 30, Size: 6}, Attribute{"TcEncoding", "x"})}, ErrUnsupportedType},
		"could not be read":   {"S", []DataType{unread}, ErrUnsupportedType},
		"Latin-1":             {"S", []DataType{member(Attribute{"other", "UTF-8"})}, ErrValue},
		"structure around it": {"O", []DataType{structure("O", 6, with(item("s", "S", 65, 0, 6), utf8Text...)), member()}, ErrValue},
	} {
		types, err := NewTypes(c.list, TypeLimits{})
		if err != nil {
			t.Fatal(name, err)
		}
		value := func(s string) any {
			switch c.typ {
			case "S":
				return map[string]any{"s": s}
			case "O":
				return map[string]any{"s": map[string]any{"s": s}}
			case "A":
				return []any{s, ""}
			case "H":
				return map[string]any{"s": []any{s, ""}}
			}
			return s
		}
		b, err := types.Encode(c.typ, value("plain"))
		if err != nil {
			t.Errorf("%s: ASCII: %v", name, err)
			continue
		}
		if v, err := types.Decode(c.typ, b); err != nil || !reflect.DeepEqual(v, value("plain")) {
			t.Errorf("%s: ASCII: %v, %v", name, v, err)
		}
		b, err = types.Encode(c.typ, value(text))
		if !errors.Is(err, c.err) || err == nil != (c.err == nil) {
			t.Errorf("%s: %x, %v", name, b, err)
		}
		if c.err == nil {
			if v, err := types.Decode(c.typ, b); err != nil || string(b[:5]) != text || !reflect.DeepEqual(v, value(text)) {
				t.Errorf("%s: %x is %v, %v", name, b, v, err)
			}
		}
		size, _ := types.SizeOf(c.typ)
		b = make([]byte, size)
		b[0] = 0xC3 // one byte of two
		v, err := types.Decode(c.typ, b)
		switch {
		case c.err == nil:
			if !errors.Is(err, ErrMalformed) {
				t.Errorf("%s: a cut character: %v, %v", name, v, err)
			}
		case errors.Is(c.err, ErrUnsupportedType):
			if !errors.Is(err, ErrUnsupportedType) {
				t.Errorf("%s: %v, %v", name, v, err)
			}
		default:
			if err != nil || !reflect.DeepEqual(v, value("\u00c3")) {
				t.Errorf("%s: %v, %v", name, v, err)
			}
		}
	}
}

// The attributes of a symbol count for its STRING, and the length is in bytes.
func TestEncodingOfSymbol(t *testing.T) {
	var none *Types
	s := Symbol{Name: "s", Type: "STRING(5)", Size: 6, Attributes: utf8Text}
	b, err := none.EncodeSymbol(s, "\u20ac\u00e9")
	if err != nil || string(b) != "\u20ac\u00e9\x00" {
		t.Errorf("%x, %v", b, err)
	}
	if v, err := none.DecodeSymbol(s, b); err != nil || v != "\u20ac\u00e9" {
		t.Errorf("%v, %v", v, err)
	}
	for _, text := range []string{"\u20ac\u20ac", "\xff", "\u00e9\x00"} {
		if b, err := none.EncodeSymbol(s, text); !errors.Is(err, ErrValue) {
			t.Errorf("%q: %x, %v", text, b, err)
		}
	}
	if _, err := none.EncodeSymbol(s, 1); !errors.Is(err, ErrValue) {
		t.Error(err)
	}
	if _, err := none.DecodeSymbol(s, b[:2]); !errors.Is(err, ErrMalformed) {
		t.Error(err)
	}
}

func TestEncodingOfParameter(t *testing.T) {
	types := table(t)
	m := Method{Name: "M", Parameters: []Parameter{{Name: "p", Type: "STRING(5)", Size: 6, DataType: 30, Flags: ParameterFlagIn, Attributes: utf8Text}}}
	c, err := types.MethodCodec(m)
	if err != nil {
		t.Fatal(err)
	}
	b, err := c.EncodeInputs(map[string]any{"p": "\u20ac"})
	if err != nil || string(b) != "\u20ac\x00\x00\x00" {
		t.Errorf("%x, %v", b, err)
	}
	if v, err := c.DecodeInputs(b); err != nil || v["p"] != "\u20ac" {
		t.Errorf("%v, %v", v, err)
	}
}

// What only the declaration around a symbol says, and who is asked for it.
func TestDeclaration(t *testing.T) {
	pointer := item("ref", "ULINT", 21, 8, 8)
	pointer.Flags = 1 << 2
	names := DataType{Name: "T_Names", Type: "STRING(5)", DataType: 30, Size: 12, Dimensions: []Dimension{{1, 2}}}
	types := table(t,
		structure("S", 40, with(item("s", "STRING(5)", 30, 0, 6), utf8Text...), pointer, with(item("l", "T_Names", 30, 16, 12), utf8Text...), item("n", "T_Alias", 30, 28, 12)),
		names, with(DataType{Name: "T_Alias", Type: "T_Names", DataType: 30, Size: 12}, utf8Text...))
	symbols := map[string]Symbol{
		"Named": {Name: "Named"},
		"M.s":   {Type: "S"}, "M.other": {Type: "Unknown"}, "M.l": {Type: "T_Names", Attributes: utf8Text},
		"M.p": {Type: "T_Names", Flags: SymbolFlagReference}, "M.bad": {Type: "T_Names", Flags: SymbolFlagAttributes},
	}
	text := Symbol{Type: "STRING(5)", Size: 6}
	number := Symbol{Type: "ULINT", Size: 8, DataType: 21}
	broken := errors.New("broken")
	for name, c := range map[string]struct {
		types *Types
		s     Symbol
		asked string
		want  encoding
		flags uint32
	}{
		"s":          {types, text, "", encodingLatin1, 0},
		"M.x":        {types, text, "M", encodingLatin1, 0},
		"Named.s":    {types, text, "Named", encodingLatin1, 0},
		"M.s.s":      {types, text, "M.s", encodingUTF8, 0},
		"M.s.REF":    {types, number, "M.s", encodingLatin1, SymbolFlagReference},
		"M.s.l[1]":   {types, text, "M.s", encodingUTF8, 0},
		"M.s.n[1]":   {types, text, "M.s", encodingUnknown, 0},
		"M.s.gone":   {types, text, "M.s", encodingUnknown, 0},
		"M.other.s":  {types, text, "M.other", encodingUnknown, 0},
		"M.l[1]":     {types, text, "M M.l", encodingUTF8, 0},
		"M.p[1]":     {types, text, "M M.p", encodingLatin1, SymbolFlagReference},
		"M.bad[1]":   {types, text, "M M.bad", encodingUnknown, 0},
		"M.gone[1]":  {types, text, "M M.gone", encodingLatin1, 0},
		"l[1]":       {types, text, "l", encodingLatin1, 0},
		"M.s.ref":    {nil, number, "", encodingLatin1, 0},
		"M.other.s ": {nil, text, "M.other", encodingUnknown, 0},
	} {
		asked := []string{}
		s, err := c.types.Declaration(c.s, name, func(name string) (Symbol, bool, error) {
			asked = append(asked, name)
			s, ok := symbols[name]
			return s, ok, nil
		})
		if err != nil || strings.Join(asked, " ") != c.asked || s.encoding() != c.want || s.Flags&symbolFlagsAddress != c.flags {
			t.Errorf("%s: asked for %q, %+v, %v", name, asked, s, err)
		}
		for fail := range asked {
			n := 0
			_, err := c.types.Declaration(c.s, name, func(name string) (Symbol, bool, error) {
				if n++; n > fail {
					return Symbol{}, false, broken
				}
				s, ok := symbols[name]
				return s, ok, nil
			})
			if !errors.Is(err, broken) {
				t.Errorf("%s: %v", name, err)
			}
		}
	}
	if len(symbols["M.l"].Attributes) != 1 || len(utf8Text) != 1 {
		t.Error("changed what it was given")
	}
}

// Whatever tells about an encoding without saying clearly which: no text that is not
// ASCII is converted.
func TestEncodingIsNotGuessed(t *testing.T) {
	raw := []byte("\u00e9\x00\x00\x00\x00")
	refused := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, ErrUnsupportedType) {
			t.Errorf("%s: %v", what, err)
		}
	}
	types := table(t, with(DataType{Name: "STRING(5)", DataType: 30, Size: 6}, utf8Text...),
		with(DataType{Name: "Names", Type: "STRING(4)", DataType: 30, Size: 10, Dimensions: []Dimension{{1, 2}}}, utf8Text...),
		DataType{Name: "Lists", Type: "Names", DataType: 30, Size: 20, Dimensions: []Dimension{{1, 2}}})
	_, err := types.Decode("STRING(5)", raw)
	refused("the entry of a STRING", err)
	_, err = types.Encode("STRING(5)", "\u00e9")
	refused("the entry of a STRING, written", err)
	s, err := types.Declaration(Symbol{Type: "STRING(4)", Size: 5}, "x[1][1]", func(name string) (Symbol, bool, error) {
		return Symbol{Type: "Lists", Size: 20}, name == "x", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = types.DecodeSymbol(s, raw[:5])
	refused("an array of arrays", err)

	c, err := types.MethodCodec(Method{Name: "M", ReturnType: "STRING(4)", ReturnSize: 5, ReturnDataType: 30, Flags: MethodFlagAttributes})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = c.DecodeResult(raw[:5])
	refused("a return value", err)
	_, err = c.EncodeResult("\u00e9", nil)
	refused("a return value, written", err)
	if v, _, err := c.DecodeResult([]byte("abc\x00\x00")); err != nil || v != "abc" {
		t.Error(v, err)
	}
}

// A structure says nothing of the encoding of its members, also when it extends
// another one: an element of an array of them is no text.
func TestElementThatExtends(t *testing.T) {
	name := with(item("name", "STRING(4)", 30, 0, 5), utf8Text...)
	types := table(t, structure("B", 5, name), extends("B", structure("D", 6, item("c", "BYTE", 17, 5, 1))),
		DataType{Name: "List", Type: "D", DataType: 65, Size: 12, Dimensions: []Dimension{{1, 2}}})
	s, err := types.Declaration(Symbol{Type: "D", Size: 6}, "x[1]", func(name string) (Symbol, bool, error) {
		return Symbol{Type: "List", Size: 12}, name == "x", nil
	})
	if err != nil || s.Flags != 0 || s.Attributes != nil {
		t.Errorf("%+v, %v", s, err)
	}
	v, err := types.DecodeSymbol(s, []byte("\u00e9\x00\x00\x00\x07"))
	if want := map[string]any{"name": "\u00e9", "c": uint64(7)}; err != nil || !reflect.DeepEqual(v, want) {
		t.Errorf("%v, %v", v, err)
	}
}
