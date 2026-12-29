// SPDX-License-Identifier: MIT

package exactjson

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/otfabric/go-ads/internal/measure"
)

type node struct {
	Name     string           `json:"name"`
	Children []*node          `json:"children,omitempty"`
	ByName   map[string]node  `json:"byName"`
	At       time.Time        `json:"at"`
	Raw      json.RawMessage  `json:"raw"`
	Any      any              `json:"any"`
	Plain    [2]int           // under its own name
	Hidden   string           `json:"-"`
	private  string           // not a member
	Numbers  map[string][]int `json:"numbers"`
}

func none([][]byte) error { return nil }

func TestElements(t *testing.T) {
	s := Of(reflect.TypeFor[*node]())
	_ = node{private: "it is no member"}.private
	for text, want := range map[string]error{
		`{"name":"a","children":[{"name":"b","children":[{"name":"c"}]}]}`: nil,
		`{"Name":"a"}`:                               ErrName,
		`{"NAME":"a"}`:                               ErrName,
		`{"name":"a","name":"b"}`:                    ErrName,
		`{"n\u0061me":"a"}`:                          ErrName, // the same name for the decoder
		`{"children":[{"name":"b","name":"c"}]}`:     ErrName,
		`{"children":[{"Children":[]}]}`:             ErrName,
		`{"byName":{"X":{"name":"a"},"x":{}}}`:       nil, // the names of a map are its own
		`{"byName":{"\u0058\n":{"name":"a"}}}`:       nil,
		`{"byName":{"X":{"Name":"a"}}}`:              ErrName,
		`{"raw":{"Name":1,"Name":2}}`:                nil,
		`{"any":{"Name":1,"Name":[{"x":1}]}}`:        nil,
		`{"at":"2026-01-01T00:00:00Z"}`:              nil,
		`{"Plain":[1,2]}`:                            nil,
		`{"plain":[1,2]}`:                            ErrName,
		`{"Hidden":"x"}`:                             ErrName,
		`{"private":"x"}`:                            ErrName,
		`{"numbers":{"a":[1,2],"A":[3]}}`:            nil,
		`{"children":{"Name":1}}`:                    nil, // not decoded: the decoder refuses it
		`{"byName":[{"Name":1}]}`:                    nil,
		`{"name":{"Name":1}}`:                        nil,
		`[{"Name":1}]`:                               nil,
		`{"children":[[{"Name":1}]]}`:                nil,
		`{"children":[null,{"name":"b"}],"at":null}`: nil,
		" {\n\t\"name\" : \"a\" ,\r\n \"children\" : [ ] , \"byName\" : { } }\n": nil,
		`{"name":"a"`:         ErrSyntax,
		`{"name":"a"} x`:      ErrSyntax,
		`{"name":"a",}`:       ErrSyntax,
		`{"name" "a"}`:        ErrSyntax,
		`{"name":}`:           ErrSyntax,
		`{"name"`:             ErrSyntax,
		`{"name":"a" "at":1}`: ErrSyntax,
		`{"children":[1,]}`:   ErrSyntax,
		`{"children":[1 2]}`:  ErrSyntax,
		`{"children":[1`:      ErrSyntax,
		`{"children":[`:       ErrSyntax,
		`{name:1}`:            ErrSyntax,
		``:                    ErrSyntax,
		` `:                   ErrSyntax,
		`]`:                   ErrSyntax,
		`{"name":"a"}}`:       ErrSyntax,
		strings.Repeat("[", MaxDepth) + strings.Repeat("]", MaxDepth):     nil,
		strings.Repeat("[", MaxDepth+1) + strings.Repeat("]", MaxDepth+1): ErrSyntax,
	} {
		err := Elements([]byte(text), s, none)
		if !errors.Is(err, want) || (err == nil) != (want == nil) {
			t.Errorf("%.60s: %v", text, err)
		}
	}
	// Nothing is checked without a schema.
	if err := Elements([]byte(`{"a":1,"a":2}`), nil, none); err != nil {
		t.Error(err)
	}
}

