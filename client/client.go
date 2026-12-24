// SPDX-License-Identifier: MIT

package client

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/internal/events"
	"github.com/otfabric/go-ads/internal/transport"
)

// DefaultPort is the TCP port of an AMS router.
const DefaultPort = "48898"

const defaultAMSPort = 33000

// Client is one connection to an AMS router. Its methods may be called from
// any goroutine, notification handlers included, except [Client.Wait].
//
// A Client does not reconnect. When the connection ends, [Client.Disconnected]
// is closed, and requests, handles and subscriptions end with an error; dial
// again and set them up anew.
type Client struct {
	conn   transport.Conn
	cfg    config
	local  ams.Addr
	remote string

	out  chan *call    // to the writer
	dead chan struct{} // closed when the connection ended
	done chan struct{} // closed when every goroutine ended
	wg   sync.WaitGroup

	mu       sync.Mutex
	err      error // set when dead is closed
	running  int   // goroutines, handlers included
	nextID   uint32
	pending  map[uint32]*call
	subs     map[subKey]*Subscription
	subCount int // subs and those being added
	handles  int

	memory atomic.Int64
	log    *events.Queue[record]
	logMu  sync.Mutex
	limit  events.Limiter[string]
	stats  counters
}

// call is a request on its way.
type call struct {
	target    ams.Addr
	cmd       uint16
	id        uint32
	frame     []byte
	maxAnswer uint32
	started   atomic.Bool   // the writer may have sent some of it
	sub       *Subscription // for an AddNotification request
	result    chan result   // gets exactly one, unless the caller gave up
}

type result struct {
	data []byte // after the return code
	err  error
}

// Dial connects to the AMS router at address, a host with an optional port.
// ctx limits connecting only.
//
// It does not check that the router accepts the client: ADS has no handshake.
// Use [Device.State] for that.
func Dial(ctx context.Context, address string, opts ...Option) (*Client, error) {
	cfg := config{timeout: 5 * time.Second, ioTimeout: 10 * time.Second}
	for _, o := range opts {
		o(&cfg)
	}
	var err error
	if cfg.limits, err = cfg.limits.withDefaults(); err != nil {
		return nil, err
	}
	if cfg.timeout <= 0 || cfg.ioTimeout <= 0 {
		return nil, errors.New("ads: a timeout is not positive")
	}
	if _, _, err := net.SplitHostPort(address); err != nil {
		address = net.JoinHostPort(address, DefaultPort)
	}
	if cfg.dial == nil {
		cfg.dial = new(net.Dialer).DialContext
	}
	conn, err := cfg.dial(ctx, "tcp", address)
	if err != nil {
		return nil, fmt.Errorf("ads: connect: %w", err)
	}
	local := cfg.local
	if local == nil {
		if local = localFrom(conn.LocalAddr()); local == nil {
			_ = conn.Close()
			return nil, errors.New("ads: the local address is not IPv4: set WithLocalAddr")
		}
	}
	return start(transport.NewTCP(conn, uint32(cfg.limits.FrameData), cfg.ioTimeout), *local, address, cfg), nil
}

func localFrom(a net.Addr) *ams.Addr {
	tcp, ok := a.(*net.TCPAddr)
	if !ok || tcp.IP.To4() == nil {
		return nil
	}
	ip := tcp.IP.To4()
	return &ams.Addr{NetID: ams.NetID{ip[0], ip[1], ip[2], ip[3], 1, 1}, Port: defaultAMSPort}
}

func start(conn transport.Conn, local ams.Addr, remote string, cfg config) *Client {
	c := &Client{
		conn: conn, cfg: cfg, local: local, remote: remote,
		out: make(chan *call), dead: make(chan struct{}), done: make(chan struct{}),
		pending: map[uint32]*call{}, subs: map[subKey]*Subscription{},
	}
	c.running = 2
	if cfg.logger != nil {
		c.running++
		c.log = events.New(64, func(r record) { r.write(cfg.logger) }, c.goroutineEnded)
	}
	c.wg.Add(2)
	go c.read()
	go c.write()
	c.logEvent(slog.LevelInfo, "connected", "")
	return c
}

// LocalAddr returns the AMS address of the client.
func (c *Client) LocalAddr() ams.Addr { return c.local }

// Close ends the connection. Operations in progress fail with [ErrClosed], and
// subscriptions end. It does not wait for notification handlers or the
// logger, so that a handler may call it; [Client.Done] and [Client.Wait] do.
//
// Close is safe to call more than once and from multiple goroutines.
func (c *Client) Close() error {
	c.fail(ErrClosed)
	c.wg.Wait()
	return nil
}

