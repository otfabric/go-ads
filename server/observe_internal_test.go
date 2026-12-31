// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"runtime"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/internal/events"
	"github.com/otfabric/go-ads/internal/transport"
	"github.com/otfabric/go-ads/secure"
)

// Every way in which a connection ends or is refused has a cause of its own.
func TestCauseOf(t *testing.T) {
	for want, err := range map[Cause]error{
		CauseNone:          nil,
		CauseClosed:        fmt.Errorf("x: %w", ErrClosed),
		CauseFirstFrame:    errFirstFrame,
		CauseNoRoute:       errNoRoute,
		CauseRouteLimit:    errRouteLimit,
		CauseLogin:         fmt.Errorf("%w: %w", secure.ErrRefused, secure.RefusedLogin),
		CauseCertificate:   fmt.Errorf("%w: %w", secure.ErrRefused, secure.RefusedCertificate),
		CauseHandshake:     secure.ErrNoCommonTLS,
		CauseMalformed:     transport.ErrFraming,
		CauseTransport:     errors.New("reset"),
		CauseForeignSource: caused{cause: CauseForeignSource, error: errors.New("x")},
	} {
		if got := causeOf(err); got != want {
			t.Errorf("%v: %v, want %v", err, got, want)
		}
	}
	if causeOf(fmt.Errorf("%w: %w", secure.ErrRefused, secure.RefusedName)) != CauseCertificate || causeOf(secure.ErrUntrusted) != CauseCertificate || causeOf(secure.ErrMalformed) != CauseHandshake {
		t.Error("the causes of a handshake")
	}
	if err := (caused{cause: CauseNoRoute, error: errNoRoute}); err.Error() != errNoRoute.Error() || !errors.Is(err, errNoRoute) {
		t.Error(err)
	}
}

// After Close nothing of the application is started any more.
func TestNoCallsAfterClose(t *testing.T) {
	calls := 0
	s := newTest(t, WithAuthorizer(func(context.Context, AccessRequest) error { calls++; return nil }))
	l := &link{h: s.host, ctx: t.Context()}
	one := questions{asked: []AccessRequest{{}}}
	if r := l.rule(one, nil); r.code != adscodec.CodeOK || !r.asked {
		t.Fatal(r.code)
	}
	_ = s.Close()
	if r := l.rule(one, nil); r.code != adscodec.CodeAccessDenied || calls != 1 {
		t.Error(r.code, calls)
	}
	if s.goApplication(nil, func() { calls++ }) {
		t.Error("it began")
	}
	<-s.Done()
	if st := s.Stats(); calls != 1 || st.Unauthorized != 1 || st.AuthorizerFailed != 1 || st.Authorizers != 0 {
		t.Errorf("%d calls, %+v", calls, st)
	}
}

// A device that left its router gives no handles to the connections that it had.
func TestHandleOfDeviceThatLeft(t *testing.T) {
	s := newTest(t)
	c := newConn(&link{h: s.host, frame: s.cfg.limits.FrameData, ctx: t.Context()}, s, ams.Addr{})
	c.handles = nil
	out, done := c.readWriteOwn(adscodec.ReadWriteRequest{Group: adscodec.GroupHandleByName, ReadLength: 4, Data: []byte("x\x00")})
	if !done || out.code != adscodec.CodeNoMoreHandles || s.Stats().LimitsReached != 0 {
		t.Errorf("%+v, %t", out, done)
	}
}

// A request that cannot be read, and one that nothing can be asked about, is refused
// without a question, whatever it is for.
func TestRuleOfUnreadable(t *testing.T) {
	calls := 0
	s := newTest(t, WithAuthorizer(func(context.Context, AccessRequest) error { calls++; return nil }))
	l := &link{h: s.host, ctx: t.Context()}
	h := ams.Header{Target: ams.Addr{Port: 851}, Command: adscodec.CmdRead, InvokeID: 4}
	for want, err := range map[adscodec.ReturnCode]error{
		adscodec.CodeInvalidSize: adscodec.ErrMalformed, adscodec.CodeServiceNotSupported: errCommand, adscodec.CodeAccessDenied: errInside,
	} {
		if r := l.rule(questionsApart(h, nil, err, 3), nil); r.code != want || r.asked {
			t.Errorf("%v: %+v", err, r)
		}
	}
	if qs := questionsApart(h, nil, errSumItems, 3); qs.code != adscodec.CodeInvalidSize || qs.malformed {
		t.Errorf("%+v", qs)
	}
	if r := l.rule(questionsApart(h, nil, nil, 3), nil); r.code != adscodec.CodeInvalidSize {
		t.Errorf("nothing taken apart: %+v", r)
	}
	if r := l.rule(questions{}, nil); r.code != adscodec.CodeAccessDenied || r.asked || calls != 0 {
		t.Errorf("no question: %+v, %d calls", r, calls)
	}
}

