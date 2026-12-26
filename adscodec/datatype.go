// SPDX-License-Identifier: MIT

package adscodec

import (
	"fmt"
	"math"
	"strings"
)

// Flags of a [DataType]; a device may set others.
const (
	TypeFlagDataType   uint32 = 1 << 0  // an entry of the table
	TypeFlagDataItem   uint32 = 1 << 1  // a member
	TypeFlagBitValues  uint32 = 1 << 5  // offset and size of a member count bits
	TypeFlagProperty   uint32 = 1 << 6  // a property: it has no bytes in the structure
	TypeFlagGUID       uint32 = 1 << 7  // the entry has a GUID
	TypeFlagCopyMask   uint32 = 1 << 9  // the entry has a copy mask
	TypeFlagMethods    uint32 = 1 << 11 // the entry has methods
	TypeFlagAttributes uint32 = 1 << 12 // the entry has attributes
	TypeFlagEnum       uint32 = 1 << 13 // the entry has the names of an enumeration
	TypeFlagStatic     uint32 = 1 << 17 // a static member: it has no bytes in the structure
)

// typeFlagsData are the flags that announce data behind the members. [DataType]
// keeps only the GUID, the methods, the attributes and the enumeration of it.
const typeFlagsData = TypeFlagGUID | TypeFlagCopyMask | TypeFlagMethods | TypeFlagAttributes | TypeFlagEnum |
	1<<18 | 1<<24 | 1<<28 | 1<<29 | 1<<31

// OffsetNone is the offset of a member that has no bytes in the structure.
const OffsetNone uint32 = math.MaxUint32

// DataType is an entry of the type table of a device, or a member of one.
type DataType struct {
	Name string // of the type, or of the member
	// Type is the type under it: that of a member, the elements of an array,
	// or what an alias, a subrange or an enumeration stands for. It is empty
	// for a structure, and on most devices for an elementary type.
	Type       string
	Comment    string
	Size       uint32 // in bytes; in bits for a member with TypeFlagBitValues
	Offset     uint32 // of a member, in the unit of Size
	DataType   uint32 // ADS data type ID; see [DataTypeID]
	Flags      uint32 // TypeFlag bits
	Dimensions []Dimension
	Members    []DataType
	GUID       GUID // zero when the device does not send one
	// Methods of a function block that can be called through ADS. It is nil when
	// a device sends them in a form that this package cannot read, although
	// TypeFlagMethods is set.
	Methods []Method
	// Attributes of the declaration. It is nil when a device sends them in a form
	// that this package cannot read, although TypeFlagAttributes is set.
	Attributes []Attribute
	// Enum has the names of an enumeration. It is nil when a device sends them
	// in a form that this package cannot read, although TypeFlagEnum is set.
	Enum []EnumValue
}

// GUID identifies a type, in the byte order of the protocol: the first three fields
// have their lowest byte first.
type GUID [16]byte

// String returns the usual form, such as 18071995-0000-0000-0000-000000000019.
func (g GUID) String() string {
	return fmt.Sprintf("%08X-%04X-%04X-%X-%X", le.Uint32(g[:]), le.Uint16(g[4:]), le.Uint16(g[6:]), g[8:10], g[10:])
}

// Dimension is one dimension of an array.
type Dimension struct {
	Lower  int32 // index of the first element
	Length uint32
}

// EnumValue is a name of an enumeration.
type EnumValue struct {
	Name  string
	Value any // int64 or uint64, as [DecodeValue] gives it
}

const (
	typeFixed = 42
	// maxTypeNesting bounds members in members of one entry. TwinCAT has one
	// level: a structure in a structure is an entry of its own.
	maxTypeNesting = 16
)

// numbers are the elementary types of the ADS data type IDs.
var numbers = map[uint32]string{
	2: "INT", 3: "DINT", 4: "REAL", 5: "LREAL", 16: "SINT", 17: "USINT", 18: "UINT", 19: "UDINT", 20: "LINT", 21: "ULINT", 33: "BOOL",
}

// enumType returns the elementary type of an enumeration.
func (t DataType) enumType() (string, bool) {
	name, ok := numbers[t.DataType]
	if !ok {
		return "", false
	}
	v := elementary[name]
	return name, (v.kind == kindInt || v.kind == kindUint) && uint64(v.size) == uint64(t.Size)
}

// Append appends the encoded entry to b. Of the data that flags can announce
// behind the members, it writes only the GUID, the methods, the attributes and the
// enumeration, and clears the flags of the rest, which do not matter for a value.
// It fails with [ErrUnsupportedType] for data that does matter and that
// a DataType does not keep, such as a copy mask, and for methods or attributes
// that could not be read: without the flag, the entry would look safe. It sets TypeFlagDataType,
// and TypeFlagDataItem in the members.
func (t DataType) Append(b []byte) ([]byte, error) { return t.append(b, 0, 0) }

