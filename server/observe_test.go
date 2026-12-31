// SPDX-License-Identifier: MIT

package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/internal/pipe"
	"github.com/otfabric/go-ads/internal/transport"
	"github.com/otfabric/go-ads/secure"
	"github.com/otfabric/go-ads/server"
)

// logged is where a test keeps the records of a logger.
type logged struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *logged) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *logged) logger() *slog.Logger {
	return slog.New(slog.NewJSONHandler(l, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

// records returns the records so far, each with its attributes, and their text.
func (l *logged) records(t *testing.T) (out []map[string]any, text string) {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	text = l.buf.String()
	for line := range strings.Lines(text) {
		var r map[string]any
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatal(err)
		}
		delete(r, "time")
		out = append(out, r)
	}
	return out, text
}

// with returns the first record with a message and the attributes in want.
func with(records []map[string]any, msg string, want map[string]any) map[string]any {
	for _, r := range records {
		ok := r["msg"] == msg
		for k, v := range want {
			ok = ok && fmt.Sprint(r[k]) == fmt.Sprint(v)
		}
		if ok {
			return r
		}
	}
	return nil
}

// of returns the events of a kind.
func (b *bench) of(kind server.EventKind) (out []server.Event) {
	synctest.Wait()
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, e := range b.events {
		if e.Kind == kind {
			out = append(out, e)
		}
	}
	return out
}

// A server logs its life, its connections and what no caller gets, each with a fixed message
// and attributes. No record has a value or a text of the peer.
func TestServerLog(t *testing.T) {
	var log logged
	run(t, []server.Option{server.WithLogger(log.logger()), server.WithLimits(server.Limits{Handles: 1})}, func(t *testing.T, b *bench) {
		ctx := t.Context()
		d := dial(t, b)
		must(t, b.HandleRead(0x4040, func(context.Context, server.Request) ([]byte, error) { panic("secret of a handler") }))
		_, err := d.Read(ctx, 0x4040, 0, 1)
		code(t, "a handler that panics", err, adscodec.CodeDeviceError)
		must(t, d.Write(ctx, server.SymbolGroup, 2, []byte{0xC0, 0xDE}))
		_, err = d.OpenHandle(ctx, "Main.rw")
		must(t, err)
		_, err = d.OpenHandle(ctx, "Main.rw")
		code(t, "one handle too many", err, adscodec.CodeNoMoreHandles)
		for i := range 3 { // one record in a second, and the next one says how many it stands for
			stranger, err := b.ln.Dialer("192.0.2.99:1")(ctx, "", "")
			must(t, err)
			_ = stranger.Close()
			if synctest.Wait(); i == 1 {
				time.Sleep(time.Second)
			}
		}
		r := rawDial(t, b)
		must(t, r.send(adscodec.CmdRead, adscodec.FlagCommand, nil))
		_, _ = r.net.Write(bytes.Repeat([]byte{0xFF}, 64)) // no frame
		synctest.Wait()
		records, _ := log.records(t)
		for _, want := range []struct {
			level, msg string
			attrs      map[string]any
		}{
			{"INFO", "ads server: listening", map[string]any{"address": "192.0.2.10:48898"}},
			{"INFO", "ads server: connection accepted", map[string]any{"conn": 1, "remote": "192.0.2.20:5000", "identity": "claimed"}},
			{"ERROR", "ads server: callback panicked", map[string]any{"callback": "handler"}},
			{"WARN", "ads server: limit reached", map[string]any{"cause": "handle limit", "conn": 1}},
			{"WARN", "ads server: connection refused", map[string]any{"cause": "no route", "remote": "192.0.2.99:1"}},
			{"INFO", "ads server: connection closed", map[string]any{"conn": 5, "cause": "malformed"}},
			{"WARN", "ads server: connection refused", map[string]any{"cause": "no route", "suppressed": 1}},
		} {
			want.attrs["level"] = want.level
			if with(records, want.msg, want.attrs) == nil {
				t.Errorf("no record %q with %v in %v", want.msg, want.attrs, records)
			}
		}
		if s := b.Stats(); s.Panics != 1 || s.LimitsReached != 1 || s.LogDropped != 0 {
			t.Errorf("%+v", s)
		}
	})
	records, text := log.records(t)
	if with(records, "ads server: closed", nil) == nil || with(records, "ads server: connection closed", map[string]any{"conn": 1, "cause": "closed"}) == nil {
		t.Error(text)
	}
	for _, secret := range []string{"secret of a handler", "Main.rw", "c0de", "wN4="} {
		if strings.Contains(text, secret) {
			t.Errorf("the log has %q", secret)
		}
	}
	for _, r := range records { // only the attributes that OBSERVABILITY.md lists
		for k := range r {
			if !slices.Contains([]string{"level", "msg", "address", "conn", "remote", "identity", "netid", "fingerprint", "cause", "callback", "suppressed"}, k) {
				t.Errorf("attribute %q in %v", k, r)
			}
		}
	}
}

// A logger that blocks loses records, and delays nothing.
func TestServerLogBlocked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gate := make(chan struct{})
		slow := slog.New(blocking{slog.DiscardHandler, gate})
		ln := pipe.Listen("192.0.2.10:48898")
		s, err := server.New(plc, server.WithLogger(slow))
		must(t, err)
		go func() { _ = s.Serve(ln) }()
		for i := range 300 {
			c, err := ln.Dialer(fmt.Sprintf("192.0.2.99:%d", i+1))(t.Context(), "", "")
			must(t, err)
			_ = c.Close()
			time.Sleep(time.Second) // one record of a kind passes in a second
		}
		synctest.Wait()
		if st := s.Stats(); st.Refused != 300 || st.LogDropped != 300+1-1-256 { // one more for the listener, one is with the logger

			t.Errorf("%+v", st)
		}
		must(t, s.Close())
		close(gate)
		<-s.Done()
	})
}

