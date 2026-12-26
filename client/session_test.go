// SPDX-License-Identifier: MIT

package client_test

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/internal/pipe"
	"github.com/otfabric/go-ads/server"
)

var (
	gatewayID = ams.NetID{192, 0, 2, 20, 1, 1}
	plcAddr   = ams.Addr{NetID: ams.NetID{192, 0, 2, 10, 1, 1}, Port: 851}
)

// plant is a router with one PLC, and a network that a test can cut.
type plant struct {
	*server.Router
	plc *server.Server
	ln  *pipe.Listener

	mu       sync.Mutex
	conns    []*tracked
	both     bool // a connection was made before the one before it was closed
	dials    []time.Time
	refuse   error
	dialed   func()        // called in the dialer, when set
	delay    atomic.Int64  // of everything that the device sends
	released atomic.Int64  // handles, with single requests
	stall    time.Duration // of the first write on each new connection
	silent   bool          // accept, read, and answer nothing
	mute     bool          // accept and close, as a router without a route
}

func newPLC(t *testing.T, typ string, data []byte, types ...adscodec.DataType) *server.Server {
	t.Helper()
	s, err := server.New(plcAddr)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(s.AddTypes(types...), s.AddSymbol(server.Symbol{Name: "Main.x", Type: typ, Writable: true, Data: data})); err != nil {
		t.Fatal(err)
	}
	return s
}

func (p *plant) dial(ctx context.Context, network, address string) (net.Conn, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range p.conns {
		p.both = p.both || !c.closed.Load()
	}
	p.dials = append(p.dials, time.Now())
	if p.dialed != nil {
		p.dialed()
		ctx = context.Background()
	}
	if p.refuse != nil {
		return nil, p.refuse
	}
	if p.silent {
		a, b := pipe.Conns("192.0.2.20:50000", "192.0.2.10:48898")
		go func() { _, _ = io.Copy(io.Discard, b) }()
		p.conns = append(p.conns, &tracked{Conn: a, delay: &p.delay, released: &p.released})
		return p.conns[len(p.conns)-1], nil
	}
	if p.mute {
		a, b := pipe.Conns("192.0.2.20:50000", "192.0.2.10:48898")
		_ = b.Close()
		return a, nil
	}
	c, err := p.ln.Dialer("192.0.2.20:50000")(ctx, network, address)
	if err != nil {
		return nil, err
	}
	p.conns = append(p.conns, &tracked{Conn: c, delay: &p.delay, released: &p.released, stall: p.stall})
	return p.conns[len(p.conns)-1], nil
}

// tracked knows whether the client closed it.
type tracked struct {
	net.Conn
	closed   atomic.Bool
	delay    *atomic.Int64
	released *atomic.Int64
	stall    time.Duration
	once     sync.Once
}

func (c *tracked) Write(b []byte) (int, error) {
	c.once.Do(func() { time.Sleep(c.stall) })
	if len(b) >= 42 && b[22] == byte(adscodec.CmdWrite) && binary.LittleEndian.Uint32(b[38:]) == adscodec.GroupReleaseHandle {
		c.released.Add(1)
	}
	return c.Conn.Write(b)
}

func (c *tracked) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	time.Sleep(time.Duration(c.delay.Load()))
	return n, err
}

func (c *tracked) Close() error {
	c.closed.Store(true)
	return c.Conn.Close()
}

// cut ends the connection, and refuses new ones when err is not nil.
func (p *plant) cut(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.refuse = err
	_ = p.conns[len(p.conns)-1].Conn.Close()
}

func (p *plant) set(refuse error, mute bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.refuse, p.mute = refuse, mute
}

func (p *plant) attempts() []time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.dials)
}