// What is JSON here is JSON for encoding/json, and the other way round.
var documents = []string{
	`0`, `-0`, `-`, `01`, `1.`, `1.5`, `.5`, `1e5`, `1E+5`, `1e-05`, `1e`, `1e+`, `-1.25e2`, `+1`, `1.e2`, `0x1`, `--1`, `1.2.3`, `0e0`,
	`true`, `false`, `null`, `tru`, `nul`, `fals`, `True`, `nulll`, `truefalse`,
	`""`, `"a"`, `"a`, `"\""`, `"\\"`, `"\/\b\f\n\r\t"`, `"\u00e9\uD83D\uDE00\ud800"`, `"\u00g0"`, `"\u00"`, `"\x"`, `"\`, `"a\nb"`, "\"a\nb\"", "\"a\tb\"", "\"\x00\"", "\"\x7f\"",
	"\"\xff\xfe\"", "\"\u2028 \u00e9\"", `"<>&"`,
	`[]`, `[ ]`, `{}`, `{ }`, `[[]]`, `[{}]`, `{"a":{}}`, `{"a":[]}`, `[1,2]`, `[1,,2]`, `[,1]`, `[1 ,2 ]`, `{"a":1,"b":[true,null,{"c":"d"}]}`, `{"a":1,"a":2}`,
	`{"a" : "b c" , "d\"e" : [ 1 , " [ ] { } , : " ] }`, `{1:2}`, `{"a"}`, `{"a":}`, `{,}`, `[}`, `{]`, `[1}`, `{"a":1]`, `1 2`, `[] []`, `{} x`, "\ufeff{}", ` 1 `, "\n[\r\n1\t]\n",
	`{"a":"\u0041","b":"\\\""}`, `"\ud83d"`, `[1e999]`, `[-]`, `[.1]`, `{"":0}`, `{"a":tru}`, "[\"\x1f\"]", "\x0c1", `[1]]`, `"a" "b"`, `{"a":["x`, `{"a":[1`, `{"a":{"b":[]`, `{"a"`, `{"a":`,
}

func TestDocuments(t *testing.T) {
	for _, text := range documents {
		check(t, []byte(text))
	}
}

func FuzzDocuments(f *testing.F) {
	for _, text := range documents {
		f.Add([]byte(text))
	}
	f.Fuzz(check)
}

// check compares with encoding/json what this package says of a document: whether it is
// one, what it is without its white space, and what its members are.
func check(t *testing.T, b []byte) {
	err := Elements(b, nil, none)
	if errors.Is(err, ErrSyntax) == json.Valid(b) || err != nil && !errors.Is(err, ErrSyntax) {
		t.Fatalf("%q: %v, and encoding/json says %t", b, err, json.Valid(b))
	}
	if err != nil {
		Members(b, func(_, _ []byte) {}) // anything, without a panic
		Compact(b, func([]byte) {})
		return
	}
	var want, got bytes.Buffer
	if err := json.Compact(&want, b); err != nil {
		t.Fatal(err)
	}
	Compact(b, func(p []byte) { got.Write(p) })
	if got.String() != want.String() {
		t.Fatalf("%q: without white space %q, and %q for encoding/json", b, &got, &want)
	}
	var members []string
	Members(b, func(name, value []byte) {
		if !json.Valid(value) || !json.Valid([]byte(`"`+string(name)+`"`)) {
			t.Fatalf("%q: member %q: %q", b, name, value)
		}
		members = append(members, `"`+string(name)+`":`+string(value))
	})
	if b = bytes.TrimSpace(b); b[0] == '{' {
		var again, whole bytes.Buffer
		_ = json.Compact(&again, []byte("{"+strings.Join(members, ",")+"}"))
		_ = json.Compact(&whole, b)
		if again.String() != whole.String() {
			t.Fatalf("%q: members %q", b, members)
		}
	} else if len(members) > 0 {
		t.Fatalf("%q: members %q", b, members)
	}
}

// Nothing is allocated for what is in a document, whatever its size: not for its
// names, its texts or its numbers. The one allocation is the list of names that
// each gets, of 768 bytes.
func TestNothingIsAllocated(t *testing.T) {
	s := Of(reflect.TypeFor[node]())
	one := `{"name":"a\u00e9","children":[{"name":"b","Plain":[1,-2.5e3]},{"children":[{},null]}],"byName":{"x":{"name":"y"}},"any":[true,false,{"z":"\n"}]}`
	b := []byte(`{"children":[` + strings.TrimSuffix(strings.Repeat(one+", ", 1000), ", ") + `]}`)
	elements, parts, members := 0, 0, 0
	allocs := testing.AllocsPerRun(10, func() {
		if err := Elements(b, s, func(keys [][]byte) error { elements++; return nil }); err != nil {
			t.Fatal(err)
		}
		Compact(b, func(p []byte) { parts += len(p) })
		Members(b, func(name, value []byte) { members += len(value) })
	})
	if allocs > 1 || elements != 11*10000 || parts != 11*(len(b)-999) || members != 11*(len(b)-len(`{"children":}`)) {
		t.Errorf("%v allocations for %d bytes, %d elements, %d bytes without white space, %d of members", allocs, len(b), elements, parts, members)
	}
}

func TestElementsAreCounted(t *testing.T) {
	s := Of(reflect.TypeFor[node]())
	var got []string
	stop := errors.New("stop")
	err := Elements([]byte(`{"children":[{"children":[{},{}]},{}],"Plain":[1,2],"any":[[3]]}`), s, func(keys [][]byte) error {
		got = append(got, string(bytes.Join(keys, []byte("."))))
		if len(got) == 8 {
			return stop
		}
		return nil
	})
	if want := "children children.children children.children children Plain Plain any any"; strings.Join(got, " ") != want || !errors.Is(err, stop) {
		t.Errorf("%q, %v", got, err)
	}
}

func TestOfRefuses(t *testing.T) {
	for name, typ := range map[string]reflect.Type{
		"embedded": reflect.TypeFor[struct{ node }](),
		"wide": reflect.StructOf(func() (f []reflect.StructField) {
			for i := range 65 {
				f = append(f, reflect.StructField{Name: "F" + strings.Repeat("x", i), Type: reflect.TypeFor[int]()})
			}
			return f
		}()),
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Error(name)
				}
			}()
			Of(typ)
		}()
	}
}

