// SPDX-License-Identifier: MIT

package client

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
)

// OverflowPolicy says what happens when the queue of a subscription is full.
type OverflowPolicy int

const (
	// DropOldest drops the oldest sample. It suits values of which only the
	// current one matters.
	DropOldest OverflowPolicy = iota
	// FailOnOverflow ends the subscription with [ErrOverflow]. It suits events
	// and sequences, where a gap must not go unnoticed.
	FailOnOverflow
)

// SubscribeRequest says what to subscribe to. The zero value of every field
// but Length is useful.
type SubscribeRequest struct {
	Group, Offset uint32
	Length        int                // bytes of each sample
	Mode          adscodec.TransMode // TransOnChange when 0
	Cycle         time.Duration      // how often the device looks; 100 ms when 0

	// MaxDelay is how long the device may collect samples. It can then send up to
	// MaxDelay / Cycle of them at once, and QueueSamples has to hold those. The
	// server of this module sends fewer than 150 at once.
	MaxDelay time.Duration

	QueueSamples int // samples waiting for the handler; 256 when 0
	QueueBytes   int // bytes waiting for the handler; 1 MiB when 0
	Overflow     OverflowPolicy
}

// Sample is one value of a subscription.
type Sample struct {
	Time time.Time // set by the device
	Data []byte    // owned by the handler
	Lost uint64    // samples dropped between the last one and this one
}

type subKey struct {
	source ams.Addr
	handle uint32
}

// sampleOverhead is counted for a sample next to its data, so that empty ones
// are not free.
const sampleOverhead = 64

// Subscription is a running device notification.
type Subscription struct {
	c       *Client
	key     subKey
	req     SubscribeRequest
	handler func(Sample)
	done    chan struct{}
	wake    chan struct{} // capacity 1

	mu    sync.Mutex
	queue []Sample
	bytes int
	lost  uint64 // in total
	gap   uint64 // not yet reported in a sample
	ended bool
	err   error
}

// Subscribe asks the device for notifications and calls handler for each
// sample. A device usually sends the current value first.
//
// The handler runs on a goroutine of the subscription, one call at a time and
// in order. It may block and call any method of the client except the Wait
// methods; what it holds up is its own subscription only. Samples wait in a
// bounded queue, see [OverflowPolicy]. A handler that panics or calls
// runtime.Goexit ends its subscription with [ErrHandler].
//
// If Subscribe fails with [ErrOutcomeUnknown], the device may send samples
// until the connection ends. They are counted as unmatched and dropped.
func (d *Device) Subscribe(ctx context.Context, r SubscribeRequest, handler func(Sample)) (*Subscription, error) {
	fail := func(err error) (*Subscription, error) {
		return nil, fmt.Errorf("subscribe %s: %w", d.addr, err)
	}
	if r.Mode == 0 {
		r.Mode = adscodec.TransOnChange
	}
	if r.Cycle == 0 {
		r.Cycle = 100 * time.Millisecond
	}
	if r.QueueSamples == 0 {
		r.QueueSamples = 256
	}
	if r.QueueBytes == 0 {
		r.QueueBytes = 1 << 20
	}
	length, err := answerLength(r.Length)
	if err != nil {
		return fail(err)
	}
	if handler == nil || r.QueueSamples < 0 || r.QueueBytes < r.Length+sampleOverhead {
		return fail(fmt.Errorf("%w: no handler, or a queue that cannot hold one sample", ErrNotSent))
	}
	data, err := adscodec.AddNotificationRequest{Group: r.Group, Offset: r.Offset, Length: length, Mode: r.Mode, MaxDelay: r.MaxDelay, Cycle: r.Cycle}.Append(nil)
	if err != nil {
		return fail(fmt.Errorf("%w: %w", ErrNotSent, err))
	}
	if err := d.c.takeSubscription(); err != nil {
		return fail(fmt.Errorf("%w: %w", ErrNotSent, err))
	}
	var kept error
	defer func() { d.c.changed(kept) }()
	s := &Subscription{c: d.c, req: r, handler: handler, done: make(chan struct{}), wake: make(chan struct{}, 1)}
	if _, err := d.c.request(ctx, d.addr, adscodec.CmdAddNotification, raw(data), 4, s); err != nil {
		d.c.releaseSubscription()
		if errors.Is(err, ErrOutcomeUnknown) {
			kept = err
		}
		return fail(err)
	}
	return s, nil
}

// takeSubscription begins to add one, until changed is called.
func (c *Client) takeSubscription() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ending {
		return ErrClosed
	}
	if c.subCount >= c.cfg.limits.Subscriptions {
		return fmt.Errorf("%w: subscriptions", ErrLimit)
	}
	c.subCount++
	c.changing++
	return nil
}

// changed ends what takeSubscription or detach began. kept is why the device may
// still have the subscription, or nil.
func (c *Client) changed(kept error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.kept = cmp.Or(c.kept, kept)
	if c.changing--; c.changing == 0 && c.quiet != nil {
		close(c.quiet)
		c.quiet = nil
	}
}

