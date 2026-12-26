// SPDX-License-Identifier: MIT

package adscodec

import (
	"fmt"
	"slices"
	"strings"
)

// An entry with members and the name of a type under it extends that type. A
// device may list the members of the derived type only; offsets count from the
// start of the whole. Beckhoff does not document which it does.

// heirs puts the members of the types that a type extends in front of its own.
type heirs struct {
	*Types
	state   []uint8 // 0: not seen
	members [][]DataType
	left    int // what it may still add; see weight
}

const (
	heirInProgress = 1
	heirDone       = 2
)

func (t *Types) inherit() error {
	h := heirs{t, make([]uint8, len(t.list)), make([][]DataType, len(t.list)), t.limits.Values}
	for i := range t.list {
		if _, err := h.all(i, 1); err != nil {
			return err
		}
	}
	return nil
}

// all returns the members of an entry with those that it inherits.
func (h *heirs) all(i, level int) ([]DataType, error) {
	e := &h.list[i]
	switch {
	case h.state[i] == heirDone:
		return h.members[i], nil
	case h.state[i] == heirInProgress:
		return nil, malformed("type %q contains itself", e.Name)
	case level > h.limits.Depth:
		return nil, fmt.Errorf("%w: %q extends more than %d types", ErrTypeLimit, e.Name, h.limits.Depth)
	}
	h.state[i] = heirInProgress
	list, err := h.extend(i, e, level)
	h.state[i], h.members[i] = heirDone, list
	return list, err
}

func (h *heirs) extend(i int, e *DataType, level int) ([]DataType, error) {
	if e.Type == "" || len(e.Dimensions) > 0 || strings.EqualFold(e.Type, e.Name) || isPointer(e.Name) || isPointer(e.Type) {
		return e.Members, nil
	}
	if _, err := lookup(e.Type); err == nil {
		return e.Members, nil // it has none
	}
	base, ok := h.find(e.Type)
	if !ok {
		if len(e.Members) > 0 {
			h.missing[i] = e.Type
		}
		return e.Members, nil
	}
	list, err := h.all(base, level+1)
	if err != nil {
		return nil, err
	}
	if name, ok := h.missing[base]; ok {
		h.missing[i] = name
	}
	h.bases[i] = base
	h.inherited[i] = (h.list[base].Flags | h.inherited[base]) & (typeFlagsAddress | TypeFlagMethods)
	if len(e.Members) == 0 { // an alias, or a type that adds nothing: its base describes it
		return list, nil
	}
	if !includes(e.Members, list) {
		for i := range list {
			h.left -= weight(&list[i])
		}
		if h.left < 0 {
			return nil, fmt.Errorf("%w: %q inherits too many members", ErrTypeLimit, e.Name)
		}
		e.Members = slices.Concat(list, e.Members)
	}
	return e.Members, nil
}

// weight is how many things a member holds. Every heir has them again, and a few
// bytes in the table of a device can stand for many of them.
func weight(m *DataType) int {
	n := 1 + (len(m.Type)+len(m.Name))/64 + len(m.Attributes) + len(m.Dimensions) + len(m.Enum)
	for i := range m.Members {
		n += weight(&m.Members[i])
	}
	for i := range m.Methods {
		n++
		for _, p := range m.Methods[i].Parameters {
			n += 1 + len(p.Attributes)
		}
	}
	return n
}

// flags returns those of an entry, with what its bases say about the bytes that it
// has from them: that there is an address, or that it is a function block.
func (t *Types) flags(i int) uint32 { return t.list[i].Flags | t.inherited[i] }

// includes tells whether a device has listed the inherited members already.
func includes(list, inherited []DataType) bool {
	if len(inherited) > len(list) {
		return false
	}
	at := make(map[string]uint32, len(list))
	for _, m := range list {
		at[m.Name] = m.Offset
	}
	for _, m := range inherited {
		if offset, ok := at[m.Name]; !ok || offset != m.Offset {
			return false
		}
	}
	return true
}

// complete reports a type with members that the table does not describe.
func (t *Types) complete(i int) error {
	if base, ok := t.missing[i]; ok {
		return unsupported("%s extends %s, which the table does not describe", t.list[i].Name, base)
	}
	return nil
}