func (t DataType) append(b []byte, index, nesting int) ([]byte, error) {
	if nesting > maxTypeNesting {
		return nil, malformed("members of %q nest more than %d levels", t.Name, maxTypeNesting)
	}
	if len(t.Dimensions) > math.MaxUint16 || len(t.Members) > math.MaxUint16 || len(t.Methods) > math.MaxUint16 || len(t.Enum) > math.MaxUint16 {
		return nil, malformed("type %q has more than 65535 dimensions, members, methods or names", t.Name)
	}
	if lost := t.Flags & typeFlagsLost; lost != 0 {
		return nil, fmt.Errorf("%s: %w", t.Name, unsupported("the data of the flags %#x is not known", lost))
	}
	if t.Flags&TypeFlagMethods != 0 && t.Methods == nil {
		return nil, fmt.Errorf("%s: %w", t.Name, unsupported("its methods could not be read"))
	}
	if t.Flags&TypeFlagAttributes != 0 && t.Attributes == nil {
		return nil, fmt.Errorf("%s: %w", t.Name, unsupported("its attributes could not be read"))
	}
	methods := t.Flags&TypeFlagMethods != 0 || len(t.Methods) > 0
	flags := t.Flags &^ typeFlagsData
	if t.GUID != (GUID{}) {
		flags |= TypeFlagGUID
	}
	if methods {
		flags |= TypeFlagMethods
	}
	if len(t.Attributes) > 0 {
		flags |= TypeFlagAttributes
	}
	if len(t.Enum) > 0 {
		flags |= TypeFlagEnum
	}
	if nesting == 0 {
		flags |= TypeFlagDataType
	} else {
		flags |= TypeFlagDataItem
	}
	start := len(b)
	for _, v := range []uint32{0, 1, uint32(index), 0, t.Size, t.Offset, t.DataType, flags} {
		b = le.AppendUint32(b, v)
	}
	var texts []byte
	for _, s := range []string{t.Name, t.Type, t.Comment} {
		enc, err := latin1(s)
		if err != nil {
			return nil, err
		}
		if len(enc) > math.MaxUint16 {
			return nil, malformed("type text of %d bytes, want 65535 or less", len(enc))
		}
		b = le.AppendUint16(b, uint16(len(enc)))
		texts = append(append(texts, enc...), 0)
	}
	b = le.AppendUint16(b, uint16(len(t.Dimensions)))
	b = le.AppendUint16(b, uint16(len(t.Members)))
	b = append(b, texts...)
	for _, d := range t.Dimensions {
		b = le.AppendUint32(le.AppendUint32(b, uint32(d.Lower)), d.Length)
	}
	var err error
	for i, m := range t.Members {
		if b, err = m.append(b, i, nesting+1); err != nil {
			return nil, err
		}
	}
	if flags&TypeFlagGUID != 0 {
		b = append(b, t.GUID[:]...)
	}
	if methods {
		if b, err = appendMethods(b, t.Methods); err != nil {
			return nil, err
		}
	}
	if len(t.Attributes) > 0 {
		if b, err = appendAttributes(b, t.Attributes); err != nil {
			return nil, err
		}
	}
	if len(t.Enum) > 0 {
		if b, err = t.appendEnum(b); err != nil {
			return nil, err
		}
	}
	return withSize(b, start, uint64(len(b)-start))
}

func (t DataType) appendEnum(b []byte) ([]byte, error) {
	typ, ok := t.enumType()
	if !ok {
		return nil, malformed("enumeration %q with data type %d and %d bytes", t.Name, t.DataType, t.Size)
	}
	b = le.AppendUint16(b, uint16(len(t.Enum)))
	for _, e := range t.Enum {
		name, err := latin1(e.Name)
		if err != nil {
			return nil, err
		}
		if len(name) > math.MaxUint8 {
			return nil, malformed("enumeration name of %d bytes, want 255 or less", len(name))
		}
		v, err := EncodeValue(typ, e.Value)
		if err != nil {
			return nil, err
		}
		b = append(append(append(append(b, byte(len(name))), name...), 0), v...)
	}
	return b, nil
}

// ParseDataType decodes the entry at the start of b and returns the bytes
// after it. Fields a device adds at the end of an entry are skipped.
func ParseDataType(b []byte) (DataType, []byte, error) { return parseDataType(b, 0) }

