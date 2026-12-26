// SPDX-License-Identifier: MIT

package transaction

import (
	"encoding/binary"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
)

func newProgram(t *testing.T, change func(*Config)) *Program {
	t.Helper()
	n := byte(0)
	cfg := Config{Size: 1, Records: 3, Reserved: 1, Previous: 1,
		NewGeneration: func() (Generation, bool) { n++; return Generation{n}, true },
		Check:         func([]byte) bool { return true }, Assign: func([]byte) {}}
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
		Check: func([]byte) bool { return true }, Assign: func([]byte) {}}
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

// A refusal proves something only for the first and only Submit.
func TestNotAccepted(t *testing.T) {
	refusal := Reply{Answer: RefusedRevision}
	id := prepare(t, newProgram(t, nil), 1).Identity()
	first := func() *Tracker { return newTracker(id) }

	tr := first()
	_ = tr.Submitting([]byte{1})
	want(t, "on its way", tr.Outcome(), Unknown)
	tr.Submitted(refusal)
	want(t, "the only one", tr.Outcome(), NotAccepted)
	want(t, "submit after it", errors.Is(tr.Submitting([]byte{1}), ErrNotAccepted), true)
	tr.Lost()
	tr.Asked(Reply{Answer: AnswerNoRecord})
	want(t, "after a status", tr.Outcome(), NotAccepted)

	tr = first()
	_ = tr.Submitting([]byte{1})
	_ = tr.Submitting([]byte{1})
	tr.Submitted(refusal)
	want(t, "the first of two", tr.Outcome(), Unknown)
	tr.Submitted(refusal)
	want(t, "both of two", tr.Outcome(), Unknown)

	tr = first()
	_ = tr.Submitting([]byte{1})
	tr.Lost()
	_ = tr.Submitting([]byte{1})
	tr.Submitted(refusal)
	want(t, "the first was lost", tr.Outcome(), Unknown)

	tr = first()
	_ = tr.Submitting([]byte{1})
	tr.NotSent()
	want(t, "not sent", tr.Outcome(), NotSent)
	_ = tr.Submitting([]byte{1})
	tr.Submitted(refusal)
	want(t, "the first was not sent", tr.Outcome(), NotAccepted)

	tr = Restore(id)
	want(t, "restored", tr.Outcome(), Unknown)
	_ = tr.Submitting([]byte{1})
	tr.Submitted(refusal)
	want(t, "restored and refused", tr.Outcome(), Unknown)
	_ = tr.Submitting([]byte{1})
	tr.NotSent()
	want(t, "restored and not sent", tr.Outcome(), Unknown)

	for _, a := range []Answer{RefusedGeneration, RefusedOther, AnswerNoRecord} {
		tr = first()
		_ = tr.Submitting([]byte{1})
		tr.Submitted(Reply{Answer: a})
		want(t, a.String(), tr.Outcome(), Unknown)
	}

	tr = first()
	tr.Asked(refusal)
	want(t, "a refused Cancel", tr.Outcome(), NotSent)
}

func TestTrackerRecords(t *testing.T) {
	id := prepare(t, newProgram(t, nil), 1).Identity()
	reply := func(s State) Reply {
		return Reply{Answer: AnswerRecord, Record: Record{Generation: id.Generation, ID: id.ID, Revision: id.Revision, Digest: id.Digest, State: s}}
	}

	tr := Restore(id)
	tr.Asked(reply(StatePending))
	want(t, "pending", tr.Outcome(), Pending)
	tr.Lost()
	want(t, "pending and lost", tr.Outcome(), Unknown)
	tr.Asked(reply(StateApplied))
	tr.Asked(reply(StatePending)) // sent earlier, and slower
	tr.Lost()
	want(t, "applied", tr.Outcome(), Applied)
	tr.Asked(reply(StateCancelled))
	want(t, "a final state changed", tr.Outcome(), Unknown)
	tr.Asked(reply(StateApplied))
	want(t, "and changed again", tr.Outcome(), Unknown)

	for name, change := range map[string]func(*Record){
		"generation": func(r *Record) { r.Generation[0]++ },
		"identifier": func(r *Record) { r.ID[0]++ },
		"revision":   func(r *Record) { r.Revision.Timestamp++ },
		"digest":     func(r *Record) { r.Digest[0]++ },
		"state":      func(r *Record) { r.State = 9 },
	} {
		r := reply(StateRejected)
		change(&r.Record)
		tr := Restore(id)
		tr.Asked(r)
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
	want(t, "outcome", NotAccepted.String(), "not accepted")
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
		c.Assign = func(v []byte) { applied[binary.BigEndian.Uint64(v)].Add(1) }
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
				tr.Submitted(r)
				tr.Submitted(again)
				for r.Answer == AnswerRecord && !tr.Outcome().Final() || tr.Outcome() == Pending {
					s, _ := p.Status(tr.Identity())
					tr.Asked(s)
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
