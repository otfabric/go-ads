// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/internal/events"
	"github.com/otfabric/go-ads/internal/transport"
)

// DefaultAddress is where [Server.ListenAndServe] listens without an address.
const DefaultAddress = "127.0.0.1:48898"

// Errors of this package; test for them with errors.Is.
var (
	// ErrClosed reports use after Close.
	ErrClosed = errors.New("ads: server closed")
	// ErrSymbol reports a symbol that cannot be added, or does not exist.
	ErrSymbol = errors.New("ads: symbol")
	// ErrType reports a type that cannot be added.
	ErrType = errors.New("ads: type")
)

// Server is one ADS device. Its methods may be called from any goroutine,
// handlers included, except [Server.Wait].
type Server struct {
	addr ams.Addr
	cfg  config

	state    atomic.Uint32 // ADS state in the low half, device state in the high one
	memory   atomic.Int64
	stats    counters
	events   *events.Queue[Event]
	handlers chan struct{} // one element for each running handler
	ctx      context.Context
	cancel   context.CancelFunc
	done     chan struct{}
	wg       sync.WaitGroup // what Close waits for

	mu        sync.Mutex
	closed    bool
	running   int  // goroutines, handlers included
	stopped   bool // the queue of events
	nextConn  uint64
	conns     map[*conn]struct{}
	listeners map[net.Listener]struct{}
	groups    map[uint32]group
	control   Handler

	table table
}

type group struct{ read, change Handler }

// New returns a server for the device at addr. It has the ADS state Run.
func New(addr ams.Addr, opts ...Option) (*Server, error) {
	cfg := config{info: adscodec.DeviceInfo{Name: "go-ads"}, routes: map[route]bool{},
		handlerTimeout: 3 * time.Second, ioTimeout: 10 * time.Second, minCycle: 10 * time.Millisecond}
	for _, o := range opts {
		o(&cfg)
	}
	var err error
	if cfg.limits, err = cfg.limits.withDefaults(); err != nil {
		return nil, err
	}
	if cfg.handlerTimeout <= 0 || cfg.ioTimeout <= 0 || cfg.minCycle <= 0 {
		return nil, errors.New("ads: a timeout or cycle is not positive")
	}
	if _, err := cfg.info.Append(nil); err != nil {
		return nil, err
	}
	s := &Server{addr: addr, cfg: cfg, handlers: make(chan struct{}, cfg.limits.Handlers), done: make(chan struct{}),
		conns: map[*conn]struct{}{}, listeners: map[net.Listener]struct{}{}, groups: map[uint32]group{}}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	s.SetState(adscodec.DeviceState{ADS: adscodec.StateRun})
	if cfg.events != nil {
		s.running++
		s.events = events.New(1024, cfg.events, s.goroutineEnded)
	}
	return s, nil
}

// Addr returns the AMS address of the device.
func (s *Server) Addr() ams.Addr { return s.addr }

// SetState sets what ReadState answers.
func (s *Server) SetState(st adscodec.DeviceState) {
	s.state.Store(uint32(st.ADS) | uint32(st.Device)<<16)
}

// State returns what ReadState answers.
func (s *Server) State() adscodec.DeviceState {
	v := s.state.Load()
	return adscodec.DeviceState{ADS: adscodec.State(v & 0xFFFF), Device: uint16(v >> 16)}
}

// HandleRead sets the handler for reads of an index group. It must not change
// the device: a client that may only read reaches it.
func (s *Server) HandleRead(indexGroup uint32, h Handler) error {
	return s.setGroup(indexGroup, func(g *group) { g.read = h })
}

// HandleChange sets the handler for Write and ReadWrite requests of an index
// group. Without one they are refused.
func (s *Server) HandleChange(indexGroup uint32, h Handler) error {
	return s.setGroup(indexGroup, func(g *group) { g.change = h })
}

