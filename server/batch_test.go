// SPDX-License-Identifier: MIT

package server_test

import (
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/server"
)

// follow subscribes to two bytes of the symbols.
func follow(t *testing.T, d *client.Device, offset uint32, mode adscodec.TransMode, cycle, delay time.Duration, handler func(client.Sample)) *client.Subscription {
	t.Helper()
	s, err := d.Subscribe(t.Context(), client.SubscribeRequest{Group: server.SymbolGroup, Offset: offset, Length: 2, Mode: mode, Cycle: cycle, MaxDelay: delay}, handler)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// frame reads a frame with samples, and describes each by its handle, its age and
// its first byte.
func (r raw) frame() (samples []string) {
	r.t.Helper()
	n := r.notification()
	for s := range n.Samples() {
		samples = append(samples, fmt.Sprintf("%d: %d, %v ago", s.Handle, s.Data[0], time.Since(s.Time)))
	}
	slices.Sort(samples)
	return samples
}

func (r raw) notification() adscodec.Notification {
	r.t.Helper()
	h, err := r.Next()
	if err != nil || h.Command != adscodec.CmdNotification {
		r.t.Fatal(h, err)
	}
	b, _ := r.Body()
	n, err := adscodec.ParseNotification(b, false)
	if err != nil {
		r.t.Fatal(err)
	}
	return n
}

// add subscribes with a request that has the units of the protocol.
func (r raw) add(req adscodec.AddNotificationRequest) {
	r.t.Helper()
	b, err := req.Append(nil)
	if err != nil {
		r.t.Fatal(err)
	}
	_ = r.send(adscodec.CmdAddNotification, 4, b)
	if c := r.code(); c != adscodec.CodeOK {
		r.t.Fatal(c)
	}
}

func samples(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s: %q, want %q", what, got, want)
	}
}

// Samples of one moment share a frame. With a maximum delay they wait for later
// ones, until the first of them is that old.
func TestBatches(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		r := rawDial(t, b)
		cyclic := adscodec.AddNotificationRequest{Group: server.SymbolGroup, Length: 2, Mode: adscodec.TransCyclic, Cycle: 100 * time.Millisecond}
		r.add(cyclic)
		r.add(cyclic)
		samples(t, "one moment", r.frame(), "1: 1, 0s ago", "2: 1, 0s ago")
		samples(t, "the next cycle", r.frame(), "1: 1, 0s ago", "2: 1, 0s ago")
	})
	run(t, nil, func(t *testing.T, b *bench) {
		r := rawDial(t, b)
		cyclic := adscodec.AddNotificationRequest{Group: server.SymbolGroup, Length: 2, Mode: adscodec.TransCyclic, Cycle: 100 * time.Millisecond, MaxDelay: 250 * time.Millisecond}
		r.add(cyclic)
		samples(t, "delayed", r.frame(), "1: 1, 150ms ago", "1: 1, 250ms ago", "1: 1, 50ms ago")
		synctest.Wait() // it counts what was written
		if s := b.Stats(); s.Notifications != 1 {
			t.Errorf("%+v", s)
		}
		// One that may not wait takes the others along.
		time.Sleep(60 * time.Millisecond) // 1 has waited since 10 ms
		cyclic.MaxDelay, cyclic.Offset, cyclic.Cycle = 0, 2, time.Minute
		r.add(cyclic)
		samples(t, "in a hurry", r.frame(), "1: 1, 30ms ago", "2: 0, 0s ago")
	})
}

// A frame that is full goes out before its time.
func TestFullBatch(t *testing.T) {
	const big, wait = 300, time.Minute
	run(t, []server.Option{server.WithLimits(server.Limits{FrameData: 1000})}, func(t *testing.T, b *bench) {
		if err := b.AddSymbol(server.Symbol{Name: "big", Type: "BLOB", Size: big}); err != nil {
			t.Fatal(err)
		}
		r := rawDial(t, b)
		r.add(adscodec.AddNotificationRequest{Group: server.SymbolGroup, Length: big, Mode: adscodec.TransCyclic, Cycle: time.Second, MaxDelay: wait})
		if got := r.frame(); len(got) != 3 {
			t.Errorf("%q", got)
		}
	})
}

// With a long delay a frame still goes out when it has 136 samples. So neither the
// queue of a client overflows, nor do other clients run out of memory.
func TestLongDelay(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		r := rawDial(t, b)
		for range 1000 {
			r.add(adscodec.AddNotificationRequest{Group: server.SymbolGroup, Length: 2, Mode: adscodec.TransCyclic, Cycle: time.Second, MaxDelay: 400 * time.Second})
		}
		d := dial(t, b)
		s, err := d.Subscribe(t.Context(), client.SubscribeRequest{Group: server.SymbolGroup, Length: 2, Mode: adscodec.TransCyclic, Cycle: 10 * time.Millisecond, MaxDelay: 400 * time.Second, Overflow: client.FailOnOverflow}, func(client.Sample) {})
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(200 * time.Second) // the raw client does not read
		if s.Err() != nil || s.Lost() != 0 {
			t.Error(s.Err(), s.Lost())
		}
		if s := b.Stats(); s.Memory > 4<<20 || s.Notifications < 100 {
			t.Errorf("%+v", s)
		}
	})
}

