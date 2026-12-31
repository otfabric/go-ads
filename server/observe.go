// SPDX-License-Identifier: MIT

package server

import (
	"container/list"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"slices"
	"time"

	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/internal/events"
	"github.com/otfabric/go-ads/internal/transport"
	"github.com/otfabric/go-ads/secure"
)

// Cause is why a server refused or ended something, as one of a closed set: the Reason
// of an [Event] is a text for people, and can change.
type Cause int

// The causes.
const (
	CauseNone              Cause = iota
	CauseClosed                  // the server closed, or is shutting down
	CauseConnectionLimit         // [Limits].Connections
	CauseHandshakeLimit          // [Limits].Handshakes
	CauseNoRoute                 // no route for the address or the NetID, or no permission for a peer
	CauseHandshake               // TLS or the identification after it failed, or took too long
	CauseCertificate             // the certificate of the peer, or its name, is not trusted
	CauseLogin                   // a login was refused: by the application, for too many failures, or because the server takes none
	CauseFirstFrame              // nothing came in the time of [WithFirstFrameTimeout]
	CauseMalformed               // a frame broke the framing
	CauseForeignSource           // a request had another source NetID than the connection may have
	CauseTransport               // the connection failed, or the peer ended it
	CauseAuthorizer              // the [Authorizer] refused
	CauseAuthorizerFailed        // it panicked, ended its goroutine, took too long, or none was free
	CauseHandlerLimit            // [Limits].Handlers
	CauseMemoryLimit             // [Limits].Memory
	CauseClientLimit             // [Limits].Clients
	CauseHandleLimit             // [Limits].Handles
	CauseSubscriptionLimit       // [Limits].Subscriptions
	CauseRouteLimit              // the routes that logins can add
	CauseApplication             // a call of the application: [Server.ReleaseClient], [Router.Remove] and the like
	CauseFault                   // the server panicked on the connection, which it ended
	CauseEventLimit              // the events of one source that wait for the function of [WithEvents]
	causes
)

var causeNames = [causes]string{"none", "closed", "connection limit", "handshake limit", "no route", "handshake", "certificate", "login", "first frame", "malformed", "foreign source",
	"transport", "authorizer", "authorizer failed", "handler limit", "memory limit", "client limit", "handle limit", "subscription limit", "route limit", "application", "fault", "event limit"}

// String returns the name of the cause.
func (c Cause) String() string {
	if c < 0 || c >= causes {
		return fmt.Sprintf("Cause(%d)", int(c))
	}
	return causeNames[c]
}

// The classes of events, each with room of its own in the queue.
const (
	classChange  = iota // what admitted clients do: any number of them
	classRefused        // connections that were refused: any stranger can make them
	classSecurity
	classRequest // requests that were refused: as many as a client that was let in likes to send
	classes
)

// eventRoom is how many events of each class wait for the function of [WithEvents].
var eventRoom = [classes]int{classChange: 512, classRefused: 128, classSecurity: 384, classRequest: 128}

// maxRefusedEvents is how many refused connections are reported in a second. The first one
// of a source is reported beyond that, until as many sources had one: see [events.Fair].
const maxRefusedEvents = 32

// maxRequestEvents is how many refused requests of one connection are reported in a
// second.
const maxRequestEvents = 32

// sourceRoom is the most events of the class of connections that one source can have in
// the queue: an eighth of the room. maxSources is how many sources the server knows at a
// time, those with an event in the queue and those that are still to be told of.
//
// A source is what [events.Source] says of an address. The connections without an address, of programs on a
// Unix socket and of a [PeerConn], are one source together, and so are the events that
// are of no connection.
const (
	sourceRoom = 384 / 8
	maxSources = 1024
)

// ofSource is what the queue has of the events of one source, and how many more there
// were that no event has told of yet.
type ofSource struct {
	key    netip.Addr
	own    []*list.Element // its events that wait, the oldest first
	left   uint64
	listed bool // among host.owing
}

