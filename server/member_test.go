// SPDX-License-Identifier: MIT

package server

import (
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
	for _, name := range []string{"M.o.s.b", "M.o" + strings.Repeat(".", maxMemberName), "M.o.g[" + strings.Repeat("0", maxMemberName) + ",1]"} {
		if e, ok := s.table.member(name); ok {
			t.Errorf("found %+v", e)
		}
	}
}

// Whatever the name, what is found is inside its symbol and has one name.
func FuzzMember(f *testing.F) {
	s := membersServer(f)
	for _, name := range []string{"M.o.g[0,2].b", "m.O.G[-1,1]", "M.o.s.b", "M.o.g[+0,02]", "M.o..[", "M.o.g[0,2"} {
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
		if again, ok := s.table.find(e.Name); !ok || again != e {
			t.Fatalf("%q: %+v, then %+v", name, e, again)
		}
	})
}
