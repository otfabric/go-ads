// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/internal/events"
	"github.com/otfabric/go-ads/internal/transport"
	"github.com/otfabric/go-ads/secure"
)

// link is one connection. read answers its requests one after the other, and
// write sends.
type link struct {
	h      *host
	id     uint64
	remote netip.AddrPort
	router *ams.NetID // the only source of requests, with TLS or a PeerConn; nil without
	peer   bool       // it is a PeerConn
	// How the server knows who is at the other end, and with Secure ADS who that is.
	identity Identity
	secure   secure.Connection
	t        transport.Conn
	frame    int             // bytes of data in a frame at most
	ctx      context.Context // ends with the connection
	cancel   context.CancelFunc
	once     sync.Once
	out      chan outFrame
	queue    queue

	conns         map[owner]*conn // h.mu guards it; nil when the connection has ended
	handles, subs atomic.Int32    // of all clients and devices, for the limits
	files         atomic.Int32    // open files and listings of its clients at devices on other machines
	held          atomic.Int64    // memory of the samples in all batches
	methods       int64           // memory of the handles of methods, for its share; h.shareMu guards it
	subscribed    int64           // and that of the subscriptions
	ended         int             // subscriptions that its clients had at devices on other machines; h.mu guards it
	local         *local          // of a program on this machine, or to its router; nil without
	// For Shutdown: the reader has a request, handlers of this connection hold a slot,
	// and frames wait to be sent.
	reading          atomic.Bool
	inflight, unsent atomic.Int32
	uses             uses // what its clients with a route have at programs; h.mu guards it

	first *time.Timer // of the first frame, until it came; only read uses it

	deciding atomic.Int32 // authorizers for its requests that have not returned

	refusalMu sync.Mutex
	refusals  events.Window // of the events of its refused requests
	owed      uint64        // such events that were left out and not told of: see owe

	// The numbers of the last symbol and notification handle. They go on when a
	// device leaves and another one comes, so what a client kept from the first
	// one is not a handle of the second.
	lastHandle, lastSub, lastFile atomic.Uint32
}

// owner is whose handles, subscriptions, files and requests they are: a client, by
// its complete AMS address on one connection, and a device.
type owner struct {
	s      *Server
	client ams.Addr
}

// conn is what one device keeps for one client. notify looks after its
// subscriptions.
type conn struct {
	*link
	owner
	gone   chan struct{}   // closed when the device leaves its Router
	ctx    context.Context // ends with the client, at the latest with the connection
	cancel context.CancelFunc
	ended  atomic.Bool // the client has: what is queued for it is not for the next one with its address

	busy int       // requests that run; h.mu guards it
	last time.Time // when the last one came, too

	handleMu sync.Mutex
	handles  map[uint32]target

	changed chan struct{} // capacity 1: wakes notify
	subMu   sync.Mutex
	subs    map[uint32]*subscription
	batch   *batch // of samples to send; nil without

	fateMu   sync.Mutex
	fates    map[uint32]fate // of the answers that a [Fault] is for, by the ID of the request
	fateless bool            // the client has ended
}

// target is what a handle stands for: the bytes of a symbol, or a method.
type target struct {
	region
	method   *callee   // nil for bytes
	stream   *stream   // of a VARIANT, instead of the region
	supplied *supplied // by the application, instead of the region
	reserved int64     // of the memory limit, for the name of a method
	gone     bool      // the program that has it was replaced
}

type outFrame struct {
	b            []byte
	reserved     int64
	control      uint16 // the kind, when it is no AMS command
	notification bool
	of           ender           // for whom it is, or nil: dropped when that has ended
	starts       []*subscription // of which this is the answer
	slot         *slot           // of the handler that this is the answer for
	counted      bool            // in unsent of its connection
	cut          bool            // only half of it is sent, and then the connection ends
}

// ender is a client or a program, which can end before its connection.
type ender interface{ hasEnded() bool }

func (c *conn) hasEnded() bool { return c.ended.Load() }

// slot is one of the places for handlers. The handler and the answer to its
// request each hold it: it is free when the handler has ended and the answer
// has left the queue, or will not be sent.
type slot struct {
	holders atomic.Int32
	free    func()
}

func (s *slot) release() {
	if s.holders.Add(-1) == 0 {
		s.free()
	}
}

// drop releases what a frame holds that is not sent.
func (c *link) drop(f outFrame) {
	c.h.memory.Add(-f.reserved)
	c.freeSlot(f)
	c.sent(f)
}

// sent notes that a frame has left the connection, or will not.
func (c *link) sent(f outFrame) {
	if f.counted {
		c.unsent.Add(-1)
	}
}

func (c *link) freeSlot(f outFrame) {
	if f.slot != nil {
		f.slot.release()
	}
}

func (c *link) close(reason error) {
	c.once.Do(func() {
		// Deferred: the connection has ended, and that is told also when the server fails
		// while it ends what the connection had, and closes for it, or when what is below
		// the connection does not return from its Close.
		defer func() {
			cause := causeOf(reason)
			var known caused
			_ = errors.As(reason, &known) // without one, no request ended the connection
			e := c.eventOf(ConnectionClosed, known.source, reason.Error())
			e.Cause, e.Suppressed = cause, c.leftOut()
			c.h.event(e)
			c.h.log(slogInfo, "connection closed", slog.Uint64("conn", c.id), slog.String("remote", c.remote.String()), slog.String("cause", cause.String()))
		}()
		defer func() {
			for _, d := range c.h.forget(c) {
				d.releaseFiles()
			}
		}()
		if c.local != nil {
			c.local.reason = reason
		}
		stops := c.local != nil && c.local.port == nil && errors.Is(reason, ErrClosed)
		if c.gives() || stops { // write does it, and read ends when the answer is there, or after the note
			c.local.hangUp, c.local.stops = time.AfterFunc(transport.GiveBack, c.h.guarded(c, c.hangUp)), stops
			c.cancel()
		} else {
			c.cancel()
			c.hangUp()
		}
	})
}