// session gives the test a session with a plant in a bubble: time is not real, and
// a goroutine left at the end fails the test.
func session(t *testing.T, plc func(t *testing.T) *server.Server, test func(t *testing.T, p *plant, s *client.Session)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		p := &plant{ln: pipe.Listen("192.0.2.10:48898"), plc: plc(t)}
		var err error
		if p.Router, err = server.NewRouter(server.WithRoute(gatewayID, netip.MustParseAddr("192.0.2.20"))); err != nil {
			t.Fatal(err)
		}
		if err := p.Add(p.plc); err != nil {
			t.Fatal(err)
		}
		served := make(chan error, 1)
		go func() { served <- p.Serve(p.ln) }()
		s, err := client.DialSession(t.Context(), "192.0.2.10", client.Reconnect{}, client.WithDialer(p.dial))
		if err != nil {
			t.Fatal(err)
		}
		test(t, p, s)
		_ = s.Close()
		<-s.Done()
		if err := s.Wait(context.Background()); err != nil {
			t.Error(err)
		}
		if p.both {
			t.Error("two connections at a time")
		}
		if n := s.Stats().Subscriptions; n != 0 {
			t.Errorf("%d subscriptions left", n)
		}
		_ = p.Close()
		<-served
		<-p.Done()
	})
}

func counter(t *testing.T) *server.Server { return newPLC(t, "INT", []byte{1, 0}) }

// record writes down what a handler gets.
type record struct {
	mu   sync.Mutex
	list []string
	gaps []client.Gap
}

func (r *record) add(u client.Update) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if u.Gap != nil {
		r.gaps = append(r.gaps, *u.Gap)
		r.list = append(r.list, "gap")
		return
	}
	r.list = append(r.list, fmt.Sprint(u.Sample.Data[0]))
}

func (r *record) text() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.list, " ")
}

func (r *record) interrupted() []client.Gap {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.gaps)
}

func (r *record) want(t *testing.T, want string) {
	t.Helper()
	if got := r.text(); got != want {
		t.Errorf("the handler got %q, want %q", got, want)
	}
}

func subscribe(t *testing.T, s *client.Session, h func(client.Update)) *client.SessionSubscription {
	t.Helper()
	u, err := s.Subscribe(t.Context(), plcAddr, "Main.x", client.SubscribeRequest{}, h)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	return u
}

