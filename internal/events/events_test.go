// SPDX-License-Identifier: MIT

package events

import (
	"runtime"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

func TestQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var got []int
		gate, ended := make(chan struct{}), make(chan struct{})
		q := New(2, func(v int) {
			<-gate
			switch v {
			case 2:
				panic("observer")
			case 3:
				runtime.Goexit()
			}
			got = append(got, v)
		}, func() { close(ended) })
		q.Put(1)
		synctest.Wait() // 1 is with the function
		q.Put(2)
		q.Put(3)
		q.Put(4) // the queue is full
		if q.Dropped() != 1 {
			t.Error(q.Dropped())
		}
		close(gate)
		synctest.Wait()
		q.Put(5)
		q.Stop()
		<-ended
		q.Put(6) // nobody would deliver it
		if !slices.Equal(got, []int{1, 5}) || q.Dropped() != 4 {
			t.Errorf("%v, %d dropped", got, q.Dropped())
		}
	})
	var none *Queue[int]
	none.Put(1)
	none.Stop()
	if none.Dropped() != 0 {
		t.Error("a nil queue drops")
	}
}

func TestLimiter(t *testing.T) {
	var l Limiter[string]
	t0 := time.Unix(100, 0)
	for _, c := range []struct {
		kind       string
		after      time.Duration
		ok         bool
		suppressed uint64
	}{{"a", 0, true, 0}, {"a", 1, false, 0}, {"b", 1, true, 0}, {"a", 2, false, 0}, {"a", time.Second, true, 2}, {"a", 2 * time.Second, true, 0}} {
		if ok, n := l.Allow(c.kind, t0.Add(c.after)); ok != c.ok || n != c.suppressed {
			t.Errorf("%s after %v: %v %d", c.kind, c.after, ok, n)
		}
	}
}
