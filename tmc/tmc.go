// SPDX-License-Identifier: MIT

// Package tmc reads the types and symbols of a TwinCAT project from its .tmc
// file, the TcCOM module class file that TwinCAT writes when it builds a PLC
// project. The types are those of package adscodec, so a program can work with
// the data of a device without its type table.
//
// The file describes the project as it was built. Nothing in it tells whether a
// device runs that build: compare with the device before you write to it.
package tmc

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/otfabric/go-ads/adscodec"
)

const (
	maxBytes = 64 << 20
	// maxParts bounds the types, members, names, dimensions and symbols in a
	// file, and again the members after inheritance.
	maxParts   = 1_000_000
	maxPointer = 16 // of pointers to pointers
)

// File is what a .tmc file says about types and symbols.
type File struct {
	// PointerSize is the size of an address that the types were read for; see
	// [Options].
	PointerSize int
	// Types are the types of the file, and the arrays, pointers and types of
	// TwinCAT that its members and symbols have, for [adscodec.NewTypes]. A type
	// that extends another one has the members of both. Elementary types are not
	// among them.
	Types []adscodec.DataType
	// Incomplete has the names of types without a usable layout: the file uses
	// one without describing it, gives no size or offsets, or has two different
	// types with the name, or a type extends such a type. Types has them without
	// members when their size is known, and otherwise not at all.
	Incomplete []string
	Modules    []Module
}

// Module is one module of the file. A PLC project has one.
type Module struct {
	Name string
	// Symbols are those the file asks TwinCAT to make for ADS. Group and Offset
	// are 0: the file has no addresses of the device. Size is 0 when the file
	// does not have it. In a module that is not of a PLC, names are those in the
	// module.
	Symbols []adscodec.Symbol
}

// Options change how Parse reads a file. The zero value is for a file that
// belongs to one platform.
type Options struct {
	// PointerSize is 4 or 8. A file can have two sizes and offsets, for 32-bit
	// and 64-bit platforms. With 0, the first module that names its platform
	// decides, and without one it is 4. Modules in C++ name none: set it for
	// them.
	PointerSize int
}

// Parse reads a .tmc file. An error is [adscodec.ErrMalformed] or, for more
// than 64 MiB or a million parts, [adscodec.ErrTypeLimit].
func Parse(b []byte, o Options) (*File, error) {
	if o.PointerSize != 0 && o.PointerSize != 4 && o.PointerSize != 8 {
		return nil, fmt.Errorf("tmc: pointer size %d, want 4 or 8", o.PointerSize)
	}
	if err := checkSize(b); err != nil {
		return nil, err
	}
	var x xmlFile
	d := xml.NewDecoder(bytes.NewReader(b))
	d.CharsetReader = charset
	if err := d.Decode(&x); err != nil {
		return nil, fmt.Errorf("%w: tmc: %w", adscodec.ErrMalformed, err)
	}
	r := reader{pointer: o.PointerSize, guids: map[string]string{}, types: map[string]*typ{}, arrays: map[string]adscodec.DataType{}, usedAt: map[string]int{}}
	for _, m := range x.Modules {
		if r.pointer != 0 {
			break
		}
		switch {
		case strings.HasSuffix(m.Platform, "(x64)"):
			r.pointer = 8
		case m.Platform != "":
			r.pointer = 4
		}
	}
	if r.pointer == 0 {
		r.pointer = 4
	}
	return r.file(&x)
}

// charset reads what is not UTF-8.
func charset(name string, r io.Reader) (io.Reader, error) {
	if !strings.EqualFold(name, "ISO-8859-1") {
		return nil, fmt.Errorf("encoding %q is not supported", name)
	}
	b, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	text := make([]rune, len(b))
	for i, c := range b {
		text[i] = rune(c)
	}
	return strings.NewReader(string(text)), nil
}

func malformed(format string, args ...any) error {
	return fmt.Errorf("%w: tmc: %s", adscodec.ErrMalformed, fmt.Sprintf(format, args...))
}

func limit(what string) error { return fmt.Errorf("%w: tmc: %s", adscodec.ErrTypeLimit, what) }