// keptBeside is what is in use after Read beside the bytes that it returned, at most: its
// own room for them, and what the measuring leaves. 27 KB is the most that was measured,
// with the race detector.
const keptBeside = 64 << 10

// asked counts what is taken from a reader.
type asked struct {
	r        io.Reader
	n, bytes int
}

func (a *asked) Read(p []byte) (int, error) {
	n, err := a.r.Read(p)
	a.n, a.bytes = a.n+1, a.bytes+n
	return n, err
}

// askedSized is one that says how much the reader has.
type askedSized struct{ *asked }

func (a askedSized) Len() int { return a.r.(interface{ Len() int }).Len() }

// unsized is a reader that does not say how much it has.
type unsized struct{ r io.Reader }

func (u unsized) Read(p []byte) (int, error) { return u.r.Read(p) }

// Read takes what a reader has and no more, in memory that goes by what it read.
func TestRead(t *testing.T) {
	broken := errors.New("broken")
	for _, size := range []int{0, 1, minPart - 1, minPart, 3 * minPart, 3*minPart + 1, maxPart, 5*maxPart + 5} {
		text := strings.Repeat("0123456789abcdef", size/16+1)[:size]
		for name, tt := range map[string]struct {
			r     func() io.Reader
			sized bool
		}{
			"sized":   {func() io.Reader { return strings.NewReader(text) }, true},
			"unsized": {func() io.Reader { return unsized{strings.NewReader(text)} }, false},
			"slow":    {func() io.Reader { return iotest.OneByteReader(strings.NewReader(text)) }, false},
		} {
			r := tt.r()
			most := uint64(size) + 16<<10 // what Read allocates at most: a large piece of memory is whole pages
			if !tt.sized {
				most = uint64(min(3*size+64<<10, 2*size+4<<20))
			}
			var b []byte
			var err error
			calls := &asked{r: r}
			var counting io.Reader = calls
			if tt.sized {
				counting = askedSized{calls}
			}
			// What it has in use at one time is what it allocates in all, when the reader
			// says how much it has; from another reader, the pieces and all of them in one.
			measured := measure.Of
			if tt.sized { // one bound for both, and near: without the looks
				measured = measure.Sum
			}
			got := measured(func() any { b, err = Read(counting, size); return b })
			if made := uint64(got.Allocated); err != nil || string(b) != text || made > most || uint64(got.Peak) > most || got.Kept > size+keptBeside {
				t.Errorf("%s, %d bytes: %d bytes read, %d allocated, %d in use at one time, %d kept: %v", name, size, len(b), made, got.Peak, got.Kept, err)
			}
			// Its work: every byte is taken from the reader once, and copied once more
			// when the reader did not say how many there are.
			if calls.bytes != size || tt.sized && calls.n > 2 {
				t.Errorf("%s, %d bytes: %d bytes taken from the reader in %d calls", name, size, calls.bytes, calls.n)
			}
			if size >= maxPart {
				t.Logf("%s, %d bytes: %d allocated of %d, %d in use at one time (%d looks), %d kept, %d calls of the reader, in %v", name, size, got.Allocated, most, got.Peak, got.Samples, got.Kept, calls.n, got.Time)
			}
			if size == 0 {
				continue
			}
			// One byte too many is refused, and what that takes goes by the limit.
			refused := func() {
				if b, err = Read(tt.r(), size-1); !errors.Is(err, ErrSize) || b != nil {
					t.Errorf("%s, %d bytes with a limit of one less: %d bytes read: %v", name, size, len(b), err)
				}
			}
			var made uint64
			if tt.sized {
				most = 4096 // it says that it has too much: nothing is read
				made, _ = measure.Usual(refused)
			} else {
				made = uint64(measure.Sum(func() any { refused(); return nil }).Allocated)
			}
			if made > most {
				t.Errorf("%s, %d bytes with a limit of one less: %d allocated", name, size, made)
			}
			if _, err := Read(io.MultiReader(tt.r(), iotest.ErrReader(broken)), 2*size); !errors.Is(err, broken) {
				t.Errorf("%s, %d bytes and an error: %v", name, size, err)
			}
		}
	}
	// A reader that has more than it says, within the limit and beyond it.
	for limit, want := range map[int]error{4: nil, 3: ErrSize} {
		if b, err := Read(liar{strings.NewReader("abcd")}, limit); !errors.Is(err, want) || err == nil && string(b) != "abcd" {
			t.Errorf("%q, %v", b, err)
		}
	}
	long := strings.NewReader(strings.Repeat("x", 1<<20))
	if made, most := measure.Usual(func() {
		if _, err := Read(long, 100); !errors.Is(err, ErrSize) {
			t.Error(err)
		}
	}); made > 4096 {
		t.Errorf("%d bytes allocated, %d at most", made, most)
	}
}