type blocking struct {
	slog.Handler
	gate chan struct{}
}

func (b blocking) Enabled(context.Context, slog.Level) bool  { return true }
func (b blocking) Handle(context.Context, slog.Record) error { <-b.gate; return nil }

// With Secure ADS, the events say who the peer proved to be, and by which certificate. They
// have what identifies it, and not the certificate.
func TestSecureIdentity(t *testing.T) {
	for name, shared := range map[string]bool{"fingerprints": false, "shared CA": true} {
		t.Run(name, func(t *testing.T) {
			var log logged
			withTLS(t, shared, []server.Option{server.WithLogger(log.logger())}, func(t *testing.T, b *bench, s secure.Client) {
				c, err := secured(t, b, client.WithTLS(s))
				must(t, err)
				must(t, c.Device(plc).Write(t.Context(), server.SymbolGroup, 2, []byte{1, 2}))
				leaf := s.Certificate.Leaf
				accepted := b.of(server.ConnectionAccepted)
				if len(accepted) != 1 {
					t.Fatal(accepted)
				}
				e := accepted[0]
				want := secure.Connection{Router: clientID, Hostname: e.Secure.Hostname, Fingerprint: secure.FingerprintOf(leaf), Version: e.Secure.Version, CipherSuite: e.Secure.CipherSuite,
					CommonName: leaf.Subject.CommonName, SerialNumber: leaf.SerialNumber.Text(16), NotAfter: leaf.NotAfter}
				if shared {
					want.Name = "client"
				}
				if e.Identity != server.IdentityVerified || e.Source.NetID != clientID || e.Secure != want || e.Secure.SerialNumber == "" || e.Secure.NotAfter.IsZero() {
					t.Errorf("%+v, want %+v", e, want)
				}
				if about, ok := c.Secure(); !ok || about.SerialNumber == "" || about.NotAfter.IsZero() {
					t.Errorf("the client knows %+v", about)
				}
				for _, e := range b.of(server.ChangeDone) {
					if e.Identity != server.IdentityVerified || e.Secure != (secure.Connection{}) || e.ConnID != accepted[0].ConnID {
						t.Errorf("%+v", e)
					}
				}
				synctest.Wait()
				records, text := log.records(t)
				if with(records, "ads server: connection accepted", map[string]any{"identity": "verified", "netid": clientID, "fingerprint": secure.FingerprintOf(leaf)}) == nil {
					t.Error(text)
				}
				// Somebody with another certificate is refused, and the event has what it showed.
				other, _ := trust(t, shared)
				other.Fingerprints, other.Roots = s.Fingerprints, s.Roots
				_, err = secured(t, b, client.WithTLS(other))
				if err == nil {
					t.Error("another certificate is let in")
				}
				refused := b.of(server.ConnectionRefused)
				if len(refused) != 1 || refused[0].Identity != 0 || refused[0].Cause != server.CauseCertificate && refused[0].Cause != server.CauseHandshake {
					t.Errorf("%+v", refused)
				}
				if der := string(leaf.Raw[:32]); strings.Contains(fmt.Sprintf("%+v %s", b.of(server.ConnectionAccepted), text), der) {
					t.Error("the certificate itself")
				}
			})
		})
	}
}

