// SPDX-License-Identifier: MIT

package transaction

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// Model-based tests: a byte string is a sequence of steps, one byte each. The
// world runs it, and checks every invariant after each step. So the same code
// serves all short sequences, long random ones, and the fuzzer, and a failure
// is shortened by leaving bytes out.
//
// What the world knows about the truth comes from Assign and from the
// requests, never from the records or the tracker that it checks.

type step struct {
	name string
	run  func(w *world, arg int)
}

// steps are chosen by the low five bits of a byte; the others are the argument.
var steps = [...]step{
	{"prepare", (*world).prepare},
	{"prepare unacceptable values", (*world).prepareBad},
	{"submit", (*world).submit},
	{"submit again", (*world).submit},
	{"submit not sent", (*world).submitNotSent},
	{"submit changed values", (*world).submitChanged},
	{"submit other values with the same identifier", (*world).submitOther},
	{"status", (*world).status},
	{"cancel", (*world).cancel},
	{"cancel again", (*world).cancel},
	{"deliver", (*world).deliver},
	{"deliver the first", func(w *world, _ int) { w.deliver(0) }},
	{"deliver and repeat", (*world).repeat},
	{"lose request", (*world).loseRequest},
	{"answer", (*world).answer},
	{"answer the first", func(w *world, _ int) { w.answer(0) }},
	{"lose answer", (*world).loseAnswer},
	{"time out", (*world).timeOut},
	{"client restarts", (*world).restartClient},
	{"cycle", (*world).cycle},
	{"cycle again", (*world).cycle},
	{"online change", (*world).change},
	{"online change that initializes", (*world).changeInit},
	{"back to an earlier revision", (*world).changeBack},
	{"stop", func(w *world, _ int) { w.p.Stop() }},
	{"stop while applying", (*world).stopApplying},
	{"restart", (*world).restart},
	{"restart without records", (*world).restartEmpty},
	{"end generation", func(w *world, _ int) { w.p.EndGeneration() }},
	{"no new generation", func(w *world, _ int) { w.noGeneration = !w.noGeneration }},
	{"submit another version", (*world).submitVersion},
	{"submit another schema", (*world).submitSchema},
}

func op(name string, arg int) byte {
	for i, s := range steps {
		if s.name == name {
			return byte(i | arg<<5)
		}
	}
	panic("no step " + name)
}

func describe(seq []byte) string {
	var b strings.Builder
	for i, c := range seq {
		fmt.Fprintf(&b, "\n  %d. %s (%d)", i+1, steps[c&31].name, c>>5)
	}
	return b.String()
}

// key is what a transaction is applied at most once for.
type key struct {
	g  Generation
	id ID
}

// tx is one set of values. Two of them can share an identifier.
type tx struct {
	id      Identity
	values  []byte
	tracker *Tracker // nil: a request of somebody else
	started int      // how often an assignment began
	done    int      // how often one completed
	never   bool     // somebody was told that it is not and will not be applied
	repeats bool     // the network repeated a Submit, which NotAccepted excludes
	sent    bool
}

type message struct {
	tx     *tx
	kind   string // submit, status or cancel
	to     *Tracker
	reply  Reply
	silent bool // the client does not wait any more
}

type world struct {
	p            *Program
	txs          []*tx
	requests     []*message
	replies      []*message
	tags         map[uint64]*tx
	final        map[key]State
	revisions    []Revision
	generations  map[Generation]bool // every one the program had
	names        uint64
	noGeneration bool
	halt         int // interruptions until the program stops, 0 for none
	half         bool
	err          error

	seen map[string]int // for the test that everything happens
}

const (
	recordsOfWorld  = 4
	reservedOfWorld = 1
)

func newWorld() *world {
	w := &world{tags: map[uint64]*tx{}, final: map[key]State{}, generations: map[Generation]bool{},
		revisions: []Revision{{Timestamp: 1}}, seen: map[string]int{}}
	p, err := NewProgram(Config{Schema: Schema{1}, Revision: w.revisions[0], Size: 16,
		Records: recordsOfWorld, Reserved: reservedOfWorld, Previous: 1,
		NewGeneration: w.generation, Check: func(v []byte) bool { return v[0] != 0xFF }, Assign: w.assign})
	if err != nil {
		panic(err)
	}
	p.interrupt = func() bool {
		if w.halt == 0 {
			return false
		}
		w.halt--
		return w.halt == 0
	}
	w.p = p
	return w
}

