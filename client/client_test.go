// SPDX-License-Identifier: MIT

package client

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"log/slog"
	"net"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/internal/pipe"
	"github.com/otfabric/go-ads/internal/transport"
)

var (
	localAddr = ams.Addr{NetID: ams.NetID{192, 0, 2, 20, 1, 1}, Port: 33000}
	plcAddr   = ams.Addr{NetID: ams.NetID{192, 0, 2, 10, 1, 1}, Port: 851}
)

// device is the other end of a client's connection, played by the test.
type device struct {
	t testing.TB
	*transport.TCP
	raw net.Conn
}

// run gives the test a client and the device it is connected to, in a bubble:
// time is not real, and a goroutine left at the end fails the test.
func run(t *testing.T, opts []Option, test func(t *testing.T, c *Client, d *device)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		a, b := pipe.Conns("192.0.2.20:1", "192.0.2.10:48898")
		opts := append([]Option{WithDialer(func(context.Context, string, string) (net.Conn, error) { return a, nil })}, opts...)
		c, err := Dial(t.Context(), "192.0.2.10", opts...)
		if err != nil {
			t.Fatal(err)
		}
		d := &device{t, transport.NewTCP(b, 1<<20, time.Hour), b}
		test(t, c, d)
		_ = c.Close()
		_ = c.Close()
		_ = d.Close()
		<-c.Done()
		if m := c.Stats().Memory; m != 0 {
			t.Errorf("%d bytes still counted", m)
		}
	})
}

// next returns the next request. It answers for the variables about the program
// itself: this device has none, as one without TwinCAT 3.
func (d *device) next() (ams.Header, []byte) {
	for {
		h, b := d.nextOfAll()
		if !bytes.Contains(b, []byte("TwinCAT_SystemInfoVarList")) {
			return h, b
		}
		d.send(answerTo(h), number(uint32(adscodec.CodeSymbolNotFound)))
	}
}

// nextOfAll returns the next request, whatever it is.
func (d *device) nextOfAll() (ams.Header, []byte) {
	d.t.Helper()
	h, err := d.Next()
	if err != nil {
		d.t.Errorf("device: %v", err)
		runtime.Goexit()
	}
	b, _ := d.Body()
	return h, b
}

func (d *device) send(h ams.Header, data []byte) {
	h.Length = uint32(len(data))
	if _, err := d.Write(append(h.Append(nil), data...)); err != nil {
		d.t.Logf("device: %v", err)
	}
}

func answerTo(h ams.Header) ams.Header {
	h.Target, h.Source = h.Source, h.Target
	h.StateFlags |= adscodec.FlagResponse
	return h
}

func ok(data ...byte) []byte { return append([]byte{0, 0, 0, 0}, data...) }

func counted(data ...byte) []byte {
	b, _ := adscodec.AppendCounted(ok(), data)
	return b
}

func want(t testing.TB, err error, targets ...error) {
	t.Helper()
	for _, target := range targets {
		if !errors.Is(err, target) {
			t.Errorf("error %v does not match %v", err, target)
		}
	}
}

func wantNot(t testing.TB, err, target error) {
	t.Helper()
	if errors.Is(err, target) {
		t.Errorf("error %v matches %v", err, target)
	}
}

func TestDefaults(t *testing.T) {
	run(t, nil, func(t *testing.T, c *Client, d *device) {
		if c.LocalAddr() != localAddr {
			t.Error(c.LocalAddr())
		}
		if c.Err() != nil {
			t.Error(c.Err())
		}
		go func() {
			h, _ := d.next()
			if h.Target != plcAddr || h.Source != localAddr || h.StateFlags != 4 {
				t.Errorf("%+v", h)
			}
			d.send(answerTo(h), ok(5, 0, 1, 0))
		}()
		if s, err := c.Device(plcAddr).State(t.Context()); err != nil || s != (adscodec.DeviceState{ADS: 5, Device: 1}) {
			t.Error(s, err)
		}
	})
}