// controlHandler returns the handler for a control command with a state.
func (s *Server) controlHandler(state adscodec.State) Handler {
	s.deviceMu.Lock()
	defer s.deviceMu.Unlock()
	if state == adscodec.StateShutdown && s.shutDown != nil {
		return s.shutDown
	}
	return s.control
}

// forget takes a connection out of what the host has. The caller releases the files of
// what it returns.
func (h *host) forget(c *link) []*conn {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.links, c)
	return h.endLinkLocked(c)
}

func (c *link) write() {
	// What is queued is given back however this ends: a panic of the server while it
	// sends ends this connection alone, as one while it reads does. Each step is deferred
	// by itself, as what is below the connection can end the goroutine in one of them.
	returned := false
	defer c.sayStopped()
	defer c.giveBack()
	defer c.drain()
	defer func() {
		if c.h.gone("connection", recover(), returned) {
			c.lose(errPanic)
		}
	}()
	for {
		select {
		case f := <-c.out:
			c.transmit(f)
		case <-c.queue.wake:
			for f, ok := c.queue.next(); ok; f, ok = c.queue.next() {
				c.transmit(f)
			}
		case <-c.ctx.Done():
			returned = true
			return
		}
	}
}

// wire writes a frame that has left the queue, and gives its memory and its place in
// unsent back, however the writing ends.
func (c *link) wire(f outFrame) error {
	defer c.sent(f)
	defer c.h.memory.Add(-f.reserved)
	// Before the client can see the answer and send the next request, and
	// not before the frame has left the queue: a client that does not read
	// would otherwise make any number of handlers wait for room in it.
	c.freeSlot(f)
	c.h.at("write")
	if f.control != 0 {
		return c.local.t.WriteControl(f.control, f.b)
	}
	if f.cut {
		if t, ok := c.t.(interface{ WriteCut(frame []byte) error }); ok {
			_ = t.WriteCut(c.fit(f.b)) // the connection ends anyway
		}
		return errFault
	}
	_, err := c.t.Write(c.fit(f.b))
	return err
}

func (c *link) transmit(f outFrame) {
	if f.of != nil && f.of.hasEnded() {
		c.drop(f)
		return
	}
	if err := c.wire(f); err != nil {
		c.lose(fmt.Errorf("send: %w", err)) // ctx has ended: write releases what is queued
		return
	}
	if f.notification {
		c.h.stats.notifications.Add(1)
	}
	if f.starts != nil {
		f.starts[0].conn.start(f.starts)
	}
}

// fit returns the frame, or an error for an answer that is too long for this connection:
// that of a device behind a Router, which does not know of its limit.
func (c *link) fit(b []byte) []byte {
	if len(b) <= ams.HeaderLen+c.frame {
		return b
	}
	h, err := ams.ParseHeader(b)
	if err != nil || h.StateFlags&adscodec.FlagResponse == 0 {
		return b // the transport refuses it
	}
	h.Source, h.Target = h.Target, h.Source
	return answerFrame(h, adscodec.CodeInvalidSize, nil).b
}

// drain releases the queued frames of a connection that ended. Whoever queues
// a frame calls it when the connection has ended by then: write may have
// drained the queue before.
func (c *link) drain() {
	for {
		select {
		case f := <-c.out:
			c.drop(f)
		default:
			for f, ok := c.queue.next(); ok; f, ok = c.queue.next() {
				c.drop(f)
			}
			return
		}
	}
}

// send queues a frame and waits for room.
func (c *link) send(f outFrame) {
	f.counted = true
	c.unsent.Add(1)
	select {
	case c.out <- f:
		if c.ctx.Err() != nil {
			c.drain()
		}
	case <-c.ctx.Done():
		c.drop(f)
	}
}

// answer sends the answer to a request: a return code, and data after it for
// CodeOK.
func (c *conn) answer(h ams.Header, code adscodec.ReturnCode, data []byte) {
	c.send(answerFrame(h, code, data))
}

func answerFrame(h ams.Header, code adscodec.ReturnCode, data []byte) outFrame {
	if code != adscodec.CodeOK {
		data = make([]byte, fixedFields(h.Command))
	}
	b := adscodec.AppendResult(answerHeader(h, 0, 4+len(data)), code)
	return outFrame{b: append(b, data...)}
}

// fixedFields returns the length of the fields behind the return code that an
// answer always has. An error answer has them too, as zeros: AdsLib and the
// .NET client drop a shorter one and run into their timeout (observed).
func fixedFields(command uint16) int {
	switch command {
	case adscodec.CmdRead, adscodec.CmdReadWrite, adscodec.CmdAddNotification, adscodec.CmdReadState:
		return 4
	case adscodec.CmdReadDeviceInfo:
		return 20
	default:
		return 0
	}
}

// refuseFrame answers with an error in the AMS header and no data.
func (c *link) refuseFrame(h ams.Header, code adscodec.ReturnCode) {
	c.send(outFrame{b: answerHeader(h, code, 0)})
}

// answerHeader returns the header of an answer with room for n bytes of data.
func answerHeader(req ams.Header, code adscodec.ReturnCode, n int) []byte {
	h := ams.Header{Target: req.Source, Source: req.Target, Command: req.Command, StateFlags: adscodec.FlagCommand | adscodec.FlagResponse,
		Length: count32(n), ErrorCode: uint32(code), InvokeID: req.InvokeID}
	return h.Append(make([]byte, 0, ams.HeaderLen+n))
}

