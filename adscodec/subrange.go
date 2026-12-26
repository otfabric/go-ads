// SPDX-License-Identifier: MIT

package adscodec

import (
	"fmt"
	"strconv"
	"strings"
)

// integer is any number that a PLC integer can have.
type integer struct {
	neg bool
	abs uint64
}

func (i integer) less(j integer) bool {
	switch {
	case i.neg != j.neg:
		return i.neg
	case i.neg:
		return i.abs > j.abs
	}
	return i.abs < j.abs
}

// subrange has the bounds of a type such as "INT (1..5)". Only its name has them.
type subrange struct {
	low, high integer
	known     bool // the bounds are numbers
}

// subrangeOf reads the bounds in the name of a type. ok is false for any other
// type: no name that a program gives a type has a bracket.
func subrangeOf(name string) (r subrange, ok bool) {
	_, bounds, ok := strings.Cut(strings.TrimSpace(name), "(")
	if !ok || strings.Contains(name, "[") { // the elements of an array have a type of their own
		return subrange{}, false
	}
	low, high, ok := strings.Cut(strings.TrimSuffix(bounds, ")"), "..")
	if !ok {
		return subrange{}, false
	}
	var lowOK, highOK bool
	r.low, lowOK = parseInteger(low)
	r.high, highOK = parseInteger(high)
	r.known = lowOK && highOK && strings.HasSuffix(bounds, ")")
	return r, true
}

func parseInteger(s string) (integer, bool) {
	digits, neg := strings.CutPrefix(strings.TrimSpace(s), "-")
	n, err := strconv.ParseUint(digits, 10, 64)
	return integer{neg && n > 0, n}, err == nil
}

// holds checks a value before it is written. The device is not known to do it.
func (r subrange) holds(typ string, v any) error {
	if !r.known {
		return unsupported("the bounds of %q are not known", typ)
	}
	neg, abs, ok := toInteger(v)
	if i := (integer{neg, abs}); ok && (i.less(r.low) || r.high.less(i)) {
		return fmt.Errorf("%w: %v is outside %s", ErrValue, v, typ)
	}
	return nil // what is no integer is refused where it is converted
}