// checkSize runs before anything is allocated for the elements of the file.
func checkSize(b []byte) error {
	if len(b) > maxBytes {
		return limit("a file of more than 64 MiB")
	}
	n := 0
	for _, name := range []string{"DataType", "SubItem", "EnumInfo", "ArrayInfo", "Symbol", "ExtendsType", "Module", "DataArea"} {
		n += bytes.Count(b, []byte(name))
	}
	if n > 2*maxParts { // most elements have a start and an end
		return limit("a file of more than a million parts")
	}
	return nil
}

type xmlFile struct {
	XMLName xml.Name    `xml:"TcModuleClass"`
	Types   []xmlType   `xml:"DataTypes>DataType"`
	Modules []xmlModule `xml:"Modules>Module"`
}

type xmlType struct {
	Name    xmlRef     `xml:"Name"`
	Comment string     `xml:"Comment"`
	Size    *xmlNumber `xml:"BitSize"`
	Base    *xmlRef    `xml:"BaseType"`
	Extends []xmlRef   `xml:"ExtendsType"`
	Arrays  []xmlArray `xml:"ArrayInfo"`
	Items   []xmlItem  `xml:"SubItem"`
	Enum    []xmlEnum  `xml:"EnumInfo"`
}

// xmlRef is the name of a type, where it is described or used.
type xmlRef struct {
	Text      string `xml:",chardata"`
	GUID      string `xml:"GUID,attr"`
	Namespace string `xml:"Namespace,attr"`
	Pointer   string `xml:"PointerTo,attr"`
	Reference string `xml:"ReferenceTo,attr"`
}

// xmlNumber has a second value when 64-bit platforms differ.
type xmlNumber struct {
	Text string `xml:",chardata"`
	X64  string `xml:"X64,attr"`
}

type xmlArray struct {
	Lower     string `xml:"LBound"`
	Elements  string `xml:"Elements"`
	Level     string `xml:"Level,attr"`
	Pointer   string `xml:"PointerTo,attr"`
	Reference string `xml:"ReferenceTo,attr"`
}

type xmlItem struct {
	Name struct {
		Text   string `xml:",chardata"`
		Static string `xml:"Static,attr"`
	} `xml:"Name"`
	Type    xmlRef     `xml:"Type"`
	Arrays  []xmlArray `xml:"ArrayInfo"`
	Comment string     `xml:"Comment"`
	Size    *xmlNumber `xml:"BitSize"`
	Offset  *xmlNumber `xml:"BitOffs"`
}

type xmlEnum struct {
	Text  string `xml:"Text"`
	Value string `xml:"Enum"`
}

type xmlModule struct {
	Platform string    `xml:"TargetPlatform,attr"`
	Name     string    `xml:"Name"`
	Areas    []xmlArea `xml:"DataAreas>DataArea"`
}

type xmlArea struct {
	Number struct {
		Symbols string `xml:"CreateSymbols,attr"`
	} `xml:"AreaNo"`
	Symbols []xmlSymbol `xml:"Symbol"`
}

type xmlSymbol struct {
	Create  string     `xml:"CreateSymbol,attr"`
	Name    string     `xml:"Name"`
	Type    xmlRef     `xml:"BaseType"`
	Arrays  []xmlArray `xml:"ArrayInfo"`
	Comment string     `xml:"Comment"`
	Size    *xmlNumber `xml:"BitSize"`
	Offset  *xmlNumber `xml:"BitOffs"`
}

// typ is a type of the file while its parts are put together.
type typ struct {
	adscodec.DataType
	extends string
	known   bool // it has a size
	state   state
}

// use is a type that the file uses, with the size it has there. The size is 0
// when it is not the same everywhere.
type use struct {
	name string
	size uint32
}

type state uint8

const (
	unseen state = iota
	inProgress
	complete
	incomplete
)

type reader struct {
	pointer int
	guids   map[string]string // the qualified name of each type with a GUID
	types   map[string]*typ   // by key; nil when two different ones have the name
	order   []string          // keys in the order of the file
	arrays  map[string]adscodec.DataType
	added   []string // names of arrays, in the order they were found
	used    []use    // other types that a member, a symbol or an array has
	usedAt  map[string]int
	members int // after inheritance
}

// key is what makes two names the same: case does not count.
func key(name string) string { return strings.ToUpper(name) }