// Connections that are refused have room of their own among the events, and so many of them
// in a second have one event: a stranger cannot push out what admitted clients do, nor what
// the server decides.
func TestRefusedConnectionsFlood(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		var events []server.Event
		gate := make(chan struct{})
		ln := pipe.Listen("192.0.2.10:48898")
		s, err := server.New(plc, server.WithRoute(clientID, clientIP), server.WithEvents(func(e server.Event) {
			<-gate
			mu.Lock()
			defer mu.Unlock()
			events = append(events, e)
		}))
		must(t, err)
		must(t, s.AddSymbol(server.Symbol{Name: "a", Type: "INT", Writable: true}))
		go func() { _ = s.Serve(ln) }()
		knock := func(n int) {
			for i := range n {
				c, err := ln.Dialer(fmt.Sprintf("192.0.2.99:%d", i+1))(t.Context(), "", "")
				must(t, err)
				_ = c.Close()
			}
			synctest.Wait()
		}
		knock(1) // it is with the function, which does not return
		for range 10 {
			knock(100)
			time.Sleep(time.Second)
		}
		st := s.Stats()
		// 32 pass in each second, 128 have room, and one is with the function.
		if st.Refused != 1001 || st.RefusedUnlisted != 1001-10*32 || st.RefusedEventsDropped != 10*32-128-1 || st.EventsDropped != 0 || st.SecurityEventsDropped != 0 {
			t.Errorf("%+v", st)
		}
		d := dial(t, &bench{Server: s, ln: ln})
		must(t, d.Write(t.Context(), server.SymbolGroup, 0, []byte{1, 2}))
		if st := s.Stats(); st.EventsDropped != 0 || st.SecurityEventsDropped != 0 {
			t.Errorf("%+v", st)
		}
		close(gate)
		must(t, s.Close())
		<-s.Done()
		mu.Lock()
		defer mu.Unlock()
		kinds, suppressed := map[server.EventKind]int{}, uint64(0)
		for _, e := range events {
			kinds[e.Kind]++
			suppressed += e.Suppressed
			if e.Kind == server.ConnectionRefused && (e.Cause != server.CauseNoRoute || e.Remote.Addr() != netip.MustParseAddr("192.0.2.99")) {
				t.Errorf("%+v", e)
			}
		}
		if kinds[server.ConnectionRefused] != 129 || kinds[server.ConnectionAccepted] != 1 || kinds[server.ChangeDone] != 1 || kinds[server.ConnectionClosed] != 1 || suppressed == 0 {
			t.Errorf("%v, %d suppressed", kinds, suppressed)
		}
	})
}