// lined is an event of the class of connections that waits for the function of the
// application. The queue has a place for it, and no more: see host.place.
type lined struct {
	e  Event
	of *ofSource
}

func (k EventKind) class() int {
	switch k {
	case ChangeDone, ChangeRefused, ChangeUnknown:
		return classChange
	case ConnectionRefused:
		return classRefused
	case RequestRefused, ForwardRefused, ProgramRefused, LimitReached:
		return classRequest
	}
	return classSecurity
}

// refusal reports that a request on the connection was refused. A client decides how
// many of these there are, so a limited number passes in a second for each connection:
// the next one has in Suppressed how many did not.
func (c *link) refusal(e Event) {
	h := c.h
	if h.events == nil {
		return
	}
	ok, suppressed := c.passes()
	if !ok {
		h.stats.requestsSuppressed.Add(1)
		return
	}
	e.Suppressed = suppressed
	h.offer(e, c.owe)
}

// passes reports whether an event of a refused request may pass now, and how many were
// left out that no event has told of.
func (c *link) passes() (bool, uint64) {
	c.refusalMu.Lock()
	defer c.refusalMu.Unlock()
	c.refusals.Most = maxRequestEvents
	ok, suppressed := c.refusals.Allow(time.Now())
	if ok {
		suppressed, c.owed = suppressed+c.owed, 0
	}
	return ok, suppressed
}

// owe keeps a number of events that were left out for the next event of the connection.
func (c *link) owe(n uint64) {
	c.refusalMu.Lock()
	defer c.refusalMu.Unlock()
	c.owed += n
}

// leftOut returns how many events of refused requests were left out and not told of, for
// the event that tells the end of the connection.
func (c *link) leftOut() uint64 {
	c.refusalMu.Lock()
	defer c.refusalMu.Unlock()
	n := c.owed + c.refusals.Left()
	c.owed = 0
	return n
}

// owe keeps a number of events of a kind that were left out for the next one of the kind.
func (h *host) owe(kind string, n uint64) {
	h.limitMu.Lock()
	defer h.limitMu.Unlock()
	if h.owed == nil {
		h.owed = map[string]uint64{}
	}
	h.owed[kind] += n
}

// owedOf returns what owe kept, and forgets it.
func (h *host) owedOf(kind string) uint64 {
	h.limitMu.Lock()
	defer h.limitMu.Unlock()
	n := h.owed[kind]
	delete(h.owed, kind)
	return n
}

// event gives an event to the queue. One that the queue does not take is counted.
func (h *host) event(e Event) { h.offer(e, nil) }

// offer is event. When the queue does not take the event, back gets the number of events
// that it stood for, itself and those in Suppressed, to keep for the next: so a number of
// events that were left out is told when an event with it is delivered, and not before.
//
// An event of the class of connections is of its source, and place says what becomes of
// it. The queue has only a place for such an event, an event without a kind, and the
// server keeps the event itself in the order of coming: so one that waits can be taken
// out for a source that has less.
func (h *host) offer(e Event, back func(n uint64)) {
	if h.events == nil {
		return
	}
	e.Time, e.Reason = time.Now(), events.Text(e.Reason)
	e.Secure.Hostname, e.Secure.Name = events.Text(e.Secure.Hostname), events.Text(e.Secure.Name)
	e.Secure.CommonName, e.Secure.SerialNumber = events.Text(e.Secure.CommonName), events.Text(e.Secure.SerialNumber)
	class := e.Kind.class()
	if class != classSecurity {
		if !h.events.Offer(class, e) && back != nil {
			back(e.Suppressed + 1)
		}
		return
	}
	if at := h.place(events.Source(e.Remote.Addr()), e); at != nil && !h.events.Offer(class, Event{}) {
		h.placeBack(at)
	}
}

