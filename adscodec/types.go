// SPDX-License-Identifier: MIT

package adscodec

import (
	"bytes"
	"errors"
	"fmt"
	"reflect"
	"strings"
)

// ErrTypeLimit reports types that nest too deeply, or a value with too many
// parts; see [TypeLimits].
var ErrTypeLimit = errors.New("adscodec: type limit reached")

// TypeLimits bounds the work that a type table can cause. A zero field means
// the default.
type TypeLimits struct {
	Depth int // of types in types: structures, arrays and their dimensions, aliases; 64
	// Values bounds the parts of one value: structures, each dimension of an
	// array, elementary values, bits, and members without bytes; 1,000,000.
	Values int
	// Bytes bounds the size of a value to encode, and the bytes that one is
	// decoded from. Bytes that several members of a union share count for each
	// of them; 16 MiB.
	Bytes int
}

// Types is a type table, ready to convert values. It does not change, and any
// number of goroutines may use it. A nil *Types knows the elementary types and
// strings only.
type Types struct {
	limits TypeLimits
	list   []DataType
	exact  map[string]int
	folded map[string]int // upper case, the first of each
	align  []int          // of each entry, in bytes
	alias  []bool         // of each entry: it stands for another type

	names map[string]resolved // every type name in the table
	enums map[int]enumIndex   // by entry

	missing         map[int]string // a type that an entry extends and nothing describes
	bases           map[int]int    // the entry that another one extends or stands for
	inherited       []uint32       // flags, by entry; see flags
	encodings       []encoding     // by entry
	memberEncodings [][]encoding   // by entry and member
}

// NewTypes makes a type table. Names are not case-sensitive, but one that is
// written the same way comes first.
//
// A structure or a function block that extends another type has the members of both,
// also when the device lists only its own.
//
// A type that contains itself is [ErrMalformed]; one that points to itself is
// fine. A type that no entry describes is no error: it matters only for the
// values that have it.
func NewTypes(types []DataType, limits TypeLimits) (*Types, error) {
	if limits.Depth < 0 || limits.Values < 0 || limits.Bytes < 0 {
		return nil, fmt.Errorf("%w: %+v", ErrTypeLimit, limits)
	}
	if limits.Depth == 0 {
		limits.Depth = 64
	}
	if limits.Values == 0 {
		limits.Values = 1_000_000
	}
	if limits.Bytes == 0 {
		limits.Bytes = defaultBytes
	}
	t := &Types{limits: limits, list: append([]DataType(nil), types...), exact: map[string]int{}, folded: map[string]int{}, align: make([]int, len(types)), missing: map[int]string{}, bases: map[int]int{}, inherited: make([]uint32, len(types))}
	for i := len(types) - 1; i >= 0; i-- {
		t.exact[types[i].Name] = i
		t.folded[strings.ToUpper(types[i].Name)] = i
	}
	if err := t.inherit(); err != nil {
		return nil, err
	}
	t.index()
	w := walk{t, make([]int, len(types))}
	for i := range t.list {
		if _, err := w.entry(i, 1); err != nil {
			return nil, err
		}
	}
	return t, nil
}

// List returns the entries in the order of the device. Do not change what they
// hold.
func (t *Types) List() []DataType {
	if t == nil {
		return nil
	}
	return append([]DataType(nil), t.list...)
}

// Lookup returns the entry of a type. Do not change what it holds.
func (t *Types) Lookup(name string) (DataType, bool) {
	i, ok := t.find(name)
	if !ok {
		return DataType{}, false
	}
	return t.list[i], true
}

func (t *Types) find(name string) (int, bool) {
	if t == nil {
		return 0, false
	}
	i, ok := t.exact[name]
	if !ok {
		i, ok = t.folded[strings.ToUpper(name)]
	}
	return i, ok
}

// SizeOf returns the size of a type in bytes.
func (t *Types) SizeOf(typ string) (int, error) {
	r := t.resolve(typ)
	if r.elementary {
		return r.value.size, nil
	}
	i := r.entry
	if i < 0 {
		return 0, fmt.Errorf("%w: %q", ErrUnsupportedType, typ)
	}
	if t.list[i].Size > maxSize {
		return 0, fmt.Errorf("%w: %s has %d bytes", ErrTypeLimit, typ, t.list[i].Size)
	}
	return int(t.list[i].Size), nil
}

