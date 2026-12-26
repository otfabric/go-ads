// SPDX-License-Identifier: MIT

package adscodec

import (
	"bytes"
	"encoding/hex"
	"errors"
	"math"
	"os"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

const (
	twincat = "testdata/types/plc4x_twincat-3.1.4026_type-upload.bin"
	dotnet  = "testdata/types/beckhoff-dotnet_symbolic-server-8.0.123_type-upload.bin"
	methods = "testdata/types/beckhoff-dotnet_symbolic-server-8.0.123_methods_type-upload.bin"
)

func recorded(t testing.TB, file string, count uint32) *Types {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	list, err := ParseDataTypes(b, count)
	if err != nil {
		t.Fatal(err)
	}
	types, err := NewTypes(list, TypeLimits{})
	if err != nil {
		t.Fatal(err)
	}
	return types
}

// The type table of a TwinCAT 3 runtime, which has GUIDs, attributes and every
// kind of type.
func TestRecordedTwinCAT(t *testing.T) {
	types := recorded(t, twincat, 33)
	if got := types.List(); len(got) != 33 || got[0].Name != "BOOL" || got[0].Type != "BYTE" {
		t.Fatalf("%d types, %+v", len(got), got[0])
	}
	e, _ := types.Lookup("e_enum")
	if want := []EnumValue{{"Disabled", int64(0)}, {"Starting", int64(50)}, {"Running", int64(100)}, {"Stopping", int64(200)}, {"Unknown", int64(-99)}}; !reflect.DeepEqual(e.Enum, want) {
		t.Errorf("%+v", e.Enum)
	}
	if e, _ := types.Lookup("E_LintEnum"); len(e.Enum) != 3 || e.Enum[0].Value != int64(math.MinInt64) || e.Enum[2].Value != int64(math.MaxInt64) {
		t.Errorf("%+v", e.Enum)
	}
	text := func(s string, n int) string { return hex.EncodeToString(append([]byte(s), make([]byte, n-len(s))...)) }
	union := func(first bool, i int64, u uint64, r float64, s string) map[string]any {
		return map[string]any{"BOOL_": first, "INT_": i, "UDINT_": u, "REAL_": r, "STRING_": s}
	}
	zeros := func(n int) string { return strings.Repeat("00", n) }
	bits := map[string]any{"REAL_": 1.5}
	for i := range 33 {
		bits["Bit_"+string(rune('0'+i/10))+string(rune('0'+i%10))] = i == 0 || i == 2 || i == 15 || i == 16
		if i < 10 {
			bits["Bit_"+string(rune('0'+i))] = bits["Bit_0"+string(rune('0'+i))]
			delete(bits, "Bit_0"+string(rune('0'+i)))
		}
	}
	guid := map[string]any{"Data1": uint64(0x04030201), "Data2": uint64(0x0605), "Data3": uint64(0x0807),
		"Data4": []any{uint64(9), uint64(10), uint64(11), uint64(12), uint64(13), uint64(14), uint64(15), uint64(16)}}
	for _, c := range []struct {
		typ, data string
		want      any
		writable  bool
	}{
		{"BOOL", "01", true, true},
		{"BIT", "01", true, true},
		{"E_Enum", "9dff", int64(-99), true},
		{"INT (-4095..4095)", "fbff", int64(-5), true},
		{"HRESULT", "ffffffff", int64(-1), true},
		{"OTCID", "01000000", uint64(1), true},
		{"DT", "01000000", time.Unix(1, 0).UTC(), true},
		{"LTIME", "0100000000000000", time.Nanosecond, true},
		{"UXINT", "0100000000000000", uint64(1), true},
		{"PVOID", "0100000000000000", uint64(1), false},
		{"Tc2_System.T_MaxString", text("abc", 256), "abc", true},
		{"CLSID", "0102030405060708090a0b0c0d0e0f10", guid, true},
		{"ST_Bits", "05800000 0000c03f 01000000", bits, true},
		{"ST_EmptyStruct", "", map[string]any{}, true},
		{"POINTER TO ST_StandardTypes", "8877665544332211", uint64(0x1122334455667788), false},
		{"REFERENCE TO ST_StandardTypes", "8877665544332211", uint64(0x1122334455667788), false},
		{"FB_EmptyBlock", "0102030405060708", []byte{1, 2, 3, 4, 5, 6, 7, 8}, false},
		{"I_Interface", "0102030405060708", []byte{1, 2, 3, 4, 5, 6, 7, 8}, false},
		{"U_Union", "4142" + zeros(82), union(true, 0x4241, 0x4241, float64(math.Float32frombits(0x4241)), "AB"), false},
		{"ARRAY [0..2] OF U_Union", zeros(84) + "4142" + zeros(82) + zeros(84),
			[]any{union(false, 0, 0, 0, ""), union(true, 0x4241, 0x4241, float64(math.Float32frombits(0x4241)), "AB"), union(false, 0, 0, 0, "")}, false},
	} {
		b := unhex(t, c.data)
		got, err := types.Decode(c.typ, b)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %#v, %v; want %#v", c.typ, got, err, c.want)
			continue
		}
		back, err := types.Encode(c.typ, got)
		if c.writable && (err != nil || !bytes.Equal(back, b)) || !c.writable && !errors.Is(err, ErrUnsupportedType) {
			t.Errorf("%s: encoded %x, %v; want %x", c.typ, back, err, b)
		}
	}
}

