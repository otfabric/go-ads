// SPDX-License-Identifier: MIT

package transaction

import (
	"errors"
	"fmt"

	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/internal/transaction/model"
)

// Outcome is what is known about a transaction. The zero value is [Unknown].
type Outcome uint8

const (
	// Unknown: any of the others can be true.
	Unknown = Outcome(model.Unknown)
	// Applied: the program assigned all values, once.
	Applied = Outcome(model.Applied)
	// Rejected: nothing was applied and nothing will be. [Result] has the reason.
	Rejected = Outcome(model.Rejected)
	// Cancelled: nothing was applied and nothing will be.
	Cancelled = Outcome(model.Cancelled)
	// Pending: the program had it when it answered, and can still apply it.
	Pending = Outcome(model.Pending)
	// NotSent: nothing was submitted with this receipt since [Block.Prepare].
	NotSent = Outcome(model.NotSent)
)

// Final tells whether the outcome can no longer change.
func (o Outcome) Final() bool { return model.Outcome(o).Final() }

func (o Outcome) String() string { return model.Outcome(o).String() }

// Reason tells why the program rejected a transaction.
type Reason uint8

const (
	// ReasonRevision: the program changed after the values were converted. Read
	// the types again, open the block again and prepare a new transaction.
	ReasonRevision = Reason(model.ReasonRevision)
	// ReasonValues: the program does not accept one of the values.
	ReasonValues = Reason(model.ReasonValues)
	// ReasonRestart: the program restarted before it applied them.
	ReasonRestart = Reason(model.ReasonRestart)
)

func (r Reason) String() string {
	switch r {
	case 0:
		return "none"
	case ReasonRevision:
		return "the program changed"
	case ReasonValues:
		return "a value is not acceptable"
	case ReasonRestart:
		return "the program restarted"
	}
	return fmt.Sprintf("reason %d", uint8(r))
}

// Result is what is known about a transaction after a call.
type Result struct {
	Outcome Outcome
	Reason  Reason // of [Rejected]
}

// Errors of this package; test for them with errors.Is. What is known about the
// transaction is in [client.ErrNotSent], [client.ErrOutcomeUnknown] and
// [ErrPending], and these are causes. None of them is an outcome.
var (
	// ErrPending reports that the program has the transaction and did not decide
	// it before the caller stopped waiting. It can still be applied.
	ErrPending = errors.New("transaction: pending")

	// ErrIncompatible reports a device without the contract, or with another
	// version of it or another schema of the values.
	ErrIncompatible = model.ErrIncompatible
	// ErrNoTransactions reports that the program accepts none now, because it
	// cannot show that its memory for them is new.
	ErrNoTransactions = model.ErrNoTransactions
	// ErrValuesChanged reports values other than those the receipt was made for.
	ErrValuesChanged = model.ErrValuesChanged
	// ErrReceipt reports a receipt that cannot be read, is empty, or is for
	// another function block than the one it was given to.
	ErrReceipt = errors.New("transaction: invalid receipt")

	// ErrClosing reports that the program accepts no new transactions until it
	// begins a new generation. Prepare a new one then.
	ErrClosing = errors.New("transaction: refused: the generation is about to end")
	// ErrFull reports that the program has no room for another record.
	ErrFull = errors.New("transaction: refused: no room for another transaction")
	// ErrGenerationEnded reports that the program no longer has the memory the
	// receipt belongs to. The transaction can have been applied.
	ErrGenerationEnded = errors.New("transaction: refused: the generation of the receipt ended")
	// ErrNoRecord reports that the program does not know the transaction. A
	// Submit can still be on its way: only [Cancel] rules that out.
	ErrNoRecord = errors.New("transaction: no record")
	// ErrOtherTransaction reports that the identifier belongs to a transaction
	// with another revision, digest, schema or version than the receipt.
	ErrOtherTransaction = errors.New("transaction: refused: the identifier belongs to another transaction")
)

// refusal returns the error for an answer without the record.
func refusal(a model.Answer) error {
	switch a {
	case model.AnswerNoRecord:
		return ErrNoRecord
	case model.RefusedOther:
		return ErrOtherTransaction
	case model.RefusedGeneration:
		return ErrGenerationEnded
	case model.RefusedNoGeneration:
		return ErrNoTransactions
	case model.RefusedClosing:
		return ErrClosing
	case model.RefusedFull:
		return ErrFull
	}
	return fmt.Errorf("%w: %v", ErrIncompatible, a) // version and schema
}

// failure is the error of a call that did not settle the transaction. What the
// cause says about a single request is hidden: a Status that was not sent does
// not mean that the transaction was not.
type failure struct {
	action  string
	outcome Outcome
	err     error
}

func (e *failure) Error() string {
	return fmt.Sprintf("%s: transaction %v, because of: %v", e.action, e.outcome, e.err)
}

// Is and As stand in for Unwrap, which would show the outcome of a request.
func (e *failure) Is(target error) bool {
	switch target {
	case client.ErrNotSent:
		return e.outcome == NotSent
	case client.ErrOutcomeUnknown:
		return e.outcome == Unknown
	case ErrPending:
		return e.outcome == Pending
	}
	return errors.Is(e.err, target)
}

func (e *failure) As(target any) bool { return errors.As(e.err, target) }
