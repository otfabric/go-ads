// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/internal/transport"
)

// link is one connection. read answers its requests one after the other, and
// write sends.
type link struct {
	h      *host
	id     uint64
	remote netip.AddrPort
	t      transport.Conn
	ctx    context.Context // ends with the connection
	cancel context.CancelFunc
	once   sync.Once
	out    chan outFrame

	conns         map[*Server]*conn // h.mu guards it
	handles, subs atomic.Int32      // of all devices, for the limits

	// The numbers of the last symbol and notification handle. They go on when a
	// device leaves and another one comes, so what a client kept from the first
	// one is not a handle of the second.
	lastHandle, lastSub atomic.Uint32
}

// conn is what one device keeps for one connection. notify looks after its
// subscriptions.
type conn struct {
	*link
	s    *Server
	gone chan struct{} // closed when the device leaves its Router

	handleMu sync.Mutex
	handles  map[uint32]target

	changed chan struct{} // capacity 1: wakes notify
	subMu   sync.Mutex
	subs    map[uint32]*subscription
	batches map[ams.Addr]*batch // of samples to send, by client
	held    int64               // memory of the samples in them
}

// target is what a handle stands for: the bytes of a symbol, or a method.
type target struct {
	region
	method *callee // nil for bytes
}

type outFrame struct {
	b            []byte
	reserved     int64
	notification bool
	starts       *subscription // of which this is the answer
	slot         *slot         // of the handler that this is the answer for
}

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
}

func (c *link) freeSlot(f outFrame) {
	if f.slot != nil {
		f.slot.release()
	}
}

func (c *link) close(reason error) {
	c.once.Do(func() {
		c.cancel()
		_ = c.t.Close()
		c.h.mu.Lock()
		delete(c.h.links, c)
		c.h.mu.Unlock()
		c.h.event(Event{Kind: ConnectionClosed, ConnID: c.id, Remote: c.remote, Reason: reason.Error()})
	})
}

func (c *link) write() {
	for {
		select {
		case f := <-c.out:
			// Before the client can see the answer and send the next request, and
			// not before the frame has left the queue: a client that does not read
			// would otherwise make any number of handlers wait for room in it.
			c.freeSlot(f)
			_, err := c.t.Write(f.b)
			c.h.memory.Add(-f.reserved)
			if err != nil {
				c.close(fmt.Errorf("send: %w", err))
				continue // ctx has ended: release what is queued
			}
			if f.notification {
				c.h.stats.notifications.Add(1)
			}
			if f.starts != nil {
				f.starts.conn.start(f.starts)
			}
		case <-c.ctx.Done():
			c.drain()
			return
		}
	}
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
			return
		}
	}
}

// send queues a frame and waits for room.
func (c *link) send(f outFrame) {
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
func (c *link) answer(h ams.Header, code adscodec.ReturnCode, data []byte) {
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
		Length: uint32(n), ErrorCode: uint32(code), InvokeID: req.InvokeID}
	return h.Append(make([]byte, 0, ams.HeaderLen+n))
}

// data answers a Read or ReadWrite with size bytes, which add appends to the
// frame. They must fit what the client asked for, limit. The memory is reserved
// before it is allocated, and copied once.
func (c *link) data(h ams.Header, size int, limit uint32, add func(b []byte) []byte) {
	c.send(c.dataFrame(h, size, limit, add))
}

func (c *link) dataFrame(h ams.Header, size int, limit uint32, add func(b []byte) []byte) outFrame {
	if uint64(size) > uint64(limit) || size+8 > c.h.cfg.limits.FrameData {
		return answerFrame(h, adscodec.CodeInvalidSize, nil)
	}
	if !c.h.reserve(int64(size)) {
		return answerFrame(h, adscodec.CodeNoMemory, nil)
	}
	b := adscodec.AppendResult(answerHeader(h, 0, size+8), adscodec.CodeOK)
	b = binary.LittleEndian.AppendUint32(b, uint32(size))
	return outFrame{b: add(b), reserved: int64(size)}
}

func (c *link) counted(h ams.Header, data []byte, limit uint32) {
	c.data(h, len(data), limit, appendTo(data))
}

func appendTo(data []byte) func([]byte) []byte {
	return func(b []byte) []byte { return append(b, data...) }
}

func (c *link) read() {
	for {
		h, err := c.t.Next()
		if err == nil {
			err = c.request(h)
		}
		if err != nil {
			if errors.Is(err, transport.ErrFraming) {
				c.h.stats.malformed.Add(1)
			}
			c.close(err)
			return
		}
	}
}

