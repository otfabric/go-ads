// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
)

// subscription is a device notification of one client.
type subscription struct {
	handle   uint32
	client   ams.Addr
	reg      region
	cyclic   bool
	cycle    time.Duration
	started  bool // the client was sent the handle
	due      time.Time
	last     []byte // the value sent last; nil before the first
	reserved int64
}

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
	default:
		code = adscodec.CodeInvalidIndexGroup
	}
	if code == adscodec.CodeOK && r.Mode != adscodec.TransCyclic && r.Mode != adscodec.TransOnChange {
		code = adscodec.CodeTransModeNotSupported
	}
	if code == adscodec.CodeOK && uint64(reg.size)+adscodec.NotificationOverhead > uint64(c.s.cfg.limits.FrameData) {
		code = adscodec.CodeInvalidSize // no frame can hold a sample
	}
	if code != adscodec.CodeOK {
		c.answer(h, code, nil)
		return
	}
	sub := &subscription{client: h.Source, reg: reg, cyclic: r.Mode == adscodec.TransCyclic, cycle: max(r.Cycle, c.s.cfg.minCycle),
		reserved: subscriptionOverhead + int64(reg.size)}
	if !c.s.reserve(sub.reserved) {
		c.answer(h, adscodec.CodeNoMemory, nil)
		return
	}
	c.subMu.Lock()
	if len(c.subs) >= c.s.cfg.limits.Subscriptions || c.subs == nil { // nil: the connection ended, and notify with it
		c.subMu.Unlock()
		c.s.memory.Add(-sub.reserved)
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
	c.s.memory.Add(-sub.reserved)
	return adscodec.CodeOK
}

// notify sends the samples that are due until the connection ends.
func (c *conn) notify() {
	defer func() {
		c.subMu.Lock()
		defer c.subMu.Unlock()
		for _, sub := range c.subs {
			c.s.memory.Add(-sub.reserved)
		}
		c.subs = nil
	}()
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for {
		timer.Reset(c.sendDue(time.Now()))
		select {
		case <-timer.C:
		case <-c.changed:
		case <-c.ctx.Done():
			return
		}
	}
}

// sendDue sends what is due at now and returns the time until the next sample.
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
	return max(time.Until(next), 0)
}

// sample sends the value of sub, if it has to. It never waits: when the client
// is slow, the sample is put off to the next cycle, which sends the value of
// that time.
func (c *conn) sample(sub *subscription, now time.Time) {
	const before = ams.HeaderLen + adscodec.NotificationOverhead
	reserved := before + int64(sub.reg.size)
	if !c.s.reserve(reserved) {
		c.s.stats.delayed.Add(1)
		return
	}
	// The value is read into its place in the frame, and stays there as last.
	frame := c.s.table.appendTo(make([]byte, before, reserved), sub.reg)
	value := frame[before:]
	if !sub.cyclic && sub.last != nil && bytes.Equal(value, sub.last) {
		c.s.memory.Add(-reserved)
		return
	}
	h := ams.Header{Target: sub.client, Source: c.s.addr, Command: adscodec.CmdNotification, StateFlags: adscodec.FlagCommand, Length: adscodec.NotificationOverhead + sub.reg.size}
	// It cannot fail: subscribe has checked the size.
	frame, _ = adscodec.AppendNotification(h.Append(frame[:0]), []adscodec.Sample{{Handle: sub.handle, Time: now, Data: value}})
	select {
	case c.out <- outFrame{b: frame, reserved: reserved, notification: true}:
		sub.last = value
		if c.ctx.Err() != nil {
			c.drain()
		}
	default:
		c.s.memory.Add(-reserved)
		c.s.stats.delayed.Add(1)
	}
}
