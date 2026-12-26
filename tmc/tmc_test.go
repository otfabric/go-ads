// SPDX-License-Identifier: MIT

package tmc

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/otfabric/go-ads/adscodec"
)

func parse(t testing.TB, b []byte, o Options) (*File, *adscodec.Types) {
	t.Helper()
	f, err := Parse(b, o)
	if err != nil {
		t.Fatal(err)
	}
	types, err := adscodec.NewTypes(f.Types, adscodec.TypeLimits{})
	if err != nil {
		t.Fatal(err)
	}
	return f, types
}

func parseFile(t testing.TB, name string) (*File, *adscodec.Types) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return parse(t, b, Options{})
}

func doc(types, modules string) []byte {
	return []byte("<?xml version=\"1.0\" encoding=\"utf-8\"?><TcModuleClass><DataTypes>" + types + "</DataTypes><Modules>" + modules + "</Modules></TcModuleClass>")
}

func symbol(t *testing.T, f *File, name string) adscodec.Symbol {
	t.Helper()
	for _, m := range f.Modules {
		for _, s := range m.Symbols {
			if s.Name == name {
				return s
			}
		}
	}
	t.Fatalf("no symbol %s", name)
	return adscodec.Symbol{}
}

// TestRealFiles decodes a value of every type and symbol in the files.
func TestRealFiles(t *testing.T) {
	for _, tc := range []struct {
		file           string
		pointer        int
		types, symbols int
		incomplete     []string
	}{
		{"beckhoff_dotnet-sample.tmc", 4, 22, 84, []string{"ITComObjectServer"}},
		{"beckhoff_java-sample.tmc", 8, 20, 56, []string{"ITComObjectServer"}},
		{"plc-design-patterns_strategy.tmc", 8, 20, 24, []string{"ITComObjectServer"}},
	} {
		t.Run(tc.file, func(t *testing.T) {
			f, types := parseFile(t, tc.file)
			if f.PointerSize != tc.pointer || len(f.Modules) != 1 || !slices.Equal(f.Incomplete, tc.incomplete) {
				t.Errorf("pointer size %d, %d modules, incomplete %q", f.PointerSize, len(f.Modules), f.Incomplete)
			}
			if len(f.Types) != tc.types || len(f.Modules[0].Symbols) != tc.symbols {
				t.Errorf("%d types, %d symbols", len(f.Types), len(f.Modules[0].Symbols))
			}
			for _, e := range f.Types {
				if _, err := types.Decode(e.Name, make([]byte, e.Size)); err != nil {
					t.Error(err)
				}
			}
			for _, s := range f.Modules[0].Symbols {
				if s.Flags&adscodec.SymbolFlagBitValue != 0 {
					continue
				}
				if _, err := types.Decode(s.Type, make([]byte, s.Size)); err != nil {
					t.Errorf("%s: %v", s.Name, err)
				}
			}
		})
	}
}

func TestStructure(t *testing.T) {
	f, types := parseFile(t, "beckhoff_dotnet-sample.tmc")
	b := make([]byte, 48)
	binary.LittleEndian.PutUint16(b, 7)
	for i := range 4 {
		binary.LittleEndian.PutUint32(b[4+4*i:], uint32(i))
	}
	b[20], b[21] = 1, 9
	copy(b[22:], "abc")
	binary.LittleEndian.PutUint64(b[32:], math.Float64bits(1.5))
	binary.LittleEndian.PutUint32(b[40:], 5)
	got, err := types.Decode("TComplexStruct", b)
	want := map[string]any{
		"intVal": int64(7), "dintArr": []any{int64(0), int64(1), int64(2), int64(3)}, "boolVal": true, "byteVal": uint64(9),
		"stringVal": "abc", "simpleStruct1": map[string]any{"lrealVal": 1.5, "dintVal1": int64(5)},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%v, %v", got, err)
	}
	// An old file writes "tc2_standard, 3.3.0.0 (beckhoff automation gmbh)".
	if s := symbol(t, f, "MAIN.TP_1"); s.Type != "tc2_standard.TP" || s.Size != 28 || s.DataType != idOther {
		t.Errorf("%+v", s)
	}
}

func TestInherit(t *testing.T) {
	_, types := parseFile(t, "plc-design-patterns_strategy.tmc")
	e, _ := types.Lookup("FB_PT100")
	var names []string
	for _, m := range e.Members {
		names = append(names, m.Name)
	}
	if len(names) < 3 || names[0] != "rawValue" || names[1] != "_degrees" || names[2] != "A" || e.Members[2].Offset != 24 {
		t.Errorf("%q", names)
	}

	f, _ := parse(t, doc(`
<DataType><Name>FB</Name><BitSize>96</BitSize><ExtendsType>Absent</ExtendsType><SubItem><Name>a</Name><Type>INT</Type><BitSize>16</BitSize><BitOffs>64</BitOffs></SubItem></DataType>
<DataType><Name>FB2</Name><BitSize>96</BitSize><ExtendsType>FB</ExtendsType></DataType>
<DataType><Name>I_X</Name><BitSize>32</BitSize><ExtendsType>PVOID</ExtendsType></DataType>`, ""), Options{})
	if !slices.Equal(f.Incomplete, []string{"FB", "FB2"}) {
		t.Errorf("%q", f.Incomplete)
	}
	for _, e := range f.Types {
		if len(e.Members) > 0 {
			t.Errorf("%s has members without those of its base", e.Name)
		}
	}
}