const (
	maxSize      = 1 << 30 // fits an int on every platform
	defaultBytes = 16 << 20
)

// walk finds types that contain themselves, and the alignment of each type.
type walk struct {
	*Types
	depth []int // 0: not seen, -1: in progress
}

func (w walk) entry(i, level int) (int, error) {
	e := &w.list[i]
	switch {
	case w.depth[i] < 0:
		return 0, malformed("type %q contains itself", e.Name)
	case w.depth[i] > 0:
		return w.depth[i], nil
	case level > w.limits.Depth:
		return 0, fmt.Errorf("%w: %q nests more than %d levels", ErrTypeLimit, e.Name, w.limits.Depth)
	}
	w.depth[i] = -1
	deepest, align := 0, 1
	add := func(name string, id, size uint32) error {
		d, a, err := w.named(name, id, size, level+1)
		deepest, align = max(deepest, d), max(align, a)
		return err
	}
	under, ok := w.under(i)
	switch {
	case len(e.Dimensions) > 0:
		if err := add(e.Type, e.DataType, 0); err != nil {
			return 0, err
		}
	case len(e.Members) > 0:
		for _, m := range e.Members {
			if !m.inline() || m.Flags&TypeFlagBitValues != 0 {
				continue
			}
			size := m.Size
			if len(m.Dimensions) > 0 {
				size = 0
			}
			d, a, err := w.named(m.Type, m.DataType, size, level+1)
			if err != nil {
				return 0, err
			}
			// The type is that of an element: its depth comes on top of the
			// dimensions. Otherwise it describes the array, dimensions included.
			if w.arrayMember(&m) {
				d += len(m.Dimensions)
			}
			deepest, align = max(deepest, d), max(align, a)
		}
	case ok:
		if err := add(under, e.DataType, e.Size); err != nil {
			return 0, err
		}
	default:
		align = alignment(e.DataType, e.Size)
	}
	depth := 1 + deepest + len(e.Dimensions)
	if depth > w.limits.Depth {
		return 0, fmt.Errorf("%w: %q nests more than %d levels", ErrTypeLimit, e.Name, w.limits.Depth)
	}
	w.depth[i], w.align[i] = depth, align
	return depth, nil
}

func (w walk) named(name string, id, size uint32, level int) (depth, align int, err error) {
	if i, ok := w.composed(name); ok {
		if depth, err = w.entry(i, level); err != nil {
			return 0, 0, err
		}
	}
	return depth, w.alignOf(name, id, size), nil
}

// composed returns the entry of a type that is not elementary and no address.
func (t *Types) composed(name string) (int, bool) {
	r := t.resolve(name)
	return r.entry, !r.elementary && !r.pointer && r.entry >= 0
}

func (t *Types) alignOf(name string, id, size uint32) int {
	if i, ok := t.composed(name); ok {
		return t.align[i]
	}
	if r := t.resolve(name); r.elementary {
		v := r.value
		switch v.kind {
		case kindString:
			return 1
		case kindWString:
			return 2
		}
		return v.size
	}
	return alignment(id, size)
}

// alignment is that of a type known by its size only.
func alignment(id, size uint32) int {
	switch {
	case id == 30:
		return 1
	case id == 31:
		return 2
	case size == 1 || size == 2 || size == 4:
		return int(size)
	case size == 0:
		return 1
	}
	return 8
}

// Composed returns the structure or the array that item is made of. It follows
// aliases as Decode does. item is a member, or DataType{Type: name} for a type
// by its name. It returns false for anything that has no parts, and for an
// address.
func (t *Types) Composed(item DataType) (DataType, bool) {
	if t.arrayMember(&item) {
		return item, true
	}
	name := item.Type
	for range t.depthLimit() {
		i, ok := t.composed(name)
		if !ok {
			break
		}
		e := t.list[i]
		if len(e.Dimensions)+len(e.Members) > 0 {
			return e, true
		}
		if name, ok = t.under(i); !ok {
			break
		}
	}
	return DataType{}, false
}

