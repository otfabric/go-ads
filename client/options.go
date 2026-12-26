// SPDX-License-Identifier: MIT

package client

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"net"
	"time"

	"github.com/otfabric/go-ads/ams"
)

// Limits bounds what a client accepts and keeps. A zero field means the
// default.
type Limits struct {
	FrameData     int // bytes of data in a frame, sent or received; 16 MiB
	Requests      int // requests waiting for an answer; 256
	Subscriptions int // subscriptions of the client; 1024
	Handles       int // open symbol handles; 4096
	Symbols       int // entries of a symbol table; 1,000,000
	Types         int // entries of a type table; 1,000,000
	TypeDepth     int // of types in types; 64, see [adscodec.TypeLimits]
	TypeValues    int // parts of one structured value; 1,000,000
	SumItems      int // items of a sum command; 500, the most Beckhoff specifies
	Memory        int // bytes in requests, their answers, notification frames and queues together; 64 MiB
}

func (l Limits) withDefaults() (Limits, error) {
	for _, f := range []struct {
		name string
		v    *int
		def  int
	}{
		{"FrameData", &l.FrameData, 16 << 20}, {"Requests", &l.Requests, 256}, {"Subscriptions", &l.Subscriptions, 1024},
		{"Handles", &l.Handles, 4096}, {"Symbols", &l.Symbols, 1_000_000}, {"Types", &l.Types, 1_000_000}, {"TypeDepth", &l.TypeDepth, 64}, {"TypeValues", &l.TypeValues, 1_000_000},
		{"SumItems", &l.SumItems, 500}, {"Memory", &l.Memory, 64 << 20},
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

// Compatibility names a known deviation from the published protocol that a
// client accepts. All are off by default.
type Compatibility int

const (
	// DotNetNotificationLength accepts notifications whose stream length is
	// exactly 4 too small. The ADS server of Beckhoff's .NET packages
	// (Beckhoff.TwinCAT.Ads.Server, seen with 8.0.123) sends them.
	DotNetNotificationLength Compatibility = 1 << iota
)

const defaultTimeout = 5 * time.Second

type config struct {
	local      *ams.Addr
	timeout    time.Duration
	ioTimeout  time.Duration
	limits     Limits
	compatible Compatibility
	logger     *slog.Logger
	dial       func(ctx context.Context, network, address string) (net.Conn, error)
}

// Option configures [Dial].
type Option func(*config)

// WithLocalAddr sets the AMS address of the client, which the device needs a
// route to. The default is the local IPv4 address with ".1.1" and port 33000.
func WithLocalAddr(a ams.Addr) Option { return func(c *config) { c.local = &a } }

// WithRequestTimeout sets the limit of a request whose context has no earlier
// deadline; 5 s by default.
func WithRequestTimeout(d time.Duration) Option { return func(c *config) { c.timeout = d } }

// WithFrameTimeout sets how long one frame may take to arrive once it began,
// and to leave; 10 s by default. The connection is closed after that.
func WithFrameTimeout(d time.Duration) Option { return func(c *config) { c.ioTimeout = d } }

// WithLimits changes the limits of the client.
func WithLimits(l Limits) Option { return func(c *config) { c.limits = l } }

// WithCompatibility accepts known deviations; see [Compatibility].
func WithCompatibility(m Compatibility) Option { return func(c *config) { c.compatible |= m } }

// WithLogger sets a logger. It is called on a goroutine of its own, through a
// queue that drops records when the logger is slow, and gets one record of a
// kind each second at most. It never gets values of symbols. The default logs
// nothing.
func WithLogger(l *slog.Logger) Option { return func(c *config) { c.logger = l } }

// WithDialer sets the function that opens the TCP connection. [Dial] calls it
// once, with its own context.
func WithDialer(dial func(ctx context.Context, network, address string) (net.Conn, error)) Option {
	return func(c *config) { c.dial = dial }
}