// place gives an event of a source its place among those that wait, or counts it for the
// source. It returns the event when the queue has to get one more place for it.
//
// The share of a source is the room divided by the sources that have events waiting, at
// least one event and at most sourceRoom. A source that has its share gets no more: the
// event is counted, and the next one of the source that has a place has the number in
// Suppressed. A source below its share has a place also when the room is full: the
// newest event of the source that has the most waiting is taken out for it, and counted
// for that source. That is done for a source that then has no more waiting than the
// other, and for one with exactly one more only when the other had events left out and
// this one had none: so those that make many events make room for one that makes few,
// and not for each other. When no source can make room, the event is counted for its
// own source, and in the events that the class had no room for.
func (h *host) place(key netip.Addr, e Event) *list.Element {
	h.sourceMu.Lock()
	defer h.sourceMu.Unlock()
	n := e.Suppressed + 1
	w := h.sources[key]
	if w == nil {
		if len(h.sources) >= maxSources { // each with an event that waits, or still to be told of
			h.unplaced += n
			h.stats.securityFull.Add(1)
			return nil
		}
		if h.sources == nil {
			h.sources = map[netip.Addr]*ofSource{}
		}
		w = &ofSource{key: key}
		h.sources[key] = w
	}
	active := h.active
	if len(w.own) == 0 {
		active++
	}
	if len(w.own) >= min(sourceRoom, max(1, eventRoom[classSecurity]/active)) {
		h.leaveLocked(w, n)
		h.stats.sourceSuppressed.Add(1)
		return nil
	}
	taken := false
	if h.line.Len() >= eventRoom[classSecurity] {
		// The most that a source has waiting is known without looking at the sources, and
		// so is whether one can make room at all. Only then the server looks for the one,
		// at maxSources at most.
		size := sourceRoom
		for h.sizes[size] == 0 {
			size--
		}
		var most *ofSource
		if more := size - len(w.own); more > 1 || more == 1 && w.left == 0 {
			h.looked += uint64(len(h.sources))
			for _, v := range h.sources {
				if len(v.own) == size && (most == nil || v.left > most.left) {
					most = v
				}
			}
			if more == 1 && most.left == 0 {
				most = nil
			}
		}
		if most == nil {
			h.leaveLocked(w, n)
			h.stats.securityFull.Add(1)
			return nil
		}
		last := len(most.own) - 1
		out := h.line.Remove(most.own[last]).(*lined)
		most.own[last] = nil
		most.own = most.own[:last]
		h.sizedLocked(last+1, last)
		h.leaveLocked(most, out.e.Suppressed+1)
		h.stats.sourceSuppressed.Add(1)
		taken = true
	}
	e.Suppressed, w.left = e.Suppressed+w.left, 0
	at := h.line.PushBack(&lined{e, w})
	w.own = append(w.own, at)
	h.sizedLocked(len(w.own)-1, len(w.own))
	if taken {
		return nil // it has the place of the one that was taken out
	}
	return at
}

// sizedLocked keeps the numbers of sources for each number of events that wait, when a
// source had so many and has so many now.
func (h *host) sizedLocked(had, has int) {
	if had == 0 {
		h.active++
	} else {
		h.sizes[had]--
	}
	if has == 0 {
		h.active--
	} else {
		h.sizes[has]++
	}
}

// leaveLocked counts events of a source that have no place. A source without an event
// that waits is told of behind the next event that is delivered.
func (h *host) leaveLocked(w *ofSource, n uint64) {
	w.left += n
	if len(w.own) == 0 && !w.listed {
		w.listed = true
		h.owing = append(h.owing, w)
	}
}

// placeBack takes an event out again that the queue has no place for: the queue has
// ended. It is counted for its source. When the event itself has gone meanwhile, with the
// place of another one or for a source with less, that is the newest one that waits.
func (h *host) placeBack(at *list.Element) {
	h.sourceMu.Lock()
	defer h.sourceMu.Unlock()
	if !slices.Contains(at.Value.(*lined).of.own, at) {
		if at = h.line.Back(); at == nil {
			return
		}
	}
	out := h.line.Remove(at).(*lined)
	w := out.of
	had := len(w.own)
	w.own = slices.DeleteFunc(w.own, func(e *list.Element) bool { return e == at })
	h.sizedLocked(had, len(w.own))
	h.leaveLocked(w, out.e.Suppressed+1)
}

