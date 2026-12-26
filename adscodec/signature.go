// SPDX-License-Identifier: MIT

package adscodec

import (
	"fmt"
	"strings"
)

// Flags that say that a value is an address or contains one. The names are
// those of AdsDataTypeFlags in Beckhoff.TwinCAT.Ads, the numbers those of
// ads-client; see docs/STANDARDS.md.
const typeFlagsAddress = 1<<2 | // ReferenceTo
	1<<3 | // MethodDeref
	1<<10 | // TComInterfacePtr
	1<<23 | // PlcPointerType
	1<<27 // ContainsOnlineChangePtrRef

// typeFlagsValue are the flags that a value of a method may have. They say
// nothing about what its bytes mean. Any other is refused, also one that nobody
// knows yet.
const typeFlagsValue = TypeFlagDataType | TypeFlagDataItem | TypeFlagGUID | TypeFlagAttributes | TypeFlagEnum |
	1<<8 | // Persistent
	1<<16 | // Aligned
	1<<18 | // SoftwareProtectionLevels
	1<<19 | // IgnorePersist
	1<<21 | // PersistantDatatype
	1<<22 | // InitOnReset
	1<<24 | // RefactorInfo
	1<<29 // ExtendedEnumInfos

// typeFlagsLost announce data that [DataType] does not keep, and that can change
// what the bytes of a value mean or whether they may be written: a copy mask, the
// type behind an address, and more flags.
const typeFlagsLost = TypeFlagCopyMask | 1<<28 | 1<<31

// symbolFlagMethodDeref is ADS_SYMBOL_FLAGS.MethodDeref of ads-client. AdsDef.h
// does not have it.
const symbolFlagMethodDeref uint32 = 1 << 7

const symbolFlagsAddress = SymbolFlagReference | SymbolFlagInterfacePointer | symbolFlagMethodDeref

// signature checks the descriptions behind a type, on every level, before a
// value of it is made or written. That a value of zeros can be converted does
// not show that it is safe. All paths use it:
//
//   - [Types.Encode] refuses what is an address, by its name or by a flag, and an
//     elementary type that the table describes as something else
//   - [Types.MethodCodec] is strict. It also refuses what is not described down
//     to its elementary types, what contradicts itself, and every flag that is
//     not known to be harmless
type signature struct {
	*Types
	strict bool
	seen   map[int]described // the entries that were checked
}

func (t *Types) signature(strict bool) *signature {
	return &signature{t, strict, map[int]described{}}
}

// described is what a type turned out to be.
type described struct {
	id     uint32 // ADS data type ID of what it is made of; idOther for a structure
	memory int64  // of a value when it is decoded, at most
}

// idOther is the data type ID of everything without one of its own. TwinCAT also
// has it for aliases of elementary types.
const idOther = 65

// maxMemory is where the estimates stop: more than any limit.
const maxMemory = 1 << 40

func atMost(n int64) int64 { return min(n, maxMemory) }

// refers checks the data type ID of something that refers to a type.
func (d described) refers(id uint32, typ string) error {
	if id != 0 && id != idOther && id != d.id {
		return unsupported("the data type %d for %s, which has %d", id, typ, d.id)
	}
	return nil
}

func (s *signature) flags(flags uint32) error {
	bad := flags & typeFlagsAddress
	if s.strict {
		bad = flags &^ typeFlagsValue
	}
	if bad != 0 {
		return unsupported("flagged as an address, or with a flag of unknown effect: %#x", bad)
	}
	return nil
}

// value checks what refers to a type: a parameter, a member, an element, an
// alias. id and size are what that says about it.
func (s *signature) value(typ string, id uint32, size uint64, level int) (described, error) {
	d, err := s.named(typ, size, level)
	if err == nil && s.strict {
		err = d.refers(id, typ)
	}
	return d, err
}

func (s *signature) named(typ string, size uint64, level int) (described, error) {
	r := s.resolve(typ)
	if r.pointer {
		return described{}, unsupported("%s is an address", typ)
	}
	if level > s.depthLimit() {
		return described{}, fmt.Errorf("%w: %q nests too deeply", ErrTypeLimit, typ)
	}
	if r.entry >= 0 {
		e := &s.list[r.entry]
		if s.Types.flags(r.entry)&TypeFlagMethods != 0 {
			return described{}, unsupported("%s is a function block: it has methods", e.Name)
		}
		if err := s.flags(s.Types.flags(r.entry)); err != nil {
			return described{}, fmt.Errorf("%s: %w", e.Name, err)
		}
		if s.strict && uint64(e.Size) != size {
			return described{}, unsupported("%d bytes, but %s has %d", size, e.Name, e.Size)
		}
	}
	switch {
	case r.elementary:
		if s.strict && uint64(r.value.size) != size {
			return described{}, unsupported("%s with %d bytes", typ, size)
		}
		if r.entry >= 0 {
			if err := s.elementary(r.entry, r.value, level); err != nil {
				return described{}, err
			}
		}
		return elementaryValue(r.value), nil
	case r.entry < 0 && s.strict:
		return described{}, unsupported("the table does not describe %q", typ)
	case r.entry < 0:
		return described{}, nil // its data type ID has to do
	}
	if d, ok := s.seen[r.entry]; ok {
		return d, nil
	}
	d, err := s.entry(r.entry, level)
	if err != nil {
		return described{}, fmt.Errorf("%s: %w", typ, err)
	}
	s.seen[r.entry] = d
	return d, nil
}

