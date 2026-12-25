// SPDX-License-Identifier: MIT

package client

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"runtime"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
)

// recorder is a connection that never answers and records what it was given.
type recorder struct {
	closed chan struct{}
	once   sync.Once
	record func(data []byte) // called by the writer of the client only
}

func startRecorder(t *testing.T, record func([]byte)) *Client {
	t.Helper()
	limits, err := Limits{}.withDefaults()
	if err != nil {
		t.Fatal(err)
	}
	return start(&recorder{closed: make(chan struct{}), record: record}, localAddr, "", config{timeout: time.Minute, limits: limits})
}

func (r *recorder) Next() (ams.Header, error) { <-r.closed; return ams.Header{}, io.EOF }
func (r *recorder) Body() ([]byte, error)     { return nil, io.EOF }
func (r *recorder) Read([]byte) (int, error)  { return 0, io.EOF }
func (r *recorder) Close() error              { r.once.Do(func() { close(r.closed) }); return nil }
func (r *recorder) Write(b []byte) (int, error) {
	r.record(b[ams.HeaderLen:])
	return len(b), nil
}

// A request that ends with ErrNotSent must never reach the connection, however
// its cancellation meets the writer.
func TestNotSentIsNeverSent(t *testing.T) {
	sent := map[uint32]bool{}
	c := startRecorder(t, func(data []byte) { sent[binary.LittleEndian.Uint32(data)] = true })
	const workers, each = 8, 5000
	notSent := make([][]uint32, workers)
	var wg sync.WaitGroup
	for w := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range each {
				n := uint32(w*each + i)
				ctx, cancel := context.WithCancel(context.Background())
				go func() {
					for range n % 4 {
						runtime.Gosched()
					}
					cancel()
				}()
				_, err := c.request(ctx, ams.Addr{}, adscodec.CmdWrite, raw(binary.LittleEndian.AppendUint32(nil, n)), 0, nil)
				switch {
				case errors.Is(err, ErrNotSent):
					notSent[w] = append(notSent[w], n)
				case !errors.Is(err, ErrOutcomeUnknown):
					t.Errorf("request %d: %v", n, err)
				}
			}
		}()
	}
	wg.Wait()
	_ = c.Close()
	wrong, total := 0, 0
	for _, ids := range notSent {
		for _, n := range ids {
			total++
			if sent[n] {
				wrong++
			}
		}
	}
	if total == 0 || len(sent) == 0 {
		t.Errorf("%d requests not sent and %d sent: the test does not meet the race", total, len(sent))
	}
	if wrong > 0 {
		t.Errorf("%d requests were sent although they ended with ErrNotSent", wrong)
	}
}

// Close of a handle must not overtake an operation that uses it: the device
// could give the number to another symbol, which the operation would then hit.
func TestHandleReleasedLast(t *testing.T) {
	released, late := map[uint32]bool{}, 0
	c := startRecorder(t, func(data []byte) {
		r, err := adscodec.ParseWriteRequest(data)
		switch {
		case err != nil:
			t.Error(err)
		case r.Group == adscodec.GroupReleaseHandle:
			released[binary.LittleEndian.Uint32(r.Data)] = true
		case released[r.Offset]:
			late++
		}
	})
	const handles = 3000
	limit := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for n := range uint32(handles) {
		limit <- struct{}{}
		h := &Handle{d: c.Device(plcAddr), handle: n}
		c.takeHandles(1)
		var both sync.WaitGroup
		for i, do := range []func(context.Context) error{func(ctx context.Context) error { return h.Write(ctx, []byte{1}) }, h.Close} {
			wg.Add(1)
			both.Add(1)
			go func() {
				defer wg.Done()
				defer both.Done()
				ctx, cancel := context.WithTimeout(context.Background(), time.Duration(1+i)*time.Millisecond)
				defer cancel()
				_ = do(ctx)
			}()
		}
		go func() { both.Wait(); <-limit }()
	}
	wg.Wait()
	_ = c.Close()
	if late > 0 || len(released) == 0 {
		t.Errorf("%d operations after the release of their handle, %d handles released", late, len(released))
	}
}

// The exact ordering of the race above: the writer has the request and is about
// to send it when the caller gives up.
func TestCancelBetweenHandoverAndClaim(t *testing.T) {
	for _, claimed := range []bool{false, true} {
		limits, err := Limits{}.withDefaults()
		if err != nil {
			t.Fatal(err)
		}
		writes := 0
		c := &Client{conn: &recorder{record: func([]byte) { writes++ }}, cfg: config{timeout: time.Minute, limits: limits},
			out: make(chan *call), dead: make(chan struct{}), pending: map[uint32]*call{}}
		ctx, cancel := context.WithCancel(t.Context())
		failed := make(chan error)
		go func() {
			_, err := c.request(ctx, plcAddr, adscodec.CmdWrite, raw([]byte{1}), 0, nil)
			failed <- err
		}()
		r := <-c.out // the test is the writer
		if claimed && !c.claim(r) {
			t.Fatal("a waiting request was not claimed")
		}
		cancel()
		err = <-failed
		if claimed {
			want(t, err, ErrOutcomeUnknown, context.Canceled)
			wantNot(t, err, ErrNotSent)
			if c.memory.Load() == 0 {
				t.Error("the memory was given back while the writer has the frame")
			}
			c.written(r)
		} else {
			want(t, err, ErrNotSent, context.Canceled)
			if err := c.transmit(r); err != nil || writes != 0 {
				t.Errorf("%d writes after ErrNotSent, %v", writes, err)
			}
		}
		if m := c.memory.Load(); m != 0 {
			t.Errorf("%d bytes still counted", m)
		}
	}
}