// data answers a Read or ReadWrite with size bytes, which add appends to the
// frame. They must fit what the client asked for, limit. The memory is reserved
// before it is allocated, and copied once.
//
// add returns the bytes as they were, and a code, for a value that cannot be read now.
func (c *conn) data(h ams.Header, size int, limit uint32, add adder) {
	c.send(c.dataFrame(h, size, limit, add))
}

// adder appends the data of an answer, unless there is a code in its place.
type adder func(b []byte) ([]byte, adscodec.ReturnCode)

func (c *conn) dataFrame(h ams.Header, size int, limit uint32, add adder) outFrame {
	if int64(size) > int64(limit) || int64(size)+8 > int64(c.frame) {
		return answerFrame(h, adscodec.CodeInvalidSize, nil)
	}
	held, ok := c.h.held(int64(size))
	if !ok {
		return answerFrame(h, adscodec.CodeNoMemory, nil)
	}
	defer held.free()
	b := adscodec.AppendResult(answerHeader(h, 0, size+8), adscodec.CodeOK)
	b = binary.LittleEndian.AppendUint32(b, count32(size))
	b, code := add(b)
	if code != adscodec.CodeOK {
		return answerFrame(h, code, nil)
	}
	return outFrame{b: b, reserved: held.pass()}
}

func (c *conn) counted(h ams.Header, data []byte, limit uint32) {
	c.data(h, len(data), limit, appendTo(data))
}

func appendTo(data []byte) adder {
	return func(b []byte) ([]byte, adscodec.ReturnCode) { return append(b, data...), adscodec.CodeOK }
}

func (c *link) read() {
	if c.local != nil && c.local.over != nil {
		defer close(c.local.over)
	}
	// What a client sends must not end the process, whatever the application changed
	// meanwhile: a panic ends this connection alone.
	returned := false
	defer func() {
		if c.h.gone("connection", recover(), returned) {
			c.lose(errPanic)
		}
	}()
	if wait := c.h.cfg.firstFrame; wait > 0 && c.local == nil && !c.peer {
		first := time.AfterFunc(wait, c.h.guarded(c, func() {
			c.h.stats.firstFrame.Add(1)
			c.lose(errFirstFrame)
		}))
		defer first.Stop()
		c.first = first
	}
	for {
		h, err := c.t.Next()
		if c.first != nil { // too late, and the connection is being closed for it
			c.first.Stop()
			c.first = nil
		}
		if err == nil {
			c.reading.Store(true)
			err = c.request(h)
			c.reading.Store(false)
		}
		if err != nil {
			if errors.Is(err, transport.ErrFraming) {
				c.h.stats.malformed.Add(1)
			}
			returned = true // what fails below is counted there: see host.shut
			c.lose(err)
			return
		}
	}
}

// request handles one frame. An error ends the connection.
func (c *link) request(h ams.Header) error {
	select {
	case <-c.ctx.Done(): // it waits for the router to take its port back
		return nil
	default:
	}
	if c.local != nil {
		return c.localFrame(h)
	}
	if c.router != nil && h.Source.NetID != *c.router {
		return caused{CauseForeignSource, fmt.Errorf("AMS NetID %s on the connection of %s", h.Source.NetID, *c.router), h.Source}
	}
	if !c.peer && !c.h.allowed(h.Source.NetID, c.remote.Addr()) {
		return caused{CauseNoRoute, fmt.Errorf("no route for AMS NetID %s", h.Source.NetID), h.Source}
	}
	if h.StateFlags&adscodec.FlagResponse != 0 || h.StateFlags&adscodec.FlagCommand == 0 {
		c.h.stats.malformed.Add(1)
		return nil
	}
	return c.route(h, nil)
}

// route gives a request to the device or the program that it is for. from is the
// program that sent it, or nil.
func (c *link) route(h ams.Header, from *program) error {
	c.h.stats.requests.Add(1)
	if c.h.stopping.Load() { // Shutdown waits for what was begun, and begins nothing
		c.refuseFrame(h, adscodec.CodeTargetPortNotFound)
		return nil
	}
	if p := c.h.program(h.Target); p != nil {
		return c.forward(h, from, p)
	}
	if f := c.h.forwardingTo(h.Target.NetID); f != nil {
		return c.forwardOut(f, h, from)
	}
	d, code := c.device(h.Target, h.Source)
	if d == nil {
		c.refuseFrame(h, code)
		return nil
	}
	defer d.carriedOut()
	held, ok := c.h.held(int64(h.Length))
	if !ok {
		if h.Command != adscodec.CmdNotification { // it has no answer
			d.answer(h, adscodec.CodeNoMemory, nil)
		}
		return nil
	}
	defer held.free()
	body, err := c.t.Body()
	if err != nil {
		return err
	}
	var verdicts []adscodec.ReturnCode // of the items of a sum
	if c.h.cfg.authorizer != nil {     // without one, nothing is made for the question
		qs := d.questions(h, body)
		// Each item of a sum to a device has its code in the answer; sumRequest refuses
		// the form that has no codes.
		r := c.rule(qs, func(int, adscodec.ReturnCode) bool { return true })
		if r.code != adscodec.CodeOK {
			d.refused(h, qs, r)
			return nil
		}
		verdicts = r.items
	}
	verdicts, over, err := d.disturb(h, body, verdicts)
	if over || err != nil {
		return err
	}
	c.h.at("command")
	if d.command(h, body, verdicts) { // a handler has the body now, and gives its memory back
		held.pass()
	}
	return nil
}

