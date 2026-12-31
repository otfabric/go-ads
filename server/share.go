// SPDX-License-Identifier: MIT

package server

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"math/bits"
	"slices"
	"strings"

	"github.com/otfabric/go-ads/adscodec"
)

// relation is what the types say about a name that begins with that of a symbol.
type relation uint8

const (
	inside      relation = iota // it is a part, with a place in the symbol
	elsewhere                   // it has bytes of its own: static, a property, or behind an address
	contradicts                 // the type has no such part
	undescribed                 // the table does not have the type
)

// why explains a relation for which a symbol is refused.
func (r relation) why(whole entry) error {
	if r == undescribed {
		return fmt.Errorf("it is a part of %s, and the type %s is not described: where it is there is not known", whole.Name, whole.Type)
	}
	return fmt.Errorf("the type %s of %s has no such part", whole.Type, whole.Name)
}

// prefixes calls yield with each beginning of a name that can be that of a symbol which has
// the name as a part, the longest first.
func prefixes(name string, yield func(end int) bool) {
	if len(name) > maxMemberName {
		return
	}
	for end := len(name) - 1; end > 0; end-- {
		if (name[end] == '.' || name[end] == '[') && !yield(end) {
			return
		}
	}
}

// partOf returns the place of a symbol in another one, or false when it has bytes of its own.
func (t *table) partOf(whole entry, e entry) (region, uint32, bool, error) {
	at, r := t.walk(whole, e.Name[len(whole.Name):])
	switch {
	case r == elsewhere, r == contradicts && strings.HasSuffix(whole.Name, "^") && e.Name[len(whole.Name)] == '[':
		// The type of what is behind a pointer often has one element, and there are more.
		return region{}, 0, false, nil
	case r != inside:
		return region{}, 0, false, r.why(whole)
	case !strings.EqualFold(at.Type, e.Type) || at.Size != e.Size:
		return region{}, 0, false, fmt.Errorf("%s with %d bytes, but in %s it is %s with %d", e.Type, e.Size, whole.Name, at.Type, at.Size)
	}
	return at.region(), at.Flags &^ (e.Flags | adscodec.SymbolFlagReadOnly | adscodec.SymbolFlagPersistent), true, nil
}

// addLocked adds symbols, or none of them. One that is a part of another symbol, of the list
// or from before, has its bytes there: both names are the same variable, as in a PLC.
func (t *table) addLocked(list []Symbol) error {
	first := len(t.entries)
	entries, upload := t.entries, t.upload // what follows them is not in use
	byName := make(map[string]int, len(list))
	at := func(key string) (int, bool) {
		i, ok := byName[key]
		if !ok {
			i, ok = t.byName[key]
		}
		return i, ok
	}
	fail := func(name string, err error) error { return fmt.Errorf("%w %q: %w", ErrSymbol, name, err) }
	for _, sym := range list {
		e, err := t.entry(sym)
		if err != nil {
			return fail(sym.Name, err)
		}
		key := strings.ToLower(sym.Name)
		if _, ok := at(key); ok || t.supplied[key] != nil {
			return fail(sym.Name, errors.New("exists"))
		}
		if upload, err = t.page.AppendSymbol(upload, e.Symbol); err != nil {
			return fail(sym.Name, err)
		}
		if len(upload) > t.frame/2 {
			return fail(sym.Name, errors.New("the symbol table is too large for a frame"))
		}
		byName[key] = len(entries)
		entries = append(entries, e)
	}
	wholeOf := func(name string) int {
		whole := -1
		key := strings.ToLower(name)
		prefixes(key, func(end int) bool {
			i, ok := at(key[:end])
			if ok {
				whole = i
			}
			return !ok
		})
		return whole
	}

	// Which ones have bytes of their own: these get them in the order of the list.
	place := make([]region, len(list)) // in the whole
	mem, owners := uint64(len(t.mem)), t.owners
	for i := first; i < len(entries); i++ {
		e := &entries[i]
		if e.whole = wholeOf(e.Name); e.whole >= 0 {
			whole := entries[e.whole]
			whole.Group, whole.Offset = SymbolGroup, 0
			r, more, shared, err := t.partOf(whole, *e)
			if err != nil {
				return fail(e.Name, err)
			}
			if place[i-first], e.inherited = r, more; !shared {
				e.whole = -1
			}
		}
		if e.whole >= 0 {
			continue
		}
		e.Offset = uint32(mem)
		if mem += uint64(e.Size); mem > maxMemory {
			return fail(e.Name, errors.New("the symbols are too large"))
		}
		owners = append(owners, i)
	}
	moved, err := t.keepLocked(entries, first, byName, wholeOf)
	if err != nil {
		return err
	}

	// A whole has a shorter name than its parts, so it has its place before them.
	order := make([]int, len(list))
	for i := range order {
		order[i] = first + i
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(len(entries[a].Name), len(entries[b].Name)) })
	for _, i := range order {
		e := &entries[i]
		if e.whole < 0 {
			continue
		}
		r, whole := place[i-first], entries[e.whole]
		e.inherited |= whole.inherited
		e.Flags |= e.inherited
		if e.Offset = whole.Offset + r.offset; r.mask != 0 {
			at, _ := adscodec.Address{Group: SymbolGroup, Offset: e.Offset}.Bit(bits.TrailingZeros8(r.mask)) // maxMemory leaves room for it
			e.Group, e.Offset = at.Group, at.Offset
		}
	}
	upload = t.upload // again, now with the addresses
	for _, e := range entries[first:] {
		upload, _ = t.page.AppendSymbol(upload, e.Symbol)
	}

	implied, served, err := t.impliedTypes(t.types, t.typeUpload, entries)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrSymbol, err)
	}
	before := t.symbols
	t.symbols = symbols{entries, owners, upload}
	if t.byName == nil {
		t.byName, t.parts = map[string]int{}, map[int][]int{}
	}
	maps.Copy(t.byName, byName)
	for key, i := range byName {
		t.names.add(key, i)
	}
	if err := t.methodsHoldLocked(); err != nil {
		for key := range byName {
			delete(t.byName, key)
			t.names.remove(key)
		}
		t.symbols = before
		return fmt.Errorf("%w: %w", ErrSymbol, err)
	}
	t.implied, t.typeServed = implied, served
	for i, whole := range moved {
		e := &entries[i]
		t.parts[e.whole] = slices.DeleteFunc(t.parts[e.whole], func(k int) bool { return k == i })
		t.parts[whole], e.whole = append(t.parts[whole], i), whole
	}
	for key, i := range byName {
		longer(&t.longest.symbol, key)
		t.beginsLocked(key)
		if w := entries[i].whole; w >= 0 {
			t.parts[w] = append(t.parts[w], i)
		}
	}
	t.mem = append(t.mem, make([]byte, mem-uint64(len(t.mem)))...)
	for i, sym := range list {
		e := &entries[first+i]
		if t.types.IsVariant(e.Type) {
			if t.streams == nil {
				t.streams = map[string]*stream{}
			}
			empty, _ := t.types.EncodeVariant(adscodec.Variant{})
			longer(&t.longest.symbol, adscodec.VariantName(e.Name))
			t.streams[strings.ToLower(e.Name)] = &stream{name: e.Name, value: empty, refusal: refusalOf(sym.Writable, e.refusal)}
			e.writable = false // the address, not the value
		}
		if sym.Data != nil {
			t.giveLocked(e.region(), sym.Data)
		}
	}
	return nil
}