// conversion is one call of Decode or Encode.
type conversion struct {
	*Types
	left  int // parts it may still convert
	bytes int // bytes it may still decode
	// anyNumber takes numbers outside a subrange: to try a type with zeros.
	anyNumber bool
}

func (t *Types) conversion() *conversion {
	if t == nil {
		return &conversion{left: 1, bytes: defaultBytes}
	}
	return &conversion{Types: t, left: t.limits.Values, bytes: t.limits.Bytes}
}

func (c *conversion) count() error {
	if c.left--; c.left < 0 {
		return fmt.Errorf("%w: a value of more than %d parts", ErrTypeLimit, c.limits.Values)
	}
	return nil
}

// countMembers checks that there is room for the members of a structure before
// anything is allocated for them. Each is counted when it is converted.
func (c *conversion) countMembers(e *DataType) error {
	if len(e.Members) > c.left {
		c.left = 0
		return c.count()
	}
	return nil
}

// countBytes counts what one elementary value or string is decoded from.
func (c *conversion) countBytes(n int) error {
	if n > c.bytes {
		return fmt.Errorf("%w: a value of too many bytes", ErrTypeLimit)
	}
	c.bytes -= n
	return nil
}

func unsupported(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrUnsupportedType, fmt.Sprintf(format, args...))
}

// Decode converts the bytes of a type to a Go value:
//
//   - an elementary type or a string: as [DecodeValue] does. But a STRING whose
//     declaration has the attribute TcEncoding with the value UTF-8 is read as
//     that: a member, a parameter, and the elements of an array that is one.
//     [Types.DecodeSymbol] is for a symbol
//   - a structure, a union or a function block: map[string]any by the name of
//     the member, without members that have no bytes in it
//   - an array: []any, and one []any in the other for each further dimension
//   - an enumeration: its number; [Types.EnumName] has the name
//   - an alias or a subrange: what it stands for
//   - a pointer or a reference: its address, as uint64
//   - a date or a time: the number the device keeps, as uint64
//   - anything the table does not describe: a copy of its bytes, as []byte
//
// It fails with [ErrMalformed] for a STRING that should be UTF-8 and is not, and
// with [ErrUnsupportedType] for one that is not ASCII when its attributes cannot be
// read or name another encoding, or when only the entry of its type has TcEncoding:
// other clients do not read that one. A structure is also unsupported when it extends a
// type that the table does not describe.
func (t *Types) Decode(typ string, b []byte) (any, error) {
	return t.decode(typ, encodingLatin1, b)
}

// DecodeSymbol converts the bytes of a symbol, as [Types.Decode] does for its type.
// It also reads the attribute TcEncoding of the symbol.
func (t *Types) DecodeSymbol(s Symbol, b []byte) (any, error) {
	return t.decode(s.Type, s.encoding(), b)
}

func (s *Symbol) encoding() encoding {
	return encodingOf(s.Attributes, s.Flags&SymbolFlagAttributes != 0)
}

func (t *Types) decode(typ string, enc encoding, b []byte) (any, error) {
	if r := t.resolve(typ); r.entry < 0 && !r.elementary {
		return nil, unsupported("%q", typ)
	}
	return t.conversion().decode(typ, 0, enc, b)
}

// decode converts a value. enc is what the declarations around it say about a
// STRING. It holds for the elements of an array and for what an alias stands for,
// and not for the members of a structure: each has a declaration of its own.
func (c *conversion) decode(typ string, id uint32, enc encoding, b []byte) (any, error) {
	if err := c.count(); err != nil {
		return nil, err
	}
	r := c.resolve(typ)
	if r.entry >= 0 {
		enc = enc.of(c.encodings[r.entry])
	}
	switch {
	case r.pointer:
		return c.decodeUnknown(platformNone, 0, enc, b, true)
	case r.elementary:
		if err := c.countBytes(len(b)); err != nil {
			return nil, err
		}
		return r.value.decodeAs(enc, typ, b)
	case r.entry < 0:
		return c.decodeUnknown(r.platform, id, enc, b, false)
	}
	e := &c.list[r.entry]
	if uint64(e.Size) != uint64(len(b)) {
		return nil, malformed("%s of %d bytes, want %d", typ, len(b), e.Size)
	}
	under, ok := c.under(r.entry)
	switch {
	case len(e.Dimensions) > 0:
		return c.decodeArray(e.Type, e.DataType, enc, e.Dimensions, b)
	case len(e.Members) > 0:
		return c.decodeStruct(r.entry, b)
	case ok:
		return c.decode(under, e.DataType, enc, b)
	}
	return c.decodeUnknown(c.resolve(e.Name).platform, e.DataType, enc, b, false)
}