// refused answers a request that rule refused: as the device answers one that it cannot
// read, or with the code of the decision.
func (c *conn) refused(h ams.Header, qs questions, r ruling) {
	if qs.malformed {
		c.h.stats.malformed.Add(1)
	}
	if qs.change {
		c.changeEvent(h, qs.group, qs.offset, r.code, "")
	}
	if h.Command != adscodec.CmdNotification || !r.asked { // a notification that was asked about has no answer
		c.answer(h, r.code, nil)
	}
}

// device returns what the device at addr keeps for a client of this connection, or
// why there is none. The caller calls carriedOut when the request is carried out or
// a handler has it. The two codes are those that Beckhoff documents for a router: the
// machine was not found, or the port on it was not.
func (c *link) device(addr, client ams.Addr) (*conn, adscodec.ReturnCode) {
	c.h.mu.Lock()
	defer c.h.mu.Unlock()
	c.h.at("request")
	s := c.h.devices[addr]
	if s == nil {
		if c.h.ports != nil && addr.NetID == c.h.ports.id { // the machine of the router, also without a device
			return nil, adscodec.CodeTargetPortNotFound
		}
		for a := range c.h.devices {
			if a.NetID == addr.NetID {
				return nil, adscodec.CodeTargetPortNotFound
			}
		}
		return nil, adscodec.CodeTargetMachineNotFound
	}
	d := c.conns[owner{s, client}]
	if d == nil {
		if c.conns == nil || !c.h.roomLocked(c) { // nil: the connection has ended
			if c.conns != nil {
				c.h.limitReached(CauseClientLimit, c)
			}
			return nil, adscodec.CodeNoMemory
		}
		d = newConn(c, s, client)
		c.conns[d.owner] = d
		c.h.clients++
		c.h.goLocked(true, sees{c}, d.notify)
	}
	d.busy++
	d.last = time.Now()
	return d, adscodec.CodeOK
}

func newConn(l *link, s *Server, client ams.Addr) *conn {
	c := &conn{link: l, owner: owner{s, client}, gone: make(chan struct{}), changed: make(chan struct{}, 1), handles: map[uint32]target{}, subs: map[uint32]*subscription{}}
	c.ctx, c.cancel = context.WithCancel(l.ctx)
	return c
}

// carriedOut ends what device began, or run for a handler.
func (c *conn) carriedOut() {
	c.h.mu.Lock()
	defer c.h.mu.Unlock()
	c.busy--
	c.settledLocked()
}

// settledLocked ends the context of a client whose device has left the router, when no
// request needs it any more. Otherwise it would stay as long as the connection.
func (c *conn) settledLocked() {
	if c.busy == 0 && c.left() {
		c.cancel()
	}
}

// take counts one more of n, unless there are limit already.
func take(n *atomic.Int32, limit int) bool {
	if int(n.Add(1)) > limit {
		n.Add(-1)
		return false
	}
	return true
}

// takeSome is take for n at once: all of them or none.
func takeSome(of *atomic.Int32, n, limit int) bool {
	if n > 0 && int(of.Add(some32(n))) > limit {
		of.Add(-some32(n))
		return false
	}
	return true
}

// some32 is a count for a counter of 32 bits: no count of a server is beyond it.
func some32(n int) int32 { return int32(min(max(n, 0), math.MaxInt32)) }

// command carries out one request. It returns true when a handler took over
// the body, and with it the memory reserved for it.
func (c *conn) command(h ams.Header, body []byte, verdicts []adscodec.ReturnCode) bool {
	var err error
	switch h.Command {
	case adscodec.CmdReadDeviceInfo, adscodec.CmdReadState:
		if len(body) > 0 {
			err = fmt.Errorf("%w: %d bytes of data, want none", adscodec.ErrMalformed, len(body))
			break
		}
		if h.Command == adscodec.CmdReadState {
			c.answer(h, adscodec.CodeOK, c.s.State().Append(nil))
			break
		}
		data, _ := c.s.cfg.info.Append(nil) // New has checked it
		c.answer(h, adscodec.CodeOK, data)
	case adscodec.CmdRead:
		var r adscodec.ReadRequest
		if r, err = adscodec.ParseReadRequest(body); err == nil {
			return c.readRequest(h, r)
		}
	case adscodec.CmdWrite:
		var r adscodec.WriteRequest
		if r, err = adscodec.ParseWriteRequest(body); err == nil {
			return c.writeRequest(h, r)
		}
	case adscodec.CmdReadWrite:
		var r adscodec.ReadWriteRequest
		if r, err = adscodec.ParseReadWriteRequest(body); err == nil {
			return c.readWriteRequest(h, r, verdicts)
		}
	case adscodec.CmdWriteControl:
		var r adscodec.WriteControlRequest
		if r, err = adscodec.ParseWriteControlRequest(body); err == nil {
			return c.handle(h, c.s.controlHandler(r.ADSState), adscodec.CodeServiceNotSupported, true, c.controlOf(h, r))
		}
	case adscodec.CmdAddNotification:
		var r adscodec.AddNotificationRequest
		if r, err = adscodec.ParseAddNotificationRequest(body, c.s.cfg.compatible&DotNetAddNotification != 0); err == nil {
			if len(body) < adscodec.AddNotificationLen {
				c.h.stats.compatibility.Add(1)
			}
			c.subscribe(h, r)
		}
	case adscodec.CmdNotification:
		if receive := c.s.log.handler(); receive != nil {
			return c.logLine(h, receive, body)
		}
		c.answer(h, adscodec.CodeServiceNotSupported, nil)
	case adscodec.CmdDeleteNotification:
		var handle uint32
		if handle, err = adscodec.ParseHandle(body); err == nil {
			c.answer(h, c.unsubscribe(handle), nil)
		}
	default:
		c.answer(h, adscodec.CodeServiceNotSupported, nil)
	}
	if err != nil {
		c.h.stats.malformed.Add(1)
		c.answer(h, adscodec.CodeInvalidSize, nil)
	}
	return false
}