func (w *world) failf(format string, args ...any) {
	if w.err == nil {
		w.err = fmt.Errorf(format, args...)
	}
}

func (w *world) generation() (Generation, bool) {
	if w.noGeneration {
		return Generation{}, false
	}
	w.names++
	var g Generation
	binary.BigEndian.PutUint64(g[:], w.names)
	return g, true
}

// assign is what the variables see. The program must have checked everything.
func (w *world) assign(values []byte) {
	t := w.tags[binary.BigEndian.Uint64(values[8:])]
	if t == nil || !slices.Equal(t.values, values) {
		w.failf("values were applied that nobody sent")
		return
	}
	t.started++
	if t.id.Revision != w.p.revision {
		w.failf("values of revision %v were applied in %v", t.id.Revision, w.p.revision)
	}
	if t.id.Generation != w.p.current.name {
		w.failf("values were applied in another generation")
	}
	if values[0] == 0xFF {
		w.failf("unacceptable values were applied")
	}
	if w.halt == 1 && w.half { // the program stops after a part of the assignments
		return
	}
	t.done++
}

func (w *world) newTx(id *Identity, bad bool) *tx {
	values := make([]byte, 16)
	binary.BigEndian.PutUint64(values[8:], uint64(len(w.tags)+1))
	if bad {
		values[0] = 0xFF
	}
	t := &tx{values: values}
	if id != nil {
		t.id = *id
		t.id.Digest = DigestOf(values)
	} else {
		d, err := w.p.Describe()
		if err != nil {
			return nil
		}
		t.tracker, err = Prepare(d, Schema{1}, w.p.revision, values)
		if (err != nil) != (d.Generation == Generation{}) {
			w.failf("Prepare: %v", err)
		}
		if err != nil {
			return nil
		}
		t.id = t.tracker.Identity()
	}
	w.tags[uint64(len(w.tags)+1)] = t
	w.txs = append(w.txs, t)
	return t
}

func (w *world) prepare(int)    { w.newTx(nil, false) }
func (w *world) prepareBad(int) { w.newTx(nil, true) }

// pick returns a transaction with a tracker, counted from the latest.
func (w *world) pick(arg int) *tx {
	var own []*tx
	for _, t := range w.txs {
		if t.tracker != nil {
			own = append(own, t)
		}
	}
	if len(own) == 0 {
		return nil
	}
	return own[len(own)-1-arg%len(own)]
}

func (w *world) send(t *tx, kind string) {
	w.requests = append(w.requests, &message{tx: t, kind: kind, to: t.tracker})
}

func (w *world) submit(arg int) {
	t := w.pick(arg)
	if t == nil {
		return
	}
	refused := t.tracker.Outcome() == NotAccepted
	switch err := t.tracker.Submitting(t.values); {
	case refused != errors.Is(err, ErrNotAccepted):
		w.failf("Submitting after %v: %v", t.tracker.Outcome(), err)
	case err == nil:
		t.sent = true
		w.send(t, "submit")
	}
}

func (w *world) submitNotSent(arg int) {
	if t := w.pick(arg); t != nil && t.tracker.Submitting(t.values) == nil {
		t.tracker.NotSent()
	}
}

func (w *world) submitChanged(arg int) {
	if t := w.pick(arg); t != nil {
		before := *t.tracker
		values := slices.Clone(t.values)
		values[3]++
		if err := t.tracker.Submitting(values); !errors.Is(err, ErrValuesChanged) || *t.tracker != before {
			w.failf("changed values: %v", err)
		}
	}
}

func (w *world) submitOther(arg int) {
	if t := w.pick(arg); t != nil {
		w.send(w.newTx(&t.id, false), "submit")
	}
}

func (w *world) submitVersion(arg int) {
	w.refused(arg, RefusedVersion, func(id *Identity) { id.Version++ })
}
func (w *world) submitSchema(arg int) {
	w.refused(arg, RefusedSchema, func(id *Identity) { id.Schema[0]++ })
}

// refused sends a new transaction that the program cannot take.
func (w *world) refused(arg int, want Answer, change func(*Identity)) {
	t := w.newTx(nil, false)
	if t == nil {
		return
	}
	change(&t.id)
	t.tracker = newTracker(t.id)
	request := w.p.Submit
	if arg&1 == 1 {
		request = func(id Identity, _ []byte) (Reply, error) { return w.p.Cancel(id) }
	}
	if r, err := request(t.id, t.values); err != nil || r.Answer != want {
		w.failf("got %v, %v; want %v", r.Answer, err, want)
	}
	t.never = true
}

