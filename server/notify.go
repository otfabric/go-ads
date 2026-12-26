// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"maps"
	"slices"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
)

// subscription is a device notification of one client.
type subscription struct {
	conn     *conn
	handle   uint32
	client   ams.Addr
	reg      region
	version  bool // of the symbol table, in place of the bytes of reg
	cyclic   bool
	cycle    time.Duration
	delay    time.Duration // how long a sample can wait for others
	started  bool          // the client was sent the handle
	told     bool          // and that it ended
	due      time.Time
	last     []byte // the value sampled last; nil before the first
	reserved int64
}

// batch has the samples for one client that go into the next frame.
type batch struct {
	samples []held
	size    int       // of the frame
	due     time.Time // when the first one has waited long enough
}

// held is a sample that was not sent yet.
type held struct {
	sub      *subscription
	time     time.Time
	value    []byte
	before   []byte // the value before it
	reserved int64
}

// batchSize is where a batch is full. A larger sample goes alone, and at once.
// Clients have limits of their own for a frame and for the samples that wait in
// it, which the server does not know. This is 136 samples of two bytes.
const batchSize = 4096

// batchMemory is what the batches of a connection may hold together. A client
// chooses the delay, up to minutes, and as many addresses as it likes.
const batchMemory = 1 << 20

// heldOverhead covers a sample that waits, and its headers in the frame.
const heldOverhead = 128

// subscriptionOverhead covers a subscription and the headers in front of its
// last value.
const subscriptionOverhead = 192

// firstSample is the longest pause between the answer to a subscription, once
// it is written, and the first sample. AdsLib drops a sample that arrives
// before it has stored the handle of the answer (observed).
// The protocol has no message that says when a client is ready, so this makes
// the loss unlikely and cannot rule it out.
const firstSample = 20 * time.Millisecond

func (c *conn) subscribe(h ams.Header, r adscodec.AddNotificationRequest) {
	var reg region
	code := adscodec.CodeOK
	switch r.Group {
	case SymbolGroup:
		reg, code = c.s.table.at(r.Offset, r.Length)
	case adscodec.GroupValueByHandle:
		full, ok := c.byHandle(r.Offset)
		reg = region{full.offset, r.Length}
		if !ok {
			code = adscodec.CodeSymbolNotFound
		} else if r.Length == 0 || r.Length > full.size {
			code = adscodec.CodeInvalidSize
		}
	case adscodec.GroupSymbolVersion:
		if reg.size = 1; r.Offset != 0 {
			code = adscodec.CodeInvalidIndexOffset
		} else if r.Length != 1 {
			code = adscodec.CodeInvalidSize
		}
	default:
		code = adscodec.CodeInvalidIndexGroup
	}
	if code == adscodec.CodeOK && r.Mode != adscodec.TransCyclic && r.Mode != adscodec.TransOnChange {
		code = adscodec.CodeTransModeNotSupported
	}
	if code == adscodec.CodeOK && uint64(reg.size)+adscodec.NotificationOverhead > uint64(c.h.cfg.limits.FrameData) {
		code = adscodec.CodeInvalidSize // no frame can hold a sample
	}
	if code != adscodec.CodeOK {
		c.answer(h, code, nil)
		return
	}
	sub := &subscription{conn: c, client: h.Source, reg: reg, version: r.Group == adscodec.GroupSymbolVersion, cyclic: r.Mode == adscodec.TransCyclic, cycle: max(r.Cycle, c.s.cfg.minCycle), delay: r.MaxDelay,
		reserved: subscriptionOverhead + int64(reg.size)}
	if !c.h.reserve(sub.reserved) {
		c.answer(h, adscodec.CodeNoMemory, nil)
		return
	}
	c.subMu.Lock()
	if c.subs == nil || c.left() || !take(&c.link.subs, c.h.cfg.limits.Subscriptions) { // nil: the connection ended, or the device left the router
		c.subMu.Unlock()
		c.h.memory.Add(-sub.reserved)
		c.answer(h, adscodec.CodeNoMoreHandles, nil)
		return
	}
	for c.nextSub++; c.nextSub == 0 || c.subs[c.nextSub] != nil; c.nextSub++ {
	}
	sub.handle = c.nextSub
	c.subs[sub.handle] = sub // not started: write does that behind the answer
	c.subMu.Unlock()
	b := adscodec.AppendResult(answerHeader(h, 0, 8), adscodec.CodeOK)
	c.send(outFrame{b: adscodec.AppendHandle(b, sub.handle), starts: sub})
}