// outcome is what a request to an index group of the server gives: a return
// code and, for CodeOK, size bytes that add appends. A value that cannot be read now has its
// code in add, which looks at the same moment as it takes the bytes.
type outcome struct {
	code adscodec.ReturnCode
	size int
	add  adder
}

func failed(code adscodec.ReturnCode) outcome { return outcome{code: code} }

func bytesOutcome(data []byte) outcome {
	return outcome{size: len(data), add: appendTo(data)}
}

// entryOutcome is an entry of the symbol or type table with size bytes. It is made when
// there is room for it in the answer and in the memory of the server.
func entryOutcome(size uint64, appendTo func(b []byte) ([]byte, error)) outcome {
	return outcome{size: int(min(size, math.MaxInt32)), add: func(b []byte) ([]byte, adscodec.ReturnCode) {
		b, _ = appendTo(b) // whoever has the size has seen that it can be written
		return b, adscodec.CodeOK
	}}
}

func (c *conn) regionOutcome(r region) outcome {
	return outcome{size: int(r.size), add: func(b []byte) ([]byte, adscodec.ReturnCode) { return c.s.table.readTo(b, r) }}
}

// reply answers a Read or ReadWrite with an outcome.
func (c *conn) reply(h ams.Header, o outcome, limit uint32) {
	if o.code != adscodec.CodeOK {
		c.answer(h, o.code, nil)
		return
	}
	c.data(h, o.size, limit, o.add)
}

func (c *conn) readRequest(h ams.Header, r adscodec.ReadRequest) bool {
	if o, ok := c.readOwn(r); ok {
		c.reply(h, o, r.Length)
		return false
	}
	fn, none := c.external(h.Command, r.Group, r.Offset, nil)
	return c.handle(h, fn, none, false, c.requestOf(h, r.Group, r.Offset, r.Length, nil))
}

// readLength is what a handler may return for a request of n bytes.
func (c *conn) readLength(n uint32) int { return int(min(int64(n), int64(c.frame))) }

// readOwn reads from an index group of the server. It returns false for any
// other.
func (c *conn) readOwn(r adscodec.ReadRequest) (outcome, bool) {
	t := &c.s.table
	if reg, code, ok := t.at(r.Group, r.Offset, r.Length); ok {
		if code != adscodec.CodeOK {
			return failed(code), true
		}
		return c.regionOutcome(reg), true
	}
	if n, ok := t.areaSize(r.Group); ok {
		if r.Offset != 0 {
			return failed(adscodec.CodeInvalidIndexOffset), true
		}
		return bytesOutcome(binary.LittleEndian.AppendUint32(nil, n)), true
	}
	switch r.Group {
	case adscodec.GroupValueByHandle:
		if v := c.streamByHandle(r.Offset); v != nil {
			return t.readStream(v, r.Length), true
		}
		if c.application(r.Group, r.Offset, nil) != nil {
			return outcome{}, false
		}
		reg, ok := c.byHandle(r.Offset)
		if !ok {
			return failed(c.noHandle(r.Offset)), true
		}
		reg.size = min(reg.size, r.Length)
		return c.regionOutcome(reg), true
	case adscodec.GroupSymbolVersion:
		return bytesOutcome([]byte{t.currentVersion()}), true
	case adscodec.GroupDeviceState:
		if r.Offset != 0 && r.Offset != 2 {
			return failed(adscodec.CodeInvalidIndexOffset), true
		}
		return bytesOutcome(c.s.State().Append(nil)[r.Offset:]), true
	case adscodec.GroupUploadInfo:
		return bytesOutcome(t.uploadInfo().Append(nil)[:8]), true
	case adscodec.GroupUploadInfo2:
		// Clients ask for 24 bytes or for the 64 that newer devices have.
		b := t.uploadInfo().Append(nil)
		if r.Length < adscodec.UploadInfoLen {
			b = b[:24]
		}
		return bytesOutcome(b), true
	case adscodec.GroupSymbolUpload:
		return bytesOutcome(t.uploadBytes()), true
	case adscodec.GroupTypeUpload:
		return bytesOutcome(t.typeBytes()), true
	}
	return outcome{}, false
}

// byHandle returns the bytes that a handle stands for. That of a method has none, and
// neither has that of the value of a VARIANT, or of a symbol of the application.
func (c *conn) byHandle(handle uint32) (region, bool) {
	c.handleMu.Lock()
	defer c.handleMu.Unlock()
	r, ok := c.handles[handle]
	return r.region, ok && !r.gone && r.method == nil && r.stream == nil && r.supplied == nil
}

// noHandle is the code for a handle that byHandle does not have: it is not known, or its
// symbol is not there any more since the program was replaced.
func (c *conn) noHandle(handle uint32) adscodec.ReturnCode {
	c.handleMu.Lock()
	defer c.handleMu.Unlock()
	if c.handles[handle].gone {
		return adscodec.CodeSymbolVersionInvalid
	}
	return adscodec.CodeSymbolNotFound
}

// external returns the handler for a request, and the code to answer without one. b has the
// name for a request by name.
func (c *conn) external(command uint16, group, offset uint32, b []byte) (Handler, adscodec.ReturnCode) {
	reads := command == adscodec.CmdRead
	if v := c.application(group, offset, b); v != nil {
		if reads || group == adscodec.GroupValueByName {
			return v.read, adscodec.CodeInvalidAccess
		}
		return v.change, adscodec.CodeInvalidAccess
	}
	g := c.s.group(group)
	if reads {
		return g.read, c.noHandler(group)
	}
	return g.change, c.noHandler(group)
}

