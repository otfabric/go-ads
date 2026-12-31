// SPDX-License-Identifier: MIT

package server

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
)

// FaultKind is something that happens to a request in a plant, and that a client has to
// survive.
type FaultKind int

// The kinds of faults.
const (
	// FaultRefuse answers with Fault.Code, and does nothing else. Of a sum it refuses the
	// items in the scope, and carries out the others.
	FaultRefuse FaultKind = iota + 1
	// FaultDelay carries the request out, and sends the answer after Fault.Delay. Other
	// requests go on. A request over [MaxDelayed] is refused with [adscodec.CodeBusy].
	FaultDelay
	// FaultSilence does nothing, and never answers.
	FaultSilence
	// FaultLoseAnswer carries the request out, and never answers: the client cannot know
	// that it had an effect.
	FaultLoseAnswer
	// FaultDisconnect ends the connection in place of doing anything.
	FaultDisconnect
	// FaultCutAnswer carries the request out, and ends the connection in the middle of the
	// answer. On a [PeerConn] it ends before the answer.
	FaultCutAnswer
)

var faultNames = [...]string{"?", "refused", "delayed", "silent", "answer lost", "disconnected", "answer cut"}

// String returns the name of the kind.
func (k FaultKind) String() string {
	if k < 1 || int(k) >= len(faultNames) {
		return fmt.Sprintf("FaultKind(%d)", int(k))
	}
	return faultNames[k]
}

// MaxDelayed is how many answers of one device can wait because of [FaultDelay].
const MaxDelayed = 1024

// Scope says which requests a fault is for. The zero value is each one.
type Scope struct {
	// Symbols are those that the request has to be about, or a part of one or the whole
	// that one is in; nil is any request. To open a handle is about its symbol too, and
	// to call a method about the instance.
	Symbols *Selection
	// Operations are the classes of the request; none is any. See [Operation]: a read is
	// also a request for a handle.
	Operations []Operation
	// Source is the client; the zero value is any.
	Source ams.Addr
}

// Fault is what happens to a request. For an item of a sum in the scope, it happens to the
// whole sum, but for [FaultRefuse].
type Fault struct {
	Scope
	Kind  FaultKind
	Code  adscodec.ReturnCode // of FaultRefuse
	Delay time.Duration       // of FaultDelay, in real time
}

// FaultRequest is a request that a fault can happen to.
type FaultRequest struct {
	Source ams.Addr
	// Items are the request, or each item of a sum. There are none when the request
	// cannot be read. It never has the data.
	Items   []AccessRequest
	touched func() []touch // what each item is about
}

// In reports whether the request, or an item of it, is in a scope.
func (r FaultRequest) In(s Scope) bool {
	if len(r.Items) == 0 {
		return s.Symbols == nil && len(s.Operations) == 0 && r.from(s)
	}
	return slices.Contains(r.items(s), true)
}

func (r FaultRequest) from(s Scope) bool { return s.Source == (ams.Addr{}) || s.Source == r.Source }

// items tells for each item whether it is in a scope.
func (r FaultRequest) items(s Scope) []bool {
	in := make([]bool, len(r.Items))
	if !r.from(s) {
		return in
	}
	var touched []touch
	if s.Symbols != nil {
		touched = r.touched()
	}
	for i, item := range r.Items {
		in[i] = (len(s.Operations) == 0 || slices.Contains(s.Operations, item.Operation)) && (s.Symbols == nil || i < len(touched) && s.Symbols.has(touched[i]))
	}
	return in
}

// SetFaults sets a function that is asked about each request to the device, to test what a
// client does when something goes wrong. It returns the fault that happens to the request,
// or false for none. nil takes it away. Package twin has faults with a name, a time and an
// end.
//
// It is asked after the routes and the [Authorizer] let the request in, on the goroutine of
// the connection: it must be quick, and must not call the server except for
// [FaultRequest.In]. A fault changes nothing that the server keeps: an answer that was lost
// is over, and its handler has ended. No fault is an [Event].
func (s *Server) SetFaults(decide func(FaultRequest) (Fault, bool)) {
	if decide == nil {
		s.faults.Store(nil)
		return
	}
	s.faults.Store(&decide)
}

