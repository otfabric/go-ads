// SPDX-License-Identifier: MIT

package client

import (
	"context"
	"errors"
	"sync"
)

// programState is what a client has seen of the PLC program of one device. All type
// tables of the device share it, so that a change found with one of them counts for
// every table that was read before.
type programState struct {
	mu    sync.Mutex
	state uint64 // one more with each change that was seen
	news  uint64 // one more with each record below
	last  Revision
	known bool // last is from this state
}

func (d *Device) program() *programState {
	p, ok := d.c.programs.Load(d.addr)
	if !ok {
		p, _ = d.c.programs.LoadOrStore(d.addr, new(programState))
	}
	return p.(*programState)
}

func (p *programState) now() uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.state
}

// changed records that something from this state is of no use any more. It does
// nothing when a later state is known.
func (p *programState) changed(state uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.state == state {
		p.state, p.news, p.known = p.state+1, p.news+1, false
	}
}

// begin is called before a revision is asked for. saw wants what it returns.
func (p *programState) begin() (state, news uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.state, p.news
}

// saw records a revision and returns the state that it is from. When it differs
// from one that was recorded since begin, nothing tells which of them is the later
// one: ok is false, and the caller has to ask again. With force it is a change.
func (p *programState) saw(news uint64, r Revision, force bool) (state uint64, ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case p.known && p.last == r:
		return p.state, true
	case p.news != news && !force:
		return 0, false
	case p.known:
		p.state++
	}
	p.last, p.known, p.news = r, true, p.news+1
	return p.state, true
}

// observe reads the revision and records it.
func (d *Device) observe(ctx context.Context) (Revision, uint64, error) {
	p := d.program()
	for try := 1; ; try++ {
		state, news := p.begin()
		r, err := d.revision(ctx)
		if err != nil {
			if err := stale(err); errors.Is(err, ErrStaleTypes) {
				p.changed(state)
			}
			return Revision{}, 0, err
		}
		if state, ok := p.saw(news, r, try == 3); ok {
			return r, state, nil
		}
	}
}