// A panic on the goroutine that sends the samples ends its connection, and is counted.
func TestNotifierPanics(t *testing.T) {
	r, l, _ := testRouter(t)
	c := newConn(l, newTest(t), ams.Addr{})
	c.subs[1] = &subscription{conn: c, handle: 1, started: true, own: func() []byte { panic("a value") }}
	c.notify()
	if st := r.Stats(); st.Panics != 1 || l.ctx.Err() == nil {
		t.Errorf("%+v, %v", st, l.ctx.Err())
	}
}

// A sum whose items were not all decided has none that is carried out.
func TestVerdictOfUndecidedItems(t *testing.T) {
	s := newTest(t, WithAuthorizer(func(context.Context, AccessRequest) error { return nil }))
	c := newConn(&link{h: s.host, ctx: t.Context()}, s, ams.Addr{})
	ok, no := adscodec.CodeOK, adscodec.CodeAccessDenied
	if c.verdict(nil, 0, 2) != no || c.verdict([]adscodec.ReturnCode{ok}, 0, 2) != no || c.verdict([]adscodec.ReturnCode{ok, no}, 0, 2) != ok || c.verdict([]adscodec.ReturnCode{ok, no}, 1, 2) != no {
		t.Error("with an authorizer")
	}
	if c := newConn(&link{h: newTest(t).host, ctx: t.Context()}, s, ams.Addr{}); c.verdict(nil, 0, 2) != ok {
		t.Error("without one")
	}
}

// An event that the queue does not take, of a source that has others in it, is told with
// the last of those: its number is not lost with it.
func TestEventNotTakenIsToldLater(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		var got []Event
		gate := make(chan struct{})
		s, err := New(ams.Addr{Port: 851}, WithEvents(func(e Event) {
			<-gate
			mu.Lock()
			defer mu.Unlock()
			got = append(got, e)
		}))
		if err != nil {
			t.Fatal(err)
		}
		h := s.host
		from := netip.MustParseAddrPort("192.0.2.50:1")
		for range 3 {
			h.event(Event{Kind: ConnectionAccepted, Remote: from})
		}
		synctest.Wait() // the function has the first one, and two wait
		_ = s.Close()   // the queue takes nothing more, and gives what it has
		synctest.Wait()
		h.event(Event{Kind: ConnectionClosed, Remote: from, Suppressed: 4})
		h.event(Event{Kind: ConnectionClosed, Remote: netip.MustParseAddrPort("192.0.2.51:1")}) // of a source with nothing in the queue
		close(gate)
		<-s.Done()
		synctest.Wait()
		mu.Lock()
		defer mu.Unlock()
		told := map[netip.Addr]uint64{}
		for _, e := range got {
			if e.Kind == LimitReached && e.Cause == CauseEventLimit {
				told[e.Remote.Addr()] += e.Suppressed
			}
		}
		// The event and the four that it stood for; and the one of the other source, which
		// is told with its address too.
		if len(got) != 5 || told[from.Addr()] != 5 || told[netip.MustParseAddr("192.0.2.51")] != 1 || len(told) != 2 || h.events.Dropped(classSecurity) != 2 {
			t.Errorf("%d events, told of %v, %d dropped", len(got), told, h.events.Dropped(classSecurity))
		}
	})
}