func set(t *testing.T, s *server.Server, v byte) {
	t.Helper()
	if err := s.SetValue("Main.x", []byte{v, 0}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
}

var errRefused = errors.New("refused")

// The connection comes back, and with it the subscription, after exactly one gap.
func TestSession(t *testing.T) {
	session(t, counter, func(t *testing.T, p *plant, s *client.Session) {
		var got record
		u := subscribe(t, s, got.add)
		set(t, p.plc, 2)
		before := time.Now()
		first, err := s.Client()
		if err != nil {
			t.Fatal(err)
		}
		p.cut(errRefused)
		time.Sleep(5 * time.Second)
		got.want(t, "1 2 gap") // at once, not when the connection is back
		if g := got.interrupted()[0]; !errors.Is(g.Reason, client.ErrConnectionLost) || g.Since.IsZero() || g.Since.After(before) {
			t.Errorf("%+v", g)
		}
		if _, err := s.Client(); !errors.Is(err, client.ErrNotSent) || !errors.Is(err, client.ErrConnectionLost) || !errors.Is(err, errRefused) {
			t.Error(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if _, err := s.WaitClient(ctx); !errors.Is(err, client.ErrTimeout) || !errors.Is(err, errRefused) {
			t.Error(err)
		}
		set(t, p.plc, 3)
		set(t, p.plc, 4) // nobody sees the 3
		p.set(nil, false)
		c, err := s.WaitClient(t.Context())
		if err != nil || c == first {
			t.Fatal(c, err)
		}
		time.Sleep(time.Second)
		set(t, p.plc, 5)
		got.want(t, "1 2 gap 4 5")
		if st := s.Stats(); st.Connections != 2 || st.FailedAttempts == 0 || st.Subscriptions != 1 {
			t.Errorf("%+v", st)
		}
		if err := u.Unsubscribe(t.Context()); err != nil {
			t.Error(err)
		}
		if err := u.Wait(t.Context()); err != nil || u.Err() != nil || u.Unsubscribe(t.Context()) != nil {
			t.Error(err, u.Err())
		}
		set(t, p.plc, 6)
		got.want(t, "1 2 gap 4 5")
	})
}

// Nothing is sent twice: neither a write nor a read that was in flight.
func TestSessionRepeatsNothing(t *testing.T) {
	session(t, counter, func(t *testing.T, p *plant, s *client.Session) {
		var mu sync.Mutex
		calls := 0
		hang := func(ctx context.Context, _ server.Request) ([]byte, error) {
			mu.Lock()
			calls++
			mu.Unlock()
			<-ctx.Done()
			return nil, ctx.Err()
		}
		if err := errors.Join(p.plc.HandleChange(0x1234, hang), p.plc.HandleRead(0x1234, hang)); err != nil {
			t.Fatal(err)
		}
		c, err := s.Client()
		if err != nil {
			t.Fatal(err)
		}
		h, err := c.Device(plcAddr).Open(t.Context(), "Main.x")
		if err != nil {
			t.Fatal(err)
		}
		failed := make(chan error, 2)
		go func() { failed <- c.Device(plcAddr).Write(t.Context(), 0x1234, 0, []byte{1}) }()
		go func() { _, err := c.Device(plcAddr).Read(t.Context(), 0x1234, 0, 1); failed <- err }()
		synctest.Wait()
		p.cut(nil)
		for range 2 {
			if err := <-failed; !errors.Is(err, client.ErrOutcomeUnknown) || !errors.Is(err, client.ErrConnectionLost) {
				t.Error(err)
			}
		}
		if _, err := s.WaitClient(t.Context()); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		mu.Lock()
		if calls != 2 {
			t.Errorf("the device got %d requests", calls)
		}
		mu.Unlock()
		if _, err := h.Read(t.Context()); !errors.Is(err, client.ErrNotSent) { // the handle was of the client before
			t.Error(err)
		}
	})
}

// The waits double, are never longer than the limit, and only an answer of the
// device makes them short again.
func TestSessionWaits(t *testing.T) {
	session(t, counter, func(t *testing.T, p *plant, s *client.Session) {
		c, err := s.Client()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Device(plcAddr).State(t.Context()); err != nil {
			t.Fatal(err)
		}
		lost := time.Now()
		p.set(nil, true) // connections, but no answers
		p.cut(nil)
		time.Sleep(5 * time.Minute)
		dials := p.attempts()[1:]
		last, limit := lost, time.Second
		for i, d := range dials {
			if w := d.Sub(last); w < limit/2 || w > limit {
				t.Errorf("wait %d is %v, want at most %v and at least half of it", i, w, limit)
			}
			last, limit = d, min(2*limit, 30*time.Second)
		}
		if len(dials) < 12 {
			t.Errorf("%d attempts in five minutes", len(dials))
		}
		p.set(nil, false)
		if c, err = s.WaitClient(t.Context()); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Device(plcAddr).State(t.Context()); err != nil {
			t.Fatal(err)
		}
		lost = time.Now()
		p.cut(nil)
		synctest.Wait()
		if _, err := s.WaitClient(t.Context()); err != nil || time.Since(lost) > time.Second {
			t.Errorf("%v after %v", err, time.Since(lost))
		}
	})
}

// A subscription does not come back as something else.
func TestSessionStale(t *testing.T) {
	object := func(size uint32, members ...adscodec.DataType) adscodec.DataType {
		return adscodec.DataType{Name: "ST_X", Size: size, DataType: 65, Members: members}
	}
	member := func(name, typ string, id, offset, size uint32) adscodec.DataType {
		return adscodec.DataType{Name: name, Type: typ, DataType: id, Offset: offset, Size: size}
	}
	structure := func(second string) func(t *testing.T) *server.Server {
		return func(t *testing.T) *server.Server {
			// Every variant has the same revision: nothing but the definition tells.
			return newPLC(t, "ST_X", nil, object(4, member("a", "INT", 2, 0, 2), member(second, "INT", 2, 2, 2)))
		}
	}
	nested := func(inner string, extra ...adscodec.DataType) func(t *testing.T) *server.Server {
		return func(t *testing.T) *server.Server {
			in := adscodec.DataType{Name: "ST_IN", Size: 4, DataType: 65, Members: []adscodec.DataType{member("v", inner, map[string]uint32{"DINT": 3, "REAL": 4}[inner], 0, 4)}}
			return newPLC(t, "ST_X", nil, append(extra, in, object(4, member("in", "ST_IN", 65, 0, 4)))...)
		}
	}
	hidden := func(t *testing.T) *server.Server {
		return newPLC(t, "ST_X", nil, object(4, member("state", "E_State", 3, 0, 4)))
	}
	unrelated := adscodec.DataType{Name: "T_Y", Type: "INT", DataType: 2, Size: 2}
	for name, c := range map[string]struct {
		before, after func(t *testing.T) *server.Server
		want          error // nil: it comes back
	}{
		"same":            {counter, counter, nil},
		"type":            {counter, func(t *testing.T) *server.Server { return newPLC(t, "UINT", nil) }, client.ErrStaleTypes},
		"size":            {counter, func(t *testing.T) *server.Server { return newPLC(t, "DINT", nil) }, client.ErrStaleTypes},
		"same structure":  {structure("b"), structure("b"), nil},
		"other structure": {structure("b"), structure("c"), client.ErrStaleTypes},
		"same, deeper":    {nested("DINT"), nested("DINT"), nil},
		"other, deeper":   {nested("DINT"), nested("REAL"), client.ErrStaleTypes},
		// Another program, with other revisions, and with the same structure.
		"other program": {nested("DINT"), nested("DINT", unrelated), nil},
		// The names of its values can have changed, and the device does not say so.
		"enumeration without an entry": {hidden, hidden, client.ErrStaleTypes},
		"gone": {counter, func(t *testing.T) *server.Server {
			s, err := server.New(plcAddr)
			if err != nil {
				t.Fatal(err)
			}
			return s
		}, adscodec.CodeSymbolNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			session(t, c.before, func(t *testing.T, p *plant, s *client.Session) {
				var got record
				u := subscribe(t, s, got.add)
				// A download: the device ends the subscription, the connection stays.
				if err := p.Remove(plcAddr); err != nil {
					t.Fatal(err)
				}
				time.Sleep(10 * time.Second) // 0x6 in the meantime: it tries again
				if err := p.Add(c.after(t)); err != nil {
					t.Fatal(err)
				}
				time.Sleep(time.Minute)
				if g := got.interrupted(); len(g) != 1 || !errors.Is(g[0].Reason, client.ErrInvalidated) {
					t.Errorf("%+v", g)
				}
				if s.Stats().Connections != 1 {
					t.Error("the connection did not stay")
				}
				if c.want == nil {
					if u.Err() != nil || got.text() != "1 gap 1" && got.text() != "0 gap 0" {
						t.Error(u.Err(), got.text())
					}
					if n := p.released.Load(); n != 0 {
						t.Errorf("%d handles of the program before were released, whatever they stand for now", n)
					}
					if err := s.Shutdown(t.Context()); err != nil {
						t.Errorf("a subscription that the device ended is not one it kept: %v", err)
					}
					return
				}
				select {
				case <-u.Done():
				default:
					t.Errorf("it goes on: %s", got.text())
					return
				}
				if !errors.Is(u.Err(), c.want) || !strings.HasSuffix(got.text(), "gap") {
					t.Error(u.Err(), got.text())
				}
			})
		})
	}
}

// The end, in each state it can find a subscription in.
func TestSessionEnd(t *testing.T) {
	for name, end := range map[string]func(t *testing.T, s *client.Session, u *client.SessionSubscription) error{
		"close": func(_ *testing.T, s *client.Session, _ *client.SessionSubscription) error { return s.Close() },
		"shutdown": func(t *testing.T, s *client.Session, _ *client.SessionSubscription) error {
			return s.Shutdown(t.Context())
		},
		"unsubscribe": func(t *testing.T, _ *client.Session, u *client.SessionSubscription) error {
			return u.Unsubscribe(t.Context())
		},
	} {
		for state, before := range map[string]func(p *plant){
			"running":   func(*plant) {},
			"no device": func(p *plant) { _ = p.Remove(plcAddr); time.Sleep(3 * time.Second) },
			"lost":      func(p *plant) { p.cut(errRefused); time.Sleep(3 * time.Second) },
			"breaking":  func(p *plant) { p.cut(nil) },
		} {
			t.Run(name+" "+state, func(t *testing.T) {
				session(t, counter, func(t *testing.T, p *plant, s *client.Session) {
					var got record
					u := subscribe(t, s, got.add)
					before(p)
					err := end(t, s, u)
					if none := state == "lost" || state == "breaking"; name == "shutdown" && none != (err != nil) || name != "shutdown" && err != nil && (state != "breaking" || !errors.Is(err, client.ErrConnectionLost)) {
						t.Error(err)
					}
					<-u.Done()
					if name == "unsubscribe" != (u.Err() == nil) || u.Err() != nil && !errors.Is(u.Err(), client.ErrClosed) {
						t.Error(u.Err())
					}
					list := got.text()
					if state == "running" && list != "1" {
						t.Errorf("the end was reported as a gap: %s", list)
					}
					time.Sleep(time.Minute)
					got.want(t, list)
					if name == "unsubscribe" {
						return
					}
					if _, err := s.Client(); !errors.Is(err, client.ErrClosed) {
						t.Error(err)
					}
					if _, err := s.WaitClient(t.Context()); !errors.Is(err, client.ErrClosed) {
						t.Error(err)
					}
					if _, err := s.Subscribe(t.Context(), plcAddr, "Main.x", client.SubscribeRequest{}, got.add); !errors.Is(err, client.ErrClosed) {
						t.Error(err)
					}
				})
			})
		}
	}
}

// A handler may end what it belongs to, in a sample and in a gap, and it may fail.
func TestSessionHandler(t *testing.T) {
	for name, c := range map[string]struct {
		do   func(s *client.Session, u *client.SessionSubscription)
		want error
	}{
		"unsubscribe": {func(_ *client.Session, u *client.SessionSubscription) { _ = u.Unsubscribe(context.Background()) }, nil},
		"close":       {func(s *client.Session, _ *client.SessionSubscription) { _ = s.Close() }, client.ErrClosed},
		"shutdown":    {func(s *client.Session, _ *client.SessionSubscription) { _ = s.Shutdown(context.Background()) }, client.ErrClosed},
		"panic":       {func(*client.Session, *client.SessionSubscription) { panic("x") }, client.ErrHandler},
		"goexit":      {func(*client.Session, *client.SessionSubscription) { runtime.Goexit() }, client.ErrHandler},
	} {
		for _, inGap := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s gap=%v", name, inGap), func(t *testing.T) {
				session(t, counter, func(t *testing.T, p *plant, s *client.Session) {
					ready := make(chan *client.SessionSubscription, 1)
					u := subscribe(t, s, func(got client.Update) {
						if (got.Gap != nil) == inGap && (inGap || got.Sample.Data[0] == 2) {
							c.do(s, <-ready)
						}
					})
					ready <- u
					if inGap {
						p.cut(nil)
					} else {
						set(t, p.plc, 2)
					}
					<-u.Done()
					if !errors.Is(u.Err(), c.want) {
						t.Error(u.Err())
					}
				})
			})
		}
	}
}