// Samples of one moment do not make a frame that is too long for a client whose
// limit is lower than that of the server.
func TestBatchesOfSmallClient(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		if err := b.AddSymbol(server.Symbol{Name: "big", Type: "BLOB", Size: 1000}); err != nil {
			t.Fatal(err)
		}
		c, err := client.Dial(t.Context(), "192.0.2.10", client.WithDialer(b.ln.Dialer("192.0.2.20:1234")), client.WithLocalAddr(source), client.WithLimits(client.Limits{FrameData: 1 << 14}))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = c.Close(); <-c.Done() }()
		var got atomic.Int64
		for range 20 {
			if _, err := c.Device(plc).Subscribe(t.Context(), client.SubscribeRequest{Group: server.SymbolGroup, Length: 1000, Mode: adscodec.TransCyclic}, func(client.Sample) { got.Add(1) }); err != nil {
				t.Fatal(err)
			}
		}
		time.Sleep(2 * time.Second)
		if c.Err() != nil || got.Load() < 300 {
			t.Error(c.Err(), got.Load())
		}
	})
}

// The samples of a subscription that ended are not sent, and give back their
// memory.
func TestEndedBatch(t *testing.T) {
	run(t, []server.Option{server.WithLimits(server.Limits{Memory: 3000})}, func(t *testing.T, b *bench) {
		d := dial(t, b)
		for range 50 {
			s := follow(t, d, 0, adscodec.TransCyclic, 100*time.Millisecond, time.Second, func(client.Sample) { t.Error("a sample") })
			time.Sleep(500 * time.Millisecond)
			if err := s.Unsubscribe(t.Context()); err != nil {
				t.Fatal(err)
			}
			time.Sleep(time.Second)
		}
		if s := b.Stats(); s.Notifications != 0 || s.Delayed != 0 {
			t.Errorf("%+v", s)
		}
	})
}

// Batches of a client that does not read are left out. The value that it did not
// get is sent when it reads again, though it did not change since.
func TestBatchesOfSlowClient(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		r := rawDial(t, b)
		r.add(adscodec.AddNotificationRequest{Group: server.SymbolGroup, Offset: 2, Length: 2, Mode: adscodec.TransOnChange, Cycle: 10 * time.Millisecond, MaxDelay: 15 * time.Millisecond})
		sent := byte(0)
		for ; b.Stats().Delayed == 0; time.Sleep(10 * time.Millisecond) {
			sent++
			_ = b.SetValue("Main.rw", []byte{sent, 0})
		}
		synctest.Wait()
		for { // the frames of the queue, and then the one that was put off
			for _, got := range r.frame() {
				if strings.HasPrefix(got, fmt.Sprintf("1: %d,", sent)) {
					return
				}
			}
		}
	})
}

// Memory for the samples but not for the frame: they are put off too.
func TestBatchWithoutMemory(t *testing.T) {
	run(t, []server.Option{server.WithLimits(server.Limits{Memory: 1500})}, func(t *testing.T, b *bench) {
		if err := b.AddSymbol(server.Symbol{Name: "big", Type: "BLOB", Size: 400}); err != nil {
			t.Fatal(err)
		}
		r := rawDial(t, b)
		r.add(adscodec.AddNotificationRequest{Group: server.SymbolGroup, Length: 400, Mode: adscodec.TransOnChange, Cycle: 10 * time.Millisecond, MaxDelay: 100 * time.Millisecond})
		for i := range byte(200) {
			_ = b.SetValue("Main.rw", []byte{i, 1})
			time.Sleep(10 * time.Millisecond)
		}
		if s := b.Stats(); s.Delayed == 0 || s.Connections != 1 {
			t.Errorf("%+v", s)
		}
	})
}

// A client can follow the version of the symbol table, as PLC4X does.
func TestVersionNotifications(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		d := dial(t, b)
		got := make(chan byte, 10)
		request := client.SubscribeRequest{Group: adscodec.GroupSymbolVersion, Length: 1}
		s, err := d.Subscribe(t.Context(), request, func(s client.Sample) { got <- s.Data[0] })
		if err != nil {
			t.Fatal(err)
		}
		first := <-got
		time.Sleep(time.Second)
		if len(got) != 0 {
			t.Error("a sample without a change")
		}
		if err := b.AddSymbol(server.Symbol{Name: "Main.new", Type: "INT"}); err != nil {
			t.Fatal(err)
		}
		if v := <-got; v != first+1 {
			t.Errorf("version %d after %d", v, first)
		}
		if err := s.Unsubscribe(t.Context()); err != nil {
			t.Error(err)
		}
		for want, r := range map[adscodec.ReturnCode]client.SubscribeRequest{
			adscodec.CodeInvalidSize:           {Group: adscodec.GroupSymbolVersion, Length: 2},
			adscodec.CodeInvalidIndexOffset:    {Group: adscodec.GroupSymbolVersion, Offset: 1, Length: 1},
			adscodec.CodeTransModeNotSupported: {Group: adscodec.GroupSymbolVersion, Length: 1, Mode: adscodec.TransOnChangeInContext},
		} {
			_, err := d.Subscribe(t.Context(), r, func(client.Sample) {})
			code(t, "refused", err, want)
		}
	})
}

// No sample comes before the client can know its handle, whatever others get.
func TestNoSampleBeforeAnswer(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		r := rawDial(t, b)
		request := adscodec.AddNotificationRequest{Group: server.SymbolGroup, Length: 2, Mode: adscodec.TransCyclic, Cycle: 100 * time.Millisecond, MaxDelay: time.Second}
		r.add(request)
		data, _ := request.Append(nil)
		_ = r.send(adscodec.CmdAddNotification, 4, data)
		time.Sleep(500 * time.Millisecond) // the answer waits, and the first one is sampled
		if c := r.code(); c != adscodec.CodeOK {
			t.Fatal(c)
		}
		answered := time.Now()
		var early, late int
		for frames := 0; frames < 2; frames++ {
			n := r.notification()
			for s := range n.Samples() {
				switch {
				case s.Handle == 1:
				case s.Time.Before(answered):
					early++
				default:
					late++
				}
			}
		}
		if early != 0 || late == 0 {
			t.Errorf("%d samples before the answer, %d after it", early, late)
		}
	})
}
