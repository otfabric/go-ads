// SPDX-License-Identifier: MIT

package adscodec

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf16"
)

// Errors of the value codec.
var (
	// ErrUnsupportedType reports a type this package cannot convert: every
	// type but the elementary ones and strings.
	ErrUnsupportedType = errors.New("adscodec: unsupported type")
	// ErrValue reports a Go value that does not fit the type.
	ErrValue = errors.New("adscodec: value does not fit the type")
)

type kind int

const (
	kindBool kind = iota
	kindInt
	kindUint
	kindFloat
	kindString
	kindWString
)

type valueType struct {
	kind kind
	size int    // in bytes, with the terminator of a string
	id   uint32 // ADS data type ID
}

var elementary = map[string]valueType{
	"BOOL": {kindBool, 1, 33},
	"SINT": {kindInt, 1, 16}, "INT": {kindInt, 2, 2}, "DINT": {kindInt, 4, 3}, "LINT": {kindInt, 8, 20},
	"BYTE": {kindUint, 1, 17}, "USINT": {kindUint, 1, 17},
	"WORD": {kindUint, 2, 18}, "UINT": {kindUint, 2, 18},
	"DWORD": {kindUint, 4, 19}, "UDINT": {kindUint, 4, 19},
	"LWORD": {kindUint, 8, 21}, "ULINT": {kindUint, 8, 21},
	"REAL": {kindFloat, 4, 4}, "LREAL": {kindFloat, 8, 5},
}

const maxStringLen = 1 << 20

func lookup(name string) (valueType, error) {
	name = strings.ToUpper(strings.TrimSpace(name))
	if t, ok := elementary[name]; ok {
		return t, nil
	}
	base, arg, sized := strings.Cut(name, "(")
	n := 80 // the default of TwinCAT
	if sized {
		digits, ok := strings.CutSuffix(arg, ")")
		v, err := strconv.ParseUint(digits, 10, 32)
		if !ok || err != nil || v > maxStringLen {
			return valueType{}, fmt.Errorf("%w: %q", ErrUnsupportedType, name)
		}
		n = int(v)
	}
	switch base {
	case "STRING":
		return valueType{kindString, n + 1, 30}, nil
	case "WSTRING":
		return valueType{kindWString, 2 * (n + 1), 31}, nil
	}
	return valueType{}, fmt.Errorf("%w: %q", ErrUnsupportedType, name)
}

// SizeOf returns the size of a type in bytes.
func SizeOf(typ string) (int, error) {
	t, err := lookup(typ)
	return t.size, err
}

// DataTypeID returns the ADS data type ID of a type, for [Symbol].
func DataTypeID(typ string) (uint32, error) {
	t, err := lookup(typ)
	return t.id, err
}

// DecodeValue converts the bytes of an elementary type or a string to a Go
// value: bool, int64, uint64, float64 or string. A REAL is a float64 with the
// same value. STRING is read as Latin-1; a PLC may use it for other encodings.
func DecodeValue(typ string, b []byte) (any, error) {
	t, err := lookup(typ)
	if err != nil {
		return nil, err
	}
	return t.decode(typ, b)
}

func (t valueType) decode(typ string, b []byte) (any, error) {
	if len(b) != t.size {
		return nil, malformed("%s of %d bytes, want %d", typ, len(b), t.size)
	}
	switch t.kind {
	case kindBool:
		return b[0] != 0, nil
	case kindString:
		s, _, _ := bytes.Cut(b, []byte{0})
		return fromLatin1(s), nil
	case kindWString:
		units := make([]uint16, 0, len(b)/2)
		for ; len(b) > 0 && le.Uint16(b) != 0; b = b[2:] {
			units = append(units, le.Uint16(b))
		}
		return string(utf16.Decode(units)), nil
	}
	var raw [8]byte
	copy(raw[:], b)
	u := le.Uint64(raw[:])
	switch {
	case t.kind == kindUint:
		return u, nil
	case t.kind == kindInt:
		shift := 64 - 8*t.size
		return int64(u<<shift) >> shift, nil
	case t.size == 4:
		return float64(math.Float32frombits(uint32(u))), nil
	}
	return math.Float64frombits(u), nil
}