func (r *reader) file(x *xmlFile) (*File, error) {
	for i := range x.Types {
		if id := x.Types[i].Name.GUID; id != "" {
			r.guids[key(id)] = x.Types[i].Name.qualified()
		}
	}
	for i := range x.Types {
		t, err := r.dataType(&x.Types[i])
		if err != nil {
			return nil, fmt.Errorf("type %q: %w", x.Types[i].Name.qualified(), err)
		}
		k := key(t.Name)
		old, ok := r.types[k]
		if !ok {
			r.types[k], r.order = t, append(r.order, k)
		} else if old != nil && !reflect.DeepEqual(old, t) {
			r.types[k] = nil
		}
	}
	f := &File{PointerSize: r.pointer}
	for i := range x.Modules {
		m, err := r.module(&x.Modules[i])
		if err != nil {
			return nil, fmt.Errorf("module %q: %w", m.Name, err)
		}
		f.Modules = append(f.Modules, m)
	}
	names := map[string]string{} // as written, for those without an entry
	for i := range x.Types {
		names[key(x.Types[i].Name.qualified())] = x.Types[i].Name.qualified()
	}
	for _, k := range r.order {
		t := r.types[k]
		if t == nil {
			f.Incomplete = append(f.Incomplete, names[k])
			continue
		}
		if err := r.inherit(k); err != nil {
			return nil, err
		}
		if t.state == incomplete {
			f.Incomplete = append(f.Incomplete, t.Name)
			t.Members = nil
		}
		if t.known {
			t.DataType.DataType = r.id(t.Name)
			f.Types = append(f.Types, t.DataType)
		}
	}
	for _, name := range r.added {
		if _, ok := r.types[key(name)]; !ok {
			f.Types = append(f.Types, r.arrays[key(name)])
		}
	}
	r.undescribed(f)
	r.identify(f)
	return f, nil
}

// undescribed adds the types that the file uses but does not describe.
func (r *reader) undescribed(f *File) {
	for _, u := range r.used {
		k := key(u.name)
		described, there := r.types[k]
		if _, err := adscodec.SizeOf(u.name); err == nil || described != nil && described.known {
			continue
		}
		t := adscodec.DataType{Name: u.name, Size: u.size, DataType: idOther}
		if of, ok := pointee(u.name); ok {
			t.Type = of
		} else if id, ok := system[k]; ok && id.size == u.size {
			t.DataType, t.Type = id.id, id.base
		} else if !there {
			f.Incomplete = append(f.Incomplete, u.name)
		}
		if u.size > 0 {
			f.Types = append(f.Types, t)
		}
	}
}

// pointee returns what an address points to; PVOID does not say it.
func pointee(name string) (string, bool) {
	for _, prefix := range []string{"POINTER TO ", "REFERENCE TO "} {
		if of, ok := strings.CutPrefix(name, prefix); ok {
			return of, true
		}
	}
	return "", key(name) == "PVOID"
}

// system has the types of TwinCAT that are numbers, as the type table of a
// device has them. No .tmc file describes them.
var system = map[string]struct {
	size, id uint32
	base     string
}{
	"TIME": {4, 19, ""}, "DATE": {4, 19, ""}, "TOD": {4, 19, ""}, "TIME_OF_DAY": {4, 19, ""},
	"DT": {4, 19, ""}, "DATE_AND_TIME": {4, 19, ""}, "LTIME": {8, 21, ""}, "LDATE": {8, 21, ""},
	"LTOD": {8, 21, ""}, "LTIME_OF_DAY": {8, 21, ""}, "LDT": {8, 21, ""}, "LDATE_AND_TIME": {8, 21, ""},
	"OTCID": {4, 19, "UDINT"}, "HRESULT": {4, idOther, "DINT"},
}

// use notes that something with this size has the type.
func (r *reader) use(name string, size uint32) {
	if size == 0 || name == "" {
		return
	}
	k := key(name)
	i, ok := r.usedAt[k]
	if !ok {
		r.usedAt[k], r.used = len(r.used), append(r.used, use{name, size})
	} else if r.used[i].size != size {
		r.used[i].size = 0
	}
}

