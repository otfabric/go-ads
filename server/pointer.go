// SPDX-License-Identifier: MIT

package server

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/otfabric/go-ads/adscodec"
)

// pointerBase is the address of the first byte of the symbols. It is not 0, which points to
// nothing, and all of maxMemory behind it fits a pointer of 32 bits.
const pointerBase = 0x10000

// SetPointer makes a pointer or a reference point to a symbol, or to a part of one. An empty
// target makes it point to nothing. The type of name has to say what it points to, such as
// "POINTER TO INT", and target needs at least the bytes of that.
//
// A client then reaches the target by the name of the pointer with a "^", such as
// "Main.p^.speed", and that of a reference by the name of the reference. Both have the type,
// the size and the address of the target. The client may write there what it may write at the
// target itself.
//
// What the pointer holds is an address that has a meaning for this server only. The server
// follows what is in the pointer when a client asks for the name: a client that may write the
// pointer can make it point to other symbols. A handle stays with the target that it was
// opened for. Before the first call of SetPointer, no pointer is followed.
func (s *Server) SetPointer(name, target string) error {
	t := &s.table
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.pointLocked(name, target)
}

func (t *table) pointLocked(name, target string) error {
	fail := func(err error) error { return fmt.Errorf("%w %q: %w", ErrSymbol, name, err) }
	at, ok := t.pointer(name)
	if !ok {
		return fail(errors.New("not found"))
	}
	typ, _, ok := t.pointsTo(at.Type)
	size, err := t.types.SizeOf(typ)
	if !ok || err != nil || at.Size != 4 && at.Size != 8 {
		return fail(fmt.Errorf("%s is no pointer to a type with a known size", at.Type))
	}
	address := uint64(0)
	if target != "" {
		to, ok := t.findLocked(target)
		switch r := to.region(); {
		case !ok:
			return fail(fmt.Errorf("the target %q: not found", target))
		case r.mask != 0:
			return fail(fmt.Errorf("the target %q is a bit, which has no address", target))
		case int64(size) > int64(r.size):
			return fail(fmt.Errorf("the target %q has %d bytes, and %s has %d", target, r.size, typ, size))
		default:
			address = pointerBase + uint64(r.offset)
		}
	}
	t.giveLocked(at.region(), binary.LittleEndian.AppendUint64(nil, address)[:at.Size])
	t.points = true
	if t.targets == nil {
		t.targets = map[string]string{}
	}
	t.targets[strings.ToLower(name)] = target
	return nil
}

// pointer finds the bytes of a pointer or a reference itself, and not of its target.
func (t *table) pointer(name string) (entry, bool) {
	e, _, found := t.steps(name)
	return e, found
}

// pointsTo returns the type behind a pointer or a reference, also when the type has another
// name. A PVOID and an interface do not say what they point to.
func (t *table) pointsTo(typ string) (target string, reference, ok bool) {
	for range 16 { // aliases
		typ = strings.TrimSpace(typ)
		upper := strings.ToUpper(typ)
		if strings.HasPrefix(upper, "POINTER TO ") {
			return strings.TrimSpace(typ[len("POINTER TO "):]), false, true
		}
		if strings.HasPrefix(upper, "REFERENCE TO ") {
			return strings.TrimSpace(typ[len("REFERENCE TO "):]), true, true
		}
		e, found := t.types.Lookup(typ)
		if !found || len(e.Dimensions) != 0 {
			break
		}
		typ = e.Type
	}
	return "", false, false
}

// behind returns what a pointer or a reference points to, with the name that it has there,
// and its shape. ok is false when the bytes in it are no address of a symbol, or too close to
// the end.
func (t *table) behind(e entry, sh *shape, name string) (entry, *shape, bool) {
	r := e.region()
	if !sh.points || r.size != 4 && r.size != 8 {
		return entry{}, nil, false
	}
	to := t.targetOf(sh)
	if to.err != nil {
		return entry{}, nil, false
	}
	var b [8]byte
	copy(b[:], t.mem[r.offset:][:r.size])
	address := binary.LittleEndian.Uint64(b[:])
	if address < pointerBase || address-pointerBase >= uint64(len(t.mem)) || uint64(to.size) > uint64(len(t.mem))-(address-pointerBase) {
		return entry{}, nil, false
	}
	at := entry{Symbol: adscodec.Symbol{Name: name, Type: sh.target, Group: SymbolGroup, Offset: uint32(address - pointerBase), Size: uint32(to.size), DataType: to.id, Flags: to.address}, whole: -1}
	if t.mayWrite(at.region()) != adscodec.CodeOK {
		at.Flags |= adscodec.SymbolFlagReadOnly
	}
	return at, to, true
}

// follow finds a name that leads over pointers or references. followed is false when it does
// not, or only to a reference that points to nothing: then the name is that of its bytes.
func (t *table) follow(name string) (e entry, followed, found bool) {
	e, sh, followed, found := t.stepsShape(name)
	if found && sh.reference {
		if to, _, ok := t.behind(e, sh, e.Name); ok {
			return to, true, true
		}
	}
	return e, followed, found
}

// steps goes from the longest symbol that a name begins with to the part that it names, one
// step for each member, element or "^".
func (t *table) steps(name string) (e entry, followed, found bool) {
	e, _, followed, found = t.stepsShape(name)
	return e, followed, found
}

// stepsShape is steps, with the shape of what it found. A name with more than maxSteps
// steps, or one that follows more than maxPointers pointers and references, is not found:
// each step costs the same, whatever the types are, and so a name costs no more than these
// say.
func (t *table) stepsShape(name string) (e entry, sh *shape, followed, found bool) {
	if len(name) > maxMemberName {
		return entry{}, nil, false, false
	}
	rest := ""
	if i, end, ok := t.symbolIn(name, ".[^", true); ok {
		e, rest, found = t.entries[i], name[end:], true
		sh = t.shapeOf(e.Type)
	}
	if !found || rest == "" {
		return e, sh, followed, found
	}
	// The name grows with each step. It is put together once, at the end: a step that
	// copied what the ones before made would cost the more the longer the name is.
	var full strings.Builder
	full.Grow(len(e.Name) + len(rest))
	full.WriteString(e.Name)
	steps, pointers := maxSteps, maxPointers
	point := func() {
		if pointers--; pointers < 0 {
			found = false
			return
		}
		e, sh, found = t.behind(e, sh, "")
	}
	for found && rest != "" && full.Len() <= math.MaxUint16 {
		if rest[0] == '^' {
			followed, rest = true, rest[1:]
			if steps--; sh.reference || steps < 0 {
				return entry{}, nil, true, false // a reference has no "^"
			}
			full.WriteByte('^')
			point()
			continue
		}
		if sh.reference {
			followed = true
			if point(); !found {
				break
			}
		}
		n := strings.IndexByte(rest, ']') + 1
		if rest[0] == '.' || n == 0 {
			if n = strings.IndexAny(rest[1:], ".[^") + 1; n == 0 {
				n = len(rest)
			}
		}
		var r relation
		e, sh, r = t.walkShape(e, sh, rest[:n], &steps, &full)
		found, rest = r == inside, rest[n:]
	}
	if found = found && full.Len() <= math.MaxUint16; found {
		e.Name = full.String()
	}
	return e, sh, followed, found
}