func (w *world) status(arg int) {
	if t := w.pick(arg); t != nil {
		w.send(t, "status")
	}
}

func (w *world) cancel(arg int) {
	if t := w.pick(arg); t != nil {
		w.send(t, "cancel")
	}
}

func take(from *[]*message, arg int) *message {
	if len(*from) == 0 {
		return nil
	}
	i := arg % len(*from)
	m := (*from)[i]
	*from = slices.Delete(*from, i, i+1)
	return m
}

func (w *world) deliver(arg int) {
	if m := take(&w.requests, arg); m != nil {
		w.arrive(m)
	}
}

func (w *world) arrive(m *message) {
	var r Reply
	var err error
	switch m.kind {
	case "submit":
		values := slices.Clone(m.tx.values)
		r, err = w.p.Submit(m.tx.id, values)
		clear(values) // the program must have its own copy
	case "status":
		r, err = w.p.Status(m.tx.id)
	case "cancel":
		r, err = w.p.Cancel(m.tx.id)
	}
	if err != nil {
		w.lost(m)
		return
	}
	w.seen[m.kind+": "+r.Answer.String()]++
	if !m.silent {
		m.reply = r
		w.replies = append(w.replies, m)
	}
}

// repeat delivers a request and leaves it on its way, as a network does that
// repeats messages.
func (w *world) repeat(arg int) {
	if len(w.requests) == 0 {
		return
	}
	m := w.requests[arg%len(w.requests)]
	if m.kind == "submit" {
		m.tx.repeats = true
	}
	again := *m
	again.silent = true
	w.requests = append(w.requests, &again)
	w.deliver(arg % (len(w.requests) - 1))
}

// lost tells the client that it gets no answer.
func (w *world) lost(m *message) {
	if m != nil && !m.silent && m.to != nil && m.to == m.tx.tracker {
		m.to.Lost()
	}
}

func (w *world) loseRequest(arg int) { w.lost(take(&w.requests, arg)) }
func (w *world) loseAnswer(arg int)  { w.lost(take(&w.replies, arg)) }

func (w *world) answer(arg int) {
	m := take(&w.replies, arg)
	switch {
	case m == nil || m.to == nil || m.to != m.tx.tracker: // for a client that is gone
	case m.kind == "submit":
		m.to.Submitted(m.reply)
	default:
		m.to.Asked(m.reply)
	}
}

// timeOut lets the client give up on a request that still arrives.
func (w *world) timeOut(arg int) {
	if len(w.requests) > 0 {
		m := w.requests[arg%len(w.requests)]
		w.lost(m)
		m.silent = true
	}
}

func (w *world) restartClient(int) {
	for _, t := range w.txs {
		if t.tracker != nil {
			t.tracker = Restore(t.id)
		}
	}
}

func (w *world) cycle(int) { w.p.Cycle() }

func (w *world) next() Revision {
	r := w.revisions[len(w.revisions)-1]
	r.OnlineChanges++
	w.revisions = append(w.revisions, r)
	return r
}

func (w *world) change(int)     { w.p.OnlineChange(w.next(), true) }
func (w *world) changeInit(int) { w.p.OnlineChange(w.next(), false) }
func (w *world) changeBack(arg int) {
	w.p.OnlineChange(w.revisions[arg%len(w.revisions)], true)
}

func (w *world) stopApplying(arg int) {
	w.halt, w.half = 1+arg&1, arg&2 != 0
	w.p.Cycle()
	w.halt = 0
}

func (w *world) restart(int)      { w.p.Restart(w.p.revision, true) }
func (w *world) restartEmpty(int) { w.p.Restart(w.next(), false) }

