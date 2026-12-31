// SPDX-License-Identifier: MIT

package server

import (
	"fmt"
	"slices"
	"strings"

	"github.com/otfabric/go-ads/adscodec"
)

// stream is the value of a VARIANT, in the form that clients read and write under the name
// of the symbol with a "$". The mutex of the table guards the value.
type stream struct {
	name       string // of the symbol
	value      []byte
	refusal    adscodec.ReturnCode // for a write; CodeOK when clients may write
	unreadable adscodec.ReturnCode // for a read; CodeOK when clients can read it
	set        uint64              // how often the application has set the value
}

// refusalOf returns the code for a write to a symbol.
func refusalOf(writable bool, refusal adscodec.ReturnCode) adscodec.ReturnCode {
	if writable {
		return adscodec.CodeOK
	}
	return refusal
}

// SetVariant sets the value of a symbol that is a VARIANT, writable or not. A symbol is one
// when its type is [adscodec.VariantType], which [Server.AddTypes] has to have. It is empty
// at first. A client reads and writes the value under a name of its own. A member or an
// element that is a VARIANT has a value from the first call of SetVariant for it, and a
// client can write that when it can write the member. The bytes of the
// symbol itself would be an address on a PLC: a client cannot write them, and they do not
// change with the value.
func (s *Server) SetVariant(name string, value adscodec.Variant) error {
	t := &s.table
	t.mu.Lock()
	defer t.mu.Unlock()
	key := strings.ToLower(name)
	v, ok := t.streams[key]
	if !ok {
		e, found := t.member(name)
		if !found || !t.types.IsVariant(e.Type) {
			return fmt.Errorf("%w %q: no VARIANT with that name", ErrSymbol, name)
		}
		v = &stream{name: name, refusal: t.mayWrite(e.region()), unreadable: t.refusesRead(e.region())}
	}
	b, err := t.types.EncodeVariant(value)
	if err == nil && len(b) > t.frame/2 {
		err = fmt.Errorf("%d bytes are too large for a frame", len(b))
	}
	if err != nil {
		return fmt.Errorf("%w %q: %w", ErrSymbol, name, err)
	}
	v.value = b
	v.set++
	if !ok {
		if t.streams == nil {
			t.streams = map[string]*stream{}
		}
		t.streams[key] = v
		longer(&t.longest.symbol, adscodec.VariantName(name))
	}
	return nil
}

// Variant returns the value of a symbol that is a VARIANT. A client can have written bytes
// that are no value of their type, or more than [adscodec.TypeLimits] allows: then it fails.
func (s *Server) Variant(name string) (adscodec.Variant, error) {
	t := &s.table
	t.mu.RLock()
	defer t.mu.RUnlock()
	v, ok := t.streams[strings.ToLower(name)]
	if !ok {
		return adscodec.Variant{}, fmt.Errorf("%w %q: no VARIANT with that name", ErrSymbol, name)
	}
	return t.types.DecodeVariant(v.value)
}

// stream finds the value of a VARIANT by its name on the wire, in lower case.
func (t *table) stream(lower string) (*stream, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	symbol, ok := strings.CutSuffix(lower, adscodec.VariantName(""))
	v := t.streams[symbol]
	return v, ok && v != nil
}

func (t *table) readStream(v *stream, length uint32) outcome {
	t.mu.RLock()
	defer t.mu.RUnlock()
	value, code := v.value[:min(uint64(len(v.value)), uint64(length))], v.unreadable // replaced, and never changed
	return outcome{size: len(value), add: func(b []byte) ([]byte, adscodec.ReturnCode) {
		if code != adscodec.CodeOK {
			return b, code
		}
		return append(b, value...), code
	}}
}

// writeStream takes what a client sent, when it has the size of a type that there is. It
// does not convert the value, which can take many times the memory. asked is the count of the
// values of the application when it was asked, or nil: a newer one of its own stays.
func (t *table) writeStream(v *stream, data []byte, asked *uint64) adscodec.ReturnCode {
	t.mu.Lock()
	defer t.mu.Unlock()
	code := t.streamTakes(v, data)
	if code == adscodec.CodeOK && (asked == nil || *asked == v.set) {
		v.value = slices.Clone(data)
	}
	return code
}

// streamTakes returns CodeOK when a client may write data to the value of a VARIANT.
func (t *table) streamTakes(v *stream, data []byte) adscodec.ReturnCode {
	if v.refusal != adscodec.CodeOK {
		return v.refusal
	}
	if len(data) > t.frame/2 {
		return adscodec.CodeInvalidSize
	}
	if err := t.types.CheckVariant(data); err != nil {
		return adscodec.CodeInvalidData
	}
	return adscodec.CodeOK
}
