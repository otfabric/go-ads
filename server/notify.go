// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"encoding/binary"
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
	reg      region
	own      func() []byte // the value, when it is not the bytes of reg
	log      *logCursor    // for messages of the log in place of a value
	cyclic   bool
	cycle    time.Duration
	delay    time.Duration // how long a sample can wait for others
	started  bool          // the client was sent the handle
	told     bool          // and that it ended
	gone     bool          // its symbol is: the program was replaced
	due      time.Time
	last     []byte // the value sampled last; nil before the first
	reserved int64
}

// batch has the samples of a client that go into the next frame.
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
// chooses the delay, up to minutes, and as many addresses as it likes. Over it, a
// sample does not wait.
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

// subscribe answers a request for one notification.
func (c *conn) subscribe(h ams.Header, r adscodec.AddNotificationRequest) {
	sub, code := c.newSubscription(r)
	if sub == nil {
		c.answer(h, code, nil)
		return
	}
	b := adscodec.AppendResult(answerHeader(h, 0, 8), adscodec.CodeOK)
	c.send(outFrame{b: adscodec.AppendHandle(b, sub.handle), starts: []*subscription{sub}})
}

// subscribeSum answers a request for several notifications: each has a code of
// its own, and one that is refused does not undo the others.
func (c *conn) subscribeSum(h ams.Header, r adscodec.ReadWriteRequest, verdicts []adscodec.ReturnCode) {
	if !c.sumFits(h, r, 8) {
		return
	}
	items, err := adscodec.ParseSumAddNotificationRequest(r.Data, r.Offset)
	if err != nil {
		c.h.stats.malformed.Add(1)
		c.answer(h, adscodec.CodeInvalidSize, nil)
		return
	}
	results := make([]adscodec.SumHandle, len(items))
	var made []*subscription
	for i, item := range items {
		if results[i].Code = c.verdict(verdicts, i, len(items)); results[i].Code != adscodec.CodeOK {
			continue
		}
		sub, code := c.newSubscription(item)
		if results[i].Code = code; sub != nil {
			results[i].Handle = sub.handle
			made = append(made, sub)
		}
	}
	size := 8 * len(results)
	b := adscodec.AppendResult(answerHeader(h, 0, 8+size), adscodec.CodeOK)
	b = binary.LittleEndian.AppendUint32(b, count32(size))
	c.send(outFrame{b: adscodec.AppendSumHandles(b, results), starts: made})
}

// unsubscribeSum ends several notifications, with a code for each.
func (c *conn) unsubscribeSum(h ams.Header, r adscodec.ReadWriteRequest, verdicts []adscodec.ReturnCode) {
	if !c.sumFits(h, r, 4) {
		return
	}
	handles, err := adscodec.ParseSumDeleteNotificationRequest(r.Data, r.Offset)
	if err != nil {
		c.h.stats.malformed.Add(1)
		c.answer(h, adscodec.CodeInvalidSize, nil)
		return
	}
	var b []byte
	for i, handle := range handles {
		code := c.verdict(verdicts, i, len(handles))
		if code == adscodec.CodeOK {
			code = c.unsubscribe(handle)
		}
		b = binary.LittleEndian.AppendUint32(b, uint32(code))
	}
	c.counted(h, b, r.ReadLength)
}

// sumFits reports whether a sum command has no more items than allowed, and its
// answer of size bytes for each has room. If not, it refuses the command.
func (c *conn) sumFits(h ams.Header, r adscodec.ReadWriteRequest, size uint64) bool {
	length := uint64(r.Offset) * size
	if int64(r.Offset) > int64(c.h.cfg.limits.SumItems) || length > uint64(r.ReadLength) || length+8 > uint64(max(c.frame, 0)) {
		c.answer(h, adscodec.CodeInvalidSize, nil)
		return false
	}
	return true
}

