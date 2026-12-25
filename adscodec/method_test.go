// SPDX-License-Identifier: MIT

package adscodec

import (
	"bytes"
	"errors"
	"math"
	"os"
	"reflect"
	"strings"
	"testing"
)

func param(name, typ string, id, size, flags uint32) Parameter {
	return Parameter{Name: name, Type: typ, DataType: id, Size: size, Flags: flags}
}

// golden returns the inputs and the result of each method, as an independent
// encoder gives them; see testdata/methods.
func golden(t *testing.T) map[string][2][]byte {
	t.Helper()
	b, err := os.ReadFile("testdata/methods/ads-interop_v0.4.0_calls.txt")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][2][]byte{}
	for line := range strings.Lines(string(b)) {
		f := strings.Fields(strings.ReplaceAll(line, "-", ""))
		f = append(f, "", "") // methods without inputs or a result
		out[f[1]] = [2][]byte{unhex(t, f[2]), unhex(t, f[3])}
	}
	return out
}

func TestMethodCodec(t *testing.T) {
	types := recorded(t, methods, 11)
	sample := func(flag bool, count int64, ratio float64) map[string]any {
		return map[string]any{"flag": flag, "count": count, "ratio": ratio}
	}
	calls := map[string]struct {
		in       map[string]any
		returned any
		out      map[string]any
	}{
		"Mixed":       {map[string]any{"a": true, "b": 1.5, "c": int64(-2)}, int64(4660), map[string]any{"o1": true, "o2": -2.5}},
		"Interleaved": {map[string]any{"x": int64(9), "y": uint64(4000000000)}, true, map[string]any{"total": int64(305419896), "part": int64(-3)}},
		"Text":        {map[string]any{"s": "Gr\u00fc\u00dfe", "n": int64(5)}, "xyz", map[string]any{}},
		"Structure":   {map[string]any{"n": uint64(7), "s": sample(true, 77, -0.25)}, sample(false, -77, 0.5), map[string]any{"ok": true}},
		"Nothing":     {map[string]any{}, nil, map[string]any{}},
	}
	want := golden(t)
	if len(want) != len(calls) {
		t.Fatalf("%d calls, but %d in testdata", len(calls), len(want))
	}
	for name, c := range calls {
		m, err := types.Method("fb_calls", strings.ToLower(name))
		if err != nil || m.Name != name {
			t.Errorf("%s: %+v, %v", name, m, err)
			continue
		}
		codec, err := types.MethodCodec(m)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		input, result := want[name][0], want[name][1]
		if codec.InputSize() != len(input) || codec.ResultSize() != len(result) || codec.Method().Name != name {
			t.Errorf("%s: %d and %d bytes", name, codec.InputSize(), codec.ResultSize())
		}
		if b, err := codec.EncodeInputs(c.in); err != nil || !bytes.Equal(b, input) {
			t.Errorf("%s: %x, %v", name, b, err)
		}
		if v, err := codec.DecodeInputs(input); err != nil || !reflect.DeepEqual(v, c.in) {
			t.Errorf("%s: %v, %v", name, v, err)
		}
		if b, err := codec.EncodeResult(c.returned, c.out); err != nil || !bytes.Equal(b, result) {
			t.Errorf("%s: %x, %v", name, b, err)
		}
		if v, out, err := codec.DecodeResult(result); err != nil || !reflect.DeepEqual(v, c.returned) || !reflect.DeepEqual(out, c.out) {
			t.Errorf("%s: %v, %v, %v", name, v, out, err)
		}
		if _, err := codec.DecodeInputs(append(input, 0)); !errors.Is(err, ErrMalformed) {
			t.Errorf("%s: %v", name, err)
		}
		if _, _, err := codec.DecodeResult(append(result, 0)); !errors.Is(err, ErrMalformed) {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := codec.EncodeInputs(map[string]any{"other": 1}); !errors.Is(err, ErrValue) {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := codec.EncodeResult("a value", c.out); !errors.Is(err, ErrValue) && name != "Text" {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := codec.EncodeResult(c.returned, map[string]any{"other": 1}); !errors.Is(err, ErrValue) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := types.Method("FB_Calls", "Other"); !errors.Is(err, ErrNoMethod) {
		t.Error(err)
	}
	if _, err := types.Encode("FB_Calls", map[string]any{"number": 1}); !errors.Is(err, ErrUnsupportedType) {
		t.Error(err)
	}
}

func TestMethodNames(t *testing.T) {
	fb := DataType{Name: "FB", DataType: 65, Flags: TypeFlagMethods, Methods: []Method{{Name: "Start", VTableIndex: 1}, {Name: "stop"}, {Name: "Stop"}, {Name: "In#Start"}, {}}}
	types := table(t, fb, DataType{Name: "Alias", Type: "FB", DataType: 65}, structure("S", 2, item("i", "INT", 2, 0, 2)),
		DataType{Name: "Unreadable", DataType: 65, Flags: TypeFlagMethods}, DataType{Name: "Number", Type: "INT", DataType: 2, Size: 2})
	for _, name := range []string{"start", "Start", "START"} {
		if m, err := types.Method("ALIAS", name); err != nil || m.VTableIndex != 1 {
			t.Errorf("%s: %+v, %v", name, m, err)
		}
	}
	for _, name := range []string{"stop", "Stop", "STOP", "In#Start", "", " ", "Start\x00"} {
		if m, err := types.Method("FB", name); !errors.Is(err, ErrMalformed) {
			t.Errorf("%q: %+v, %v", name, m, err)
		}
	}
	for _, name := range []string{"", "In#Start"} {
		if _, err := types.MethodCodec(Method{Name: name}); !errors.Is(err, ErrMalformed) {
			t.Errorf("%q: %v", name, err)
		}
	}
	for _, address := range []string{"", "#", "a", "a#", "#b", "a##b", "a#b#c", "a#b#", " #b", "a\x00#b"} {
		if i, m, err := SplitMethodAddress(address); !errors.Is(err, ErrMalformed) || i+m != "" {
			t.Errorf("%q: %q, %q, %v", address, i, m, err)
		}
	}
	if i, m, err := SplitMethodAddress("Main.a[1].b#Start"); err != nil || i != "Main.a[1].b" || m != "Start" {
		t.Error(i, m, err)
	}
	for _, typ := range []string{"S", "Number", "INT", "POINTER TO FB", "unknown"} {
		if _, err := types.Method(typ, "Start"); !errors.Is(err, ErrNoMethod) {
			t.Errorf("%s: %v", typ, err)
		}
	}
	if _, err := types.Method("Unreadable", "Start"); !errors.Is(err, ErrMalformed) {
		t.Error(err)
	}
	if _, err := (*Types)(nil).Method("FB", "Start"); !errors.Is(err, ErrNoMethod) {
		t.Error(err)
	}
}

// Nothing is called whose inputs or result could not be converted safely.
func TestMethodCodecRefuses(t *testing.T) {
	in, out := ParameterFlagIn, ParameterFlagOut
	two := []Dimension{{0, 2}}
	types := table(t,
		DataType{Name: "ARRAY [0..1] OF INT", Type: "INT", DataType: 2, Size: 4, Dimensions: two},
		DataType{Name: "T_Array", Type: "ARRAY [0..1] OF INT", DataType: 2, Size: 4},
		DataType{Name: "PVOID", Type: "UXINT", DataType: 65, Size: 8},
		structure("S_Pointer", 8, item("p", "PVOID", 65, 0, 8)),
		structure("S_Deep", 8, item("s", "S_Pointer", 65, 0, 8)),
		structure("S_PointerArray", 16, DataType{Name: "p", Type: "PVOID", DataType: 65, Size: 16, Dimensions: two}),
		structure("S_Union", 4, item("a", "DINT", 3, 0, 4), item("b", "INT", 2, 0, 2)),
		structure("S_Array", 4, DataType{Name: "a", Type: "INT", DataType: 2, Size: 4, Dimensions: two}),
		DataType{Name: "FB", DataType: 65, Size: 2, Flags: TypeFlagMethods, Members: []DataType{item("i", "INT", 2, 0, 2)}},
		DataType{Name: "I_Interface", DataType: 65, Size: 8},
	)
	with := func(p ...Parameter) Method { return Method{Name: "M", Parameters: p} }
	length := param("s", "INT", 2, 2, in)
	length.LengthIs = 1
	for name, m := range map[string]Method{
		"not callable":        {Name: "M", Flags: MethodFlagNotCallable},
		"array":               with(param("a", "ARRAY [0..1] OF INT", 2, 4, in)),
		"alias of an array":   with(param("a", "T_Array", 2, 4, in)),
		"pointer":             with(param("a", "POINTER TO INT", 0, 8, in)),
		"reference":           with(param("a", "REFERENCE TO INT", 0, 8, in)),
		"pointer inside":      with(param("a", "S_Pointer", 65, 8, in)),
		"pointer deep inside": with(param("a", "S_Deep", 65, 8, in)),
		"pointers in array":   with(param("a", "S_PointerArray", 65, 16, in)),
		"pointer out":         with(param("a", "S_Pointer", 65, 8, out)),
		"pointer returned":    {Name: "M", ReturnType: "S_Pointer", ReturnDataType: 65, ReturnSize: 8},
		"array returned":      {Name: "M", ReturnType: "T_Array", ReturnDataType: 2, ReturnSize: 4},
		"union":               with(param("a", "S_Union", 65, 4, out)),
		"function block":      with(param("a", "FB", 65, 2, in)),
		"interface":           with(param("a", "I_Interface", 65, 8, in)),
		"unknown type":        with(param("a", "Other", 65, 8, in)),
		"wrong size":          with(param("a", "INT", 2, 4, in)),
		"wrong return size":   {Name: "M", ReturnType: "INT", ReturnDataType: 2, ReturnSize: 4},
		"return without type": {Name: "M", ReturnSize: 4},
		"in and out":          with(param("a", "INT", 2, 2, in|out)),
		"neither":             with(param("a", "INT", 2, 2, 0)),
		"by reference":        with(param("a", "INT", 2, 2, in|ParameterFlagReference)),
		"dimensions":          with(param("a", "INT", 2, 2, in|0x10)),
		"length elsewhere":    with(length),
	} {
		if _, err := types.MethodCodec(m); !errors.Is(err, ErrUnsupportedType) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, m := range map[string]Method{
		"no name":   with(param("", "INT", 2, 2, in)),
		"same name": with(param("a", "INT", 2, 2, in), param("A", "INT", 2, 2, out)),
	} {
		if _, err := types.MethodCodec(m); !errors.Is(err, ErrMalformed) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := types.MethodCodec(with(param("a", "S_Array", 65, 4, in|ParameterFlagAttributes))); err != nil {
		t.Error("array in a structure:", err)
	}
}

// The parameters share one budget, so that a small table cannot cause work
// without bounds.
func TestMethodCodecLimits(t *testing.T) {
	big := DataType{Name: "B", Size: 1000, DataType: 65, Members: []DataType{{Name: "a", Type: "SINT", DataType: 16, Size: 1000, Dimensions: []Dimension{{0, 1000}}}}}
	m := Method{Name: "M"}
	for i := range 3 {
		m.Parameters = append(m.Parameters, param(string(rune('a'+i)), "B", 65, 1000, ParameterFlagIn))
	}
	for limits, bad := range map[TypeLimits]bool{{Values: 2900}: true, {Bytes: 2999}: true, {}: false} {
		types, err := NewTypes([]DataType{big}, limits)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := types.MethodCodec(m); errors.Is(err, ErrTypeLimit) != bad {
			t.Errorf("%+v: %v", limits, err)
		}
	}
}

func TestMethodEntries(t *testing.T) {
	fb := DataType{Name: "FB", DataType: 65, Size: 2, Flags: TypeFlagDataType | TypeFlagMethods, Members: []DataType{item("i", "INT", 2, 0, 2)}, Methods: []Method{
		{Name: "A", Comment: "c", ReturnType: "INT", ReturnSize: 2, ReturnAlign: 2, ReturnDataType: 2, VTableIndex: 4, Flags: MethodFlagPLCCall, Parameters: []Parameter{
			{Name: "x", Type: "DINT", Comment: "d", Size: 4, Align: 4, DataType: 3, Flags: ParameterFlagIn, LengthIs: 1}, param("y", "BYTE", 17, 1, ParameterFlagOut)}},
		{Name: "B", VTableIndex: math.MaxUint32},
	}}
	fb.Members[0].Flags = TypeFlagDataItem
	b, err := fb.Append(nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, rest, err := ParseDataType(b); err != nil || len(rest) != 0 || !reflect.DeepEqual(got, fb) {
		t.Errorf("%+v, %v", got, err)
	}
	plain := fb
	plain.Methods = nil
	plain.Flags &^= TypeFlagMethods
	head, err := plain.Append(nil)
	if err != nil {
		t.Fatal(err)
	}
	// Whatever is wrong with the methods, the entry can be used for values.
	parse := func(tail []byte) DataType {
		e := append(bytes.Clone(head), tail...)
		le.PutUint32(e, uint32(len(e)))
		le.PutUint32(e[28:], fb.Flags)
		got, _, err := ParseDataType(e)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	tail := b[len(head):]
	for n := range len(tail) {
		if got := parse(tail[:n]); got.Methods != nil || len(got.Members) != 1 {
			t.Fatalf("%d bytes: %+v", n, got.Methods)
		}
	}
	first := 2 + methodFixed + 2 + 4 + 2 // the first parameter
	for name, c := range map[string][2]int{"count": {0, 9}, "length": {2, 3}, "shorter": {2, 60}, "version": {6, 2}, "name": {2 + 48, 9}, "parameters": {2 + 54, 9},
		"parameter length": {first, 2}, "parameter longer": {first, 255}, "parameter name": {first + 42, 60}} {
		bad := bytes.Clone(tail)
		bad[c[0]] = byte(c[1])
		if got := parse(bad); got.Methods != nil {
			t.Errorf("%s: %+v", name, got.Methods)
		}
	}
	if got := parse([]byte{0, 0}); got.Methods == nil || len(got.Methods) != 0 {
		t.Errorf("no methods: %+v", got.Methods)
	}
	long := strings.Repeat("x", 65536)
	for name, m := range map[string]Method{
		"name": {Name: long}, "text": {Name: "\u20ac"}, "parameters": {Parameters: make([]Parameter, 65536)},
		"parameter name": {Parameters: []Parameter{{Name: long}}}, "parameter text": {Parameters: []Parameter{{Type: "\u20ac"}}},
	} {
		if _, err := (DataType{Methods: []Method{m}}).Append(nil); !errors.Is(err, ErrMalformed) && !errors.Is(err, ErrValue) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := (DataType{Methods: make([]Method, 65536)}).Append(nil); !errors.Is(err, ErrMalformed) {
		t.Error(err)
	}
}

// fuzzMethod checks that a method that is accepted can be called with whatever
// it decodes, and that its result can be read.
func fuzzMethod(t *testing.T, types *Types, m Method, data []byte) {
	codec, err := types.MethodCodec(m)
	if err != nil || codec.InputSize() > 4096 || codec.ResultSize() > 4096 {
		return
	}
	for _, p := range m.Parameters {
		if e, ok := types.Lookup(p.Type); ok && e.Flags&typeFlagsAddress != 0 {
			t.Fatalf("%s: %s is flagged as an address", m.Name, p.Type)
		}
	}
	in, out := make([]byte, codec.InputSize()), make([]byte, codec.ResultSize())
	copy(in, data)
	copy(out, data)
	if v, err := codec.DecodeInputs(in); err == nil {
		if b, err := codec.EncodeInputs(v); err == nil && len(b) != len(in) {
			t.Fatalf("%s: %d bytes, want %d", m.Name, len(b), len(in))
		}
	}
	if v, o, err := codec.DecodeResult(out); err == nil {
		if b, err := codec.EncodeResult(v, o); err == nil && len(b) != len(out) {
			t.Fatalf("%s: %d bytes, want %d", m.Name, len(b), len(out))
		}
	}
}

// A conversion that fails gives no value, only an error. The codec has converted
// zeros with the same limits, so here they shrink after that.
func TestMethodCodecDecodeFails(t *testing.T) {
	types := table(t, structure("S", 2, item("a", "INT", 2, 0, 2)))
	for name, m := range map[string]Method{
		"return value": {Name: "M", ReturnType: "S", ReturnDataType: 65, ReturnSize: 2},
		"o":            {Name: "M", Parameters: []Parameter{param("o", "S", 65, 2, ParameterFlagOut)}},
	} {
		types.limits.Values = 100
		c, err := types.MethodCodec(m)
		if err != nil {
			t.Fatal(err)
		}
		types.limits.Values = 1
		if v, out, err := c.DecodeResult(make([]byte, 2)); !errors.Is(err, ErrTypeLimit) || !strings.Contains(err.Error(), name) || v != nil || out != nil {
			t.Errorf("%s: %v, %v, %v", name, v, out, err)
		}
	}
}

func TestEntrySize(t *testing.T) {
	if b, err := withSize(make([]byte, 5), 1, math.MaxUint32); err != nil || !bytes.Equal(b, []byte{0, 255, 255, 255, 255}) {
		t.Errorf("%x, %v", b, err)
	}
	if b, err := withSize(make([]byte, 5), 1, math.MaxUint32+1); b != nil || !errors.Is(err, ErrMalformed) {
		t.Errorf("%x, %v", b, err)
	}
}

// An entry that describes nothing has no methods.
func TestNoMethodOfUnknownType(t *testing.T) {
	if _, err := table(t, DataType{Name: "T", DataType: 65, Size: 8}).Method("T", "Start"); !errors.Is(err, ErrNoMethod) {
		t.Error(err)
	}
}