// Whatever many goroutines offer while the function of the application is slow, stops
// and goes on, and while the server closes: each event is delivered or told of in the
// number of another, once. For a source, what was delivered and told with its address
// is never more than what it had, and the rest is told without an address or still kept.
func TestEveryEventIsToldOnce(t *testing.T) {
	type count struct{ delivered, told uint64 }
	var mu sync.Mutex
	got, noAddress, hold := map[netip.Addr]*count{}, uint64(0), make(chan struct{}, 1)
	s, err := New(ams.Addr{Port: 851}, WithEvents(func(e Event) {
		hold <- struct{}{} // a place that the test takes away at times
		<-hold
		mu.Lock()
		defer mu.Unlock()
		source := e.Remote.Addr()
		c := got[source]
		if c == nil {
			c = new(count)
			got[source] = c
		}
		switch {
		case e.Kind != LimitReached:
			c.delivered++
			c.told += e.Suppressed
		case source.IsValid():
			c.told += e.Suppressed
		default:
			noAddress += e.Suppressed
		}
	}))
	if err != nil {
		t.Fatal(err)
	}
	h := s.host
	const sources, each = 13, 3000 // more sources than have room together: 8 times 48 places
	offered := make([]uint64, sources)
	address := func(i int) netip.AddrPort {
		if i == 0 {
			return netip.AddrPort{} // programs and peers without one
		}
		return netip.AddrPortFrom(netip.AddrFrom4([4]byte{10, 0, 0, byte(i)}), uint16(i))
	}
	offer := func(i, part, from, to int) {
		n := uint64(0)
		for j := from; j < to; j++ {
			e := Event{Kind: []EventKind{ConnectionAccepted, ConnectionClosed, RouteAdded, RouteForgotten}[j%4], Remote: address(i), Suppressed: uint64((j + part) % 3)}
			n += 1 + e.Suppressed
			h.event(e)
			if j%64 == 0 {
				runtime.Gosched()
			}
		}
		mu.Lock()
		defer mu.Unlock()
		offered[i] += n
	}
	all := func(from, to int) *sync.WaitGroup {
		var offering sync.WaitGroup
		for i := range sources {
			for part := range 2 { // two goroutines for each source
				offering.Go(func() { offer(i, part, from, to) })
			}
		}
		return &offering
	}
	// The function does not return. One source alone fills its share; then all of them
	// fill the room, where a source may find no room before its share is full.
	hold <- struct{}{}
	offer(1, 0, 0, 2*sourceRoom+2)
	if st := s.Stats(); st.SourceEventsUnlisted == 0 || st.SecurityEventsDropped != 0 {
		t.Errorf("the share of one source was not full: %d without a place, %d without room", st.SourceEventsUnlisted, st.SecurityEventsDropped)
	}
	all(2*sourceRoom+2, each/2).Wait()
	h.sourceMu.Lock()
	waits, with := h.line.Len(), h.active
	h.sourceMu.Unlock()
	if waits != eventRoom[classSecurity] || with != sources {
		t.Errorf("the room was not full, or not of all sources: %d events of %d sources wait", waits, with)
	}
	// It goes on, and stops again and again, while more is offered.
	<-hold
	offering := all(each/2, each)
	for range 200 {
		hold <- struct{}{}
		runtime.Gosched()
		<-hold
		runtime.Gosched()
	}
	_ = s.Close() // the queue gives what it has, and takes no more
	offering.Wait()
	<-s.Done()
	all(each, each+3).Wait() // for a queue that has ended
	mu.Lock()
	defer mu.Unlock()
	h.sourceMu.Lock()
	defer h.sourceMu.Unlock()
	kept := h.unplaced
	if h.active != 0 || h.line.Len() != 0 || h.sizes != [sourceRoom + 1]int{} {
		t.Errorf("after the end %d sources have events in line, %d events: %v", h.active, h.line.Len(), h.sizes)
	}
	for source, w := range h.sources {
		kept += w.left
		if len(w.own) != 0 {
			t.Errorf("%v: %d events wait after the end", source, len(w.own))
		}
	}
	total, accounted := uint64(0), noAddress+kept
	for i := range sources {
		c := got[address(i).Addr()]
		if c == nil {
			c = new(count)
		}
		total += offered[i]
		accounted += c.delivered + c.told
		if c.delivered+c.told > offered[i] {
			t.Errorf("source %d: %d delivered and %d told, of %d", i, c.delivered, c.told, offered[i])
		}
	}
	if accounted != total {
		t.Errorf("%d events were offered, and %d are delivered, told or kept (%d kept, %d told without an address)", total, accounted, kept, noAddress)
	}
	if kept == 0 {
		t.Error("nothing was kept of the events for a queue that has ended")
	}
}