// A router can accept a connection and answer nothing on it, as the .NET server does
// now and then after a lost connection. The session does not stay with it.
func TestSessionSilent(t *testing.T) {
	session(t, counter, func(t *testing.T, p *plant, s *client.Session) {
		var got record
		u := subscribe(t, s, got.add)
		p.mu.Lock()
		p.silent = true
		p.mu.Unlock()
		p.cut(nil)
		time.Sleep(time.Second) // it has the silent connection now
		c, err := s.WaitClient(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(4 * time.Second) // of the 5 s that a request has
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		if err := c.Device(plcAddr).Write(ctx, server.SymbolGroup, 0, []byte{9, 0}); !errors.Is(err, client.ErrTimeout) || c.Err() != nil {
			t.Errorf("a short limit of the caller says nothing: %v, %v", err, c.Err())
		}
		p.mu.Lock()
		p.silent = false
		p.mu.Unlock()
		time.Sleep(5 * time.Second)
		if !errors.Is(c.Err(), client.ErrConnectionLost) {
			t.Error(c.Err())
		}
		got.want(t, "1 gap 1") // and the write was not sent again
		if u.Err() != nil || s.Stats().Connections != 3 {
			t.Errorf("%v, %+v", u.Err(), s.Stats())
		}
		// A connection that has answered before is kept when a request times out.
		if c, err = s.Client(); err != nil {
			t.Fatal(err)
		}
		if err := p.plc.HandleRead(0x1234, func(ctx context.Context, _ server.Request) ([]byte, error) { <-ctx.Done(); return nil, ctx.Err() }); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Device(plcAddr).Read(t.Context(), 0x1234, 0, 1); err == nil || c.Err() != nil {
			t.Error(err, c.Err())
		}
	})
}

// What was not sent, or was sent a moment ago, says nothing about the router: the
// time counts from the end of the first write, not from the call of the application.
func TestSessionCongested(t *testing.T) {
	for name, c := range map[string]struct {
		stall, answer time.Duration
		callers       int           // concurrent requests of the application
		limit         time.Duration // of each; 0 is that of the client, 5 s
	}{
		"sent late, answered late":           {4 * time.Second, 2 * time.Second, 0, 0},
		"sent late, concurrent requests":     {4 * time.Second, 2 * time.Second, 10, 0},
		"nothing sent within the timeout":    {6 * time.Second, 0, 0, 0},
		"none of many sent in time":          {6 * time.Second, 0, 10, 0},
		"answers come when nobody waits now": {0, 3 * time.Second, 10, time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			session(t, counter, func(t *testing.T, p *plant, s *client.Session) {
				var got record
				if c.limit == 0 { // else only the application asks
					subscribe(t, s, got.add)
				}
				p.mu.Lock()
				p.stall = c.stall
				p.mu.Unlock()
				p.cut(nil)
				time.Sleep(time.Second)
				p.delay.Store(int64(c.answer)) // not before: it would delay the end of the first connection
				now, err := s.WaitClient(t.Context())
				if err != nil {
					t.Error(err)
					return
				}
				var g sync.WaitGroup
				for range c.callers {
					g.Go(func() {
						ctx := t.Context()
						if c.limit > 0 {
							var cancel context.CancelFunc
							ctx, cancel = context.WithTimeout(ctx, c.limit)
							defer cancel()
						}
						_, _ = now.Device(plcAddr).State(ctx)
					})
				}
				g.Wait()
				p.delay.Store(0)
				time.Sleep(time.Minute)
				if now.Err() != nil || s.Stats().Connections != 2 {
					t.Errorf("the connection was given up: %v, %+v", now.Err(), s.Stats())
				}
				if c.limit == 0 && !strings.HasSuffix(got.text(), "gap 1") {
					t.Error(got.text())
				}
			})
		})
	}
}