func TestRecordedDotNet(t *testing.T) {
	types := recorded(t, dotnet, 16)
	for _, c := range []struct {
		typ, data string
		want      any
	}{
		{"ST_Sample", "01000000 4d000000 000000000000d0bf", map[string]any{"flag": true, "count": int64(77), "ratio": -0.25}},
		{"ARRAY [0..4] OF INT", "0100 feff 2c01 70fe ff7f", []any{int64(1), int64(-2), int64(300), int64(-400), int64(32767)}},
		{"E_Color", "03000000", int64(3)},
		{"T_Level", "d204", int64(1234)},
	} {
		b := unhex(t, c.data)
		got, err := types.Decode(c.typ, b)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %#v, %v", c.typ, got, err)
		}
		if back, err := types.Encode(c.typ, got); err != nil || !bytes.Equal(back, b) {
			t.Errorf("%s: %x, %v", c.typ, back, err)
		}
	}
	if b, err := types.Encode("ARRAY [0..4] OF INT", [5]int16{1, -2, 300, -400, 32767}); err != nil || hex.EncodeToString(b) != "0100feff2c0170feff7f" {
		t.Errorf("%x, %v", b, err)
	}
	for _, v := range []any{"Green", "green", 3, uint8(3)} {
		if b, err := types.Encode("E_Color", v); err != nil || b[0] != 3 {
			t.Errorf("%v: %x, %v", v, b, err)
		}
	}
	if _, err := types.Encode("E_Color", "Blue"); !errors.Is(err, ErrValue) {
		t.Error(err)
	}
	for v, want := range map[any]string{int64(2): "Yellow", uint8(1): "Red", 9: "", "x": "", -1: ""} {
		if got, ok := types.EnumName("E_Color", v); got != want || ok != (want != "") {
			t.Errorf("%v: %q", v, got)
		}
	}
}

func item(name, typ string, id, offset, size uint32) DataType {
	return DataType{Name: name, Type: typ, DataType: id, Offset: offset, Size: size}
}

func structure(name string, size uint32, members ...DataType) DataType {
	return DataType{Name: name, Size: size, DataType: 65, Members: members}
}

