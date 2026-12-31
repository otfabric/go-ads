// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"net"
	"net/netip"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/secure"
)

// Limits bounds what a server accepts and keeps. A zero field means the
// default.
type Limits struct {
	FrameData     int // bytes of data in a frame, sent or received; 16 MiB, and 40 at least
	Connections   int // 64, with those whose TLS handshake is not done
	Handshakes    int // of TLS at the same time; 16
	Clients       int // AMS addresses that use a device, on all connections together, and programs that are registered; 1024. A connection can have a quarter. Who holds nothing at a device makes room for others; at a program, an address stays with its connection
	Subscriptions int // for each connection, all its clients together, also at devices on other machines; 1024
	Handles       int // symbol handles for each connection, in the same way; 4096
	SumItems      int // items of a sum command; 500, the most Beckhoff specifies
	Handlers      int // handlers running at once, abandoned ones and those whose answer waits for a slow client included; 32
	Memory        int // bytes in requests, answers, subscriptions, handles of methods and the converted values of method calls, of every connection together; 64 MiB. Handles of methods have an eighth of it for one connection and a quarter for one source, and subscriptions a quarter and a half
}

func (l Limits) withDefaults() (Limits, error) {
	for _, f := range []struct {
		name string
		v    *int
		def  int
	}{
		{"FrameData", &l.FrameData, 16 << 20}, {"Connections", &l.Connections, 64}, {"Handshakes", &l.Handshakes, 16}, {"Clients", &l.Clients, 1024}, {"Subscriptions", &l.Subscriptions, 1024},
		{"Handles", &l.Handles, 4096}, {"SumItems", &l.SumItems, 500}, {"Handlers", &l.Handlers, 32}, {"Memory", &l.Memory, 64 << 20},
	} {
		if *f.v == 0 {
			*f.v = f.def
		}
		if *f.v < 0 || uint64(*f.v) > math.MaxUint32/2 {
			return l, fmt.Errorf("ads: limit %s is %d", f.name, *f.v)
		}
	}
	if l.FrameData < minFrameData {
		return l, fmt.Errorf("ads: limit FrameData is %d, and a frame needs %d", l.FrameData, minFrameData)
	}
	return l, nil
}

// frame returns FrameData as a transport takes it, in the range that withDefaults keeps
// it in.
func (l Limits) frame() uint32 {
	return uint32(min(max(l.FrameData, minFrameData), math.MaxUint32/2))
}

// count32 returns a length or a count for a field of 32 bits. What a server keeps and
// sends is within its limits, of which none is above half of what the field holds; a
// number that is not becomes the nearest end of that range, and never another number.
func count32(n int) uint32 { return uint32(min(max(n, 0), math.MaxUint32/2)) }

// minFrameData is the least that Limits.FrameData can be: the longest fixed part of a
// command, which is the request of a subscription. What is computed from the limit
// takes the 8 to 32 bytes around a value from it, and has to have something left.
const minFrameData = adscodec.AddNotificationLen

type route struct {
	netID ams.NetID
	ip    netip.Addr
}

type config struct {
	info              adscodec.DeviceInfo
	limits            Limits
	routes            map[route]bool
	peers             map[ams.NetID]bool
	anyClient         bool
	tls               *secure.Server
	handlerTimeout    time.Duration
	ioTimeout         time.Duration
	minCycle          time.Duration
	events            func(Event)
	logger            *slog.Logger
	authorizer        Authorizer
	authorizerTimeout time.Duration
	firstFrame        time.Duration
	compatible        Compatibility
	utf8              bool
	page              adscodec.CodePage

	ofHost, ofDevice []string // options that were given, for [Router]
}

// Compatibility names a known deviation from the published protocol that a
// server accepts. All are off by default.
type Compatibility int

const (
	// DotNetAddNotification accepts requests for notifications without the 16
	// reserved bytes at the end. The client of Beckhoff's .NET packages
	// (Beckhoff.TwinCAT.Ads, seen with 8.0.123) sends them. Without this
	// option it gets [adscodec.CodeInvalidSize].
	DotNetAddNotification Compatibility = 1 << iota
)

// Option configures [New] and [NewRouter].
type Option func(*config)

