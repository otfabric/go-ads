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
	// ErrNotSent reports that no byte of the request was sent.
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
	// ErrHandleClosed reports use of a symbol handle after its Close.
	ErrHandleClosed = errors.New("ads: symbol handle closed")
	// ErrStaleTypes reports a type table that is not that of the program the
	// device runs now, or that comes from another device or client. Read it
	// again with [Device.Types].
	ErrStaleTypes = errors.New("ads: stale type table")
)

func contextError(ctx context.Context) error {
	err := ctx.Err()
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%w: %w", ErrTimeout, err)
	}
	return err
}