// HoldSamples sets a function that is asked before samples are made: no subscription to the
// device gets one while it returns true, and each stays. The first sample after that has the
// value of then. nil lets all go. It must be quick, and must not call the server.
func (s *Server) HoldSamples(hold func() bool) {
	if hold == nil {
		s.holding.Store(nil)
		return
	}
	s.holding.Store(&hold)
}

// errFault is why a connection ended for a fault.
var errFault = caused{cause: CauseApplication, error: errors.New("a fault of the application")}

// disturb asks for a fault, and begins it. It returns over when nothing is left to do for the
// request, and otherwise the codes of the items of a sum, with those that were refused.
func (c *conn) disturb(h ams.Header, body []byte, verdicts []adscodec.ReturnCode) (_ []adscodec.ReturnCode, over bool, err error) {
	decide := c.s.faults.Load()
	if decide == nil {
		return verdicts, false, nil
	}
	qs := c.questions(h, body)
	r := FaultRequest{Source: h.Source, Items: qs.asked, touched: sync.OnceValue(func() []touch { return c.touched(h.Command, body) })}
	f, ok := (*decide)(r)
	if !ok {
		return verdicts, false, nil
	}
	noAnswer := h.Command == adscodec.CmdNotification
	switch f.Kind {
	case FaultRefuse:
		if qs.items {
			verdicts = slices.Grow(slices.Clone(verdicts), len(qs.asked))[:len(qs.asked)]
			for i, in := range r.items(f.Scope) {
				if in {
					verdicts[i] = cmp.Or(verdicts[i], f.Code)
				}
			}
			return verdicts, false, nil
		}
		if !noAnswer {
			c.answer(h, f.Code, nil)
		}
		return nil, true, nil
	case FaultSilence:
		return nil, true, nil
	case FaultDisconnect:
		return nil, true, errFault
	}
	if noAnswer {
		return verdicts, false, nil
	}
	after := answerSent
	switch f.Kind {
	case FaultLoseAnswer:
		after = answerLost
	case FaultCutAnswer:
		after = answerCut
	case FaultDelay:
		if !take(&c.s.delayed, MaxDelayed) {
			c.answer(h, adscodec.CodeBusy, nil)
			return nil, true, nil
		}
		after = answerLate
	}
	if after != answerSent && !c.owe(h.InvokeID, fate{after, f.Delay}) && after == answerLate {
		c.s.delayed.Add(-1)
	}
	return verdicts, false, nil
}

// What becomes of the answer to a request.
const (
	answerSent = iota
	answerLate
	answerLost
	answerCut
)

type fate struct {
	after int
	delay time.Duration
}

// owe remembers what becomes of the answer to a request. A client that has another request
// with the same ID cannot tell their answers apart: nothing happens to the second one.
func (c *conn) owe(invokeID uint32, f fate) bool {
	c.fateMu.Lock()
	defer c.fateMu.Unlock()
	if _, ok := c.fates[invokeID]; ok || c.fateless {
		return false
	}
	if c.fates == nil {
		c.fates = map[uint32]fate{}
	}
	c.fates[invokeID] = f
	return true
}

// endFates gives back what the answers of a client that has ended would have.
func (c *conn) endFates() {
	c.fateMu.Lock()
	defer c.fateMu.Unlock()
	for _, f := range c.fates {
		if f.after == answerLate {
			c.s.delayed.Add(-1)
		}
	}
	c.fates, c.fateless = nil, true
}

// fateOf returns what becomes of a frame, once.
func (c *conn) fateOf(f outFrame) fate {
	c.fateMu.Lock()
	defer c.fateMu.Unlock()
	if len(c.fates) == 0 || f.notification {
		return fate{}
	}
	h, _ := ams.ParseHeader(f.b) // the server made it
	to := c.fates[h.InvokeID]
	delete(c.fates, h.InvokeID)
	return to
}

// send is that of the connection, for a frame that is of no use when the client
// has ended.
func (c *conn) send(f outFrame) {
	f.of = c
	switch to := c.fateOf(f); to.after {
	case answerLost:
		c.drop(f)
		if f.starts != nil {
			c.start(f.starts)
		}
		return
	case answerLate:
		c.sendLater(f, to.delay)
		return
	case answerCut:
		f.cut = true
	}
	c.link.send(f)
}