// An application that closes the client gets another one.
func TestSessionClientClosed(t *testing.T) {
	session(t, counter, func(t *testing.T, _ *plant, s *client.Session) {
		var got record
		subscribe(t, s, got.add)
		c, err := s.Client()
		if err != nil {
			t.Fatal(err)
		}
		_ = c.Close()
		time.Sleep(5 * time.Second)
		got.want(t, "1 gap 1")
		if g := got.interrupted()[0]; !errors.Is(g.Reason, client.ErrConnectionLost) || !errors.Is(g.Reason, client.ErrClosed) {
			t.Error(g.Reason)
		}
	})
}

// A connection that is made while the session closes is closed too.
func TestSessionCloseInDial(t *testing.T) {
	session(t, counter, func(t *testing.T, p *plant, s *client.Session) {
		p.mu.Lock()
		p.dialed = func() {
			go func() { _ = s.Close() }()
			time.Sleep(time.Millisecond)
		}
		p.mu.Unlock()
		p.cut(nil)
		<-s.Done()
		p.mu.Lock()
		defer p.mu.Unlock()
		if len(p.conns) != 2 || !p.conns[1].closed.Load() {
			t.Error(len(p.conns))
		}
	})
}

// A subscription that the device confirms while the session shuts down is removed.
func TestSessionShutdownInSubscribe(t *testing.T) {
	session(t, counter, func(t *testing.T, p *plant, s *client.Session) {
		p.delay.Store(int64(100 * time.Millisecond))
		subscribed := make(chan error, 1)
		go func() {
			_, err := s.Subscribe(t.Context(), plcAddr, "Main.x", client.SubscribeRequest{}, func(client.Update) {})
			subscribed <- err
		}()
		c, err := s.Client()
		if err != nil {
			t.Fatal(err)
		}
		for c.Stats().Requests < 3 { // the handle, the symbol, the subscription
			time.Sleep(time.Millisecond)
		}
		if err := s.Shutdown(t.Context()); err != nil {
			t.Error(err)
		}
		if err := <-subscribed; !errors.Is(err, client.ErrClosed) {
			t.Error(err)
		}
	})
}