// start makes the first sample of sub due. write calls it when the answer with
// the handle is on the connection.
func (c *conn) start(sub *subscription) {
	c.subMu.Lock()
	sub.started, sub.due = true, time.Now().Add(min(sub.cycle, firstSample))
	c.subMu.Unlock()
	select {
	case c.changed <- struct{}{}:
	default:
	}
}

func (c *conn) unsubscribe(handle uint32, client ams.Addr) adscodec.ReturnCode {
	c.subMu.Lock()
	defer c.subMu.Unlock()
	sub := c.subs[handle]
	if sub == nil || sub.client != client {
		return adscodec.CodeInvalidNotifyHandle
	}
	delete(c.subs, handle)
	c.link.subs.Add(-1)
	c.h.memory.Add(-sub.reserved)
	if b := c.batches[client]; b != nil {
		b.samples = slices.DeleteFunc(b.samples, func(h held) bool {
			if h.sub != sub {
				return false
			}
			b.size -= h.size()
			c.release(h)
			return true
		})
		if len(b.samples) == 0 {
			delete(c.batches, client)
		}
	}
	return adscodec.CodeOK
}

// notify sends the samples that are due until the connection ends, or the device
// leaves its router.
func (c *conn) notify() {
	defer c.end()
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for {
		timer.Reset(c.sendDue(time.Now()))
		select {
		case <-timer.C:
		case <-c.changed:
		case <-c.gone:
			c.farewell()
			return
		case <-c.ctx.Done():
			return
		}
	}
}

// left reports whether the device has left its router.
func (c *conn) left() bool {
	select {
	case <-c.gone:
		return true
	default:
		return false
	}
}

// end releases what the subscriptions and the handles hold.
func (c *conn) end() {
	c.subMu.Lock()
	for _, sub := range c.subs {
		c.h.memory.Add(-sub.reserved)
	}
	for _, b := range c.batches {
		for _, h := range b.samples {
			c.release(h)
		}
	}
	c.link.subs.Add(-int32(len(c.subs)))
	c.subs, c.batches = nil, nil
	c.subMu.Unlock()

	c.handleMu.Lock()
	c.link.handles.Add(-int32(len(c.handles)))
	c.handles = nil
	c.handleMu.Unlock()
}

// farewell tells the clients that their subscriptions ended, with one sample
// without data for each: "If your handle becomes invalid, one notification without
// data will be send once as advice."
// https://infosys.beckhoff.com/content/1033/tc3_ads_intro/115883019.html
//
// Unlike a value, it is not left out when the client is slow: nothing would come
// after it. A client that does not know its handle yet gets it after the answer.
func (c *conn) farewell() {
	for {
		c.subMu.Lock()
		for client := range c.batches {
			c.flush(client)
		}
		ended := map[ams.Addr][]adscodec.Sample{}
		now := time.Now()
		for _, sub := range c.subs {
			if sub.started && !sub.told {
				sub.told = true
				ended[sub.client] = append(ended[sub.client], adscodec.Sample{Handle: sub.handle, Time: now})
			}
		}
		waiting := slices.ContainsFunc(slices.Collect(maps.Values(c.subs)), func(sub *subscription) bool { return !sub.told })
		c.subMu.Unlock()
		for client, samples := range ended {
			for part := range slices.Chunk(samples, batchSize/adscodec.NotificationOverhead) {
				// It cannot fail: samples without data fit.
				data, _ := adscodec.AppendNotification(make([]byte, ams.HeaderLen), part)
				c.send(outFrame{b: c.notification(client, data), notification: true})
			}
		}
		if !waiting {
			return
		}
		select {
		case <-c.changed:
		case <-c.ctx.Done():
			return
		}
	}
}