func (s *Server) setGroup(id uint32, set func(*group)) error {
	if id == SymbolGroup || id >= 0xF000 && id <= 0xFFFF {
		return fmt.Errorf("ads: index group %#x belongs to the server", id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.groups[id]
	set(&g)
	s.groups[id] = g
	return nil
}

// HandleControl sets the handler for WriteControl requests. Without one they
// are refused. The server does not change its state: the handler calls
// SetState if it wants to.
func (s *Server) HandleControl(h Handler) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.control = h
}

func (s *Server) group(id uint32) group {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.groups[id]
}

// ListenAndServe listens on a TCP address and serves until Close, which makes
// it return [ErrClosed]. With an empty address it listens on [DefaultAddress].
// An address without a host, such as ":48898", means every interface.
func (s *Server) ListenAndServe(address string) error {
	if address == "" {
		address = DefaultAddress
	}
	ln, err := new(net.ListenConfig).Listen(s.ctx, "tcp", address)
	if err != nil {
		if s.ctx.Err() != nil {
			return ErrClosed
		}
		return fmt.Errorf("ads: listen: %w", err)
	}
	return s.Serve(ln)
}

// Serve accepts connections on ln until Close, or until ln fails for good. It
// closes ln.
func (s *Server) Serve(ln net.Listener) error {
	defer func() { _ = ln.Close() }()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrClosed
	}
	s.listeners[ln] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.listeners, ln)
	}()
	var delay time.Duration
	for {
		c, err := ln.Accept()
		if s.ctx.Err() != nil {
			if err == nil {
				_ = c.Close()
			}
			return ErrClosed
		}
		if err == nil {
			delay = 0
			s.accept(c)
			continue
		}
		if errors.Is(err, net.ErrClosed) {
			return fmt.Errorf("ads: accept: %w", err)
		}
		delay = min(max(2*delay, 5*time.Millisecond), time.Second)
		select {
		case <-time.After(delay):
		case <-s.ctx.Done():
			return ErrClosed
		}
	}
}

func (s *Server) accept(nc net.Conn) {
	remote := remoteAddr(nc)
	refuse := func(id uint64, reason string) {
		_ = nc.Close()
		s.stats.refused.Add(1)
		s.event(Event{Kind: ConnectionRefused, ConnID: id, Remote: remote, Reason: reason})
	}
	s.mu.Lock()
	s.nextConn++
	id := s.nextConn
	switch {
	case s.closed:
		s.mu.Unlock()
		refuse(id, "server closed")
		return
	case len(s.conns) >= s.cfg.limits.Connections:
		s.mu.Unlock()
		refuse(id, "connection limit")
		return
	case !s.routeFrom(remote.Addr()):
		s.mu.Unlock()
		refuse(id, "no route for this address")
		return
	}
	c := &conn{s: s, id: id, remote: remote, t: transport.NewTCP(nc, uint32(s.cfg.limits.FrameData), s.cfg.ioTimeout),
		out: make(chan outFrame, 32), changed: make(chan struct{}, 1), handles: map[uint32]target{}, subs: map[uint32]*subscription{}, batches: map[ams.Addr]*batch{}}
	c.ctx, c.cancel = context.WithCancel(s.ctx)
	s.conns[c] = struct{}{}
	s.stats.accepted.Add(1)
	s.event(Event{Kind: ConnectionAccepted, ConnID: id, Remote: remote})
	for _, fn := range []func(){c.read, c.write, c.notify} {
		s.goLocked(true, fn)
	}
	s.mu.Unlock()
}

func remoteAddr(c net.Conn) netip.AddrPort {
	a, err := netip.ParseAddrPort(c.RemoteAddr().String())
	if err != nil {
		return netip.AddrPort{} // not a TCP address: no route matches it
	}
	return netip.AddrPortFrom(a.Addr().Unmap(), a.Port())
}

func (s *Server) routeFrom(ip netip.Addr) bool {
	if s.cfg.anyClient {
		return true
	}
	for r := range s.cfg.routes {
		if r.ip == ip {
			return true
		}
	}
	return false
}

func (s *Server) allowed(id ams.NetID, ip netip.Addr) bool {
	return s.cfg.anyClient || s.cfg.routes[route{id, ip}]
}