// flooded is a server whose function for events has the first event and does not return
// until open is called, so that what is offered meanwhile waits or is counted. told
// returns, for each source, the events that the function got and those that an event
// told of with the address of the source.
func flooded(t *testing.T) (h *host, open func(), told func() map[netip.Addr][2]uint64) {
	t.Helper()
	var mu sync.Mutex
	got := map[netip.Addr][2]uint64{}
	gate := make(chan struct{})
	s, err := New(ams.Addr{Port: 851}, WithEvents(func(e Event) {
		<-gate
		mu.Lock()
		defer mu.Unlock()
		n := got[e.Remote.Addr()]
		if e.Kind != LimitReached {
			n[0]++
		}
		n[1] += e.Suppressed
		got[e.Remote.Addr()] = n
	}))
	if err != nil {
		t.Fatal(err)
	}
	s.event(Event{Kind: ConnectionAccepted, Remote: netip.MustParseAddrPort("192.0.2.1:1")})
	synctest.Wait() // the function has it
	return s.host, func() { close(gate); _ = s.Close(); <-s.Done(); synctest.Wait() }, func() map[netip.Addr][2]uint64 {
		mu.Lock()
		defer mu.Unlock()
		return got
	}
}

// A source that makes few events has them told while others make as many as they can,
// however many those are: as many of its events as its share of the room has, which is
// the room divided by the sources with events in it and one at least, reach the function,
// and the others are counted and told of with its own address. A source is an IPv4
// address or the 64 bits of an IPv6 network, so the addresses of one host are one.
func TestQuietSourceIsToldWhileOthersFlood(t *testing.T) {
	v4 := func(i int) netip.Addr { return netip.AddrFrom4([4]byte{10, 1, byte(i >> 8), byte(i)}) }
	network := func(i int) netip.Addr {
		return netip.AddrFrom16([16]byte{0x20, 0x01, 0x0d, 0xb8, 0, 1, byte(i >> 8), byte(i), 0, 0, 0, 0, 0, 0, 0, 1})
	}
	host := func(i int) netip.Addr { // addresses of one network
		return netip.AddrFrom16([16]byte{0x20, 0x01, 0x0d, 0xb8, 0, 2, 0, 0, 0, 0, 0, 0, 0, 1, byte(i >> 8), byte(i)})
	}
	const each, quiet = 200, 10
	for name, x := range map[string]struct {
		flooding  int
		address   func(int) netip.Addr
		victim    netip.Addr
		delivered uint64 // of the events of the quiet source, at least
	}{
		"8 IPv4 addresses":             {8, v4, netip.MustParseAddr("192.0.2.9"), quiet},
		"48 IPv4 addresses":            {48, v4, netip.MustParseAddr("192.0.2.9"), 384 / 49},
		"384 IPv4 addresses":           {384, v4, netip.MustParseAddr("192.0.2.9"), 1},
		"8 IPv6 networks":              {8, network, netip.MustParseAddr("2001:db8:9::9"), quiet},
		"48 IPv6 networks":             {48, network, netip.MustParseAddr("2001:db8:9::9"), 384 / 49},
		"384 IPv6 networks":            {384, network, netip.MustParseAddr("2001:db8:9::9"), 1},
		"8 addresses of one host":      {8, host, netip.MustParseAddr("2001:db8:9::9"), quiet},
		"384 addresses of one host":    {384, host, netip.MustParseAddr("2001:db8:9::9"), quiet},
		"the quiet one is IPv4":        {48, network, netip.MustParseAddr("192.0.2.9"), 384 / 49},
		"the quiet one is a neighbour": {8, host, netip.MustParseAddr("2001:db8:2:1::1"), quiet}, // the next network
	} {
		synctest.Test(t, func(t *testing.T) {
			h, open, told := flooded(t)
			flood := func() {
				for range each {
					for i := range x.flooding {
						h.event(Event{Kind: ConnectionAccepted, Remote: netip.AddrPortFrom(x.address(i), 5000)})
					}
				}
			}
			flood()
			for i := range quiet {
				h.event(Event{Kind: []EventKind{ConnectionAccepted, ConnectionClosed}[i%2], Remote: netip.AddrPortFrom(x.victim, 6000)})
			}
			flood()
			h.sourceMu.Lock()
			waits, known := h.line.Len(), len(h.sources)
			h.sourceMu.Unlock()
			if waits > eventRoom[classSecurity] || waits < sourceRoom || known > maxSources {
				t.Errorf("%s: %d events wait, of %d sources", name, waits, known)
			}
			open()
			all := told()
			of := all[events.Source(x.victim)]
			if x.victim.Is4() { // its events have its address, and so has what tells of the others
				of = all[x.victim]
			} else {
				of[0], of[1] = all[x.victim][0], all[x.victim][1]+all[events.Source(x.victim)][1]
			}
			if of[0] < x.delivered || of[0]+of[1] != quiet {
				t.Errorf("%s: %d events of the quiet source reached the function and %d were told of with its address, want %d at least and %d together", name, of[0], of[1], x.delivered, quiet)
			}
			total, offered := uint64(0), uint64(1+2*each*x.flooding+quiet)
			for _, n := range all {
				total += n[0] + n[1]
			}
			if none := all[netip.Addr{}]; total != offered || none != [2]uint64{} {
				t.Errorf("%s: %d events were offered, and %d reached the function or were told of; %v without an address", name, offered, total, none)
			}
		})
	}
}