func TestEnum(t *testing.T) {
	_, types := parse(t, doc(`
<DataType><Name>E_S</Name><BitSize>16</BitSize><BaseType>INT</BaseType><EnumInfo><Text>Neg</Text><Enum>-1</Enum></EnumInfo></DataType>
<DataType><Name>E_U</Name><BitSize>32</BitSize><BaseType>T_U</BaseType><EnumInfo><Text>Hex</Text><Enum>#x0800</Enum></EnumInfo></DataType>
<DataType><Name>T_U</Name><BitSize>32</BitSize><BaseType>UDINT</BaseType></DataType>
<DataType><Name>E_N</Name><BitSize>32</BitSize><BaseType>UDINT</BaseType><EnumInfo><Text>Neg</Text><Enum>-1</Enum></EnumInfo></DataType>
<DataType><Name>E_X</Name><BitSize>32</BitSize><BaseType>UDINT</BaseType><EnumInfo><Text>What</Text><Enum>x+1</Enum></EnumInfo></DataType>
<DataType><Name>E_R</Name><BitSize>32</BitSize><BaseType>REAL</BaseType><EnumInfo><Text>One</Text><Enum>1</Enum></EnumInfo></DataType>`, ""), Options{})
	for _, tc := range []struct {
		typ   string
		value any
		name  string
	}{{"E_S", int64(-1), "Neg"}, {"E_U", uint64(0x800), "Hex"}} {
		if name, ok := types.EnumName(tc.typ, tc.value); !ok || name != tc.name {
			t.Errorf("%s: %q, %v", tc.typ, name, ok)
		}
	}
	for _, name := range []string{"E_N", "E_X", "E_R"} {
		if e, ok := types.Lookup(name); !ok || e.Enum != nil || e.Flags&adscodec.TypeFlagEnum == 0 {
			t.Errorf("%+v", e)
		}
	}
}

const layouts = `
<DataType><Name GUID="{A}" Namespace="Lib">Inner</Name><BitSize>32</BitSize><SubItem><Name>x</Name><Type>DINT</Type><BitSize>32</BitSize><BitOffs>0</BitOffs></SubItem></DataType>
<DataType><Name>Inner</Name><BitSize>8</BitSize><BaseType>BYTE</BaseType></DataType>
<DataType><Name>Vector</Name><BitSize>64</BitSize><BaseType GUID="{a}">Inner</BaseType><ArrayInfo><LBound>-1</LBound><Elements>2</Elements></ArrayInfo></DataType>
<DataType><Name>Outer</Name><BitSize X64="960">800</BitSize>
<SubItem><Name>byGUID</Name><Type GUID="{A}">Inner</Type><BitSize>32</BitSize><BitOffs>0</BitOffs></SubItem>
<SubItem><Name>nested</Name><Type>INT</Type><ArrayInfo Level="0"><LBound>1</LBound><Elements>2</Elements></ArrayInfo><ArrayInfo Level="1"><LBound>0</LBound><Elements>3</Elements></ArrayInfo><BitSize>96</BitSize><BitOffs>32</BitOffs></SubItem>
<SubItem><Name>matrix</Name><Type>INT</Type><ArrayInfo><LBound>1</LBound><Elements>2</Elements></ArrayInfo><ArrayInfo><LBound>0</LBound><Elements>3</Elements></ArrayInfo><BitSize>96</BitSize><BitOffs>128</BitOffs></SubItem>
<SubItem><Name>b0</Name><Type>BIT</Type><BitSize>1</BitSize><BitOffs>224</BitOffs></SubItem>
<SubItem><Name>b1</Name><Type>BIT</Type><BitSize>1</BitSize><BitOffs>225</BitOffs></SubItem>
<SubItem><Name>bits</Name><Type>BIT</Type><ArrayInfo><LBound>0</LBound><Elements>16</Elements></ArrayInfo><BitSize>16</BitSize><BitOffs>232</BitOffs></SubItem>
<SubItem><Name>toArray</Name><Type>BYTE</Type><ArrayInfo PointerTo="1"><LBound>0</LBound><Elements>66</Elements></ArrayInfo><BitSize X64="64">32</BitSize><BitOffs>256</BitOffs></SubItem>
<SubItem><Name>pointers</Name><Type PointerTo="2">STRING(10)</Type><ArrayInfo><LBound>0</LBound><Elements>2</Elements></ArrayInfo><BitSize X64="128">64</BitSize><BitOffs X64="320">288</BitOffs></SubItem>
<SubItem><Name>ref</Name><Type ReferenceTo="true">Vector</Type><BitSize X64="64">32</BitSize><BitOffs X64="448">352</BitOffs></SubItem>
<SubItem><Name>vector</Name><Type>Vector</Type><BitSize>64</BitSize><BitOffs X64="512">384</BitOffs></SubItem>
<SubItem><Name>at</Name><Type>TIME</Type><BitSize>32</BitSize><BitOffs X64="576">448</BitOffs></SubItem>
<SubItem><Name>result</Name><Type>HRESULT</Type><BitSize>32</BitSize><BitOffs X64="608">480</BitOffs></SubItem>
<SubItem><Name>other</Name><Type>Unknown</Type><BitSize>32</BitSize><BitOffs X64="640">512</BitOffs></SubItem>
<SubItem><Name Static="true">shared</Name><Type>INT</Type><BitSize>16</BitSize></SubItem>
</DataType>`