func TestDialFails(t *testing.T) {
	boom := errors.New("boom")
	dial := func(c net.Conn, err error) Option {
		return WithDialer(func(context.Context, string, string) (net.Conn, error) { return c, err })
	}
	if _, err := Dial(t.Context(), "x", dial(nil, boom)); !errors.Is(err, boom) {
		t.Error(err)
	}
	a, b := pipe.Conns("[2001:db8::1]:1", "[2001:db8::2]:2")
	if _, err := Dial(t.Context(), "x", dial(a, nil)); err == nil {
		t.Error("made a NetID from an IPv6 address")
	}
	if _, err := b.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Error("the connection is still open:", err)
	}
	for _, o := range []Option{WithRequestTimeout(0), WithFrameTimeout(-1), WithLimits(Limits{Requests: -1})} {
		if _, err := Dial(t.Context(), "x", o, dial(nil, boom)); err == nil || errors.Is(err, boom) {
			t.Error("connected with an invalid option:", err)
		}
	}
}

// L1, L2, L3: Close ends a waiting request, and later ones are not sent.
func TestClose(t *testing.T) {
	run(t, []Option{WithLocalAddr(localAddr)}, func(t *testing.T, c *Client, d *device) {
		waiting := make(chan error)
		go func() { _, err := c.Device(plcAddr).State(t.Context()); waiting <- err }()
		d.next()
		var wg sync.WaitGroup
		for range 3 {
			wg.Go(func() { _ = c.Close() })
		}
		err := <-waiting
		wg.Wait()
		want(t, err, ErrClosed, ErrOutcomeUnknown)
		_, err = c.Device(plcAddr).State(t.Context())
		want(t, err, ErrClosed, ErrNotSent)
		wantNot(t, err, ErrOutcomeUnknown)
		want(t, c.Err(), ErrClosed)
		<-c.Disconnected()
	})
}

func TestConnectionLost(t *testing.T) {
	run(t, nil, func(t *testing.T, c *Client, d *device) {
		waiting := make(chan error)
		go func() { waiting <- c.Device(plcAddr).Write(t.Context(), 1, 2, []byte{3}) }()
		d.next()
		synctest.Wait() // the write has returned
		_ = d.Close()
		err := <-waiting
		want(t, err, ErrConnectionLost, ErrOutcomeUnknown, io.EOF)
		wantNot(t, err, ErrClosed)
		<-c.Disconnected()
		want(t, c.Err(), ErrConnectionLost)
	})
}

// L4: a peer that does not read. Only the request the writer has may have
// been sent.
func TestBlockedWrite(t *testing.T) {
	run(t, []Option{WithRequestTimeout(time.Second), WithFrameTimeout(3 * time.Second)}, func(t *testing.T, c *Client, d *device) {
		dev := c.Device(plcAddr)
		first := make(chan error)
		go func() { first <- dev.Write(t.Context(), 1, 1, []byte{1}) }()
		synctest.Wait()
		_, err := dev.State(t.Context())
		want(t, err, ErrNotSent, ErrTimeout, context.DeadlineExceeded)
		want(t, <-first, ErrOutcomeUnknown, ErrTimeout)
		third := make(chan error)
		go func() {
			_, err := dev.c.request(context.WithoutCancel(t.Context()), plcAddr, 4, raw(nil), 4, nil)
			third <- err
		}()
		<-third
		<-c.Disconnected() // after the frame timeout
		want(t, c.Err(), ErrConnectionLost)
	})
}