// WithInfo sets what the server says about itself. The default name is
// "go-ads".
func WithInfo(i adscodec.DeviceInfo) Option {
	return func(c *config) { c.info, c.ofDevice = i, append(c.ofDevice, "WithInfo") }
}

// WithRoute lets a client in: its AMS NetID, and the IP address it connects
// from.
func WithRoute(client ams.NetID, from netip.Addr) Option {
	return func(c *config) {
		c.routes[route{client, from.Unmap()}] = true
		c.ofHost = append(c.ofHost, "WithRoute")
	}
}

// PeerConn is a connection of a transport without IP addresses, whose listener says which
// AMS NetID is at the other end. [Server.Serve] takes it only for a NetID of [WithPeer].
// Requests with another NetID end it.
//
// One whose frames are shorter than [Limits].FrameData has a method MaxData() int too, with
// the most bytes of data after an AMS header. An answer that is longer becomes the error
// [adscodec.CodeInvalidSize], and so does a subscription with longer samples. A client reads
// a symbol table that does not fit one name at a time.
type PeerConn interface {
	net.Conn
	PeerNetID() ams.NetID
}

// WithPeer lets a client in on each [PeerConn], as package adsmqtt makes them. It lets nobody
// in on TCP: that is [WithRoute]. How far the NetID can be trusted is up to the listener.
func WithPeer(client ams.NetID) Option {
	return func(c *config) {
		if c.peers == nil {
			c.peers = map[ams.NetID]bool{}
		}
		c.peers[client] = true
		c.ofHost = append(c.ofHost, "WithPeer")
	}
}

// InsecureAllowAnyClient lets every client in that can reach the server.
func InsecureAllowAnyClient() Option {
	return func(c *config) { c.anyClient, c.ofHost = true, append(c.ofHost, "InsecureAllowAnyClient") }
}

// WithTLS serves Secure ADS, and nothing without TLS. See package secure. A client has to
// be one of the peers and needs a route: the peer says who it is, and [WithRoute] from
// where it may come. With [secure.Server].Login, a new peer can get both with a password.
// A request with another NetID than that of the connection ends it.
//
// The time of [WithFrameTimeout] limits the TLS handshake together with what follows
// it before the first request, and [Limits].Handshakes how many run at the same time.
func WithTLS(s secure.Server) Option {
	return func(c *config) { c.tls, c.ofHost = &s, append(c.ofHost, "WithTLS") }
}

// WithLimits changes the limits of the server.
func WithLimits(l Limits) Option {
	return func(c *config) { c.limits, c.ofHost = l, append(c.ofHost, "WithLimits") }
}

// WithHandlerTimeout sets how long a request waits for its [Handler]; 3 s by
// default.
func WithHandlerTimeout(d time.Duration) Option {
	return func(c *config) { c.handlerTimeout, c.ofDevice = d, append(c.ofDevice, "WithHandlerTimeout") }
}

// WithFrameTimeout sets how long one frame may take to arrive once it began,
// and to leave; 10 s by default. The connection is closed after that.
func WithFrameTimeout(d time.Duration) Option {
	return func(c *config) { c.ioTimeout, c.ofHost = d, append(c.ofHost, "WithFrameTimeout") }
}

// WithFirstFrameTimeout sets how long a connection may stay without its first frame,
// after it was accepted and, with [WithTLS], after its handshake. One that sends nothing in
// that time is closed, with a ConnectionClosed event that has [CauseFirstFrame], and counts in
// [Stats].FirstFrameLate. The default is no limit: such a connection takes one of
// [Limits].Connections until its peer ends it.
//
// It is a limit for the first frame only. A connection that has sent one can be silent
// for any time, as one that only gets notifications is. It is not for a [PeerConn] or a
// program of [Router.ServeLocal], whose transports say when a peer is there.
func WithFirstFrameTimeout(d time.Duration) Option {
	return func(c *config) { c.firstFrame, c.ofHost = d, append(c.ofHost, "WithFirstFrameTimeout") }
}

// WithCompatibility accepts known deviations; see [Compatibility].
func WithCompatibility(m Compatibility) Option {
	return func(c *config) { c.compatible, c.ofDevice = c.compatible|m, append(c.ofDevice, "WithCompatibility") }
}

