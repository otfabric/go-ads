// SPDX-License-Identifier: MIT

package transaction

import (
	"crypto/rand"
	"errors"
	"fmt"
)

// Errors of a client before anything is sent.
var (
	ErrNoTransactions = errors.New("transaction: the program accepts no transactions")
	ErrIncompatible   = errors.New("transaction: the program has another contract or schema")
	ErrValuesChanged  = errors.New("transaction: the values are not those the transaction was prepared with")
)

// Outcome is what is known about a transaction. The zero value is unknown.
type Outcome uint8

const (
	// Unknown: any of the others can be true.
	Unknown Outcome = iota
	Applied
	Rejected
	Cancelled
	// Pending: the program had it when it answered, and can still apply it.
	Pending
	// NotSent: this tracker sent no Submit. One that has a copy of the receipt
	// can have sent it, and this one still can.
	NotSent
)

// Final tells whether a record settled the transaction.
func (o Outcome) Final() bool { return o >= Applied && o <= Cancelled }

func (o Outcome) String() string {
	names := [...]string{"unknown", "applied", "rejected", "cancelled", "pending", "not sent"}
	if int(o) < len(names) {
		return names[o]
	}
	return fmt.Sprintf("outcome %d", uint8(o))
}

// Tracker collects what a client learns about one transaction, and says no
// more than that proves. It is not safe for concurrent use.
//
// Only a record of the program settles a transaction. That a request was
// refused is the answer to that request, and no outcome: the receipt can be
// submitted again, by anyone who has it.
type Tracker struct {
	id       Identity
	restored bool // earlier requests are not known
	sent     int  // Submits that can reach, or reached, the program
	seen     bool // a record of the transaction was seen
	broken   bool // the program contradicted itself
	outcome  Outcome
}

// Prepare makes a transaction with a new identifier. values are encoded for a
// program with revision r and the schema s.
func Prepare(d Description, s Schema, r Revision, values []byte) (*Tracker, error) {
	switch {
	case d.Version != Version || d.Schema != s:
		return nil, ErrIncompatible
	case d.Generation == Generation{}:
		return nil, ErrNoTransactions
	}
	id := Identity{Version: Version, Schema: s, Generation: d.Generation, Revision: r, Digest: DigestOf(values)}
	_, _ = rand.Read(id.ID[:]) // never fails, see crypto/rand
	return newTracker(id), nil
}

func newTracker(id Identity) *Tracker { return &Tracker{id: id, outcome: NotSent} }

// Restore continues with a stored identity. What happened to it before is not
// known, so its outcome is unknown until a record tells.
func Restore(id Identity) *Tracker { return &Tracker{id: id, restored: true} }

// Identity returns the identity, which never changes.
func (t *Tracker) Identity() Identity { return t.id }

// Outcome returns what is known now.
func (t *Tracker) Outcome() Outcome { return t.outcome }

// Submitting comes right before each Submit. With an error, nothing may be sent.
func (t *Tracker) Submitting(values []byte) error {
	if DigestOf(values) != t.id.Digest {
		return ErrValuesChanged
	}
	t.sent++
	t.unsettled()
	return nil
}

// NotSent takes back the last Submitting: that Submit was never sent.
func (t *Tracker) NotSent() {
	t.sent = max(0, t.sent-1)
	t.unsettled()
}

// Answered takes the answer to a request, in any order.
func (t *Tracker) Answered(r Reply) {
	if r.Answer != AnswerRecord || r.Record.Identity != t.id {
		t.unsettled()
		return
	}
	o := Unknown
	switch r.Record.State {
	case StatePending:
		o = Pending
	case StateApplied:
		o = Applied
	case StateRejected:
		o = Rejected
	case StateCancelled:
		o = Cancelled
	}
	t.seen = true
	switch {
	case t.broken || t.outcome.Final() && o == Pending: // the second is an older answer
	case t.outcome.Final() && o != t.outcome:
		t.broken, t.outcome = true, Unknown // a final state changed: believe neither
	default:
		t.outcome = o
	}
}

// Lost notes that a request got no valid answer.
func (t *Tracker) Lost() { t.unsettled() }

// unsettled falls back to what is certain without a new record.
func (t *Tracker) unsettled() {
	switch {
	case t.outcome.Final():
	case t.sent == 0 && !t.restored && !t.seen:
		t.outcome = NotSent
	default:
		t.outcome = Unknown
	}
}