// L6 and L7: a cancelled request frees its slot, and its late answer completes
// no other.
func TestCancelAndLateAnswer(t *testing.T) {
	run(t, []Option{WithLimits(Limits{Requests: 1})}, func(t *testing.T, c *Client, d *device) {
		dev := c.Device(plcAddr)
		ctx, cancel := context.WithCancel(t.Context())
		waiting := make(chan error)
		go func() { _, err := dev.Read(ctx, 1, 1, 1); waiting <- err }()
		old, _ := d.next()
		_, err := dev.Read(t.Context(), 1, 1, 1)
		want(t, err, ErrLimit, ErrNotSent)
		cancel()
		err = <-waiting
		want(t, err, context.Canceled, ErrOutcomeUnknown)
		wantNot(t, err, ErrTimeout)
		synctest.Wait() // the writer is done with the frame
		if s := c.Stats(); s.Pending != 0 || s.Memory != 0 {
			t.Errorf("%+v", s)
		}
		_, err = dev.Read(ctx, 1, 1, 1)
		want(t, err, context.Canceled, ErrNotSent)

		go func() {
			h, _ := d.next()
			d.send(answerTo(old), counted(1)) // late
			wrong := answerTo(h)
			wrong.Command = adscodec.CmdWrite
			d.send(wrong, ok())
			wrong = answerTo(h)
			wrong.Source.Port++
			d.send(wrong, counted(2))
			wrong = answerTo(h)
			wrong.Target.Port++
			d.send(wrong, counted(3))
			d.send(h, nil) // a request
			d.send(answerTo(h), counted(4))
		}()
		b, err := dev.Read(t.Context(), 1, 1, 1)
		if err != nil || !bytes.Equal(b, []byte{4}) {
			t.Errorf("%x, %v", b, err)
		}
		if s := c.Stats(); s.Unmatched != 5 || s.Answers != 1 {
			t.Errorf("%+v", s)
		}
	})
}

func TestTimeout(t *testing.T) {
	run(t, nil, func(t *testing.T, c *Client, d *device) {
		go d.next()
		start := time.Now()
		_, err := c.Device(plcAddr).Info(t.Context())
		want(t, err, ErrTimeout, context.DeadlineExceeded, ErrOutcomeUnknown)
		if time.Since(start) != 5*time.Second {
			t.Error(time.Since(start))
		}
	})
}

// Every answer here is wrong, and only its own request fails.
func TestInvalidAnswers(t *testing.T) {
	run(t, nil, func(t *testing.T, c *Client, d *device) {
		dev := c.Device(plcAddr)
		ctx := t.Context()
		calls := map[string]struct {
			do     func() error
			answer []byte
		}{
			"no return code":     {func() error { return dev.Write(ctx, 1, 1, nil) }, []byte{0}},
			"too long":           {func() error { return dev.Write(ctx, 1, 1, nil) }, ok(1)},
			"longer than wanted": {func() error { _, err := dev.Read(ctx, 1, 1, 1); return err }, counted(1, 2)},
			"wrong count":        {func() error { _, err := dev.Read(ctx, 1, 1, 9); return err }, ok(9, 0, 0, 0, 1)},
			"short info":         {func() error { _, err := dev.Info(ctx); return err }, ok(1)},
			"short state":        {func() error { _, err := dev.State(ctx); return err }, ok(1)},
			"short upload info":  {func() error { _, err := dev.Symbols(ctx); return err }, counted(1)},
			"short symbol":       {func() error { _, err := dev.Symbol(ctx, "a"); return err }, counted(1)},
			"short handle": {func() error {
				_, err := dev.Subscribe(ctx, SubscribeRequest{Length: 1}, func(Sample) {})
				return err
			}, ok(1)},
		}
		for name, call := range calls {
			go func() {
				h, _ := d.next()
				d.send(answerTo(h), call.answer)
			}()
			err := call.do()
			if !errors.Is(err, ErrInvalidAnswer) || !errors.Is(err, ErrOutcomeUnknown) {
				t.Errorf("%s: %v", name, err)
			}
		}
		if s := c.Stats(); s.Malformed != uint64(len(calls)) || s.Subscriptions != 0 || c.Err() != nil {
			t.Errorf("%+v, %v", s, c.Err())
		}
	})
}

func TestReturnCodes(t *testing.T) {
	run(t, nil, func(t *testing.T, c *Client, d *device) {
		go func() {
			h, _ := d.next()
			d.send(answerTo(h), []byte{0x08, 0x07, 0, 0})
			h, _ = d.next()
			h = answerTo(h)
			h.ErrorCode = 7
			d.send(h, nil)
		}()
		for _, code := range []adscodec.ReturnCode{adscodec.CodeBusy, adscodec.CodeTargetMachineNotFound} {
			err := c.Device(plcAddr).WriteControl(t.Context(), adscodec.StateStop, 0, nil)
			want(t, err, code)
			wantNot(t, err, ErrOutcomeUnknown)
		}
	})
}