// identify sets the data type IDs that need every type to be known.
func (r *reader) identify(f *File) {
	for i := range f.Types {
		t := &f.Types[i]
		if len(t.Dimensions) > 0 {
			t.DataType = r.id(t.Type)
		}
		t.Enum = enumOf(t.Enum, t.DataType)
		for j := range t.Members {
			t.Members[j].DataType = r.id(t.Members[j].Type)
		}
	}
	for _, m := range f.Modules {
		for i := range m.Symbols {
			m.Symbols[i].DataType = r.id(m.Symbols[i].Type)
		}
	}
}

// idOther is the data type ID of anything that is not elementary.
const idOther = 65

// id returns the data type ID of a type, or that of what it stands for.
func (r *reader) id(name string) uint32 {
	for range 64 {
		if id, err := adscodec.DataTypeID(name); err == nil {
			return id
		}
		if s, ok := system[key(name)]; ok {
			return s.id
		}
		if a, ok := r.arrays[key(name)]; ok {
			name = a.Type
			continue
		}
		t := r.types[key(name)]
		if t == nil || t.Type == "" || len(t.Members) > 0 {
			break
		}
		name = t.Type
	}
	return idOther
}

func (r *reader) dataType(x *xmlType) (*typ, error) {
	t := &typ{state: unseen, DataType: adscodec.DataType{Name: x.Name.qualified(), Comment: strings.TrimSpace(x.Comment)}}
	if t.Name == "" {
		return nil, malformed("no name")
	}
	bits, ok, err := r.bits(x.Size)
	if err != nil {
		return nil, err
	}
	t.known = ok
	t.Size = bytesOf(bits)
	if !ok {
		t.state = incomplete
	}
	if x.Base != nil {
		if t.Type, err = r.name(x.Base); err != nil {
			return nil, err
		}
		if len(x.Arrays) > 0 {
			if err := r.arrayType(t, x.Arrays); err != nil {
				return nil, err
			}
		} else if ok {
			r.use(t.Type, t.Size)
		}
	}
	for i := range x.Enum {
		t.Flags |= adscodec.TypeFlagEnum
		v, err := number(x.Enum[i].Value)
		if err != nil {
			t.Enum = nil // names without values are of no use
			break
		}
		t.Enum = append(t.Enum, adscodec.EnumValue{Name: x.Enum[i].Text, Value: v})
	}
	// An interface can extend several others, but it has no members.
	if len(x.Extends) > 0 {
		if t.extends, err = r.name(&x.Extends[0]); err != nil {
			return nil, err
		}
	}
	for i := range x.Items {
		m, ok, err := r.member(&x.Items[i])
		if err != nil {
			return nil, fmt.Errorf("member %q: %w", x.Items[i].Name.Text, err)
		}
		if !ok {
			t.state = incomplete
		}
		t.Members = append(t.Members, m)
	}
	return t, nil
}

// arrayType makes t an array of what its base type names.
func (r *reader) arrayType(t *typ, arrays []xmlArray) error {
	name, err := r.array(t.Type, arrays, t.Size, t.known)
	if err != nil {
		return err
	}
	if a, ok := r.arrays[key(name)]; ok {
		t.Type, t.Dimensions = a.Type, a.Dimensions
		return nil
	}
	t.Type = name // a pointer to an array, or no size
	return nil
}

func (r *reader) member(x *xmlItem) (adscodec.DataType, bool, error) {
	m := adscodec.DataType{Name: strings.TrimSpace(x.Name.Text), Comment: strings.TrimSpace(x.Comment)}
	size, sized, err := r.bits(x.Size)
	if err != nil {
		return m, false, err
	}
	offset, placed, err := r.bits(x.Offset)
	if err != nil {
		return m, false, err
	}
	if m.Type, err = r.name(&x.Type); err != nil {
		return m, false, err
	}
	bits := isBits(m.Type, size, offset)
	if m.Type, err = r.array(m.Type, x.Arrays, bytesOf(size), sized && !bits); err != nil {
		return m, false, err
	}
	m.Size = bytesOf(size)
	switch {
	case isTrue(x.Name.Static):
		m.Flags, m.Offset = adscodec.TypeFlagStatic, adscodec.OffsetNone
		return m, true, nil
	case !sized || !placed:
		return m, false, nil
	case bits:
		if size > math.MaxUint32 || offset > math.MaxUint32 {
			return m, false, malformed("bit %d", offset)
		}
		m.Flags, m.Size, m.Offset = adscodec.TypeFlagBitValues, uint32(size), uint32(offset)
	default:
		m.Offset = bytesOf(offset)
	}
	return m, true, nil
}

