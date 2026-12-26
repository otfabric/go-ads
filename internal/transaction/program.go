// SPDX-License-Identifier: MIT

package transaction

import (
	"errors"
	"slices"
	"sync"
)

// ErrStopped means that the program does not run, so nothing answers.
var ErrStopped = errors.New("transaction: the program is stopped")

// Config describes a [Program]. The functions are called with the program
// locked, and must not call it.
type Config struct {
	Schema   Schema
	Revision Revision
	Size     int // of the encoded values, in bytes

	Records  int // that a generation holds
	Reserved int // of these, only for Cancel
	Previous int // generations that ended and are kept for Status

	// NewGeneration returns a generation that was never used before, also not
	// before a restart, or false when it cannot show that. The program then
	// accepts no transactions, and asks again in each cycle.
	NewGeneration func() (Generation, bool)
	// Check tells whether all values are acceptable.
	Check func(values []byte) bool
	// Assign takes over all values. On a device nothing in it can fail. When it
	// returns false, nobody knows what was assigned: the program stops, and the
	// transaction never becomes StateApplied.
	Assign func(values []byte) bool
}

// Program is the part of a PLC program that has transactions. Submit, Status,
// Cancel and Describe are its methods, Cycle is a cycle of the task that owns
// the variables. It is safe for concurrent use.
//
// Its lock stands for what the runtime has to provide: admitting a request,
// deciding it and changing the generation exclude each other.
type Program struct {
	cfg Config

	mu       sync.Mutex
	running  bool
	revision Revision
	current  generation
	previous []generation // the latest last
	closing  bool

	// interrupt, for tests, stops the program right before and right after the
	// values of a transaction are assigned.
	interrupt func() bool
}

type generation struct {
	name    Generation // zero: none
	records map[ID]*entry
	// queue has the pending records, the oldest first: all work that was
	// admitted and not decided. A cancellation waits as a mark on its record.
	queue []*entry
	// applying is set from before the first assignment until the state is
	// final. After a restart it tells that values can have been assigned.
	applying *entry
}

type entry struct {
	Record
	values []byte // while pending
}

// NewProgram returns a program that runs, with no records.
func NewProgram(cfg Config) (*Program, error) {
	if cfg.Size < 0 || cfg.Reserved < 0 || cfg.Records <= cfg.Reserved || cfg.Previous < 0 {
		return nil, errors.New("transaction: a size or number of records is not valid")
	}
	if cfg.NewGeneration == nil || cfg.Check == nil || cfg.Assign == nil {
		return nil, errors.New("transaction: a function is missing")
	}
	p := &Program{cfg: cfg, running: true, revision: cfg.Revision}
	p.renew()
	return p, nil
}

// Describe tells what the program offers.
func (p *Program) Describe() (Description, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.running {
		return Description{}, ErrStopped
	}
	d := Description{Version: Version, Schema: p.cfg.Schema, Generation: p.current.name, Closing: p.closing, Records: p.cfg.Records}
	if d.Generation != (Generation{}) {
		d.FreeForCancel = p.cfg.Records - len(p.current.records)
		d.FreeForSubmit = max(0, d.FreeForCancel-p.cfg.Reserved)
	}
	return d, nil
}

// Submit hands over a transaction. It never applies anything itself. One with
// another revision gets a record that is rejected already, so that it stays
// rejected when the program returns to that revision.
func (p *Program) Submit(id Identity, values []byte) (Reply, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if reply, done, err := p.admit(id); done {
		return reply, err
	}
	full := len(p.current.records) >= p.cfg.Records-p.cfg.Reserved
	switch {
	case len(values) != p.cfg.Size:
		return Reply{Answer: RefusedSchema}, nil
	case p.closing:
		return Reply{Answer: RefusedClosing}, nil
	case full:
		return Reply{Answer: RefusedFull}, nil
	case id.Revision != p.revision: // last, because it makes a record
		return Reply{Answer: AnswerRecord, Record: p.add(id, StateRejected, ReasonRevision).Record}, nil
	}
	e := p.add(id, StatePending, 0)
	e.values = slices.Clone(values)
	p.current.queue = append(p.current.queue, e)
	return Reply{Answer: AnswerRecord, Record: e.Record}, nil
}

// Cancel makes sure that the transaction is not applied from now on, unless it
// was before. While the record is pending the task decides, in its next cycle.
//
// The revision of the program does not matter: an old transaction can be
// cancelled after an online change.
func (p *Program) Cancel(id Identity) (Reply, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if reply, done, err := p.admit(id); done {
		if reply.Answer == AnswerRecord && reply.Record.State == StatePending {
			e := p.current.records[id.ID]
			e.CancelRequested = true
			reply.Record = e.Record
		}
		return reply, err
	}
	if len(p.current.records) >= p.cfg.Records {
		return Reply{Answer: RefusedFull}, nil
	}
	return Reply{Answer: AnswerRecord, Record: p.add(id, StateCancelled, 0).Record}, nil
}

