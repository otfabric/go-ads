// SPDX-License-Identifier: MIT

package adscodec

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
	"unicode"
)

func table(t testing.TB, entries ...DataType) *Types {
	t.Helper()
	types, err := NewTypes(entries, TypeLimits{})
	if err != nil {
		t.Fatal(err)
	}
	return types
}

func enum(typ string, size uint32, values ...EnumValue) DataType {
	id, _ := DataTypeID(typ)
	return DataType{Name: "E", Type: typ, Size: size, DataType: id, Enum: values}
}

// The first of several names for a value wins, and so does the first of
// several values for a name, whatever order the index has.
func TestEnumDuplicates(t *testing.T) {
	var values []EnumValue
	for i := range 40 { // enough that an unstable sort would show
		values = append(values, EnumValue{fmt.Sprintf("Seven%02d", 39-i), int64(7)}, EnumValue{"Same", int64(i - 20)})
	}
	values = append(values, EnumValue{"SAME", int64(100)}, EnumValue{"other", int64(-7)}, EnumValue{"OTHER", int64(8)}, EnumValue{"Other", uint64(9)})
	types := table(t, enum("INT", 2, values...), DataType{Name: "T", Type: "E", Size: 2, DataType: 2})
	for v, want := range map[any]string{int64(7): "Seven39", uint64(7): "Seven39", 7: "Seven39", int64(-20): "Same", int64(-7): "Same", int64(100): "SAME", 8: "Same", 101: "", int64(math.MinInt64): "", uint64(math.MaxUint64): "", "7": "", nil: ""} {
		for _, typ := range []string{"E", "e", "T"} {
			if got, ok := types.EnumName(typ, v); got != want || ok != (want != "") {
				t.Errorf("name of %v in %s: %q, %v, want %q", v, typ, got, ok, want)
			}
		}
	}
	for name, want := range map[string]any{"Same": int64(-20), "same": int64(-20), "SAME": int64(100), "other": int64(-7), "oTHER": int64(-7), "OTHER": int64(8), "Other": int64(9), "seven05": int64(7)} {
		b, err := types.Encode("T", name)
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := types.Decode("E", b); got != want {
			t.Errorf("value of %s: %v, want %v", name, got, want)
		}
	}
	for _, name := range []string{"", "Sam", "Samee", "Seven40"} {
		if _, err := types.Encode("E", name); err == nil {
			t.Errorf("%q has a value", name)
		}
	}
}

// The index finds what a search from the front finds.
func FuzzEnum(f *testing.F) {
	f.Add("a,B,b,\u00b5,\u00df,,a", "\u00b5", []byte{3, 0, 3, 255, 1}, int64(3))
	f.Add("K,\u212a,s,\u017f", "S", []byte{0, 0, 0, 0}, int64(-1))
	f.Fuzz(func(t *testing.T, names, name string, numbers []byte, n int64) {
		var values []EnumValue
		for i, s := range strings.Split(names, ",") {
			v := any(int64(0))
			if i < len(numbers) {
				if v = int64(int8(numbers[i])); i%2 == 1 {
					v = uint64(numbers[i])
				}
			}
			values = append(values, EnumValue{s, v})
		}
		types := table(t, enum("LINT", 8, values...))
		var wantName string
		var wantValue any
		var foundName, foundValue bool
		neg, abs, _ := toInteger(n)
		for _, v := range values {
			if vn, va, _ := toInteger(v.Value); !foundName && vn == neg && va == abs {
				wantName, foundName = v.Name, true
			}
		}
		for _, same := range []func(a, b string) bool{func(a, b string) bool { return a == b }, strings.EqualFold} {
			for _, v := range values {
				if !foundValue && same(v.Name, name) {
					wantValue, foundValue = v.Value, true
				}
			}
		}
		if got, ok := types.EnumName("E", n); got != wantName || ok != foundName {
			t.Errorf("name of %d: %q, %v, want %q, %v", n, got, ok, wantName, foundName)
		}
		if got, ok := types.enumValue(0, name); got != wantValue || ok != foundValue {
			t.Errorf("value of %q: %v, %v, want %v, %v", name, got, ok, wantValue, foundValue)
		}
	})
}

func TestFold(t *testing.T) {
	for r := range rune(unicode.MaxRune + 1) {
		for f := unicode.SimpleFold(r); ; f = unicode.SimpleFold(f) {
			if fold(string(f)) != fold(string(r)) {
				t.Fatalf("%q and %q", r, f)
			}
			if f == r {
				break
			}
		}
	}
	if fold("\u00df") == fold("ss") || fold("a") == fold("b") {
		t.Error("different texts are the same")
	}
}

