// SPDX-License-Identifier: MIT

package client

import (
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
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
	accepted atomic.Bool // the router gave a valid answer: it has a route to this client
	mute     sync.Once
	silent   chan struct{} // closed when nothing was answered yet and a request waited its whole timeout
	conn     transport.Conn
	cfg      config
	local    ams.Addr
	remote   string

	out  chan *call    // to the writer
	dead chan struct{} // closed when the connection ended
	done chan struct{} // closed when every goroutine ended
	wg   sync.WaitGroup

	programs sync.Map // of ams.Addr: *programState

	mu       sync.Mutex
	err      error // set when dead is closed
	running  int   // goroutines, handlers included
	nextID   uint32
	pending  map[uint32]*call
	subs     map[subKey]*Subscription
	subCount int           // subs and those being added
	changing int           // subscriptions being added at the device or removed from it
	quiet    chan struct{} // closed when changing gets 0; made by Shutdown
	ending   bool          // Shutdown began: no new subscriptions
	kept     error         // the first reason why a device may have kept a subscription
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
	reserved  int64         // of the memory limit
	started   atomic.Bool   // the writer has claimed it, and may have sent some of it
	sub       *Subscription // for an AddNotification request
	result    chan result   // gets exactly one, unless the caller gave up

	// Under the mutex of the client. The memory is free when the call is not
	// pending and neither goroutine uses its buffers.
	writing, reading, freed bool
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
	cfg := config{timeout: defaultTimeout, ioTimeout: 10 * time.Second}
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
		out: make(chan *call), dead: make(chan struct{}), done: make(chan struct{}), silent: make(chan struct{}),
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
// subscriptions end here. Nothing is sent to the device, and some devices keep
// the subscriptions of a closed connection: call [Subscription.Unsubscribe] first.
// It does not wait for notification handlers or the
// logger, so that a handler may call it; [Client.Done] and [Client.Wait] do.
//
// Close tells the device nothing about the subscriptions, and a device can keep
// them after the connection ended. [Client.Shutdown] removes them first.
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
	if len(c.subs)+c.changing > 0 {
		c.kept = cmp.Or(c.kept, fmt.Errorf("the connection ended before they were removed: %w", err))
	}
	calls, subs := c.pending, c.subs
	c.pending, c.subs = map[uint32]*call{}, map[subKey]*Subscription{}
	close(c.dead)
	for _, call := range calls {
		c.free(call)
	}
	c.mu.Unlock()

	_ = c.conn.Close()
	for _, call := range calls {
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

// startLocked counts a goroutine. The caller holds the mutex and has seen that
// the connection is open. library is one that Close waits for.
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

// payload is the data of a request: its size, and a function that appends it.
// It is encoded into the frame when the memory for that is reserved.
type payload struct {
	size   int
	append func([]byte) ([]byte, error)
}

func raw(data []byte) payload {
	return payload{len(data), func(b []byte) ([]byte, error) { return append(b, data...), nil }}
}

// request sends one request and waits for its answer, whose data after the
// return code has at most maxAnswer bytes.
func (c *Client) request(ctx context.Context, target ams.Addr, cmd uint16, data payload, maxAnswer uint32, sub *Subscription) ([]byte, error) {
	began := time.Now()
	ctx, cancel := context.WithTimeout(ctx, c.cfg.timeout)
	defer cancel()
	notSent := func(err error) ([]byte, error) { return nil, fmt.Errorf("%w: %w", ErrNotSent, err) }
	if ctx.Err() != nil {
		return notSent(contextError(ctx))
	}
	limit := uint64(c.cfg.limits.FrameData)
	if uint64(data.size) > limit || uint64(maxAnswer)+4 > limit {
		return notSent(fmt.Errorf("%w: %d bytes to send and %d to receive, a frame has %d", ErrLimit, data.size, maxAnswer, limit))
	}
	r := &call{target: target, cmd: cmd, maxAnswer: maxAnswer + 4, reserved: int64(maxAnswer) + 4 + ams.HeaderLen + int64(data.size), sub: sub, result: make(chan result, 1)}
	if !c.reserve(r.reserved) {
		return notSent(fmt.Errorf("%w: memory", ErrLimit))
	}
	frame, err := data.append(make([]byte, ams.HeaderLen, ams.HeaderLen+data.size))
	if err == nil {
		err = c.register(r)
	}
	if err != nil {
		c.memory.Add(-r.reserved)
		return notSent(err)
	}
	h := ams.Header{Target: target, Source: c.local, Command: cmd, StateFlags: adscodec.FlagCommand, Length: uint32(data.size), InvokeID: r.id}
	h.Append(frame[:0])
	r.frame = frame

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
		if !c.accepted.Load() && time.Since(began) >= c.cfg.timeout { // not a shorter limit of the caller
			c.mute.Do(func() { close(c.silent) })
		}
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

// claim gives r to the writer, unless its caller gave up. It and forget are
// atomic together: a request that ended with [ErrNotSent] is never sent, and
// one that may be sent ends with [ErrOutcomeUnknown].
func (c *Client) claim(r *call) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pending[r.id] != r {
		return false
	}
	r.writing = true
	r.started.Store(true)
	return true
}

func (c *Client) written(r *call) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r.writing = false
	c.free(r)
}

// free gives back the memory of r when nothing uses it. c.mu is held.
func (c *Client) free(r *call) {
	if c.pending[r.id] == r || r.writing || r.reading || r.freed {
		return
	}
	r.freed = true
	c.memory.Add(-r.reserved)
}

// forget removes r and reports whether it was still waiting.
func (c *Client) forget(r *call) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pending[r.id] != r {
		return false
	}
	delete(c.pending, r.id)
	c.free(r)
	return true
}