func TestLayout(t *testing.T) {
	for _, tc := range []struct {
		platform string
		o        Options
		size     int
		pointer  int
	}{
		{"", Options{}, 100, 4}, {"", Options{PointerSize: 8}, 120, 8},
		{` TargetPlatform="TwinCAT RT (x86)"`, Options{}, 100, 4}, {` TargetPlatform="TwinCAT OS (x64)"`, Options{}, 120, 8},
		{` TargetPlatform="TwinCAT OS (x64)"`, Options{PointerSize: 4}, 100, 4},
	} {
		f, types := parse(t, doc(layouts, "<Module><Name>First</Name></Module><Module"+tc.platform+"><Name>M</Name></Module>"), tc.o)
		b := make([]byte, tc.size)
		for i := range b {
			b[i] = byte(i)
		}
		b[28], b[29], b[30] = 2, 0xAA, 0xBB
		got, err := types.Decode("Outer", b)
		if err != nil || f.PointerSize != tc.pointer {
			t.Fatalf("%q: %d, %v", tc.platform, f.PointerSize, err)
		}
		word := func(at int) int64 { return int64(binary.LittleEndian.Uint16(b[at:])) }
		dword := func(at int) uint64 { return uint64(binary.LittleEndian.Uint32(b[at:])) }
		address := func(at int) uint64 {
			if tc.pointer == 8 {
				return binary.LittleEndian.Uint64(b[at:])
			}
			return dword(at)
		}
		rows := func(at int) []any {
			return []any{[]any{word(at), word(at + 2), word(at + 4)}, []any{word(at + 6), word(at + 8), word(at + 10)}}
		}
		at := map[int][]int{4: {36, 40, 44, 48, 56}, 8: {40, 48, 56, 64, 72}}[tc.pointer]
		want := map[string]any{
			"byGUID": map[string]any{"x": int64(dword(0))}, "nested": rows(4), "matrix": rows(16), "b0": false, "b1": true, "bits": []byte{0xAA, 0xBB},
			"toArray": address(32), "pointers": []any{address(at[0]), address(at[1])}, "ref": address(at[2]),
			"vector": []any{map[string]any{"x": int64(dword(at[3]))}, map[string]any{"x": int64(dword(at[3] + 4))}},
			"at":     time.Duration(dword(at[4])) * time.Millisecond, "result": int64(dword(at[4] + 4)), "other": b[at[4]+8 : at[4]+12],
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%q:\n%v, want\n%v", tc.platform, got, want)
		}
		if !slices.Equal(f.Incomplete, []string{"ARRAY [0..15] OF BIT", "Unknown"}) {
			t.Errorf("incomplete: %q", f.Incomplete)
		}
		for name, id := range map[string]uint32{"Outer": 65, "ARRAY [1..2] OF ARRAY [0..2] OF INT": 2, "ARRAY [1..2,0..2] OF INT": 2, "TIME": 19, "HRESULT": 65, "POINTER TO ARRAY [0..65] OF BYTE": 65} {
			if e, ok := types.Lookup(name); !ok || e.DataType != id {
				t.Errorf("%s: %+v", name, e)
			}
		}
	}
}

func TestIncomplete(t *testing.T) {
	f, types := parse(t, doc(`
<DataType><Name>NoSize</Name><SubItem><Name>a</Name><Type>INT</Type></SubItem></DataType>
<DataType><Name>NoOffset</Name><BitSize>32</BitSize><SubItem><Name>a</Name><Type>INT</Type></SubItem></DataType>
<DataType><Name>Twice</Name><BitSize>16</BitSize><BaseType>INT</BaseType></DataType>
<DataType><Name>TWICE</Name><BitSize>32</BitSize><BaseType>DINT</BaseType></DataType>
<DataType><Name>Same</Name><BitSize>16</BitSize><BaseType>INT</BaseType></DataType>
<DataType><Name>Same</Name><BitSize>16</BitSize><BaseType>INT</BaseType></DataType>
<DataType><Name>ToArray</Name><BitSize>32</BitSize><BaseType>INT</BaseType><ArrayInfo PointerTo="1"><LBound>0</LBound><Elements>2</Elements></ArrayInfo></DataType>
<DataType><Name>User</Name><BitSize>48</BitSize>
<SubItem><Name>a</Name><Type>Two sizes</Type><BitSize>16</BitSize><BitOffs>0</BitOffs></SubItem>
<SubItem><Name>b</Name><Type>Two sizes</Type><BitSize>32</BitSize><BitOffs>16</BitOffs></SubItem></DataType>`,
		`<Module><Name>M</Name><DataAreas><DataArea><AreaNo CreateSymbols="true">1</AreaNo>
<Symbol><Name>s</Name><BaseType>NoSize</BaseType><BitSize>24</BitSize></Symbol></DataArea></DataAreas></Module>`), Options{})
	if want := []string{"NoSize", "NoOffset", "TWICE", "Two sizes"}; !slices.Equal(f.Incomplete, want) {
		t.Errorf("%q, want %q", f.Incomplete, want)
	}
	if _, ok := types.Lookup("Twice"); ok {
		t.Error("a type with two descriptions")
	}
	if e, ok := types.Lookup("ToArray"); !ok || e.Type != "POINTER TO ARRAY [0..1] OF INT" || len(e.Dimensions) != 0 {
		t.Errorf("%+v", e)
	}
	if e, ok := types.Lookup("NoOffset"); !ok || e.Size != 4 || len(e.Members) != 0 {
		t.Errorf("%+v", e)
	}
	if v, err := types.Decode("NoSize", []byte{1, 2, 3}); err != nil || !reflect.DeepEqual(v, []byte{1, 2, 3}) {
		t.Errorf("%v, %v", v, err)
	}
	if _, err := types.Decode("User", make([]byte, 6)); err != nil {
		t.Error(err)
	}
}