// WithUTF8Strings says that the PLC program has UTF-8 in every STRING, as TwinCAT does
// from 3.1.4026 on for a project with the setting "UTF8 Encoding for STRING". The text
// that a method gets and returns is UTF-8 then. The first values of symbols are the
// caller's to encode, see [adscodec.Types.WithUTF8Strings].
func WithUTF8Strings() Option {
	return func(c *config) { c.utf8, c.ofDevice = true, append(c.ofDevice, "WithUTF8Strings") }
}

// WithUTF8Names writes the names, comments and attributes of symbols and types in UTF-8,
// and says so to clients. The default is Windows-1252. It is no matter of values: see [WithUTF8Strings].
func WithUTF8Names() Option {
	return func(c *config) { c.page, c.ofDevice = adscodec.CodePageUTF8, append(c.ofDevice, "WithUTF8Names") }
}

// WithMinCycle sets the shortest cycle of a notification; 10 ms by default. A
// client that asks for a shorter one gets this one.
func WithMinCycle(d time.Duration) Option {
	return func(c *config) { c.minCycle, c.ofDevice = d, append(c.ofDevice, "WithMinCycle") }
}

// WithEvents sets a function that gets the security-relevant events. It is
// called on a goroutine of its own, one event at a time and in order, through a
// queue of 1152. When it is slow, events are dropped and counted; it cannot delay
// or change an answer, and neither can a panic in it, which is counted in
// [Stats].Panics.
//
// The queue has room for four classes of events, so that many of one class
// cannot push out the others: 512 for the changes of clients that were let in
// (ChangeDone, ChangeRefused, ChangeUnknown), 128 for connections that were
// refused, which anybody who reaches the port can cause, 128 for requests that
// were refused, which a client that was let in can send as often as it likes
// (RequestRefused, ForwardRefused, ProgramRefused, LimitReached), and 384 for
// everything else: the connections, the routes, the programs and the devices.
// [Stats] counts what each class lost: EventsDropped, RefusedEventsDropped,
// RequestEventsDropped and SecurityEventsDropped. Of the refused connections, 32
// are reported in a second, and beyond those the first of each source until 32
// sources had one; of the refused requests, 32 for each connection;
// the next event of that kind, for requests on that connection, says in
// Suppressed how many were left out, and [Stats] counts them in RefusedUnlisted
// and RequestsUnlisted.
func WithEvents(fn func(Event)) Option {
	return func(c *config) { c.events, c.ofHost = fn, append(c.ofHost, "WithEvents") }
}

// EventKind is the kind of an [Event].
type EventKind int

// Event kinds.
const (
	// ConnectionAccepted: the address of the client has a route, and with
	// [WithTLS] its certificate was verified. Its NetID is checked with every
	// request.
	ConnectionAccepted EventKind = iota + 1
	// ConnectionRefused: closed at once, for Reason.
	ConnectionRefused
	// ConnectionClosed: an accepted connection ended, for Reason. When a request ended it
	// because of its address, with [CauseNoRoute] or [CauseForeignSource], Source is that
	// address. Nobody has verified it, also not with TLS.
	ConnectionClosed
	// ChangeDone: a write, a ReadWrite to a changing index group or a
	// WriteControl was carried out, by the server or by a handler that
	// returned no error. It does not say that the client got the answer.
	ChangeDone
	// ChangeRefused: such a request was answered with Code. When a handler
	// failed or timed out, it may have changed something. A handler that
	// returns after its request ended gives one more event, with a Reason.
	ChangeRefused
	// ProgramRegistered: a program on this machine got the port of Source; see
	// [Router.ServeLocal].
	ProgramRegistered
	// ProgramRefused: it asked for the port of Source and did not get it, for Reason.
	ProgramRefused
	// ClientEnded: what the client at Source held was released before the end of the
	// connection, for Reason. That includes the port of a program.
	ClientEnded
	// RouteAdded: a peer logged in, and has a route with the NetID of Source and the
	// address of Remote now; see [secure.Server].Login.
	RouteAdded
	// ForwardRefused: a request for a device on another machine was answered with Code and
	// not sent, for Reason; see [Router.Forward].
	ForwardRefused
	// ChangeUnknown: a request that can change such a device was sent and has no answer. It
	// may have been carried out. ChangeDone and ChangeRefused are for one that has.
	ChangeUnknown
	// DeviceConnected and DeviceLost: the connection to such a device, Target. With Secure ADS
	// Source has the NetID that the router there proved. An attempt that failed
	// is a DeviceLost, too, with a Reason.
	DeviceConnected
	DeviceLost
	// RequestRefused: the [Authorizer] refused a request, or failed, and the request was
	// answered with Code and not carried out or passed on. Operation is its class, Cause
	// tells a refusal from a failure, and Reason is the error. At most 32 for a connection
	// in a second, together with its ForwardRefused and ProgramRefused; Suppressed has how
	// many were left out.
	RequestRefused
	// LimitReached: something was refused because of the limit that Cause names. At most
	// one for each limit in a second; Suppressed has how many were left out.
	LimitReached
	// RouteForgotten: the route of a login, with the NetID of Source and the address of
	// Remote, made room for a newer one: it had no connection, and was used longest ago.
	RouteForgotten
)

