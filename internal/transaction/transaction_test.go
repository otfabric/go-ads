// SPDX-License-Identifier: MIT

package transaction

import (
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
)

func newProgram(t *testing.T, change func(*Config)) *Program {
	t.Helper()
	n := byte(0)
	cfg := Config{Size: 1, Records: 3, Reserved: 1, Previous: 1,
		NewGeneration: func() (Generation, bool) { n++; return Generation{n}, true },
		Check:         func([]byte) bool { return true }, Assign: func([]byte) bool { return true }}
	if change != nil {
		change(&cfg)
	}
	p, err := NewProgram(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func prepare(t *testing.T, p *Program, values ...byte) *Tracker {
	t.Helper()
	d, err := p.Describe()
	if err != nil {
		t.Fatal(err)
	}
	tr, err := Prepare(d, Schema{}, Revision{}, values)
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

func submit(t *testing.T, p *Program, tr *Tracker, values ...byte) Reply {
	t.Helper()
	if err := tr.Submitting(values); err != nil {
		t.Fatal(err)
	}
	r, err := p.Submit(tr.Identity(), values)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func want[T comparable](t *testing.T, what string, got, want T) {
	t.Helper()
	if got != want {
		t.Errorf("%s: got %v, want %v", what, got, want)
	}
}

func TestNewProgram(t *testing.T) {
	good := Config{Records: 1, NewGeneration: func() (Generation, bool) { return Generation{1}, true },
		Check: func([]byte) bool { return true }, Assign: func([]byte) bool { return true }}
	for name, change := range map[string]func(*Config){
		"size":       func(c *Config) { c.Size = -1 },
		"records":    func(c *Config) { c.Records = 0 },
		"reserved":   func(c *Config) { c.Reserved = 1 },
		"negative":   func(c *Config) { c.Reserved = -1 },
		"previous":   func(c *Config) { c.Previous = -1 },
		"generation": func(c *Config) { c.NewGeneration = nil },
		"check":      func(c *Config) { c.Check = nil },
		"assign":     func(c *Config) { c.Assign = nil },
	} {
		cfg := good
		change(&cfg)
		if _, err := NewProgram(cfg); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if _, err := NewProgram(good); err != nil {
		t.Error(err)
	}
}

func TestPrepare(t *testing.T) {
	d := Description{Schema: Schema{1}, Generation: Generation{1}}
	a, err := Prepare(d, Schema{1}, Revision{OnlineChanges: 2}, []byte{3})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := Prepare(d, Schema{1}, Revision{}, []byte{3})
	if a.Identity().ID == b.Identity().ID || a.Identity().ID == (ID{}) {
		t.Error("the identifiers are not random")
	}
	want(t, "generation", a.Identity().Generation, d.Generation)
	want(t, "digest", a.Identity().Digest, DigestOf([]byte{3}))
	want(t, "revision", a.Identity().Revision.OnlineChanges, 2)

	_, err = Prepare(d, Schema{2}, Revision{}, nil)
	want(t, "schema", errors.Is(err, ErrIncompatible), true)
	d.Version = Version + 1
	_, err = Prepare(d, Schema{1}, Revision{}, nil)
	want(t, "version", errors.Is(err, ErrIncompatible), true)
	_, err = Prepare(Description{}, Schema{}, Revision{}, nil)
	want(t, "generation", errors.Is(err, ErrNoTransactions), true)
}

// The version and the schema belong to the receipt as much as the rest: found
// in review, where a Cancel with another one cancelled the transaction.
func TestCompleteReceipt(t *testing.T) {
	for name, change := range map[string]func(*Identity){
		"version":  func(id *Identity) { id.Version++ },
		"schema":   func(id *Identity) { id.Schema[0]++ },
		"revision": func(id *Identity) { id.Revision.OnlineChanges++ },
		"digest":   func(id *Identity) { id.Digest[0]++ },
	} {
		t.Run(name, func(t *testing.T) {
			p := newProgram(t, nil)
			tr := prepare(t, p, 1)
			submit(t, p, tr, 1)
			other := tr.Identity()
			change(&other)
			r, _ := p.Cancel(other)
			want(t, "cancel", r.Answer, RefusedOther)
			want(t, "cancel requested", r.Record.CancelRequested, false)
			want(t, "record", r.Record.Identity, tr.Identity())
			r, _ = p.Status(other)
			want(t, "status", r.Answer, RefusedOther)
			r, _ = p.Submit(other, []byte{1})
			want(t, "submit", r.Answer, RefusedOther)
			p.Cycle()
			r, _ = p.Status(tr.Identity())
			want(t, "state", r.Record.State, StateApplied)

			tr = Restore(other)
			tr.Answered(r)
			want(t, "outcome for the other receipt", tr.Outcome(), Unknown)
		})
	}
}

// A transaction with an obsolete revision stays rejected when the program
// returns to that revision, also for a copy of the receipt. Found in review,
// where the refusal left no record and the copy was applied.
func TestObsoleteRevision(t *testing.T) {
	applied := 0
	p := newProgram(t, func(c *Config) { c.Assign = func([]byte) bool { applied++; return true } })
	tr := prepare(t, p, 1)
	stored := tr.Identity()
	p.OnlineChange(Revision{OnlineChanges: 1}, true)
	r := submit(t, p, tr, 1)
	tr.Answered(r)
	want(t, "outcome", tr.Outcome(), Rejected)
	want(t, "reason", r.Record.Reason, ReasonRevision)

	restored := Restore(stored)
	p.OnlineChange(Revision{}, true)
	restored.Answered(submit(t, p, restored, 1))
	p.Cycle()
	want(t, "outcome of the copy", restored.Outcome(), Rejected)
	want(t, "assignments", applied, 0)
}

// Values that could not be assigned never have the outcome applied. Found in
// review, where the error was dropped.
func TestAssignmentFails(t *testing.T) {
	for _, kept := range []bool{true, false} {
		p := newProgram(t, func(c *Config) { c.Assign = func([]byte) bool { return false } })
		tr := prepare(t, p, 1)
		tr.Answered(submit(t, p, tr, 1))
		p.Cycle()
		_, err := p.Status(tr.Identity())
		want(t, "after the cycle", err, ErrStopped)
		tr.Lost()
		p.Restart(Revision{}, kept)
		p.Cycle()
		r, _ := p.Status(tr.Identity())
		want(t, "status", r.Answer, RefusedGeneration)
		tr.Answered(r)
		want(t, "outcome", tr.Outcome(), Unknown)
	}
}

// A refused request is no outcome, also when it was the only one.
func TestRefusalIsNoOutcome(t *testing.T) {
	id := prepare(t, newProgram(t, nil), 1).Identity()
	for a := AnswerNoRecord; a <= RefusedFull; a++ {
		tr := newTracker(id)
		tr.Answered(Reply{Answer: a})
		want(t, a.String()+", nothing submitted", tr.Outcome(), NotSent)
		_ = tr.Submitting([]byte{1})
		tr.NotSent()
		want(t, a.String()+", not sent", tr.Outcome(), NotSent)
		_ = tr.Submitting([]byte{1})
		tr.Answered(Reply{Answer: a})
		want(t, a.String(), tr.Outcome(), Unknown)

		tr = Restore(id)
		tr.Answered(Reply{Answer: a})
		want(t, a.String()+", restored", tr.Outcome(), Unknown)
	}
}

// Without room for a record an obsolete revision is refused like any other
// Submit. No place gets free in the generation, so it cannot be accepted later.
func TestObsoleteRevisionFull(t *testing.T) {
	p := newProgram(t, nil)
	old := prepare(t, p, 1)
	p.OnlineChange(Revision{OnlineChanges: 1}, true)
	for range 2 {
		tr := prepare(t, p, 1)
		want(t, "submit", submit(t, p, tr, 1).Record.State, StateRejected)
	}
	want(t, "submit", submit(t, p, old, 1).Answer, RefusedFull)
	p.OnlineChange(Revision{}, true)
	want(t, "submit", submit(t, p, old, 1).Answer, RefusedFull)
}

func TestTrackerRecords(t *testing.T) {
	id := prepare(t, newProgram(t, nil), 1).Identity()
	reply := func(s State) Reply {
		return Reply{Answer: AnswerRecord, Record: Record{Identity: id, State: s}}
	}

	tr := Restore(id)
	tr.Answered(reply(StatePending))
	want(t, "pending", tr.Outcome(), Pending)
	tr.Lost()
	want(t, "pending and lost", tr.Outcome(), Unknown)
	tr.Answered(reply(StateApplied))
	tr.Answered(reply(StatePending)) // sent earlier, and slower
	tr.Lost()
	want(t, "applied", tr.Outcome(), Applied)
	tr.Answered(reply(StateCancelled))
	want(t, "a final state changed", tr.Outcome(), Unknown)
	tr.Answered(reply(StateApplied))
	want(t, "and changed again", tr.Outcome(), Unknown)

	for name, change := range map[string]func(*Record){
		"generation": func(r *Record) { r.Generation[0]++ },
		"identifier": func(r *Record) { r.ID[0]++ },
		"revision":   func(r *Record) { r.Revision.Timestamp++ },
		"digest":     func(r *Record) { r.Digest[0]++ },
		"version":    func(r *Record) { r.Version++ },
		"schema":     func(r *Record) { r.Schema[0]++ },
		"state":      func(r *Record) { r.State = 9 },
	} {
		r := reply(StateRejected)
		change(&r.Record)
		tr := Restore(id)
		tr.Answered(r)
		want(t, "a record with another "+name, tr.Outcome(), Unknown)
	}
}

// The last places are for Cancel, and nothing is dropped to make room.
func TestFull(t *testing.T) {
	p := newProgram(t, nil)
	for range 2 {
		want(t, "submit", submit(t, p, prepare(t, p, 1), 1).Answer, AnswerRecord)
		p.Cycle()
	}
	d, _ := p.Describe()
	want(t, "free for submit", d.FreeForSubmit, 0)
	want(t, "free for cancel", d.FreeForCancel, 1)
	tr := prepare(t, p, 1)
	want(t, "submit", submit(t, p, tr, 1).Answer, RefusedFull)
	r, _ := p.Cancel(tr.Identity())
	want(t, "cancel", r.Record.State, StateCancelled)
	d, _ = p.Describe()
	want(t, "free for submit", d.FreeForSubmit, 0)
	r, _ = p.Cancel(prepare(t, p, 1).Identity())
	want(t, "cancel", r.Answer, RefusedFull)
	r, _ = p.Cancel(tr.Identity())
	want(t, "cancel again", r.Record.State, StateCancelled)
}

// A generation waits for a submission and for a cancellation that it admitted.
func TestGenerationEnds(t *testing.T) {
	p := newProgram(t, nil)
	a, b := prepare(t, p, 1), prepare(t, p, 2)
	submit(t, p, a, 1)
	submit(t, p, b, 2)
	p.EndGeneration()
	want(t, "submit", submit(t, p, prepare(t, p, 3), 3).Answer, RefusedClosing)
	r, _ := p.Cancel(b.Identity())
	want(t, "cancel", r.Record.CancelRequested, true)
	want(t, "state", r.Record.State, StatePending)

	p.Cycle()
	d, _ := p.Describe()
	want(t, "ended", d.Generation != a.Identity().Generation, true)
	for tr, state := range map[*Tracker]State{a: StateApplied, b: StateCancelled} {
		r, _ := p.Status(tr.Identity())
		want(t, "status", r.Record.State, state)
		r, _ = p.Cancel(tr.Identity())
		want(t, "cancel", r.Answer, RefusedGeneration)
		r, _ = p.Submit(tr.Identity(), []byte{1})
		want(t, "submit", r.Answer, RefusedGeneration)
	}

	p.EndGeneration() // the one after the next drops the records
	p.Cycle()
	r, _ = p.Status(a.Identity())
	want(t, "status", r.Answer, RefusedGeneration)
}

// A program that cannot show that a generation is new accepts nothing.
func TestNoNewGeneration(t *testing.T) {
	next := []Generation{{1}, {1}, {}, {2}, {1}, {3}}
	p := newProgram(t, func(c *Config) {
		c.NewGeneration = func() (Generation, bool) {
			g := next[0]
			next = next[1:]
			return g, true
		}
	})
	old := prepare(t, p, 1)
	p.EndGeneration()
	for range 2 { // the same again, and none
		p.Cycle()
		d, _ := p.Describe()
		want(t, "generation", d.Generation, Generation{1})
		want(t, "closing", d.Closing, true)
	}
	p.Cycle()
	want(t, "submit", submit(t, p, old, 1).Answer, RefusedGeneration)
	p.EndGeneration()
	p.Cycle() // one that is still kept
	d, _ := p.Describe()
	want(t, "generation", d.Generation, Generation{2})
	p.Cycle()
	d, _ = p.Describe()
	want(t, "generation", d.Generation, Generation{3})
}

func TestStopped(t *testing.T) {
	p := newProgram(t, nil)
	tr := prepare(t, p, 1)
	submit(t, p, tr, 1)
	p.Stop()
	p.Cycle()
	p.EndGeneration()
	p.OnlineChange(Revision{OnlineChanges: 1}, false)
	_, err := p.Describe()
	want(t, "describe", err, ErrStopped)
	_, err = p.Submit(tr.Identity(), []byte{1})
	want(t, "submit", err, ErrStopped)
	_, err = p.Status(tr.Identity())
	want(t, "status", err, ErrStopped)
	_, err = p.Cancel(tr.Identity())
	want(t, "cancel", err, ErrStopped)
	p.Restart(Revision{}, true)
	r, _ := p.Status(tr.Identity())
	want(t, "state", r.Record.State, StateRejected)
	want(t, "reason", r.Record.Reason, ReasonRestart)
}

func TestSize(t *testing.T) {
	p := newProgram(t, nil)
	want(t, "submit", submit(t, p, prepare(t, p, 1, 2), 1, 2).Answer, RefusedSchema)
}

func TestNames(t *testing.T) {
	want(t, "answer", RefusedFull.String(), "refused: full")
	want(t, "answer", Answer(99).String(), "answer 99")
	want(t, "outcome", NotSent.String(), "not sent")
	want(t, "outcome", Outcome(99).String(), "outcome 99")
}

// Requests, cycles and changes of the generation at the same time: nothing is
// applied twice, or after it was cancelled, and what a generation admitted is
// decided in it.
func TestConcurrent(t *testing.T) {
	const clients, each = 8, 300
	var applied [clients * each]atomic.Int32
	var names atomic.Uint64
	p := newProgram(t, func(c *Config) {
		c.Size, c.Records, c.Reserved, c.Previous = 8, 64, 16, 1<<20
		c.NewGeneration = func() (Generation, bool) {
			var g Generation
			binary.BigEndian.PutUint64(g[:], names.Add(1))
			return g, true
		}
		c.Assign = func(v []byte) bool { applied[binary.BigEndian.Uint64(v)].Add(1); return true }
	})

	stop, task := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(task)
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
				p.Cycle()
				if i%50 == 0 {
					p.EndGeneration()
				}
			}
		}
	}()

	var wg sync.WaitGroup
	for c := range clients {
		wg.Go(func() {
			for i := range each {
				n := c*each + i
				values := binary.BigEndian.AppendUint64(nil, uint64(n))
				d, _ := p.Describe()
				tr, err := Prepare(d, Schema{}, Revision{}, values)
				if err != nil {
					t.Error(err)
					return
				}
				var both sync.WaitGroup
				var r, again Reply
				_, _ = tr.Submitting(values), tr.Submitting(values)
				both.Go(func() { r, _ = p.Submit(tr.Identity(), values) })
				both.Go(func() { again, _ = p.Submit(tr.Identity(), values) })
				if i%3 == 0 {
					_, _ = p.Cancel(tr.Identity())
				}
				both.Wait()
				tr.Answered(r)
				tr.Answered(again)
				for r.Answer == AnswerRecord && !tr.Outcome().Final() || tr.Outcome() == Pending {
					s, _ := p.Status(tr.Identity())
					tr.Answered(s)
					if s.Answer != AnswerRecord {
						t.Errorf("an admitted transaction has no record: %v", s.Answer)
						return
					}
				}
				count := applied[n].Load()
				if count > 1 || (tr.Outcome() == Applied) != (count == 1) {
					t.Errorf("%v, and applied %d times", tr.Outcome(), count)
				}
			}
		})
	}
	wg.Wait()
	close(stop)
	<-task
}

// An answer has to fit the question, or it is none.
func TestAnswers(t *testing.T) {
	id := prepare(t, newProgram(t, nil), 1).Identity()
	digest, generation, identifier := id, id, id
	digest.Digest[0]++
	generation.Generation[0]++
	identifier.ID[0]++
	all := []Request{RequestSubmit, RequestStatus, RequestCancel}
	for _, c := range []struct {
		name string
		r    Reply
		to   []Request
	}{
		{"record", Reply{AnswerRecord, Record{Identity: id, State: StateApplied}}, all},
		{"pending", Reply{AnswerRecord, Record{Identity: id, State: StatePending}}, all[:2]},
		{"pending, cancel requested", Reply{AnswerRecord, Record{Identity: id, State: StatePending, CancelRequested: true}}, all},
		{"another record", Reply{AnswerRecord, Record{Identity: digest, State: StateApplied}}, nil},
		{"other", Reply{RefusedOther, Record{Identity: digest, State: StateApplied}}, all},
		{"other that is the same", Reply{RefusedOther, Record{Identity: id, State: StateApplied}}, nil},
		{"other generation", Reply{RefusedOther, Record{Identity: generation, State: StateApplied}}, nil},
		{"other identifier", Reply{RefusedOther, Record{Identity: identifier, State: StateApplied}}, nil},
		{"no record", Reply{Answer: AnswerNoRecord}, all[1:2]},
		{"generation", Reply{Answer: RefusedGeneration}, all},
		{"no generation", Reply{Answer: RefusedNoGeneration}, all},
		{"version", Reply{Answer: RefusedVersion}, []Request{RequestSubmit, RequestCancel}},
		{"schema", Reply{Answer: RefusedSchema}, []Request{RequestSubmit, RequestCancel}},
		{"closing", Reply{Answer: RefusedClosing}, all[:1]},
		{"full", Reply{Answer: RefusedFull}, []Request{RequestSubmit, RequestCancel}},
	} {
		for _, q := range all {
			want(t, fmt.Sprintf("%s to request %d", c.name, q), c.r.Answers(q, id), slices.Contains(c.to, q))
		}
	}
}

// The order of the answers in decision 11 of ADR 0007. Found in review: a second
// implementation gave another answer to three of these.
func TestAnswerOrder(t *testing.T) {
	broken := false
	p := newProgram(t, func(c *Config) {
		next := c.NewGeneration
		c.NewGeneration = func() (Generation, bool) {
			g, _ := next()
			return g, !broken
		}
	})
	status := func(id Identity) Answer {
		t.Helper()
		r, err := p.Status(id)
		if err != nil {
			t.Fatal(err)
		}
		return r.Answer
	}
	send := func(id Identity) Answer {
		t.Helper()
		r, err := p.Submit(id, []byte{2})
		if err != nil {
			t.Fatal(err)
		}
		return r.Answer
	}
	first := prepare(t, p, 1)
	known, unsent := first.Identity(), prepare(t, p, 2).Identity()
	want(t, "submit", submit(t, p, first, 1).Record.State, StatePending)
	want(t, "no record yet", status(unsent), AnswerNoRecord)

	p.EndGeneration() // it stays open until the pending one is decided
	want(t, "closing, with a record", status(known), AnswerRecord)
	want(t, "closing, submitted again", send(known), AnswerRecord)
	obsolete := unsent
	obsolete.Revision.OnlineChanges++
	want(t, "closing, another revision", send(obsolete), RefusedClosing)
	want(t, "it made no record", status(obsolete), AnswerNoRecord)
	obsolete.Schema[0]++
	want(t, "closing, another schema too", send(obsolete), RefusedSchema)
	obsolete.Version++
	want(t, "closing, another version too", send(obsolete), RefusedVersion)

	p.Cycle()
	want(t, "generation before, with a record", status(known), AnswerRecord)
	want(t, "generation before, no record", status(unsent), RefusedGeneration)

	broken = true
	p.Stop()
	p.Restart(Revision{}, false)
	want(t, "no generation", status(known), RefusedNoGeneration)
	want(t, "no generation, never sent", status(unsent), RefusedNoGeneration)
}