func TestSymbols(t *testing.T) {
	f, _ := parse(t, doc("", `<Module><Name>M</Name><DataAreas>
<DataArea><AreaNo CreateSymbols="1">1</AreaNo>
<Symbol CreateSymbol="1"><Name>a</Name><BaseType>INT</BaseType><Comment> text </Comment><BitSize>16</BitSize><BitOffs>160</BitOffs></Symbol>
<Symbol CreateSymbol="0"><Name>hidden</Name><BaseType>INT</BaseType><BitSize>16</BitSize></Symbol>
<Symbol><Name>bit</Name><BaseType>BIT</BaseType><BitSize>1</BitSize><BitOffs>8</BitOffs></Symbol>
<Symbol><Name>unsized</Name><BaseType>UDINT</BaseType></Symbol></DataArea>
<DataArea><AreaNo>2</AreaNo><Symbol><Name>none</Name><BaseType>INT</BaseType></Symbol></DataArea>
</DataAreas></Module>`), Options{})
	want := []Module{{Name: "M", Symbols: []adscodec.Symbol{
		{Name: "a", Type: "INT", Comment: "text", Size: 2, DataType: 2},
		{Name: "bit", Type: "BIT", Size: 1, DataType: idOther, Flags: adscodec.SymbolFlagBitValue},
		{Name: "unsized", Type: "UDINT", DataType: 19},
	}}}
	if !reflect.DeepEqual(f.Modules, want) {
		t.Errorf("%+v", f.Modules)
	}
}

func TestLatin1(t *testing.T) {
	b := []byte("<?xml version=\"1.0\" encoding=\"iso-8859-1\"?><TcModuleClass><DataTypes><DataType><Name>Gr\xf6\xdfe</Name><BitSize>16</BitSize><BaseType>INT</BaseType></DataType></DataTypes></TcModuleClass>")
	f, _ := parse(t, b, Options{})
	if f.Types[0].Name != "Größe" {
		t.Errorf("%q", f.Types[0].Name)
	}
}