// A limit that refuses something is an event, at most one in a second for each limit.
func TestLimitEvents(t *testing.T) {
	run(t, []server.Option{server.WithLimits(server.Limits{Subscriptions: 1, Handles: 1, Clients: 4, Memory: 1 << 16, Handlers: 1})}, func(t *testing.T, b *bench) {
		ctx := t.Context()
		d := dial(t, b)
		for range 3 {
			_, _ = d.Subscribe(ctx, client.SubscribeRequest{Group: server.SymbolGroup, Length: 2}, func(client.Sample) {})
			_, _ = d.OpenHandle(ctx, "Main.rw")
		}
		must(t, b.AddSymbol(server.Symbol{Name: "Main.big", Type: "ARRAY [0..99999] OF BYTE", Size: 100000}))
		_, err := d.ReadByName(ctx, "Main.big", 100000)
		code(t, "memory", err, adscodec.CodeNoMemory)
		// A connection can have a quarter of the clients, and one that holds something stays.
		r := rawDial(t, b)
		name, _ := adscodec.ReadWriteRequest{Group: adscodec.GroupHandleByName, ReadLength: 4, Data: []byte("Main.ro\x00")}.Append(nil)
		for port, body := range [][]byte{name, nil} {
			h := ams.Header{Target: plc, Source: ams.Addr{NetID: clientID, Port: uint16(40000 + port)}, Command: adscodec.CmdReadWrite, StateFlags: adscodec.FlagCommand, Length: uint32(len(body)), InvokeID: 5}
			_, err := r.Write(append(h.Append(nil), body...))
			must(t, err)
		}
		causes := map[server.Cause]uint64{}
		for _, e := range b.of(server.LimitReached) {
			causes[e.Cause] += 1 + e.Suppressed
			if e.Reason != e.Cause.String() {
				t.Errorf("%+v", e)
			}
		}
		want := map[server.Cause]uint64{server.CauseSubscriptionLimit: 1, server.CauseHandleLimit: 1, server.CauseMemoryLimit: 1, server.CauseClientLimit: 1}
		if fmt.Sprint(causes) != fmt.Sprint(want) || b.Stats().LimitsReached != 6 {
			t.Errorf("%v, %+v", causes, b.Stats())
		}
		time.Sleep(time.Second)
		_, _ = d.OpenHandle(ctx, "Main.rw")
		if e := b.of(server.LimitReached); e[len(e)-1].Cause != server.CauseHandleLimit || e[len(e)-1].Suppressed != 1 || e[len(e)-1].ConnID != 1 {
			t.Errorf("%+v", e[len(e)-1])
		}
	})
}

// A panic in the function of the events is counted, and the next event comes.
func TestEventFunctionPanics(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		s, err := server.New(plc, server.WithRoute(clientID, clientIP), server.WithEvents(func(server.Event) {
			if calls++; calls == 1 {
				panic("events")
			}
			if calls == 2 {
				runtime.Goexit()
			}
		}))
		must(t, err)
		ln := pipe.Listen("192.0.2.10:48898")
		go func() { _ = s.Serve(ln) }()
		for i := range 3 {
			c, err := ln.Dialer(fmt.Sprintf("192.0.2.99:%d", i+1))(t.Context(), "", "")
			must(t, err)
			_ = c.Close()
		}
		synctest.Wait()
		if st := s.Stats(); calls != 3 || st.Panics != 2 {
			t.Errorf("%d calls, %+v", calls, st)
		}
		must(t, s.Close())
		<-s.Done()
	})
}

// panicky is a connection of another transport whose reads panic: a fault in the server, or
// in what the application gave it.
type panicky struct {
	net.Conn
	id ams.NetID
}

func (f panicky) PeerNetID() ams.NetID     { return f.id }
func (f panicky) Read([]byte) (int, error) { panic("read") }

type once struct {
	conn chan net.Conn
	done chan struct{}
}

func (o once) Accept() (net.Conn, error) {
	select {
	case c := <-o.conn:
		return c, nil
	case <-o.done:
		return nil, net.ErrClosed
	}
}
func (o once) Close() error   { return nil }
func (o once) Addr() net.Addr { return pipe.Listen("192.0.2.10:1").Addr() }

// A panic on the goroutine that reads a connection ends that connection, and not the process.
func TestReaderPanics(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var log logged
		s, err := server.New(plc, server.WithPeer(clientID), server.WithLogger(log.logger()))
		must(t, err)
		a, b := net.Pipe()
		defer func() { _ = a.Close() }()
		ln := once{make(chan net.Conn, 1), make(chan struct{})}
		ln.conn <- panicky{b, clientID}
		go func() { _ = s.Serve(ln) }()
		synctest.Wait()
		if st := s.Stats(); st.Panics != 1 || st.Connections != 0 || st.Accepted != 1 {
			t.Errorf("%+v", st)
		}
		synctest.Wait()
		records, text := log.records(t)
		if with(records, "ads server: callback panicked", map[string]any{"callback": "connection", "level": "ERROR"}) == nil {
			t.Error(text)
		}
		must(t, s.Close())
		close(ln.done)
		<-s.Done()
	})
}