// sendLater sends a frame after some time. Shutdown waits for it, as for each answer.
func (c *conn) sendLater(f outFrame, delay time.Duration) {
	c.unsent.Add(1)
	c.h.mu.Lock()
	defer c.h.mu.Unlock()
	// As that of a handler, it ends with the client, and Close does not wait for it.
	c.h.goLocked(false, c.link, func() {
		defer func() { c.unsent.Add(-1); c.s.delayed.Add(-1) }()
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-timer.C:
			c.link.send(f)
		case <-c.ctx.Done():
			c.drop(f)
		}
	})
}

// touch is what an item of a request is about: bytes of the symbols, or one of the others.
type touch struct {
	region   region // without a program for none
	method   *callee
	stream   *stream
	supplied *supplied
}

// touched says for each item of a request what it is about, in the order of questions.
func (c *conn) touched(command uint16, body []byte) []touch {
	one := func(group, offset uint32, size uint32, data []byte) touch { return c.touch(group, offset, size, data) }
	switch command {
	case adscodec.CmdRead:
		r, _ := adscodec.ParseReadRequest(body) // questions has read it
		return []touch{one(r.Group, r.Offset, r.Length, nil)}
	case adscodec.CmdWrite:
		r, _ := adscodec.ParseWriteRequest(body)
		return []touch{one(r.Group, r.Offset, count32(len(r.Data)), nil)}
	case adscodec.CmdAddNotification:
		r, _ := adscodec.ParseAddNotificationRequest(body, true)
		return []touch{one(r.Group, r.Offset, r.Length, nil)}
	case adscodec.CmdReadWrite:
	default:
		return []touch{{}}
	}
	r, _ := adscodec.ParseReadWriteRequest(body)
	var all []touch
	switch r.Group {
	case adscodec.GroupSumRead, adscodec.GroupSumReadEx, adscodec.GroupSumReadEx2, adscodec.GroupSumWrite, adscodec.GroupSumReadWrite:
		if r.Group == adscodec.GroupSumRead && r.Offset == 0 { // see sumRequest
			r.Offset = count32(len(r.Data) / 12)
		}
		_, items, _, _ := c.sumItems(r)
		for _, i := range items {
			all = append(all, one(i.Group, i.Offset, max(i.ReadLength, count32(len(i.Data))), i.Data))
		}
	case adscodec.GroupSumAddNotification:
		items, _ := adscodec.ParseSumAddNotificationRequest(r.Data, r.Offset)
		for _, i := range items {
			all = append(all, one(i.Group, i.Offset, i.Length, nil))
		}
	case adscodec.GroupSumDeleteNotification:
		all = make([]touch, r.Offset)
	default:
		all = []touch{one(r.Group, r.Offset, r.ReadLength, r.Data)}
	}
	return all
}

func (c *conn) touch(group, offset, size uint32, data []byte) touch {
	t := &c.s.table
	if r, code, ok := t.at(group, offset, size); ok {
		if code != adscodec.CodeOK || r.area != 0 {
			return touch{}
		}
		return touch{region: r}
	}
	switch group {
	case adscodec.GroupValueByHandle:
		c.handleMu.Lock()
		defer c.handleMu.Unlock()
		to := c.handles[offset]
		return touch{to.region, to.method, to.stream, to.supplied}
	case adscodec.GroupHandleByName, adscodec.GroupValueByName, adscodec.GroupInfoByName, adscodec.GroupInfoByNameEx:
		name, ok := t.nameOf(data, group == adscodec.GroupHandleByName)
		if !ok {
			break
		}
		e, _ := t.findNamed(name)
		v, _ := t.stream(name.lower)
		to := touch{region: e.region(), stream: v, supplied: t.application(name.lower)}
		if method, ok := t.callee(name.name); ok {
			to.method = method
		}
		return to
	}
	return touch{}
}