type listed struct {
	Name  string       `json:"name"`
	Items List[listed] `json:"items,omitempty"`
	Plain List[int]    `json:"plain,omitzero"`
}

// A List is decoded as the list that it is, into memory of its size, and its
// names are checked as those of any list.
func TestList(t *testing.T) {
	List[int](nil).sized() // it does nothing: it is there to tell a List from another slice
	s := Of(reflect.TypeFor[listed]())
	for text, want := range map[string]error{
		`{"name":"a","items":[{"name":"b","items":[{"plain":[1,2,3]},{}]},{"items":[]},{"items":null}],"plain":[]}`: nil,
		" {\"items\" : [ { } , {\"plain\":[ 1 , 2 ]\n} ] , \"plain\":null}":                                         nil,
		`{"items":[{"Name":"b"}]}`:           ErrName,
		`{"items":[{"items":[{"x":1}]}]}`:    ErrName,
		`{"items":[{"name":"b","name":""}]}`: ErrName,
	} {
		if err := Elements([]byte(text), s, none); !errors.Is(err, want) || (err == nil) != (want == nil) {
			t.Errorf("%s: %v", text, err)
		}
		if want != nil {
			continue
		}
		var got listed
		var plain struct {
			Name  string
			Items []listed
			Plain []int
		}
		if err := json.Unmarshal([]byte(text), &got); err != nil {
			t.Fatal(err)
		}
		_ = json.Unmarshal([]byte(text), &plain)
		a, _ := json.Marshal(got)
		b, _ := json.Marshal(listed{plain.Name, plain.Items, plain.Plain})
		if string(a) != string(b) || (got.Plain == nil) != (plain.Plain == nil) || cap(got.Items) != len(got.Items) {
			t.Errorf("%s: %s, and %s as a list of another type; room for %d", text, a, b, cap(got.Items))
		}
	}
	// What is no list, and what is no JSON, is for the decoder to refuse.
	var l List[int]
	for _, text := range []string{`{"a":1}`, `"x"`, `[1,"x"]`, `[1,`, `[1 2]`, `[`, ``, `[1,"x`} {
		if err := json.Unmarshal([]byte(text), &l); err == nil {
			t.Errorf("%s: %v", text, l)
		}
		if err := l.UnmarshalJSON([]byte(text)); err == nil {
			t.Errorf("%s: %v", text, l)
		}
	}
	// A long list is allocated once.
	long := []byte("[" + strings.TrimSuffix(strings.Repeat("7,", 100_000), ",") + "]")
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	err := json.Unmarshal(long, &l)
	runtime.ReadMemStats(&after)
	if made := after.TotalAlloc - before.TotalAlloc; err != nil || len(l) != 100_000 || cap(l) != len(l) || made > 8*100_000+64<<10 {
		t.Errorf("%d numbers, room for %d, %d bytes allocated: %v", len(l), cap(l), made, err)
	}
}

// liar is a reader that says that it has two bytes, whatever it has.
type liar struct{ io.Reader }