// Close waits for the operations of the handle, or gives up without a release.
func TestHandleCloseWaits(t *testing.T) {
	run(t, nil, func(t *testing.T, c *Client, d *device) {
		for _, giveUp := range []bool{false, true} {
			h := &Handle{d: c.Device(plcAddr), handle: 7}
			c.takeHandles(1)
			first, _ := h.use()
			second, _ := h.use()
			ctx, cancel := context.WithCancel(t.Context())
			closed := make(chan error, 1)
			go func() { closed <- h.Close(ctx) }()
			synctest.Wait()
			if _, err := h.Read(ctx); !errors.Is(err, ErrHandleClosed) {
				t.Error(err)
			}
			first()
			synctest.Wait()
			if n := c.Stats().Requests; n != 0 {
				t.Errorf("released in use: %d requests", n)
			}
			if giveUp {
				cancel()
				want(t, <-closed, ErrNotSent, context.Canceled)
				second()
			} else {
				go func() { second() }()
				req, body := d.next()
				if r, err := adscodec.ParseWriteRequest(body); err != nil || r.Group != adscodec.GroupReleaseHandle {
					t.Errorf("%+v, %v", r, err)
				}
				d.send(answerTo(req), ok())
				if err := <-closed; err != nil {
					t.Error(err)
				}
				synctest.Wait() // the writer counts after the device has read
				c.stats.requests.Store(0)
			}
			cancel()
		}
		if n := c.Stats().Handles; n != 0 {
			t.Errorf("%d handles", n)
		}
	})
}

// A notification without room in the memory is read over; each subscription
// knows what it lost, and the connection goes on.
func TestNotificationWithoutMemory(t *testing.T) {
	run(t, []Option{WithLimits(Limits{Memory: 400})}, func(t *testing.T, c *Client, d *device) {
		got := make(chan Sample, 9)
		s := subscribe(t, c, d, SubscribeRequest{}, func(s Sample) { got <- s })
		many := make([]adscodec.Sample, 50)
		for i := range many {
			many[i] = adscodec.Sample{Handle: 7, Time: time.Unix(int64(i/10), 0), Data: []byte{1}}
		}
		many[3].Handle = 8
		b, _ := adscodec.AppendNotification(nil, many)
		d.notifyRaw(b)
		synctest.Wait()
		if n := s.Lost(); n != 49 {
			t.Errorf("%d samples lost, want 49", n)
		}
		if st := c.Stats(); st.Memory != 0 || st.Unmatched != 1 {
			t.Errorf("%+v", st)
		}
		// Broken ones: the header, a stamp, a sample and its data missing.
		c.memory.Add(400)
		hostile := append(bytes.Clone(b[:20]), 7, 0, 0, 0, 0xFF, 0xFF, 0xFF, 0xFF)
		for _, b := range [][]byte{b[:5], b[:10], b[:22], hostile} {
			d.notifyRaw(b)
		}
		synctest.Wait()
		c.memory.Add(-400)
		d.notify(5)
		if first := <-got; first.Lost != 49 || first.Data[0] != 5 {
			t.Errorf("%+v", first)
		}
	})
	run(t, []Option{WithLimits(Limits{Memory: 400})}, func(t *testing.T, c *Client, d *device) {
		s := subscribe(t, c, d, SubscribeRequest{Overflow: FailOnOverflow}, func(Sample) {})
		c.memory.Add(300)
		go func() { // the subscription is deleted on the device
			req, _ := d.next()
			d.send(answerTo(req), ok())
		}()
		b, _ := adscodec.AppendNotification(nil, []adscodec.Sample{{Handle: 7, Data: make([]byte, 100)}, {Handle: 7}})
		d.notifyRaw(b)
		<-s.Done()
		want(t, s.Err(), ErrOverflow)
		synctest.Wait()
		c.memory.Add(-300)
	})
}

// The data of a waiting request counts against the memory limit.
func TestRequestDataIsCounted(t *testing.T) {
	run(t, []Option{WithLimits(Limits{Memory: 1000})}, func(t *testing.T, c *Client, d *device) {
		dev, waiting := c.Device(plcAddr), make(chan error)
		go func() { waiting <- dev.Write(t.Context(), 1, 1, make([]byte, 600)) }()
		h, _ := d.next()
		want(t, dev.Write(t.Context(), 1, 1, make([]byte, 600)), ErrLimit, ErrNotSent)
		d.send(answerTo(h), ok())
		if err := <-waiting; err != nil {
			t.Error(err)
		}
	})
}
