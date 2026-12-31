// SPDX-License-Identifier: MIT

package server

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/otfabric/go-ads/adscodec"
)

// Unreadable are symbols that clients cannot read, with the code that a read gets: see
// [Server.SetUnreadable].
type Unreadable struct {
	Code  adscodec.ReturnCode
	Names []string
}

// SetUnreadable says that clients cannot read some symbols now, for an application that does
// not know their values: those of another device that does not answer, for one. A name is that
// of a symbol or of a part of one, as for [Server.SetValue]. code is what a read gets, such as
// [adscodec.CodeNotReady]: an error of a device (0x701 to 0x73F) that
// [adscodec.ReturnCode.Documented] knows. With [adscodec.CodeOK] the symbols can be read
// again. All names are taken, or none.
//
// It is about the bytes. A read by address, handle or name, or of a bit, gets the code when it
// has one of these bytes in it: so does that of a whole structure with one such member. In a
// sum it is the code of the item, and the others are read; the form without return codes
// (0xF080 with the offset 0) fails as a whole. Where two calls are about the same bytes, the
// later one counts. Writes are not refused, and a value that is set or written does not make a
// symbol readable: set the value first, and then CodeOK. [Server.OnlineChange] keeps the code
// with the value of a symbol, and [Server.Restart] where the value is kept. For the new symbols
// of these there is [Program].Unreadable: a call after them leaves clients a moment to read the
// start value.
//
// A subscription stays. With its next cycle a client that has a value gets one sample without
// data, as for a value that is gone, and then nothing until the symbol can be read. After that
// it gets the value, also when it is the one of before. A new subscription is accepted, and
// begins with the first value that there is. Not every client goes on with a subscription
// after a sample without data: see LIMITATIONS.md.
//
// A symbol of [Server.HandleSymbol] is not found: its handler refuses a read itself.
func (s *Server) SetUnreadable(code adscodec.ReturnCode, names ...string) error {
	t := &s.table
	t.together.Lock() // the samples and the sums of one moment have one state
	defer t.together.Unlock()
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.setUnreadableLocked(Unreadable{code, names})
}

func (t *table) setUnreadableLocked(u Unreadable) error {
	spans, err := t.spansOf(u)
	if err != nil {
		return err
	}
	t.unreadable = withSpans(t.unreadable, merged(spans), u.Code)
	for _, name := range u.Names {
		for _, v := range t.appendStreams(nil, name) {
			v.unreadable = u.Code
		}
	}
	return nil
}

// spansOf checks the code and the names, and returns where the symbols are.
func (t *table) spansOf(u Unreadable) ([]span, error) {
	if u.Code != adscodec.CodeOK && !deviceError(u.Code) {
		return nil, fmt.Errorf("ads: the code %#x for a read: want a documented error of a device", uint32(u.Code))
	}
	spans := make([]span, len(u.Names))
	for i, name := range u.Names {
		e, ok := t.findLocked(name)
		if !ok {
			return nil, fmt.Errorf("%w %q: not found", ErrSymbol, name)
		}
		spans[i].from, spans[i].to = e.bits()
	}
	return spans, nil
}

// deviceError reports whether a code is one that a device can refuse a symbol with.
func deviceError(code adscodec.ReturnCode) bool {
	return code > 0x700 && code < 0x740 && code.Documented()
}

// unreadable is a span of the memory that clients cannot read, and the code for it.
type unreadable struct {
	span
	code adscodec.ReturnCode
}

// merged sorts spans and joins those that touch.
func merged(spans []span) []span {
	slices.SortFunc(spans, func(a, b span) int { return cmp.Compare(a.from, b.from) })
	out := spans[:0]
	for _, s := range spans {
		if n := len(out); n > 0 && s.from <= out[n-1].to {
			out[n-1].to = max(out[n-1].to, s.to)
			continue
		}
		out = append(out, s)
	}
	return out
}

// withSpans gives spans, which are merged, another code. The result is in order, and no two
// of it have a bit in common.
func withSpans(old []unreadable, spans []span, code adscodec.ReturnCode) []unreadable {
	out := make([]unreadable, 0, len(old)+2*len(spans))
	next := 0
	for _, o := range old {
		for next < len(spans) && spans[next].to <= o.from {
			next++
		}
		for _, s := range spans[next:] { // what is left of o
			if s.from >= o.to {
				break
			}
			if o.from < s.from {
				out = append(out, unreadable{span{o.from, s.from}, o.code})
			}
			o.from = s.to
		}
		if o.from < o.to {
			out = append(out, o)
		}
	}
	if code == adscodec.CodeOK {
		return out
	}
	for _, s := range spans {
		out = append(out, unreadable{s, code})
	}
	inOrder(out)
	return out
}

func inOrder(all []unreadable) {
	slices.SortFunc(all, func(a, b unreadable) int { return cmp.Compare(a.from, b.from) })
}

// unreadableFrom returns the index of the first span that ends behind a bit.
func (p *plc) unreadableFrom(bit uint64) int {
	i, _ := slices.BinarySearchFunc(p.unreadable, bit, func(u unreadable, at uint64) int {
		if u.to <= at {
			return -1
		}
		return 1
	})
	return i
}

// refusesRead returns the code for a read of a region, or CodeOK. The caller has the lock.
func (p *plc) refusesRead(r region) adscodec.ReturnCode {
	if r.area != 0 || r.size == 0 || len(p.unreadable) == 0 {
		return adscodec.CodeOK
	}
	from, to := r.span()
	if i := p.unreadableFrom(from); i < len(p.unreadable) && p.unreadable[i].from < to {
		return p.unreadable[i].code
	}
	return adscodec.CodeOK
}

// readable reports whether clients can read a region of the symbols now.
func (t *table) readable(r region) bool {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.programOf(r).refusesRead(r) == adscodec.CodeOK
}

// programOf returns the program that a region belongs to, which can be one that was replaced.
func (t *table) programOf(r region) *plc {
	if r.of != nil {
		return r.of
	}
	return t.plc
}

// readTo is appendTo for a client: b stays as it is when it cannot read the region.
func (t *table) readTo(b []byte, r region) ([]byte, adscodec.ReturnCode) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if code := t.programOf(r).refusesRead(r); code != adscodec.CodeOK {
		return b, code
	}
	return t.appendLocked(b, r), adscodec.CodeOK
}

// appendStreams appends the values of the VARIANTs in a symbol or a part of one.
func (p *plc) appendStreams(to []*stream, name string) []*stream {
	key := strings.ToLower(name)
	for of, v := range p.streams {
		if rest, ok := strings.CutPrefix(of, key); ok && (rest == "" || rest[0] == '.' || rest[0] == '[') {
			to = append(to, v)
		}
	}
	return to
}

// appendUnreadable appends what a symbol has of the spans, at the place of the same symbol in
// another program.
func (p *plc) appendUnreadable(to []unreadable, was, now *entry) []unreadable {
	a, b := was.bits()
	at, _ := now.bits()
	for _, u := range p.unreadable[p.unreadableFrom(a):] {
		if u.from >= b {
			break
		}
		from, end := max(u.from, a), min(u.to, b)
		to = append(to, unreadable{span{at + from - a, at + end - a}, u.code})
	}
	return to
}