// String returns the name of the kind.
func (k EventKind) String() string {
	names := [...]string{"?", "ConnectionAccepted", "ConnectionRefused", "ConnectionClosed", "ChangeDone", "ChangeRefused", "ProgramRegistered", "ProgramRefused", "ClientEnded", "RouteAdded", "ForwardRefused", "ChangeUnknown", "DeviceConnected", "DeviceLost", "RequestRefused", "LimitReached", "RouteForgotten"}
	if k < 1 || int(k) >= len(names) {
		return fmt.Sprintf("EventKind(%d)", int(k))
	}
	return names[k]
}

// Event is a security-relevant fact. It never has the data of a request, a
// certificate, a key, a user name or a password.
type Event struct {
	Kind   EventKind
	Time   time.Time
	ConnID uint64 // of one connection, not used again by this server
	Remote netip.AddrPort
	Reason string // for people; it can have text that the peer sent
	Cause  Cause  // of a refusal, an end or a limit; [CauseNone] where a kind has none
	// Identity says how the server knows who is at the other end, and so what Source is
	// worth. Every event of a connection has it, those of its requests, changes and programs
	// too. It is 0 for a connection that was refused before that was known.
	Identity Identity
	// Secure is who the peer proved to be, with Secure ADS, in ConnectionAccepted and
	// RouteAdded: the NetID of its router, and what identifies its certificate. In a
	// ConnectionRefused it is what the peer presented and the server did not accept, as
	// far as the handshake came. It is zero in every other event: join them by ConnID.
	Secure secure.Connection
	// Suppressed is how many events were left out before this one: of this kind, and for
	// a request that was refused, of the refused requests of its connection.
	Suppressed uint64

	// Of a request.
	Source        ams.Addr // claimed by the client; with TLS, its NetID was verified, but see [ConnectionClosed]
	Target        ams.Addr // the device
	InvokeID      uint32
	Command       uint16 // see [adscodec.CommandName]
	Group, Offset uint32
	Code          adscodec.ReturnCode
	Operation     Operation // of a RequestRefused
}

// Request is what a [Handler] gets.
type Request struct {
	ConnID        uint64
	Remote        netip.AddrPort
	Source        ams.Addr // claimed by the client; with TLS, its NetID was verified
	Identity      Identity // how the server knows who the client is
	Command       uint16   // CmdRead, CmdWrite, CmdReadWrite or CmdWriteControl
	Group, Offset uint32
	ReadLength    int    // bytes the client wants at most
	Data          []byte // written by the client; the handler owns it

	// Of a WriteControl.
	ADSState    adscodec.State
	DeviceState uint16
}

// Handler answers a request. It returns at most ReadLength bytes, which are
// ignored for a Write and a WriteControl. An error that wraps an
// [adscodec.ReturnCode] is sent to the client, any other becomes
// [adscodec.CodeDeviceError].
type Handler func(ctx context.Context, r Request) ([]byte, error)