// Disconnected returns a channel that is closed when the connection ended, by
// Close or otherwise.
func (c *Client) Disconnected() <-chan struct{} { return c.dead }

// Err returns why the connection ended: [ErrClosed] after Close, an error that
// matches [ErrConnectionLost] otherwise, and nil while it is open.
func (c *Client) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

// Done returns a channel that is closed when the connection ended and the last
// notification handler and logger call returned.
func (c *Client) Done() <-chan struct{} { return c.done }

// Wait waits for [Client.Done] or the end of ctx. A notification handler must
// not call it: it would wait for itself.
func (c *Client) Wait(ctx context.Context) error { return wait(ctx, c.done) }

func wait(ctx context.Context, done <-chan struct{}) error {
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return contextError(ctx)
	}
}

// fail ends the connection once, for the reason err.
func (c *Client) fail(err error) {
	c.mu.Lock()
	if c.err != nil {
		c.mu.Unlock()
		return
	}
	c.err = err
	calls, subs := c.pending, c.subs
	c.pending, c.subs = map[uint32]*call{}, map[subKey]*Subscription{}
	close(c.dead)
	c.mu.Unlock()

	_ = c.conn.Close()
	for _, call := range calls {
		c.memory.Add(-int64(call.maxAnswer))
		call.result <- result{err: call.failed(err)}
	}
	for _, s := range subs {
		s.end(err)
	}
	c.logEvent(slog.LevelInfo, "disconnected", err.Error())
	c.log.Stop()
}

// failed adds to err whether the device may have the request.
func (r *call) failed(err error) error {
	if r.started.Load() {
		return fmt.Errorf("%w: %w", ErrOutcomeUnknown, err)
	}
	return fmt.Errorf("%w: %w", ErrNotSent, err)
}

// startGoroutine counts a goroutine; it returns false after the connection
// ended. library is one that Close waits for.
func (c *Client) startGoroutine(library bool, fn func()) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return false
	}
	c.startLocked(library, fn)
	return true
}

func (c *Client) startLocked(library bool, fn func()) {
	c.running++
	if library {
		c.wg.Add(1)
	}
	go func() {
		if library {
			defer c.wg.Done()
		}
		defer c.goroutineEnded()
		fn()
	}()
}

func (c *Client) goroutineEnded() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running--; c.running == 0 && c.err != nil {
		close(c.done)
	}
}

// reserve takes n bytes of the memory limit.
func (c *Client) reserve(n int64) bool {
	if c.memory.Add(n) > int64(c.cfg.limits.Memory) {
		c.memory.Add(-n)
		return false
	}
	return true
}

// request sends one request and waits for its answer, whose data after the
// return code has at most maxAnswer bytes.
func (c *Client) request(ctx context.Context, target ams.Addr, cmd uint16, data []byte, maxAnswer uint32, sub *Subscription) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, c.cfg.timeout)
	defer cancel()
	notSent := func(err error) ([]byte, error) { return nil, fmt.Errorf("%w: %w", ErrNotSent, err) }
	if ctx.Err() != nil {
		return notSent(contextError(ctx))
	}
	limit := uint64(c.cfg.limits.FrameData)
	if uint64(len(data)) > limit || uint64(maxAnswer)+4 > limit {
		return notSent(fmt.Errorf("%w: %d bytes to send and %d to receive, a frame has %d", ErrLimit, len(data), maxAnswer, limit))
	}
	r := &call{target: target, cmd: cmd, maxAnswer: maxAnswer + 4, sub: sub, result: make(chan result, 1)}
	if !c.reserve(int64(r.maxAnswer)) {
		return notSent(fmt.Errorf("%w: memory", ErrLimit))
	}
	if err := c.register(r); err != nil {
		c.memory.Add(-int64(r.maxAnswer))
		return notSent(err)
	}
	h := ams.Header{Target: target, Source: c.local, Command: cmd, StateFlags: adscodec.FlagCommand, Length: uint32(len(data)), InvokeID: r.id}
	r.frame = append(h.Append(make([]byte, 0, ams.HeaderLen+len(data))), data...)

	select {
	case c.out <- r:
	case res := <-r.result: // the connection ended
		return res.data, res.err
	case <-ctx.Done():
		if c.forget(r) {
			return notSent(contextError(ctx))
		}
	}
	select {
	case res := <-r.result:
		return res.data, res.err
	case <-ctx.Done():
	}
	if c.forget(r) {
		return nil, r.failed(contextError(ctx))
	}
	res := <-r.result // it came at the same time
	return res.data, res.err
}

