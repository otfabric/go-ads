// SPDX-License-Identifier: MIT

package server

import (
	"errors"
	"maps"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/otfabric/go-ads/adscodec"
)

// Program is what a PLC program shows to clients: its types, symbols and values.
type Program struct {
	Types   []adscodec.DataType // as for [Server.AddTypes]
	Symbols []adscodec.Symbol   // as for [Server.AddSymbols]
	// Writable lets clients write the symbols that are not read-only.
	Writable bool
	// Values are the start values. A symbol that has none begins with zeros.
	Values []Value
	// Set are values that go over those that were kept.
	Set []Value
	// Unreadable are symbols that clients cannot read from the first moment on, as with
	// [Server.SetUnreadable]: new ones whose values are not known yet, for one. They go over
	// the codes that were kept with a value, in this order, so a kept symbol that is here with
	// [adscodec.CodeOK] can be read again.
	Unreadable []Unreadable
}

// Replaced says what ended with the program that was replaced.
type Replaced struct {
	// Methods are the methods whose handler was taken away, because the new program does
	// not have them or has others with that name: "Main.motor#Start".
	Methods []string
	// Symbols are those of [Server.HandleSymbol] that were taken away, because the new
	// program has a symbol with that name, or another type.
	Symbols []string
	// Handles and Subscriptions of clients that ended.
	Handles, Subscriptions int
}

// Restart gives the device a program as a download and a restart do. A persistent symbol
// keeps its value when its name and type are the same. All others begin with the values of
// p. The symbol version is another one, and every connection with a client of this device
// ends: its handles and subscriptions are gone.
//
// Handlers of methods and symbols stay where the new program has the same, and [Replaced]
// has the others. So do the areas of [Server.AddArea], and what [Server.HandleRead],
// [Server.HandleChange] and [Server.Publish] have. A type is the same when its description
// is, and that of every type in it.
//
// When p is not valid, nothing changes. A request that runs meanwhile has the values from
// before or those after, and never some of both. The state of the device does not change:
// see [Server.SetState].
func (s *Server) Restart(p Program) (Replaced, error) {
	r, on, err := s.replace(p, false)
	each(on, func(c *conn) { c.lose(caused{cause: CauseApplication, error: errors.New("the device restarted")}) })
	return r, err
}

// OnlineChange gives the device a program as an online change does. Every symbol keeps its
// value when its name and type are the same, and so do its handles and subscriptions,
// wherever its bytes are now. Those of a part of a symbol, or of its address, go with the
// symbol. The other symbols begin with the values of p. Their handles are refused with
// [adscodec.CodeSymbolVersionInvalid] until the client releases them, and their
// subscriptions end with a sample without data, which tells the client.
//
// The symbol version stays, as Beckhoff documents it. A client finds out by
// TwinCAT_SystemInfoVarList._AppInfo.OnlineChangeCnt: put its new value in Set. A pointer
// of [Server.SetPointer] is set to its target again. Everything else is as for
// [Server.Restart].
func (s *Server) OnlineChange(p Program) (Replaced, error) {
	r, _, err := s.replace(p, true)
	return r, err
}

func (s *Server) replace(p Program, online bool) (Replaced, []*conn, error) {
	s.replacing.Lock()
	defer s.replacing.Unlock()
	t := &s.table
	// What does not depend on the old program is made without a lock.
	fresh := t.empty()
	if err := fresh.addTypesLocked(p.Types); err != nil {
		return Replaced{}, nil, err
	}
	if err := fresh.addListLocked(p.Symbols, p.Writable); err != nil {
		return Replaced{}, nil, err
	}
	if err := fresh.setValuesLocked(p.Values); err != nil {
		return Replaced{}, nil, err
	}

	s.swapping.Lock() // a new client has no handle until this is over
	defer s.swapping.Unlock()
	clients := s.clients()
	defer each(clients, func(c *conn) { // the ends of subscriptions are due
		select {
		case c.changed <- struct{}{}:
		default:
		}
	})
	// Nobody holds one of these while he waits for a client.
	for _, c := range clients {
		c.subMu.Lock()
		defer c.subMu.Unlock()
		c.handleMu.Lock()
		defer c.handleMu.Unlock()
	}
	t.together.Lock()
	defer t.together.Unlock()
	t.mu.Lock()
	defer t.mu.Unlock()
	m := &move{from: t.plc, to: fresh, online: online, same: map[string]bool{}, at: map[int]int{}}
	m.values()
	var r Replaced
	r.Symbols = m.supplied()
	r.Methods = m.methods(s.cfg.limits)
	if online {
		m.pointers()
	}
	if err := fresh.setValuesLocked(p.Set); err != nil {
		return Replaced{}, nil, err
	}
	for _, u := range p.Unreadable { // before streams, which changes the VARIANTs that stay
		if _, err := fresh.spansOf(u); err != nil {
			return Replaced{}, nil, err
		}
	}
	m.streams()
	for _, u := range p.Unreadable {
		_ = fresh.setUnreadableLocked(u) // it was checked
	}
	for _, c := range clients {
		r.Handles += m.handles(c)
		r.Subscriptions += m.subscriptions(c)
	}
	t.plc = fresh.plc
	if !online {
		t.version++
	}
	return r, clients, nil
}