func (c *Client) releaseSubscription() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.subCount--
}

// subscribed starts a subscription when the device confirmed it. The reader
// calls it before the next frame, which may have the first sample.
func (c *Client) subscribed(r *call, data []byte) error {
	handle, err := adscodec.ParseHandle(data)
	if err != nil {
		return r.invalid(err)
	}
	s := r.sub
	s.key = subKey{r.target, handle}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return r.failed(c.err)
	}
	if c.subs[s.key] != nil {
		return r.invalid(fmt.Errorf("notification handle %d is in use", handle))
	}
	c.subs[s.key] = s
	c.startLocked(false, s.run)
	return nil
}

// push adds a sample; the reader calls it.
func (s *Subscription) push(in adscodec.Sample) {
	if len(in.Data) > s.req.Length {
		s.c.count(&s.c.stats.malformed, "malformed", fmt.Errorf("sample of %d bytes, %d were asked for", len(in.Data), s.req.Length))
		return
	}
	cost := len(in.Data) + sampleOverhead
	s.mu.Lock()
	if s.ended {
		s.mu.Unlock()
		return
	}
	for len(s.queue) >= s.req.QueueSamples || s.bytes+cost > s.req.QueueBytes || !s.c.reserve(int64(cost)) {
		if s.req.Overflow == FailOnOverflow {
			s.lose()
			s.mu.Unlock()
			s.stop(ErrOverflow)
			return
		}
		s.lose()
		if len(s.queue) == 0 { // the memory of the client is used up by others
			s.mu.Unlock()
			return
		}
		s.dropFirst()
	}
	s.bytes += cost
	s.queue = append(s.queue, Sample{Time: in.Time, Data: bytes.Clone(in.Data), Lost: s.gap})
	s.gap = 0
	s.mu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// lost1 counts a sample that the client had no memory to read.
func (s *Subscription) lost1() {
	s.mu.Lock()
	if !s.ended {
		s.lose()
	}
	s.mu.Unlock()
	if s.req.Overflow == FailOnOverflow {
		s.stop(ErrOverflow)
	}
}

func (s *Subscription) lose() {
	s.lost++
	s.gap++
	s.c.stats.lost.Add(1)
}

// dropFirst removes the first sample and keeps the gap it reported.
func (s *Subscription) dropFirst() {
	first := s.queue[0]
	s.takeFirst()
	if len(s.queue) > 0 {
		s.queue[0].Lost += first.Lost + s.gap
		s.gap = 0
	} else {
		s.gap += first.Lost
	}
}

func (s *Subscription) takeFirst() Sample {
	first := s.queue[0]
	s.queue[0] = Sample{}
	s.queue = s.queue[1:]
	cost := len(first.Data) + sampleOverhead
	s.bytes -= cost
	s.c.memory.Add(-int64(cost))
	return first
}

// run calls the handler until the subscription ends.
func (s *Subscription) run() {
	defer func() {
		s.c.releaseSubscription()
		close(s.done)
	}()
	for {
		s.mu.Lock()
		if s.ended {
			s.mu.Unlock()
			return
		}
		if len(s.queue) == 0 {
			s.mu.Unlock()
			<-s.wake
			continue
		}
		next := s.takeFirst()
		s.mu.Unlock()
		s.call(next)
	}
}

func (s *Subscription) call(sample Sample) {
	returned := false
	defer func() {
		if !returned { // a panic, or runtime.Goexit when recover returns nil
			if v := recover(); v != nil {
				s.stop(fmt.Errorf("%w: panic of type %T", ErrHandler, v))
			} else {
				s.stop(fmt.Errorf("%w: runtime.Goexit", ErrHandler))
			}
		}
	}()
	s.handler(sample)
	returned = true
}

// end ends delivery. Whoever takes a subscription out of the map of the client
// calls it, so this happens once.
func (s *Subscription) end(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ended, s.err = true, err
	for len(s.queue) > 0 {
		s.takeFirst()
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// detach ends the subscription in the client and reports whether this call did.
// Then the caller has to tell the device, and to call changed; or background
// does, on a goroutine of its own.
func (s *Subscription) detach(err error, background func()) bool {
	s.c.mu.Lock()
	mine := s.c.subs[s.key] == s
	if mine {
		delete(s.c.subs, s.key)
		s.c.changing++
		if background != nil {
			s.c.startLocked(true, background)
		}
	}
	s.c.mu.Unlock()
	if mine {
		s.end(err)
	}
	return mine
}

// stop ends a subscription that failed, and tells the device in the
// background.
func (s *Subscription) stop(err error) {
	s.detach(err, func() {
		err := s.delete(context.Background())
		if err != nil {
			s.c.logRelease(err)
		}
		s.c.changed(err)
	})
}

func (s *Subscription) delete(ctx context.Context) error {
	d := Device{s.c, s.key.source}
	return d.empty(ctx, "unsubscribe", adscodec.CmdDeleteNotification, raw(adscodec.AppendHandle(nil, s.key.handle)))
}

// Unsubscribe ends the subscription and tells the device. Samples in the queue
// are dropped, and the handler is not called again; a call in progress goes
// on, see [Subscription.Wait]. The handler may call Unsubscribe.
//
// An error means that the device may go on sending; its samples are dropped.
// Unsubscribe is safe to call more than once and from multiple goroutines;
// only the first call sends something.
func (s *Subscription) Unsubscribe(ctx context.Context) error {
	if !s.detach(nil, nil) {
		return nil
	}
	err := s.delete(ctx)
	s.c.changed(err)
	return err
}

// Shutdown ends all subscriptions, tells the device, and then ends the
// connection as [Client.Close] does. Use it at the orderly end of a program or
// of a connection: a device can keep the subscriptions of a connection that
// ended, and send samples to nobody or collect them.
//
// Subscriptions end with [ErrClosed], and new ones are refused with it. Shutdown
// waits for those that are being added or removed at this moment. Other requests
// go on until the connection ends. It does not release handles of symbols, and
// does not wait for notification handlers, so that a handler may call it.
//
// The connection is closed in any case, at the latest when ctx ends. An error
// means that a device may have kept a subscription: it did not confirm a removal,
// ctx ended first, or the connection was lost or closed before. That can also be a
// subscription from before Shutdown, for which [Device.Subscribe] or
// [Subscription.Unsubscribe] has failed. When the requests or the memory of [Limits]
// are used up, Shutdown waits until ctx ends. It is safe to call
// more than once and from multiple goroutines.
func (c *Client) Shutdown(ctx context.Context) error {
	err := c.unsubscribeAll(ctx)
	_ = c.Close()
	if err != nil {
		return fmt.Errorf("shutdown: a device may have kept subscriptions: %w", err)
	}
	return nil
}

// unsubscribeAll removes subscriptions until there are none. It returns the first
// reason why a device may have kept one.
func (c *Client) unsubscribeAll(ctx context.Context) error {
	for {
		c.mu.Lock()
		c.ending = true
		if c.err != nil || len(c.subs) == 0 && c.changing == 0 {
			err := c.kept
			if err == nil && !errors.Is(c.err, ErrClosed) {
				err = c.err
			}
			c.mu.Unlock()
			return err
		}
		subs := slices.Collect(maps.Values(c.subs))
		if c.quiet == nil && c.changing > 0 {
			c.quiet = make(chan struct{})
		}
		quiet := c.quiet
		c.mu.Unlock()

		if len(subs) > 0 {
			c.removeAll(ctx, subs)
			continue
		}
		select {
		case <-quiet:
		case <-c.dead:
		case <-ctx.Done():
			c.mu.Lock()
			defer c.mu.Unlock()
			return cmp.Or(c.kept, contextError(ctx))
		}
	}
}

// removals is how many requests of removeAll are on their way at a time.
const removals = 16

func (c *Client) removeAll(ctx context.Context, subs []*Subscription) {
	// First all of them end here: the samples in their queues can hold the memory
	// that a request needs.
	subs = slices.DeleteFunc(subs, func(s *Subscription) bool { return !s.detach(ErrClosed, nil) })
	next := make(chan *Subscription)
	var workers sync.WaitGroup
	for range min(removals, len(subs), max(1, c.cfg.limits.Requests/2)) {
		workers.Go(func() {
			for s := range next {
				c.changed(s.remove(ctx))
			}
		})
	}
	for _, s := range subs {
		next <- s
	}
	close(next)
	workers.Wait()
}

// remove is delete that waits for a free request, or for memory.
func (s *Subscription) remove(ctx context.Context) error {
	for {
		err := s.delete(ctx)
		if !errors.Is(err, ErrLimit) || !errors.Is(err, ErrNotSent) {
			return err
		}
		select {
		case <-time.After(10 * time.Millisecond):
		case <-s.c.dead:
			return err
		case <-ctx.Done():
			return fmt.Errorf("%w: %w", err, contextError(ctx))
		}
	}
}

// Done returns a channel that is closed when the subscription ended and its
// handler returned.
func (s *Subscription) Done() <-chan struct{} { return s.done }

// Wait waits for [Subscription.Done] or the end of ctx. The handler must not
// call it: it would wait for itself.
func (s *Subscription) Wait(ctx context.Context) error { return wait(ctx, s.done) }

// Err returns why the subscription ended: [ErrOverflow], [ErrHandler], or the
// error of the connection. It is nil while it runs and after Unsubscribe.
func (s *Subscription) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

// Lost returns the number of samples dropped so far. It counts at once, not
// with the next sample.
func (s *Subscription) Lost() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lost
}
