// SPDX-License-Identifier: MIT

package transaction

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/internal/transaction/contract"
	"github.com/otfabric/go-ads/internal/transaction/model"
)

// Schema identifies the structure of the values. The author of the PLC program
// declares it with that structure, and changes it with it. The caller gives the
// one it was written for.
type Schema [16]byte

// Block is a function block instance that takes transactions, with the types
// its values are converted with. Any number of goroutines may use it. It keeps
// nothing open on the device.
type Block struct {
	d      *client.Device
	types  *client.Types
	name   string
	values string // type
	schema Schema
}

// Open checks that the function block name of the device has the contract and
// the schema, and that the device tells about online changes. types is that of
// the same device and client; see [client.Device.Types].
//
// An error matches [client.ErrNotSent] and the cause: [ErrIncompatible],
// [client.ErrNoOnlineChangeDetection], [client.ErrStaleTypes] or that of a
// request. No option makes up for a device that lacks something.
//
// After an online change the block is of no use: Prepare and Submit fail with
// [client.ErrStaleTypes]. Read the types and open it again.
func Open(ctx context.Context, d *client.Device, types *client.Types, name string, schema Schema) (*Block, error) {
	fail := func(err error) (*Block, error) {
		return nil, &failure{fmt.Sprintf("open %q", name), NotSent, err}
	}
	if err := types.Check(ctx); err != nil {
		return fail(err)
	}
	if r := types.Revision(); !r.HasOnlineChanges || !r.HasTimestamp {
		return fail(fmt.Errorf("%w: %v", client.ErrNoOnlineChangeDetection, r))
	}
	values, err := check(ctx, d, types, name)
	if err != nil {
		return fail(err)
	}
	b := &Block{d: d, types: types, name: name, values: values, schema: schema}
	if _, err := b.describe(ctx); err != nil {
		return fail(err)
	}
	return b, nil
}

// check returns the type of the values of a function block with the contract.
func check(ctx context.Context, d *client.Device, types *client.Types, name string) (string, error) {
	symbol, err := d.Symbol(ctx, name)
	if err != nil {
		return "", err
	}
	return contract.Check(types, symbol.Type)
}

func (b *Block) describe(ctx context.Context) (model.Description, error) {
	r, err := b.d.CallMethod(ctx, b.types, b.name, contract.Describe, nil)
	if err != nil {
		return model.Description{}, err
	}
	d, err := contract.ToDescription(r.Return)
	if err != nil {
		return d, fmt.Errorf("%w: %w", client.ErrInvalidAnswer, err)
	}
	if d.Version != model.Version || d.Schema != model.Schema(b.schema) {
		return d, fmt.Errorf("%w: version %d, schema %x", ErrIncompatible, d.Version, d.Schema)
	}
	return d, nil
}

// Prepare converts the values and makes a transaction for them. It asks the
// program for its generation and changes nothing. Store the receipt before you
// submit it.
//
// An error matches [client.ErrNotSent] and the cause, such as [ErrNoTransactions].
// Every call makes a new transaction. To try the same one again, submit its
// receipt again.
func (b *Block) Prepare(ctx context.Context, values any) (Receipt, error) {
	fail := func(err error) (Receipt, error) {
		return Receipt{}, &failure{fmt.Sprintf("prepare for %q", b.name), NotSent, err}
	}
	encoded, err := b.types.Encode(b.values, values)
	if err != nil {
		return fail(err)
	}
	d, err := b.describe(ctx)
	if err != nil {
		return fail(err)
	}
	r := b.types.Revision()
	t, err := model.Prepare(d, model.Schema(b.schema), model.Revision{OnlineChanges: r.OnlineChanges, Timestamp: r.Timestamp}, encoded)
	if err != nil {
		return fail(err)
	}
	return newReceipt(b.d.Addr(), b.name, t), nil
}

// Submit hands the values to the program once, and waits until it has decided
// or ctx ends. values has to be what the receipt was prepared with, or nothing
// is sent and the error matches [ErrValuesChanged]. The digest of the receipt is
// compared with the bytes that are sent.
//
// Without an error the outcome is final. It can be [Rejected]: look at it. With
// an error, the package documentation says what is known. When no valid answer to
// the Submit came back, the program is asked for the status, once. The Submit is
// never repeated.
//
// To submit the same receipt again is safe: the program applies a transaction at
// most once, and answers with what it has.
func (b *Block) Submit(ctx context.Context, receipt Receipt, values any) (Result, error) {
	const action = "submit"
	s := receipt.s
	switch {
	case s == nil:
		return Result{Outcome: NotSent}, &failure{action, NotSent, ErrReceipt}
	case !s.is(b.d.Addr(), b.name) || s.id.Schema != model.Schema(b.schema):
		return s.refused(action, fmt.Errorf("%w: the block is %q on %v", ErrReceipt, b.name, b.d.Addr()))
	}
	// The values are converted once, by the call. What the receipt is compared
	// with are the bytes that go out: the program does not check the digest.
	compared := false
	r, err := b.d.CallMethod(ctx, b.types, b.name, contract.Submit, map[string]any{
		contract.Identity: contract.FromIdentity(s.id), contract.Values: values,
	}, client.WithInputCheck(func(inputs []byte) error {
		err := s.submitting(inputs[contract.IdentitySize:])
		compared = err == nil
		return err
	}))
	switch {
	case !compared: // so nothing was sent, and the values can be others
		return s.refused(action, err)
	case errors.Is(err, client.ErrNotSent):
		s.notSent()
		return s.result(action, err)
	}
	a := &asker{d: b.d, types: b.types, s: s}
	return s.result(action, a.finish(ctx, model.RequestSubmit, r.Return, err))
}

