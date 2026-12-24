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
	due      time.Time
	last     []byte // the value sent last; nil before the first
	reserved int64
}

const subscriptionOverhead = 128

// firstSample is the longest time from the answer to the first sample. It is
// not zero, because AdsLib and the .NET client drop a sample that arrives
// before they have stored the handle of the answer (observed).
const firstSample = 20 * time.Millisecond

func (c *conn) subscribe(h ams.Header, r adscodec.AddNotificationRequest) {
	var reg region
	code := adscodec.CodeOK
	switch r.Group {
	case SymbolGroup:
		reg, code = c.s.table.at(r.Offset, r.Length)
	case adscodec.GroupValueByHandle:
		full, ok := c.handles[r.Offset]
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
	if len(c.subs) >= c.s.cfg.limits.Subscriptions || c.ctx.Err() != nil {
		c.subMu.Unlock()
		c.s.memory.Add(-sub.reserved)
		c.answer(h, adscodec.CodeNoMoreHandles, nil)
		return
	}
	for c.nextSub++; c.nextSub == 0 || c.subs[c.nextSub] != nil; c.nextSub++ {
	}
	sub.handle = c.nextSub
	c.subMu.Unlock()
	// The answer goes first: the client has to know the handle before a sample.
	c.answer(h, adscodec.CodeOK, adscodec.AppendHandle(nil, sub.handle))
	c.subMu.Lock()
	if c.subs == nil { // the connection ended, and notify with it
		c.subMu.Unlock()
		c.s.memory.Add(-sub.reserved)
		return
	}
	sub.due = time.Now().Add(min(sub.cycle, firstSample))
	c.subs[sub.handle] = sub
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
	value := c.s.table.appendTo(make([]byte, 0, sub.reg.size), sub.reg)
	if !sub.cyclic && sub.last != nil && bytes.Equal(value, sub.last) {
		return
	}
	data, err := adscodec.AppendNotification(nil, []adscodec.Sample{{Handle: sub.handle, Time: now, Data: value}})
	reserved := int64(len(data))
	if err != nil || !c.s.reserve(reserved) {
		c.s.stats.delayed.Add(1)
		return
	}
	h := ams.Header{Target: sub.client, Source: c.s.addr, Command: adscodec.CmdNotification, StateFlags: adscodec.FlagCommand, Length: uint32(len(data))}
	select {
	case c.out <- outFrame{append(h.Append(make([]byte, 0, ams.HeaderLen+len(data))), data...), reserved, true}:
		sub.last = value
		if c.ctx.Err() != nil {
			c.drain()
		}
	default:
		c.s.memory.Add(-reserved)
		c.s.stats.delayed.Add(1)
	}
}