// Refused handshakes have a class of their own, and the routes of logins are events of
// the address that logged in: an address that makes either as fast as it can takes no
// place of the events of another address.
func TestRefusalAndLoginChurnLeaveRoom(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, open, told := flooded(t)
		churn, victim := netip.MustParseAddrPort("198.51.100.7:4000"), netip.MustParseAddrPort("192.0.2.9:6000")
		const rounds, quiet = 3000, 10
		for i := range rounds {
			h.refused(Event{ConnID: uint64(i), Remote: churn, Cause: CauseCertificate, Reason: "no"})
			for _, kind := range []EventKind{RouteAdded, ConnectionAccepted, ConnectionClosed, RouteForgotten} {
				h.event(Event{Kind: kind, Remote: churn})
			}
			if i == rounds/2 {
				for range quiet {
					h.event(Event{Kind: ConnectionAccepted, Remote: victim})
				}
			}
		}
		st := h.Stats()
		open()
		all := told()
		if of := all[victim.Addr()]; of != [2]uint64{quiet, 0} {
			t.Errorf("%d events of the other address reached the function, and %d were told of; want all %d", of[0], of[1], quiet)
		}
		// Of the one that churns: its share of the class of connections, the refusals that
		// the second let through, and the rest counted.
		of := all[churn.Addr()]
		if of[0] > sourceRoom+maxRefusedEvents || of[0] < sourceRoom || st.Refused != rounds || st.SourceEventsUnlisted != 4*rounds-sourceRoom {
			t.Errorf("%d events of the address that churns reached the function; %d refused, %d without a place", of[0], st.Refused, st.SourceEventsUnlisted)
		}
	})
}

// The addresses of one IPv6 network share the places for decisions of one source, as they
// share its events: a host has all of them. IPv4 addresses are a source each.
func TestSourceIsAddressOrNetwork(t *testing.T) {
	for a, want := range map[string]string{
		"192.0.2.7": "192.0.2.7", "::ffff:192.0.2.7": "192.0.2.7", "2001:db8:1:2:3:4:5:6": "2001:db8:1:2::", "2001:db8:1:2::1": "2001:db8:1:2::",
		"2001:db8:1:3::1": "2001:db8:1:3::", "fe80::1%eth0": "fe80::", "::1": "::",
	} {
		if got := events.Source(netip.MustParseAddr(a)); got != netip.MustParseAddr(want) {
			t.Errorf("%s: %v, want %s", a, got, want)
		}
	}
	if events.Source(netip.Addr{}).IsValid() {
		t.Error("no address is a source with one")
	}
	s := newTest(t, WithAuthorizer(func(context.Context, AccessRequest) error { return nil }))
	h := s.host
	var give []func()
	for i, remote := range []string{"[2001:db8:1:2::1]:1", "[2001:db8:1:2::2]:1", "[2001:db8:1:2:ffff::3]:1", "[2001:db8:1:3::1]:1", "192.0.2.7:1", "192.0.2.8:1"} {
		c := &link{h: h, remote: netip.MustParseAddrPort(remote), ctx: t.Context()}
		g, ok := c.place(t.Context())
		if !ok {
			t.Fatal(remote)
		}
		give = append(give, g)
		if want := []int{1, 1, 1, 2, 3, 4}[i]; h.DecisionAddresses() != want {
			t.Errorf("%s: %d sources have places, want %d", remote, h.DecisionAddresses(), want)
		}
	}
	for _, g := range give {
		g()
	}
	if h.DecisionAddresses() != 0 {
		t.Error("places are left")
	}
}

