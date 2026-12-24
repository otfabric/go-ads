// SPDX-License-Identifier: MIT

// Package events hands observations to application code through a bounded
// queue, so that a slow, blocked or failing observer cannot stop the protocol.
package events

import (
	"sync"
	"sync/atomic"
	"time"
)

// Queue delivers values to one function, in order, on a goroutine of its own.
type Queue[T any] struct {
	ch      chan T
	stop    chan struct{}
	fn      func(T)
	ended   func()
	dropped atomic.Uint64

	mu      sync.Mutex
	stopped bool
}

// New starts a queue of size values. ended is called once, after Stop and the
// last call of fn. A panic in fn is dropped with its value.
func New[T any](size int, fn func(T), ended func()) *Queue[T] {
	q := &Queue[T]{ch: make(chan T, size), stop: make(chan struct{}), fn: fn, ended: ended}
	go q.run()
	return q
}

// Put adds v, or drops and counts it when the queue is full or stopped. A nil
// queue ignores it.
func (q *Queue[T]) Put(v T) {
	if q == nil {
		return
	}
	q.mu.Lock() // a value put before Stop is seen by run after it
	defer q.mu.Unlock()
	if q.stopped {
		q.dropped.Add(1)
		return
	}
	select {
	case q.ch <- v:
	default:
		q.dropped.Add(1)
	}
}

// Dropped returns the number of values that were not delivered.
func (q *Queue[T]) Dropped() uint64 {
	if q == nil {
		return 0
	}
	return q.dropped.Load()
}

// Stop ends the queue after the values it holds. It does not wait. Call it
// once.
func (q *Queue[T]) Stop() {
	if q != nil {
		q.mu.Lock()
		defer q.mu.Unlock()
		q.stopped = true
		close(q.stop)
	}
}

func (q *Queue[T]) run() {
	finished := false
	defer func() {
		if finished {
			q.ended()
		} else { // fn ended the goroutine with runtime.Goexit
			q.dropped.Add(1)
			go q.run()
		}
	}()
	for {
		select {
		case v := <-q.ch:
			q.call(v)
		case <-q.stop:
			for {
				select {
				case v := <-q.ch:
					q.call(v)
				default:
					finished = true
					return
				}
			}
		}
	}
}

func (q *Queue[T]) call(v T) {
	defer func() {
		if recover() != nil {
			q.dropped.Add(1)
		}
	}()
	q.fn(v)
}

// Limiter lets one event of a kind through each second. It is not safe for
// concurrent use.
type Limiter[K comparable] struct {
	last       map[K]time.Time
	suppressed map[K]uint64
}

// Allow reports whether an event of kind k at now may pass, and how many did
// not since the last one that did.
func (l *Limiter[K]) Allow(k K, now time.Time) (bool, uint64) {
	if l.last == nil {
		l.last, l.suppressed = map[K]time.Time{}, map[K]uint64{}
	}
	if t, ok := l.last[k]; ok && now.Sub(t) < time.Second {
		l.suppressed[k]++
		return false, 0
	}
	n := l.suppressed[k]
	l.last[k], l.suppressed[k] = now, 0
	return true, n
}
