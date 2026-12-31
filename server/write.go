// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"slices"

	"github.com/otfabric/go-ads/adscodec"
)

// WrittenPart is what a Write of a client has for one symbol.
type WrittenPart struct {
	// Name is that of the symbol, as it was added. Of symbols that share their bytes, it is
	// the one that has the others in it. The value of a VARIANT has the name of
	// [adscodec.VariantName], and Data is all of it then.
	Name string
	// Offset is where Data begins in the symbol, in bytes. It is not 0 when the client
	// writes a member, an element or an address in the middle.
	Offset uint32
	// Mask is the bit of the byte at Offset when the client writes one bit, and 0 for bytes.
	Mask byte
	// Data are the bytes for this place, and 0 or 1 for a bit. They must not be changed.
	Data []byte
}

// WriteHandler decides about a Write of a client to symbols of the memory. r is the request,
// with the group and the offset that the client used, and parts are what it means: one part for
// each symbol, in the order of their addresses. There is more than one only when a client
// writes over the end of a symbol by address.
//
// An error refuses all of it, and the memory stays as it is. The client gets its
// [adscodec.ReturnCode], as from a [Handler].
type WriteHandler func(ctx context.Context, r Request, parts []WrittenPart) error

// HandleWrite sets a function that is asked before the memory takes what a client writes to
// symbols: by address, by handle, a bit, a part of a symbol, and each item of a sum, one after
// the other. nil takes it away, and the memory takes everything that the symbols permit, as it
// does without this function. ask is for an application whose values are those of another
// device, which can refuse one.
//
// It is not asked about a Write that the server refuses itself, such as one to a symbol that is
// not Writable, or about the areas of [Server.AddArea]. A symbol of [Server.HandleSymbol] has
// a handler of its own. What the application sets, with [Server.SetValue] and the like, never
// asks it.
//
// It runs as a [Handler] does: on a goroutine of its own, under the limits and the timeout of
// handlers, and without a lock, so it can call the server. The items of a sum share one
// timeout. Other requests of the client go on meanwhile and read the value of before. When the
// client got a timeout and ask accepts after that, the memory takes the value all the same.
//
// Writes of several clients are asked at the same time, and the memory takes them in the order
// in which they were accepted, as far as the server sees it. What the application sets at the
// same place, from the moment ask is called, stays: it is newer than what the client sent. So
// an application that wants the order of its own calls SetValue before it returns.
//
// When the program is replaced before ask returns, the new one does not take the value, and the
// client gets [adscodec.CodeSymbolVersionInvalid], also when ask accepted.
func (s *Server) HandleWrite(ask WriteHandler) {
	if ask == nil {
		s.asks.Store(nil)
		return
	}
	s.asks.Store(&ask)
}

// question is a Write that the application is asked about.
type question struct {
	region region
	stream *stream // in place of region: the value of a VARIANT
	data   []byte
	given  []region // what the application has set there since
	set    uint64   // the count of the stream when it was asked
}

// asking returns the handler for a Write to symbols of the memory when there is a
// [WriteHandler], and nil for every other Write.
func (c *conn) asking(group, offset uint32) Handler {
	ask := c.s.asks.Load()
	if ask == nil {
		return nil
	}
	kind, inArea := areaOf(group)
	if group == adscodec.GroupValueByHandle {
		if c.application(group, offset, nil) != nil {
			return nil
		}
	} else if !inArea || kind != 0 || group == areaKinds[0].size || c.s.table.noMemory.Load() {
		return nil
	}
	return func(ctx context.Context, r Request) ([]byte, error) {
		if code := c.ask(ctx, *ask, r); code != adscodec.CodeOK {
			return nil, code
		}
		return nil, nil
	}
}

func (c *conn) ask(ctx context.Context, ask WriteHandler, r Request) adscodec.ReturnCode {
	t := &c.s.table
	q := &question{data: r.Data}
	if r.Group == adscodec.GroupValueByHandle {
		q.stream = c.streamByHandle(r.Offset)
	}
	if q.stream == nil {
		var code adscodec.ReturnCode
		if q.region, code, _ = c.written(r.Group, r.Offset, r.Data); code != adscodec.CodeOK {
			return code
		}
	}
	parts, code := t.ask(q)
	if code != adscodec.CodeOK {
		return code
	}
	defer t.asked(q)
	if err := ask(ctx, r, parts); err != nil {
		code, _ := result(nil, err, 0)
		return code
	}
	return t.take(q)
}

// ask says what a question is about, unless the server refuses the Write itself. It is open
// until asked is called.
func (t *table) ask(q *question) ([]WrittenPart, adscodec.ReturnCode) {
	t.mu.Lock()
	defer t.mu.Unlock()
	var parts []WrittenPart
	if q.stream != nil {
		if code := t.streamTakes(q.stream, q.data); code != adscodec.CodeOK {
			return nil, code
		}
		q.set = q.stream.set
		parts = []WrittenPart{{Name: adscodec.VariantName(q.stream.name), Data: q.data}}
	} else {
		r, code := t.takes(q.region, q.data)
		if code != adscodec.CodeOK {
			return nil, code
		}
		q.region = r
		parts = t.partsOf(r, q.data)
	}
	if t.questions == nil {
		t.questions = map[*question]struct{}{}
	}
	t.questions[q] = struct{}{}
	return parts, adscodec.CodeOK
}

func (t *table) asked(q *question) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.questions, q)
}

// take writes what the application has accepted, but for what it has set itself since.
func (t *table) take(q *question) adscodec.ReturnCode {
	if q.stream != nil {
		return t.writeStream(q.stream, q.data, &q.set)
	}
	return t.write(q.region, q.data, q)
}

// giveLocked is setLocked for a value of the application: it goes over what a client has
// sent and the application is asked about.
func (t *table) giveLocked(r region, data []byte) {
	t.setLocked(r, data)
	if r.area != 0 || len(t.questions) == 0 {
		return
	}
	r.of = nil // so that the same place is the same
	from, to := r.span()
	for q := range t.questions {
		a, b := q.region.span()
		if q.stream == nil && a < to && from < b && !slices.Contains(q.given, r) {
			q.given = append(q.given, r)
		}
	}
}

// partsOf splits data for a region between the symbols with bytes of their own.
func (t *table) partsOf(r region, data []byte) (parts []WrittenPart) {
	for _, i := range t.ownersFrom(r) {
		e := &t.entries[i]
		first, end := max(e.Offset, r.offset), min(e.Offset+e.Size, r.offset+r.size)
		if first >= end {
			break
		}
		p := WrittenPart{Name: e.Name, Offset: first - e.Offset, Mask: r.mask, Data: data[first-r.offset : end-r.offset : end-r.offset]}
		if r.mask != 0 {
			p.Data = []byte{0}
			if data[0] != 0 {
				p.Data[0] = 1
			}
		}
		parts = append(parts, p)
	}
	return parts
}