// EncodeValue converts a Go value to the bytes of an elementary type or a
// string. It takes bool, string, every integer type, float32 and float64, and
// returns [ErrValue] for a value the type cannot hold: one out of range, a
// fraction for an integer, or a string that is too long.
func EncodeValue(typ string, v any) ([]byte, error) {
	t, err := lookup(typ)
	if err != nil {
		return nil, err
	}
	return t.encode(typ, v)
}

func (t valueType) encode(typ string, v any) ([]byte, error) {
	// Only made when it is needed: v and typ can be long.
	bad := func() error { return fmt.Errorf("%w: %v (%T) as %s", ErrValue, v, v, typ) }
	out := make([]byte, 8)
	switch t.kind {
	case kindBool:
		on, ok := v.(bool)
		if !ok {
			return nil, bad()
		}
		if on {
			out[0] = 1
		}
	case kindString, kindWString:
		return encodeString(t, v, bad)
	case kindFloat:
		f, ok := toFloat(v)
		if !ok {
			return nil, bad()
		}
		if t.size == 4 {
			if !math.IsInf(f, 0) && math.IsInf(float64(float32(f)), 0) {
				return nil, bad()
			}
			le.PutUint32(out, math.Float32bits(float32(f)))
		} else {
			le.PutUint64(out, math.Float64bits(f))
		}
	default:
		bits := 8 * t.size
		neg, abs, ok := toInteger(v)
		switch {
		case !ok, t.kind == kindUint && (neg || bits < 64 && abs >= 1<<bits),
			t.kind == kindInt && !neg && abs >= 1<<(bits-1), t.kind == kindInt && neg && abs > 1<<(bits-1):
			return nil, bad()
		}
		if neg {
			abs = -abs
		}
		le.PutUint64(out, abs)
	}
	return out[:t.size:t.size], nil
}

func encodeString(t valueType, v any, bad func() error) ([]byte, error) {
	s, ok := v.(string)
	if !ok || strings.ContainsRune(s, 0) {
		return nil, bad()
	}
	var enc []byte
	if t.kind == kindWString {
		for _, u := range utf16.Encode([]rune(s)) {
			enc = le.AppendUint16(enc, u)
		}
	} else if e, err := latin1(s); err == nil {
		enc = e
	} else {
		return nil, bad()
	}
	if len(enc) >= t.size {
		return nil, bad()
	}
	return append(enc, make([]byte, t.size-len(enc))...), nil
}

// toInteger returns the sign and the absolute value of an integer.
func toInteger(v any) (neg bool, abs uint64, ok bool) {
	signed := func(i int64) (bool, uint64, bool) {
		if i < 0 {
			return true, -uint64(i), true
		}
		return false, uint64(i), true
	}
	switch v := v.(type) {
	case int:
		return signed(int64(v))
	case int8:
		return signed(int64(v))
	case int16:
		return signed(int64(v))
	case int32:
		return signed(int64(v))
	case int64:
		return signed(v)
	case uint:
		return false, uint64(v), true
	case uint8:
		return false, uint64(v), true
	case uint16:
		return false, uint64(v), true
	case uint32:
		return false, uint64(v), true
	case uint64:
		return false, v, true
	}
	return false, 0, false
}

func toFloat(v any) (float64, bool) {
	switch v := v.(type) {
	case float32:
		return float64(v), true
	case float64:
		return v, true
	}
	neg, abs, ok := toInteger(v)
	if neg {
		return -float64(abs), ok
	}
	return float64(abs), ok
}

func latin1(s string) ([]byte, error) {
	out := make([]byte, 0, len(s))
	for _, r := range s {
		if r > 0xFF {
			return nil, fmt.Errorf("%w: %q is not Latin-1", ErrValue, s)
		}
		out = append(out, byte(r))
	}
	return out, nil
}

func fromLatin1(b []byte) string {
	size := len(b)
	for _, c := range b {
		size += int(c >> 7) // two bytes in UTF-8
	}
	var out strings.Builder
	out.Grow(size)
	for _, c := range b {
		out.WriteRune(rune(c))
	}
	return out.String()
}