// Status asks the program once what became of a transaction, and changes
// nothing. c is a connection to the router of the device. It reads the types of
// the device, so it works in another process and after an online change.
//
// Without an error the outcome is final. That the program has no record is
// [ErrNoRecord], and proves nothing: only [Cancel] does.
func Status(ctx context.Context, c *client.Client, receipt Receipt) (Result, error) {
	return ask(ctx, c, receipt, model.RequestStatus)
}

// Cancel makes sure that a transaction is not applied from now on, and waits
// until the program has decided or ctx ends. Without an error the outcome is
// final, and it can be [Applied]: the program was faster. A Submit that arrives
// later is not applied.
//
// The cancellation is sent once. When no valid answer comes back, the program is
// asked for the status, once.
func Cancel(ctx context.Context, c *client.Client, receipt Receipt) (Result, error) {
	return ask(ctx, c, receipt, model.RequestCancel)
}

func ask(ctx context.Context, c *client.Client, receipt Receipt, q model.Request) (Result, error) {
	action := methods[q]
	s := receipt.s
	if s == nil {
		return Result{}, &failure{action, Unknown, ErrReceipt}
	}
	a := &asker{d: c.Device(s.device), s: s}
	v, err := a.call(ctx, q)
	if q == model.RequestStatus {
		_, err = s.learn(q, v, err)
		if err == nil && s.outcome() == Pending {
			err = errNotDecided
		}
		return s.result(action, err)
	}
	return s.result(action, a.finish(ctx, q, v, err))
}

var methods = map[model.Request]string{model.RequestSubmit: contract.Submit, model.RequestStatus: contract.Status, model.RequestCancel: contract.Cancel}

var errNotDecided = errors.New("the program has not decided yet")

// The time between two questions for the status, which doubles from the first
// to the last.
const (
	pollFirst = 20 * time.Millisecond
	pollLast  = 500 * time.Millisecond
)

// asker asks about one transaction. It reads the types again when they are
// stale, because the question does not depend on the program.
type asker struct {
	d     *client.Device
	types *client.Types // nil: to be read
	s     *state
}

// call calls Status or Cancel. A Cancel is sent at most once.
func (a *asker) call(ctx context.Context, q model.Request) (v any, err error) {
	for range 3 { // a program that changes all the time gets no answer
		if v, err = a.try(ctx, q); !errors.Is(err, client.ErrStaleTypes) || q == model.RequestCancel && !errors.Is(err, client.ErrNotSent) {
			break
		}
		a.types = nil
	}
	return v, err
}

func (a *asker) try(ctx context.Context, q model.Request) (any, error) {
	if a.types == nil {
		types, err := a.d.Types(ctx)
		if err == nil {
			_, err = check(ctx, a.d, types, a.s.instance)
		}
		if err != nil {
			return nil, &failure{"read the methods", NotSent, err}
		}
		a.types = types
	}
	r, err := a.d.CallMethod(ctx, a.types, a.s.instance, methods[q], map[string]any{contract.Identity: contract.FromIdentity(a.s.id)})
	return r.Return, err
}

// finish takes the answer to a Submit or a Cancel, and waits for a final state.
func (a *asker) finish(ctx context.Context, q model.Request, v any, err error) error {
	sent := !errors.Is(err, client.ErrNotSent)
	answered, err := a.s.learn(q, v, err)
	if !answered && sent && ctx.Err() == nil {
		// The program can have it all the same.
		v, again := a.call(ctx, model.RequestStatus)
		if _, again = a.s.learn(model.RequestStatus, v, again); again != nil {
			return fmt.Errorf("%w; and then the status: %w", err, again)
		}
		err = nil
	}
	if err != nil {
		return err
	}
	for wait := pollFirst; a.s.outcome() == Pending; wait = min(2*wait, pollLast) {
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ended(ctx)
		case <-timer.C:
		}
		v, err := a.call(ctx, model.RequestStatus)
		if err != nil && ctx.Err() != nil {
			return ended(ctx) // the last answer still holds
		}
		if _, err := a.s.learn(model.RequestStatus, v, err); err != nil {
			return err
		}
	}
	return nil
}

func ended(ctx context.Context) error {
	err := ctx.Err()
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%w: %w", client.ErrTimeout, err)
	}
	return err
}
