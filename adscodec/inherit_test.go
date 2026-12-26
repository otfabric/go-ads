// SPDX-License-Identifier: MIT

package adscodec

import (
	"bytes"
	"errors"
	"fmt"
	"reflect"
	"strings"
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

// What a base says about its bytes holds in its heirs: an address in them is not
// written, and neither is a function block.
func TestInheritedFlags(t *testing.T) {
	for _, flag := range []uint32{1 << 2, 1 << 23, 1 << 27, TypeFlagMethods} {
		base := structure("B", 8, item("a", "ULINT", 21, 0, 8))
		base.Flags = flag
		types := table(t, base, extends("B", structure("D", 16, item("c", "ULINT", 21, 8, 8))), extends("D", structure("E", 24, item("e", "ULINT", 21, 16, 8))),
			structure("S", 16, item("d", "D", 65, 0, 16)))
		for name, v := range map[string]any{"D": map[string]any{"a": 1, "c": 2}, "E": map[string]any{"a": 1, "c": 2, "e": 3}, "S": map[string]any{"d": map[string]any{"a": 1, "c": 2}}} {
			if b, err := types.Encode(name, v); !errors.Is(err, ErrUnsupportedType) {
				t.Errorf("%#x, %s: %x, %v", flag, name, b, err)
			}
		}
		if got := types.AddressFlags(DataType{Type: "E"}) != 0; got != (flag != TypeFlagMethods) {
			t.Errorf("%#x: an address: %v", flag, got)
		}
	}
}

// The padding at the end of a base is in front of the first own member.
func TestPaddingOfBase(t *testing.T) {
	types := table(t, structure("B", 8, item("a", "DINT", 3, 0, 4), item("b", "BYTE", 17, 4, 1)),
		extends("B", structure("D", 12, item("c", "BYTE", 17, 8, 1))), extends("D", structure("E", 16, item("e", "BYTE", 17, 12, 1))),
		extends("B", structure("Gap", 16, item("c", "BYTE", 17, 12, 1))))
	b, err := types.Encode("E", map[string]any{"a": 1, "b": 2, "c": 3, "e": 4})
	if want := []byte{1, 0, 0, 0, 2, 0, 0, 0, 3, 0, 0, 0, 4, 0, 0, 0}; err != nil || !bytes.Equal(b, want) {
		t.Errorf("%x, %v", b, err)
	}
	if _, err := types.Encode("Gap", map[string]any{"a": 1, "b": 2, "c": 3}); !errors.Is(err, ErrUnsupportedType) {
		t.Error("bytes that belong to nothing:", err)
	}
}

// A few bytes for each heir must not stand for all that a base holds.
func TestInheritedWeight(t *testing.T) {
	attributes := make([]Attribute, 65535)
	parameter := DataType{Name: "f", Methods: []Method{{Parameters: []Parameter{{Attributes: attributes}}}}}
	for name, m := range map[string]DataType{
		"attributes": with(item("m", "BYTE", 17, 0, 1), attributes...),
		"members":    {Name: "m", Type: "BYTE", Size: 1, Members: []DataType{with(DataType{}, attributes...)}},
		"methods":    {Name: "m", Type: "BYTE", Size: 1, Members: []DataType{parameter}},
		"long names": item("m", strings.Repeat("T", 64*65535), 65, 0, 1),
		"names":      {Name: "m", Type: "BYTE", Size: 1, Enum: make([]EnumValue, 65535)},
	} {
		list := []DataType{structure("B", 1, m)}
		for i := range 20 {
			list = append(list, extends("B", structure(fmt.Sprint("D", i), 2, item("x", "BYTE", 17, 1, 1))))
		}
		if _, err := NewTypes(list, TypeLimits{}); !errors.Is(err, ErrTypeLimit) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