// next returns the event of the class of connections that waited longest, for the
// function of the application, and the events that tell what was left out: of its
// source, when this was its last event that waited, and of the sources that have none.
// ok is false when nothing waits.
func (h *host) next() (e Event, after []Event, ok bool) {
	h.sourceMu.Lock()
	defer h.sourceMu.Unlock()
	summary := func(of netip.Addr, n uint64) {
		s := Event{Kind: LimitReached, Time: time.Now(), Cause: CauseEventLimit, Reason: CauseEventLimit.String(), Suppressed: n}
		if of.IsValid() {
			s.Remote = netip.AddrPortFrom(of, 0)
		}
		after = append(after, s)
	}
	front := h.line.Front()
	if front == nil {
		return e, nil, false
	}
	first := h.line.Remove(front).(*lined)
	w := first.of
	w.own[0] = nil
	w.own = w.own[1:]
	if h.sizedLocked(len(w.own)+1, len(w.own)); len(w.own) == 0 {
		w.own = nil
		h.leaveLocked(w, 0) // told of below, or forgotten
	}
	for _, o := range h.owing {
		if o.listed = false; len(o.own) > 0 {
			continue // an event of it waits again, and has the number or will have it
		}
		if o.left > 0 {
			summary(o.key, o.left)
		}
		delete(h.sources, o.key)
	}
	clear(h.owing)
	h.owing = h.owing[:0]
	if h.unplaced > 0 {
		summary(netip.Addr{}, h.unplaced)
		h.unplaced = 0
	}
	return first.e, after, true
}

// deliver calls the function of the application with an event, on the goroutine of the
// queue, and with the events that tell what was left out behind it. An event without a
// kind is the place of one of the class of connections: see offer.
func (h *host) deliver(e Event) {
	if e.Kind == 0 {
		var after []Event
		var ok bool
		if e, after, ok = h.next(); !ok {
			return
		}
		for _, s := range after {
			defer h.cfg.events(s)
		}
	}
	h.cfg.events(e)
}

// WithLogger sets where a server or a router logs: its start and end, connections, and
// the failures that no caller gets, such as a function of the application that panics.
// The default is to log nothing. OBSERVABILITY.md lists the records. None has a value, a
// name of a symbol, a user, a password, a key or a frame, and none has a text that a peer
// chose.
//
// The logger is called on a goroutine of its own, through a queue of 256 records. When it
// is slow, records are dropped and counted in [Stats].LogDropped; it delays nothing.
func WithLogger(l *slog.Logger) Option {
	return func(c *config) { c.logger, c.ofHost = l, append(c.ofHost, "WithLogger") }
}

// record is a log record made of values that the server owns.
type record struct {
	level slog.Level
	msg   string
	attrs []slog.Attr
}

const (
	slogInfo  = slog.LevelInfo
	slogWarn  = slog.LevelWarn
	slogError = slog.LevelError
)

func (h *host) log(level slog.Level, msg string, attrs ...slog.Attr) {
	if h.logs != nil {
		h.logs.Put(record{level, "ads server: " + msg, attrs})
	}
}

// limited reports whether a record or event of a kind may pass now, and how many did not.
func (h *host) limited(kind string) (bool, uint64) {
	h.limitMu.Lock()
	defer h.limitMu.Unlock()
	return h.limit.Allow(kind, time.Now())
}