func (liar) Len() int { return 2 }

// The memory of a walk is the same for a document of any depth: one that is as deep as a
// document can be, and one that is deeper and refused, cost what a flat one costs. A level
// that a Schema describes is one of the first Deep, and the names are those of these.
func TestDepthTakesNoMemory(t *testing.T) {
	const most = 8 << 10 // bytes for a walk: the names of Deep levels
	nested := func(open, shut string, n int) []byte {
		return []byte(strings.Repeat(open, n) + strings.Repeat(shut, n))
	}
	s := Of(reflect.TypeFor[listed]())
	inList := func(n int) []byte { // n levels of items in items, which the Schema describes
		return []byte(strings.Repeat(`{"items":[`, n) + strings.Repeat(`]}`, n))
	}
	for name, tt := range map[string]struct {
		b    []byte
		s    *Schema
		want error
		keys int // the most names that each is called with
	}{
		"arrays, as deep as a document is":      {nested("[", "]", MaxDepth), nil, nil, 0},
		"arrays, one deeper":                    {nested("[", "]", MaxDepth+1), nil, ErrSyntax, 0},
		"arrays that do not end":                {[]byte(strings.Repeat("[", MaxDepth+1)), nil, ErrSyntax, 0},
		"objects, as deep as a document is":     {nested(`{"a":`, "}", MaxDepth-1), nil, ErrSyntax, 0}, // the innermost has no value
		"objects around an array":               {[]byte(strings.Repeat(`{"a":`, MaxDepth-1) + "[1]" + strings.Repeat("}", MaxDepth-1)), nil, nil, Deep},
		"arrays in objects":                     {nested(`{"a":[`, "]}", MaxDepth/2), nil, nil, Deep / 2},
		"what a Schema describes, as deep":      {inList(Deep / 2), s, nil, Deep/2 - 1},
		"what a Schema describes, one deeper":   {inList(Deep/2 + 1), s, ErrSyntax, Deep / 2},
		"what a Schema does not describe there": {[]byte(`{"name":` + string(nested("[", "]", MaxDepth-1)) + `}`), s, nil, 1},
	} {
		var before, after runtime.MemStats
		keys := 0
		runtime.ReadMemStats(&before)
		steps := Scanned()
		err := Elements(tt.b, tt.s, func(k [][]byte) error { keys = max(keys, len(k)); return nil })
		steps = Scanned() - steps
		runtime.ReadMemStats(&after)
		// All that it allocates is most at most, so no more than that is in use at any
		// one time; and its work is one pass over the bytes.
		if made := after.TotalAlloc - before.TotalAlloc; !errors.Is(err, tt.want) || (err == nil) != (tt.want == nil) || made > most || keys != tt.keys || steps != int64(len(tt.b)) {
			t.Errorf("%s: %d bytes allocated for %d, each with %d names at most, %d bytes gone through: %v", name, made, len(tt.b), keys, steps, err)
		}
		if got := json.Valid(tt.b); tt.s == nil && got != (err == nil) {
			t.Errorf("%s: encoding/json says %t", name, got)
		}
	}
	if b, err := Read(short{strings.NewReader("abcd")}, 16); !errors.Is(err, ErrSize) || b != nil {
		t.Errorf("a reader that has less than nothing: %q, %v", b, err)
	}
}

// short is a reader that says that it has fewer bytes than none.
type short struct{ io.Reader }

func (short) Len() int { return -2 }

// Each gives the elements of an array as they are written, and ends with the first error
// of its function. It is for a document that was checked: what is no array has no
// elements, and one that is cut has those before the cut.
func TestEach(t *testing.T) {
	for text, want := range map[string][]string{
		` [ 1 , {"a":[2]} ,"x" ] `: {`1`, `{"a":[2]}`, `"x"`},
		`[]`:                       nil,
		`{}`:                       nil,
		``:                         nil,
		`7`:                        nil,
		`[1,"x`:                    {`1`},
	} {
		var got []string
		before := Scanned()
		if err := Each([]byte(text), func(element []byte) error { got = append(got, string(element)); return nil }); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %q: %v", text, got, err)
		}
		if n := Scanned() - before; n != int64(len(text)) {
			t.Errorf("%q: %d bytes counted", text, n)
		}
	}
	stop, calls := errors.New("stop"), 0
	if err := Each([]byte(`[1,2,3]`), func([]byte) error { calls++; return stop }); !errors.Is(err, stop) || calls != 1 {
		t.Errorf("%d calls: %v", calls, err)
	}
}
