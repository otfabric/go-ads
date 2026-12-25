// SPDX-License-Identifier: MIT

package discovery

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"sync"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
)

// DefaultAddress is where a [Responder] listens unless it gets an address.
const DefaultAddress = "127.0.0.1:" + DefaultPort

// Info is what a [Responder] says about its device.
type Info struct {
	NetID   ams.NetID
	Name    string // of the computer, ASCII
	Version Version
}

// RouteRequest is what a [RouteHandler] gets. Nothing in it is proven, and the
// password arrived in clear.
type RouteRequest struct {
	Route
	Remote netip.AddrPort
}

// RouteHandler decides about a route request. The request is answered with
// success when it returns nil, with an [adscodec.ReturnCode] that its error
// wraps, and with [adscodec.CodeDeviceError] for any other error or a panic. A
// wrong password is [adscodec.CodeInvalidAccess].
//
// The responder calls it for one request at a time and answers nothing
// meanwhile. ctx ends with Close.
type RouteHandler func(ctx context.Context, r RouteRequest) error

// Responder answers [Identify], [Search] and [AddRoute] for a device. Without
// a [RouteHandler] it refuses every route request.
//
// It adds no route itself: package server takes its routes when it is made.
type Responder struct {
	answer  []adscodec.ServiceTag
	source  ams.Addr
	handler RouteHandler
	ctx     context.Context
	cancel  context.CancelFunc

	mu     sync.Mutex
	closed bool
	conns  map[net.PacketConn]struct{}
}

// NewResponder returns a responder for a device. h may be nil.
func NewResponder(i Info, h RouteHandler) (*Responder, error) {
	name, err := adscodec.TextTag(adscodec.TagHost, i.Name)
	if err != nil {
		return nil, fmt.Errorf("ads: device name: %w", err)
	}
	if i.NetID == (ams.NetID{}) || len(i.Name) > 255 {
		return nil, fmt.Errorf("ads: %w: no NetID, or a name longer than 255 bytes", adscodec.ErrValue)
	}
	r := &Responder{source: ams.Addr{NetID: i.NetID, Port: adscodec.PortSystemService}, handler: h, conns: map[net.PacketConn]struct{}{}}
	r.answer = []adscodec.ServiceTag{name, {ID: adscodec.TagVersion, Data: binary.LittleEndian.AppendUint16([]byte{i.Version.Major, i.Version.Minor}, i.Version.Build)}}
	r.ctx, r.cancel = context.WithCancel(context.Background())
	return r, nil
}

// ListenAndServe listens on a UDP address and answers until Close, which makes
// it return [ErrClosed]. With an empty address it listens on [DefaultAddress].
// To get broadcasts, a device usually has to listen on every interface, with
// ":48899".
func (r *Responder) ListenAndServe(address string) error {
	if address == "" {
		address = DefaultAddress
	}
	conn, err := new(net.ListenConfig).ListenPacket(r.ctx, "udp4", address)
	if err != nil {
		if r.ctx.Err() != nil {
			return ErrClosed
		}
		return fmt.Errorf("ads: listen: %w", err)
	}
	return r.Serve(conn)
}

// Serve answers on conn until Close, or until conn is closed. It closes conn.
// Datagrams that are not valid requests are ignored.
func (r *Responder) Serve(conn net.PacketConn) error {
	defer func() { _ = conn.Close() }()
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return ErrClosed
	}
	r.conns[conn] = struct{}{}
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		delete(r.conns, conn)
	}()
	buf := make([]byte, maxDatagram)
	for {
		n, from, err := conn.ReadFrom(buf)
		if r.ctx.Err() != nil {
			return ErrClosed
		}
		if errors.Is(err, net.ErrClosed) {
			return fmt.Errorf("ads: read: %w", err)
		}
		if err != nil {
			time.Sleep(5 * time.Millisecond) // see Search
			continue
		}
		if b := r.respond(buf[:n], from); b != nil && r.ctx.Err() == nil {
			_, _ = conn.WriteTo(b, from) // the requester asks again
		}
	}
}

// Close stops every Serve. It does not wait for a running handler, whose
// request stays without an answer. It is safe to call more than once and from
// multiple goroutines.
func (r *Responder) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	r.cancel()
	for c := range r.conns {
		_ = c.Close()
	}
	return nil
}

// respond returns the answer to a datagram, or nil for none.
func (r *Responder) respond(b []byte, from net.Addr) []byte {
	m, err := adscodec.ParseServiceMessage(b)
	if err != nil {
		return nil
	}
	a := adscodec.ServiceMessage{InvokeID: m.InvokeID, Service: m.Service | adscodec.ServiceAnswer, Source: r.source}
	switch m.Service {
	case adscodec.ServiceIdentify:
		a.Tags = r.answer
	case adscodec.ServiceAddRoute:
		code := r.route(m, from)
		a.Tags = []adscodec.ServiceTag{{ID: adscodec.TagStatus, Data: binary.LittleEndian.AppendUint32(nil, uint32(code))}}
	default:
		return nil
	}
	out, err := a.Append(nil)
	if err != nil {
		return nil
	}
	return out
}

func (r *Responder) route(m adscodec.ServiceMessage, from net.Addr) (code adscodec.ReturnCode) {
	if r.handler == nil {
		return adscodec.CodeServiceNotSupported
	}
	route, err := routeFrom(m)
	if err != nil {
		return adscodec.CodeInvalidData
	}
	var remote netip.AddrPort
	if a, err := netip.ParseAddrPort(from.String()); err == nil {
		remote = netip.AddrPortFrom(a.Addr().Unmap(), a.Port())
	}
	code = adscodec.CodeDeviceError // unless the handler returns
	defer func() { _ = recover() }()
	err = r.handler(r.ctx, RouteRequest{route, remote})
	if err == nil {
		return adscodec.CodeOK
	}
	if errors.As(err, &code) && code != adscodec.CodeOK {
		return code
	}
	return adscodec.CodeDeviceError
}