// newSubscription makes a subscription that has not started: write starts it
// behind the answer. It returns nil and a code when the server refuses it.
func (c *conn) newSubscription(r adscodec.AddNotificationRequest) (*subscription, adscodec.ReturnCode) {
	c.s.swapping.RLock()
	defer c.s.swapping.RUnlock()
	reg, own, messages, code := c.watched(r)
	if code != adscodec.CodeOK {
		return nil, code
	}
	sub := &subscription{conn: c, reg: reg, own: own, log: messages, cyclic: r.Mode != adscodec.TransOnChange && r.Mode != adscodec.TransOnChangeInContext, cycle: max(r.Cycle, c.s.cfg.minCycle), delay: r.MaxDelay,
		reserved: subscriptionOverhead + int64(reg.size)}
	room, ok := c.h.held(sub.reserved)
	defer room.free() // of a subscription that is not in the table when this returns
	if !ok {
		return nil, adscodec.CodeNoMemory
	}
	c.subMu.Lock()
	defer c.subMu.Unlock()
	c.h.at("subscribe")
	if c.subs == nil || c.left() { // nil: the client ended; or the device left the router
		return nil, adscodec.CodeNoMoreHandles
	}
	if !take(&c.link.subs, c.h.cfg.limits.Subscriptions) {
		c.h.limitReached(CauseSubscriptionLimit, c.link)
		return nil, adscodec.CodeNoMoreHandles
	}
	if !c.keepsSubscription(sub.reserved) {
		c.link.subs.Add(-1)
		c.h.limitReached(CauseMemoryLimit, c.link)
		return nil, adscodec.CodeNoMemory
	}
	sub.handle = unused(&c.lastSub, c.subs)
	c.subs[sub.handle] = sub
	room.pass() // the subscription has it, and gives it back when it ends
	return sub, adscodec.CodeOK
}

// watched says what a notification is for: a region of the symbols, own, or the
// messages of the log.
func (c *conn) watched(r adscodec.AddNotificationRequest) (reg region, own func() []byte, messages *logCursor, code adscodec.ReturnCode) {
	switch r.Group {
	case adscodec.GroupValueByHandle:
		full, ok := c.byHandle(r.Offset)
		reg = full
		reg.size = r.Length
		if !ok {
			code = c.noHandle(r.Offset)
		} else if r.Length == 0 || r.Length > full.size {
			code = adscodec.CodeInvalidSize
		}
	case adscodec.GroupSymbolVersion:
		if reg.size = 1; r.Offset != 0 {
			code = adscodec.CodeInvalidIndexOffset
		} else if r.Length != 1 {
			code = adscodec.CodeInvalidSize
		}
		own = func() []byte { return []byte{c.s.table.currentVersion()} }
	case adscodec.GroupDeviceState:
		reg.size = r.Length
		if r.Offset != 0 && r.Offset != 2 {
			code = adscodec.CodeInvalidIndexOffset
		} else if r.Length != 2 && r.Length+r.Offset != 4 {
			code = adscodec.CodeInvalidSize
		}
		own = func() []byte { return c.s.State().Append(nil)[r.Offset:][:r.Length] }
	default:
		if messages = c.s.log.follow(r.Group); messages != nil {
			if reg.size = min(r.Length, maxLogSample); r.Offset != adscodec.OffsetLog {
				code = adscodec.CodeInvalidIndexOffset
			} else if r.Length < minLogSample {
				code = adscodec.CodeInvalidSize
			}
			break
		}
		var ok bool
		if reg, code, ok = c.s.table.at(r.Group, r.Offset, r.Length); ok {
			break
		}
		value := c.s.publishedAt(r.Group, r.Offset)
		if reg.size = r.Length; value == nil {
			code = adscodec.CodeInvalidIndexGroup
		} else if r.Length == 0 || uint64(r.Length) > uint64(len(value)) {
			code = adscodec.CodeInvalidSize
		}
		own = func() []byte {
			// The application can take a value away, or serve a shorter one at the address,
			// after the length was checked: see ServeNC. The subscription ends then.
			now := c.s.publishedAt(r.Group, r.Offset)
			if uint64(len(now)) < uint64(r.Length) {
				return nil
			}
			return now[:r.Length]
		}
	}
	if code == adscodec.CodeOK && !c.s.table.samples(r.Mode, reg, own == nil && messages == nil) {
		code = adscodec.CodeTransModeNotSupported
	}
	if code == adscodec.CodeOK && int64(reg.size)+adscodec.NotificationOverhead > int64(c.frame) {
		code = adscodec.CodeInvalidSize // no frame can hold a sample
	}
	return reg, own, messages, code
}

