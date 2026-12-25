// SPDX-License-Identifier: MIT

package client

import (
	"context"
	"errors"
	"fmt"
)

// Errors of this package; test for them with errors.Is. Those of a request
// come together: one that says what happened, and [ErrNotSent] or
// [ErrOutcomeUnknown].
var (
	// ErrNotSent reports that no byte of the request was sent. For a write of a
	// symbol that is the write itself, not the requests that prepare it.
	ErrNotSent = errors.New("ads: request not sent")
	// ErrOutcomeUnknown reports that some of the request was sent and no valid
	// answer arrived: the device may have carried it out.
	ErrOutcomeUnknown = errors.New("ads: outcome unknown")
	// ErrTimeout reports that a time limit passed. It comes with
	// context.DeadlineExceeded.
	ErrTimeout = errors.New("ads: timeout")
	// ErrClosed reports use after Close, or that Close ended an operation.
	ErrClosed = errors.New("ads: client closed")
	// ErrConnectionLost reports that the connection ended without Close.
	// [Client.Err] has the reason.
	ErrConnectionLost = errors.New("ads: connection lost")
	// ErrLimit reports that a limit of the client was reached.
	ErrLimit = errors.New("ads: limit reached")
	// ErrInvalidAnswer reports an answer that does not fit the request.
	ErrInvalidAnswer = errors.New("ads: invalid answer")
	// ErrOverflow reports a subscription that ended because its queue was
	// full; see [FailOnOverflow].
	ErrOverflow = errors.New("ads: notification queue overflow")
	// ErrHandler reports a subscription that ended because its handler
	// panicked or called runtime.Goexit.
	ErrHandler = errors.New("ads: notification handler failed")
	// ErrNoHandle reports that the device answered a request for the handle of a
	// symbol with an error. It comes with the [adscodec.ReturnCode], which says
	// why: an unknown symbol, or a device without handles. An error of
	// [Device.Open] or [Device.SumOpen] with a code and without ErrNoHandle is
	// about the entry of the symbol: the device did give a handle.
	ErrNoHandle = errors.New("ads: no symbol handle")
	// ErrHandleClosed reports use of a symbol handle after its Close.
	ErrHandleClosed = errors.New("ads: symbol handle closed")
	// ErrStaleTypes reports a type table with another symbol version than the
	// device has now, or that comes from another device or client. Read it
	// again with [Device.Types]. An online change does not cause this error: see
	// [Types.Check].
	ErrStaleTypes = errors.New("ads: stale type table")
)

func contextError(ctx context.Context) error {
	err := ctx.Err()
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%w: %w", ErrTimeout, err)
	}
	return err
}

// notWritten is the error of a write that ended before the request that would
// have changed the device. A request before it may have failed with
// [ErrOutcomeUnknown]. That is about the request, not about the write, so it is
// hidden: the write matches [ErrNotSent] only, and every other cause.
type notWritten struct {
	symbol, stage string
	err           error
}

func (e *notWritten) Error() string {
	return fmt.Sprintf("write symbol %q: %v: failed to %s before it: %v", e.symbol, ErrNotSent, e.stage, e.err)
}

// Is and As stand in for Unwrap, which would show ErrOutcomeUnknown.
func (e *notWritten) Is(target error) bool {
	return target == ErrNotSent || target != ErrOutcomeUnknown && errors.Is(e.err, target)
}

func (e *notWritten) As(target any) bool { return errors.As(e.err, target) }
