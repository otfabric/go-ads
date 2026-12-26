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
	"unsafe"

	"github.com/otfabric/go-ads/adscodec"
)

const (
	maxBytes   = 64 << 20
	maxTag     = 4096      // a longer name of an element is refused
	maxParts   = 1_000_000 // elements of the file; see parts
	maxPointer = 16        // of pointers to pointers
	maxName    = 4096
	// maxMetadata bounds what Parse makes out of the file: every type, member,
	// name of an enumeration, dimension and symbol with its size, its text, and
	// the name of its type at every use. The size of the file does not bound
	// that: a short GUID can stand for a long name, and a type that extends
	// another one has a copy of its members.
	maxMetadata = 128 << 20
)

const (
	entrySize     = int(unsafe.Sizeof(typ{}))
	symbolSize    = int(unsafe.Sizeof(adscodec.Symbol{}))
	moduleSize    = int(unsafe.Sizeof(Module{}))
	enumSize      = int(unsafe.Sizeof(adscodec.EnumValue{})) + 8 // and the number
	attributeSize = int(unsafe.Sizeof(adscodec.Attribute{}))
	dimensionSize = int(unsafe.Sizeof(adscodec.Dimension{}))
)

// File is what a .tmc file says about types and symbols.
type File struct {
	// PointerSize is the size of an address that the types were read for; see
	// [Options].
	PointerSize int
	// Types are the types of the file, and the arrays, pointers and types of
	// TwinCAT that its members and symbols have, for [adscodec.NewTypes]. A type
	// that extends another one has the members of both. Elementary types are not
	// among them. Of the attributes, they have only TcEncoding.
	Types []adscodec.DataType
	// Incomplete has the names of types without a usable layout: the file uses
	// one without describing it, gives no size or offsets, has two different
	// types with the name or two names with the GUID, or a type extends such a
	// type. Types has them without members when their size is known, and
	// otherwise not at all. A use that does not say which type it means has a
	// name of its own here, such as "<unclear: ST_Motor {GUID}>".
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
// than 64 MiB, a million elements for types and symbols, a name of 4096 bytes, or
// types and symbols of 128 MiB, [adscodec.ErrTypeLimit].
func Parse(b []byte, o Options) (*File, error) {
	f, _, err := read(b, o)
	return f, err
}

// read also returns how much of maxMetadata the file took.
func read(b []byte, o Options) (*File, int, error) {
	if o.PointerSize != 0 && o.PointerSize != 4 && o.PointerSize != 8 {
		return nil, 0, fmt.Errorf("tmc: pointer size %d, want 4 or 8", o.PointerSize)
	}
	if err := checkSize(b, maxParts); err != nil {
		return nil, 0, err
	}
	var x xmlFile
	d := xml.NewDecoder(bytes.NewReader(b))
	d.CharsetReader = charset
	if err := d.Decode(&x); err != nil {
		return nil, 0, fmt.Errorf("%w: tmc: %w", adscodec.ErrMalformed, err)
	}
	r := reader{pointer: o.PointerSize, guids: map[string]guid{}, named: map[string]bool{}, types: map[string]*typ{}, arrays: map[string]adscodec.DataType{}, usedAt: map[string]int{}, ids: map[string]uint32{}}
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
	f, err := r.file(&x)
	return f, r.made, err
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

// parts are the elements that Parse makes something of.
var parts = map[string]bool{
	"DataType": true, "SubItem": true, "EnumInfo": true, "ArrayInfo": true, "ExtendsType": true, "Module": true, "DataArea": true, "Symbol": true, "Property": true,
}

// checkSize runs before anything is allocated for the elements of the file. It
// counts those in parts, wherever they are and however they are written.
func checkSize(b []byte, most int) error {
	if len(b) > maxBytes {
		return limit("a file of more than 64 MiB")
	}
	skip := func(end string) {
		if i := bytes.Index(b, []byte(end)); i >= 0 {
			b = b[i+len(end):]
		} else {
			b = nil
		}
	}
	n := 0
	for {
		i := bytes.IndexByte(b, '<')
		if i < 0 {
			return nil
		}
		b = b[i+1:]
		switch {
		case bytes.HasPrefix(b, []byte("!--")):
			b = b[3:]
			skip("-->")
			continue
		case bytes.HasPrefix(b, []byte("![CDATA[")):
			skip("]]>")
			continue
		case bytes.HasPrefix(b, []byte("?")):
			skip("?>")
			continue
		case bytes.HasPrefix(b, []byte("!")): // it could hide elements from this count
			return malformed("a document type declaration")
		}
		end := bytes.IndexAny(b[:min(len(b), maxTag)], " \t\r\n/>")
		if end < 0 && len(b) >= maxTag {
			return limit("an element with a name of more than 4096 bytes")
		}
		if end <= 0 { // an end tag, or the file is cut
			continue
		}
		name := b[:end]
		if parts[string(name[bytes.LastIndexByte(name, ':')+1:])] {
			if n++; n > most {
				return limit("a file of more than a million types, members, symbols and the like")
			}
		}
	}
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
	xmlProperties
}

// xmlProperties has the attributes of a declaration, and more.
type xmlProperties struct {
	Properties []xmlProperty `xml:"Properties>Property"`
}

type xmlProperty struct {
	Name  string `xml:"Name"`
	Value string `xml:"Value"`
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
	xmlProperties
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
	xmlProperties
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
	guids   map[string]guid
	named   map[string]bool // by key: a type with this name has a GUID
	types   map[string]*typ // by key; nil when two different ones have the name
	order   []string        // keys in the order of the file
	arrays  map[string]adscodec.DataType
	added   []string // names of arrays, in the order they were found
	used    []use    // other types that a member, a symbol or an array has
	usedAt  map[string]int
	ids     map[string]uint32 // by name: what id has found
	made    int               // of maxMetadata
}

// guid is what the GUID of a type stands for.
type guid struct {
	name      string // qualified
	ambiguous bool   // types with different names have it
}

// charge notes n bytes that are about to be made out of the file.
func (r *reader) charge(n int) error {
	if r.made += n; r.made > maxMetadata {
		return limit("a file that takes too much memory")
	}
	return nil
}

// entry charges size bytes for an entry and those of its texts.
func (r *reader) entry(size int, comment string) error { return r.charge(size + len(comment)) }

// checkName comes before a name of n bytes is made or used.
func (r *reader) checkName(n int) error {
	if n > maxName {
		return limit("a name of more than 4096 bytes")
	}
	return r.charge(n)
}

// key is what makes two names the same: case does not count.
func key(name string) string { return strings.ToUpper(name) }

func (r *reader) file(x *xmlFile) (*File, error) {
	names := make([]string, len(x.Types))
	written := map[string]string{} // by key, for those without an entry
	for i := range x.Types {
		var err error
		if names[i], err = r.qualified(&x.Types[i].Name); err != nil {
			return nil, err
		}
		if reserved(names[i]) {
			return nil, malformed("a type has the name %q", names[i])
		}
		written[key(names[i])] = names[i]
		if x.Types[i].Name.GUID == "" {
			continue
		}
		id := key(x.Types[i].Name.GUID)
		g, ok := r.guids[id]
		r.guids[id] = guid{names[i], g.ambiguous || ok && key(g.name) != key(names[i])}
		r.named[key(names[i])] = true
	}
	for i := range x.Types {
		t, err := r.dataType(names[i], &x.Types[i])
		if err != nil {
			return nil, fmt.Errorf("type %q: %w", names[i], err)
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
			return nil, fmt.Errorf("module %.100q: %w", m.Name, err)
		}
		f.Modules = append(f.Modules, m)
	}
	for _, k := range r.order {
		t := r.types[k]
		if t == nil {
			f.Incomplete = append(f.Incomplete, written[k])
			continue
		}
		if err := r.inherit(k); err != nil {
			return nil, err
		}
		if t.state == incomplete {
			f.Incomplete = append(f.Incomplete, t.Name)
			t.DataType = adscodec.DataType{Name: t.Name, Comment: t.Comment, Size: t.Size}
		}
		if t.known {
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
		if _, ok := r.arrays[k]; ok {
			continue
		}
		described, there := r.types[k]
		if elementary(u.name) || described != nil && described.known {
			continue
		}
		t := adscodec.DataType{Name: u.name, Size: u.size}
		if of, ok := pointee(u.name); ok {
			t.Type = of
		} else if known, ok := system[k]; ok && known.size == u.size {
			t.Type = known.base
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
	for _, prefix := range []string{pointerTo, referenceTo} {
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

// elementary tells whether a type needs no entry in the table: package adscodec
// knows it, and it is not one of system.
func elementary(name string) bool {
	_, err := adscodec.SizeOf(name)
	_, listed := system[key(name)]
	return err == nil && !listed
}

// use notes that something with this size has the type.
func (r *reader) use(name string, size uint32) error {
	if size == 0 || name == "" {
		return nil
	}
	k := key(name)
	i, ok := r.usedAt[k]
	if !ok {
		if err := r.charge(entrySize); err != nil {
			return err
		}
		r.usedAt[k], r.used = len(r.used), append(r.used, use{name, size})
	} else if r.used[i].size != size {
		r.used[i].size = 0
	}
	return nil
}

// identify sets the data type IDs that need every type to be known.
func (r *reader) identify(f *File) {
	for i := range f.Types {
		t := &f.Types[i]
		t.DataType = r.id(t.Name)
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

// id returns the data type ID of a type, or that of what it stands for. It
// follows a name once: every name on the way gets the result. A circle has none.
func (r *reader) id(name string) uint32 {
	id := uint32(idOther)
	var way []string
	for {
		if known, ok := r.ids[name]; ok { // idOther when it is on the way
			id = known
			break
		}
		r.ids[name] = idOther
		way = append(way, name)
		of, direct := r.standsFor(name)
		if of == "" {
			id = direct
			break
		}
		name = of
	}
	for _, name := range way {
		r.ids[name] = id
	}
	return id
}

// standsFor returns the type that a name is another name or an array for, or
// else its data type ID.
func (r *reader) standsFor(name string) (string, uint32) {
	if id, err := adscodec.DataTypeID(name); err == nil && elementary(name) {
		return "", id
	}
	k := key(name)
	if t, ok := r.types[k]; ok {
		if t == nil || len(t.Members) > 0 {
			return "", idOther
		}
		return t.Type, idOther
	}
	if a, ok := r.arrays[k]; ok {
		return a.Type, idOther
	}
	if known, ok := system[k]; ok {
		return "", known.id
	}
	return "", idOther
}

func (r *reader) dataType(name string, x *xmlType) (*typ, error) {
	t := &typ{state: unseen, DataType: adscodec.DataType{Name: name, Comment: strings.TrimSpace(x.Comment)}}
	if t.Name == "" {
		return nil, malformed("no name")
	}
	if err := r.entry(entrySize, t.Comment); err != nil {
		return nil, err
	}
	var err error
	if t.Attributes, err = r.attributes(x.Properties); err != nil {
		return nil, err
	}
	bits, ok, err := r.bits(x.Size)
	if err != nil {
		return nil, err
	}
	t.known = ok
	t.Size = bytesOf(bits)
	if !ok || r.guids[key(x.Name.GUID)].ambiguous {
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
			if err := r.use(t.Type, t.Size); err != nil {
				return nil, err
			}
		}
	}
	for i := range x.Enum {
		t.Flags |= adscodec.TypeFlagEnum
		if err := r.checkName(len(x.Enum[i].Text)); err != nil {
			return nil, err
		}
		if err := r.charge(enumSize); err != nil {
			return nil, err
		}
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
			return nil, fmt.Errorf("member %.100q: %w", x.Items[i].Name.Text, err)
		}
		if !ok {
			t.state = incomplete
		}
		t.Members = append(t.Members, m)
	}
	return t, nil
}

// attributes returns the encoding of a STRING. The other properties are not needed
// for a value, and some are no attributes.
func (r *reader) attributes(list []xmlProperty) ([]adscodec.Attribute, error) {
	var out []adscodec.Attribute
	for _, p := range list {
		a := adscodec.Attribute{Name: strings.TrimSpace(p.Name), Value: strings.TrimSpace(p.Value)}
		if !strings.EqualFold(a.Name, "TcEncoding") {
			continue
		}
		err := r.checkName(len(a.Value))
		if err == nil {
			err = r.charge(attributeSize + len(a.Name))
		}
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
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
	if err := r.checkName(len(m.Name)); err != nil {
		return m, false, err
	}
	if err := r.entry(entrySize, m.Comment); err != nil {
		return m, false, err
	}
	var err error
	if m.Attributes, err = r.attributes(x.Properties); err != nil {
		return m, false, err
	}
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
	if err := r.checkName(len(m.Name)); err != nil {
		return m, err
	}
	if err := r.charge(moduleSize); err != nil {
		return m, err
	}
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
				return m, fmt.Errorf("symbol %.100q: %w", s.Name, err)
			}
			m.Symbols = append(m.Symbols, v)
		}
	}
	return m, nil
}

func (r *reader) symbol(x *xmlSymbol) (adscodec.Symbol, error) {
	s := adscodec.Symbol{Name: strings.TrimSpace(x.Name), Comment: strings.TrimSpace(x.Comment)}
	if err := r.checkName(len(s.Name)); err != nil {
		return s, err
	}
	if err := r.entry(symbolSize, s.Comment); err != nil {
		return s, err
	}
	var err error
	if s.Attributes, err = r.attributes(x.Properties); err != nil {
		return s, err
	}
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
				if err := r.charge(len(base.Members) * entrySize); err != nil {
					return err
				}
				t.Members = append(slices.Clone(base.Members), t.Members...)
			case len(t.Members) > 0 || int(t.Size) != r.pointer:
				t.state = incomplete
				continue
			}
			// Otherwise it is an interface: an address without members.
		}
		t.state = complete
	}
	return nil
}

// unclear starts the name of a use that does not say which type it means. No
// name in the file may have it, so it is never the name of a type there. The
// end is fixed too: some types are known by the end of their name.
const unclear = "<unclear: "

// reserved tells whether no type may be declared with a name: it means
// something else already.
func reserved(name string) bool {
	if elementary(name) {
		return true
	}
	first, _, _ := strings.Cut(strings.Join(strings.Fields(key(name)), " "), "[")
	first += " "
	return strings.HasPrefix(first, "ARRAY ") || strings.HasPrefix(first, pointerTo) || strings.HasPrefix(first, referenceTo)
}

// name returns the name of a type as it is used. A GUID says best which type is
// meant, because the namespace is often left out. When it does not say it, or
// contradicts the name, the result is the name of no type.
func (r *reader) name(x *xmlRef) (string, error) {
	name, err := r.qualified(x)
	if err != nil {
		return "", err
	}
	if x.GUID != "" {
		g, ok := r.guids[key(x.GUID)]
		switch {
		case g.ambiguous, !ok && r.named[key(name)]:
			if err := r.checkName(len(unclear) + len(name) + 1 + len(x.GUID) + 1); err != nil {
				return "", err
			}
			name = unclear + name + " " + x.GUID + ">"
		case ok:
			name = g.name
		}
	}
	return r.address(name, x.Pointer, x.Reference)
}

// qualified returns the name with its namespace, as a device writes it. Older
// versions of TwinCAT add the version and the maker of a library to the
// namespace.
func (r *reader) qualified(x *xmlRef) (string, error) {
	space, _, _ := strings.Cut(x.Namespace, ",")
	space, name := strings.TrimSpace(space), strings.TrimSpace(x.Text)
	if err := r.checkName(len(space) + 1 + len(name)); err != nil {
		return "", err
	}
	if space != "" && name != "" {
		name = space + "." + name
	}
	if strings.Contains(key(name), key(unclear)) {
		return "", malformed("a type with the name %q", name)
	}
	return name, nil
}

const pointerTo, referenceTo = "POINTER TO ", "REFERENCE TO "

func (r *reader) address(name, pointer, reference string) (string, error) {
	n := int64(0)
	if pointer != "" {
		var err error
		if n, err = number(pointer); err != nil || n < 0 || n > maxPointer {
			return "", malformed("%.100q pointers", pointer)
		}
	}
	prefix := strings.Repeat(pointerTo, int(n))
	if isTrue(reference) {
		prefix = referenceTo + prefix
	}
	if err := r.checkName(len(prefix) + len(name)); err != nil {
		return "", err
	}
	return prefix + name, nil
}

// array returns the name of an array and adds an entry for it, for the arrays
// in it and for its elements. Level tells arrays of arrays from dimensions, from the outside
// to the inside. Without a size there are no entries.
func (r *reader) array(element string, arrays []xmlArray, size uint32, sized bool) (string, error) {
	type level struct {
		dimensions         []adscodec.Dimension
		pointer, reference string
	}
	if err := r.charge(len(arrays) * dimensionSize); err != nil {
		return "", err
	}
	var levels []level
	for i := range arrays {
		a := &arrays[i]
		lower, err := number(a.Lower)
		if err != nil || lower < math.MinInt32 || lower > math.MaxInt32 {
			return "", malformed("array from %.100q", a.Lower)
		}
		n, err := number(a.Elements)
		if err != nil || n < 0 || n > math.MaxUint32 {
			return "", malformed("array of %.100q elements", a.Elements)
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
		// At most "ARRAY [", "] OF " and "-2147483648..4294967294," each time.
		if err := r.checkName(len(name) + 13 + 25*len(l.dimensions)); err != nil {
			return "", err
		}
		entries[i] = adscodec.DataType{Name: arrayName(name, l.dimensions), Type: name, Dimensions: l.dimensions}
		var err error
		if name, err = r.address(entries[i].Name, l.pointer, l.reference); err != nil {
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
			return name, r.use(inner, size)
		}
		e := entries[i]
		e.Size = size
		if k := key(e.Name); r.arrays[k].Name == "" {
			if err := r.charge(entrySize); err != nil {
				return "", err
			}
			r.arrays[k], r.added = e, append(r.added, e.Name)
		}
		if n == 0 {
			return name, nil
		}
		inner, size = e.Type, size/uint32(n)
	}
	return name, r.use(inner, size)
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
		return 0, false, malformed("%.100q bits", text)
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
