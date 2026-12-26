// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"testing"
	"time"

	"github.com/otfabric/go-ads/ams"
)

// When the connection ends while a batch is queued, write can have emptied the
// queue before: the batch gives back its memory all the same.
func TestFlushAfterEnd(t *testing.T) {
	s, err := New(ams.Addr{Port: 851})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddSymbol(Symbol{Name: "x", Type: "INT"}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	sub := &subscription{handle: 1, reg: region{0, 2}, cyclic: true, delay: time.Second}
	c := &conn{s: s, ctx: ctx, out: make(chan outFrame, 1), subs: map[uint32]*subscription{1: sub}, batches: map[ams.Addr]*batch{}}
	before := s.memory.Load()
	c.sample(sub, time.Now())
	if held := s.memory.Load() - before; held != heldOverhead+2 {
		t.Errorf("a sample takes %d bytes", held)
	}
	c.flush(sub.client)
	if s.memory.Load() != before || len(c.out) != 0 || len(c.batches) != 0 {
		t.Errorf("%d bytes left, %d frames, %d batches", s.memory.Load()-before, len(c.out), len(c.batches))
	}
}

// What a client chooses, the delay and any number of addresses, does not decide how
// much memory its samples take: neither while it has subscriptions nor after.
func TestBatchMemory(t *testing.T) {
	s, err := New(ams.Addr{Port: 851})
	if err != nil {
		t.Fatal(err)
	}
	const size = 4000
	if err := s.AddSymbol(Symbol{Name: "x", Type: "BLOB", Size: size}); err != nil {
		t.Fatal(err)
	}
	c := &conn{s: s, ctx: t.Context(), out: make(chan outFrame, 1000), subs: map[uint32]*subscription{}, batches: map[ams.Addr]*batch{}}
	before := s.memory.Load()
	const count = 300
	for i := range uint32(count) {
		sub := &subscription{handle: i + 1, client: ams.Addr{Port: uint16(i)}, reg: region{0, size}, cyclic: true, delay: time.Hour}
		c.subs[sub.handle] = sub
		c.sample(sub, time.Now())
		if c.held > batchMemory {
			t.Fatalf("%d bytes after %d samples", c.held, i+1)
		}
	}
	sent := len(c.out)
	if sent == 0 || sent+len(c.batches) != count {
		t.Errorf("%d frames and %d batches", sent, len(c.batches))
	}
	for len(c.out) > 0 {
		s.memory.Add(-(<-c.out).reserved)
	}
	for handle, sub := range c.subs {
		c.unsubscribe(handle, sub.client)
	}
	if len(c.batches) != 0 || c.held != 0 || s.memory.Load() != before {
		t.Errorf("%d batches, %d bytes, %d more in all", len(c.batches), c.held, s.memory.Load()-before)
	}
}

// The end of one subscription leaves the samples of the others in the batch.
func TestUnsubscribeInBatch(t *testing.T) {
	s, err := New(ams.Addr{Port: 851})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddSymbol(Symbol{Name: "x", Type: "INT"}); err != nil {
		t.Fatal(err)
	}
	one := &subscription{handle: 1, reg: region{0, 2}, cyclic: true, delay: time.Hour}
	two := &subscription{handle: 2, reg: region{0, 2}, cyclic: true, delay: time.Hour}
	c := &conn{s: s, ctx: t.Context(), out: make(chan outFrame, 1), subs: map[uint32]*subscription{1: one, 2: two}, batches: map[ams.Addr]*batch{}}
	for range 3 {
		c.sample(one, time.Now())
		c.sample(two, time.Now())
	}
	c.unsubscribe(1, one.client)
	b := c.batches[two.client]
	if b == nil || len(b.samples) != 3 || b.size != 3*b.samples[0].size() || b.samples[0].sub != two || c.held != 3*(heldOverhead+2) {
		t.Errorf("%+v, %d bytes", b, c.held)
	}
}
