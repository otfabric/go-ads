// SPDX-License-Identifier: MIT

package adscodec

import (
	"errors"
	"fmt"
	"math"
	"strings"
)

// ErrNoMethod reports a type without the method that was asked for.
var ErrNoMethod = errors.New("adscodec: no such method")

// Flags of a [Method]; a device may set others.
const (
	MethodFlagPLCCall      uint32 = 1 << 0 // called as the PLC does
	MethodFlagCallUnlocked uint32 = 1 << 1
	MethodFlagNotCallable  uint32 = 1 << 2 // not through ADS
	MethodFlagAttributes   uint32 = 1 << 3 // the entry has attributes
)

// Flags of a [Parameter]; a device may set others.
const (
	ParameterFlagIn         uint32 = 1 << 0
	ParameterFlagOut        uint32 = 1 << 1
	ParameterFlagReference  uint32 = 1 << 2 // passed as an address
	ParameterFlagAttributes uint32 = 1 << 6 // the entry has attributes
)

// Method is a method of a function block that a device lists in its type table.
// It has what the device says. [Types.MethodCodec] tells whether this package
// can convert its inputs and its result.
type Method struct {
	Name, Comment  string
	ReturnType     string // empty for a method without a return value
	ReturnSize     uint32 // in bytes
	ReturnAlign    uint32
	ReturnDataType uint32 // ADS data type ID
	VTableIndex    uint32
	Flags          uint32 // MethodFlag bits
	Parameters     []Parameter
}

// Parameter is an input or an output of a [Method].
type Parameter struct {
	Name, Type, Comment string
	Size                uint32 // in bytes
	Align               uint32
	DataType            uint32 // ADS data type ID
	Flags               uint32 // ParameterFlag bits
	LengthIs            uint16 // not 0 when another parameter has the length of this one
	// Attributes of the declaration. It is nil when a device sends them in a form
	// that this package cannot read, although ParameterFlagAttributes is set.
	Attributes []Attribute
}

// encoding is that of the return value. The attributes of a method are not read.
func (m *Method) encoding() encoding { return encodingOf(nil, m.Flags&MethodFlagAttributes != 0) }

func (p *Parameter) encoding() encoding {
	return encodingOf(p.Attributes, p.Flags&ParameterFlagAttributes != 0)
}

const (
	methodFixed    = 56 // up to the texts, with the length
	parameterFixed = 48
)

func appendTexts(b []byte, texts ...string) (lengths, out []byte, err error) {
	for _, s := range texts {
		enc, err := latin1(s)
		if err != nil {
			return nil, nil, err
		}
		if len(enc) > math.MaxUint16 {
			return nil, nil, malformed("text of %d bytes, want 65535 or less", len(enc))
		}
		lengths, b = le.AppendUint16(lengths, uint16(len(enc))), append(append(b, enc...), 0)
	}
	return lengths, b, nil
}

// appendMethods appends the methods of a type. GUIDs are zero, and only
// parameters have attributes.
func appendMethods(b []byte, methods []Method) ([]byte, error) {
	b = le.AppendUint16(b, uint16(len(methods)))
	var err error
	for _, m := range methods {
		if b, err = m.append(b); err != nil {
			return nil, err
		}
	}
	return b, nil
}

func (m Method) append(b []byte) ([]byte, error) {
	if len(m.Parameters) > math.MaxUint16 {
		return nil, malformed("method %q has more than 65535 parameters", m.Name)
	}
	lengths, texts, err := appendTexts(nil, m.Name, m.ReturnType, m.Comment)
	if err != nil {
		return nil, err
	}
	start := len(b)
	for _, v := range []uint32{0, 1, m.VTableIndex, m.ReturnSize, m.ReturnAlign, 0, 0, 0, 0, 0, m.ReturnDataType, m.Flags &^ MethodFlagAttributes} {
		b = le.AppendUint32(b, v)
	}
	b = le.AppendUint16(append(b, lengths...), uint16(len(m.Parameters)))
	b = append(b, texts...)
	for _, p := range m.Parameters {
		lengths, texts, err := appendTexts(nil, p.Name, p.Type, p.Comment)
		if err != nil {
			return nil, err
		}
		if p.Flags&ParameterFlagAttributes != 0 && p.Attributes == nil {
			return nil, fmt.Errorf("%s.%s: %w", m.Name, p.Name, unsupported("its attributes could not be read"))
		}
		flags := p.Flags &^ ParameterFlagAttributes
		if len(p.Attributes) > 0 {
			flags |= ParameterFlagAttributes
			if texts, err = appendAttributes(texts, p.Attributes); err != nil {
				return nil, err
			}
		}
		for _, v := range []uint32{uint32(parameterFixed + len(texts)), p.Size, p.Align, p.DataType, flags, 0, 0, 0, 0, 0} {
			b = le.AppendUint32(b, v)
		}
		b = append(append(le.AppendUint16(b, p.LengthIs), lengths...), texts...)
	}
	return withSize(b, start, uint64(len(b)-start))
}