func (r *reader) module(x *xmlModule) (Module, error) {
	m := Module{Name: strings.TrimSpace(x.Name)}
	for i := range x.Areas {
		if !isTrue(x.Areas[i].Number.Symbols) {
			continue
		}
		for j := range x.Areas[i].Symbols {
			s := &x.Areas[i].Symbols[j]
			if s.Create != "" && !isTrue(s.Create) {
				continue
			}
			v, err := r.symbol(s)
			if err != nil {
				return m, fmt.Errorf("symbol %q: %w", s.Name, err)
			}
			m.Symbols = append(m.Symbols, v)
		}
	}
	return m, nil
}

func (r *reader) symbol(x *xmlSymbol) (adscodec.Symbol, error) {
	s := adscodec.Symbol{Name: strings.TrimSpace(x.Name), Comment: strings.TrimSpace(x.Comment)}
	size, sized, err := r.bits(x.Size)
	if err != nil {
		return s, err
	}
	offset, _, err := r.bits(x.Offset)
	if err != nil {
		return s, err
	}
	if s.Type, err = r.name(&x.Type); err != nil {
		return s, err
	}
	bits := isBits(s.Type, size, offset)
	if s.Type, err = r.array(s.Type, x.Arrays, bytesOf(size), sized && !bits); err != nil {
		return s, err
	}
	s.Size = bytesOf(size)
	if bits {
		s.Flags = adscodec.SymbolFlagBitValue
	}
	return s, nil
}

// inherit puts the members of the types that a type extends in front of its
// own. Offsets already count from the start of the whole.
func (r *reader) inherit(k string) error {
	var chain []*typ
	for t := r.types[k]; t != nil && t.state == unseen; t = r.types[key(t.extends)] {
		t.state = inProgress
		chain = append(chain, t)
		if t.extends == "" {
			break
		}
	}
	for _, t := range slices.Backward(chain) {
		if t.extends != "" {
			base := r.types[key(t.extends)]
			switch {
			case base != nil && base.state == inProgress:
				return malformed("type %q extends itself", t.Name)
			case base != nil && base.state == complete:
				t.Members = append(slices.Clone(base.Members), t.Members...)
			case len(t.Members) > 0 || int(t.Size) != r.pointer:
				t.state = incomplete
				continue
			}
			// Otherwise it is an interface: an address without members.
		}
		if r.members += len(t.Members); r.members > maxParts {
			return limit("more than a million members")
		}
		t.state = complete
	}
	return nil
}

// name returns the name of a type as it is used: a GUID says best which type is
// meant, because the namespace is often left out.
func (r *reader) name(x *xmlRef) (string, error) {
	name := x.qualified()
	if full, ok := r.guids[key(x.GUID)]; ok && x.GUID != "" {
		name = full
	}
	return address(name, x.Pointer, x.Reference)
}

// qualified returns the name with its namespace, as a device writes it. Older
// versions of TwinCAT add the version and the maker of a library to the
// namespace.
func (x *xmlRef) qualified() string {
	space, _, _ := strings.Cut(x.Namespace, ",")
	name := strings.TrimSpace(x.Text)
	if space = strings.TrimSpace(space); space != "" && name != "" {
		return space + "." + name
	}
	return name
}

func address(name, pointer, reference string) (string, error) {
	if pointer != "" {
		n, err := number(pointer)
		if err != nil || n < 0 || n > maxPointer {
			return "", malformed("%q pointers", pointer)
		}
		name = strings.Repeat("POINTER TO ", int(n)) + name
	}
	if isTrue(reference) {
		name = "REFERENCE TO " + name
	}
	return name, nil
}