// request handles one frame. An error ends the connection.
func (c *link) request(h ams.Header) error {
	if !c.h.allowed(h.Source.NetID, c.remote.Addr()) {
		return fmt.Errorf("no route for AMS NetID %s", h.Source.NetID)
	}
	if h.StateFlags&adscodec.FlagResponse != 0 || h.StateFlags&adscodec.FlagCommand == 0 {
		c.h.stats.malformed.Add(1)
		return nil
	}
	c.h.stats.requests.Add(1)
	d, code := c.device(h.Target)
	if d == nil {
		c.refuseFrame(h, code)
		return nil
	}
	reserved := int64(h.Length)
	if !c.h.reserve(reserved) {
		c.answer(h, adscodec.CodeNoMemory, nil)
		return nil
	}
	body, err := c.t.Body()
	if err != nil {
		c.h.memory.Add(-reserved)
		return err
	}
	if d.command(h, body) { // a handler has the body now
		return nil
	}
	c.h.memory.Add(-reserved)
	return nil
}

// device returns what the device at addr keeps for this connection, or why there
// is none. The two codes are those that Beckhoff documents for a router: the
// machine was not found, or the port on it was not.
func (c *link) device(addr ams.Addr) (*conn, adscodec.ReturnCode) {
	c.h.mu.Lock()
	defer c.h.mu.Unlock()
	s := c.h.devices[addr]
	if s == nil {
		for a := range c.h.devices {
			if a.NetID == addr.NetID {
				return nil, adscodec.CodeTargetPortNotFound
			}
		}
		return nil, adscodec.CodeTargetMachineNotFound
	}
	d := c.conns[s]
	if d == nil {
		d = newConn(c, s)
		c.conns[s] = d
		c.h.goLocked(true, d.notify)
	}
	return d, adscodec.CodeOK
}

func newConn(l *link, s *Server) *conn {
	return &conn{link: l, s: s, gone: make(chan struct{}), changed: make(chan struct{}, 1), handles: map[uint32]target{}, subs: map[uint32]*subscription{}, batches: map[ams.Addr]*batch{}}
}

// take counts one more of n, unless there are limit already.
func take(n *atomic.Int32, limit int) bool {
	if int(n.Add(1)) > limit {
		n.Add(-1)
		return false
	}
	return true
}