// uint32 reads all 32 bits, which uint does not.
func (c *cursor) uint32() uint32 {
	var raw [4]byte
	copy(raw[:], c.take(4))
	return le.Uint32(raw[:])
}

// entry takes an entry that starts with its length, without that.
func (c *cursor) entry() *cursor {
	size := c.uint(4)
	if size < 4 {
		c.bad = true
		return c
	}
	return &cursor{b: c.take(uint64(size) - 4), bad: c.bad}
}

// parseMethods reads the methods of a type. It returns nil when one is not as
// expected; c is behind all of them then, if their lengths allow it.
func parseMethods(c *cursor) []Method {
	out, good := []Method{}, true
	for n := c.uint(2); n > 0 && !c.bad; n-- {
		e := c.entry()
		if c.bad {
			return nil
		}
		m, ok := parseMethod(e)
		if good = good && ok; good {
			out = append(out, m)
		}
	}
	if c.bad || !good {
		return nil
	}
	return out
}

func parseMethod(c *cursor) (Method, bool) {
	if c.uint32() != 1 {
		return Method{}, false
	}
	m := Method{VTableIndex: c.uint32(), ReturnSize: c.uint32(), ReturnAlign: c.uint32()}
	c.take(4 + 16) // reserved, GUID
	m.ReturnDataType, m.Flags = c.uint32(), c.uint32()
	name, typ, comment, parameters := c.uint(2), c.uint(2), c.uint(2), c.uint(2)
	m.Name, m.ReturnType, m.Comment = c.text(name), c.text(typ), c.text(comment)
	for ; parameters > 0 && !c.bad; parameters-- {
		e := c.entry()
		p := Parameter{Size: e.uint32(), Align: e.uint32(), DataType: e.uint32(), Flags: e.uint32()}
		e.take(4 + 16)
		p.LengthIs = uint16(e.uint(2))
		name, typ, comment := e.uint(2), e.uint(2), e.uint(2)
		p.Name, p.Type, p.Comment = e.text(name), e.text(typ), e.text(comment)
		if e.bad {
			return Method{}, false
		}
		if p.Flags&ParameterFlagAttributes != 0 {
			p.Attributes = e.attributes()
		}
		m.Parameters = append(m.Parameters, p)
	}
	return m, !c.bad
}

// Method finds a method of a type, or of the type that an alias stands for. The
// name is not case-sensitive.
//
// It fails with [ErrNoMethod], or with [ErrMalformed] when the device describes
// the methods of the type in a way that this package cannot read, when two of
// them differ in upper and lower case only, or when the name cannot be that of a
// method; see [MethodAddress]. A device may not list the methods that a function
// block inherits.
func (t *Types) Method(typ, name string) (Method, error) {
	if _, err := MethodAddress("instance", name); err != nil {
		return Method{}, err
	}
	at := typ
	for range t.depthLimit() {
		i, ok := t.composed(at)
		if !ok {
			break
		}
		e := &t.list[i]
		if e.Flags&TypeFlagMethods != 0 {
			if e.Methods == nil {
				return Method{}, malformed("the methods of %s", e.Name)
			}
			found := -1
			for n, m := range e.Methods {
				if !strings.EqualFold(m.Name, name) {
					continue
				}
				if found >= 0 {
					return Method{}, malformed("%s has two methods %s", e.Name, name)
				}
				found = n
			}
			if found >= 0 {
				return e.Methods[found], nil
			}
			break
		}
		if len(e.Dimensions)+len(e.Members) > 0 {
			break
		}
		if at, ok = t.under(i); !ok {
			break
		}
	}
	return Method{}, fmt.Errorf("%w: %s of %s", ErrNoMethod, name, typ)
}