// native returns the elementary type of a type that the table does not break
// down further, from what its name says or its ADS data type ID.
func native(p platform, id uint32, size int) (string, bool) {
	switch p {
	case platformUnsigned:
		if size == 4 {
			return "UDINT", true
		}
		return "ULINT", size == 8
	case platformSigned:
		if size == 4 {
			return "DINT", true
		}
		return "LINT", size == 8
	}
	name, ok := numbers[id]
	switch {
	case ok:
		return name, elementary[name].size == size
	case id == 30 && size > 0:
		return fmt.Sprintf("STRING(%d)", size-1), true
	case id == 31 && size > 0 && size%2 == 0:
		return fmt.Sprintf("WSTRING(%d)", size/2-1), true
	}
	return "", false
}

func (c *conversion) decodeUnknown(p platform, id uint32, enc encoding, b []byte, pointer bool) (any, error) {
	if err := c.countBytes(len(b)); err != nil {
		return nil, err
	}
	if pointer {
		id = map[int]uint32{4: 19, 8: 21}[len(b)]
	}
	if name, ok := native(p, id, len(b)); ok {
		if v, err := lookup(name); err == nil {
			return v.decodeAs(enc, name, b)
		}
	}
	if len(b) == 0 {
		return map[string]any{}, nil // a structure without members
	}
	return bytes.Clone(b), nil
}

// elements returns the number of elements of an array, and the size of one.
func elements(dimensions []Dimension, size int) (n, each int, err error) {
	total := uint64(1)
	for _, d := range dimensions {
		if total *= uint64(d.Length); total > uint64(size) {
			return 0, 0, malformed("array of more elements than its %d bytes", size)
		}
	}
	n = int(total)
	if n == 0 && size == 0 {
		return 0, 0, nil
	}
	if n == 0 || size%n != 0 {
		return 0, 0, malformed("array of %d elements in %d bytes", n, size)
	}
	return n, size / n, nil
}

// decodeArray decodes an array that the caller has counted. It counts the
// arrays in it, one for each index of the dimensions before the last.
func (c *conversion) decodeArray(typ string, id uint32, enc encoding, dimensions []Dimension, b []byte) (any, error) {
	n, each, err := elements(dimensions, len(b))
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return []any{}, nil
	}
	var level func(dimensions []Dimension) ([]any, error)
	level = func(dimensions []Dimension) ([]any, error) {
		// There are at most as many as bytes, and as parts that may follow.
		out := make([]any, 0, min(uint64(dimensions[0].Length), uint64(max(c.left, 0))))
		for i := range dimensions[0].Length {
			var v any
			var err error
			if len(dimensions) > 1 {
				if err = c.count(); err == nil {
					v, err = level(dimensions[1:])
				}
			} else {
				v, err = c.decode(typ, id, enc, b[:each])
				b = b[each:]
			}
			if err != nil {
				return nil, fmt.Errorf("[%d]: %w", int64(dimensions[0].Lower)+int64(i), err)
			}
			out = append(out, v)
		}
		return out, nil
	}
	return level(dimensions)
}

// arrayMember tells whether a member is an array whose type names only the
// elements.
func (t *Types) arrayMember(m *DataType) bool {
	if len(m.Dimensions) == 0 {
		return false
	}
	i, ok := t.composed(m.Type)
	return !ok || len(t.list[i].Dimensions) == 0 || t.list[i].Size != m.Size
}