// check has the invariants of ADR 0007, decision 20.
func (w *world) check(before generation, wasRunning bool, stepName string) {
	started := map[key]int{}
	for _, t := range w.txs {
		k := key{t.id.Generation, t.id.ID}
		started[k] += t.started
		if started[k] > 1 {
			w.failf("applied more than once")
		}
		if t.never && t.started > 0 {
			w.failf("applied, although it was said that it is not")
		}
		w.checkOutcome(t)
	}

	g := w.p.current
	for _, g := range append(slices.Clone(w.p.previous), g) {
		w.checkRecords(g)
	}
	if len(g.records) > recordsOfWorld {
		w.failf("%d records", len(g.records))
	}
	if len(w.p.previous) > 1 {
		w.failf("%d previous generations", len(w.p.previous))
	}

	// The queue is exactly the admitted work.
	pending := 0
	for _, e := range g.records {
		if e.State == StatePending {
			pending++
			if !slices.Contains(g.queue, e) {
				w.failf("a pending record is not in the queue")
			}
		}
	}
	if pending != len(g.queue) {
		w.failf("%d pending records and %d in the queue", pending, len(g.queue))
	}

	if g.name == before.name {
		return
	}
	if g.name != (Generation{}) {
		if w.generations[g.name] {
			w.failf("a generation was used again")
		}
		w.generations[g.name] = true
	}
	// Only a loss of memory may end a generation with undecided work.
	if stepName == "cycle" || stepName == "cycle again" {
		w.seen["rollover"]++
		for _, e := range before.records {
			if !e.State.Final() {
				w.failf("a generation ended with admitted work")
			}
		}
		if !wasRunning {
			w.failf("a stopped program changed its generation")
		}
	}
}

func (w *world) checkRecords(g generation) {
	for id, e := range g.records {
		k := key{g.name, id}
		if was, ok := w.final[k]; ok && was != e.State {
			w.failf("a final state changed from %d to %d", was, e.State)
		}
		if !e.State.Final() {
			if g.name != w.p.current.name {
				w.failf("a generation that ended has a pending record")
			}
			continue
		}
		w.final[k] = e.State
		w.seen[fmt.Sprintf("state %d, reason %d", e.State, e.Reason)]++
		if e.values != nil {
			w.failf("values of a final record are kept")
		}
		for _, t := range w.txs {
			if t.id.Generation != g.name || t.id.ID != id {
				continue
			}
			switch {
			case e.State != StateApplied || !e.of(t.id):
				t.never = true
			case t.done != 1:
				w.failf("a record says applied, and %d assignments completed", t.done)
			}
		}
	}
}

// checkOutcome compares what the client says with what happened. What it says
// about the future is kept in t.never.
func (w *world) checkOutcome(t *tx) {
	if t.tracker == nil {
		return
	}
	if t.tracker.Identity() != t.id {
		w.failf("the identity changed")
	}
	o := t.tracker.Outcome()
	w.seen["outcome "+o.String()]++
	switch o {
	case Applied:
		if t.done != 1 {
			w.failf("the client says applied, and %d assignments completed", t.done)
		}
	case Rejected, Cancelled:
		t.never = true
	case NotAccepted:
		if !t.repeats {
			t.never = true
		}
	case NotSent:
		if t.sent {
			w.failf("the client says not sent")
		}
	}
	if t.never && t.started > 0 {
		w.failf("the client says %v, and the values were applied", o)
	}
}

// settle checks that a cancellation gives a final state while the generation
// lives and has room, whatever happened before.
func (w *world) settle() {
	for _, t := range w.txs {
		if t.tracker == nil || !w.p.running || w.p.closing || t.id.Generation != w.p.current.name ||
			t.id.Version != Version || t.id.Schema != w.p.cfg.Schema {
			continue
		}
		r, err := w.p.Cancel(t.id)
		if err != nil || r.Answer == RefusedFull || r.Answer == RefusedOther {
			continue
		}
		w.p.Cycle()
		r, _ = w.p.Status(t.id)
		t.tracker.Asked(r)
		if !t.tracker.Outcome().Final() {
			w.failf("cancelled, and the outcome is %v after %v", t.tracker.Outcome(), r.Answer)
		}
	}
}

// runSequence returns how many steps ran, and the first invariant that broke.
func runSequence(seq []byte, seen map[string]int) (int, error) {
	w := newWorld()
	if seen != nil {
		w.seen = seen
	}
	w.generations[w.p.current.name] = true
	for i, b := range seq {
		s := steps[b&31]
		before, running := w.p.current, w.p.running
		s.run(w, int(b>>5))
		w.check(before, running, s.name)
		if w.err != nil {
			return i + 1, w.err
		}
	}
	w.settle()
	w.check(w.p.current, true, "settle")
	return len(seq), w.err
}

// shorten leaves out steps as long as the sequence still fails.
func shorten(seq []byte) []byte {
	for size := len(seq) / 2; size > 0; {
		smaller := false
		for i := 0; i+size <= len(seq); {
			try := slices.Delete(slices.Clone(seq), i, i+size)
			if _, err := runSequence(try, nil); err != nil {
				seq, smaller = try, true
			} else {
				i++
			}
		}
		if !smaller {
			size /= 2
		}
	}
	return seq
}