// samples reports whether the server has a mode for a value. It has no tasks: the modes "in
// context" are for symbols, whose application says which task they belong to, and the samples
// come as in the others. So a client that asks for another task than that of the value is
// refused, as nothing would be sampled in it.
func (t *table) samples(mode adscodec.TransMode, r region, symbol bool) bool {
	switch {
	case mode == adscodec.TransCyclic, mode == adscodec.TransOnChange:
		return true
	case mode == adscodec.TransCyclicInContext, mode == adscodec.TransOnChangeInContext:
		return symbol
	case mode >= adscodec.TransCyclicContext && mode < adscodec.TransCyclicContext+16:
		return symbol && t.contextOf(r) == int(mode-adscodec.TransCyclicContext)
	}
	return false
}

// start makes the first samples of subs due. write calls it when the answer with
// the handles is on the connection.
func (c *conn) start(subs []*subscription) {
	func() {
		c.subMu.Lock()
		defer c.subMu.Unlock()
		for _, sub := range subs {
			sub.started, sub.due = true, time.Now().Add(min(sub.cycle, firstSample))
		}
	}()
	select {
	case c.changed <- struct{}{}:
	default:
	}
}

// keepsSubscription takes n bytes for a subscription from the shares of the connection and
// its source. A client chooses the values and keeps them as long as it likes, so one
// connection has a quarter of [Limits].Memory for its subscriptions and one source a half,
// at least one subscription each. The samples that wait have a limit of their own:
// batchMemory. The memory itself is reserved by the caller.
func (c *link) keepsSubscription(n int64) bool { return c.keeps(c.h.subscribed, &c.subscribed, 4, n) }

// releasesSubscriptions gives back the memory of subscriptions that ended, n bytes together,
// and their part of the shares.
func (c *link) releasesSubscriptions(n int64) {
	c.h.memory.Add(-n)
	c.releases(c.h.subscribed, &c.subscribed, n)
}

func (c *conn) unsubscribe(handle uint32) adscodec.ReturnCode {
	c.subMu.Lock()
	defer c.subMu.Unlock()
	sub := c.subs[handle]
	if sub == nil {
		return adscodec.CodeInvalidNotifyHandle
	}
	delete(c.subs, handle)
	c.link.subs.Add(-1)
	c.releasesSubscriptions(sub.reserved)
	if b := c.batch; b != nil {
		b.samples = slices.DeleteFunc(b.samples, func(h held) bool {
			if h.sub != sub {
				return false
			}
			b.size -= h.size()
			c.release(h)
			return true
		})
		if len(b.samples) == 0 {
			c.batch = nil
		}
	}
	return adscodec.CodeOK
}

// notify sends the samples that are due until the connection ends, or the device
// leaves its router.
func (c *conn) notify() {
	defer c.end()
	// The values that it samples are of the application, which changes them and the
	// symbols while this runs. A panic ends this connection, not the process.
	returned := false
	defer func() {
		if c.h.gone("notifications", recover(), returned) {
			c.lose(errPanic)
		}
	}()
	c.sampling()
	returned = true
}

