// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/internal/pipe"
)

func newTest(t *testing.T, opts ...Option) *Server {
	t.Helper()
	s, err := New(ams.Addr{Port: 851}, opts...)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddSymbol(Symbol{Name: "x", Type: "INT"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close(); <-s.Done() })
	return s
}

func TestListen(t *testing.T) {
	s := newTest(t)
	if err := s.ListenAndServe("192.0.2.77:0"); err == nil || errors.Is(err, ErrClosed) {
		t.Errorf("an address of another machine: %v", err)
	}
	_ = s.Close()
	for _, address := range []string{"", "localhost:0"} { // the end of the server also ends the lookup of a name
		if err := s.ListenAndServe(address); !errors.Is(err, ErrClosed) {
			t.Errorf("%q: %v", address, err)
		}
	}
}

// late gives a connection when the server has closed it.
type late struct {
	closed chan struct{}
	conn   net.Conn
}

func (l *late) Accept() (net.Conn, error) { <-l.closed; return l.conn, nil }
func (l *late) Close() error {
	select {
	case <-l.closed:
	default:
		close(l.closed)
	}
	return nil
}
func (l *late) Addr() net.Addr { return &net.TCPAddr{} }

// A connection that arrives while the server closes is closed, and one that is no
// TCP connection has no route.
func TestConnectionRefused(t *testing.T) {
	s := newTest(t, WithRoute(ams.NetID{1}, netip.MustParseAddr("192.0.2.20")))
	other, conn := net.Pipe()
	s.accept(conn)
	if _, err := other.Read(make([]byte, 1)); err == nil {
		t.Error("a connection without an address was taken")
	}
	other, conn = net.Pipe()
	served := make(chan error)
	go func() { served <- s.Serve(&late{make(chan struct{}), conn}) }()
	for {
		s.mu.Lock()
		n := len(s.listeners)
		s.mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	_ = s.Close()
	if err := <-served; !errors.Is(err, ErrClosed) {
		t.Error(err)
	}
	if _, err := other.Read(make([]byte, 1)); err == nil {
		t.Error("open")
	}
	other, conn = net.Pipe()
	s.accept(conn)
	if _, err := other.Read(make([]byte, 1)); err == nil || s.Stats().Refused != 2 {
		t.Error(err, s.Stats().Refused)
	}
}

// A client that goes away in the middle of a request leaves nothing behind.
func TestHalfRequest(t *testing.T) {
	s := newTest(t, InsecureAllowAnyClient())
	client, conn := pipe.Conns("192.0.2.20:5000", "192.0.2.10:48898")
	s.accept(conn)
	h := ams.Header{Command: adscodec.CmdRead, Target: s.Addr(), StateFlags: adscodec.FlagCommand, Length: 12}
	b := binary.LittleEndian.AppendUint32([]byte{0, 0}, 32+h.Length)
	b = append(b, h.Append(nil)...)
	if _, err := client.Write(append(b, 1, 2)); err != nil {
		t.Fatal(err)
	}
	for s.Stats().Requests == 0 {
		time.Sleep(time.Millisecond)
	}
	_ = client.Close()
	for s.Stats().Connections > 0 {
		time.Sleep(time.Millisecond)
	}
	if st := s.Stats(); st.Requests != 1 || st.Memory != 0 {
		t.Errorf("%+v", st)
	}
}

// A device that has left takes no subscription, and does not wait for a client that
// is gone.
func TestLeft(t *testing.T) {
	s := newTest(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c := newConn(&link{h: s.host, ctx: ctx, out: make(chan outFrame, 4)}, s)
	r := adscodec.AddNotificationRequest{Group: SymbolGroup, Length: 2, Mode: adscodec.TransCyclic}
	c.subscribe(ams.Header{}, r)
	close(c.gone)
	before := s.memory.Load()
	c.subscribe(ams.Header{}, r)
	if len(c.subs) != 1 || c.link.subs.Load() != 1 || s.memory.Load() != before {
		t.Errorf("%d subscriptions, %d bytes more", len(c.subs), s.memory.Load()-before)
	}
	done := make(chan struct{})
	go func() { c.notify(); close(done) }()
	select {
	case <-done:
		t.Error("it did not wait for the answer with the handle")
	case <-time.After(20 * time.Millisecond):
	}
	c.changed <- struct{}{} // something else happened: it goes on waiting
	c.changed <- struct{}{}
	cancel()
	<-done
	if c.link.subs.Load() != 0 || s.memory.Load() != 0 {
		t.Errorf("%d subscriptions, %d bytes", c.link.subs.Load(), s.memory.Load())
	}
}
