// SPDX-License-Identifier: MIT

package server

import (
	"errors"
	"strings"
	"testing"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
)

func membersServer(t testing.TB) *Server {
	t.Helper()
	s, err := New(ams.Addr{NetID: ams.NetID{1, 2, 3, 4, 1, 1}, Port: 851})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddTypes(
		adscodec.DataType{Name: "in", DataType: 65, Size: 4, Members: []adscodec.DataType{{Name: "a", Type: "INT", DataType: 2, Size: 2}, {Name: "b", Type: "INT", DataType: 2, Offset: 2, Size: 2}}},
		adscodec.DataType{Name: "grid", Type: "in", DataType: 65, Size: 24, Dimensions: []adscodec.Dimension{{Lower: -1, Length: 2}, {Lower: 1, Length: 3}}},
		// The member s has fewer bytes than its type.
		adscodec.DataType{Name: "out", DataType: 65, Size: 26, Members: []adscodec.DataType{{Name: "g", Type: "grid", DataType: 65, Size: 24}, {Name: "s", Type: "in", DataType: 65, Offset: 24, Size: 2}}},
	); err != nil {
		t.Fatal(err)
	}
	if err := s.AddSymbol(Symbol{Name: "M.o", Type: "out"}); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestMemberBounds(t *testing.T) {
	s := membersServer(t)
	if e, ok := s.table.member("M.o.s.a"); !ok || e.Offset != 24 {
		t.Errorf("%+v, %v", e, ok)
	}
	for _, name := range []string{"M.o.s.b", "M.o" + strings.Repeat(".", maxMemberName), "M.o.g[" + strings.Repeat("0", maxMemberName) + ",1]",
		"M.o.g[0,2]xb", "M.o.g[0,2]b", "M.o.g[0,2] .b", "M.o.g[0,2]]", "M.o.g[+0,2]", "M.o.g[0,02]", "M.o.g[-0,2]", "M.o.g[ 0,2]"} {
		if e, ok := s.table.member(name); ok {
			t.Errorf("found %+v", e)
		}
	}
}

// An elementary type is what its name says. A table that says otherwise can make
// a circle that the codec never follows: the server refuses it. Nothing is found
// inside of an elementary type, or of an alias of one.
func TestMemberOfElementaryType(t *testing.T) {
	s := membersServer(t)
	foo := adscodec.DataType{Name: "FOO", Type: "INT", DataType: 2, Size: 2}
	for _, types := range [][]adscodec.DataType{
		{{Name: "INT", Type: "FOO", DataType: 2, Size: 2}, foo},
		{{Name: "DINT", DataType: 3, Size: 4, Members: []adscodec.DataType{{Name: "low", Type: "UINT", DataType: 18, Size: 2}}}},
	} {
		if err := s.AddTypes(types...); !errors.Is(err, ErrType) {
			t.Errorf("%s: %v", types[0].Name, err)
		}
	}
	if err := s.AddTypes(foo,
		adscodec.DataType{Name: "list", DataType: 65, Size: 8, Members: []adscodec.DataType{{Name: "l", Type: "in", DataType: 65, Size: 8, Dimensions: []adscodec.Dimension{{Length: 2}}}}}); err != nil {
		t.Fatal(err)
	}
	for _, typ := range []string{"INT", "FOO", "DINT", "list"} {
		if err := s.AddSymbol(Symbol{Name: "T." + typ, Type: typ}); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"T.INT.x", "T.FOO.x", "T.FOO[0]", "T.DINT.low"} {
		if e, ok := s.table.member(name); ok {
			t.Errorf("found %+v", e)
		}
	}
	list, _ := s.table.find("T.list")
	if e, ok := s.table.member("T.list.l[1].b"); !ok || e.Offset != list.Offset+6 || e.Size != 2 {
		t.Errorf("an array whose type names the elements: %+v, %v", e, ok)
	}
}

// Whatever the name, what is found is inside its symbol and has one name.
func FuzzMember(f *testing.F) {
	s := membersServer(f)
	for _, name := range []string{"M.o.g[0,2].b", "m.O.G[-1,1]", "M.o.s.b", "M.o.g[+0,02]", "M.o..[", "M.o.g[0,2", "M.o.g[0,2]xb"} {
		f.Add(name)
	}
	f.Fuzz(func(t *testing.T, name string) {
		e, ok := s.table.member(name)
		if !ok {
			return
		}
		if uint64(e.Offset)+uint64(e.Size) > 26 || e.Size == 0 {
			t.Fatalf("%q: %+v", name, e)
		}
		if ascii(name) && !strings.EqualFold(e.Name, name) {
			t.Fatalf("%q found %q", name, e.Name)
		}
		if again, ok := s.table.find(e.Name); !ok || !again.same(e) {
			t.Fatalf("%q: %+v, then %+v", name, e, again)
		}
	})
}

func ascii(s string) bool { return strings.IndexFunc(s, func(r rune) bool { return r > 0x7E }) < 0 }
