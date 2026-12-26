// SPDX-License-Identifier: MIT

package adscodec

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
)

func extends(base string, d DataType) DataType {
	d.Type = base
	return d
}

func TestInheritedMembers(t *testing.T) {
	a, b, c := item("a", "INT", 2, 0, 2), item("b", "INT", 2, 2, 2), item("c", "INT", 2, 4, 2)
	for name, list := range map[string][]DataType{
		"own members only":  {extends("Mid", structure("Top", 6, c)), extends("Base", structure("Mid", 4, b)), structure("Base", 2, a)},
		"all members":       {extends("Mid", structure("Top", 6, a, b, c)), extends("Base", structure("Mid", 4, a, b)), structure("Base", 2, a)},
		"through an alias":  {extends("Mid", structure("Top", 6, c)), {Name: "Mid", Type: "Base", DataType: 65, Size: 4}, structure("Base", 4, a, b)},
		"spelled otherwise": {extends("BASE", structure("Top", 6, b, c)), structure("Base", 2, a)},
	} {
		types, err := NewTypes(list, TypeLimits{})
		if err != nil {
			t.Fatal(name, err)
		}
		want := map[string]any{"a": int64(1), "b": int64(2), "c": int64(3)}
		data := []byte{1, 0, 2, 0, 3, 0}
		if v, err := types.Decode("Top", data); err != nil || !reflect.DeepEqual(v, want) {
			t.Errorf("%s: %v, %v", name, v, err)
		}
		if b, err := types.Encode("Top", want); err != nil || !reflect.DeepEqual(b, data) {
			t.Errorf("%s: %x, %v", name, b, err)
		}
		if _, err := types.Encode("Top", map[string]any{"c": 3}); !errors.Is(err, ErrValue) {
			t.Errorf("%s: without the inherited ones: %v", name, err)
		}
		if e, _ := types.Lookup("Top"); len(e.Members) != 3 || e.Members[0].Name != "a" {
			t.Errorf("%s: %+v", name, e)
		}
	}
}

// Without its base, a type would be read as if it had fewer members.
func TestBaseThatIsNotDescribed(t *testing.T) {
	types := table(t, extends("Mid", structure("Top", 6, item("c", "INT", 2, 4, 2))), extends("Gone", structure("Mid", 4, item("b", "INT", 2, 2, 2))),
		structure("Outer", 6, item("x", "Top", 65, 0, 6)))
	for _, typ := range []string{"Mid", "Top", "Outer"} {
		size, err := types.SizeOf(typ)
		if err != nil {
			t.Fatal(err)
		}
		if v, err := types.Decode(typ, make([]byte, size)); !errors.Is(err, ErrUnsupportedType) {
			t.Errorf("%s: %v, %v", typ, v, err)
		}
		if b, err := types.Encode(typ, map[string]any{}); !errors.Is(err, ErrUnsupportedType) {
			t.Errorf("%s: %x, %v", typ, b, err)
		}
	}
	// These have no members to miss.
	for _, base := range []string{"POINTER TO Gone", "PVOID", "INT", "S"} {
		types := table(t, extends(base, structure("S", 2, item("a", "INT", 2, 0, 2))))
		if v, err := types.Decode("S", []byte{1, 0}); err != nil || !reflect.DeepEqual(v, map[string]any{"a": int64(1)}) {
			t.Errorf("%s: %v, %v", base, v, err)
		}
	}
}

// A device decides what extends what.
func TestInheritLimits(t *testing.T) {
	loop := []DataType{extends("B", structure("A", 2, item("a", "INT", 2, 0, 2))), extends("A", structure("B", 2, item("b", "INT", 2, 0, 2)))}
	if _, err := NewTypes(loop, TypeLimits{}); !errors.Is(err, ErrMalformed) {
		t.Error(err)
	}
	var chain []DataType
	for i := range 40 {
		chain = append(chain, extends(fmt.Sprintf("T%d", i+1), structure(fmt.Sprintf("T%d", i), 100, item(fmt.Sprintf("m%d", i), "INT", 2, uint32(2*i), 2))))
	}
	chain[39].Type = ""
	for _, c := range []struct {
		limits TypeLimits
		err    error
	}{{TypeLimits{}, nil}, {TypeLimits{Depth: 39}, ErrTypeLimit}, {TypeLimits{Values: 700}, ErrTypeLimit}} {
		if _, err := NewTypes(chain, c.limits); !errors.Is(err, c.err) || err == nil != (c.err == nil) {
			t.Errorf("%+v: %v", c.limits, err)
		}
	}
}