func member(e, m *DataType, b []byte) ([]byte, error) {
	if uint64(m.Offset)+uint64(m.Size) > uint64(len(b)) {
		return nil, malformed("%s.%s ends after the %d bytes of its type", e.Name, m.Name, len(b))
	}
	return b[m.Offset:][:m.Size:m.Size], nil
}

// bit returns the place of a member that is a bit.
func bit(e, m *DataType, b []byte) (at uint32, mask byte, err error) {
	if m.Size != 1 {
		return 0, 0, unsupported("%s.%s has %d bits", e.Name, m.Name, m.Size)
	}
	if at = m.Offset / 8; uint64(at) >= uint64(len(b)) {
		return 0, 0, malformed("%s.%s is after the %d bytes of its type", e.Name, m.Name, len(b))
	}
	return at, 1 << (m.Offset % 8), nil
}

func (c *conversion) decodeStruct(index int, b []byte) (any, error) {
	e := &c.list[index]
	if err := c.complete(index); err != nil {
		return nil, err
	}
	if err := c.countMembers(e); err != nil {
		return nil, err
	}
	out := make(map[string]any, len(e.Members))
	for i := range e.Members {
		m := &e.Members[i]
		// decode counts the others.
		if !m.inline() || m.Flags&TypeFlagBitValues != 0 || c.arrayMember(m) {
			if err := c.count(); err != nil {
				return nil, err
			}
		}
		if !m.inline() {
			continue
		}
		if _, ok := out[m.Name]; ok {
			return nil, malformed("%s has two members %q", e.Name, m.Name)
		}
		if m.Flags&TypeFlagBitValues != 0 {
			at, mask, err := bit(e, m, b)
			if err != nil {
				return nil, err
			}
			out[m.Name] = b[at]&mask != 0
			continue
		}
		data, err := member(e, m, b)
		if err != nil {
			return nil, err
		}
		var v any
		if c.arrayMember(m) {
			v, err = c.decodeArray(m.Type, m.DataType, c.memberEncodings[index][i], m.Dimensions, data)
		} else {
			v, err = c.decode(m.Type, m.DataType, c.memberEncodings[index][i], data)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", m.Name, err)
		}
		out[m.Name] = v
	}
	return out, nil
}

// Encode converts a Go value to the bytes of a type. It takes what Decode
// returns, and also a slice or an array of any type for an array, and a name
// for an enumeration: the first that is written the same way, or else the first
// that differs only in upper and lower case.
//
// A structure needs every member, and an array every element: [ErrValue]
// otherwise. Bytes between members that the alignment explains are zero.
//
// It refuses a number outside the bounds of a subrange, such as 6 for INT (1..5),
// with [ErrValue]. A STRING is encoded as Decode reads it.
//
// It refuses with [ErrUnsupportedType] what it cannot write safely, on its own
// or inside another type: pointers, PVOID, references and what a flag says to be
// an address, unions, function blocks and other types with methods, types the
// table does not describe, and structures with bytes that belong to no member.
// Zeros there could stop a PLC. Write the members one by one.
func (t *Types) Encode(typ string, v any) ([]byte, error) { return t.encode(typ, encodingLatin1, v) }