// goLocked starts a goroutine; library is one that Close waits for. s.mu is
// held.
func (s *Server) goLocked(library bool, fn func()) {
	s.running++
	if library {
		s.wg.Add(1)
	}
	go func() {
		if library {
			defer s.wg.Done()
		}
		defer s.goroutineEnded()
		fn()
	}()
}

func (s *Server) goroutineEnded() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.running--
	if !s.closed {
		return
	}
	// The queue of events outlives everything that may report one: a handler
	// that returns after Close may have changed the device.
	if s.events != nil && !s.stopped && s.running == 1 {
		s.stopped = true
		s.events.Stop()
	}
	if s.running == 0 {
		close(s.done)
	}
}

// Close stops listening and closes every connection. It does not wait for
// handlers or the event function, so that they may call it; [Server.Done] and
// [Server.Wait] do. What a handler returns after Close is not sent, but still
// reported as an event.
//
// Close is safe to call more than once and from multiple goroutines.
func (s *Server) Close() error {
	s.mu.Lock()
	first := !s.closed
	if first {
		s.closed = true
		s.cancel()
		for ln := range s.listeners {
			_ = ln.Close()
		}
		s.running++ // this call reports the end of the connections
	}
	conns := make([]*conn, 0, len(s.conns))
	for c := range s.conns {
		conns = append(conns, c)
	}
	s.mu.Unlock()
	for _, c := range conns {
		c.close(ErrClosed)
	}
	s.wg.Wait()
	if first {
		s.goroutineEnded()
	}
	return nil
}

// Done returns a channel that is closed when the server is closed and the last
// handler and event call returned.
func (s *Server) Done() <-chan struct{} { return s.done }

// Wait waits for [Server.Done] or the end of ctx. A handler must not call it:
// it would wait for itself.
func (s *Server) Wait(ctx context.Context) error {
	select {
	case <-s.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Server) event(e Event) {
	if s.events != nil {
		e.Time = time.Now()
		s.events.Put(e)
	}
}

func (s *Server) reserve(n int64) bool {
	if s.memory.Add(n) > int64(s.cfg.limits.Memory) {
		s.memory.Add(-n)
		return false
	}
	return true
}

// Stats counts what a server did since [New].
type Stats struct {
	Accepted      uint64 `json:"accepted"`      // connections
	Refused       uint64 `json:"refused"`       // connections
	Requests      uint64 `json:"requests"`      // answered or being answered
	Malformed     uint64 `json:"malformed"`     // frames that were refused, dropped or ended a connection
	Notifications uint64 `json:"notifications"` // frames that were sent, each with one sample or more
	Delayed       uint64 `json:"delayed"`       // samples put off because the client was slow or memory was short
	Compatibility uint64 `json:"compatibility"` // requests accepted because of [WithCompatibility]
	HandlersBusy  uint64 `json:"handlersBusy"`  // requests refused because every handler slot was taken
	HandlersLate  uint64 `json:"handlersLate"`  // handlers that returned after their request had ended
	EventsDropped uint64 `json:"eventsDropped"`
	Connections   int    `json:"connections"` // now
	Handlers      int    `json:"handlers"`    // running now, late ones included
	Memory        int64  `json:"memory"`      // bytes counted against [Limits].Memory now
}

type counters struct {
	accepted, refused, requests, malformed, notifications, delayed, compatibility, busy, late atomic.Uint64
}

// Stats returns the counters. They stay readable after Close.
func (s *Server) Stats() Stats {
	s.mu.Lock()
	conns := len(s.conns)
	s.mu.Unlock()
	return Stats{
		Accepted: s.stats.accepted.Load(), Refused: s.stats.refused.Load(), Requests: s.stats.requests.Load(), Malformed: s.stats.malformed.Load(),
		Notifications: s.stats.notifications.Load(), Delayed: s.stats.delayed.Load(), Compatibility: s.stats.compatibility.Load(), HandlersBusy: s.stats.busy.Load(), HandlersLate: s.stats.late.Load(),
		EventsDropped: s.events.Dropped(), Connections: conns, Handlers: len(s.handlers), Memory: s.memory.Load(),
	}
}
