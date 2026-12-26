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
	// Digest is SHA-256 over the encoded values.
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
	ReasonRevision Reason = iota + 1 // the program changed before it was applied
	ReasonValues                     // a value is not acceptable
	ReasonRestart                    // the program restarted before it was applied
)

// Record is what the program remembers and tells about a transaction.
type Record struct {
	Generation      Generation
	ID              ID
	Revision        Revision
	Digest          Digest
	State           State
	Reason          Reason // of StateRejected
	CancelRequested bool   // while StatePending: the task has not decided yet
}

// of tells whether the record is that of the transaction id.
func (r Record) of(id Identity) bool {
	return r.Generation == id.Generation && r.ID == id.ID && r.Revision == id.Revision && r.Digest == id.Digest
}

// Answer is that to one request. It is not the state of the transaction.
type Answer uint8

const (
	// AnswerRecord comes with the record. No other answer gives a state.
	AnswerRecord Answer = iota + 1
	// AnswerNoRecord is for Status only. A Submit can still be on its way.
	AnswerNoRecord
	// RefusedOther: the identifier has a record with another digest or revision.
	RefusedOther
	// RefusedGeneration says nothing about the transaction: it can have been
	// applied in the generation that ended.
	RefusedGeneration

	// With those below the request did nothing, and there is no record.

	RefusedNoGeneration
	RefusedVersion
	RefusedSchema
	RefusedRevision
	RefusedClosing
	RefusedFull
)

// noRecord tells whether the answer says that a Submit was refused without a
// record of its identifier.
func (a Answer) noRecord() bool { return a >= RefusedNoGeneration && a <= RefusedFull }

func (a Answer) String() string {
	names := [...]string{"no answer", "record", "no record", "refused: other values", "refused: generation",
		"refused: no generation", "refused: version", "refused: schema", "refused: revision", "refused: closing", "refused: full"}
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