// elementary checks the entry of an elementary type, and what is under it.
func (s *signature) elementary(i int, v valueType, level int) error {
	if _, ok := s.seen[i]; ok {
		return nil
	}
	e := &s.list[i]
	if err := plain(e, v); err != nil {
		return err
	}
	if under, ok := s.under(i); ok {
		if _, err := s.named(under, uint64(e.Size), level+1); err != nil {
			return fmt.Errorf("%s: %w", e.Name, err)
		}
	}
	s.seen[i] = elementaryValue(v)
	return nil
}

// CheckElementary reports an entry of an elementary type, such as DINT, that
// says that the type is something else: another type, or one of another size.
// [Types.Encode] refuses such a type. BOOL as a BYTE is right: TwinCAT has it so.
func (t *Types) CheckElementary() error {
	if t == nil {
		return nil
	}
	for i := range t.list {
		if r := t.resolve(t.list[i].Name); r.elementary {
			if err := plain(&t.list[i], r.value); err != nil {
				return err
			}
		}
	}
	return nil
}

// plain checks the entry of an elementary type. The name says what the type is,
// and the entry must not say something else.
func plain(e *DataType, v valueType) error {
	if uint64(e.Size) != uint64(v.size) {
		return unsupported("the table describes %s with %d bytes", e.Name, e.Size)
	}
	if len(e.Dimensions)+len(e.Members)+len(e.Enum) > 0 {
		return unsupported("the table describes %s as another type", e.Name)
	}
	if err := (described{id: v.id}).refers(e.DataType, e.Name); err != nil {
		return err
	}
	if e.Type == "" {
		return nil
	}
	under, err := lookup(e.Type)
	// TwinCAT has BOOL as a BYTE: see the recorded table.
	if err != nil || under != v && (v.id != elementary["BOOL"].id || under != elementary["BYTE"]) {
		return unsupported("the table describes %s as %s", e.Name, e.Type)
	}
	return nil
}

func (s *signature) entry(i, level int) (described, error) {
	e := &s.list[i]
	under, alias := s.under(i)
	var d described
	var err error
	switch {
	case s.strict && len(e.Dimensions) > 0 && len(e.Members) > 0:
		return d, unsupported("it is an array and a structure")
	case len(e.Dimensions) > 0:
		return s.array(e, uint64(e.Size), level)
	case len(e.Members) > 0:
		d, err = s.members(i, level)
	case alias:
		d, err = s.value(under, e.DataType, uint64(e.Size), level+1)
	case e.Size == 0:
		d = described{idOther, structureMemory(0)}
	default:
		name, ok := native(s.resolve(e.Name).platform, e.DataType, int(min(e.Size, maxSize)))
		if !ok {
			return d, unsupported("nothing describes its %d bytes", e.Size)
		}
		var v valueType
		v, err = lookup(name)
		d = elementaryValue(v)
	}
	if err != nil || !s.strict {
		return d, err
	}
	if len(e.Enum) > 0 {
		if _, ok := e.enumType(); !ok {
			return d, unsupported("an enumeration with the data type %d", e.DataType)
		}
	}
	return d, d.refers(e.DataType, e.Name)
}

// array checks an entry or a member that has dimensions. The data type ID is
// that of an element.
func (s *signature) array(a *DataType, size uint64, level int) (described, error) {
	if !s.strict {
		return s.value(a.Type, a.DataType, 0, level+1)
	}
	if size > maxSize {
		return described{}, fmt.Errorf("%w: %d bytes", ErrTypeLimit, size)
	}
	n, each, err := elements(a.Dimensions, int(size))
	if err != nil {
		return described{}, err
	}
	if n == 0 {
		return described{}, unsupported("an array without elements")
	}
	one, err := s.value(a.Type, a.DataType, uint64(each), level+1)
	if err != nil {
		return described{}, err
	}
	total, slices := int64(0), int64(1) // slices has at most n
	for _, d := range a.Dimensions {
		total += slices * (24 + 16*int64(d.Length))
		slices *= int64(d.Length)
	}
	return described{one.id, atMost(total + int64(n)*one.memory)}, nil
}