// A connection that sends nothing is closed after the time for its first frame, when the
// server has one. A connection that has sent a frame can be silent.
func TestFirstFrameTimeout(t *testing.T) {
	run(t, []server.Option{server.WithFirstFrameTimeout(3 * time.Second)}, func(t *testing.T, b *bench) {
		d := dial(t, b)
		if _, err := d.State(t.Context()); err != nil {
			t.Fatal(err)
		}
		silent := stall(t, b)
		defer func() { _ = silent.Close() }()
		time.Sleep(3*time.Second - time.Millisecond)
		synctest.Wait()
		if s := b.Stats(); s.Connections != 2 || s.FirstFrameLate != 0 {
			t.Errorf("%+v", s)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if s := b.Stats(); s.Connections != 1 || s.FirstFrameLate != 1 {
			t.Errorf("%+v", s)
		}
		if _, err := silent.Read(make([]byte, 1)); err == nil {
			t.Error("open")
		}
		closed := b.of(server.ConnectionClosed)
		if len(closed) != 1 || closed[0].Cause != server.CauseFirstFrame || closed[0].ConnID != 2 {
			t.Errorf("%+v", closed)
		}
		if _, err := d.State(t.Context()); err != nil {
			t.Error(err)
		}
	})
	if _, err := server.New(plc, server.WithFirstFrameTimeout(-1)); err == nil {
		t.Error("a negative time")
	}
}

// The end of a connection says which address had no route, so that a person can add it. One
// that ended for another reason has no address.
func TestClosedForItsAddress(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		stranger := ams.Addr{NetID: ams.NetID{192, 0, 2, 77, 1, 1}, Port: 40001}
		if _, err := dial(t, b, client.WithLocalAddr(stranger)).State(t.Context()); err == nil {
			t.Error("a client without a route was answered")
		}
		c, err := client.Dial(t.Context(), "plc", client.WithDialer(b.ln.Dialer("192.0.2.20:5001")))
		must(t, err)
		_, err = c.Device(plc).State(t.Context())
		must(t, err, c.Close())
		synctest.Wait()
		closed := b.of(server.ConnectionClosed)
		if len(closed) != 2 || closed[0].Cause != server.CauseNoRoute || closed[0].Source != stranger || closed[0].Remote.Addr() != clientIP || closed[1].Source != (ams.Addr{}) {
			t.Errorf("%+v", closed)
		}
	})
}