func TestFramingEndsConnection(t *testing.T) {
	run(t, nil, func(t *testing.T, c *Client, d *device) {
		go func() { _, _ = d.raw.Write(bytes.Repeat([]byte{0xFF}, 38)) }()
		<-c.Disconnected()
		want(t, c.Err(), ErrConnectionLost, transport.ErrFraming)
		if c.Stats().Malformed != 1 {
			t.Errorf("%+v", c.Stats())
		}
	})
}

func TestLimits(t *testing.T) {
	run(t, []Option{WithLimits(Limits{FrameData: 1000, Memory: 1100, Symbols: 2, Handles: 1, Subscriptions: 1})}, func(t *testing.T, c *Client, d *device) {
		dev, ctx := c.Device(plcAddr), t.Context()
		for name, do := range map[string]func() error{
			"write too long":  func() error { return dev.Write(ctx, 1, 1, make([]byte, 1001)) },
			"read too long":   func() error { _, err := dev.Read(ctx, 1, 1, 1000); return err },
			"negative length": func() error { _, err := dev.Read(ctx, 1, 1, -1); return err },
			"negative too":    func() error { _, err := dev.ReadWrite(ctx, 1, 1, -1, nil); return err },
			"and here": func() error {
				_, err := dev.Subscribe(ctx, SubscribeRequest{Length: -1}, func(Sample) {})
				return err
			},
		} {
			err := do()
			if !errors.Is(err, ErrLimit) || !errors.Is(err, ErrNotSent) {
				t.Errorf("%s: %v", name, err)
			}
		}
		waiting := make(chan error)
		go func() { _, err := dev.Read(ctx, 1, 1, 900); waiting <- err }()
		h, _ := d.next()
		_, err := dev.Read(ctx, 1, 1, 900) // the memory is taken
		want(t, err, ErrLimit, ErrNotSent)
		d.send(answerTo(h), counted())
		if err := <-waiting; err != nil {
			t.Error(err)
		}
		for _, info := range []adscodec.UploadInfo{{Symbols: 3, SymbolBytes: 1}, {Symbols: 1, SymbolBytes: 1 << 31}} {
			go func() { h, _ := d.next(); d.send(answerTo(h), counted(info.Append(nil)...)) }()
			_, err := dev.Symbols(ctx)
			want(t, err, ErrLimit)
		}
		if !c.takeHandles(1) || c.takeHandles(1) || c.takeSubscription() != nil || !errors.Is(c.takeSubscription(), ErrLimit) {
			t.Error("limits of handles and subscriptions")
		}
		_, err = dev.Subscribe(ctx, SubscribeRequest{Length: 1}, func(Sample) {})
		want(t, err, ErrLimit, ErrNotSent)
	})
}

func TestSubscribeArguments(t *testing.T) {
	run(t, nil, func(t *testing.T, c *Client, d *device) {
		h := func(Sample) {}
		for _, r := range []SubscribeRequest{{Length: 1, QueueSamples: -1}, {Length: 100, QueueBytes: 100}, {Length: 1, Cycle: time.Hour}} {
			_, err := c.Device(plcAddr).Subscribe(t.Context(), r, h)
			want(t, err, ErrNotSent)
		}
		_, err := c.Device(plcAddr).Subscribe(t.Context(), SubscribeRequest{Length: 1}, nil)
		want(t, err, ErrNotSent)
	})
}