// application returns the symbol of the application that a request is for, or nil.
func (c *conn) application(group, offset uint32, b []byte) *supplied {
	switch group {
	case adscodec.GroupValueByHandle:
		c.handleMu.Lock()
		defer c.handleMu.Unlock()
		return c.handles[offset].supplied
	case adscodec.GroupValueByName:
		return c.s.table.applicationNamed(b)
	}
	return nil
}

func (c *conn) streamByHandle(handle uint32) *stream {
	c.handleMu.Lock()
	defer c.handleMu.Unlock()
	return c.handles[handle].stream
}

func (c *conn) writeRequest(h ams.Header, r adscodec.WriteRequest) bool {
	if ask := c.asking(r.Group, r.Offset); ask != nil {
		return c.handle(h, ask, 0, true, c.requestOf(h, r.Group, r.Offset, 0, r.Data))
	}
	if code, ok := c.writeOwn(h, r); ok {
		c.answer(h, code, nil)
		return false
	}
	fn, none := c.external(h.Command, r.Group, r.Offset, nil)
	return c.handle(h, fn, none, true, c.requestOf(h, r.Group, r.Offset, 0, r.Data))
}

// writeOwn writes to an index group of the server, and reports it as an event
// if it can change a symbol. It returns false for any other group.
func (c *conn) writeOwn(h ams.Header, r adscodec.WriteRequest) (adscodec.ReturnCode, bool) {
	code := adscodec.CodeSymbolNotFound
	if c.application(r.Group, r.Offset, nil) != nil {
		return 0, false
	}
	switch r.Group {
	case adscodec.GroupReleaseHandle:
		handle, err := adscodec.ParseHandle(r.Data)
		c.handleMu.Lock()
		defer c.handleMu.Unlock()
		if to, ok := c.handles[handle]; err == nil && ok {
			delete(c.handles, handle)
			c.h.memory.Add(-to.reserved)
			c.releasesMethod(to.reserved)
			c.link.handles.Add(-1)
			code = adscodec.CodeOK
		}
		return code, true
	case adscodec.GroupValueByHandle:
		if v := c.streamByHandle(r.Offset); v != nil {
			code = c.s.table.writeStream(v, r.Data, nil)
			c.changeEvent(h, r.Group, r.Offset, code, "")
			return code, true
		}
	}
	reg, code, ok := c.written(r.Group, r.Offset, r.Data)
	if !ok {
		return 0, false
	}
	if code == adscodec.CodeOK {
		code = c.s.table.write(reg, r.Data, nil)
	}
	c.changeEvent(h, r.Group, r.Offset, code, "")
	return code, true
}

// written returns the bytes of the memory that a Write is for, at an address or by a handle.
// It returns false for any other index group.
func (c *conn) written(group, offset uint32, data []byte) (region, adscodec.ReturnCode, bool) {
	if group != adscodec.GroupValueByHandle {
		return c.s.table.at(group, offset, count32(len(data)))
	}
	reg, ok := c.byHandle(offset)
	switch {
	case !ok:
		return region{}, c.noHandle(offset), true
	case uint64(len(data)) > uint64(reg.size):
		return region{}, adscodec.CodeInvalidSize, true
	}
	return reg, adscodec.CodeOK, true
}

func (c *conn) changeEvent(h ams.Header, group, offset uint32, code adscodec.ReturnCode, reason string) {
	kind := ChangeDone
	if code != adscodec.CodeOK {
		kind = ChangeRefused
	}
	c.h.event(c.requestEvent(kind, h, group, offset, code, reason))
}

// requestOf is what a handler gets about a request of this client, or about an item of a
// sum: h has the command of the item then. Every [Request] is made here, and a test reads
// the source for that: so whatever way a request comes, the handler knows who asks. length
// is what the client asked for; no handler has to make more than a frame can have.
func (c *conn) requestOf(h ams.Header, group, offset, length uint32, data []byte) Request {
	return Request{ConnID: c.id, Remote: c.remote, Source: h.Source, Identity: c.identity, Command: h.Command, Group: group, Offset: offset, ReadLength: c.readLength(length), Data: data}
}

// controlOf is requestOf for a control command.
func (c *conn) controlOf(h ams.Header, r adscodec.WriteControlRequest) Request {
	q := c.requestOf(h, 0, 0, 0, r.Data)
	q.ADSState, q.DeviceState = r.ADSState, r.DeviceState
	return q
}

// eventOf is an event about the connection, or about source on it. Every event of a
// connection that is answered is made here, or by requestEvent, which adds the request.
func (c *link) eventOf(kind EventKind, source ams.Addr, reason string) Event {
	return Event{Kind: kind, ConnID: c.id, Remote: c.remote, Identity: c.identity, Source: source, Reason: reason}
}

func (c *link) requestEvent(kind EventKind, h ams.Header, group, offset uint32, code adscodec.ReturnCode, reason string) Event {
	e := c.eventOf(kind, h.Source, reason)
	e.Target, e.InvokeID, e.Command, e.Group, e.Offset, e.Code = h.Target, h.InvokeID, h.Command, group, offset, code
	return e
}