func (c *conn) sampling() {
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for {
		timer.Reset(c.sendDue(time.Now()))
		select {
		case <-timer.C:
		case <-c.changed:
		case <-c.gone:
		case <-c.ctx.Done():
		}
		if c.left() {
			c.farewell()
			return
		}
		if c.ctx.Err() != nil {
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
	c.endSubs()
	c.endFates()
	c.handleMu.Lock()
	defer c.handleMu.Unlock()
	for _, to := range c.handles {
		c.h.memory.Add(-to.reserved)
		c.releasesMethod(to.reserved)
	}
	c.link.handles.Add(-int32(len(c.handles)))
	c.handles = nil
}

func (c *conn) endSubs() {
	c.subMu.Lock()
	defer c.subMu.Unlock()
	kept := int64(0)
	for _, sub := range c.subs {
		kept += sub.reserved
	}
	c.releasesSubscriptions(kept)
	if c.batch != nil {
		for _, h := range c.batch.samples {
			c.release(h)
		}
	}
	c.link.subs.Add(-int32(len(c.subs)))
	c.subs, c.batch = nil, nil
}

// goodbyes takes the samples that tell the end of the subscriptions which have begun,
// and reports whether others have not begun yet.
func (c *conn) goodbyes() (ended []adscodec.Sample, waiting bool) {
	c.subMu.Lock()
	defer c.subMu.Unlock()
	c.flush()
	now := time.Now()
	for _, sub := range c.subs {
		if sub.started && !sub.told {
			sub.told = true
			ended = append(ended, adscodec.Sample{Handle: sub.handle, Time: now})
		}
	}
	return ended, slices.ContainsFunc(slices.Collect(maps.Values(c.subs)), func(sub *subscription) bool { return !sub.told })
}

// farewell tells the client that its subscriptions ended, with one sample
// without data for each: "If your handle becomes invalid, one notification without
// data will be send once as advice."
// https://infosys.beckhoff.com/content/1033/tc3_ads_intro/115883019.html
//
// Unlike a value, it is not left out when the client is slow: nothing would come
// after it. A client that does not know its handle yet gets it after the answer.
func (c *conn) farewell() {
	for {
		ended, waiting := c.goodbyes()
		for part := range slices.Chunk(ended, batchSize/adscodec.NotificationOverhead) {
			// It cannot fail: samples without data fit.
			data, _ := adscodec.AppendNotification(make([]byte, ams.HeaderLen), part)
			c.send(outFrame{b: c.notification(data), notification: true})
		}
		if !waiting {
			return
		}
		select {
		case <-c.changed:
		case <-c.link.ctx.Done():
			return
		}
	}
}

// notification writes the header in front of the samples in data.
func (c *conn) notification(data []byte) []byte {
	h := ams.Header{Target: c.client, Source: c.s.addr, Command: adscodec.CmdNotification, StateFlags: adscodec.FlagCommand, Length: count32(len(data) - ams.HeaderLen)}
	h.Append(data[:0])
	return data
}

// sendDue takes the samples that are due at now, sends the batch when that is, and
// returns the time until the next of either. A subscription whose value is not there any
// more ends, and the client is told as for a handle that became invalid: see farewell.
func (c *conn) sendDue(now time.Time) time.Duration {
	wait, over := c.takeDue(now)
	if len(over) > 0 {
		// It cannot fail: samples without data fit.
		data, _ := adscodec.AppendNotification(make([]byte, ams.HeaderLen), over)
		c.send(outFrame{b: c.notification(data), of: c, notification: true})
	}
	return wait
}

// takeDue is sendDue without the samples that have no data: over has one for each subscription
// that ended, and for each whose value cannot be read any more, to send when nothing is locked.
func (c *conn) takeDue(now time.Time) (wait time.Duration, over []adscodec.Sample) {
	next := now.Add(time.Hour)
	hold := c.s.holding.Load()
	held := hold != nil && (*hold)()
	c.subMu.Lock()
	defer c.subMu.Unlock()
	c.s.table.together.RLock()
	defer c.s.table.together.RUnlock()
	for _, sub := range c.subs {
		if !sub.started {
			continue
		}
		if !sub.due.After(now) {
			sub.due = now.Add(sub.cycle)
			if held && !sub.gone {
				// It is late, and not left out.
			} else if !sub.gone && sub.own == nil && sub.log == nil && !c.s.table.readable(sub.reg) {
				if len(over) == batchSize/adscodec.NotificationOverhead {
					sub.due = now // in the next frame
				} else if c.withdraw(sub) {
					over = append(over, adscodec.Sample{Handle: sub.handle, Time: now})
				}
			} else if sub.log == nil {
				if !c.sample(sub, now) && len(over) < batchSize/adscodec.NotificationOverhead {
					delete(c.subs, sub.handle)
					c.link.subs.Add(-1)
					c.releasesSubscriptions(sub.reserved)
					over = append(over, adscodec.Sample{Handle: sub.handle, Time: now})
					continue
				}
			} else if !c.messages(sub, now) {
				sub.due = now.Add(min(sub.cycle, firstSample))
			}
		}
		if sub.due.Before(next) {
			next = sub.due
		}
	}
	if b := c.batch; b != nil {
		if !b.due.After(now) || len(over) > 0 { // what it has comes before the end of a subscription
			c.flush()
		} else if b.due.Before(next) {
			next = b.due
		}
	}
	return max(time.Until(next), 0), over
}

// withdraw takes back the value that a client has, because it cannot be read now. It returns
// false when the client has none, or was told already. The next value is sent whatever it is.
func (c *conn) withdraw(sub *subscription) bool {
	if sub.last != nil {
		c.flush() // it can have the first value, or be left out: then the client has the one before
	}
	had := sub.last != nil
	sub.last = nil
	return had
}

// size returns what h adds to a frame. It needs less when it shares its time with
// the sample before.
func (h held) size() int { return adscodec.NotificationOverhead + len(h.value) }

// release gives back the memory of a sample that waits no longer.
func (c *conn) release(h held) {
	c.held.Add(-h.reserved)
	c.h.memory.Add(-h.reserved)
}

// sample adds the value of sub to the batch, if it has to. When
// memory is short, the sample is put off to the next cycle, which takes the value
// of that time. It returns false when the value is not there any more.
func (c *conn) sample(sub *subscription, now time.Time) (there bool) {
	there = true
	c.add(sub, now, int(sub.reg.size), func() []byte {
		if sub.own != nil {
			value := sub.own()
			there = value != nil
			return value
		}
		if there = !sub.gone; !there {
			return nil
		}
		return c.s.table.appendTo(make([]byte, 0, sub.reg.size), sub.reg)
	})
	return there
}

// messages adds what the log got since the last time. It returns false when it left some in
// the log, because the frames before them have to be sent first.
func (c *conn) messages(sub *subscription, now time.Time) bool {
	for len(c.out) <= cap(c.out)/2 {
		e, lost, ok := c.s.log.after(sub.log)
		if !ok {
			return true
		}
		c.h.stats.delayed.Add(lost)
		sub.last = nil // two equal messages are two
		value := fitLog(e, int(sub.reg.size))
		c.add(sub, now, len(value), func() []byte { return value })
	}
	return false
}

// add adds a sample of size bytes at most to the batch.
func (c *conn) add(sub *subscription, now time.Time, size int, get func() []byte) {
	reserved := heldOverhead + int64(size)
	alone := adscodec.NotificationOverhead+size >= batchSize // it never waits in a batch
	full := c.held.Load()+reserved > batchMemory && !alone
	room, ok := lease{h: c.h}, false
	defer room.free() // of a sample that is not in the batch when this returns
	if !full {
		room, ok = c.h.held(reserved)
	}
	if !ok {
		c.flush()
		room, ok = c.h.held(reserved)
	}
	if !ok {
		c.h.stats.delayed.Add(1)
		return
	}
	value := get()
	if value == nil || !sub.cyclic && sub.last != nil && bytes.Equal(value, sub.last) { // nil: there is nothing to sample
		return
	}
	h := held{sub: sub, time: now, value: value, reserved: reserved}
	b := c.batch
	if b != nil && b.size+h.size() > min(batchSize, c.frame) {
		c.flush()
		b = nil
	}
	due := now.Add(sub.delay)
	if b == nil {
		b = &batch{due: due}
		c.batch = b
	}
	if due.Before(b.due) {
		b.due = due
	}
	h.before = sub.last // the flush may have changed it
	b.samples = append(b.samples, h)
	b.size += h.size()
	c.held.Add(room.pass()) // the sample has it, and gives it back when it is sent or left out
	sub.last = value
	if b.size >= batchSize || full {
		c.flush()
	}
}

// flush sends the samples that wait in one frame. It never waits: when the
// client is slow they are left out, and the next cycle of each subscription
// compares with the value that was sent last.
func (c *conn) flush() {
	b := c.batch
	if b == nil {
		return
	}
	c.batch = nil
	samples := make([]adscodec.Sample, len(b.samples))
	for i, h := range b.samples {
		c.release(h)
		samples[i] = adscodec.Sample{Handle: h.sub.handle, Time: h.time, Data: h.value}
	}
	reserved := ams.HeaderLen + int64(b.size)
	room, ok := c.h.held(reserved)
	defer room.free() // of a frame that the connection did not take
	if ok {
		// It cannot fail: subscribe and sample have checked the size.
		data, _ := adscodec.AppendNotification(make([]byte, ams.HeaderLen, reserved), samples)
		select {
		case c.out <- outFrame{b: c.notification(data), of: c, reserved: reserved, notification: true}:
			room.pass() // who writes the frame gives it back
			if c.link.ctx.Err() != nil {
				c.drain()
			}
			return
		default:
		}
	}
	c.h.stats.delayed.Add(uint64(len(samples)))
	for _, h := range slices.Backward(b.samples) {
		h.sub.last = h.before
	}
}