// subscribe subscribes with handle 7.
func subscribe(t *testing.T, c *Client, d *device, r SubscribeRequest, handler func(Sample)) *Subscription {
	t.Helper()
	go func() {
		h, _ := d.next()
		d.send(answerTo(h), ok(7, 0, 0, 0))
	}()
	if r.Length == 0 {
		r.Length = 1
	}
	s, err := c.Device(plcAddr).Subscribe(t.Context(), r, handler)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (d *device) notify(values ...byte) {
	for _, v := range values {
		b, _ := adscodec.AppendNotification(nil, []adscodec.Sample{{Handle: 7, Time: time.Now(), Data: []byte{v}}})
		d.notifyRaw(b)
	}
}

func (d *device) notifyRaw(b []byte) {
	d.send(ams.Header{Target: localAddr, Source: plcAddr, Command: adscodec.CmdNotification, StateFlags: 4}, b)
}

func TestSubscription(t *testing.T) {
	run(t, nil, func(t *testing.T, c *Client, d *device) {
		got := make(chan Sample, 9)
		s := subscribe(t, c, d, SubscribeRequest{}, func(s Sample) { got <- s })
		d.notify(1, 2)
		for _, v := range []byte{1, 2} {
			if s := <-got; !bytes.Equal(s.Data, []byte{v}) || s.Lost != 0 || !s.Time.Equal(time.Now()) {
				t.Errorf("%+v", s)
			}
		}
		// Another source, another handle and a sample that is too long.
		b, _ := adscodec.AppendNotification(nil, []adscodec.Sample{{Handle: 8, Data: []byte{1}}, {Handle: 7, Data: []byte{1, 2}}})
		d.notifyRaw(b)
		b, _ = adscodec.AppendNotification(nil, []adscodec.Sample{{Handle: 7, Data: []byte{9}}})
		other := plcAddr
		other.Port++
		d.send(ams.Header{Target: localAddr, Source: other, Command: 8, StateFlags: 4}, b)
		// A second subscription for which the device gives the same handle.
		go func() { h, _ := d.next(); d.send(answerTo(h), ok(7, 0, 0, 0)) }()
		_, err := c.Device(plcAddr).Subscribe(t.Context(), SubscribeRequest{Length: 1}, func(Sample) {})
		want(t, err, ErrInvalidAnswer)

		go func() {
			h, data := d.next()
			if h.Command != adscodec.CmdDeleteNotification || binary.LittleEndian.Uint32(data) != 7 {
				t.Errorf("%+v %x", h, data)
			}
			d.send(answerTo(h), ok())
		}()
		if err := s.Unsubscribe(t.Context()); err != nil {
			t.Error(err)
		}
		if err := s.Unsubscribe(t.Context()); err != nil {
			t.Error(err)
		}
		if err := s.Wait(t.Context()); err != nil || s.Err() != nil {
			t.Error(err, s.Err())
		}
		d.notify(3)
		synctest.Wait()
		if s := c.Stats(); len(got) != 0 || s.Unmatched != 3 || s.Malformed != 2 || s.Subscriptions != 0 {
			t.Errorf("%d samples, %+v", len(got), s)
		}
	})
}

// The .NET server: strict by default, and accepted by name.
func TestNotificationLength(t *testing.T) {
	short, _ := adscodec.AppendNotification(nil, []adscodec.Sample{{Handle: 7, Data: []byte{5}}})
	short[0] -= 4
	var log bytes.Buffer
	logger := WithLogger(slog.New(slog.NewTextHandler(&log, nil)))
	run(t, []Option{logger}, func(t *testing.T, c *Client, d *device) {
		subscribe(t, c, d, SubscribeRequest{}, func(Sample) { t.Error("strict decoding accepted it") })
		d.notifyRaw(short)
		synctest.Wait()
		if s := c.Stats(); s.Malformed != 1 || c.Err() != nil {
			t.Errorf("%+v, %v", s, c.Err())
		}
	})
	if !strings.Contains(log.String(), "WithCompatibility(DotNetNotificationLength)") {
		t.Errorf("the log does not name the option:\n%s", &log)
	}
	run(t, []Option{WithCompatibility(DotNetNotificationLength)}, func(t *testing.T, c *Client, d *device) {
		got := make(chan Sample, 1)
		subscribe(t, c, d, SubscribeRequest{}, func(s Sample) { got <- s })
		d.notifyRaw(short)
		if s := <-got; s.Data[0] != 5 || c.Stats().Compatibility != 1 {
			t.Errorf("%+v %+v", s, c.Stats())
		}
	})
}

// L11, L12, C1: a slow handler loses its own oldest samples, and nothing else
// waits for it.
func TestDropOldest(t *testing.T) {
	run(t, nil, func(t *testing.T, c *Client, d *device) {
		gate, got := make(chan struct{}), make(chan Sample, 9)
		s := subscribe(t, c, d, SubscribeRequest{QueueSamples: 2}, func(s Sample) { <-gate; got <- s })
		d.notify(0)
		synctest.Wait() // 0 is with the handler
		d.notify(1, 2, 3, 4)
		go func() { h, _ := d.next(); d.send(answerTo(h), ok(5, 0, 0, 0)) }()
		if _, err := c.Device(plcAddr).State(t.Context()); err != nil {
			t.Error("the handler holds up a request:", err)
		}
		if s.Lost() != 2 || c.Stats().SamplesLost != 2 {
			t.Error("lost", s.Lost(), "before another sample arrived")
		}
		close(gate)
		for _, w := range []struct {
			v    byte
			lost uint64
		}{{0, 0}, {3, 2}, {4, 0}} {
			if s := <-got; s.Data[0] != w.v || s.Lost != w.lost {
				t.Errorf("%v lost %d, want %+v", s.Data, s.Lost, w)
			}
		}
	})
}

// With a queue of one, and with the memory of the client used up, the loss is
// carried to the next sample that is delivered.
func TestDropOldestAlone(t *testing.T) {
	run(t, []Option{WithLimits(Limits{Memory: 500})}, func(t *testing.T, c *Client, d *device) {
		gate, got := make(chan struct{}), make(chan Sample, 9)
		s := subscribe(t, c, d, SubscribeRequest{QueueSamples: 1}, func(s Sample) { <-gate; got <- s })
		d.notify(0)
		synctest.Wait()
		d.notify(1, 2, 3)
		synctest.Wait()
		c.memory.Add(499) // others take the rest
		d.notify(4)
		synctest.Wait()
		c.memory.Add(-499)
		d.notify(5)
		synctest.Wait()
		close(gate)
		if a, b := <-got, <-got; a.Data[0] != 0 || b.Data[0] != 5 || b.Lost != 4 || s.Lost() != 4 {
			t.Errorf("%+v %+v, lost %d", a, b, s.Lost())
		}
	})
}

func TestFailOnOverflow(t *testing.T) {
	run(t, nil, func(t *testing.T, c *Client, d *device) {
		gate, calls := make(chan struct{}), 0
		s := subscribe(t, c, d, SubscribeRequest{QueueBytes: 70, Overflow: FailOnOverflow}, func(Sample) { calls++; <-gate })
		d.notify(1)
		synctest.Wait()
		d.notify(2)
		d.notify(3)
		h, _ := d.next() // the device is told, while the handler still runs
		if h.Command != adscodec.CmdDeleteNotification {
			t.Errorf("%+v", h)
		}
		d.send(answerTo(h), ok())
		want(t, s.Err(), ErrOverflow)
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		want(t, s.Wait(ctx), ErrTimeout)
		close(gate)
		<-s.Done()
		if calls != 1 || s.Lost() != 1 {
			t.Errorf("%d calls, lost %d", calls, s.Lost())
		}
	})
}

// L10, C2, C4, C10.
func TestHandlers(t *testing.T) {
	for name, c := range map[string]struct {
		handler func(c *Client, s *Subscription)
		want    error
	}{
		"panic":  {func(*Client, *Subscription) { panic("application") }, ErrHandler},
		"goexit": {func(*Client, *Subscription) { runtime.Goexit() }, ErrHandler},
		"close":  {func(c *Client, _ *Subscription) { _ = c.Close() }, ErrClosed},
		"unsubscribe": {func(_ *Client, s *Subscription) {
			_ = s.Unsubscribe(context.Background())
		}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			run(t, nil, func(t *testing.T, cl *Client, d *device) {
				subs := make(chan *Subscription, 1)
				s := subscribe(t, cl, d, SubscribeRequest{}, func(Sample) { c.handler(cl, <-subs) })
				subs <- s
				d.notify(1)
				if name != "close" {
					h, _ := d.next()
					d.send(answerTo(h), []byte{0x14, 0x07, 0, 0}) // refused: nothing changes
				}
				<-s.Done()
				if c.want == nil && s.Err() != nil {
					t.Error(s.Err())
				} else if c.want != nil {
					want(t, s.Err(), c.want)
				}
			})
		})
	}
}