// MethodCodec converts the inputs and the result of one method. The inputs
// follow each other in the order of the declaration, and so do the return value
// and the outputs, both without padding. Beckhoff does not document that: it is
// observed, see docs/STANDARDS.md. A MethodCodec does not change, and any number
// of goroutines may use it.
type MethodCodec struct {
	types           *Types
	method          Method
	inputs, outputs []Parameter
	in, out         int
	memory          int64
}

// MethodCodec checks that a method can be called with values. It refuses with
// [ErrUnsupportedType] what could not be converted safely, so that nothing runs
// whose result cannot be read:
//
//   - a method that the device flags as not callable
//   - a parameter that is not either an input or an output, or is passed as an
//     address
//   - a parameter whose length is in another one
//   - an array as a parameter or return value; one in a structure is fine
//   - a type that [Types.Encode] refuses, for an output too
//   - a type that is not described down to its elementary types. For values
//     alone, an ADS data type ID is enough
//   - a flag that says that a type or a member is an address, or that is not
//     known to be harmless
//   - a size or a data type ID that contradicts the type
//
// So adding types to a table never changes how a method is converted.
func (t *Types) MethodCodec(m Method) (*MethodCodec, error) {
	if _, err := MethodAddress("instance", m.Name); err != nil {
		return nil, err
	}
	if m.Flags&MethodFlagNotCallable != 0 {
		return nil, unsupported("method %s is flagged as not callable", m.Name)
	}
	c := &MethodCodec{types: t, method: m, memory: 2 * structureMemory(len(m.Parameters))}
	signature := t.signature(true)
	// One budget for all parameters: a table can name the same large type in
	// each of them.
	decode, encode := t.conversion(), t.conversion()
	encode.anyNumber = true // 0 may be outside a subrange
	limit := decode.bytes
	check := func(what, typ string, id, size uint32, total *int) error {
		n, err := t.SizeOf(typ)
		if err != nil {
			return fmt.Errorf("%s: %w", what, err)
		}
		if uint64(n) != uint64(size) {
			return fmt.Errorf("%s: %w", what, unsupported("%d bytes, but %s has %d", size, typ, n))
		}
		if e, ok := t.Composed(DataType{Type: typ, DataType: id}); ok && len(e.Dimensions) > 0 {
			return fmt.Errorf("%s: %w", what, unsupported("%s is an array", typ))
		}
		if n > limit-*total {
			return fmt.Errorf("%s: %w: the values have more than %d bytes", what, ErrTypeLimit, limit)
		}
		*total += n
		d, err := signature.value(typ, id, uint64(n), 0)
		if err != nil {
			return fmt.Errorf("%s: %w", what, err)
		}
		c.memory = atMost(c.memory + d.memory)
		// The bytes between members, and the limits, show with a value of zeros.
		v, err := decode.decode(typ, id, encodingLatin1, make([]byte, n))
		if err == nil {
			err = encode.encode(typ, id, encodingLatin1, v, make([]byte, n))
		}
		if err != nil {
			return fmt.Errorf("%s: %w", what, err)
		}
		return nil
	}
	if m.ReturnType != "" || m.ReturnSize != 0 {
		if err := check("return value of "+m.Name, m.ReturnType, m.ReturnDataType, m.ReturnSize, &c.out); err != nil {
			return nil, err
		}
	}
	names := map[string]bool{}
	for _, p := range m.Parameters {
		what := m.Name + "." + p.Name
		key := strings.ToUpper(p.Name)
		if p.Name == "" || names[key] {
			return nil, malformed("%s: two parameters with that name, or none", what)
		}
		names[key] = true
		list, total := &c.inputs, &c.in
		switch p.Flags &^ ParameterFlagAttributes {
		case ParameterFlagIn:
		case ParameterFlagOut:
			list, total = &c.outputs, &c.out
		default:
			return nil, unsupported("%s: a parameter with the flags %#x", what, p.Flags)
		}
		if p.LengthIs != 0 {
			return nil, unsupported("%s: its length is in another parameter", what)
		}
		if err := check(what, p.Type, p.DataType, p.Size, total); err != nil {
			return nil, err
		}
		*list = append(*list, p)
	}
	return c, nil
}