// Requests that are refused have room of their own among the events, and so many of one
// connection in a second have one event: a client that was let in cannot push out the
// events of connections and routes, however many requests it sends.
func TestRefusedRequestsFlood(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		var events []server.Event
		gate := make(chan struct{})
		ln := pipe.Listen("192.0.2.10:48898")
		s, err := server.New(plc, server.WithRoute(clientID, clientIP), server.WithAuthorizer(refuseAll), server.WithEvents(func(e server.Event) {
			<-gate
			mu.Lock()
			defer mu.Unlock()
			events = append(events, e)
		}))
		must(t, err)
		go func() { _ = s.Serve(ln) }()
		b := &bench{Server: s, ln: ln}
		ctx := t.Context()
		first := dial(t, b)
		synctest.Wait() // its event is with the function, which does not return
		flood := func(d *client.Device, n int) {
			for range n {
				code(t, "refused", d.Write(ctx, server.SymbolGroup, 0, []byte{1, 2}), adscodec.CodeAccessDenied)
			}
		}
		flood(first, 1000)
		// Other connections do the same, and are still told of.
		for range 6 {
			flood(dial(t, b), 100)
		}
		st := s.Stats()
		// 32 of each connection pass, and 128 of them have room.
		if st.Unauthorized != 1600 || st.RequestsUnlisted != 1600-7*32 || st.RequestEventsDropped != 7*32-128 || st.SecurityEventsDropped != 0 || st.EventsDropped != 0 || st.RefusedEventsDropped != 0 {
			t.Errorf("%+v", st)
		}
		close(gate)
		time.Sleep(time.Second)
		flood(first, 1) // the next event of the connection has how many were left out
		synctest.Wait()
		must(t, s.Close())
		<-s.Done()
		mu.Lock()
		defer mu.Unlock()
		// Every refused request is told of: with an event of its own, or in the number of a
		// later event of its connection, the one that says its end at last. That holds for
		// those whose event the queue had no room for, too.
		kinds, told := map[server.EventKind]int{}, map[uint64]uint64{}
		for _, e := range events {
			kinds[e.Kind]++
			switch e.Kind {
			case server.RequestRefused:
				told[e.ConnID] += 1 + e.Suppressed
			case server.ConnectionClosed:
				told[e.ConnID] += e.Suppressed
			default:
				if e.Suppressed != 0 {
					t.Errorf("%+v", e)
				}
			}
		}
		if kinds[server.ConnectionAccepted] != 7 || kinds[server.ConnectionClosed] != 7 || kinds[server.RequestRefused] != 129 || told[1] != 1001 {
			t.Errorf("%v, told %v", kinds, told)
		}
		for id := uint64(2); id <= 7; id++ {
			if told[id] != 100 {
				t.Errorf("connection %d: told of %d refused requests, want 100", id, told[id])
			}
		}
	})
}

// A panic of the server while it holds its mutex leaves the mutex free, and the server
// closes: nothing can say what its state is worth. It is counted and logged.
func TestFaultUnderLock(t *testing.T) {
	var log logged
	run(t, []server.Option{server.WithLogger(log.logger())}, func(t *testing.T, b *bench) {
		d, other := dial(t, b), dial(t, b)
		if _, err := other.State(t.Context()); err != nil {
			t.Fatal(err)
		}
		b.FailNextRequest(false)
		if _, err := d.State(t.Context()); err == nil {
			t.Error("an answer")
		}
		synctest.Wait()
		// Nothing waits for the mutex, and the server has closed.
		select {
		case <-b.Done():
		default:
			t.Fatal("the server goes on")
		}
		if _, err := other.State(t.Context()); err == nil {
			t.Error("an answer after the fault")
		}
		if _, err := b.ln.Dialer("192.0.2.20:6000")(t.Context(), "", ""); err == nil {
			t.Error("it accepts")
		}
		if st := b.Stats(); st.Panics != 1 || st.Faults != 1 || st.Connections != 0 || len(b.Clients()) != 0 {
			t.Errorf("%+v", st)
		}
		causes := map[server.Cause]int{}
		b.mu.Lock()
		for _, e := range b.events {
			if e.Kind == server.ConnectionClosed {
				causes[e.Cause]++
			}
		}
		b.mu.Unlock()
		// The connection of the fault ends by it, unless the end of the server is there first.
		if causes[server.CauseFault]+causes[server.CauseClosed] != 2 || causes[server.CauseFault] > 1 {
			t.Error(causes)
		}
		records, text := log.records(t)
		if with(records, "ads server: fault in the state of the server: it closes", map[string]any{"level": "ERROR"}) == nil ||
			with(records, "ads server: callback panicked", map[string]any{"callback": "connection"}) == nil {
			t.Error(text)
		}
	})
}

// When the server cannot even close after such a fault, that is counted too, and no
// mutex stays held: the application can still ask, and close.
func TestFaultUnderLockAndInClose(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		d := dial(t, b)
		b.FailNextRequest(true)
		if _, err := d.State(t.Context()); err == nil {
			t.Error("an answer")
		}
		synctest.Wait()
		if st := b.Stats(); st.Panics != 2 || st.Faults != 1 {
			t.Errorf("%+v", st)
		}
		select {
		case <-b.Done():
			t.Error("it closed")
		default:
		}
	})
}