// C11: Close does not wait for a handler; Done does.
func TestCloseWithBlockedHandler(t *testing.T) {
	run(t, nil, func(t *testing.T, c *Client, d *device) {
		gate := make(chan struct{})
		s := subscribe(t, c, d, SubscribeRequest{}, func(Sample) { <-gate })
		d.notify(1, 2)
		synctest.Wait()
		_ = c.Close()
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		want(t, c.Wait(ctx), ErrTimeout)
		want(t, s.Err(), ErrClosed)
		close(gate)
		if err := c.Wait(t.Context()); err != nil {
			t.Error(err)
		}
	})
}

type blockedLog struct {
	slog.Handler
	gate *chan struct{}
}

func (blockedLog) Enabled(context.Context, slog.Level) bool    { return true }
func (h blockedLog) Handle(context.Context, slog.Record) error { <-*h.gate; return nil }

func TestBlockedLogger(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gate := make(chan struct{}) // of the bubble
		a, b := pipe.Conns("192.0.2.20:1", "192.0.2.10:48898")
		c, err := Dial(t.Context(), "x", WithLogger(slog.New(blockedLog{slog.DiscardHandler, &gate})),
			WithDialer(func(context.Context, string, string) (net.Conn, error) { return a, nil }))
		if err != nil {
			t.Fatal(err)
		}
		d := &device{t, transport.NewTCP(b, 1<<20, time.Hour), b}
		for range 70 {
			d.notify(1) // no subscription
			time.Sleep(time.Second)
		}
		if s := c.Stats(); s.LogDropped == 0 || s.Unmatched != 70 {
			t.Errorf("%+v", s)
		}
		_ = c.Close()
		close(gate)
		<-c.Done()
	})
}

