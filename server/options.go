// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"fmt"
	"math"
	"net/netip"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
)

// Limits bounds what a server accepts and keeps. A zero field means the
// default.
type Limits struct {
	FrameData     int // bytes of data in a frame, sent or received; 16 MiB
	Connections   int // 64
	Subscriptions int // for each connection; 1024
	Handles       int // symbol handles for each connection; 4096
	SumItems      int // items of a sum command; 500, the most Beckhoff specifies
	Handlers      int // handlers running at once, abandoned ones and those whose answer waits for a slow client included; 32
	Memory        int // bytes in requests, answers, subscriptions and the converted values of method calls, of every connection together; 64 MiB
}

func (l Limits) withDefaults() (Limits, error) {
	for _, f := range []struct {
		name string
		v    *int
		def  int
	}{
		{"FrameData", &l.FrameData, 16 << 20}, {"Connections", &l.Connections, 64}, {"Subscriptions", &l.Subscriptions, 1024},
		{"Handles", &l.Handles, 4096}, {"SumItems", &l.SumItems, 500}, {"Handlers", &l.Handlers, 32}, {"Memory", &l.Memory, 64 << 20},
	} {
		if *f.v == 0 {
			*f.v = f.def
		}
		if *f.v < 0 || uint64(*f.v) > math.MaxUint32/2 {
			return l, fmt.Errorf("ads: limit %s is %d", f.name, *f.v)
		}
	}
	return l, nil
}

type route struct {
	netID ams.NetID
	ip    netip.Addr
}

type config struct {
	info           adscodec.DeviceInfo
	limits         Limits
	routes         map[route]bool
	anyClient      bool
	handlerTimeout time.Duration
	ioTimeout      time.Duration
	minCycle       time.Duration
	events         func(Event)
	compatible     Compatibility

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

// InsecureAllowAnyClient lets every client in that can reach the server.
func InsecureAllowAnyClient() Option {
	return func(c *config) { c.anyClient, c.ofHost = true, append(c.ofHost, "InsecureAllowAnyClient") }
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

// WithCompatibility accepts known deviations; see [Compatibility].
func WithCompatibility(m Compatibility) Option {
	return func(c *config) { c.compatible, c.ofDevice = c.compatible|m, append(c.ofDevice, "WithCompatibility") }
}

// WithMinCycle sets the shortest cycle of a notification; 10 ms by default. A
// client that asks for a shorter one gets this one.
func WithMinCycle(d time.Duration) Option {
	return func(c *config) { c.minCycle, c.ofDevice = d, append(c.ofDevice, "WithMinCycle") }
}

// WithEvents sets a function that gets the security-relevant events. It is
// called on a goroutine of its own, one event at a time and in order, through a
// queue of 1024. When it is slow, events are dropped and counted in
// [Stats].EventsDropped; it cannot delay or change an answer.
func WithEvents(fn func(Event)) Option {
	return func(c *config) { c.events, c.ofHost = fn, append(c.ofHost, "WithEvents") }
}

// EventKind is the kind of an [Event].
type EventKind int

// Event kinds.
const (
	// ConnectionAccepted: the address of the client has a route. Its NetID is
	// checked with every request.
	ConnectionAccepted EventKind = iota + 1
	// ConnectionRefused: closed at once, for Reason.
	ConnectionRefused
	// ConnectionClosed: an accepted connection ended, for Reason.
	ConnectionClosed
	// ChangeDone: a write, a ReadWrite to a changing index group or a
	// WriteControl was carried out, by the server or by a handler that
	// returned no error. It does not say that the client got the answer.
	ChangeDone
	// ChangeRefused: such a request was answered with Code. When a handler
	// failed or timed out, it may have changed something. A handler that
	// returns after its request ended gives one more event, with a Reason.
	ChangeRefused
)

// String returns the name of the kind.
func (k EventKind) String() string {
	names := [...]string{"?", "ConnectionAccepted", "ConnectionRefused", "ConnectionClosed", "ChangeDone", "ChangeRefused"}
	if k < 1 || int(k) >= len(names) {
		return fmt.Sprintf("EventKind(%d)", int(k))
	}
	return names[k]
}

// Event is a security-relevant fact. It never has the data of a request.
type Event struct {
	Kind   EventKind
	Time   time.Time
	ConnID uint64 // of one connection, not used again by this server
	Remote netip.AddrPort
	Reason string

	// Of a request.
	Source        ams.Addr // claimed by the client
	Target        ams.Addr // the device
	InvokeID      uint32
	Command       uint16
	Group, Offset uint32
	Code          adscodec.ReturnCode
}

// Request is what a [Handler] gets.
type Request struct {
	ConnID        uint64
	Remote        netip.AddrPort
	Source        ams.Addr // claimed by the client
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