func TestMalformed(t *testing.T) {
	member := func(s string) []byte {
		return doc("<DataType><Name>T</Name><BitSize>32</BitSize><SubItem><Name>m</Name>"+s+"</SubItem></DataType>", "")
	}
	symbol := func(s string) []byte {
		return doc("", `<Module><DataAreas><DataArea><AreaNo CreateSymbols="true"/><Symbol>`+s+"</Symbol></DataArea></DataAreas></Module>")
	}
	array := "<ArrayInfo><LBound>%</LBound><Elements>#</Elements></ArrayInfo>"
	for name, b := range map[string][]byte{
		"empty":           nil,
		"other root":      []byte("<Project/>"),
		"cut":             []byte("<TcModuleClass><DataTypes>"),
		"encoding":        []byte(`<?xml version="1.0" encoding="utf-16"?><TcModuleClass/>`),
		"no name":         doc("<DataType/>", ""),
		"type size":       doc("<DataType><Name>T</Name><BitSize>-1</BitSize></DataType>", ""),
		"size":            member("<Type>INT</Type><BitSize>x</BitSize>"),
		"large":           member("<Type>INT</Type><BitSize>34359738369</BitSize>"),
		"offset":          member("<Type>INT</Type><BitOffs>x</BitOffs>"),
		"far bit":         member("<Type>BIT</Type><BitSize>1</BitSize><BitOffs>4294967296</BitOffs>"),
		"pointers":        member(`<Type PointerTo="17">INT</Type>`),
		"lower":           member("<Type>INT</Type>" + strings.NewReplacer("%", "2147483648", "#", "1").Replace(array)),
		"elements":        member("<Type>INT</Type>" + strings.NewReplacer("%", "0", "#", "-1").Replace(array)),
		"array pointers":  member(`<Type>INT</Type><ArrayInfo PointerTo="x"><LBound>0</LBound><Elements>1</Elements></ArrayInfo>`),
		"extends itself":  doc("<DataType><Name>A</Name><BitSize>32</BitSize><ExtendsType>B</ExtendsType></DataType><DataType><Name>B</Name><BitSize>32</BitSize><ExtendsType>A</ExtendsType></DataType>", ""),
		"extends":         doc(`<DataType><Name>A</Name><ExtendsType PointerTo="x">B</ExtendsType></DataType>`, ""),
		"base":            doc(`<DataType><Name>A</Name><BaseType PointerTo="x">B</BaseType></DataType>`, ""),
		"base array":      doc("<DataType><Name>A</Name><BaseType>B</BaseType><ArrayInfo/></DataType>", ""),
		"symbol size":     symbol("<BitSize>x</BitSize>"),
		"symbol offset":   symbol("<BitOffs>x</BitOffs>"),
		"symbol pointers": symbol(`<BaseType PointerTo="x">INT</BaseType>`),
		"symbol array":    symbol("<BaseType>INT</BaseType><ArrayInfo/>"),
	} {
		if _, err := Parse(b, Options{}); !errors.Is(err, adscodec.ErrMalformed) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := Parse(doc("", ""), Options{PointerSize: 2}); err == nil || errors.Is(err, adscodec.ErrMalformed) {
		t.Error(err)
	}
}

func TestLimits(t *testing.T) {
	var levels, chain strings.Builder
	for i := range maxPointer + 1 {
		levels.WriteString(`<ArrayInfo Level="` + string(rune('a'+i)) + `"><LBound>0</LBound><Elements>1</Elements></ArrayInfo>`)
	}
	// Every type has the members of all before it.
	name := func(i int) string { return "T" + strings.Repeat("x", i) }
	for i := range 1500 {
		chain.WriteString("<DataType><Name>" + name(i) + "</Name><BitSize>32</BitSize>")
		if i > 0 {
			chain.WriteString("<ExtendsType>" + name(i-1) + "</ExtendsType>")
		}
		chain.WriteString("<SubItem><Name>m</Name><Type>INT</Type><BitSize>16</BitSize><BitOffs>0</BitOffs></SubItem></DataType>")
	}
	for name, b := range map[string][]byte{
		"bytes":   make([]byte, maxBytes+1),
		"parts":   []byte(strings.Repeat("<SubItem/>", maxParts+1)),
		"levels":  doc("<DataType><Name>T</Name><BitSize>32</BitSize><SubItem><Name>m</Name><Type>INT</Type>"+levels.String()+"</SubItem></DataType>", ""),
		"members": doc(chain.String(), ""),
	} {
		if _, err := Parse(b, Options{}); !errors.Is(err, adscodec.ErrTypeLimit) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// allocated returns the bytes that Parse allocates, freed ones included.
func allocated(b []byte) (uint64, error) {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := Parse(b, Options{})
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc, err
}

// Many short aliases of the first of a chain of long ones: each must not walk
// the chain again.
func TestAliasChain(t *testing.T) {
	const links = 60
	file := func(size, aliases int) []byte {
		var b strings.Builder
		pad := strings.Repeat("x", size)
		for i := range links {
			base := "UDINT"
			if i < links-1 {
				base = fmt.Sprintf("L%d%s", i+1, pad)
			}
			fmt.Fprintf(&b, "<DataType><Name>L%d%s</Name><BitSize>32</BitSize><BaseType GUID=\"{%d}\">%s</BaseType></DataType>", i, pad, i, base)
		}
		for i := range aliases {
			fmt.Fprintf(&b, "<DataType><Name>A%d</Name><BitSize>32</BitSize><BaseType GUID=\"{F}\">x</BaseType></DataType>", i)
		}
		return []byte(strings.Replace(string(doc(b.String(), "")), "<Name>L0", `<Name GUID="{F}">L0`, 1))
	}
	base, err := allocated(file(1, 4000))
	if err != nil {
		t.Fatal(err)
	}
	// Each alias counts with the name it stands for, a few times.
	const size, aliases = 2000, 4000
	b := file(size, aliases)
	n, err := allocated(b)
	if err != nil {
		t.Fatal(err)
	}
	if most := base + 8*size*(aliases+links); n > most {
		t.Errorf("%d KiB of XML: %d MiB allocated, want %d or less", len(b)>>10, n>>20, most>>20)
	}
	f, _ := parse(t, b, Options{})
	for _, e := range f.Types {
		if e.DataType != 19 {
			t.Fatalf("%.10s has the data type ID %d", e.Name, e.DataType)
		}
	}
	// A circle has no type under it, wherever one starts.
	f, err = Parse(doc(`<DataType><Name>P</Name><BitSize>32</BitSize><BaseType>Q</BaseType></DataType>
<DataType><Name>Q</Name><BitSize>32</BitSize><BaseType>R</BaseType></DataType><DataType><Name>R</Name><BitSize>32</BitSize><BaseType>Q</BaseType></DataType>`, ""), Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range f.Types {
		if e.DataType != idOther {
			t.Errorf("%s: %d", e.Name, e.DataType)
		}
	}
	if _, err := adscodec.NewTypes(f.Types, adscodec.TypeLimits{}); !errors.Is(err, adscodec.ErrMalformed) {
		t.Error(err)
	}
}

// A GUID is short and the name it stands for can be long: names of arrays can
// take far more memory than the file.
func TestExpansion(t *testing.T) {
	// n members, each an array with other bounds, of the type with the GUID.
	file := func(name, n int) []byte {
		var b strings.Builder
		b.WriteString(`<DataType><Name GUID="{A}">` + strings.Repeat("x", name) + "</Name><BitSize>8</BitSize></DataType><DataType><Name>T</Name><BitSize>32</BitSize>")
		for i := range n {
			fmt.Fprintf(&b, `<SubItem><Name>m</Name><Type GUID="{A}">x</Type><ArrayInfo><LBound>%d</LBound><Elements>1</Elements></ArrayInfo><BitSize>8</BitSize><BitOffs>0</BitOffs></SubItem>`, i)
		}
		b.WriteString("</DataType>")
		return doc(b.String(), "")
	}
	if n, err := allocated(file(1<<20, 1000)); !errors.Is(err, adscodec.ErrTypeLimit) || n > 64<<20 {
		t.Errorf("one long name: %d MiB, %v", n>>20, err)
	}
	// Names within the limit reach that of the whole file.
	b := file(maxName-100, 50_000)
	base, err := allocated(file(1, 50_000))
	if err != nil {
		t.Fatal(err)
	}
	if n, err := allocated(b); !errors.Is(err, adscodec.ErrTypeLimit) || n > base+5*maxMetadata {
		t.Errorf("many names: %d MiB, %d with short names, %v", n>>20, base>>20, err)
	}
	if _, err := Parse(file(maxName-100, 1000), Options{}); err != nil {
		t.Error(err)
	}
}

func TestLongNames(t *testing.T) {
	long := strings.Repeat("x", maxName+1)
	half := long[:maxName/2+10]
	for name, b := range map[string][]byte{
		"type":      doc("<DataType><Name>"+long+"</Name></DataType>", ""),
		"namespace": doc(`<DataType><Name Namespace="`+half+`">`+half+"</Name></DataType>", ""),
		"member":    doc("<DataType><Name>T</Name><SubItem><Name>"+long+"</Name></SubItem></DataType>", ""),
		"use":       doc("<DataType><Name>T</Name><BaseType>"+long+"</BaseType></DataType>", ""),
		"pointer":   doc(`<DataType><Name>T</Name><BaseType PointerTo="1">`+long[:maxName-5]+"</BaseType></DataType>", ""),
		"array":     doc("<DataType><Name>T</Name><BaseType>"+long[:maxName-5]+"</BaseType><ArrayInfo><LBound>0</LBound><Elements>1</Elements></ArrayInfo></DataType>", ""),
		"dimensions": doc("<DataType><Name>T</Name><BaseType>INT</BaseType>"+
			strings.Repeat("<ArrayInfo><LBound>0</LBound><Elements>1</Elements></ArrayInfo>", 200)+"</DataType>", ""),
		"enumeration": doc("<DataType><Name>T</Name><EnumInfo><Text>"+long+"</Text><Enum>1</Enum></EnumInfo></DataType>", ""),
		"GUID":        doc(`<DataType><Name GUID="1">A</Name></DataType><DataType><Name>T</Name><BaseType GUID="`+long+`">A</BaseType></DataType>`, ""),
		"module":      doc("", "<Module><Name>"+long+"</Name></Module>"),
		"symbol":      doc("", `<Module><DataAreas><DataArea><AreaNo CreateSymbols="1"/><Symbol><Name>`+long+"</Name></Symbol></DataArea></DataAreas></Module>"),
	} {
		_, err := Parse(b, Options{})
		if !errors.Is(err, adscodec.ErrTypeLimit) || len(err.Error()) > 500 {
			t.Errorf("%s: %.200v", name, err)
		}
	}
}

// A use of a type that the GUID does not settle must not become another type.
func TestAmbiguousGUID(t *testing.T) {
	const types = `
<DataType><Name GUID="{A}" Namespace="L">Speed</Name><BitSize>32</BitSize><SubItem><Name>rpm</Name><Type>DINT</Type><BitSize>32</BitSize><BitOffs>0</BitOffs></SubItem></DataType>
<DataType><Name GUID="{%s}">Level</Name><BitSize>32</BitSize><BaseType>REAL</BaseType></DataType>
<DataType><Name GUID="{C}">Speed</Name><BitSize>32</BitSize><BaseType>UDINT</BaseType></DataType>
<DataType><Name>Motor</Name><BitSize>64</BitSize>
<SubItem><Name>one</Name><Type GUID="{%s}">Speed</Type><BitSize>32</BitSize><BitOffs>0</BitOffs></SubItem>
<SubItem><Name>two</Name><Type GUID="{C}">Speed</Type><BitSize>32</BitSize><BitOffs>32</BitOffs></SubItem></DataType>`
	raw := []byte{1, 0, 0, 0}
	for name, tc := range map[string]struct {
		level, use string
		want       any // of Motor.one
		incomplete []string
	}{
		"clear":            {"B", "A", map[string]any{"rpm": int64(1)}, nil},
		"two names":        {"a", "A", raw, []string{"L.Speed", "Level", "<unclear: Speed {A}>"}},
		"unknown GUID":     {"B", "D", raw, []string{"<unclear: Speed {D}>"}},
		"both definitions": {"A", "C", uint64(1), []string{"L.Speed", "Level"}},
	} {
		f, table := parse(t, doc(fmt.Sprintf(types, tc.level, tc.use), ""), Options{})
		if !slices.Equal(f.Incomplete, tc.incomplete) {
			t.Errorf("%s: incomplete %q, want %q", name, f.Incomplete, tc.incomplete)
		}
		v, err := table.Decode("Motor", []byte{1, 0, 0, 0, 1, 0, 0, 0})
		if want := map[string]any{"one": tc.want, "two": uint64(1)}; err != nil || !reflect.DeepEqual(v, want) {
			t.Errorf("%s: %v, %v, want %v", name, v, err, want)
		}
		if v, err := table.Decode("Level", raw); slices.Contains(tc.incomplete, "Level") && (err != nil || !reflect.DeepEqual(v, raw)) {
			t.Errorf("%s: an incomplete type has a layout: %v, %v", name, v, err)
		}
	}
	// The same type twice is no conflict.
	twice := `<DataType><Name GUID="{A}">T</Name><BitSize>16</BitSize><BaseType>INT</BaseType></DataType>`
	if f, _ := parse(t, doc(twice+twice, ""), Options{}); len(f.Incomplete) != 0 || len(f.Types) != 1 {
		t.Errorf("%+v", f)
	}
}

// The names that Parse makes must not be those of types in the file.
func TestForgedNames(t *testing.T) {
	const unclear = `<DataType><Name GUID="{A}">One</Name><BitSize>32</BitSize><BaseType>DINT</BaseType></DataType>
<DataType><Name GUID="{A}">Two</Name><BitSize>32</BitSize><BaseType>UDINT</BaseType></DataType>
<DataType><Name>T</Name><BitSize>32</BitSize><SubItem><Name>m</Name><Type GUID="{A}">One</Type><BitSize>32</BitSize><BitOffs>0</BitOffs></SubItem></DataType>`
	declare := func(name, base string) string {
		return "<DataType><Name>" + name + "</Name><BitSize>32</BitSize><BaseType>" + base + "</BaseType></DataType>"
	}
	f, types := parse(t, doc(unclear+declare("One {A}", "REAL"), ""), Options{})
	if v, err := types.Decode("T", []byte{1, 2, 3, 4}); err != nil || !reflect.DeepEqual(v, map[string]any{"m": []byte{1, 2, 3, 4}}) {
		t.Errorf("%v, %v; incomplete %q", v, err, f.Incomplete)
	}
	name := f.Incomplete[len(f.Incomplete)-1] // of the unclear use
	for _, forged := range []string{name, strings.ToLower(name), "array [0..1] of INT", "ARRAY[0..1] OF INT", "POINTER TO INT", "Reference  to INT"} {
		text := strings.NewReplacer("<", "&lt;", ">", "&gt;").Replace(forged)
		if _, err := Parse(doc(unclear+declare(text, "REAL"), ""), Options{}); !errors.Is(err, adscodec.ErrMalformed) {
			t.Errorf("%q is declared: %v", forged, err)
		}
	}
	// What a GUID says cannot make the name one that means something else.
	for _, id := range []string{")", "PVOID", ".PVOID", "a.PVOID", "TO INT"} {
		for _, use := range []string{"One", "STRING(3", "POINTER", "x"} {
			b := strings.ReplaceAll(unclear, "{A}", id)
			b = strings.Replace(b, `">One</Type>`, `">`+use+"</Type>", 1)
			_, types := parse(t, doc(b, ""), Options{})
			if v, err := types.Decode("T", []byte{1, 2, 3, 4}); err != nil || !reflect.DeepEqual(v, map[string]any{"m": []byte{1, 2, 3, 4}}) {
				t.Errorf("GUID %q, name %q: %v, %v", id, use, v, err)
			}
		}
	}
}

// kept returns the memory of what a file holds. Texts and lists that several
// entries share count once.
func kept(f *File) int {
	n, seen := 0, map[any]bool{}
	text := func(s string) {
		if p := unsafe.StringData(s); s != "" && !seen[p] {
			seen[p] = true
			n += len(s)
		}
	}
	var entry func(e adscodec.DataType)
	entry = func(e adscodec.DataType) {
		n += int(unsafe.Sizeof(e))
		text(e.Name)
		text(e.Type)
		text(e.Comment)
		if p := unsafe.SliceData(e.Dimensions); p != nil && !seen[p] {
			seen[p] = true
			n += len(e.Dimensions) * int(unsafe.Sizeof(e.Dimensions[0]))
		}
		for _, v := range e.Enum {
			n += int(unsafe.Sizeof(v)) + 8
			text(v.Name)
		}
		for _, m := range e.Members {
			entry(m)
		}
	}
	for _, e := range f.Types {
		entry(e)
	}
	for _, m := range f.Modules {
		n += int(unsafe.Sizeof(m))
		text(m.Name)
		for _, s := range m.Symbols {
			n += int(unsafe.Sizeof(s))
			text(s.Name)
			text(s.Type)
			text(s.Comment)
		}
	}
	return n
}

// Everything that a file holds counts for the limit.
func TestBudget(t *testing.T) {
	many := func(s string) string { return strings.Repeat(s, 1000) }
	files := map[string][]byte{
		"layouts":     doc(layouts, ""),
		"members":     doc("<DataType><Name>T</Name><BitSize>32</BitSize>"+many("<SubItem><Name>m</Name><Type>INT</Type><Comment>text</Comment><BitSize>16</BitSize><BitOffs>0</BitOffs></SubItem>")+"</DataType>", ""),
		"enumeration": doc("<DataType><Name>T</Name><BitSize>16</BitSize><BaseType>INT</BaseType>"+many("<EnumInfo><Text>A</Text><Enum>1</Enum></EnumInfo>")+"</DataType>", ""),
		"dimensions":  doc("<DataType><Name>T</Name><BitSize>16</BitSize><BaseType>INT</BaseType>"+strings.Repeat("<ArrayInfo><LBound>0</LBound><Elements>1</Elements></ArrayInfo>", 100)+"</DataType>", ""),
		"symbols":     doc("", `<Module><DataAreas><DataArea><AreaNo CreateSymbols="1"/>`+many("<Symbol><Name>s</Name><BaseType>INT</BaseType><BitSize>16</BitSize></Symbol>")+"</DataArea></DataAreas></Module>"),
		"modules":     doc("", many("<Module/>")),
	}
	names, _ := filepath.Glob("testdata/*.tmc")
	for _, name := range names {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		files[name] = b
	}
	for name, b := range files {
		f, made, err := read(b, Options{})
		if n := kept(f); err != nil || made < n || n == 0 {
			t.Errorf("%s: %d bytes counted, %d kept, %v", name, made, n, err)
		}
	}
	// Few enough elements, and still too much.
	for name, b := range map[string][]byte{
		"members": doc("<DataType><Name>T</Name>"+strings.Repeat("<SubItem/>", 900_000)+"</DataType>", ""),
		"comment": doc("<DataType><Name>T</Name></DataType>"+strings.Repeat("<DataType><Name>T</Name></DataType>", 900_000), ""),
	} {
		if _, err := Parse(b, Options{}); !errors.Is(err, adscodec.ErrTypeLimit) || !strings.Contains(err.Error(), "memory") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// An element counts once, however it is written, and text does not count.
func TestCountElements(t *testing.T) {
	const most = 10
	for name, tc := range map[string]struct {
		one string
		n   int // of them fit
	}{
		"empty": {"<SubItem/>", 10}, "with an end": {"<SubItem></SubItem>", 10}, "with a prefix": {"<a:SubItem a=\"<\" />", 10}, "on two lines": {"<SubItem\n/>", 10},
		"in a comment": {"<!--<SubItem/>-->", 100}, "in text": {"<![CDATA[<SubItem/>]]>", 100}, "in an instruction": {"<?x <SubItem/>?>", 100},
		"other": {"<SubItems/><Name>SubItem</Name>", 100},
	} {
		if err := checkSize([]byte(strings.Repeat(tc.one, tc.n)), most); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if err := checkSize([]byte(strings.Repeat(tc.one, most+1)), most); tc.n == 10 && !errors.Is(err, adscodec.ErrTypeLimit) {
			t.Errorf("%s: 11 pass: %v", name, err)
		}
	}
	if err := checkSize([]byte("<"+strings.Repeat("a", maxTag)+":SubItem/>"), most); !errors.Is(err, adscodec.ErrTypeLimit) {
		t.Errorf("a long prefix: %v", err)
	}
	for name, s := range map[string]string{"declaration": `<!DOCTYPE x "<!--"><SubItem/>`, "no end of a comment": "<!-- <SubItem/>", "cut": "<", "cut name": "<Sub"} {
		if _, err := Parse([]byte(s), Options{}); !errors.Is(err, adscodec.ErrMalformed) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func FuzzParse(f *testing.F) {
	// Small seeds: with whole files, the fuzzer does little but shorten them.
	for i, t := range strings.SplitAfter(layouts, "</DataType>") {
		f.Add(doc(t, ""), i%2 == 0)
	}
	item := "<SubItem><Name>m</Name><Type%s>INT</Type>%s<BitSize>32</BitSize><BitOffs X64=\"64\">32</BitOffs></SubItem>"
	for _, r := range [][2]string{{"", ""}, {` PointerTo="1"`, ""}, {"", `<ArrayInfo Level="0"><LBound>0</LBound><Elements>2</Elements></ArrayInfo>`}} {
		f.Add(doc("<DataType><Name>T</Name><BitSize>64</BitSize><ExtendsType>U</ExtendsType>"+fmt.Sprintf(item, r[0], r[1])+"</DataType>", ""), true)
	}
	f.Add(doc("<DataType><Name>E</Name><BitSize>16</BitSize><BaseType>INT</BaseType><EnumInfo><Text>A</Text><Enum>#x1</Enum></EnumInfo></DataType>", ""), false)
	f.Add(doc("", `<Module TargetPlatform="TwinCAT RT (x64)"><DataAreas><DataArea><AreaNo CreateSymbols="1"/><Symbol><Name>s</Name><BaseType>T</BaseType><BitSize>8</BitSize></Symbol></DataArea></DataAreas></Module>`), false)
	f.Fuzz(func(t *testing.T, b []byte, x64 bool) {
		o := Options{PointerSize: 4}
		if x64 {
			o.PointerSize = 8
		}
		file, made, err := read(b, o)
		if err != nil {
			if !errors.Is(err, adscodec.ErrMalformed) && !errors.Is(err, adscodec.ErrTypeLimit) {
				t.Error(err)
			}
			return
		}
		if n := kept(file); made < n {
			t.Errorf("%d bytes counted, %d kept", made, n)
		}
		types, err := adscodec.NewTypes(file.Types, adscodec.TypeLimits{Values: 10_000, Bytes: 1 << 16})
		if err != nil {
			return
		}
		for _, e := range file.Types {
			if e.Size <= 1<<12 {
				_, _ = types.Decode(e.Name, make([]byte, e.Size))
			}
		}
	})
}

// A value needs the encoding of its STRING, and none of the other properties.
func TestEncodingAttribute(t *testing.T) {
	props := func(value string) string {
		return "<Properties><Property><Name>hide</Name></Property><Property><Name>TcEncoding</Name><Value>" + value + "</Value></Property></Properties>"
	}
	text := "<Type>STRING(7)</Type><BitSize>64</BitSize><BitOffs>0</BitOffs>"
	file := func(value string) []byte {
		return doc("<DataType><Name>T_Text</Name><BitSize>64</BitSize><BaseType>STRING(7)</BaseType>"+props(value)+"</DataType><DataType><Name>S</Name><BitSize>64</BitSize><SubItem><Name>s</Name>"+text+props(value)+"</SubItem></DataType>",
			"<Module><Name>M</Name><DataAreas><DataArea><AreaNo CreateSymbols=\"true\">3</AreaNo><Symbol><Name>v</Name><BaseType>STRING(7)</BaseType><BitSize>64</BitSize><BitOffs>0</BitOffs>"+props(value)+"</Symbol></DataArea></DataAreas></Module>")
	}
	f, err := Parse(file("UTF-8"), Options{})
	if err != nil {
		t.Fatal(err)
	}
	types, err := adscodec.NewTypes(f.Types, adscodec.TypeLimits{})
	if err != nil {
		t.Fatal(err)
	}
	const want = "\u20ac"
	b := append([]byte(want), make([]byte, 5)...)
	if v, err := types.Decode("T_Text", b); !errors.Is(err, adscodec.ErrUnsupportedType) { // only the type says it
		t.Errorf("%v, %v", v, err)
	}
	if v, err := types.Decode("S", b); err != nil || v.(map[string]any)["s"] != want {
		t.Errorf("%v, %v", v, err)
	}
	s := symbol(t, f, "v")
	if v, err := types.DecodeSymbol(s, b); err != nil || v != want || len(s.Attributes) != 1 {
		t.Errorf("%v, %v, %+v", v, err, s)
	}
	long := strings.Repeat("x", maxName+1)
	member := doc("<DataType><Name>S</Name><BitSize>64</BitSize><SubItem><Name>s</Name>"+text+props(long)+"</SubItem></DataType>", "")
	only := doc("", "<Module><Name>M</Name><DataAreas><DataArea><AreaNo CreateSymbols=\"true\">3</AreaNo><Symbol><Name>v</Name><BaseType>INT</BaseType>"+props(long)+"</Symbol></DataArea></DataAreas></Module>")
	for _, b := range [][]byte{file(long), member, only} {
		if _, err := Parse(b, Options{}); err == nil {
			t.Error("a value of any length")
		}
	}
}
