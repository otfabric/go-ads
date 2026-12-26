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
		p.state, p.known = p.state+1, false
	}
}

// saw records a revision that the client began to ask for in the state start. It
// returns the state that the revision is from.
func (p *programState) saw(start uint64, r Revision) uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case !p.known || p.last == r:
	case p.state != start:
		return start // a change was seen meanwhile, and r is not from after it
	default:
		p.state++
	}
	p.last, p.known = r, true
	return p.state
}

// observe reads the revision and records it.
func (d *Device) observe(ctx context.Context) (Revision, uint64, error) {
	p := d.program()
	start := p.now()
	r, err := d.revision(ctx)
	if err != nil {
		if err := stale(err); errors.Is(err, ErrStaleTypes) {
			p.changed(start)
		}
		return Revision{}, 0, err
	}
	return r, p.saw(start, r), nil
}