func TestLoggerRate(t *testing.T) {
	var log bytes.Buffer
	run(t, []Option{WithLogger(slog.New(slog.NewTextHandler(&log, nil)))}, func(t *testing.T, c *Client, d *device) {
		d.notify(1, 2, 3)
		time.Sleep(time.Second)
		d.notify(4)
		synctest.Wait() // run closes the client next
	})
	if n := strings.Count(log.String(), "dropped: unmatched"); n != 2 || !strings.Contains(log.String(), "suppressed=2") {
		t.Errorf("%d records:\n%s", n, &log)
	}
}

// A symbol is opened in two requests and closed in another. Whichever fails,
// no handle stays counted, and a failed release does not hide the result.
func TestSymbolRequestsFail(t *testing.T) {
	entry, _ := adscodec.Symbol{Name: "a", Type: "INT", Size: 2}.Append(nil)
	refused := []byte{8, 7, 0, 0}
	for name, c := range map[string]struct {
		answers [][]byte
		fails   bool
	}{
		"handle":       {[][]byte{refused}, true},
		"short handle": {[][]byte{counted(1)}, true},
		"entry":        {[][]byte{counted(1, 0, 0, 0), refused, ok()}, true},
		"short entry":  {[][]byte{counted(1, 0, 0, 0), counted(1), ok()}, true},
		"value":        {[][]byte{counted(1, 0, 0, 0), counted(entry...), refused, ok()}, true},
		"short value":  {[][]byte{counted(1, 0, 0, 0), counted(entry...), counted(1), counted(7), counted(7), ok()}, true},
		"revision":     {[][]byte{counted(1, 0, 0, 0), counted(entry...), counted(5, 0), counted(8), counted(8), ok()}, true},
		"release":      {[][]byte{counted(1, 0, 0, 0), counted(entry...), counted(5, 0), counted(7), counted(7), refused}, false},
	} {
		run(t, nil, func(t *testing.T, cl *Client, d *device) {
			go func() {
				for _, a := range append([][]byte{counted(7), counted(7)}, c.answers...) { // the revision comes first
					h, _ := d.next()
					d.send(answerTo(h), a)
				}
			}()
			v, err := cl.Device(plcAddr).ReadValue(t.Context(), "a")
			if (err != nil) != c.fails || !c.fails && v != int64(5) {
				t.Errorf("%s: %v, %v", name, v, err)
			}
			if n := cl.Stats().Handles; n != 0 {
				t.Errorf("%s: %d handles", name, n)
			}
		})
	}
	run(t, nil, func(t *testing.T, cl *Client, d *device) {
		go func() {
			for _, a := range [][]byte{counted(adscodec.UploadInfo{}.Append(nil)...), counted(adscodec.UploadInfo{Symbols: 1, SymbolBytes: 9}.Append(nil)...), refused,
				counted(adscodec.UploadInfo{Symbols: 1, SymbolBytes: 9}.Append(nil)...), counted(1), refused} {
				h, _ := d.next()
				d.send(answerTo(h), a)
			}
		}()
		dev := cl.Device(plcAddr)
		if s, err := dev.Symbols(t.Context()); s != nil || err != nil {
			t.Error(s, err)
		}
		_, err := dev.Symbols(t.Context())
		want(t, err, adscodec.CodeBusy)
		_, err = dev.Symbols(t.Context())
		want(t, err, ErrInvalidAnswer)
		want(t, dev.WriteValue(t.Context(), "a", 1), adscodec.CodeBusy)
	})
}