func (c *Client) write() {
	defer c.wg.Done()
	defer c.goroutineEnded()
	for {
		select {
		case r := <-c.out:
			if err := c.transmit(r); err != nil {
				c.fail(fmt.Errorf("%w: %w", ErrConnectionLost, err))
				return
			}
		case <-c.dead:
			return
		}
	}
}

// transmit sends r, unless its caller gave up before.
func (c *Client) transmit(r *call) error {
	if !c.claim(r) {
		return nil
	}
	defer c.written(r)
	n, err := c.conn.Write(r.frame)
	if err != nil {
		r.started.Store(n > 0)
		return err
	}
	c.stats.requests.Add(1)
	return nil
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
	c.stats.notifications.Add(1)
	if !c.reserve(int64(h.Length)) {
		c.loseFrame(h.Source)
		return nil
	}
	defer c.memory.Add(-int64(h.Length))
	body, err := c.conn.Body()
	if err != nil {
		return err
	}
	n, err := adscodec.ParseNotification(body, c.cfg.compatible&DotNetNotificationLength != 0)
	if err != nil {
		var wrong *adscodec.NotificationLengthError
		if errors.As(err, &wrong) && wrong.Short() {
			err = fmt.Errorf("%w: see WithCompatibility(DotNetNotificationLength)", err)
		}
		c.count(&c.stats.malformed, "malformed", err)
		return nil
	}
	if n.Length == adscodec.LengthShort {
		c.stats.compatibility.Add(1)
	}
	for s := range n.Samples() {
		if sub := c.subscription(h.Source, s.Handle); sub != nil {
			sub.push(s)
		}
	}
	return nil
}

func (c *Client) subscription(source ams.Addr, handle uint32) *Subscription {
	c.mu.Lock()
	sub := c.subs[subKey{source, handle}]
	c.mu.Unlock()
	if sub == nil {
		c.count(&c.stats.unmatched, "unmatched", errors.New("sample for an unknown notification handle"))
	}
	return sub
}

// loseFrame reads over a notification that the memory limit has no room for.
// It keeps nothing but counts each sample as lost for its subscription. What it
// cannot read is left to the next frame, which finds a broken connection too.
func (c *Client) loseFrame(source ams.Addr) {
	var b [12]byte
	le := binary.LittleEndian
	next := func(n int) bool { _, err := io.ReadFull(c.conn, b[:n]); return err == nil }
	if !next(8) {
		return
	}
	for stamps := le.Uint32(b[4:]); stamps > 0 && next(12); stamps-- {
		for count := le.Uint32(b[8:]); count > 0 && next(8); count-- {
			handle, size := le.Uint32(b[:]), int64(le.Uint32(b[4:]))
			if n, _ := io.CopyN(io.Discard, c.conn, size); n < size {
				return
			}
			if sub := c.subscription(source, handle); sub != nil {
				sub.lost1()
			}
		}
	}
}

func (c *Client) answer(h ams.Header) error {
	c.mu.Lock()
	r := c.pending[h.InvokeID]
	ours := r != nil && r.cmd == h.Command && r.target == h.Source && r.started.Load()
	if ours {
		r.reading = true
	}
	c.mu.Unlock()
	if !ours {
		c.count(&c.stats.unmatched, "unmatched", errors.New("answer without a request"))
		return nil
	}
	defer c.wasRead(r)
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
	} else {
		c.accepted.Store(true)
	}
	c.stats.answers.Add(1)
	c.wasRead(r) // before the caller goes on
	r.result <- res
	return nil
}

// wasRead ends the use of r by the reader. The device has the request, or it
// would not have answered, so the writer is done with it too.
func (c *Client) wasRead(r *call) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r.reading, r.writing = false, false
	c.free(r)
}

func (r *call) invalid(err error) error { return r.failed(fmt.Errorf("%w: %w", ErrInvalidAnswer, err)) }