func parseDataType(b []byte, nesting int) (DataType, []byte, error) {
	fail := func(format string, args ...any) (DataType, []byte, error) {
		return DataType{}, nil, malformed(format, args...)
	}
	if nesting > maxTypeNesting {
		return fail("type members nest more than %d levels", maxTypeNesting)
	}
	if len(b) < typeFixed {
		return fail("type entry of %d bytes, want %d or more", len(b), typeFixed)
	}
	n := le.Uint32(b)
	if n < typeFixed || uint64(n) > uint64(len(b)) {
		return fail("type entry announces %d bytes, %d are left", n, len(b))
	}
	entry, rest := b[:n], b[n:]
	if v := le.Uint32(entry[4:]); v != 1 {
		return fail("type entry of version %d, want 1", v)
	}
	t := DataType{Size: le.Uint32(entry[16:]), Offset: le.Uint32(entry[20:]), DataType: le.Uint32(entry[24:]), Flags: le.Uint32(entry[28:])}
	dimensions, members := int(le.Uint16(entry[38:])), int(le.Uint16(entry[40:]))
	b = entry[typeFixed:]
	for i, dst := range []*string{&t.Name, &t.Type, &t.Comment} {
		l := int(le.Uint16(entry[32+2*i:]))
		if len(b) < l+1 || b[l] != 0 {
			return fail("type text %d of %d bytes does not end in the entry", i+1, l)
		}
		*dst, b = fromLatin1(b[:l]), b[l+1:]
	}
	if 8*dimensions+typeFixed*members > len(b) {
		return fail("%d dimensions and %d members do not fit %d bytes", dimensions, members, len(b))
	}
	for ; dimensions > 0; dimensions-- {
		t.Dimensions = append(t.Dimensions, Dimension{int32(le.Uint32(b)), le.Uint32(b[4:])})
		b = b[8:]
	}
	for ; members > 0; members-- {
		m, after, err := parseDataType(b, nesting+1)
		if err != nil {
			return DataType{}, nil, err
		}
		t.Members, b = append(t.Members, m), after
	}
	c := &cursor{b: b}
	if t.Flags&TypeFlagGUID != 0 {
		copy(t.GUID[:], c.take(16))
	}
	if t.Flags&TypeFlagCopyMask != 0 {
		c.take(uint64(t.Size))
	}
	if t.Flags&TypeFlagMethods != 0 {
		t.Methods = parseMethods(c)
	}
	if t.Flags&TypeFlagAttributes != 0 {
		t.Attributes = c.attributes()
	}
	if t.Flags&TypeFlagEnum != 0 {
		t.Enum = t.parseEnum(c)
	}
	return t, rest, nil
}

// cursor reads fields one after the other. Once one does not fit, bad stays set.
type cursor struct {
	b   []byte
	bad bool
}

func (c *cursor) take(n uint64) []byte {
	if c.bad || n > uint64(len(c.b)) {
		c.bad = true
		return nil
	}
	out := c.b[:n]
	c.b = c.b[n:]
	return out
}

func (c *cursor) uint(size int) int {
	var raw [4]byte
	copy(raw[:], c.take(uint64(size)))
	return int(le.Uint32(raw[:]) & math.MaxInt32)
}

// text takes n bytes and a zero byte.
func (c *cursor) text(n int) string {
	b := c.take(uint64(n) + 1)
	if len(b) == 0 || b[n] != 0 {
		c.bad = true
		return ""
	}
	return fromLatin1(b[:n])
}

// parseEnum reads the names of an enumeration from what follows the attributes.
// It returns nil when something is not as expected: the type can be used
// without them. TwinCAT is reported to send attributes that are longer than
// the byte for their length can say; nothing behind those can be read.
func (t DataType) parseEnum(c *cursor) []EnumValue {
	typ, ok := t.enumType()
	if !ok {
		return nil
	}
	var out []EnumValue
	for n := c.uint(2); n > 0 && !c.bad; n-- {
		name := c.text(c.uint(1))
		raw := c.take(uint64(t.Size))
		if c.bad {
			break
		}
		v, err := DecodeValue(typ, raw)
		if err != nil {
			return nil
		}
		out = append(out, EnumValue{name, v})
	}
	if c.bad {
		return nil
	}
	return out
}

// ParseDataTypes decodes a whole type table, which must hold exactly count
// entries. [NewTypes] makes it usable for values.
func ParseDataTypes(b []byte, count uint32) ([]DataType, error) {
	if uint64(count)*typeFixed > uint64(len(b)) {
		return nil, malformed("%d types do not fit %d bytes", count, len(b))
	}
	var out []DataType
	for ; count > 0; count-- {
		t, rest, err := ParseDataType(b)
		if err != nil {
			return nil, err
		}
		out, b = append(out, t), rest
	}
	if len(b) > 0 {
		return nil, malformed("%d bytes after the last type", len(b))
	}
	return out, nil
}

// inline tells whether a member has bytes in its structure.
func (t DataType) inline() bool {
	return t.Offset != OffsetNone && t.Flags&(TypeFlagStatic|TypeFlagProperty) == 0
}

// isPointer tells whether a type is an address. The name says so; no flag does
// on every device. PVOID may have the name of its library in front.
func isPointer(name string) bool {
	name = strings.ToUpper(strings.TrimSpace(name)) // as lookup does
	return strings.HasPrefix(name, "POINTER TO ") || strings.HasPrefix(name, "REFERENCE TO ") ||
		name[strings.LastIndexByte(name, '.')+1:] == "PVOID"
}

// withSize sets the length of an entry of n bytes, which is in front of it.
func withSize(b []byte, start int, n uint64) ([]byte, error) {
	if n > math.MaxUint32 {
		return nil, malformed("an entry of %d bytes", n)
	}
	le.PutUint32(b[start:], uint32(n))
	return b, nil
}