// notification writes the header in front of the samples in data.
func (c *conn) notification(client ams.Addr, data []byte) []byte {
	h := ams.Header{Target: client, Source: c.s.addr, Command: adscodec.CmdNotification, StateFlags: adscodec.FlagCommand, Length: uint32(len(data) - ams.HeaderLen)}
	h.Append(data[:0])
	return data
}

// sendDue takes the samples that are due at now, sends the batches that are, and
// returns the time until the next of either.
func (c *conn) sendDue(now time.Time) time.Duration {
	next := now.Add(time.Hour)
	c.subMu.Lock()
	defer c.subMu.Unlock()
	for _, sub := range c.subs {
		if !sub.started {
			continue
		}
		if !sub.due.After(now) {
			c.sample(sub, now)
			sub.due = now.Add(sub.cycle)
		}
		if sub.due.Before(next) {
			next = sub.due
		}
	}
	for client, b := range c.batches {
		if !b.due.After(now) {
			c.flush(client)
		} else if b.due.Before(next) {
			next = b.due
		}
	}
	return max(time.Until(next), 0)
}

// size returns what h adds to a frame. It needs less when it shares its time with
// the sample before.
func (h held) size() int { return adscodec.NotificationOverhead + len(h.value) }

// release gives back the memory of a sample that waits no longer.
func (c *conn) release(h held) {
	c.held -= h.reserved
	c.h.memory.Add(-h.reserved)
}

// sample adds the value of sub to the batch of its client, if it has to. When
// memory is short, the sample is put off to the next cycle, which takes the value
// of that time.
func (c *conn) sample(sub *subscription, now time.Time) {
	reserved := heldOverhead + int64(sub.reg.size)
	alone := adscodec.NotificationOverhead+int64(sub.reg.size) >= batchSize // it never waits in a batch
	ok := (alone || c.held+reserved <= batchMemory) && c.h.reserve(reserved)
	if !ok {
		for client := range c.batches {
			c.flush(client)
		}
		ok = c.h.reserve(reserved)
	}
	if !ok {
		c.h.stats.delayed.Add(1)
		return
	}
	var value []byte
	if sub.version {
		value = []byte{c.s.table.currentVersion()}
	} else {
		value = c.s.table.appendTo(make([]byte, 0, sub.reg.size), sub.reg)
	}
	if !sub.cyclic && sub.last != nil && bytes.Equal(value, sub.last) {
		c.h.memory.Add(-reserved)
		return
	}
	h := held{sub: sub, time: now, value: value, reserved: reserved}
	b := c.batches[sub.client]
	if b != nil && b.size+h.size() > min(batchSize, c.h.cfg.limits.FrameData) {
		c.flush(sub.client)
		b = nil
	}
	due := now.Add(sub.delay)
	if b == nil {
		b = &batch{due: due}
		c.batches[sub.client] = b
	}
	if due.Before(b.due) {
		b.due = due
	}
	h.before = sub.last // the flush may have changed it
	b.samples = append(b.samples, h)
	b.size += h.size()
	c.held += reserved
	sub.last = value
	if b.size >= batchSize {
		c.flush(sub.client)
	}
}

// flush sends the samples of a client in one frame. It never waits: when the
// client is slow they are left out, and the next cycle of each subscription
// compares with the value that was sent last.
func (c *conn) flush(client ams.Addr) {
	b := c.batches[client]
	delete(c.batches, client)
	samples := make([]adscodec.Sample, len(b.samples))
	for i, h := range b.samples {
		c.release(h)
		samples[i] = adscodec.Sample{Handle: h.sub.handle, Time: h.time, Data: h.value}
	}
	reserved := ams.HeaderLen + int64(b.size)
	if c.h.reserve(reserved) {
		// It cannot fail: subscribe and sample have checked the size.
		data, _ := adscodec.AppendNotification(make([]byte, ams.HeaderLen, reserved), samples)
		select {
		case c.out <- outFrame{b: c.notification(client, data), reserved: reserved, notification: true}:
			if c.ctx.Err() != nil {
				c.drain()
			}
			return
		default:
			c.h.memory.Add(-reserved)
		}
	}
	c.h.stats.delayed.Add(uint64(len(samples)))
	for _, h := range slices.Backward(b.samples) {
		h.sub.last = h.before
	}
}