// warn logs something that can come often: at most once a second for each message and
// cause, with the number of those that were left out.
func (h *host) warn(level slog.Level, msg string, cause Cause, c *link, attrs ...slog.Attr) {
	if h.logs == nil {
		return
	}
	ok, suppressed := h.limited(msg + cause.String())
	if !ok {
		return
	}
	if cause != CauseNone {
		attrs = append(attrs, slog.String("cause", cause.String()))
	}
	if c != nil {
		attrs = append(attrs, slog.Uint64("conn", c.id), slog.String("remote", c.remote.String()))
	}
	if suppressed > 0 {
		attrs = append(attrs, slog.Uint64("suppressed", suppressed))
	}
	h.log(level, msg, attrs...)
}

// panicked counts a function of the application that panicked, and logs it. The value
// of the panic is not logged: it is of the application, and can hold anything.
func (h *host) panicked(callback string) {
	h.stats.panics.Add(1)
	h.warn(slogError, "callback panicked", CauseNone, nil, slog.String("callback", callback))
}

// limitReached reports a limit that refused something, at most once a second for each.
func (h *host) limitReached(cause Cause, c *link) {
	h.stats.limits.Add(1)
	if h.events == nil && h.logs == nil {
		return
	}
	ok, suppressed := h.limited("limit " + cause.String())
	if !ok {
		return
	}
	e := Event{Kind: LimitReached, Reason: cause.String()}
	attrs := []slog.Attr{slog.String("cause", cause.String())}
	if c != nil {
		e = c.eventOf(LimitReached, ams.Addr{}, cause.String())
		attrs = append(attrs, slog.Uint64("conn", c.id), slog.String("remote", c.remote.String()))
	}
	if suppressed > 0 {
		attrs = append(attrs, slog.Uint64("suppressed", suppressed))
	}
	e.Cause, e.Suppressed = cause, suppressed+h.owedOf("limit "+cause.String())
	h.offer(e, func(n uint64) { h.owe("limit "+cause.String(), n) })
	h.log(slogWarn, "limit reached", attrs...)
}

// causeOf says why a connection ended or was refused.
func causeOf(err error) Cause {
	var refusal secure.Refusal
	var known caused
	switch {
	case err == nil:
		return CauseNone
	case errors.As(err, &known):
		return known.cause
	case errors.Is(err, ErrClosed):
		return CauseClosed
	case errors.Is(err, errPanic):
		return CauseFault
	case errors.Is(err, errFirstFrame):
		return CauseFirstFrame
	case errors.Is(err, errNoRoute):
		return CauseNoRoute
	case errors.Is(err, errRouteLimit):
		return CauseRouteLimit
	case errors.As(err, &refusal) && refusal == secure.RefusedLogin:
		return CauseLogin
	case errors.As(err, &refusal) && (refusal == secure.RefusedCertificate || refusal == secure.RefusedName), errors.Is(err, secure.ErrUntrusted):
		return CauseCertificate
	case errors.Is(err, secure.ErrRefused), errors.Is(err, secure.ErrMalformed), errors.Is(err, secure.ErrNoCommonTLS):
		return CauseHandshake
	case errors.Is(err, transport.ErrFraming):
		return CauseMalformed
	}
	return CauseTransport
}

var (
	errFirstFrame = errors.New("no frame came in time")
	errNoRoute    = errors.New("no route")
	errRouteLimit = errors.New("too many routes from logins")
	errPanic      = errors.New("the server failed on a request")
)

// caused is an error with the cause that it stands for.
type caused struct {
	cause Cause
	error
	source ams.Addr // that a request claimed, when the connection ended for it
}

func (c caused) Unwrap() error { return c.error }

func (r record) write(l *slog.Logger) { l.LogAttrs(context.Background(), r.level, r.msg, r.attrs...) }

// newQueues starts the goroutines of the event function and the logger. h.mu is not
// needed: nothing else runs yet.
func (h *host) newQueues() {
	if h.cfg.events != nil {
		h.running++
		h.observers++
		h.events = events.NewShared(eventRoom[:], h.deliver, h.goroutineEnded)
	}
	if l := h.cfg.logger; l != nil {
		h.running++
		h.observers++
		h.logs = events.New(256, func(r record) { r.write(l) }, h.goroutineEnded)
	}
}