func (t *Types) encode(typ string, enc encoding, v any) ([]byte, error) {
	size, err := t.SizeOf(typ)
	if err != nil {
		return nil, err
	}
	c := t.conversion()
	if size > c.bytes {
		return nil, fmt.Errorf("%w: %s has %d bytes, the limit is %d", ErrTypeLimit, typ, size, c.bytes)
	}
	if _, err := t.signature(false).value(typ, 0, uint64(size), 0); err != nil {
		return nil, err
	}
	out := make([]byte, size)
	if err := c.encode(typ, 0, enc, v, out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *conversion) encode(typ string, id uint32, enc encoding, v any, out []byte) error {
	if err := c.count(); err != nil {
		return err
	}
	r := c.resolve(typ)
	if r.entry >= 0 {
		enc = enc.of(c.encodings[r.entry])
	}
	bounds := func(v any) error {
		if !r.ranged || c.anyNumber {
			return nil
		}
		return r.bounds.holds(typ, v)
	}
	switch {
	case r.pointer:
		return unsupported("%s is an address", typ)
	case r.elementary:
		return encodeInto(r.value, typ, enc, v, out)
	case r.entry < 0:
		if err := bounds(v); err != nil {
			return err
		}
		return encodeUnknown(typ, r.platform, id, enc, v, out)
	}
	i, e := r.entry, &c.list[r.entry]
	if uint64(e.Size) != uint64(len(out)) {
		return malformed("%s of %d bytes, want %d", typ, len(out), e.Size)
	}
	if e.Flags&TypeFlagMethods != 0 {
		return unsupported("%s is a function block: it has methods", e.Name)
	}
	if name, ok := v.(string); ok && len(e.Enum) > 0 {
		if v, ok = c.enumValue(i, name); !ok {
			return fmt.Errorf("%w: %s has no name %q", ErrValue, e.Name, name)
		}
	}
	if err := bounds(v); err != nil {
		return err
	}
	under, ok := c.under(r.entry)
	switch {
	case len(e.Dimensions) > 0:
		return c.encodeArray(e.Type, e.DataType, enc, e.Dimensions, v, out)
	case len(e.Members) > 0:
		return c.encodeStruct(i, v, out)
	case ok:
		return c.encode(under, e.DataType, enc, v, out)
	}
	return encodeUnknown(e.Name, c.resolve(e.Name).platform, e.DataType, enc, v, out)
}

func encodeInto(t valueType, typ string, enc encoding, v any, out []byte) error {
	// The name can stand for far more bytes than there are: check it first.
	if t.size != len(out) {
		return malformed("%s of %d bytes, want %d", typ, len(out), t.size)
	}
	b, err := t.encodeAs(enc, typ, v)
	if err != nil {
		return err
	}
	copy(out, b)
	return nil
}

func encodeUnknown(typ string, p platform, id uint32, enc encoding, v any, out []byte) error {
	if m, ok := v.(map[string]any); ok && len(m)+len(out) == 0 {
		return nil // a structure without members
	}
	name, ok := native(p, id, len(out))
	if !ok {
		return unsupported("nothing describes the %d bytes of %q", len(out), typ)
	}
	t, err := lookup(name)
	if err != nil {
		return err
	}
	return encodeInto(t, name, enc, v, out)
}

// encodeArray counts as decodeArray does.
func (c *conversion) encodeArray(typ string, id uint32, enc encoding, dimensions []Dimension, v any, out []byte) error {
	n, each, err := elements(dimensions, len(out))
	if err != nil {
		return err
	}
	var level func(dimensions []Dimension, v reflect.Value) error
	level = func(dimensions []Dimension, v reflect.Value) error {
		if v.Kind() == reflect.Interface {
			v = v.Elem()
		}
		if k := v.Kind(); k != reflect.Slice && k != reflect.Array {
			return fmt.Errorf("%w: want a slice for an array", ErrValue)
		}
		if uint64(v.Len()) != uint64(dimensions[0].Length) {
			return fmt.Errorf("%w: %d elements, want %d", ErrValue, v.Len(), dimensions[0].Length)
		}
		if n == 0 {
			return nil
		}
		for i := range v.Len() {
			var err error
			if e := v.Index(i); len(dimensions) > 1 {
				if err = c.count(); err == nil {
					err = level(dimensions[1:], e)
				}
			} else {
				err = c.encode(typ, id, enc, e.Interface(), out[:each])
				out = out[each:]
			}
			if err != nil {
				return fmt.Errorf("[%d]: %w", int64(dimensions[0].Lower)+int64(i), err)
			}
		}
		return nil
	}
	return level(dimensions, reflect.ValueOf(v))
}

func (c *conversion) encodeStruct(index int, v any, out []byte) error {
	e := &c.list[index]
	fields, ok := v.(map[string]any)
	if !ok {
		return fmt.Errorf("%w: %T for the structure %s, want map[string]any", ErrValue, v, e.Name)
	}
	if err := c.countMembers(e); err != nil {
		return err
	}
	if err := c.covered(index, len(out)); err != nil {
		return err
	}
	for i := range e.Members {
		m := &e.Members[i]
		f, ok := fields[m.Name]
		if !ok {
			return fmt.Errorf("%w: %s needs a value for %q", ErrValue, e.Name, m.Name)
		}
		if m.Flags&TypeFlagBitValues != 0 || c.arrayMember(m) {
			if err := c.count(); err != nil {
				return err
			}
		}
		if m.Flags&TypeFlagBitValues != 0 {
			at, mask, _ := bit(e, m, out) // covered has checked it
			on, ok := f.(bool)
			if !ok {
				return fmt.Errorf("%s: %w: %T for a bit, want bool", m.Name, ErrValue, f)
			}
			if on {
				out[at] |= mask
			}
			continue
		}
		data, err := member(e, m, out)
		if err != nil {
			return err
		}
		if c.arrayMember(m) {
			err = c.encodeArray(m.Type, m.DataType, c.memberEncodings[index][i], m.Dimensions, f, data)
		} else {
			err = c.encode(m.Type, m.DataType, c.memberEncodings[index][i], f, data)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", m.Name, err)
		}
	}
	if len(fields) != len(e.Members) { // every member was in it
		return fmt.Errorf("%w: %s has %d members, the value has %d", ErrValue, e.Name, len(e.Members), len(fields))
	}
	return nil
}

// covered checks that every byte of a structure belongs to exactly one member,
// or is there to align the next one. A function block starts with an address
// that is no member.
func (c *conversion) covered(index, size int) error {
	e := &c.list[index]
	end := uint64(0) // of what the members cover so far, in bits
	names := map[string]bool{}
	// The padding at the end of a base stays in front of what an heir adds.
	ends := map[uint64]int{}
	for i, ok := c.bases[index]; ok; i, ok = c.bases[i] {
		at := 8 * uint64(c.list[i].Size)
		ends[at] = max(ends[at], c.align[i])
	}
	gap := func(to uint64, align int, name string) error {
		align = max(align, ends[to])
		if to < end {
			return unsupported("%s is a union: %s has bytes of another member", e.Name, name)
		}
		if free := to/8 - (end+7)/8; to/8 > (end+7)/8 && (end == 0 || free >= uint64(align)) {
			return unsupported("%s has %d bytes in front of %s that are no member", e.Name, free, name)
		}
		return nil
	}
	for i := range e.Members {
		m := &e.Members[i]
		if !m.inline() {
			return unsupported("%s is a function block: %s is not in its bytes", e.Name, m.Name)
		}
		if names[m.Name] {
			return malformed("%s has two members %q", e.Name, m.Name)
		}
		names[m.Name] = true
		from, bits, align := 8*uint64(m.Offset), 8*uint64(m.Size), 0
		if m.Flags&TypeFlagBitValues != 0 {
			if m.Size != 1 {
				return unsupported("%s.%s has %d bits", e.Name, m.Name, m.Size)
			}
			from, bits, align = uint64(m.Offset), 1, 1
		} else {
			element := m.Size
			if len(m.Dimensions) > 0 {
				element = 0
			}
			align = c.alignOf(m.Type, m.DataType, element)
		}
		if err := gap(from, align, m.Name); err != nil {
			return err
		}
		end = max(end, from+bits)
	}
	if end > 8*uint64(size) {
		return malformed("%s ends after its %d bytes", e.Name, size)
	}
	return gap(8*uint64(size), c.align[index], "its end")
}

// EnumName returns the name of a value of an enumeration, or of an alias of
// one. v is any integer. Of several names for a value, it returns the first in
// the table.
func (t *Types) EnumName(typ string, v any) (string, bool) {
	neg, abs, ok := toInteger(v)
	for range 1 + t.depthLimit() {
		i, found := t.composed(typ)
		if !ok || !found {
			return "", false
		}
		e := &t.list[i]
		if name, ok := t.enumName(i, neg, abs); ok {
			return name, true
		}
		if typ, found = t.under(i); !found || len(e.Dimensions) > 0 || len(e.Members) > 0 {
			return "", false
		}
	}
	return "", false
}

func (t *Types) depthLimit() int {
	if t == nil {
		return 0
	}
	return t.limits.Depth
}