// keepLocked refuses a list of which something from before would become a part: that has
// other bytes, and clients may know their address. It returns the entries that have a new one
// between them and their whole, with that one: they keep their bytes.
func (t *table) keepLocked(entries []entry, first int, added map[string]int, wholeOf func(string) int) (map[int]int, error) {
	found := false
	for key := range added {
		found = found || t.begins[key]
	}
	if !found {
		return nil, nil
	}
	moved := map[int]int{}
	old := slices.Clone(entries[:first])
	for _, v := range t.supplied {
		old = append(old, v.entry)
	}
	for k, e := range old {
		i := wholeOf(e.Name)
		if i < first {
			continue
		}
		whole := entries[i]
		if e.whole >= 0 && whole.whole >= 0 {
			moved[k] = i
		} else if _, r := t.walk(whole, e.Name[len(whole.Name):]); r != elsewhere {
			return nil, fmt.Errorf("%w %q: %s exists with bytes of its own, and would be a part of it: add both together, or this one first", ErrSymbol, whole.Name, e.Name)
		}
	}
	return moved, nil
}

// beginsLocked remembers what a name begins with, in lower case. It can have more than is
// in use.
func (t *table) beginsLocked(key string) {
	if t.begins == nil {
		t.begins = map[string]bool{}
	}
	prefixes(key, func(end int) bool {
		t.begins[key[:end]] = true
		return true
	})
}

// writable returns CodeOK when clients may write to the bits from one to another, and
// otherwise the code that the symbol has for it. The innermost symbol decides about each:
// a member that is read-only stops a write to its structure, with its code and before that
// of the structure, and one that is writable can be written in a structure that is not.
func (t *table) writable(i int, from, to uint64) adscodec.ReturnCode {
	type span struct{ from, to uint64 }
	var inner []span
	for _, k := range t.parts[i] {
		a, b := t.entries[k].bits()
		if a, b = max(a, from), min(b, to); a >= b {
			continue
		}
		if code := t.writable(k, a, b); code != adscodec.CodeOK {
			return code
		}
		inner = append(inner, span{a, b})
	}
	if t.entries[i].writable {
		return adscodec.CodeOK
	}
	slices.SortFunc(inner, func(x, y span) int { return cmp.Compare(x.from, y.from) })
	for _, s := range inner {
		if s.from > from {
			break
		}
		from = max(from, s.to)
	}
	if from >= to {
		return adscodec.CodeOK
	}
	return t.entries[i].refusal
}

// bits returns where a symbol begins and ends.
func (e *entry) bits() (from, to uint64) {
	if e.Group == adscodec.GroupMemoryBit {
		return uint64(e.Offset), uint64(e.Offset) + 1
	}
	return 8 * uint64(e.Offset), 8 * (uint64(e.Offset) + uint64(e.Size))
}