const maxNames = math.MaxUint16 // the most that the wire format has

// largeEnum is an enumeration in which every name and value is searched last.
func largeEnum(n int) DataType {
	values := make([]EnumValue, n)
	for i := range values {
		values[i] = EnumValue{fmt.Sprintf("Name%05d", i), int64(i - 32768)}
	}
	return enum("INT", 2, values...)
}

// longArray is an array of n elements, whose type is an alias of an alias with
// names as long as the wire format allows.
func longArray(t testing.TB, n uint32, name int) (*Types, []byte) {
	a, b := strings.Repeat("a", name), strings.Repeat("b", name)
	entries := []DataType{{Name: "A", Type: a, Size: n, Dimensions: []Dimension{{0, n}}}, {Name: a, Type: b, Size: 1, DataType: 17}, {Name: b, Type: "BYTE", Size: 1, DataType: 17}}
	for i := range 100 { // a small map does without the hash of its keys
		entries = append(entries, DataType{Name: fmt.Sprint("Other", i), Type: "INT", Size: 2, DataType: 2})
	}
	return table(t, entries...), make([]byte, n)
}

// fastest returns the shortest time of some runs, to leave out what else the
// machine does.
func fastest(run func()) time.Duration {
	best := time.Duration(math.MaxInt64)
	for range 7 {
		start := time.Now()
		run()
		best = min(best, time.Since(start))
	}
	return best
}

// A device chooses how many names an enumeration has and how long the names of
// types are. The time for one value must not grow with the first, and with the
// second only by the hash of a name, which is about 1 µs for the longest.
func TestLookupTime(t *testing.T) {
	small, large := table(t, largeEnum(64)), table(t, largeEnum(maxNames))
	compare := func(what string, limit float64, a, b func()) {
		t.Helper()
		if x, y := fastest(a), fastest(b); float64(y) > limit*float64(x) {
			t.Errorf("%s: %v, and %v in the worst case", what, x, y)
		}
	}
	name := func(types *Types, v int64) func() {
		return func() {
			for range 2000 {
				if _, ok := types.EnumName("E", v); !ok {
					t.Fatal("no name")
				}
			}
		}
	}
	// 1024 times as many names; a search from the front takes over 100 times as long.
	compare("EnumName", 20, name(small, 63-32768), name(large, maxNames-1-32768))
	value := func(types *Types, name string) func() {
		return func() {
			for range 2000 {
				if _, err := types.Encode("E", name); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	compare("Encode of a name", 20, value(small, "NAME00063"), value(large, "NAME65534"))
	decode := func(name int) func() {
		types, b := longArray(t, 2000, name)
		return func() {
			if _, err := types.Decode("A", b); err != nil {
				t.Fatal(err)
			}
		}
	}
	// Names 2000 times as long; it took over 2000 times as long.
	compare("Decode", 200, decode(30), decode(60_000))
}

func BenchmarkEnumName(b *testing.B) {
	for _, n := range []int{16, maxNames} {
		types := table(b, largeEnum(n))
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			for b.Loop() {
				types.EnumName("E", int64(n-1-32768))
			}
		})
	}
}

// longEnum is an enumeration with names as long as the wire format allows, 255
// bytes, that differ only at the end.
func longEnum(n int) DataType {
	e := largeEnum(n)
	for i := range e.Enum {
		e.Enum[i].Name = strings.Repeat("n", 255-len(e.Enum[i].Name)) + e.Enum[i].Name
	}
	return e
}

func BenchmarkEnumValue(b *testing.B) {
	for _, n := range []int{16, maxNames} {
		for what, e := range map[string]DataType{"short": largeEnum(n), "255 bytes": longEnum(n)} {
			types := table(b, e)
			for spelling, name := range map[string]string{"same": e.Enum[n-1].Name, "other case": strings.ToUpper(e.Enum[n-1].Name)} {
				b.Run(fmt.Sprintf("%d/%s/%s", n, what, spelling), func(b *testing.B) {
					for b.Loop() {
						if _, err := types.Encode("E", name); err != nil {
							b.Fatal(err)
						}
					}
				})
			}
		}
	}
}

// BenchmarkNewTypes is what the index costs: the largest enumeration, with
// names in the worst order for it.
func BenchmarkNewTypes(b *testing.B) {
	for what, e := range map[string]DataType{"short": largeEnum(maxNames), "255 bytes": longEnum(maxNames)} {
		b.Run(what, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				table(b, e)
			}
		})
	}
}

func BenchmarkDecodeLongNames(b *testing.B) {
	for _, n := range []int{8, maxNames} {
		types, data := longArray(b, 10_000, n)
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			for b.Loop() {
				if _, err := types.Decode("A", data); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