// What a structure hides must not be overwritten with zeros.
func TestEncodeRefuses(t *testing.T) {
	i, l := item("i", "INT", 2, 0, 2), item("l", "LREAL", 5, 8, 8)
	bit := item("b", "BIT", 33, 0, 1)
	bit.Flags = TypeFlagBitValues
	wide := bit
	wide.Size = 2
	static := i
	static.Name, static.Flags = "s", TypeFlagStatic
	types, err := NewTypes([]DataType{
		structure("aligned", 16, i, l),
		structure("bits", 2, bit),
		structure("front", 8, item("i", "INT", 2, 4, 2)),
		structure("middle", 24, i, item("l", "LREAL", 5, 16, 8)),
		structure("small", 4, i, item("c", "BYTE", 17, 3, 1)),
		structure("end", 8, i),
		structure("overlap", 4, i, item("j", "INT", 2, 1, 2)),
		structure("outside", 4, item("d", "DINT", 3, 0, 8)),
		structure("beyond", 4, item("d", "DINT", 3, 8, 4)),
		structure("wide", 1, wide),
		structure("static", 2, i, static),
		structure("twice", 4, i, item("i", "INT", 2, 2, 2)),
		structure("pointer", 8, item("p", "POINTER TO INT", 65, 0, 8)),
		structure("nested", 16, item("x", "front", 65, 0, 8), item("y", "nowhere", 65, 8, 8)),
		structure("bitpast", 1, DataType{Name: "b", Type: "BIT", DataType: 33, Offset: 8, Size: 1, Flags: TypeFlagBitValues}),
	}, TypeLimits{})
	if err != nil {
		t.Fatal(err)
	}
	one := map[string]any{"i": 1, "l": 2, "b": true, "c": 1, "j": 1, "d": 1, "s": 1, "p": 1, "x": map[string]any{"i": 1}, "y": 1}
	for name, want := range map[string]error{
		"front": ErrUnsupportedType, "middle": ErrUnsupportedType, "small": ErrUnsupportedType, "end": ErrUnsupportedType,
		"overlap": ErrUnsupportedType, "outside": ErrMalformed, "beyond": ErrUnsupportedType, "wide": ErrUnsupportedType,
		"static": ErrUnsupportedType, "twice": ErrMalformed, "pointer": ErrUnsupportedType, "nested": ErrUnsupportedType,
		"bits": ErrUnsupportedType, "bitpast": ErrUnsupportedType,
	} {
		e, _ := types.Lookup(name)
		v := map[string]any{}
		for _, m := range e.Members {
			v[m.Name] = one[m.Name]
		}
		if b, err := types.Encode(name, v); !errors.Is(err, want) || b != nil {
			t.Errorf("%s: %x, %v, want %v", name, b, err, want)
		}
	}
	for name, want := range map[string]error{"outside": ErrMalformed, "beyond": ErrMalformed, "wide": ErrUnsupportedType, "twice": ErrMalformed, "bitpast": ErrMalformed} {
		n, _ := types.SizeOf(name)
		if _, err := types.Decode(name, make([]byte, n)); !errors.Is(err, want) {
			t.Errorf("decode %s: %v", name, err)
		}
	}
	if v, err := types.Decode("static", []byte{1, 0}); err != nil || !reflect.DeepEqual(v, map[string]any{"i": int64(1)}) {
		t.Errorf("%v, %v", v, err)
	}
	if v, err := types.Decode("nested", make([]byte, 16)); err != nil || !reflect.DeepEqual(v, map[string]any{"x": map[string]any{"i": int64(0)}, "y": make([]byte, 8)}) {
		t.Errorf("%v, %v", v, err)
	}
	good := map[string]any{"i": 1, "l": 2}
	if b, err := types.Encode("aligned", good); err != nil || hex.EncodeToString(b) != "01000000000000000000000000000040" {
		t.Errorf("%x, %v", b, err)
	}
	for _, v := range []any{nil, 1, map[string]any{"i": 1}, map[string]any{"i": 1, "l": 2, "z": 3}, map[string]any{"i": 70000, "l": 2}, map[string]any{"i": nil, "l": 2}} {
		if _, err := types.Encode("aligned", v); !errors.Is(err, ErrValue) {
			t.Errorf("%v: %v", v, err)
		}
	}
	if _, err := types.Encode("aligned", map[string]any{"i": 70000, "l": 2}); !strings.HasPrefix(err.Error(), "i: ") {
		t.Errorf("no name in %q", err)
	}
	one8, _ := NewTypes([]DataType{structure("s", 1, bit)}, TypeLimits{})
	if b, err := one8.Encode("s", map[string]any{"b": true}); err != nil || b[0] != 1 {
		t.Errorf("%x, %v", b, err)
	}
	if _, err := one8.Encode("s", map[string]any{"b": 1}); !errors.Is(err, ErrValue) {
		t.Error(err)
	}
}