func TestSymbolArguments(t *testing.T) {
	run(t, nil, func(t *testing.T, c *Client, _ *device) {
		for _, name := range []string{"", "\u20ac"} {
			_, err := c.Device(plcAddr).Open(t.Context(), name)
			want(t, err, ErrNotSent)
			_, err = c.Device(plcAddr).Symbol(t.Context(), name)
			want(t, err, ErrNotSent)
			_, err = c.Device(plcAddr).ReadByName(t.Context(), name, 1)
			want(t, err, ErrNotSent)
			_, err = c.Device(plcAddr).Type(t.Context(), name)
			want(t, err, ErrNotSent)
		}
	})
}

// One request each, with the name in it.
func TestByName(t *testing.T) {
	entry := adscodec.DataType{Name: "T_Speed", Type: "INT", DataType: 2, Size: 2, Flags: 1}
	encoded, err := entry.Append(nil)
	if err != nil {
		t.Fatal(err)
	}
	run(t, []Option{WithLimits(Limits{FrameData: 5000})}, func(t *testing.T, c *Client, d *device) {
		dev, ctx := c.Device(plcAddr), t.Context()
		value := func() (any, error) { return dev.ReadByName(ctx, "a", 4) }
		typ := func() (any, error) { return dev.Type(ctx, "a") }
		for _, s := range []struct {
			name   string
			do     func() (any, error)
			group  uint32
			length uint32
			answer []byte
			want   any
			err    error
		}{
			{"value", value, 0xF004, 4, counted(7, 8), []byte{7, 8}, nil},
			{"no such symbol", value, 0xF004, 4, codeOnly(adscodec.CodeSymbolNotFound), []byte(nil), adscodec.CodeSymbolNotFound},
			{"type", typ, 0xF011, 4992, counted(encoded...), entry, nil},
			{"no such type", typ, 0xF011, 4992, codeOnly(adscodec.CodeSymbolNotFound), adscodec.DataType{}, adscodec.CodeSymbolNotFound},
			{"no entry", typ, 0xF011, 4992, counted(1), adscodec.DataType{}, ErrInvalidAnswer},
		} {
			go func() {
				h, b := d.next()
				if r, err := adscodec.ParseReadWriteRequest(b); err != nil || r.Group != s.group || r.Offset != 0 || r.ReadLength != s.length || string(r.Data) != "a\x00" {
					t.Errorf("%s: %+v, %v", s.name, r, err)
				}
				d.send(answerTo(h), s.answer)
			}()
			if got, err := s.do(); !errors.Is(err, s.err) || !reflect.DeepEqual(got, s.want) {
				t.Errorf("%s: %+v, %v", s.name, got, err)
			}
		}
	})
}