// register gives r an invoke ID. IDs count up, so that one is used again only
// after all others: a late answer cannot complete a newer request.
func (c *Client) register(r *call) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return c.err
	}
	if len(c.pending) >= c.cfg.limits.Requests {
		return fmt.Errorf("%w: %d requests are waiting", ErrLimit, len(c.pending))
	}
	for {
		c.nextID++
		if _, used := c.pending[c.nextID]; !used {
			break
		}
	}
	r.id = c.nextID
	c.pending[r.id] = r
	return nil
}

// forget removes r and reports whether it was still waiting.
func (c *Client) forget(r *call) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pending[r.id] != r {
		return false
	}
	delete(c.pending, r.id)
	c.memory.Add(-int64(r.maxAnswer))
	return true
}

func (c *Client) write() {
	defer c.wg.Done()
	defer c.goroutineEnded()
	for {
		select {
		case r := <-c.out:
			r.started.Store(true)
			n, err := c.conn.Write(r.frame)
			if err != nil {
				r.started.Store(n > 0)
				c.fail(fmt.Errorf("%w: %w", ErrConnectionLost, err))
				return
			}
			c.stats.requests.Add(1)
		case <-c.dead:
			return
		}
	}
}

func (c *Client) read() {
	defer c.wg.Done()
	defer c.goroutineEnded()
	for {
		h, err := c.conn.Next()
		if err == nil {
			err = c.frame(h)
		}
		if err != nil {
			if errors.Is(err, transport.ErrFraming) {
				c.count(&c.stats.malformed, "malformed", err)
			}
			c.fail(fmt.Errorf("%w: %w", ErrConnectionLost, err))
			return
		}
	}
}

// frame handles one frame. An error ends the connection.
func (c *Client) frame(h ams.Header) error {
	switch {
	case h.Target != c.local || h.StateFlags&adscodec.FlagCommand == 0:
		c.count(&c.stats.unmatched, "unmatched", errors.New("frame for another address"))
		return nil
	case h.StateFlags&adscodec.FlagResponse != 0:
		return c.answer(h)
	case h.Command != adscodec.CmdNotification:
		c.count(&c.stats.unmatched, "unmatched", errors.New("request sent to a client"))
		return nil
	}
	body, err := c.conn.Body()
	if err != nil {
		return err
	}
	c.stats.notifications.Add(1)
	samples, length, err := adscodec.ParseNotification(body, c.cfg.compatible&DotNetNotificationLength != 0)
	if err != nil {
		var wrong *adscodec.NotificationLengthError
		if errors.As(err, &wrong) && wrong.Short() {
			err = fmt.Errorf("%w: see WithCompatibility(DotNetNotificationLength)", err)
		}
		c.count(&c.stats.malformed, "malformed", err)
		return nil
	}
	if length == adscodec.LengthShort {
		c.stats.compatibility.Add(1)
	}
	for _, s := range samples {
		c.mu.Lock()
		sub := c.subs[subKey{h.Source, s.Handle}]
		c.mu.Unlock()
		if sub == nil {
			c.count(&c.stats.unmatched, "unmatched", errors.New("sample for an unknown notification handle"))
			continue
		}
		sub.push(s)
	}
	return nil
}

func (c *Client) answer(h ams.Header) error {
	c.mu.Lock()
	r := c.pending[h.InvokeID]
	c.mu.Unlock()
	if r == nil || r.cmd != h.Command || r.target != h.Source || !r.started.Load() {
		c.count(&c.stats.unmatched, "unmatched", errors.New("answer without a request"))
		return nil
	}
	var res result
	switch {
	case h.ErrorCode != 0: // the router or the device refused the frame itself
		res.err = adscodec.ReturnCode(h.ErrorCode)
	case h.Length > r.maxAnswer:
		res.err = r.invalid(fmt.Errorf("%d bytes, at most %d were asked for", h.Length, r.maxAnswer))
	default:
		body, err := c.conn.Body()
		if err != nil {
			return err
		}
		code, rest, err := adscodec.SplitResult(body)
		switch {
		case err != nil:
			res.err = r.invalid(err)
		case code != adscodec.CodeOK:
			res.err = code
		default:
			res.data = rest
		}
	}
	if !c.forget(r) {
		c.count(&c.stats.unmatched, "unmatched", errors.New("answer after its request ended"))
		return nil
	}
	if r.sub != nil && res.err == nil {
		res.err = c.subscribed(r, res.data)
	}
	if errors.Is(res.err, ErrInvalidAnswer) {
		c.count(&c.stats.malformed, "malformed", res.err)
	}
	c.stats.answers.Add(1)
	r.result <- res
	return nil
}

func (r *call) invalid(err error) error { return r.failed(fmt.Errorf("%w: %w", ErrInvalidAnswer, err)) }