// command carries out one request. It returns true when a handler took over
// the body, and with it the memory reserved for it.
func (c *conn) command(h ams.Header, body []byte) bool {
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
			return c.readWriteRequest(h, r)
		}
	case adscodec.CmdWriteControl:
		var r adscodec.WriteControlRequest
		if r, err = adscodec.ParseWriteControlRequest(body); err == nil {
			c.s.deviceMu.Lock()
			handler := c.s.control
			c.s.deviceMu.Unlock()
			return c.handle(h, handler, adscodec.CodeServiceNotSupported, true, Request{ADSState: r.ADSState, DeviceState: r.DeviceState, Data: r.Data})
		}
	case adscodec.CmdAddNotification:
		var r adscodec.AddNotificationRequest
		if r, err = adscodec.ParseAddNotificationRequest(body, c.s.cfg.compatible&DotNetAddNotification != 0); err == nil {
			if len(body) < adscodec.AddNotificationLen {
				c.h.stats.compatibility.Add(1)
			}
			c.subscribe(h, r)
		}
	case adscodec.CmdDeleteNotification:
		var handle uint32
		if handle, err = adscodec.ParseHandle(body); err == nil {
			c.answer(h, c.unsubscribe(handle, h.Source), nil)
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
// code and, for CodeOK, size bytes that add appends.
type outcome struct {
	code adscodec.ReturnCode
	size int
	add  func(b []byte) []byte
}

func failed(code adscodec.ReturnCode) outcome { return outcome{code: code} }

func bytesOutcome(data []byte) outcome {
	return outcome{size: len(data), add: func(b []byte) []byte { return append(b, data...) }}
}

func (c *conn) regionOutcome(r region) outcome {
	return outcome{size: int(r.size), add: func(b []byte) []byte { return c.s.table.appendTo(b, r) }}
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
	return c.handle(h, c.s.group(r.Group).read, c.noHandler(r.Group), false, Request{Group: r.Group, Offset: r.Offset, ReadLength: c.readLength(r.Length)})
}

// readLength is what a handler may return for a request of n bytes.
func (c *conn) readLength(n uint32) int { return int(min(n, uint32(c.h.cfg.limits.FrameData))) }

// readOwn reads from an index group of the server. It returns false for any
// other.
func (c *conn) readOwn(r adscodec.ReadRequest) (outcome, bool) {
	t := &c.s.table
	switch r.Group {
	case SymbolGroup:
		reg, code := t.at(r.Offset, r.Length)
		if code != adscodec.CodeOK {
			return failed(code), true
		}
		return c.regionOutcome(reg), true
	case adscodec.GroupValueByHandle:
		reg, ok := c.byHandle(r.Offset)
		if !ok {
			return failed(adscodec.CodeSymbolNotFound), true
		}
		reg.size = min(reg.size, r.Length)
		return c.regionOutcome(reg), true
	case adscodec.GroupSymbolVersion:
		return bytesOutcome([]byte{t.currentVersion()}), true
	case adscodec.GroupUploadInfo:
		return bytesOutcome(t.uploadInfo().Append(nil)[:8]), true
	case adscodec.GroupUploadInfo2:
		// Clients ask for 24 bytes or for the 64 that newer devices have.
		b := t.uploadInfo().Append(nil)
		if r.Length >= adscodec.UploadInfoLen {
			b = append(b, make([]byte, adscodec.UploadInfoLen-len(b))...)
		}
		return bytesOutcome(b), true
	case adscodec.GroupSymbolUpload:
		return bytesOutcome(t.uploadBytes()), true
	case adscodec.GroupTypeUpload:
		return bytesOutcome(t.typeBytes()), true
	}
	return outcome{}, false
}

// byHandle returns the bytes that a handle stands for. That of a method has none.
func (c *conn) byHandle(handle uint32) (region, bool) {
	c.handleMu.Lock()
	defer c.handleMu.Unlock()
	r, ok := c.handles[handle]
	return r.region, ok && r.method == nil
}

func (c *conn) writeRequest(h ams.Header, r adscodec.WriteRequest) bool {
	if code, ok := c.writeOwn(h, r); ok {
		c.answer(h, code, nil)
		return false
	}
	return c.handle(h, c.s.group(r.Group).change, c.noHandler(r.Group), true, Request{Group: r.Group, Offset: r.Offset, Data: r.Data})
}

// writeOwn writes to an index group of the server, and reports it as an event
// if it can change a symbol. It returns false for any other group.
func (c *conn) writeOwn(h ams.Header, r adscodec.WriteRequest) (adscodec.ReturnCode, bool) {
	code := adscodec.CodeSymbolNotFound
	switch r.Group {
	case SymbolGroup:
		code = c.s.table.write(r.Offset, r.Data)
	case adscodec.GroupValueByHandle:
		if reg, ok := c.byHandle(r.Offset); ok {
			code = adscodec.CodeInvalidSize
			if uint64(len(r.Data)) <= uint64(reg.size) {
				code = c.s.table.write(reg.offset, r.Data)
			}
		}
	case adscodec.GroupReleaseHandle:
		handle, err := adscodec.ParseHandle(r.Data)
		c.handleMu.Lock()
		defer c.handleMu.Unlock()
		if _, ok := c.handles[handle]; err == nil && ok {
			delete(c.handles, handle)
			c.link.handles.Add(-1)
			code = adscodec.CodeOK
		}
		return code, true
	default:
		return 0, false
	}
	c.changeEvent(h, r.Group, r.Offset, code, "")
	return code, true
}

func (c *conn) changeEvent(h ams.Header, group, offset uint32, code adscodec.ReturnCode, reason string) {
	kind := ChangeDone
	if code != adscodec.CodeOK {
		kind = ChangeRefused
	}
	c.h.event(Event{Kind: kind, ConnID: c.id, Remote: c.remote, Source: h.Source, Target: h.Target, InvokeID: h.InvokeID, Command: h.Command, Group: group, Offset: offset, Code: code, Reason: reason})
}

func (c *conn) readWriteRequest(h ams.Header, r adscodec.ReadWriteRequest) bool {
	switch r.Group {
	case adscodec.GroupSumRead, adscodec.GroupSumWrite, adscodec.GroupSumReadWrite, adscodec.GroupSumReadEx, adscodec.GroupSumReadEx2:
		return c.sumRequest(h, r)
	case adscodec.GroupValueByHandle:
		c.handleMu.Lock()
		to := c.handles[r.Offset].method
		c.handleMu.Unlock()
		if to != nil {
			return c.call(h, r, to)
		}
	}
	if o, ok := c.readWriteOwn(r); ok {
		c.reply(h, o, r.ReadLength)
		return false
	}
	return c.handle(h, c.s.group(r.Group).change, c.noHandler(r.Group), true, Request{Group: r.Group, Offset: r.Offset, ReadLength: c.readLength(r.ReadLength), Data: r.Data})
}

// readWriteOwn carries out a ReadWrite to an index group of the server. None of
// them changes a symbol. It returns false for any other group.
func (c *conn) readWriteOwn(r adscodec.ReadWriteRequest) (outcome, bool) {
	switch r.Group {
	case adscodec.GroupTypeByName:
		e, ok := c.s.table.typeByName(decodeName(r.Data))
		if !ok {
			return failed(adscodec.CodeSymbolNotFound), true
		}
		b, _ := e.Append(nil) // AddTypes has checked it
		return bytesOutcome(b), true
	case adscodec.GroupHandleByName, adscodec.GroupValueByName, adscodec.GroupInfoByName, adscodec.GroupInfoByNameEx:
	default:
		return outcome{}, false
	}
	name := decodeName(r.Data)
	var method *callee
	e, ok := c.s.table.find(name)
	if !ok && r.Group == adscodec.GroupHandleByName {
		if to, found := c.s.table.callee(name); found {
			method, ok = to, true
		}
	}
	if !ok {
		return failed(adscodec.CodeSymbolNotFound), true
	}
	switch r.Group {
	case adscodec.GroupValueByName:
		return c.regionOutcome(region{e.Offset, min(e.Size, r.ReadLength)}), true
	case adscodec.GroupInfoByName:
		b := binary.LittleEndian.AppendUint32(nil, e.Group)
		b = binary.LittleEndian.AppendUint32(b, e.Offset)
		return bytesOutcome(binary.LittleEndian.AppendUint32(b, e.Size)), true
	case adscodec.GroupInfoByNameEx:
		b, _ := e.Append(nil) // AddSymbol has checked it
		return bytesOutcome(b), true
	}
	if r.ReadLength < 4 {
		return failed(adscodec.CodeInvalidSize), true
	}
	c.handleMu.Lock()
	defer c.handleMu.Unlock()
	if c.handles == nil || !take(&c.link.handles, c.h.cfg.limits.Handles) { // nil: the device left the router
		return failed(adscodec.CodeNoMoreHandles), true
	}
	handle := unused(&c.lastHandle, c.handles)
	c.handles[handle] = target{region{e.Offset, e.Size}, method}
	return bytesOutcome(adscodec.AppendHandle(nil, handle)), true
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

func decodeName(b []byte) string {
	b, _, _ = bytes.Cut(b, []byte{0})
	if len(b) > 0xFFFF {
		return "" // no symbol has a longer name
	}
	r := make([]rune, len(b)) // Latin-1
	for i, v := range b {
		r[i] = rune(v)
	}
	return string(r)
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
	r.ConnID, r.Remote, r.Source, r.Command = c.id, c.remote, h.Source, h.Command
	return c.run(h, r.ReadLength, int64(h.Length), event, func(ctx context.Context) (adscodec.ReturnCode, []byte) {
		out, err := fn(ctx, r)
		if h.Command != adscodec.CmdRead && h.Command != adscodec.CmdReadWrite {
			out = nil // the client gets a return code only
		}
		return result(out, err, r.ReadLength)
	})
}

// run calls fn, which calls the application, in one of the handler slots, and
// answers with its result of at most limit bytes. held is the memory the
// request has reserved, its body included. run returns true when fn took it
// over. event gets the return code of the request, and a reason when fn
// returned after the request had ended.
func (c *conn) run(h ams.Header, limit int, held int64, event func(adscodec.ReturnCode, string), fn func(context.Context) (adscodec.ReturnCode, []byte)) bool {
	s := c.h
	select {
	case s.handlers <- struct{}{}:
	default:
		s.stats.busy.Add(1)
		event(adscodec.CodeBusy, "")
		c.answer(h, adscodec.CodeBusy, nil)
		return false
	}
	ctx, cancel := context.WithCancel(c.ctx)
	place := &slot{free: func() { <-s.handlers }}
	place.holders.Store(2)
	var answered atomic.Bool
	// finish answers once, and reports whether it did. It cancels the handler
	// first: a client that does not read can hold up the answer.
	finish := func(code adscodec.ReturnCode, data []byte) bool {
		if !answered.CompareAndSwap(false, true) {
			return false
		}
		cancel()
		if c.ctx.Err() != nil {
			place.release() // no answer
			return false
		}
		event(code, "")
		var f outFrame
		if code == adscodec.CodeOK && (h.Command == adscodec.CmdRead || h.Command == adscodec.CmdReadWrite) {
			f = c.dataFrame(h, len(data), uint32(limit), appendTo(data))
		} else {
			f = answerFrame(h, code, nil)
		}
		f.slot = place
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
	s.goLocked(true, func() { // the time limit of the wait
		timer := time.NewTimer(c.s.cfg.handlerTimeout)
		defer timer.Stop()
		select {
		case <-timer.C:
			finish(adscodec.CodeDeviceTimeout, nil)
		case <-ctx.Done():
		}
	})
	s.goLocked(false, func() {
		code, data := adscodec.CodeDeviceError, []byte(nil)
		defer func() {
			_ = recover()   // code is still CodeDeviceError
			place.release() // before the client can see the answer
			if !finish(code, data) {
				s.stats.late.Add(1)
				event(code, lateReason)
			}
			s.memory.Add(-held)
		}()
		code, data = fn(ctx)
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