func (c *conn) readWriteRequest(h ams.Header, r adscodec.ReadWriteRequest, verdicts []adscodec.ReturnCode) bool {
	switch r.Group {
	case adscodec.GroupSumRead, adscodec.GroupSumWrite, adscodec.GroupSumReadWrite, adscodec.GroupSumReadEx, adscodec.GroupSumReadEx2:
		return c.sumRequest(h, r, verdicts)
	case adscodec.GroupSumAddNotification:
		c.subscribeSum(h, r, verdicts)
		return false
	case adscodec.GroupSumDeleteNotification:
		c.unsubscribeSum(h, r, verdicts)
		return false
	case adscodec.GroupValueByHandle:
		if to := c.methodOf(r.Offset); to != nil {
			return c.call(h, r, to)
		}
		if code := c.noHandle(r.Offset); code == adscodec.CodeSymbolVersionInvalid {
			c.changeEvent(h, r.Group, r.Offset, code, "")
			c.answer(h, code, nil)
			return false
		}
	}
	if f := c.s.filesOf(r.Group); f != nil {
		return c.fileRequest(h, f, r)
	}
	if o, ok := c.readWriteOwn(r); ok {
		c.reply(h, o, r.ReadLength)
		return false
	}
	fn, none := c.external(h.Command, r.Group, r.Offset, r.Data)
	return c.handle(h, fn, none, r.Group != adscodec.GroupValueByName && !c.s.group(r.Group).onlyLooks(r.Offset, r.Data), c.requestOf(h, r.Group, r.Offset, r.ReadLength, r.Data))
}

// readWriteOwn carries out a ReadWrite to an index group of the server. None of
// them changes a symbol. It returns false for any other group.
func (c *conn) readWriteOwn(r adscodec.ReadWriteRequest) (outcome, bool) {
	switch r.Group {
	case adscodec.GroupTypeByName, adscodec.GroupHandleByName, adscodec.GroupValueByName, adscodec.GroupInfoByName, adscodec.GroupInfoByNameEx:
	default:
		return outcome{}, false
	}
	c.s.swapping.RLock()
	defer c.s.swapping.RUnlock()
	page := c.s.table.page
	if r.Group == adscodec.GroupTypeByName {
		name, ok := c.s.table.typeNameOf(r.Data)
		if !ok {
			return failed(adscodec.CodeSymbolNotFound), true
		}
		e, ok := c.s.table.typeByName(name)
		if !ok {
			return failed(adscodec.CodeSymbolNotFound), true
		}
		size, err := page.DataTypeLen(e)
		if err != nil { // AddTypes has checked it
			return failed(adscodec.CodeDeviceError), true
		}
		return entryOutcome(size, func(b []byte) ([]byte, error) { return page.AppendDataType(b, e) }), true
	}
	name, ok := c.s.table.nameOf(r.Data, r.Group == adscodec.GroupHandleByName)
	if !ok {
		return failed(adscodec.CodeSymbolNotFound), true
	}
	var method *callee
	e, ok := c.s.table.findNamed(name)
	value, isValue := c.s.table.stream(name.lower)
	if isValue && r.Group == adscodec.GroupValueByName {
		return c.s.table.readStream(value, r.ReadLength), true
	}
	if isValue && r.Group == adscodec.GroupHandleByName {
		all := c.s.table.readStream(value, math.MaxUint32)
		e.Type, e.Size, ok = adscodec.VariantType, count32(all.size), true
	}
	external := c.s.table.application(name.lower)
	if external != nil {
		if r.Group == adscodec.GroupValueByName {
			return outcome{}, false
		}
		e, ok = external.entry, true
	}
	if !ok && r.Group == adscodec.GroupHandleByName {
		if to, found := c.s.table.callee(name.name); found {
			method, ok = to, true
		}
	}
	if !ok {
		return failed(adscodec.CodeSymbolNotFound), true
	}
	switch r.Group {
	case adscodec.GroupValueByName:
		reg := e.region()
		reg.size = min(reg.size, r.ReadLength)
		return c.regionOutcome(reg), true
	case adscodec.GroupInfoByName:
		b := binary.LittleEndian.AppendUint32(nil, e.Group)
		b = binary.LittleEndian.AppendUint32(b, e.Offset)
		return bytesOutcome(binary.LittleEndian.AppendUint32(b, e.Size)), true
	case adscodec.GroupInfoByNameEx:
		size, err := page.SymbolLen(e.Symbol)
		if err != nil { // AddSymbol has checked it; a part has what its whole has
			return failed(adscodec.CodeDeviceError), true
		}
		return entryOutcome(size, func(b []byte) ([]byte, error) { return page.AppendSymbol(b, e.Symbol) }), true
	}
	// With room for more than the handle, the answer has the size and the type too.
	info := adscodec.AppendHandle(nil, 0)
	if r.ReadLength > 4 {
		var err error
		if info, err = page.AppendHandleInfo(nil, adscodec.HandleInfo{Size: e.Size, Type: e.Type}); err != nil {
			return failed(adscodec.CodeDeviceError), true // AddSymbol and AddTypes have checked it
		}
	}
	if uint64(r.ReadLength) < uint64(len(info)) {
		return failed(adscodec.CodeInvalidSize), true
	}
	held := lease{h: c.h}
	defer held.free()
	if method != nil && !held.more(method.memory()) {
		return failed(adscodec.CodeNoMemory), true
	}
	c.handleMu.Lock()
	defer c.handleMu.Unlock()
	c.h.at("handles")
	if c.handles == nil { // the device left the router
		return failed(adscodec.CodeNoMoreHandles), true
	}
	if !c.keepsMethod(held.n) {
		c.h.limitReached(CauseMemoryLimit, c.link)
		return failed(adscodec.CodeNoMemory), true
	}
	if !take(&c.link.handles, c.h.cfg.limits.Handles) {
		c.releasesMethod(held.n)
		c.h.limitReached(CauseHandleLimit, c.link)
		return failed(adscodec.CodeNoMoreHandles), true
	}
	handle := unused(&c.lastHandle, c.handles)
	c.handles[handle] = target{region: e.region(), method: method, stream: value, supplied: external, reserved: held.pass()}
	binary.LittleEndian.PutUint32(info, handle)
	return bytesOutcome(info), true
}