func (s *signature) members(i, level int) (described, error) {
	e := &s.list[i]
	if err := s.complete(i); err != nil {
		return described{}, err
	}
	total := structureMemory(len(e.Members))
	for n := range e.Members {
		m := &e.Members[n]
		d, err := s.member(e, m, level)
		if err != nil {
			return described{}, fmt.Errorf("%s: %w", m.Name, err)
		}
		total = atMost(total + d.memory)
	}
	return described{idOther, total}, nil
}

func (s *signature) member(e, m *DataType, level int) (described, error) {
	if !m.inline() {
		return described{}, unsupported("it is not in the bytes of %s", e.Name)
	}
	if err := s.flags(m.Flags &^ TypeFlagBitValues); err != nil {
		return described{}, err
	}
	switch {
	case s.strict && len(m.Members)+len(m.Methods)+len(m.Enum) > 0:
		return described{}, unsupported("the member describes its type itself")
	case m.Flags&TypeFlagBitValues != 0: // whatever its type is: a bit is a bit
		return described{}, nil
	case s.arrayMember(m):
		return s.array(m, uint64(m.Size), level)
	}
	return s.value(m.Type, m.DataType, uint64(m.Size), level+1)
}

// AddressFlags returns the flags of a symbol that is item, when the table says
// with a flag that item is an address: SymbolFlagReference,
// SymbolFlagInterfacePointer, or a bit that Beckhoff's header does not name. item
// is a member, or DataType{Type: name} for a type by its name. The flags are
// those of item and of every type that it stands for. An address without a flag
// of its own for symbols, such as a pointer, gives SymbolFlagReference. The name of a
// type, such as "POINTER TO INT", gives no flag.
func (t *Types) AddressFlags(item DataType) uint32 {
	flags, name := item.Flags, item.Type
	for range t.depthLimit() {
		i, ok := t.find(name)
		if !ok {
			break
		}
		e := &t.list[i]
		flags |= t.flags(i)
		if len(e.Dimensions)+len(e.Members) > 0 {
			break
		}
		if name, ok = t.under(i); !ok {
			break
		}
	}
	out := uint32(0)
	for _, f := range [][2]uint32{{1 << 2, SymbolFlagReference}, {1 << 3, symbolFlagMethodDeref}, {1 << 10, SymbolFlagInterfacePointer}, {1 << 23, SymbolFlagReference}, {1 << 27, SymbolFlagReference}} {
		if flags&f[0] != 0 {
			out |= f[1]
		}
	}
	return out
}

// EncodeSymbol converts a value for a symbol, as [Types.Encode] does for its
// type, and reads the attribute TcEncoding of the symbol. It also refuses a symbol
// whose own flags say that it is an address: its type does not show that, when it is
// a member of a structure.
func (t *Types) EncodeSymbol(s Symbol, v any) ([]byte, error) {
	if s.Flags&symbolFlagsAddress != 0 {
		return nil, unsupported("%s is flagged as an address: %#x", s.Name, s.Flags&symbolFlagsAddress)
	}
	b, err := t.encode(s.Type, s.encoding(), v)
	if err == nil && uint64(len(b)) != uint64(s.Size) {
		return nil, unsupported("%s has %d bytes, its type %s has %d", s.Name, s.Size, s.Type, len(b))
	}
	return b, err
}

// structureMemory is that of a map with n members, without their values.
func structureMemory(n int) int64 {
	if n <= 8 {
		return 400
	}
	return 800 + 100*int64(n)
}

// elementaryValue is an elementary value in an interface.
func elementaryValue(v valueType) described {
	switch v.kind {
	case kindString: // up to two bytes of UTF-8 for one of Latin-1
		return described{v.id, 32 + 2*int64(v.size)}
	case kindWString: // UTF-16, the runes and the string
		return described{v.id, 64 + 5*int64(v.size)}
	}
	return described{v.id, 16} // 8, rounded up
}

// MethodAddress returns the name that a device knows a method by: that of the
// instance, "#" and that of the method. "#" is reserved for that. When one of
// the names is empty, or has a "#" or a zero byte in it, the result could stand
// for something else: [ErrMalformed].
func MethodAddress(instance, method string) (string, error) {
	for _, name := range []string{instance, method} {
		if strings.TrimSpace(name) == "" || strings.ContainsAny(name, "#\x00") {
			return "", malformed("%q is not the name of an instance or a method", name)
		}
	}
	return instance + "#" + method, nil
}

// SplitMethodAddress is the opposite of [MethodAddress], and as strict.
func SplitMethodAddress(address string) (instance, method string, err error) {
	instance, method, _ = strings.Cut(address, "#")
	if _, err := MethodAddress(instance, method); err != nil {
		return "", "", err
	}
	return instance, method, nil
}