// admit answers a request that is refused, or that has a record already. The
// record comes first: a refusal below it says that there is none.
func (p *Program) admit(id Identity) (Reply, bool, error) {
	switch {
	case !p.running:
		return Reply{}, true, ErrStopped
	case p.current.name == Generation{}:
		return Reply{Answer: RefusedNoGeneration}, true, nil
	case id.Generation != p.current.name:
		return Reply{Answer: RefusedGeneration}, true, nil
	}
	if e, ok := p.current.records[id.ID]; ok {
		return e.answer(id), true, nil
	}
	switch {
	case id.Version != Version:
		return Reply{Answer: RefusedVersion}, true, nil
	case id.Schema != p.cfg.Schema:
		return Reply{Answer: RefusedSchema}, true, nil
	}
	return Reply{}, false, nil
}

// answer returns the record to whoever has the complete identity.
func (e *entry) answer(id Identity) Reply {
	if e.Identity != id {
		return Reply{Answer: RefusedOther, Record: e.Record}
	}
	return Reply{Answer: AnswerRecord, Record: e.Record}
}

func (p *Program) add(id Identity, state State, reason Reason) *entry {
	e := &entry{Record: Record{Identity: id, State: state, Reason: reason}}
	p.current.records[id.ID] = e
	return e
}

// Status returns the record of a transaction, also from a generation that
// ended and is still kept.
func (p *Program) Status(id Identity) (Reply, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.running {
		return Reply{}, ErrStopped
	}
	for _, g := range append(slices.Clone(p.previous), p.current) {
		if g.name != id.Generation {
			continue
		}
		if e, ok := g.records[id.ID]; ok {
			return e.answer(id), nil
		}
	}
	switch p.current.name {
	case Generation{}:
		return Reply{Answer: RefusedNoGeneration}, nil
	case id.Generation:
		return Reply{Answer: AnswerNoRecord}, nil
	}
	return Reply{Answer: RefusedGeneration}, nil
}

// EndGeneration stops accepting new transactions. The first cycle in which no
// admitted work is left begins a new generation.
func (p *Program) EndGeneration() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closing = p.running && p.current.name != Generation{}
}

// Cycle runs the task that owns the variables once. Only here a pending record
// gets its final state, so cancelling and applying exclude each other. A cycle
// decides all cancellations and then at most one other transaction.
func (p *Program) Cycle() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.running {
		return
	}
	if p.current.name == (Generation{}) {
		p.renew()
		return
	}
	g := &p.current
	g.queue = slices.DeleteFunc(g.queue, func(e *entry) bool {
		if e.CancelRequested {
			e.decide(StateCancelled, 0)
		}
		return e.State.Final()
	})
	if len(g.queue) > 0 {
		if !p.apply(g.queue[0]) {
			p.running = false
			return
		}
		g.queue = slices.Delete(g.queue, 0, 1)
	}
	if p.closing && len(g.queue) == 0 {
		p.renew()
	}
}

// apply decides one transaction. It returns false when the program was stopped
// in the middle.
func (p *Program) apply(e *entry) bool {
	switch {
	case e.Revision != p.revision:
		e.decide(StateRejected, ReasonRevision)
		return true
	case !p.cfg.Check(e.values):
		e.decide(StateRejected, ReasonValues)
		return true
	}
	p.current.applying = e
	if p.interrupted() || !p.cfg.Assign(e.values) || p.interrupted() {
		return false
	}
	e.decide(StateApplied, 0)
	p.current.applying = nil
	return true
}

func (p *Program) interrupted() bool { return p.interrupt != nil && p.interrupt() }

func (e *entry) decide(s State, r Reason) {
	e.State, e.Reason, e.CancelRequested, e.values = s, r, false, nil
}

// renew ends the current generation, whose work is all decided, and begins a
// new one. Without a new one the current one stays closed.
func (p *Program) renew() {
	name, ok := p.cfg.NewGeneration()
	if !ok || name == (Generation{}) || name == p.current.name ||
		slices.ContainsFunc(p.previous, func(g generation) bool { return g.name == name }) {
		return
	}
	p.retire()
	p.current = generation{name: name, records: map[ID]*entry{}}
	p.closing = false
}

// retire keeps the records of the current generation for Status only.
func (p *Program) retire() {
	if p.current.name != (Generation{}) {
		p.previous = append(p.previous, p.current)
		p.previous = slices.Delete(p.previous, 0, max(0, len(p.previous)-p.cfg.Previous))
	}
	p.current = generation{}
	p.closing = false
}

// forget drops all records, and the generation with them.
func (p *Program) forget() {
	p.current, p.previous, p.closing = generation{}, nil, false
	p.renew()
}

// OnlineChange gives the running program another revision. kept is false when
// the change initialized the memory of the records again.
func (p *Program) OnlineChange(r Revision, kept bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.running {
		return
	}
	p.revision = r
	if !kept {
		p.forget()
	}
}

// Stop ends the program between two cycles, as a crash or a power failure does.
func (p *Program) Stop() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.running = false
}

// Restart starts the program again. kept tells that the records are those of
// the moment it stopped; it is false when they are gone or older than that.
func (p *Program) Restart(r Revision, kept bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.running, p.revision = true, r
	if !kept {
		p.forget()
		return
	}
	for _, e := range p.current.queue {
		if e != p.current.applying {
			e.decide(StateRejected, ReasonRestart)
		}
	}
	p.current.queue = nil
	if e := p.current.applying; e != nil {
		// Nobody knows how much was assigned. Without its record, and in a
		// generation that ended, the outcome is unknown.
		delete(p.current.records, e.ID)
		p.current.applying = nil
		p.retire()
		p.renew()
	}
}