// unused returns the next number that is not 0 and not in use. A number comes
// back only after all others were given out.
func unused[T any](last *atomic.Uint32, used map[uint32]T) uint32 {
	for {
		n := last.Add(1)
		if _, taken := used[n]; !taken && n != 0 {
			return n
		}
	}
}

// noHandler is the code for an index group without the handler a request
// needs.
func (c *conn) noHandler(id uint32) adscodec.ReturnCode {
	g := c.s.group(id)
	switch {
	case g.read != nil || g.change != nil:
		return adscodec.CodeInvalidAccess
	case id >= 0xF080 && id <= 0xF086: // sum commands, as items or not implemented
		return adscodec.CodeServiceNotSupported
	}
	return adscodec.CodeInvalidIndexGroup
}

// handle runs a handler for a request, or answers with none when there is no
// handler. It returns true when the handler took over the body.
func (c *conn) handle(h ams.Header, fn Handler, none adscodec.ReturnCode, change bool, r Request) bool {
	held := int64(h.Length)
	return c.handleHolding(h, &held, fn, none, change, r)
}

// handleHolding is handle for a handler that reserves memory of its own. It adds
// that to held, which is given back after the answer is made.
func (c *conn) handleHolding(h ams.Header, held *int64, fn Handler, none adscodec.ReturnCode, change bool, r Request) bool {
	event := func(code adscodec.ReturnCode, reason string) {
		if change {
			c.changeEvent(h, r.Group, r.Offset, code, reason)
		}
	}
	if fn == nil {
		event(none, "")
		c.answer(h, none, nil)
		return false
	}
	return c.run(h, r.ReadLength, held, event, func(ctx context.Context) (adscodec.ReturnCode, []byte) {
		out, err := fn(ctx, r)
		if h.Command != adscodec.CmdRead && h.Command != adscodec.CmdReadWrite {
			out = nil // the client gets a return code only
		}
		return result(out, err, r.ReadLength)
	})
}

// run calls fn, which calls the application, in one of the handler slots, and
// answers with its result of at most limit bytes. held is the memory the
// request has reserved when fn returns, its body included. run returns true when fn took it
// over. event gets the return code of the request, and a reason when fn
// returned after the request had ended.
func (c *conn) run(h ams.Header, limit int, held *int64, event func(adscodec.ReturnCode, string), fn func(context.Context) (adscodec.ReturnCode, []byte)) bool {
	s := c.h
	select {
	case s.handlers <- struct{}{}:
	default:
		s.stats.busy.Add(1)
		s.limitReached(CauseHandlerLimit, c.link)
		event(adscodec.CodeBusy, "")
		if h.Command != adscodec.CmdNotification { // it has no answer
			c.answer(h, adscodec.CodeBusy, nil)
		}
		return false
	}
	ctx, cancel := context.WithCancel(c.ctx)
	place := &slot{free: func() {
		<-s.handlers
		c.inflight.Add(-1)
	}}
	place.holders.Store(2)
	var answered atomic.Bool
	// finish answers once, and reports whether it did. It cancels the handler
	// first: a client that does not read can hold up the answer. It calls made
	// when nothing needs data any more, and before the client can see the answer.
	finish := func(code adscodec.ReturnCode, data []byte, made func()) bool {
		if !answered.CompareAndSwap(false, true) {
			return false
		}
		cancel()
		if c.ctx.Err() != nil {
			place.release() // no answer
			return false
		}
		event(code, "")
		if h.Command == adscodec.CmdNotification { // it has no answer
			place.release()
			made()
			return true
		}
		var f outFrame
		if code == adscodec.CodeOK && (h.Command == adscodec.CmdRead || h.Command == adscodec.CmdReadWrite) {
			f = c.dataFrame(h, len(data), uint32(limit), appendTo(data))
		} else {
			f = answerFrame(h, code, nil)
		}
		f.slot = place
		made()
		c.send(f)
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		cancel()
		<-s.handlers
		return false
	}
	c.inflight.Add(1) // under the lock: Shutdown sees the request, or it has not begun
	c.busy++
	s.goLocked(true, c.link, func() { // the time limit of the wait
		timer := time.NewTimer(c.s.cfg.handlerTimeout)
		defer timer.Stop()
		select {
		case <-timer.C:
			finish(adscodec.CodeDeviceTimeout, nil, func() {}) // fn still has its memory
		case <-ctx.Done():
		}
	})
	s.goLocked(false, sees{c.link}, func() {
		defer c.carriedOut()
		returned := false
		code, data := adscodec.CodeDeviceError, []byte(nil)
		give := func() {
			s.memory.Add(-*held)
			*held = 0
		}
		defer func() {
			s.gone("handler", recover(), returned) // code is still CodeDeviceError then
			place.release()                        // before the client can see the answer
			if !finish(code, data, give) {
				s.stats.late.Add(1)
				event(code, lateReason)
			}
			give() // when there was no answer
		}()
		code, data = fn(ctx)
		returned = true
	})
	return true
}

const lateReason = "the request had ended"

func result(data []byte, err error, limit int) (adscodec.ReturnCode, []byte) {
	var code adscodec.ReturnCode
	switch {
	case errors.As(err, &code) && code != adscodec.CodeOK:
		return code, nil
	case err != nil, len(data) > limit:
		return adscodec.CodeDeviceError, nil
	}
	return adscodec.CodeOK, data
}