func requireSequence(t *testing.T, seq []byte, seen map[string]int) {
	t.Helper()
	if n, err := runSequence(seq, seen); err != nil {
		seq = shorten(slices.Clone(seq[:n]))
		_, err = runSequence(seq, nil)
		t.Fatalf("%v\nsequence %x:%s", err, seq, describe(seq))
	}
}

// TestModelShort runs every sequence of four steps, from several beginnings.
func TestModelShort(t *testing.T) {
	alphabet := []byte{
		op("prepare", 0), op("submit", 0), op("cancel", 0), op("status", 0), op("deliver", 0), op("deliver", 1),
		op("answer", 0), op("time out", 0), op("client restarts", 0), op("cycle", 0), op("online change", 0),
		op("stop while applying", 2), op("stop while applying", 1), op("restart", 0), op("restart without records", 0), op("end generation", 0),
	}
	beginnings := map[string][]byte{
		"new":       {op("prepare", 0)},
		"pending":   {op("prepare", 0), op("submit", 0), op("deliver", 0)},
		"cancelled": {op("prepare", 0), op("submit", 0), op("cancel", 0), op("deliver", 1)},
		"closing":   {op("prepare", 0), op("submit", 0), op("deliver", 0), op("end generation", 0), op("prepare", 0), op("submit", 0)},
	}
	for name, begin := range beginnings {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			n := len(alphabet)
			for i := range n * n * n * n {
				seq := append(slices.Clone(begin), alphabet[i%n], alphabet[i/n%n], alphabet[i/n/n%n], alphabet[i/n/n/n])
				requireSequence(t, seq, nil)
			}
		})
	}
}

// TestModelLong runs random sequences with fixed seeds, and checks that they
// reach every answer, state and outcome: otherwise they prove little.
func TestModelLong(t *testing.T) {
	const parts = 8
	var all [parts]map[string]int
	t.Run("parts", func(t *testing.T) {
		for part := range parts {
			all[part] = map[string]int{}
			t.Run(fmt.Sprint(part), func(t *testing.T) {
				t.Parallel()
				r := rand.New(rand.NewPCG(uint64(part), 2026))
				for range 1250 {
					requireSequence(t, randomSequence(r), all[part])
				}
			})
		}
	})
	seen := map[string]int{}
	for _, m := range all {
		for s, n := range m {
			seen[s] += n
		}
	}
	want := []string{"rollover",
		"submit: record", "submit: refused: other values", "submit: refused: generation", "submit: refused: no generation",
		"submit: refused: revision", "submit: refused: closing", "submit: refused: full",
		"cancel: record", "cancel: refused: other values", "cancel: refused: generation", "cancel: refused: no generation", "cancel: refused: full",
		"status: record", "status: no record", "status: refused: generation", "status: refused: no generation",
		"state 2, reason 0", "state 3, reason 1", "state 3, reason 2", "state 3, reason 3", "state 4, reason 0"}
	for o := Unknown; o <= NotAccepted; o++ {
		want = append(want, "outcome "+o.String())
	}
	for _, s := range want {
		if seen[s] == 0 {
			t.Errorf("no sequence reached %q", s)
		}
	}
}

// randomSequence uses its own choice of steps. With all of them, there is a
// restart before enough records come together to fill the program.
func randomSequence(r *rand.Rand) []byte {
	some := []byte{op("prepare", 0), op("submit", 0), op("deliver", 0)}
	for i := range steps {
		if r.IntN(2) == 0 {
			some = append(some, byte(i))
		}
	}
	seq := make([]byte, 80)
	for i := range seq {
		seq[i] = some[r.IntN(len(some))] | byte(r.IntN(8)<<5)
	}
	return seq
}

func FuzzModel(f *testing.F) {
	f.Add([]byte{op("prepare", 0), op("submit", 0), op("deliver", 0), op("cancel", 0), op("deliver", 0), op("cycle", 0)})
	f.Add([]byte{op("prepare", 0), op("submit", 0), op("time out", 0), op("restart without records", 0), op("deliver", 0), op("cycle", 0)})
	f.Add([]byte{op("prepare", 0), op("submit", 0), op("submit", 0), op("online change", 0), op("deliver", 0), op("answer", 0),
		op("back to an earlier revision", 0), op("deliver", 0), op("cycle", 0)})
	f.Fuzz(func(t *testing.T, seq []byte) {
		requireSequence(t, seq[:min(len(seq), 200)], nil)
	})
}