// A limit that refused something when the queue had no room is told of by the next event
// of the same limit.
func TestLimitsWithoutRoomAreToldLater(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gate, got := make(chan struct{}), make(chan Event, 200)
		s, err := New(ams.Addr{Port: 851}, WithEvents(func(e Event) {
			<-gate
			got <- e
		}))
		if err != nil {
			t.Fatal(err)
		}
		reach := func(cause Cause) {
			s.limitReached(cause, nil)
			synctest.Wait()
			time.Sleep(time.Second) // each limit has one event in a second
		}
		room := 1 + eventRoom[classRequest] // one is with the function
		for range room + 3 {
			reach(CauseMemoryLimit)
		}
		close(gate)
		synctest.Wait()
		if len(got) != room {
			t.Fatalf("%d events, want %d", len(got), room)
		}
		for range room {
			if e := <-got; e.Suppressed != 0 {
				t.Errorf("%+v", e)
			}
		}
		for _, tt := range []struct {
			cause Cause
			told  uint64
		}{{CauseRouteLimit, 0}, {CauseMemoryLimit, 3}, {CauseMemoryLimit, 0}} {
			reach(tt.cause)
			if e := <-got; e.Kind != LimitReached || e.Cause != tt.cause || e.Suppressed != tt.told {
				t.Errorf("%+v, want %d told", e, tt.told)
			}
		}
		_ = s.Close()
		<-s.Done()
	})
}

// Two events have their place in the order of coming, and the queue ends before it has the
// place of the first one. The place of the second gives the first, and then the second is
// the one that is taken out: it is counted, and neither waits nor is counted twice.
func TestPlaceBackOfAnEventThatHasGone(t *testing.T) {
	h := newTest(t).host
	one, other := netip.MustParseAddr("192.0.2.61"), netip.MustParseAddr("192.0.2.62")
	first := h.place(one, Event{Kind: ConnectionAccepted, Remote: netip.AddrPortFrom(one, 1)})
	second := h.place(other, Event{Kind: ConnectionAccepted, Remote: netip.AddrPortFrom(other, 1), Suppressed: 6})
	if e, _, ok := h.next(); !ok || e.Remote.Addr() != one {
		t.Fatalf("%+v, %t", e, ok)
	}
	h.placeBack(first)
	if h.line.Len() != 0 || h.active != 0 || h.sources[one] != nil || h.sources[other] == nil || h.sources[other].left != 7 {
		t.Errorf("%d events of %d sources wait: %+v", h.line.Len(), h.active, h.sources)
	}
	h.placeBack(second) // nothing waits any more
	if h.line.Len() != 0 || h.active != 0 || h.sources[other].left != 7 {
		t.Errorf("%d events of %d sources wait: %+v", h.line.Len(), h.active, h.sources)
	}
}

// Only a router that forwards needs to know the handles in a request about files: at a
// program of its own, each client is known by its address.
func TestUndescribedFilesAtAProgram(t *testing.T) {
	body := adscodec.ReadRequest{Group: 124, Offset: 1, Length: 4}.Append(nil)
	h := ams.Header{Target: ams.Addr{Port: adscodec.PortSystemService}, Command: adscodec.CmdRead, Length: uint32(len(body))}
	q, err := takeApart(h, body, 1)
	if err != nil || !errors.Is(q.known(), errFiles) {
		t.Fatal(err)
	}
	if qs := questionsApart(h, q, err, len(body)); qs.code != adscodec.CodeOK || len(qs.asked) != 1 || qs.asked[0].Operation != OperationFile {
		t.Errorf("%+v", qs)
	}
}

// A source whose connections are refused all the time does not hide that those of others
// are refused, and no refusal is missing in the numbers.
func TestRefusalsOfOthersAreTold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, open, told := flooded(t)
		refuse := func(address string, n int) {
			for range n {
				h.refused(Event{Remote: netip.MustParseAddrPort(address), Cause: CauseNoRoute, Reason: "no"})
			}
		}
		refuse("[2001:db8::1]:1", 100)
		refuse("[2001:db8::2]:1", 100) // of the same network: one source
		refuse("192.0.2.9:1", 3)
		refuse("192.0.2.10:1", 1)
		if st := h.Stats(); st.Refused != 204 || st.RefusedUnlisted != 204-maxRefusedEvents-2 || st.RefusedEventsDropped != 0 {
			t.Errorf("%+v", st)
		}
		time.Sleep(time.Second)
		refuse("192.0.2.11:1", 1)
		open()
		all := told()
		for address, want := range map[string][2]uint64{
			"2001:db8::1": {maxRefusedEvents, 0}, "2001:db8::2": {}, "192.0.2.9": {1, 200 - maxRefusedEvents}, "192.0.2.10": {1, 2}, "192.0.2.11": {1, 0},
		} {
			if got := all[netip.MustParseAddr(address)]; got != want {
				t.Errorf("%s: %d events that tell of %d more, want %v", address, got[0], got[1], want)
			}
		}
	})
}