// Method returns the method. Do not change what it holds.
func (c *MethodCodec) Method() Method { return c.method }

// InputSize returns the length of the encoded inputs.
func (c *MethodCodec) InputSize() int { return c.in }

// ResultSize returns the length of the encoded return value and outputs.
func (c *MethodCodec) ResultSize() int { return c.out }

// Memory returns how many bytes DecodeInputs and EncodeResult allocate
// together, at most and about. For small values in large arrays, that is many
// times what is sent.
func (c *MethodCodec) Memory() int64 { return c.memory + c.memory/4 + int64(c.out) }

// EncodeInputs converts the inputs, by the names that the method has for them.
// Each is needed, and any other name is an error: [ErrValue].
func (c *MethodCodec) EncodeInputs(values map[string]any) ([]byte, error) {
	return c.encode(c.types.conversion(), make([]byte, 0, c.in), c.inputs, values)
}

// DecodeInputs converts the inputs back.
func (c *MethodCodec) DecodeInputs(b []byte) (map[string]any, error) {
	if len(b) != c.in {
		return nil, malformed("%d bytes for the inputs of %s, want %d", len(b), c.method.Name, c.in)
	}
	return c.decode(c.types.conversion(), b, c.inputs)
}

// EncodeResult converts the return value and the outputs. For a method without
// a return value, returned must be nil. Each output is needed, and any other
// name is an error: [ErrValue].
func (c *MethodCodec) EncodeResult(returned any, outputs map[string]any) ([]byte, error) {
	b, conv := make([]byte, c.method.ReturnSize, c.out), c.types.conversion()
	if c.method.ReturnType != "" {
		if err := conv.encode(c.method.ReturnType, c.method.ReturnDataType, c.method.encoding(), returned, b); err != nil {
			return nil, fmt.Errorf("return value: %w", err)
		}
	} else if returned != nil {
		return nil, fmt.Errorf("%w: %s has no return value", ErrValue, c.method.Name)
	}
	return c.encode(conv, b, c.outputs, outputs)
}

// DecodeResult converts the return value, nil for a method without one, and the
// outputs back.
func (c *MethodCodec) DecodeResult(b []byte) (returned any, outputs map[string]any, err error) {
	if len(b) != c.out {
		return nil, nil, malformed("%d bytes for the result of %s, want %d", len(b), c.method.Name, c.out)
	}
	conv := c.types.conversion()
	if c.method.ReturnType != "" {
		if returned, err = conv.decode(c.method.ReturnType, c.method.ReturnDataType, c.method.encoding(), b[:c.method.ReturnSize]); err != nil {
			return nil, nil, fmt.Errorf("return value: %w", err)
		}
	}
	if outputs, err = c.decode(conv, b[c.method.ReturnSize:], c.outputs); err != nil {
		return nil, nil, err
	}
	return returned, outputs, nil
}

func (c *MethodCodec) encode(conv *conversion, b []byte, list []Parameter, values map[string]any) ([]byte, error) {
	for _, p := range list {
		v, ok := values[p.Name]
		if !ok {
			return nil, fmt.Errorf("%w: %s needs a value for %q", ErrValue, c.method.Name, p.Name)
		}
		start := len(b)
		b = append(b, make([]byte, p.Size)...)
		if err := conv.encode(p.Type, p.DataType, p.encoding(), v, b[start:]); err != nil {
			return nil, fmt.Errorf("%s: %w", p.Name, err)
		}
	}
	if len(values) != len(list) { // each of the list was in it
		return nil, fmt.Errorf("%w: %s takes %d values, not %d", ErrValue, c.method.Name, len(list), len(values))
	}
	return b, nil
}

func (c *MethodCodec) decode(conv *conversion, b []byte, list []Parameter) (map[string]any, error) {
	out := make(map[string]any, len(list))
	for _, p := range list {
		v, err := conv.decode(p.Type, p.DataType, p.encoding(), b[:p.Size])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p.Name, err)
		}
		out[p.Name], b = v, b[p.Size:]
	}
	return out, nil
}
