// SPDX-License-Identifier: MIT

// Package transaction is a model of the transactions of ADR 0007: the rules of
// the PLC program in [Program], and what a client may conclude in [Tracker].
// It sends nothing and has no wire format.
//
// It shows that the rules fit together. It does not show that a TwinCAT
// runtime can follow them: no part of this was tried on a device.
package transaction

import (
	"crypto/sha256"
	"fmt"
)

// Version is that of the contract. It stays 0 until the contract was validated
// on a device, and nothing is kept compatible with it.
const Version = 0

type (
	// Generation names one unbroken memory of a program for records. Zero is none.
	Generation [16]byte
	// ID is what the caller makes for one transaction, at random.
	ID [16]byte
	// Schema identifies the structure of the values.
	Schema [16]byte
	// Digest is SHA-256 over the encoded values, made by the client. It ties a
	// receipt to its values. The program stores and compares it, and does not
	// check that the values it got have this digest.
	Digest [sha256.Size]byte
)

// Revision tells one state of the program from another.
type Revision struct {
	OnlineChanges uint32
	Timestamp     uint32
}

// DigestOf returns the digest of encoded values.
func DigestOf(values []byte) Digest { return sha256.Sum256(values) }

// Identity is the complete identity of a transaction, without the address of
// the program. It never changes: another generation or identifier is another
// transaction.
type Identity struct {
	Version    uint32
	Schema     Schema
	Generation Generation
	ID         ID
	Revision   Revision // that the values were converted with
	Digest     Digest
}

// State is that of a record.
type State uint8

const (
	StatePending   State = iota + 1
	StateApplied         // all values were assigned, in one cycle
	StateRejected        // nothing was applied and nothing will be
	StateCancelled       // the same, because of a Cancel
)

// Final tells whether the state can no longer change.
func (s State) Final() bool { return s > StatePending && s <= StateCancelled }

// Reason tells why a transaction was rejected.
type Reason uint8

const (
	ReasonRevision Reason = iota + 1 // the program has another revision, on receipt or when it was to be applied
	ReasonValues                     // a value is not acceptable
	ReasonRestart                    // the program restarted before it was applied
)

// Record is what the program remembers and tells about a transaction. It is
// found by generation and identifier. It is about the transaction of a receipt
// only when the whole identity is equal.
type Record struct {
	Identity
	State           State
	Reason          Reason // of StateRejected
	CancelRequested bool   // while StatePending: the task has not decided yet
}

// Answer is that to one request. It is not the state of the transaction.
type Answer uint8

const (
	// AnswerRecord comes with the record. No other answer gives a state.
	AnswerRecord Answer = iota + 1
	// AnswerNoRecord is for Status only. A Submit can still be on its way.
	AnswerNoRecord
	// RefusedOther: the identifier has a record with another identity, which
	// comes with it.
	RefusedOther
	// RefusedGeneration says nothing about the transaction: it can have been
	// applied in the generation that ended.
	RefusedGeneration

	// With those below this request did nothing, and there was no record. That
	// is no outcome: it does not say what another request did or will do.

	RefusedNoGeneration
	RefusedVersion
	RefusedSchema
	RefusedClosing
	RefusedFull
)

func (a Answer) String() string {
	names := [...]string{"no answer", "record", "no record", "refused: other identity", "refused: generation",
		"refused: no generation", "refused: version", "refused: schema", "refused: closing", "refused: full"}
	if int(a) < len(names) {
		return names[a]
	}
	return fmt.Sprintf("answer %d", uint8(a))
}

// Reply answers a request. Record is set with AnswerRecord and RefusedOther.
type Reply struct {
	Answer Answer
	Record Record
}

// Valid tells whether a program that follows the contract can give the reply. A
// client gets it from a device, so it can be anything. A program makes records
// only of its own version, and only while it has a generation.
func (r Reply) Valid() bool {
	switch r.Answer {
	case AnswerRecord, RefusedOther:
	default:
		return r.Answer >= AnswerNoRecord && r.Answer <= RefusedFull && r.Record == Record{}
	}
	if r.Record.Version != Version || r.Record.Generation == (Generation{}) {
		return false
	}
	switch r.Record.State {
	case StatePending:
		return r.Record.Reason == 0
	case StateRejected:
		return r.Record.Reason >= ReasonRevision && r.Record.Reason <= ReasonRestart && !r.Record.CancelRequested
	}
	return r.Record.State.Final() && r.Record.Reason == 0 && !r.Record.CancelRequested
}

// Description is the answer to Describe.
type Description struct {
	Version       uint32
	Schema        Schema
	Generation    Generation // zero: no transactions
	Closing       bool       // the generation is about to end
	Records       int        // that fit in a generation
	FreeForSubmit int
	FreeForCancel int
}

// Valid tells whether a program that follows the contract can say this. Without
// a generation it has no room and none to end. With one, it has room for a
// Submit until there are records, because not all room is reserved for Cancel.
func (d Description) Valid() bool {
	switch {
	case d.Records < 1 || d.FreeForSubmit < 0 || d.FreeForSubmit > d.FreeForCancel || d.FreeForCancel > d.Records:
		return false
	case d.Generation == Generation{}:
		return !d.Closing && d.FreeForCancel == 0
	}
	return d.FreeForSubmit > 0 || d.FreeForCancel < d.Records
}

// Request is a method that is about one transaction.
type Request uint8

const (
	RequestSubmit Request = iota + 1
	RequestStatus
	RequestCancel
)

// Answers tells whether a program that follows the contract can answer the
// request with r. Without that, a client would believe a record that has
// nothing to do with its question.
func (r Reply) Answers(q Request, id Identity) bool {
	switch r.Answer {
	case AnswerRecord:
		return r.Record.Identity == id && (q != RequestCancel || r.Record.State != StatePending || r.Record.CancelRequested)
	case RefusedOther:
		return r.Record.Identity != id && r.Record.Generation == id.Generation && r.Record.ID == id.ID
	case RefusedGeneration, RefusedNoGeneration:
		return true
	case AnswerNoRecord:
		return q == RequestStatus
	case RefusedClosing:
		return q == RequestSubmit
	}
	return q != RequestStatus
}
