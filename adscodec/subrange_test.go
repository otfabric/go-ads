// SPDX-License-Identifier: MIT

package adscodec

import (
	"errors"
	"math"
	"testing"
)

func TestSubrange(t *testing.T) {
	entry := func(name, under string, id, size uint32) DataType {
		return DataType{Name: name, Type: under, DataType: id, Size: size}
	}
	types := table(t,
		entry("INT (1..5)", "INT", 2, 2), entry("INT (-5..-2)", "INT", 2, 2), entry("ULINT (0..18446744073709551615)", "ULINT", 21, 8),
		entry("LINT(-9223372036854775808..0)", "LINT", 20, 8), entry("INT (A..5)", "INT", 2, 2), entry("INT (1..5", "INT", 2, 2),
		entry("T_Level", "INT (1..5)", 2, 2),
		DataType{Name: "ARRAY [0..1] OF INT (1..5)", Type: "INT (1..5)", DataType: 2, Size: 4, Dimensions: []Dimension{{0, 2}}},
		structure("S", 2, item("n", "INT (1..5)", 2, 0, 2)))
	for _, c := range []struct {
		typ string
		v   any
		err error
	}{
		{"INT (1..5)", 1, nil}, {"INT (1..5)", uint8(5), nil}, {"INT (1..5)", 0, ErrValue}, {"INT (1..5)", 6, ErrValue}, {"INT (1..5)", -3, ErrValue}, {"INT (1..5)", "x", ErrValue},
		{"INT (-5..-2)", -5, nil}, {"INT (-5..-2)", -2, nil}, {"INT (-5..-2)", -6, ErrValue}, {"INT (-5..-2)", -1, ErrValue}, {"INT (-5..-2)", 3, ErrValue},
		{"ULINT (0..18446744073709551615)", uint64(math.MaxUint64), nil}, {"LINT(-9223372036854775808..0)", int64(math.MinInt64), nil}, {"LINT(-9223372036854775808..0)", 1, ErrValue},
		{"INT (A..5)", 1, ErrUnsupportedType}, {"INT (1..5", 1, ErrUnsupportedType},
		{"T_Level", 5, nil}, {"T_Level", 6, ErrValue},
		{"ARRAY [0..1] OF INT (1..5)", []int{1, 5}, nil}, {"ARRAY [0..1] OF INT (1..5)", []int{1, 6}, ErrValue},
		{"S", map[string]any{"n": 5}, nil}, {"S", map[string]any{"n": 0}, ErrValue},
	} {
		if b, err := types.Encode(c.typ, c.v); !errors.Is(err, c.err) || err == nil != (c.err == nil) {
			t.Errorf("%v as %s: %x, %v", c.v, c.typ, b, err)
		}
	}
	// What the device has is read as it is.
	if v, err := types.Decode("INT (1..5)", []byte{99, 0}); err != nil || v != int64(99) {
		t.Errorf("%v, %v", v, err)
	}
	// A method can have one, although 0 is not in it.
	c, err := types.MethodCodec(Method{Name: "M", Parameters: []Parameter{{Name: "p", Type: "INT (1..5)", Size: 2, DataType: 2, Flags: ParameterFlagIn}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.EncodeInputs(map[string]any{"p": 6}); !errors.Is(err, ErrValue) {
		t.Error(err)
	}
	if _, err := c.EncodeInputs(map[string]any{"p": 5}); err != nil {
		t.Error(err)
	}
}

// The bounds are in the name, so they hold without an entry for it too.
func TestSubrangeWithoutEntry(t *testing.T) {
	const typ = "INT (1..5)"
	types := table(t, structure("S", 2, item("n", typ, 2, 0, 2)), DataType{Name: "T", Type: typ, DataType: 2, Size: 2},
		DataType{Name: "A", Type: typ, DataType: 2, Size: 4, Dimensions: []Dimension{{0, 2}}})
	for name, value := range map[string]func(n int) any{
		"S": func(n int) any { return map[string]any{"n": n} },
		"T": func(n int) any { return n },
		"A": func(n int) any { return []int{1, n} },
	} {
		if _, err := types.Encode(name, value(5)); err != nil {
			t.Error(name, err)
		}
		if b, err := types.Encode(name, value(6)); !errors.Is(err, ErrValue) {
			t.Errorf("%s: %x, %v", name, b, err)
		}
	}
}