// Selection is some of the symbols of a device, for a [Scope]. It stays right when
// the program is replaced.
type Selection struct {
	s     *Server
	names []string

	mu       sync.Mutex
	of       *plc // that the rest is for, with so many symbols and others
	entries  int
	others   int
	spans    []span
	methods  map[methodKey]bool
	streams  map[*stream]bool
	supplied map[*supplied]bool
}

type span struct{ from, to uint64 } // bits

// maxSelected is how many symbols and parts one [Selection] can have.
const maxSelected = 100_000

// Select returns the symbols with these names. A name is that of a symbol, or of a part of
// one, or a method such as "Main.motor#Start", or a pattern of [adscodec.Types.Find], such
// as "Main.motors[*].speed". It fails when one of them finds nothing.
func (s *Server) Select(names ...string) (*Selection, error) {
	sel := &Selection{s: s, names: slices.Clone(names)}
	return sel, sel.check()
}

func (sel *Selection) check() error {
	sel.mu.Lock()
	defer sel.mu.Unlock()
	return sel.resolveLocked()
}

// resolveLocked finds the names in the program that the device has now. A name that finds
// nothing is the error, and the others are found all the same.
func (sel *Selection) resolveLocked() (missing error) {
	t := &sel.s.table
	t.mu.RLock()
	defer t.mu.RUnlock()
	if sel.of == t.plc && len(t.entries) == sel.entries && len(t.supplied) == sel.others {
		return nil
	}
	sel.of, sel.entries, sel.others = t.plc, len(t.entries), len(t.supplied)
	sel.spans, sel.methods, sel.streams, sel.supplied = nil, map[methodKey]bool{}, map[*stream]bool{}, map[*supplied]bool{}
	var symbols []adscodec.Symbol
	for _, name := range sel.names {
		n := len(sel.spans)
		found := false
		if strings.ContainsAny(name, "*?") {
			if symbols == nil {
				for _, e := range t.entries {
					symbols = append(symbols, e.Symbol)
				}
			}
			for v, err := range t.types.Find(symbols, name) {
				if err == nil && len(sel.spans) >= maxSelected {
					err = fmt.Errorf("more than %d symbols", maxSelected)
				}
				if err != nil {
					missing = cmp.Or(missing, fmt.Errorf("%w %q: %w", ErrSymbol, name, err))
					break
				}
				sel.add(entry{Symbol: v})
				sel.addValue(t, v.Name)
			}
			found = len(sel.spans) > n
		} else if to, _, err := t.calleeLocked(name); err == nil {
			sel.methods[to.key()] = true
			found = true
		} else {
			e, ok := t.findLocked(name)
			if ok {
				sel.add(e)
			}
			found = sel.addValue(t, name) || ok
		}
		if !found && missing == nil {
			missing = fmt.Errorf("%w %q: not found", ErrSymbol, name)
		}
	}
	sel.spans = merged(sel.spans)
	return missing
}

func (sel *Selection) add(e entry) {
	from, to := e.bits()
	sel.spans = append(sel.spans, span{from, to})
}

// addValue adds what has no bytes: a symbol of the application, and the VARIANTs in a symbol.
func (sel *Selection) addValue(t *table, name string) (found bool) {
	key := strings.ToLower(name)
	if v := t.supplied[key]; v != nil {
		sel.supplied[v], found = true, true
	}
	for _, v := range t.appendStreams(nil, name) {
		sel.streams[v] = true
	}
	return found
}

func (sel *Selection) has(to touch) bool {
	sel.mu.Lock()
	defer sel.mu.Unlock()
	_ = sel.resolveLocked() // what is not there any more is not asked for either
	if to.method != nil {
		return sel.methods[to.method.key()] || sel.covers(to.method.at)
	}
	return sel.streams[to.stream] || sel.supplied[to.supplied] || sel.covers(to.region)
}

func (sel *Selection) covers(r region) bool {
	if r.of == nil || r.of != sel.of {
		return false
	}
	from, to := r.span()
	i, _ := slices.BinarySearchFunc(sel.spans, from, func(s span, at uint64) int {
		if s.to <= at {
			return -1
		}
		return 1
	})
	return i < len(sel.spans) && sel.spans[i].from < to
}