// array returns the name of an array and adds an entry for it, for the arrays
// in it and for its elements. Level tells arrays of arrays from dimensions, from the outside
// to the inside. Without a size there are no entries.
func (r *reader) array(element string, arrays []xmlArray, size uint32, sized bool) (string, error) {
	type level struct {
		dimensions         []adscodec.Dimension
		pointer, reference string
	}
	var levels []level
	for i := range arrays {
		a := &arrays[i]
		lower, err := number(a.Lower)
		if err != nil || lower < math.MinInt32 || lower > math.MaxInt32 {
			return "", malformed("array from %q", a.Lower)
		}
		n, err := number(a.Elements)
		if err != nil || n < 0 || n > math.MaxUint32 {
			return "", malformed("array of %q elements", a.Elements)
		}
		if i == 0 || a.Level != arrays[i-1].Level {
			levels = append(levels, level{pointer: a.Pointer, reference: a.Reference})
		}
		l := &levels[len(levels)-1]
		l.dimensions = append(l.dimensions, adscodec.Dimension{Lower: int32(lower), Length: uint32(n)})
	}
	if len(levels) > maxPointer {
		return "", limit("arrays in arrays")
	}
	// The names are made from the inside to the outside.
	entries := make([]adscodec.DataType, len(levels))
	name := element
	for i, l := range slices.Backward(levels) {
		entries[i] = adscodec.DataType{Name: arrayName(name, l.dimensions), Type: name, Dimensions: l.dimensions}
		var err error
		if name, err = address(entries[i].Name, l.pointer, l.reference); err != nil {
			return "", err
		}
	}
	if !sized {
		return name, nil
	}
	// The sizes follow from the outside to the inside, up to an address.
	inner := name
	for i, l := range levels {
		n := uint64(1)
		for _, d := range l.dimensions {
			n = min(n*uint64(d.Length), math.MaxUint32)
		}
		if l.pointer != "" || isTrue(l.reference) || n > uint64(size) && size > 0 { // an address, or an array of bits
			r.use(inner, size)
			return name, nil
		}
		e := entries[i]
		e.Size = size
		if k := key(e.Name); r.arrays[k].Name == "" {
			r.arrays[k], r.added = e, append(r.added, e.Name)
		}
		if n == 0 {
			return name, nil
		}
		inner, size = e.Type, size/uint32(n)
	}
	r.use(inner, size)
	return name, nil
}

func arrayName(element string, dimensions []adscodec.Dimension) string {
	var b strings.Builder
	b.WriteString("ARRAY [")
	for i, d := range dimensions {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, "%d..%d", d.Lower, int64(d.Lower)+int64(d.Length)-1)
	}
	b.WriteString("] OF " + element)
	return b.String()
}

// bits reads a size or an offset. It returns false when the file has none.
func (r *reader) bits(x *xmlNumber) (uint64, bool, error) {
	if x == nil {
		return 0, false, nil
	}
	text := x.Text
	if r.pointer == 8 && x.X64 != "" {
		text = x.X64
	}
	n, err := number(text)
	if err != nil || n < 0 || n > 8*math.MaxUint32 {
		return 0, false, malformed("%q bits", text)
	}
	return uint64(n), true, nil
}

func bytesOf(bits uint64) uint32 { return uint32((bits + 7) / 8) }

// isBits tells whether a value has its place in bits. A BIT can also have a
// byte of its own.
func isBits(typ string, size, offset uint64) bool {
	return key(typ) == "BIT" && size == 1 || size%8 != 0 || offset%8 != 0
}

// number reads a decimal number, or a hexadecimal one after #x.
func number(s string) (int64, error) {
	s = strings.TrimSpace(s)
	if len(s) > 2 && (s[:2] == "#x" || s[:2] == "#X") {
		return strconv.ParseInt(s[2:], 16, 64)
	}
	return strconv.ParseInt(s, 10, 64)
}

// enumOf gives the values the Go type that a value of the type has. It returns
// nil when the type is no integer.
func enumOf(values []adscodec.EnumValue, id uint32) []adscodec.EnumValue {
	switch id {
	case 2, 3, 16, 20: // INT, DINT, SINT, LINT
		return values
	case 17, 18, 19, 21: // USINT, UINT, UDINT, ULINT
		for i, v := range values {
			n := v.Value.(int64)
			if n < 0 {
				return nil
			}
			values[i].Value = uint64(n)
		}
		return values
	}
	return nil
}

func isTrue(s string) bool { return s == "1" || strings.EqualFold(s, "true") }