// Without its revision, nothing tells whether a structure is the same later.
func TestSessionNoRevision(t *testing.T) {
	session(t, func(t *testing.T) *server.Server {
		s := newPLC(t, "ST_X", nil, adscodec.DataType{Name: "ST_X", Size: 2, DataType: 65, Members: []adscodec.DataType{{Name: "a", Type: "INT", DataType: 2, Size: 2}}})
		if err := s.AddSymbol(server.Symbol{Name: "TwinCAT_SystemInfoVarList._AppInfo.OnlineChangeCnt", Type: "INT"}); err != nil {
			t.Fatal(err)
		}
		return s
	}, func(t *testing.T, _ *plant, s *client.Session) {
		if _, err := s.Subscribe(t.Context(), plcAddr, "Main.x", client.SubscribeRequest{}, func(client.Update) {}); !errors.Is(err, client.ErrInvalidAnswer) {
			t.Error(err)
		}
	})
}

// Subscribe tries once, and says why it did not work.
func TestSessionRefuses(t *testing.T) {
	session(t, counter, func(t *testing.T, p *plant, s *client.Session) {
		h := func(client.Update) {}
		try := func(name string, r client.SubscribeRequest, h func(client.Update)) error {
			_, err := s.Subscribe(t.Context(), plcAddr, name, r, h)
			return err
		}
		for name, err := range map[string]error{"handler": try("Main.x", client.SubscribeRequest{}, nil), "group": try("Main.x", client.SubscribeRequest{Group: 1}, h),
			"offset": try("Main.x", client.SubscribeRequest{Offset: 1}, h), "length": try("Main.x", client.SubscribeRequest{Length: 1}, h), "queue": try("Main.x", client.SubscribeRequest{QueueBytes: 1}, h)} {
			if !errors.Is(err, client.ErrNotSent) {
				t.Errorf("%s: %v", name, err)
			}
		}
		if err := try("Main.none", client.SubscribeRequest{}, h); !errors.Is(err, adscodec.CodeSymbolNotFound) {
			t.Error(err)
		}
		p.cut(errRefused)
		if err := try("Main.x", client.SubscribeRequest{}, h); !errors.Is(err, client.ErrNotSent) || !errors.Is(err, client.ErrConnectionLost) {
			t.Error(err)
		}
	})
	for _, r := range []client.Reconnect{{MinWait: -1}, {MinWait: 2, MaxWait: 1}} {
		if _, err := client.DialSession(t.Context(), "192.0.2.10", r); err == nil {
			t.Errorf("%+v", r)
		}
	}
	calls := 0
	if _, err := client.DialSession(t.Context(), "192.0.2.10", client.Reconnect{}, client.WithDialer(func(context.Context, string, string) (net.Conn, error) {
		calls++
		return nil, errRefused
	})); !errors.Is(err, errRefused) || calls != 1 {
		t.Error(err, calls)
	}
}

// Close ends a wait for a connection, also between two attempts to make one.
func TestSessionWaitClientClose(t *testing.T) {
	session(t, counter, func(t *testing.T, p *plant, s *client.Session) {
		p.cut(errors.New("no route"))
		time.Sleep(10 * time.Second)
		waited := make(chan error, 1)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
			defer cancel()
			_, err := s.WaitClient(ctx)
			waited <- err
		}()
		synctest.Wait()
		_ = s.Close()
		synctest.Wait()
		select {
		case err := <-waited:
			if !errors.Is(err, client.ErrClosed) || !errors.Is(err, client.ErrNotSent) {
				t.Error(err)
			}
		default:
			t.Error("Close did not end the wait")
		}
	})
}
