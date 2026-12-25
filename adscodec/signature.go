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

// signature checks the types of the values of a method: everything about them is
// in the table, nothing contradicts itself, and nothing is an address. It looks
// at the descriptions. That a value of zeros can be converted does not show it.
type signature struct {
	*Types
	memory map[int]int64 // of each entry that was checked
}

// maxMemory is where the estimates stop: more than any limit.
const maxMemory = 1 << 40

func atMost(n int64) int64 { return min(n, maxMemory) }

func fitsID(id uint32, v valueType) bool {
	// 65 is "a type without an ID of its own". TwinCAT has it for aliases too.
	return id == 0 || id == 65 || id == v.id
}

// value checks one value, and returns how much memory it takes when it is
// decoded, at most.
func (s *signature) value(typ string, id uint32, size uint64, level int) (int64, error) {
	r := s.resolve(typ)
	if r.pointer {
		return 0, unsupported("%s is an address", typ)
	}
	if level > s.depthLimit() {
		return 0, fmt.Errorf("%w: %q nests too deeply", ErrTypeLimit, typ)
	}
	if r.entry < 0 && !r.elementary {
		return 0, unsupported("the table does not describe %q", typ)
	}
	if r.entry >= 0 {
		e := &s.list[r.entry]
		if e.Flags&TypeFlagMethods != 0 {
			return 0, unsupported("%s is a function block: it has methods", e.Name)
		}
		if bad := e.Flags &^ typeFlagsValue; bad != 0 {
			return 0, unsupported("%s has the flags %#x", e.Name, bad)
		}
		if uint64(e.Size) != size {
			return 0, unsupported("%d bytes, but %s has %d", size, e.Name, e.Size)
		}
	}
	if r.elementary {
		if uint64(r.value.size) != size || !fitsID(id, r.value) {
			return 0, unsupported("%s with %d bytes and the data type %d", typ, size, id)
		}
		if r.entry >= 0 {
			if err := plain(&s.list[r.entry], r.value); err != nil {
				return 0, err
			}
		}
		return elementaryMemory(r.value), nil
	}
	if n, ok := s.memory[r.entry]; ok {
		return n, nil
	}
	n, err := s.entry(r.entry, level)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", typ, err)
	}
	s.memory[r.entry] = n
	return n, nil
}

// plain checks the entry of an elementary type. The name says what the type is,
// and the entry must not say something else.
func plain(e *DataType, v valueType) error {
	if len(e.Dimensions)+len(e.Members)+len(e.Enum) > 0 || !fitsID(e.DataType, v) {
		return unsupported("the table describes %s as another type", e.Name)
	}
	if e.Type != "" {
		if under, err := lookup(e.Type); err != nil || under.size != v.size {
			return unsupported("the table describes %s as %s", e.Name, e.Type)
		}
	}
	return nil
}

func (s *signature) entry(i, level int) (int64, error) {
	e := &s.list[i]
	under, alias := s.under(i)
	switch {
	case len(e.Dimensions) > 0 && len(e.Members) > 0:
		return 0, unsupported("it is an array and a structure")
	case len(e.Dimensions) > 0:
		return s.array(e, uint64(e.Size), level)
	case len(e.Members) > 0:
		return s.members(e, level)
	case alias:
		return s.value(under, e.DataType, uint64(e.Size), level+1)
	}
	name, ok := native(s.resolve(e.Name).platform, e.DataType, int(min(e.Size, maxSize)))
	switch {
	case e.Size == 0:
		return structureMemory(0), nil
	case !ok:
		return 0, unsupported("nothing describes its %d bytes", e.Size)
	}
	v, err := lookup(name)
	return elementaryMemory(v), err
}

// array checks an entry or a member that has dimensions.
func (s *signature) array(a *DataType, size uint64, level int) (int64, error) {
	if size > maxSize {
		return 0, fmt.Errorf("%w: %d bytes", ErrTypeLimit, size)
	}
	n, each, err := elements(a.Dimensions, int(size))
	if err != nil {
		return 0, err
	}
	if n == 0 {
		return 0, unsupported("an array without elements")
	}
	one, err := s.value(a.Type, a.DataType, uint64(each), level+1)
	if err != nil {
		return 0, err
	}
	total, slices := int64(0), int64(1) // slices has at most n
	for _, d := range a.Dimensions {
		total += slices * (24 + 16*int64(d.Length))
		slices *= int64(d.Length)
	}
	return atMost(total + int64(n)*one), nil
}

func (s *signature) members(e *DataType, level int) (int64, error) {
	total := structureMemory(len(e.Members))
	for i := range e.Members {
		m := &e.Members[i]
		var n int64
		var err error
		switch bit := m.Flags&TypeFlagBitValues != 0; {
		case !m.inline():
			err = unsupported("it is not in the bytes of %s", e.Name)
		case m.Flags&^(typeFlagsValue|TypeFlagBitValues) != 0:
			err = unsupported("it has the flags %#x", m.Flags&^typeFlagsValue)
		case len(m.Members)+len(m.Methods)+len(m.Enum) > 0:
			err = unsupported("the member describes its type itself")
		case bit: // whatever its type is: a bit is a bit
		case s.arrayMember(m):
			n, err = s.array(m, uint64(m.Size), level)
		default:
			n, err = s.value(m.Type, m.DataType, uint64(m.Size), level+1)
		}
		if err != nil {
			return 0, fmt.Errorf("%s: %w", m.Name, err)
		}
		total = atMost(total + n)
	}
	return total, nil
}

// structureMemory is that of a map with n members, without their values.
func structureMemory(n int) int64 {
	if n <= 8 {
		return 400
	}
	return 800 + 100*int64(n)
}

// elementaryMemory is that of an elementary value in an interface.
func elementaryMemory(v valueType) int64 {
	switch v.kind {
	case kindString: // up to two bytes of UTF-8 for one of Latin-1
		return 32 + 2*int64(v.size)
	case kindWString: // UTF-16, the runes and the string
		return 64 + 5*int64(v.size)
	}
	return 16 // 8, rounded up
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
