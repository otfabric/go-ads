// SPDX-License-Identifier: MIT

package adscodec

import (
	"cmp"
	"slices"
	"strings"
	"unicode"
)

// A device chooses the names in its table, and one name can be needed for
// every element of a large array. So everything that takes longer for a longer
// name, or for an enumeration with more of them, is done once, in NewTypes.

// resolved is what a type name stands for.
type resolved struct {
	pointer    bool // an address: nothing else counts then
	elementary bool // an elementary type or a string, which is value
	platform   platform
	value      valueType
	entry      int // in the table, or -1
	ranged     bool
	bounds     subrange // of a subrange
}

// platform tells the names of integers that are as wide as an address.
type platform uint8

const (
	platformNone platform = iota
	platformUnsigned
	platformSigned
)

func (t *Types) resolve(name string) resolved {
	if t != nil {
		if r, ok := t.names[name]; ok {
			return r
		}
	}
	r := resolved{pointer: isPointer(name), entry: -1}
	if v, err := lookup(name); err == nil {
		r.elementary, r.value = true, v
	}
	if i, ok := t.find(name); ok {
		r.entry = i
	}
	r.bounds, r.ranged = subrangeOf(name)
	switch strings.TrimLeft(strings.ToUpper(name), "_") {
	case "UXINT", "XWORD":
		r.platform = platformUnsigned
	case "XINT":
		r.platform = platformSigned
	}
	return r
}

// under returns the type that an entry stands for, when it is an alias, a
// subrange or an enumeration.
func (t *Types) under(i int) (string, bool) { return t.list[i].Type, t.alias[i] }

// index fills names, alias and enums.
func (t *Types) index() {
	t.names, t.enums, t.alias = map[string]resolved{}, map[int]enumIndex{}, make([]bool, len(t.list))
	t.encodings, t.memberEncodings = make([]encoding, len(t.list)), make([][]encoding, len(t.list))
	add := func(name string) {
		if _, ok := t.names[name]; !ok {
			t.names[name] = t.resolve(name)
		}
	}
	for i := range t.list {
		e := &t.list[i]
		add(e.Name)
		add(e.Type)
		t.encodings[i] = encodingOf(e.Attributes, e.Flags&TypeFlagAttributes != 0)
		for _, m := range e.Members {
			add(m.Type)
			t.memberEncodings[i] = append(t.memberEncodings[i], encodingOf(m.Attributes, m.Flags&TypeFlagAttributes != 0))
		}
		for _, m := range e.Methods {
			add(m.ReturnType)
			for _, p := range m.Parameters {
				add(p.Type)
			}
		}
		t.alias[i] = e.Type != "" && !strings.EqualFold(e.Type, e.Name) && !t.names[e.Name].pointer
		if len(e.Enum) > 0 {
			t.enums[i] = newEnumIndex(e.Enum)
		}
	}
}

// enumIndex has the places of the names of an enumeration in three orders.
// Names that are equal in an order stay in that of the table, so a search finds
// the first of them.
type enumIndex struct {
	byValue, byName, byFold []uint32
	folded                  []string // the names, as fold returns them, in the order of byFold
}

func newEnumIndex(list []EnumValue) enumIndex {
	keys := make([]struct {
		neg  bool
		abs  uint64
		fold string
	}, len(list))
	for i, e := range list {
		k := &keys[i]
		k.neg, k.abs, _ = toInteger(e.Value)
		k.fold = fold(e.Name)
	}
	order := func(compare func(a, b uint32) int) []uint32 {
		places := make([]uint32, len(list))
		for i := range places {
			places[i] = uint32(i)
		}
		slices.SortFunc(places, func(a, b uint32) int { return cmp.Or(compare(a, b), cmp.Compare(a, b)) })
		return places
	}
	x := enumIndex{
		byValue: order(func(a, b uint32) int { return compareInteger(keys[a].neg, keys[a].abs, keys[b].neg, keys[b].abs) }),
		byName:  order(func(a, b uint32) int { return strings.Compare(list[a].Name, list[b].Name) }),
		byFold:  order(func(a, b uint32) int { return strings.Compare(keys[a].fold, keys[b].fold) }),
		folded:  make([]string, len(list)),
	}
	for i, place := range x.byFold {
		x.folded[i] = keys[place].fold
	}
	return x
}

// compareInteger gives any fixed order in which only equal integers are equal.
func compareInteger(aNeg bool, a uint64, bNeg bool, b uint64) int {
	switch {
	case aNeg == bNeg:
		return cmp.Compare(a, b)
	case aNeg:
		return -1
	}
	return 1
}

func (t *Types) enumName(i int, neg bool, abs uint64) (string, bool) {
	list, order := t.list[i].Enum, t.enums[i].byValue
	at, ok := slices.BinarySearchFunc(order, abs, func(place uint32, abs uint64) int {
		n, a, _ := toInteger(list[place].Value)
		return compareInteger(n, a, neg, abs)
	})
	if !ok {
		return "", false
	}
	return list[order[at]].Name, true
}

func (t *Types) enumValue(i int, name string) (any, bool) {
	list, x := t.list[i].Enum, t.enums[i]
	at, ok := slices.BinarySearchFunc(x.byName, name, func(place uint32, name string) int {
		return strings.Compare(list[place].Name, name)
	})
	if ok {
		return list[x.byName[at]].Value, true
	}
	if at, ok = slices.BinarySearch(x.folded, fold(name)); ok {
		return list[x.byFold[at]].Value, true
	}
	return nil, false
}

// fold returns the same text for exactly the names that [strings.EqualFold]
// takes for equal.
func fold(s string) string {
	return strings.Map(func(r rune) rune {
		least := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			least = min(least, f)
		}
		return least
	}, s)
}
