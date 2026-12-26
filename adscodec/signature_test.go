// SPDX-License-Identifier: MIT

package adscodec

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"
)

// Every way in which a table can say that a value is an address, or say nothing
// about it, in every place of a method.
func TestSignatures(t *testing.T) {
	two := []Dimension{{0, 2}}
	number := DataType{Name: "L", Type: "ULINT", DataType: 21, Size: 8}
	flagged := func(e DataType, flags uint32) DataType { e.Flags |= flags; return e }
	member := item("m", "ULINT", 21, 0, 8)
	array := DataType{Name: "m", Type: "L", DataType: 21, Size: 16, Dimensions: two}
	parts := item("m", "ULINT", 21, 0, 8)
	parts.Members = []DataType{item("p", "PVOID", 65, 0, 8)}
	type entries = []DataType
	bad := map[string]entries{
		"nothing": {}, "under it is unknown": {{Name: "T", Type: "Other", DataType: 21, Size: 8}},
		"alias of a pointer":            {{Name: "T", Type: "POINTER TO INT", DataType: 21, Size: 8}},
		"alias of a reference":          {{Name: "T", Type: "REFERENCE TO INT", DataType: 21, Size: 8}},
		"alias of PVOID":                {{Name: "PVOID", Type: "UXINT", DataType: 65, Size: 8}, {Name: "T", Type: "PVOID", DataType: 21, Size: 8}},
		"alias of an unknown":           {{Name: "U", Type: "Other", DataType: 21, Size: 8}, {Name: "T", Type: "U", DataType: 21, Size: 8}},
		"elementary with a flag":        {flagged(DataType{Name: "ULINT", DataType: 21, Size: 8}, 1<<10), {Name: "T", Type: "ULINT", DataType: 21, Size: 8}},
		"elementary with another size":  {{Name: "ULINT", DataType: 21, Size: 4}, {Name: "T", Type: "ULINT", DataType: 21, Size: 8}},
		"elementary with another ID":    {{Name: "ULINT", DataType: 5, Size: 8}, {Name: "T", Type: "ULINT", DataType: 21, Size: 8}},
		"elementary with another type":  {{Name: "ULINT", Type: "Other", DataType: 21, Size: 8}, {Name: "T", Type: "ULINT", DataType: 21, Size: 8}},
		"elementary with members":       {{Name: "ULINT", DataType: 21, Size: 8, Members: entries{member}}, {Name: "T", Type: "ULINT", DataType: 21, Size: 8}},
		"alias of a REAL as a DINT":     {{Name: "R", Type: "LREAL", DataType: 5, Size: 8}, {Name: "T", Type: "R", DataType: 21, Size: 8}},
		"member of a REAL as a DINT":    {{Name: "R", Type: "LREAL", DataType: 5, Size: 8}, structure("T", 8, item("m", "R", 21, 0, 8))},
		"second reference":              {{Name: "R", Type: "LREAL", DataType: 5, Size: 8}, structure("T", 16, item("m", "R", 5, 0, 8), item("n", "R", 21, 8, 8))},
		"elements with another ID":      {{Name: "R", Type: "LREAL", DataType: 5, Size: 8}, structure("T", 16, DataType{Name: "m", Type: "R", DataType: 21, Size: 16, Dimensions: two})},
		"array with another ID":         {{Name: "A", Type: "LREAL", DataType: 5, Size: 16, Dimensions: two}, structure("T", 16, item("m", "A", 21, 0, 16))},
		"structure with a number's ID":  {structure("S", 8, member), structure("T", 8, item("m", "S", 21, 0, 8))},
		"structure that has one":        {{Name: "T", DataType: 21, Size: 8, Members: entries{member}}},
		"elementary as wide":            {{Name: "ULINT", Type: "LREAL", DataType: 21, Size: 8}, {Name: "T", Type: "ULINT", DataType: 21, Size: 8}},
		"DINT as a REAL":                {{Name: "DINT", Type: "REAL", DataType: 3, Size: 4}, structure("T", 4, item("m", "DINT", 3, 0, 4))},
		"BYTE as a BOOL":                {{Name: "BYTE", Type: "BOOL", DataType: 17, Size: 1}, structure("T", 1, item("m", "BYTE", 17, 0, 1))},
		"enumeration of a REAL":         {{Name: "T", Type: "LREAL", DataType: 5, Size: 8, Enum: []EnumValue{{"a", int64(1)}}}},
		"alias with another ID":         {{Name: "T", Type: "ULINT", DataType: 5, Size: 8}},
		"alias with another size":       {{Name: "D", Type: "INT", DataType: 2, Size: 8}, {Name: "T", Type: "D", DataType: 21, Size: 8}},
		"member unknown":                {structure("T", 8, item("m", "Other", 21, 0, 8))},
		"member with another ID":        {structure("T", 8, item("m", "ULINT", 5, 0, 8))},
		"member with another size":      {structure("T", 8, item("m", "L", 21, 0, 8)), {Name: "L", Type: "UDINT", DataType: 19, Size: 4}},
		"member that describes itself":  {structure("T", 8, parts)},
		"member without bytes":          {structure("T", 8, member, DataType{Name: "s", Type: "INT", DataType: 2, Size: 2, Offset: OffsetNone})},
		"array and structure":           {{Name: "T", Type: "ULINT", DataType: 21, Size: 8, Dimensions: []Dimension{{0, 1}}, Members: entries{member}}},
		"empty array in a structure":    {structure("T", 8, member, DataType{Name: "e", Type: "ULINT", DataType: 21, Offset: 8, Dimensions: []Dimension{{0, 0}}})},
		"interface without a flag":      {{Name: "T", DataType: 65, Size: 8}},
		"structure that is an address":  {{Name: "S", DataType: 65, Size: 8, Flags: 1 << 10, Members: entries{member}}, {Name: "T", Type: "S", DataType: 65, Size: 8}},
		"array of references in a type": {{Name: "A", Type: "REFERENCE TO INT", DataType: 65, Size: 8, Dimensions: []Dimension{{0, 1}}}, structure("T", 8, item("m", "A", 65, 0, 8))},
	}
	for bit := range 32 {
		flag := uint32(1) << bit
		if flag&typeFlagsValue != 0 {
			continue
		}
		of := func(place string) string { return fmt.Sprintf("flag %#x of %s", flag, place) }
		bad[of("the type")] = entries{flagged(DataType{Name: "T", Type: "ULINT", DataType: 21, Size: 8}, flag)}
		bad[of("the type under it")] = entries{flagged(number, flag), {Name: "T", Type: "L", DataType: 21, Size: 8}}
		bad[of("the type of a member")] = entries{flagged(number, flag), structure("T", 8, item("m", "L", 21, 0, 8))}
		bad[of("a type two levels down")] = entries{flagged(number, flag), structure("S", 8, item("m", "L", 21, 0, 8)), structure("T", 8, item("s", "S", 65, 0, 8))}
		bad[of("the elements")] = entries{flagged(number, flag), {Name: "A", Type: "L", DataType: 21, Size: 8, Dimensions: []Dimension{{0, 1}}}, structure("T", 8, item("m", "A", 21, 0, 8))}
		if flag != TypeFlagBitValues {
			bad[of("a member")] = entries{structure("T", 8, flagged(member, flag))}
			bad[of("a member that is an array")] = entries{number, structure("T", 16, flagged(array, flag))}
		}
	}
	good := map[string]entries{
		"alias":          {{Name: "T", Type: "ULINT", DataType: 21, Size: 8, Flags: typeFlagsValue &^ TypeFlagEnum}},
		"ID only":        {{Name: "T", DataType: 21, Size: 8}},
		"as wide":        {{Name: "UXINT", DataType: 65, Size: 8}, {Name: "T", Type: "UXINT", DataType: 65, Size: 8}},
		"structure":      {structure("T", 8, flagged(member, typeFlagsValue))},
		"arrays":         {number, {Name: "A", Type: "L", DataType: 21, Size: 16, Dimensions: two}, structure("T", 32, array, item("n", "A", 21, 16, 16))},
		"BOOL as a BYTE": {{Name: "BOOL", Type: "BYTE", DataType: 33, Size: 1}, structure("T", 1, item("m", "BOOL", 33, 0, 1))},
		"without an ID":  {{Name: "R", Type: "LREAL", DataType: 65, Size: 8}, structure("T", 16, item("m", "R", 5, 0, 8), item("n", "R", 0, 8, 8))},
		"text":           {structure("T", 8, item("s", "STRING(7)", 30, 0, 8))},
	}
	for name, list := range bad {
		signatures(t, name, list, false)
	}
	for name, list := range good {
		signatures(t, name, list, true)
	}
	// Names that are elementary need no table, and are checked all the same.
	for name, m := range map[string]Method{
		"ID":   {Name: "M", Parameters: []Parameter{param("a", "ULINT", 5, 8, ParameterFlagIn)}},
		"size": {Name: "M", Parameters: []Parameter{param("a", "ULINT", 21, 4, ParameterFlagIn)}},
	} {
		if _, err := (*Types)(nil).MethodCodec(m); !errors.Is(err, ErrUnsupportedType) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := (*Types)(nil).MethodCodec(Method{Name: "M", Parameters: []Parameter{param("a", "ULINT", 21, 8, ParameterFlagIn)}}); err != nil {
		t.Error(err)
	}
}

// signatures makes methods with T as an input, an output and the return value.
func signatures(t *testing.T, name string, list []DataType, ok bool) {
	t.Helper()
	types, err := NewTypes(list, TypeLimits{})
	if err != nil {
		t.Errorf("%s: %v", name, err)
		return
	}
	size, id := uint32(8), uint32(0)
	if e, found := types.Lookup("T"); found {
		size = e.Size
	}
	for place, m := range map[string]Method{
		"input": {Name: "M", Parameters: []Parameter{param("a", "T", id, size, ParameterFlagIn)}}, "output": {Name: "M", Parameters: []Parameter{param("a", "T", id, size, ParameterFlagOut)}},
		"return value": {Name: "M", ReturnType: "T", ReturnDataType: id, ReturnSize: size},
	} {
		if _, err := types.MethodCodec(m); (err == nil) != ok || err != nil && !errors.Is(err, ErrUnsupportedType) {
			t.Errorf("%s, %s: %v", name, place, err)
		}
	}
}

// A value is not written either where a flag says that there is an address.
func TestEncodeRefusesFlaggedAddresses(t *testing.T) {
	for _, flag := range []uint32{1 << 2, 1 << 3, 1 << 10, 1 << 23, 1 << 27} {
		m := item("p", "ULINT", 21, 0, 8)
		m.Flags |= flag
		types := table(t, DataType{Name: "P", Type: "ULINT", DataType: 21, Size: 8, Flags: flag}, structure("S", 8, item("p", "P", 21, 0, 8)), structure("M", 8, m))
		for typ, v := range map[string]any{"P": 1, "S": map[string]any{"p": 1}, "M": map[string]any{"p": 1}} {
			if _, err := types.Encode(typ, v); !errors.Is(err, ErrUnsupportedType) {
				t.Errorf("%#x, %s: %v", flag, typ, err)
			}
			if _, err := types.Decode(typ, make([]byte, 8)); err != nil {
				t.Errorf("%#x, %s: %v", flag, typ, err)
			}
		}
	}
}

// Memory is at least what a call takes, and not many times that.
func TestMethodCodecMemory(t *testing.T) {
	list := []DataType{structure("Pair", 2, item("a", "SINT", 16, 0, 1), item("b", "SINT", 16, 1, 1))}
	big := func(name, typ string, id, each uint32, dimensions ...Dimension) string {
		n := uint32(1)
		for _, d := range dimensions {
			n *= d.Length
		}
		list = append(list, DataType{Name: name, DataType: 65, Size: n * each, Members: []DataType{{Name: "a", Type: typ, DataType: id, Size: n * each, Dimensions: dimensions}}})
		return name
	}
	many := DataType{Name: "Many", DataType: 65, Size: 5000}
	for i := range many.Size {
		many.Members = append(many.Members, item(fmt.Sprintf("m%d", i), "SINT", 16, i, 1))
	}
	list = append(list, many)
	names := []string{big("Numbers", "SINT", 16, 1, Dimension{0, 100_000}), big("Rows", "SINT", 16, 1, Dimension{0, 30_000}, Dimension{0, 2}),
		big("Pairs", "Pair", 65, 2, Dimension{0, 5_000}), big("Texts", "STRING(9)", 30, 10, Dimension{0, 10_000}), big("Wide", "WSTRING(100)", 31, 202, Dimension{0, 1000}), "Many"}
	types := table(t, list...)
	for _, name := range names {
		size, err := types.SizeOf(name)
		if err != nil {
			t.Fatal(err)
		}
		codec, err := types.MethodCodec(Method{Name: "M", Parameters: []Parameter{param("v", name, 65, uint32(size), ParameterFlagIn)}})
		if err != nil {
			t.Fatal(err)
		}
		b := []byte(strings.Repeat("\x80", size))
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		if _, err := codec.DecodeInputs(b); err != nil {
			t.Fatal(err)
		}
		runtime.ReadMemStats(&after)
		used, most := int64(after.TotalAlloc-before.TotalAlloc), codec.Memory()
		t.Logf("%s: %d bytes sent, %d used, %d counted", name, size, used, most)
		if used > most || most > 4*used {
			t.Errorf("%s: %d bytes used, %d counted", name, used, most)
		}
	}
}

// What the strict check makes of a table of TwinCAT, so that a change of it
// shows. Nothing in it is refused that could be passed as a value, except bits
// and what has no description.
func TestSignaturesOfTwinCAT(t *testing.T) {
	types := recorded(t, twincat, 33)
	refused := map[string]bool{"BIT": true, "PVOID": true, "POINTER TO ST_StandardTypes": true, "REFERENCE TO ST_StandardTypes": true,
		"FB_EmptyBlock": true, "I_Interface": true}
	for _, e := range types.List() {
		_, err := types.signature(true).value(e.Name, e.DataType, uint64(e.Size), 0)
		if (err != nil) != refused[e.Name] {
			t.Errorf("%s: %v", e.Name, err)
		}
	}
}

func TestEncodeSymbol(t *testing.T) {
	flagged := DataType{Name: "ULINT", DataType: 21, Size: 8, Flags: 1 << 10}
	types := table(t, flagged, DataType{Name: "Row", Type: "ULINT", DataType: 21, Size: 16, Dimensions: []Dimension{{0, 2}}})
	for typ, v := range map[string]any{"ULINT": uint64(123), "Row": []any{1, 2}} {
		if b, err := types.Encode(typ, v); !errors.Is(err, ErrUnsupportedType) {
			t.Errorf("%s: %x, %v", typ, b, err)
		}
	}
	for _, flag := range []uint32{SymbolFlagReference, SymbolFlagInterfacePointer, 1 << 7} {
		if b, err := (*Types)(nil).EncodeSymbol(Symbol{Name: "a", Type: "ULINT", Size: 8, Flags: flag}, 1); !errors.Is(err, ErrUnsupportedType) {
			t.Errorf("%#x: %x, %v", flag, b, err)
		}
	}
	if b, err := (*Types)(nil).EncodeSymbol(Symbol{Name: "a", Type: "INT", Size: 2, Flags: SymbolFlagPersistent | SymbolFlagReadOnly}, 1); err != nil || len(b) != 2 {
		t.Errorf("%x, %v", b, err)
	}
	if b, err := (*Types)(nil).EncodeSymbol(Symbol{Name: "a", Type: "INT", Size: 4}, 1); !errors.Is(err, ErrUnsupportedType) {
		t.Errorf("%x, %v", b, err)
	}
	if b, err := (*Types)(nil).EncodeSymbol(Symbol{Name: "a", Type: "INT", Size: 2}, "x"); !errors.Is(err, ErrValue) {
		t.Errorf("%x, %v", b, err)
	}
	for flag, want := range map[uint32]uint32{1 << 2: SymbolFlagReference, 1 << 3: 1 << 7, 1 << 10: SymbolFlagInterfacePointer, 1 << 23: SymbolFlagReference, 1 << 27: SymbolFlagReference, TypeFlagAttributes: 0} {
		if got := (*Types)(nil).AddressFlags(DataType{Type: "ULINT", Flags: flag}); got != want {
			t.Errorf("%#x: %#x, want %#x", flag, got, want)
		}
	}
	if got := table(t, flagged, DataType{Name: "A", Type: "ULINT", DataType: 21, Size: 8}).AddressFlags(DataType{Type: "A"}); got != SymbolFlagInterfacePointer {
		t.Errorf("%#x", got)
	}
}

// An entry is written as it is, or not at all.
func TestAppendKeepsWhatMatters(t *testing.T) {
	for _, flag := range []uint32{TypeFlagCopyMask, 1 << 28, 1 << 31, TypeFlagMethods, TypeFlagAttributes} {
		e := structure("S", 2, item("a", "INT", 2, 0, 2))
		e.Flags = flag
		inside := structure("S", 2, item("a", "INT", 2, 0, 2))
		inside.Members[0].Flags |= flag
		for _, e := range []DataType{e, inside} {
			if _, err := e.Append(nil); !errors.Is(err, ErrUnsupportedType) {
				t.Errorf("%#x: %v", flag, err)
			}
		}
	}
	empty := structure("FB", 2, item("a", "INT", 2, 0, 2))
	empty.Flags, empty.Methods, empty.Attributes = TypeFlagMethods|TypeFlagGUID|TypeFlagAttributes, []Method{}, []Attribute{}
	b, err := empty.Append(nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, _, err := ParseDataType(b); err != nil || got.Flags != TypeFlagMethods|TypeFlagDataType || got.Methods == nil {
		t.Errorf("%+v, %v", got, err)
	}
}

// The entry of an elementary type can say that it is something else. That counts
// for every write, on every level.
func TestEncodeChecksElementaryTypes(t *testing.T) {
	const flag = 1 << 10
	for name, list := range map[string][]DataType{
		"pointer":          {{Name: "ULINT", Type: "POINTER TO INT", DataType: 21, Size: 8}},
		"PVOID":            {{Name: "ULINT", Type: "PVOID", DataType: 21, Size: 8}},
		"alias of pointer": {{Name: "ULINT", Type: "P", DataType: 21, Size: 8}, {Name: "P", Type: "PVOID", DataType: 21, Size: 8}},
		"flagged alias":    {{Name: "ULINT", Type: "P", DataType: 21, Size: 8}, {Name: "P", Type: "ULINT", DataType: 21, Size: 8, Flags: flag}},
		"flagged below":    {{Name: "ULINT", Type: "LWORD", DataType: 21, Size: 8}, {Name: "LWORD", DataType: 21, Size: 8, Flags: flag}},
		"as wide":          {{Name: "ULINT", Type: "LREAL", DataType: 21, Size: 8}},
		"data type":        {{Name: "ULINT", DataType: 5, Size: 8}},
		"other bytes":      {{Name: "ULINT", DataType: 21, Size: 4}},
		"structure":        {{Name: "ULINT", DataType: 21, Size: 8, Members: []DataType{item("a", "PVOID", 21, 0, 8)}}},
	} {
		types := table(t, append(list, structure("S", 8, item("a", "ULINT", 21, 0, 8)), DataType{Name: "A", Type: "ULINT", DataType: 21, Size: 16, Dimensions: []Dimension{{0, 2}}}, DataType{Name: "Alias", Type: "ULINT", DataType: 21, Size: 8})...)
		for typ, v := range map[string]any{"ULINT": 1, "Alias": 1, "S": map[string]any{"a": 1}, "A": []any{1, 1}} {
			if b, err := types.Encode(typ, v); !errors.Is(err, ErrUnsupportedType) {
				t.Errorf("%s, %s: %x, %v", name, typ, b, err)
			}
		}
		if _, err := types.signature(true).value("ULINT", 21, 8, 0); !errors.Is(err, ErrUnsupportedType) {
			t.Errorf("%s, for a method: %v", name, err)
		}
	}
	// TwinCAT has BOOL as a BYTE.
	types := table(t, DataType{Name: "BOOL", Type: "BYTE", DataType: 33, Size: 1}, DataType{Name: "BYTE", DataType: 17, Size: 1}, DataType{Name: "WORD", Type: "UINT", DataType: 18, Size: 2})
	for typ, v := range map[string]any{"BOOL": true, "BYTE": 1, "WORD": 1} {
		if _, err := types.Encode(typ, v); err != nil {
			t.Error(err)
		}
	}
	types = table(t, DataType{Name: "BOOL", Type: "BYTE", DataType: 33, Size: 1}, DataType{Name: "BYTE", DataType: 17, Size: 1, Flags: flag})
	if _, err := types.Encode("BOOL", true); !errors.Is(err, ErrUnsupportedType) {
		t.Error(err)
	}
}

// Every elementary type of a real table can be written.
func TestEncodeElementaryTypesOfTwinCAT(t *testing.T) {
	types := recorded(t, twincat, 33)
	if err := types.CheckElementary(); err != nil {
		t.Error(err)
	}
	if err := (*Types)(nil).CheckElementary(); err != nil {
		t.Error(err)
	}
}

// What the walk over the types refuses by itself, before a value is made.
func TestSignatureLimits(t *testing.T) {
	two := []Dimension{{0, 2}}
	// Two elementary types that name each other: nothing else follows them.
	circle := table(t, DataType{Name: "WORD", Type: "UINT", DataType: 18, Size: 2}, DataType{Name: "UINT", Type: "WORD", DataType: 18, Size: 2})
	if b, err := circle.Encode("UINT", 1); !errors.Is(err, ErrTypeLimit) {
		t.Errorf("circle: %x, %v", b, err)
	}
	both := table(t, DataType{Name: "T", Type: "INT", DataType: 2, Size: 4, Dimensions: two, Members: []DataType{item("a", "DINT", 3, 0, 4)}})
	if _, err := both.signature(true).value("T", 2, 4, 0); !errors.Is(err, ErrUnsupportedType) {
		t.Errorf("array and structure: %v", err)
	}
	for size, want := range map[uint64]error{maxSize + 2: ErrTypeLimit, 5: ErrMalformed} {
		if _, err := (*Types)(nil).signature(true).array(&DataType{Name: "a", Type: "INT", DataType: 2, Dimensions: two}, size, 0); !errors.Is(err, want) {
			t.Errorf("%d bytes: %v", size, err)
		}
	}
}
