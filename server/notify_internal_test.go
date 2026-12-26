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

// When others have the memory, a sample first sends what waits, and is put off
// when that is not enough.
func TestSampleWithoutMemory(t *testing.T) {
	s, err := New(ams.Addr{Port: 851}, WithLimits(Limits{Memory: 4096}))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddSymbol(Symbol{Name: "x", Type: "INT"}); err != nil {
		t.Fatal(err)
	}
	sub := &subscription{handle: 1, reg: region{0, 2}, cyclic: true, delay: time.Hour}
	c := &conn{s: s, ctx: t.Context(), out: make(chan outFrame, 2), subs: map[uint32]*subscription{1: sub}, batches: map[ams.Addr]*batch{}}
	c.sample(sub, time.Now())
	others := 4096 - s.memory.Load()
	if !s.reserve(others) {
		t.Fatal("no memory for others")
	}
	c.sample(sub, time.Now()) // the frame of the first takes less than the sample did, and not little enough
	if len(c.out) != 1 || s.stats.delayed.Load() != 1 || len(c.batches) != 0 || c.held != 0 {
		t.Errorf("%d frames, %d samples put off, %d batches, %d bytes", len(c.out), s.stats.delayed.Load(), len(c.batches), c.held)
	}
}

// A look at a large value that did not change leaves the batches alone.
func TestLargeUnchanged(t *testing.T) {
	s, err := New(ams.Addr{Port: 851})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddSymbol(Symbol{Name: "x", Type: "BLOB", Size: batchMemory}); err != nil {
		t.Fatal(err)
	}
	small := &subscription{handle: 1, reg: region{0, 2}, cyclic: true, delay: time.Hour}
	large := &subscription{handle: 2, reg: region{0, batchMemory}, delay: time.Hour, last: make([]byte, batchMemory)}
	c := &conn{s: s, ctx: t.Context(), out: make(chan outFrame, 2), subs: map[uint32]*subscription{1: small, 2: large}, batches: map[ams.Addr]*batch{}}
	c.sample(small, time.Now())
	c.sample(large, time.Now())
	if len(c.out) != 0 || len(c.batches) != 1 || c.held != heldOverhead+2 {
		t.Errorf("%d frames, %d batches, %d bytes", len(c.out), len(c.batches), c.held)
	}
}

// A sample that fills a batch does not wait, and neither do those before it.
func TestLargeSample(t *testing.T) {
	s, err := New(ams.Addr{Port: 851})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddSymbol(Symbol{Name: "x", Type: "BLOB", Size: 2 * batchSize}); err != nil {
		t.Fatal(err)
	}
	small := &subscription{handle: 1, reg: region{0, 2}, cyclic: true, delay: time.Hour}
	large := &subscription{handle: 2, reg: region{0, 2 * batchSize}, cyclic: true, delay: time.Hour}
	c := &conn{s: s, ctx: t.Context(), out: make(chan outFrame, 2), subs: map[uint32]*subscription{1: small, 2: large}, batches: map[ams.Addr]*batch{}}
	c.sample(small, time.Now())
	c.sample(large, time.Now())
	if len(c.out) != 2 || len(c.batches) != 0 || c.held != 0 {
		t.Fatalf("%d frames, %d batches, %d bytes", len(c.out), len(c.batches), c.held)
	}
	if first, second := <-c.out, <-c.out; len(first.b) > 200 || len(second.b) < 2*batchSize {
		t.Errorf("frames of %d and %d bytes", len(first.b), len(second.b))
	}
}