// empty returns a table with the limits of this one, and no program in it.
func (t *table) empty() *table {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return &table{frame: t.frame, utf8: t.utf8, page: t.page, plc: &plc{streams: map[string]*stream{}}}
}

// clients returns what the connections have of this device.
func (s *Server) clients() []*conn {
	h := s.router.Load()
	if h == nil {
		h = s.host
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	var all []*conn
	for l := range h.links {
		for of, c := range l.conns {
			if of.s == s {
				all = append(all, c)
			}
		}
	}
	return all
}

// move takes what stays from one program to the next. The table of the old one is locked.
type move struct {
	from   *plc
	to     *table
	online bool
	same   map[string]bool // types that are the same in both, by name in lower case
	at     map[int]int     // the entry that a kept one is now, by its index; -1 for none
}

// sameType reports whether a type is described the same in both programs, and every type in
// it. The GUID counts: TwinCAT gives a type another one when it changes, and a description
// can have none. What a pointer points to is not in its bytes. One that neither program
// describes, and that no name tells, is not known to be the same.
func (m *move) sameType(name string) bool {
	key := strings.ToUpper(strings.TrimSpace(name))
	if same, known := m.same[key]; known {
		return same
	}
	m.same[key] = true // the types of a program are in no circle: see [adscodec.NewTypes]
	a, inOld := m.from.types.Lookup(name)
	b, inNew := m.to.types.Lookup(name)
	same := inOld == inNew
	switch {
	case strings.HasPrefix(key, "POINTER TO "), strings.HasPrefix(key, "REFERENCE TO "):
	case !inOld:
		_, err := adscodec.SizeOf(name)
		same = same && (err == nil || key == "BIT")
	default:
		same = same && reflect.DeepEqual(meaning(a), meaning(b))
		for _, part := range append(slices.Clone(a.Members), a) {
			same = same && (part.Type == "" || m.sameType(part.Type))
		}
	}
	m.same[key] = same
	return same
}

// meaning is an entry without what does not say what its bytes are.
func meaning(e adscodec.DataType) adscodec.DataType {
	e.Comment, e.Methods = "", nil
	e.Flags &^= adscodec.TypeFlagMethods
	e.Members, e.Enum = slices.Clone(e.Members), slices.Clone(e.Enum)
	for i := range e.Members {
		e.Members[i].Comment = ""
	}
	for i := range e.Enum {
		e.Enum[i].Comment = ""
	}
	return e
}

// entry returns the entry that has the name and the type of one of the old program, or
// less than 0.
func (m *move) entry(i int) int {
	if at, known := m.at[i]; known {
		return at
	}
	e := &m.from.entries[i]
	at, ok := m.to.byName[strings.ToLower(e.Name)]
	if ok {
		n := &m.to.entries[at]
		ok = strings.EqualFold(e.Type, n.Type) && e.Size == n.Size && e.DataType == n.DataType && m.sameType(e.Type)
	}
	if !ok {
		at = -1
	}
	m.at[i] = at
	return at
}

// values copies what stays, with the codes of [Server.SetUnreadable].
func (m *move) values() {
	for i := range m.from.entries {
		e := &m.from.entries[i]
		at := m.entry(i)
		if at < 0 || e.whole >= 0 && m.stays(e.whole) || !m.stays(i) {
			continue
		}
		r, n := e.region(), m.to.entries[at]
		r.of = nil
		old := table{plc: m.from}
		m.to.setLocked(n.region(), old.appendTo(nil, r))
		m.to.unreadable = m.from.appendUnreadable(m.to.unreadable, e, &n)
	}
	inOrder(m.to.unreadable)
}

// stays reports whether a symbol of the old program keeps its value.
func (m *move) stays(i int) bool {
	at := m.entry(i)
	return at >= 0 && (m.online || m.from.entries[i].Flags&m.to.entries[at].Flags&adscodec.SymbolFlagPersistent != 0)
}

// streams keeps the values of VARIANTs. A handle has the value itself, so one that goes is
// closed for writing.
func (m *move) streams() {
	for key, v := range m.from.streams {
		if m.online {
			if e, ok := m.to.findLocked(key); ok && m.to.types.IsVariant(e.Type) && m.to.types.CheckVariant(v.value) == nil {
				if now := m.to.streams[key]; now != nil {
					v.refusal = now.refusal
				} else {
					v.refusal = m.to.mayWrite(e.region())
				}
				m.to.streams[key] = v
				longer(&m.to.longest.symbol, adscodec.VariantName(key))
				continue
			}
		}
		v.refusal = adscodec.CodeSymbolVersionInvalid
	}
}

// supplied keeps the symbols of the application, and returns those that it does not keep.
func (m *move) supplied() (gone []string) {
	t := m.to
	for _, key := range slices.Sorted(maps.Keys(m.from.supplied)) {
		v := m.from.supplied[key]
		_, taken := t.findLocked(v.entry.Name)
		implied, served, err := t.impliedTypes(t.types, t.typeUpload, t.entries, v.entry.Type)
		if taken || err != nil || !m.sameType(v.entry.Type) {
			gone = append(gone, v.entry.Name)
			continue
		}
		t.implied, t.typeServed = implied, served
		t.supplyLocked(v)
	}
	return gone
}

// methods keeps the handlers of methods with the same values, and returns the others.
func (m *move) methods(limits Limits) (gone []string) {
	for _, old := range m.from.methods {
		address := old.callee.name + "#" + old.callee.method
		if _, ok := m.method(&old.callee); !ok || m.to.handleLocked(address, old.fn, limits) != nil {
			gone = append(gone, address)
		}
	}
	slices.Sort(gone)
	return gone
}

// method returns a method with the same values in the new program.
func (m *move) method(c *callee) (*callee, bool) {
	now, described, err := m.to.calleeLocked(c.name + "#" + c.method)
	if err != nil {
		return nil, false
	}
	was, err := m.from.types.Method(c.typ, c.method)
	if err != nil || !reflect.DeepEqual(was, described) {
		return nil, false
	}
	types := []string{was.ReturnType}
	for _, p := range was.Parameters {
		types = append(types, p.Type)
	}
	return &now, !slices.ContainsFunc(types, func(typ string) bool { return typ != "" && !m.sameType(typ) })
}

// pointers sets the pointers of SetPointer to where their targets are now, and to nothing
// when these are gone.
func (m *move) pointers() {
	for _, name := range slices.Sorted(maps.Keys(m.from.targets)) {
		if m.to.pointLocked(name, m.from.targets[name]) != nil {
			_ = m.to.pointLocked(name, "") // or the pointer is gone too
		}
	}
}

// region returns where the bytes of a region of the old program are now: those of the
// outermost symbol around it that stays.
func (m *move) region(r region) (region, bool) {
	if r.of != m.from {
		return r, r.of == nil // of an area
	}
	from, to := r.span()
	around := func(i int) bool {
		a, b := m.from.entries[i].bits()
		return a <= from && to <= b
	}
	first := sort.Search(len(m.from.owners), func(k int) bool { return m.from.entries[m.from.owners[k]].Offset > r.offset }) - 1
	for i := m.from.owners[max(first, 0)]; around(i); {
		if at := m.entry(i); at >= 0 {
			a, _ := m.from.entries[i].bits()
			b, _ := m.to.entries[at].bits()
			begin := b + from - a
			r.offset, r.of = uint32(begin/8), m.to.plc
			if r.mask != 0 {
				r.mask = 1 << (begin % 8)
			}
			return r, true
		}
		inner := slices.IndexFunc(m.from.parts[i], around)
		if inner < 0 {
			break
		}
		i = m.from.parts[i][inner]
	}
	return region{}, false
}

// handles gives the handles of a client the new program, and returns how many ended.
func (m *move) handles(c *conn) (ended int) {
	for handle, to := range c.handles {
		if to.gone {
			continue
		}
		ok := m.online
		switch {
		case !ok:
		case to.method != nil:
			to.method, ok = m.method(to.method)
		case to.supplied != nil:
			ok = m.to.supplied[strings.ToLower(to.supplied.entry.Name)] == to.supplied
		case to.stream != nil:
			ok = to.stream.refusal != adscodec.CodeSymbolVersionInvalid
		default:
			to.region, ok = m.region(to.region)
		}
		if !ok {
			to = target{reserved: to.reserved, gone: true}
			ended++
		}
		c.handles[handle] = to
	}
	return ended
}

// subscriptions does the same for the subscriptions. One that ends does so with its next
// sample.
func (m *move) subscriptions(c *conn) (ended int) {
	for _, sub := range c.subs {
		if sub.own != nil || sub.log != nil || sub.gone {
			continue
		}
		now, ok := m.region(sub.reg)
		if ok = ok && m.online; !ok {
			sub.gone, sub.due = true, time.Time{}
			ended++
			continue
		}
		sub.reg = now
	}
	return ended
}