func TestArrays(t *testing.T) {
	grid := DataType{Name: "ARRAY [1..2,-1..1] OF INT", Type: "INT", DataType: 2, Size: 12, Dimensions: []Dimension{{1, 2}, {-1, 3}}}
	of := DataType{Name: "a", Type: "INT", DataType: 2, Size: 4, Dimensions: []Dimension{{0, 2}}} // the type is that of an element
	whole := DataType{Name: "g", Type: grid.Name, DataType: 65, Offset: 4, Size: 12, Dimensions: grid.Dimensions}
	big := DataType{Name: "big", Type: "INT", DataType: 2, Size: 12, Dimensions: []Dimension{{0, 1 << 31}, {0, 1 << 31}, {0, 4}}}
	odd := DataType{Name: "odd", Type: "INT", DataType: 2, Size: 5, Dimensions: []Dimension{{0, 2}}}
	none := DataType{Name: "none", Type: "INT", DataType: 2, Dimensions: []Dimension{{0, 0}}}
	hollow := DataType{Name: "hollow", Type: "INT", DataType: 2, Dimensions: []Dimension{{0, math.MaxUint32}}}
	types, err := NewTypes([]DataType{grid, structure("s", 16, of, whole), big, odd, none, hollow}, TypeLimits{})
	if err != nil {
		t.Fatal(err)
	}
	g := []any{[]any{int64(1), int64(2), int64(3)}, []any{int64(4), int64(5), int64(6)}}
	raw := unhex(t, "010002000300040005000600")
	if v, err := types.Decode(grid.Name, raw); err != nil || !reflect.DeepEqual(v, g) {
		t.Errorf("%v, %v", v, err)
	}
	if b, err := types.Encode(grid.Name, [][]int{{1, 2, 3}, {4, 5, 6}}); err != nil || !bytes.Equal(b, raw) {
		t.Errorf("%x, %v", b, err)
	}
	both := map[string]any{"a": []any{int64(8), int64(9)}, "g": g}
	b, err := types.Encode("s", both)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := types.Decode("s", b); err != nil || !reflect.DeepEqual(v, both) {
		t.Errorf("%v, %v", v, err)
	}
	for _, v := range []any{nil, 1, []int{1}, [][]int{{1, 2, 3}}, [][]int{{1, 2}, {3, 4}}, []any{nil, nil}} {
		if _, err := types.Encode(grid.Name, v); !errors.Is(err, ErrValue) {
			t.Errorf("%v: %v", v, err)
		}
	}
	if _, err := types.Encode(grid.Name, [][]int{{1, 2, 3}, {4, 70000, 6}}); err == nil || !strings.HasPrefix(err.Error(), "[2]: [0]: ") {
		t.Errorf("the place is not in %v", err)
	}
	for _, name := range []string{"big", "odd", "hollow"} {
		n, _ := types.SizeOf(name)
		if _, err := types.Decode(name, make([]byte, n)); !errors.Is(err, ErrMalformed) {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := types.Encode(name, []int{}); !errors.Is(err, ErrMalformed) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if v, err := types.Decode("none", nil); err != nil || !reflect.DeepEqual(v, []any{}) {
		t.Errorf("%v, %v", v, err)
	}
	if b, err := types.Encode("none", []int{}); err != nil || len(b) != 0 {
		t.Errorf("%x, %v", b, err)
	}
}

func TestTypeCyclesAndLimits(t *testing.T) {
	self := structure("s", 8, item("next", "POINTER TO s", 65, 0, 8))
	if _, err := NewTypes([]DataType{self, {Name: "INT32", Type: "INT32", DataType: 3, Size: 4}}, TypeLimits{}); err != nil {
		t.Errorf("a pointer to itself: %v", err)
	}
	for name, list := range map[string][]DataType{
		"member": {structure("s", 0, item("s", "S", 65, 0, 0))},
		"longer": {structure("a", 4, item("b", "b", 65, 0, 4)), {Name: "b", Type: "c", Size: 4}, {Name: "c", Type: "a", Size: 4, Dimensions: []Dimension{{0, 1}}}},
	} {
		if _, err := NewTypes(list, TypeLimits{}); !errors.Is(err, ErrMalformed) || !strings.Contains(err.Error(), "contains itself") {
			t.Errorf("%s: %v", name, err)
		}
	}
	name := func(i int) string { return "t" + string(rune('A'+i)) }
	var chain, tree []DataType
	for i := range 20 {
		chain = append(chain, DataType{Name: name(i), Type: name(i + 1), Size: 4})
		next := name(i + 1)
		tree = append(tree, structure(name(i), 4, item("a", next, 65, 0, 4), item("b", next, 65, 0, 4)))
	}
	reversed := append([]DataType(nil), chain...)
	for i := range reversed {
		reversed[i] = chain[len(chain)-1-i]
	}
	for _, list := range [][]DataType{chain, reversed} {
		if _, err := NewTypes(list, TypeLimits{Depth: 20}); err != nil {
			t.Error(err)
		}
		if _, err := NewTypes(list, TypeLimits{Depth: 19}); !errors.Is(err, ErrTypeLimit) {
			t.Error(err)
		}
	}
	if _, err := NewTypes([]DataType{{Name: "a", Type: "INT", Size: 2, Dimensions: make([]Dimension, 65)}}, TypeLimits{}); !errors.Is(err, ErrTypeLimit) {
		t.Error(err)
	}
	if _, err := NewTypes(nil, TypeLimits{Depth: -1}); !errors.Is(err, ErrTypeLimit) {
		t.Error(err)
	}
	// Four bytes that would become a million values.
	types, err := NewTypes(tree, TypeLimits{Values: 1000})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := types.Decode("tA", make([]byte, 4)); !errors.Is(err, ErrTypeLimit) {
		t.Error(err)
	}
	few, _ := NewTypes([]DataType{{Name: "a", Type: "BYTE", DataType: 17, Size: 100, Dimensions: []Dimension{{0, 100}}}, {Name: "huge", Size: 1 << 31}}, TypeLimits{Values: 50})
	if _, err := few.Encode("a", make([]byte, 100)); !errors.Is(err, ErrTypeLimit) {
		t.Error(err)
	}
	if _, err := few.Encode("huge", 1); !errors.Is(err, ErrTypeLimit) {
		t.Error(err)
	}
}

// An address and a type with methods are refused wherever they are.
func TestEncodeRefusesAddressesAndMethods(t *testing.T) {
	methods := DataType{Name: "FB", DataType: 65, Size: 2, Flags: TypeFlagMethods, Members: []DataType{item("i", "INT", 2, 0, 2)}}
	table := []DataType{
		{Name: "PVOID", Type: "UXINT", DataType: 65, Size: 8},
		{Name: " PVOID", Type: "UXINT", DataType: 65, Size: 8},
		{Name: "T_Alias", Type: "PVOID", DataType: 65, Size: 8},
		{Name: "T_Alias2", Type: "T_Alias", DataType: 65, Size: 8},
		{Name: "T_Array", Type: "PVOID", DataType: 65, Size: 16, Dimensions: []Dimension{{0, 2}}},
		structure("S", 8, item("p", "PVOID", 65, 0, 8)),
		structure("S_Lib", 8, item("p", "Tc2_System.pvoid", 21, 0, 8)),
		structure("S_Array", 16, DataType{Name: "p", Type: "PVOID", DataType: 65, Size: 16, Dimensions: []Dimension{{0, 2}}}),
		methods,
		{Name: "FB_Alias", Type: "FB", DataType: 65, Size: 2},
		{Name: "FB_Array", Type: "FB", DataType: 65, Size: 4, Dimensions: []Dimension{{0, 2}}},
		structure("FB_In", 2, item("f", "FB", 65, 0, 2)),
		{Name: "FB_Number", DataType: 2, Size: 2, Flags: TypeFlagMethods},
	}
	types, err := NewTypes(table, TypeLimits{})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range table {
		v, err := types.Decode(e.Name, make([]byte, e.Size))
		if err != nil {
			t.Errorf("%s: %v", e.Name, err)
		}
		if b, err := types.Encode(e.Name, v); !errors.Is(err, ErrUnsupportedType) || b != nil {
			t.Errorf("%s: %x, %v", e.Name, b, err)
		}
	}
}

// Every part counts: arrays in arrays, bits, and members that have no bytes.
func TestTypeBudget(t *testing.T) {
	bitN := func(name string, at uint32) DataType {
		return DataType{Name: name, Type: "BIT", DataType: 33, Offset: at, Size: 1, Flags: TypeFlagBitValues}
	}
	static := DataType{Name: "x", Type: "INT", DataType: 2, Size: 2, Flags: TypeFlagStatic}
	list := []DataType{
		{Name: "grid", Type: "BYTE", DataType: 17, Size: 4, Dimensions: []Dimension{{0, 4}, {0, 1}, {0, 1}}},                     // 1 + 4 + 4 arrays, 4 values
		structure("grids", 4, DataType{Name: "g", Type: "BYTE", DataType: 17, Size: 4, Dimensions: []Dimension{{0, 2}, {0, 2}}}), // 1 + 1 + 2 + 4
		structure("bits", 1, bitN("a", 0), bitN("b", 1), bitN("c", 2)),                                                           // 1 + 3
		structure("static", 0, static, DataType{Name: "y", Offset: OffsetNone}),                                                  // 1 + 2
		structure("text", 4, item("s", "STRING(3)", 30, 0, 4)),                                                                   // 1 + 1
	}
	for name, parts := range map[string]int{"grid": 13, "grids": 8, "bits": 4, "static": 3, "text": 2} {
		for left := parts - 1; left <= parts; left++ {
			types, err := NewTypes(list, TypeLimits{Values: left})
			if err != nil {
				t.Fatal(err)
			}
			n, _ := types.SizeOf(name)
			v, err := types.Decode(name, make([]byte, n))
			if left == parts && err != nil || left < parts && !errors.Is(err, ErrTypeLimit) {
				t.Errorf("decode %s with %d parts: %v", name, left, err)
			}
			if name == "static" {
				continue
			}
			if left < parts {
				free, _ := NewTypes(list, TypeLimits{})
				v, _ = free.Decode(name, make([]byte, n))
			}
			_, err = types.Encode(name, v)
			if left == parts && err != nil || left < parts && !errors.Is(err, ErrTypeLimit) {
				t.Errorf("encode %s with %d parts: %v", name, left, err)
			}
		}
	}
}

// A type or a member can claim any size: nothing is allocated for it before
// the limits are checked.
func TestTypeBytes(t *testing.T) {
	union := structure("union", 8)
	for i := range 4 {
		union.Members = append(union.Members, item(string(rune('a'+i)), "STRING(7)", 30, 0, 8))
	}
	types, err := NewTypes([]DataType{{Name: "huge", DataType: 65, Size: 1 << 30}, union,
		structure("liar", 4, item("s", "STRING(1000000)", 30, 0, 4)), {Name: "nine", Type: "BYTE", DataType: 17, Size: 32, Dimensions: []Dimension{{0, 32}}}}, TypeLimits{Bytes: 31})
	if err != nil {
		t.Fatal(err)
	}
	// 4 members of 8 bytes each are 32.
	if _, err := types.Decode("union", make([]byte, 8)); !errors.Is(err, ErrTypeLimit) {
		t.Error(err)
	}
	if _, err := types.Decode("nowhere", make([]byte, 32)); !errors.Is(err, ErrUnsupportedType) {
		t.Error(err)
	}
	for _, name := range []string{"nine", "STRING(31)"} {
		if _, err := types.Decode(name, make([]byte, 32)); !errors.Is(err, ErrTypeLimit) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, c := range map[string]struct {
		v    any
		want error
	}{
		"huge": {nil, ErrTypeLimit}, "nine": {make([]byte, 32), ErrTypeLimit}, "STRING(1000000)": {"a", ErrTypeLimit},
		"liar": {map[string]any{"s": "a"}, ErrMalformed},
	} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err := types.Encode(name, c.v)
		runtime.ReadMemStats(&after)
		if n := after.TotalAlloc - before.TotalAlloc; !errors.Is(err, c.want) || n > 100_000 {
			t.Errorf("%s: %v, %d bytes", name, err, n)
		}
	}
	if _, err := NewTypes(nil, TypeLimits{Bytes: -1}); !errors.Is(err, ErrTypeLimit) {
		t.Error(err)
	}
	wide := structure("wide", 1)
	wide.Members = make([]DataType, 65535)
	for i := range wide.Members {
		wide.Members[i].Offset = OffsetNone
	}
	many, err := NewTypes([]DataType{wide, {Name: "many", Type: "wide", DataType: 65, Size: 1 << 20, Dimensions: []Dimension{{0, 1 << 20}}}}, TypeLimits{Values: 1000})
	if err != nil {
		t.Fatal(err)
	}
	if n := testing.AllocsPerRun(1, func() {
		if _, err := many.Decode("many", make([]byte, 1<<20)); !errors.Is(err, ErrTypeLimit) {
			t.Error(err)
		}
	}); n > 50 {
		t.Errorf("%v allocations", n)
	}
}

func TestComposed(t *testing.T) {
	types, err := NewTypes([]DataType{
		structure("S", 2, item("i", "INT", 2, 0, 2)), {Name: "A", Type: "B", Size: 2}, {Name: "B", Type: "s", Size: 2},
		{Name: "L", Type: "INT", DataType: 2, Size: 4, Dimensions: []Dimension{{0, 2}}},
		// The names of elementary types say what they are, whatever the table does.
		{Name: "INT", Type: "FOO", Size: 2}, {Name: "FOO", Type: "INT", Size: 2}, structure("DINT", 4, item("i", "INT", 2, 0, 2)),
		{Name: "POINTER TO S", Type: "S", Size: 8}, {Name: "PVOID", Type: "S", Size: 8}, {Name: "E", Size: 2},
	}, TypeLimits{})
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"S": "S", "a": "S", "L": "L", "INT": "", "FOO": "", "DINT": "", "POINTER TO S": "", "PVOID": "", "E": "", "x": "", "": ""} {
		if e, ok := types.Composed(DataType{Type: name}); e.Name != want || ok != (want != "") {
			t.Errorf("%s: %+v", name, e)
		}
	}
	m := DataType{Name: "m", Type: "S", Size: 4, Dimensions: []Dimension{{0, 2}}}
	if e, ok := types.Composed(m); !ok || e.Name != "m" {
		t.Errorf("%+v", e)
	}
	if _, ok := (*Types)(nil).Composed(DataType{Type: "S"}); ok {
		t.Error("a nil table has something")
	}
}

// The dimensions of a member and the type of its elements add up.
func TestTypeDepthOfArrayMembers(t *testing.T) {
	in := structure("in", 2, item("i", "INT", 2, 0, 2))                                                          // 1
	whole := DataType{Name: "whole", Type: "in", DataType: 65, Size: 8, Dimensions: []Dimension{{0, 2}, {0, 2}}} // 1 + 1 + 2
	of := func(typ string, dimensions ...Dimension) DataType {
		return structure("out", 8, DataType{Name: "a", Type: typ, DataType: 65, Size: 8, Dimensions: dimensions})
	}
	two := []Dimension{{0, 2}, {0, 2}}
	for name, c := range map[string]struct {
		out   DataType
		depth int
	}{
		"structures":           {of("in", two...), 4},           // out, 2 dimensions, in
		"numbers":              {of("INT", Dimension{0, 4}), 2}, // out, 1 dimension
		"a type for the array": {of("whole", two...), 5},        // out, whole with its dimensions, in
		"no dimensions":        {of("whole"), 5},
	} {
		list := []DataType{c.out, in, whole}
		if name == "structures" || name == "numbers" {
			list = list[:2]
		}
		if _, err := NewTypes(list, TypeLimits{Depth: c.depth}); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := NewTypes(list, TypeLimits{Depth: c.depth - 1}); !errors.Is(err, ErrTypeLimit) {
			t.Errorf("%s with a level less: %v", name, err)
		}
	}
}

func TestTypesLookup(t *testing.T) {
	var none *Types
	if v, err := none.Decode("INT", []byte{1, 0}); err != nil || v != int64(1) {
		t.Errorf("%v, %v", v, err)
	}
	if b, err := none.Encode("INT", 1); err != nil || len(b) != 2 {
		t.Errorf("%x, %v", b, err)
	}
	if _, ok := none.EnumName("INT", 1); ok || none.List() != nil {
		t.Error("a nil table has something")
	}
	for _, err := range []error{
		func() error { _, err := none.Decode("ST_X", nil); return err }(),
		func() error { _, err := none.Encode("ST_X", nil); return err }(),
	} {
		if !errors.Is(err, ErrUnsupportedType) {
			t.Error(err)
		}
	}
	types, err := NewTypes([]DataType{
		{Name: "T_A", Type: "INT", DataType: 2, Size: 2}, {Name: "t_a", Type: "DINT", DataType: 3, Size: 4},
		{Name: "T_Wrong", Type: "DINT", DataType: 3, Size: 2}, {Name: "T_Over", Type: "T_A", DataType: 2, Size: 4},
		{Name: "__XINT", DataType: 65, Size: 4}, {Name: "XINT", DataType: 65, Size: 8}, {Name: "__UXINT", DataType: 65, Size: 4},
		{Name: "T_S", DataType: 30, Size: 4}, {Name: "T_W", DataType: 31, Size: 4}, {Name: "T_E", DataType: 65, Type: "T_A", Size: 2},
	}, TypeLimits{})
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]uint32{"T_A": 2, "t_a": 4, "t_A": 2} {
		if e, ok := types.Lookup(name); !ok || e.Size != want {
			t.Errorf("%s: %+v", name, e)
		}
	}
	if _, ok := types.Lookup("x"); ok {
		t.Error("found x")
	}
	for name, want := range map[string]any{"__XINT": int64(-1), "__UXINT": uint64(math.MaxUint32), "t_a": int64(-1)} {
		if v, err := types.Decode(name, unhex(t, "ffffffff")); err != nil || v != want {
			t.Errorf("%s: %v, %v", name, v, err)
		}
	}
	if v, err := types.Decode("XINT", unhex(t, "ffffffffffffffff")); err != nil || v != int64(-1) {
		t.Errorf("%v, %v", v, err)
	}
	for _, name := range []string{"T_S", "T_W"} {
		if v, err := types.Decode(name, unhex(t, "41000000")); err != nil || v != "A" {
			t.Errorf("%s: %v, %v", name, v, err)
		}
	}
	for name, size := range map[string]int{"T_Wrong": 2, "T_Over": 4, "T_A": 3} {
		if _, err := types.Decode(name, make([]byte, size)); !errors.Is(err, ErrMalformed) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, name := range []string{"T_Wrong", "T_Over"} {
		if _, err := types.Encode(name, 1); !errors.Is(err, ErrMalformed) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, ok := types.EnumName("T_E", 1); ok {
		t.Error("T_E has no names")
	}
}

func TestDataTypeCodec(t *testing.T) {
	enum := DataType{Name: "E", Type: "UINT", Comment: "c", DataType: 18, Size: 2, Flags: TypeFlagDataType | TypeFlagEnum, Enum: []EnumValue{{"A", uint64(1)}, {"B", uint64(65535)}}}
	m := item("m", "INT", 2, 2, 2)
	m.Flags = TypeFlagDataItem
	m.Dimensions = []Dimension{{-1, 1}}
	s := structure("S", 4, m)
	s.Flags = TypeFlagDataType
	b, err := enum.Append(nil)
	if err == nil {
		b, err = s.Append(b)
	}
	if err != nil {
		t.Fatal(err)
	}
	if got, err := ParseDataTypes(b, 2); err != nil || !reflect.DeepEqual(got, []DataType{enum, s}) {
		t.Errorf("%+v, %v", got, err)
	}
	for _, n := range []uint32{1, 3, math.MaxUint32} {
		if _, err := ParseDataTypes(b, n); !errors.Is(err, ErrMalformed) {
			t.Errorf("%d types: %v", n, err)
		}
	}
	first, _ := enum.Append(nil)
	for n := range len(first) {
		if _, _, err := ParseDataType(first[:n]); !errors.Is(err, ErrMalformed) {
			t.Fatalf("%d bytes: %v", n, err)
		}
	}
	for at, v := range map[int]byte{0: 41, 4: 2, 33: 1, 35: 1, 38: 9, 40: 9, 43: 1} {
		bad := bytes.Clone(first)
		bad[at] = v
		if _, _, err := ParseDataType(bad); !errors.Is(err, ErrMalformed) {
			t.Errorf("byte %d: %v", at, err)
		}
	}
	deep := structure("d", 0)
	for range maxTypeNesting + 1 {
		deep = structure("d", 0, deep)
	}
	long := strings.Repeat("x", 65536)
	for name, d := range map[string]DataType{
		"depth": deep, "name": {Name: long}, "text": {Name: "\u20ac"}, "dimensions": {Dimensions: make([]Dimension, 65536)},
		"enumeration of LREAL": {DataType: 5, Size: 8, Enum: []EnumValue{{"a", 1}}},
		"enumeration value":    {DataType: 2, Size: 2, Enum: []EnumValue{{"a", 70000}}},
		"enumeration name":     {DataType: 2, Size: 2, Enum: []EnumValue{{long[:256], 1}}},
		"enumeration text":     {DataType: 2, Size: 2, Enum: []EnumValue{{"\u20ac", 1}}},
	} {
		if _, err := d.Append(nil); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// The names of an enumeration come after data of any length. When that cannot
// be read, the names are left out and the type can still be used.
func TestEnumBehindOtherData(t *testing.T) {
	base := DataType{Name: "E", Type: "INT", DataType: 2, Size: 2}
	head, err := base.Append(nil)
	if err != nil {
		t.Fatal(err)
	}
	build := func(flags uint32, tail string) DataType {
		b := append(bytes.Clone(head), unhex(t, tail)...)
		le.PutUint32(b, uint32(len(b)))
		le.PutUint32(b[28:], flags|TypeFlagEnum|TypeFlagDataType)
		e, _, err := ParseDataType(b)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	const names = "0100 01 4100 0700"
	all := TypeFlagGUID | TypeFlagCopyMask | TypeFlagMethods | TypeFlagAttributes
	guid := strings.Repeat("11", 16)
	for name, e := range map[string]DataType{
		"alone":      build(0, names),
		"everything": build(all, guid+"ffff"+"0100 06000000 aabb"+"0100 01 02 6100 626300"+names),
	} {
		if !reflect.DeepEqual(e.Enum, []EnumValue{{"A", int64(7)}}) {
			t.Errorf("%s: %+v", name, e.Enum)
		}
	}
	for name, e := range map[string]DataType{
		"attribute without its end": build(TypeFlagAttributes, "0100 01 02 6100 626364"+names),
		"method of 3 bytes":         build(TypeFlagMethods, "0100 03000000"+names),
		"method too long":           build(TypeFlagMethods, "0100 ffffffff"+names),
		"nothing":                   build(0, ""),
		"a value is missing":        build(0, "0200 01 4100 0700"),
		"no GUID":                   build(TypeFlagGUID, ""),
	} {
		if e.Enum != nil || e.Flags&TypeFlagEnum == 0 {
			t.Errorf("%s: %+v", name, e)
		}
	}
	base.DataType = 65
	if e := (DataType{DataType: 65, Size: 2}).parseEnum(&cursor{b: unhex(t, names)}); e != nil {
		t.Error(e)
	}
}

// Whatever a device sends, a table that is accepted can decode and encode
// without a panic, and what is written comes back the same.
func FuzzDataTypes(f *testing.F) {
	for file, n := range map[string]uint32{twincat: 33, dotnet: 16, methods: 11} {
		b, err := os.ReadFile(file)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b, n, []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10})
	}
	f.Fuzz(func(t *testing.T, b []byte, count uint32, data []byte) {
		list, err := ParseDataTypes(b, count)
		if err != nil {
			return
		}
		types, err := NewTypes(list, TypeLimits{Values: 5000})
		if err != nil {
			return
		}
		for _, e := range list {
			if again, err := e.Append(nil); err == nil {
				first, _, err := ParseDataType(again)
				if err != nil {
					t.Fatalf("%+v: %v", e, err)
				}
				if twice, err := first.Append(nil); err != nil || !bytes.Equal(twice, again) {
					t.Fatalf("%x\n%x, %v", again, twice, err)
				}
			}
			for _, m := range e.Methods {
				fuzzMethod(t, types, m, data)
			}
			if e.Size > 4096 {
				continue
			}
			value := make([]byte, e.Size)
			copy(value, data)
			v, err := types.Decode(e.Name, value)
			if err != nil {
				continue
			}
			out, err := types.Encode(e.Name, v)
			if err != nil {
				continue
			}
			n, err := types.Decode(e.Name, out)
			if err != nil {
				t.Fatalf("%s: %v does not come back: %v", e.Name, v, err)
			}
			if out2, err := types.Encode(e.Name, n); err != nil || !bytes.Equal(out, out2) {
				t.Fatalf("%s: %x, then %x, %v", e.Name, out, out2, err)
			}
		}
	})
}