// One address that makes and ends connections as fast as it can takes its share of the
// room for the events of connections, and no more: the connections of others are told of,
// and so is the number of its own that were not.
func TestEventsOfOneSourceLeaveRoom(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		var events []server.Event
		gate := make(chan struct{})
		ln := pipe.Listen("192.0.2.10:48898")
		s, err := server.New(plc, server.InsecureAllowAnyClient(), server.WithEvents(func(e server.Event) {
			<-gate
			mu.Lock()
			defer mu.Unlock()
			events = append(events, e)
		}))
		must(t, err)
		go func() { _ = s.Serve(ln) }()
		from := func(address string) {
			c, err := ln.Dialer(address)(t.Context(), "", "")
			must(t, err)
			synctest.Wait()
			_ = c.Close()
			synctest.Wait()
		}
		const churn = 600
		for range churn {
			from("192.0.2.66:1")
		}
		others := map[netip.Addr]int{}
		for i := range 10 {
			address := netip.AddrFrom4([4]byte{192, 0, 2, byte(100 + i)})
			others[address] = 0
			from(netip.AddrPortFrom(address, 1).String())
		}
		// The first event is with the function: 48 more of the address wait, and 2 of each other.
		if st := s.Stats(); st.Accepted != churn+10 || st.SecurityEventsDropped != 0 || st.SourceEventsUnlisted != 2*churn-49 {
			t.Errorf("%+v", st)
		}
		close(gate)
		synctest.Wait()
		must(t, s.Close())
		<-s.Done()
		mu.Lock()
		defer mu.Unlock()
		told, summaries := uint64(0), 0
		for _, e := range events {
			switch address := e.Remote.Addr(); {
			case address == netip.MustParseAddr("192.0.2.66"):
				told += 1 + e.Suppressed
				if e.Kind == server.LimitReached {
					told-- // it is no event of a connection itself
					if summaries++; e.Cause != server.CauseEventLimit || e.Reason != "event limit" || e.Remote.Port() != 0 || e.Suppressed == 0 {
						t.Errorf("%+v", e)
					}
				}
			case e.Suppressed != 0:
				t.Errorf("%+v", e)
			default:
				others[address]++
			}
		}
		if told != 2*churn || summaries != 1 {
			t.Errorf("told of %d events of the address, want %d; %d events for those left out", told, 2*churn, summaries)
		}
		for address, n := range others {
			if n != 2 {
				t.Errorf("%v: %d events, want its connection and the end of it", address, n)
			}
		}
	})
}

// A program of the machine that takes a port and gives it back as fast as it can is one
// source too: the connection of a client is told of all the same.
func TestEventsOfProgramLeaveRoom(t *testing.T) {
	var mu sync.Mutex
	var events []server.Event
	// The channel is made by the first one that needs it, which is in the bubble of the
	// test: only then does synctest.Wait see the function wait.
	gate := sync.OnceValue(func() chan struct{} { return make(chan struct{}) })
	gated := server.WithEvents(func(e server.Event) {
		<-gate()
		mu.Lock()
		defer mu.Unlock()
		events = append(events, e)
	})
	withLocal(t, []server.Option{gated}, func(t *testing.T, r localRouter) {
		gate := gate()
		p := play(t, r.conn(t))
		synctest.Wait() // the function has the event of this connection, and does not return
		const churn = 300
		for range churn {
			at := p.port(26000)
			p.control(transport.KindPortClose, transport.Port(at.Port)...)
		}
		c := r.client(t)
		if _, err := c.Device(plc).State(t.Context()); err != nil {
			t.Error(err)
		}
		if st := r.Stats(); st.SecurityEventsDropped != 0 || st.SourceEventsUnlisted != 2*churn+1-49 {
			t.Errorf("%+v", st)
		}
		close(gate)
		shut(t, c)
		_ = p.Close()
		synctest.Wait()
		mu.Lock()
		defer mu.Unlock()
		told, client := uint64(0), 0
		for _, e := range events {
			if e.Remote.Addr() == clientIP {
				client++
				continue
			}
			if told += e.Suppressed; e.Kind != server.LimitReached {
				told++
			}
		}
		// The connection of the program, each port and each end of one; and of the client its
		// connection and the end of it.
		if told != 2*churn+2 || client != 2 {
			t.Errorf("told of %d events of the program and %d of the client", told, client)
		}
	})
}
