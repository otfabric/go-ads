// SPDX-License-Identifier: MIT

// Package pipe is a network in memory for tests: connections with TCP
// addresses that work in a testing/synctest bubble.
package pipe

import (
	"context"
	"net"
	"net/netip"
	"sync"
)

// Listener is a net.Listener whose connections come from Dial.
type Listener struct {
	addr  netip.AddrPort
	conns chan net.Conn
	once  sync.Once
	done  chan struct{}
}

// Listen returns a listener that says it listens on addr.
func Listen(addr string) *Listener {
	return &Listener{addr: netip.MustParseAddrPort(addr), conns: make(chan net.Conn), done: make(chan struct{})}
}

// Accept implements net.Listener.
func (l *Listener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

// Close implements net.Listener.
func (l *Listener) Close() error {
	l.once.Do(func() { close(l.done) })
	return nil
}

// Addr implements net.Listener.
func (l *Listener) Addr() net.Addr { return net.TCPAddrFromAddrPort(l.addr) }

// Dialer returns a dial function for connections from an address.
func (l *Listener) Dialer(from string) func(ctx context.Context, network, address string) (net.Conn, error) {
	return func(ctx context.Context, _, _ string) (net.Conn, error) {
		client, server := Conns(from, l.addr.String())
		select {
		case l.conns <- server:
			return client, nil
		case <-l.done:
			return nil, net.ErrClosed
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

type conn struct {
	net.Conn
	local, remote net.Addr
}

func (c conn) LocalAddr() net.Addr  { return c.local }
func (c conn) RemoteAddr() net.Addr { return c.remote }

// Conns returns the two ends of a connection between two addresses.
func Conns(client, server string) (net.Conn, net.Conn) {
	ca := net.TCPAddrFromAddrPort(netip.MustParseAddrPort(client))
	sa := net.TCPAddrFromAddrPort(netip.MustParseAddrPort(server))
	a, b := net.Pipe()
	return conn{a, ca, sa}, conn{b, sa, ca}
}
