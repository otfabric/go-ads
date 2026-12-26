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
