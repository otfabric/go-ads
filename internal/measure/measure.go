// SPDX-License-Identifier: MIT

// Package measure measures what a call takes of memory and of time, for the tests that
// hold a reader of files or of answers to its bounds.
package measure

import (
	"math"
	"runtime"
	"runtime/debug"
	"slices"
	"time"
)

// Taken is what a call took. The three figures of memory are different things: a call
// can allocate much in all and have little in use at any one time.
type Taken struct {
	Allocated int           // bytes allocated in all, what came and went with what stayed
	Peak      int           // the most bytes in use at one time while it ran, beyond those before: see Of
	Kept      int           // bytes in use for what it returned, after a collection
	Samples   int           // how many times Peak was looked at while it ran
	Time      time.Duration // from its start to its end, with the looking
}

// shortest is the pause between two looks at what is in use, for the first looks of a
// call: a call of some milliseconds is looked at closely. After them the pause is three
// times what a look took, so that the looking has a quarter of the time at most, and a
// part of the time that the call has run, so that a call of minutes is looked at some
// hundred times, and each time between two looks is short for the time before it.
const (
	shortest = 200 * time.Microsecond
	first    = 32
	part     = 32
)

// Of runs f, and measures it. What f returns is kept until the measurement ends, so
// that Kept has it.
//
// Peak is the most that was in use at one of the times that another goroutine looked,
// again and again while f ran. A look is a collection, and only these run meanwhile.
// What the heap has after a collection is what was reachable when it began and all that
// was allocated since then, so that less what was allocated since then is what was in
// use at that time, and no garbage: of what only a variable of a function held then, it
// can lack what was let go while the collection ran. Peak is so never more than what
// was in use at one time, and it can be less by what was in use only between two looks:
// Samples says how many there were. It is never less than Kept, and what is in use is
// never more than Allocated.
//
// The looking allocates itself, and Allocated and Kept have that: 14 to 35 KB were
// measured for the 120 to 200 looks of a call that does nothing for 1 to 20 s. A test
// whose bound for all that is allocated is as near as that takes [Sum].
func Of(f func() any) Taken { return measured(f, true) }

// Sum runs f and measures it as Of does, without the looks: nothing else allocates
// while f runs, and Allocated is that of f alone. Peak is Allocated then, which what is
// in use at one time cannot be more than. It is for what has one bound for both.
func Sum(f func() any) Taken { return measured(f, false) }

// Usual returns the bytes that f allocates: the median of five runs, and the most that one
// of them took, for the message of a test. No collection runs meanwhile. It is for a bound
// of some KB, which one allocation of the runtime or of a goroutine that another test left
// can break. What f allocates in most runs is in the median; the fewest would hide it.
func Usual(f func()) (median, most uint64) {
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	var runs [5]uint64
	for i := range runs {
		collect()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		f()
		runtime.ReadMemStats(&after)
		runs[i] = after.TotalAlloc - before.TotalAlloc
	}
	slices.Sort(runs[:])
	return runs[len(runs)/2], runs[len(runs)-1]
}

func measured(f func() any, looks bool) Taken {
	var before, after, later runtime.MemStats
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	stop, done := make(chan struct{}), make(chan Taken)
	wait := time.NewTimer(time.Hour) // one for all pauses: a new one each time is allocated
	defer wait.Stop()
	collect()
	runtime.ReadMemStats(&before)
	go func() {
		var t Taken
		var began, ended runtime.MemStats
		running := time.Now()
		for looks {
			select {
			case <-stop:
				done <- t
				return
			default:
			}
			start := time.Now()
			runtime.ReadMemStats(&began)
			runtime.GC()
			runtime.ReadMemStats(&ended)
			t.Peak, t.Samples = max(t.Peak, size(ended.HeapAlloc)-size(ended.TotalAlloc-began.TotalAlloc)), t.Samples+1
			pause := shortest
			if t.Samples > first {
				pause = max(shortest, 3*time.Since(start), time.Since(running)/part)
			}
			wait.Reset(pause)
			select {
			case <-stop:
			case <-wait.C:
			}
		}
		<-stop
		done <- t
	}()
	start := time.Now()
	v := f()
	took := time.Since(start)
	runtime.ReadMemStats(&after)
	close(stop)
	t := <-done
	collect()
	runtime.ReadMemStats(&later)
	runtime.KeepAlive(v)
	t.Time = took
	t.Allocated = size(after.TotalAlloc - before.TotalAlloc)
	t.Kept = max(size(later.HeapAlloc)-size(before.HeapAlloc), 0)
	t.Peak = max(t.Peak-size(before.HeapAlloc), t.Kept)
	if !looks {
		t.Peak = max(t.Allocated, t.Kept)
	}
	return t
}

// collect leaves in use only what is reachable: what a collection finds free in a pool
// is freed by the next one.
func collect() {
	runtime.GC()
	runtime.GC()
}

func size(n uint64) int {
	if n > math.MaxInt {
		return math.MaxInt // where an address has 32 bits, a call can allocate more in all
	}
	return int(n)
}
