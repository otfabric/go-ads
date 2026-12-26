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
	// ErrInvalidated reports that the device ended a subscription while the
	// connection stayed. It is the reason of a [Gap].
	ErrInvalidated = errors.New("ads: the device ended the subscription")
	// ErrHandler reports a subscription that ended because its handler
	// panicked or called runtime.Goexit.
	ErrHandler = errors.New("ads: notification handler failed")
	// ErrNoHandle tells in which phase [Device.Open] or [Device.SumOpen] failed:
	// the device answered the request for the handle with an error, and the
	// [adscodec.ReturnCode] that comes with it says why. It is no proof that the
	// device has no handles: the symbol can be unknown, access can be refused,
	// and an error of SumOpen as a whole can mean that the device has no sum
	// commands. A code without ErrNoHandle is about the entry of the symbol, for
	// which the device gave a handle. After a timeout there is no ErrNoHandle, and
	// the device may have given one.
	ErrNoHandle = errors.New("ads: no symbol handle")
	// ErrHandleClosed reports use of a symbol handle after its Close.
	ErrHandleClosed = errors.New("ads: symbol handle closed")
	// ErrStaleTypes reports a type table with another [Revision] than the device
	// has now, or that comes from another device or client. Read it again with
	// [Device.Types]. Not every device tells about an online change: see
	// [Revision.HasOnlineChanges].
	ErrStaleTypes = errors.New("ads: stale type table")
	// ErrProgramChanged reports that the program of the device changed while
	// [Device.Revision] read its revision. [Types.Check] and [Device.Types] return
	// it with [ErrStaleTypes].
	ErrProgramChanged = errors.New("ads: program changed")
	// ErrNoOnlineChangeDetection reports that a method was not opened because the
	// device has no counter of online changes; see [AllowUndetectedOnlineChange].
	ErrNoOnlineChangeDetection = errors.New("ads: the device does not tell about online changes")
	// ErrMethodResultUnavailable reports that the device answered a method call
	// with a success, and that its result cannot be returned: the program changed
	// or may have changed, or the bytes do not fit. The error also has the cause,
	// but neither [ErrNotSent] nor [ErrOutcomeUnknown], also when the check that
	// failed after the call had one.
	ErrMethodResultUnavailable = errors.New("ads: method result unavailable")
)

func contextError(ctx context.Context) error {
	err := ctx.Err()
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%w: %w", ErrTimeout, err)
	}
	return err
}

// notDone is the error of a write or a call that ended before the request that
// would have changed the device. A request before it may have failed with
// [ErrOutcomeUnknown]. That is about the request, not about the write, so it is
// hidden: the error matches [ErrNotSent] only, and every other cause.
type notDone struct {
	action, stage string // such as "call x" and "check the types"
	err           error
}

func (e *notDone) Error() string {
	return fmt.Sprintf("%s: %v: failed to %s before it: %v", e.action, ErrNotSent, e.stage, e.err)
}

// Is and As stand in for Unwrap, which would show ErrOutcomeUnknown.
func (e *notDone) Is(target error) bool {
	return target == ErrNotSent || target != ErrOutcomeUnknown && errors.Is(e.err, target)
}

func (e *notDone) As(target any) bool { return errors.As(e.err, target) }

// writes names a write for [notDone].
func writes(symbol string) string { return fmt.Sprintf("write symbol %q", symbol) }

// noResult is the error of a call that the device answered with a success, when
// something after it failed. What that says about its own request is hidden.
type noResult struct {
	method string
	err    error
}

func (e *noResult) Error() string {
	return fmt.Sprintf("call %s: %v: the device answered with a success, and then: %v", e.method, ErrMethodResultUnavailable, e.err)
}

func (e *noResult) Is(target error) bool {
	return target == ErrMethodResultUnavailable || target != ErrNotSent && target != ErrOutcomeUnknown && errors.Is(e.err, target)
}

func (e *noResult) As(target any) bool { return errors.As(e.err, target) }
