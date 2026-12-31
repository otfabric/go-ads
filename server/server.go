// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
)

// Errors of this package; test for them with errors.Is.
var (
	// ErrClosed reports use after Close.
	ErrClosed = errors.New("ads: server closed")
	// ErrSymbol reports a symbol that cannot be added, or does not exist.
	ErrSymbol = errors.New("ads: symbol")
	// ErrType reports a type that cannot be added.
	ErrType = errors.New("ads: type")
)

// Server is one ADS device, with a listener of its own or in a [Router]. Its
// methods may be called from any goroutine, handlers included, except Wait.
//
// In a Router, Serve and ListenAndServe fail, and Close, Done and Stats are not
// about the connections of the router: use those of the Router.
type Server struct {
	*host // the network side, not used while the server is in a Router
	addr  ams.Addr

	router    atomic.Pointer[host] // that it is in; nil without
	replacing sync.Mutex           // one Restart or OnlineChange at a time
	// A client holds it from looking a symbol up until its handle or subscription is there.
	swapping sync.RWMutex

	faults  atomic.Pointer[func(FaultRequest) (Fault, bool)]
	holding atomic.Pointer[func() bool] // see HoldSamples
	delayed atomic.Int32                // answers of [FaultDelay]
	asks    atomic.Pointer[WriteHandler]

	state atomic.Uint32 // ADS state in the low half, device state in the high one

	deviceMu sync.Mutex
	groups   map[uint32]group
	control  Handler
	shutDown Handler // for the control commands with that state
	log      logger
	files    *served

	published map[[2]uint32][]byte // for subscriptions; by index group and offset
	axes      map[uint32]axis      // of ServeNC; by ID

	table table
}

type group struct {
	read, change Handler
	service      string                                // that it belongs to; empty for a group of the application
	looks        func(offset uint32, data []byte) bool // see [service]
}

// New returns a server for the device at addr. It has the ADS state Run.
func New(addr ams.Addr, opts ...Option) (*Server, error) {
	h, err := newHost(opts)
	if err != nil {
		return nil, err
	}
	s := &Server{host: h, addr: addr, groups: map[uint32]group{}}
	s.table.plc = &plc{}
	s.table.frame, s.table.utf8, s.table.page, s.table.probe = h.cfg.limits.FrameData, h.cfg.utf8, h.cfg.page, h.at
	h.devices[addr] = s
	s.SetState(adscodec.DeviceState{ADS: adscodec.StateRun})
	return s, nil
}

// Addr returns the AMS address of the device.
func (s *Server) Addr() ams.Addr { return s.addr }

// SetState sets what ReadState answers. Clients that subscribed to the state get it.
func (s *Server) SetState(st adscodec.DeviceState) {
	s.state.Store(uint32(st.ADS) | uint32(st.Device)<<16)
}

// State returns what ReadState answers.
func (s *Server) State() adscodec.DeviceState {
	v := s.state.Load()
	return adscodec.DeviceState{ADS: adscodec.State(v & 0xFFFF), Device: uint16(v >> 16)}
}

// HandleRead sets the handler for reads of an index group. It must not change
// the device: a client that may only read reaches it.
func (s *Server) HandleRead(indexGroup uint32, h Handler) error {
	return s.setGroup(indexGroup, func(g *group) { g.read = h })
}

// HandleChange sets the handler for Write and ReadWrite requests of an index
// group. Without one they are refused.
func (s *Server) HandleChange(indexGroup uint32, h Handler) error {
	return s.setGroup(indexGroup, func(g *group) { g.change = h })
}

// HandleSymbol adds a symbol whose value the application gives, and which has no bytes in
// the memory: a property of a function block ("Main.pump.speed"), the element of an
// oversampling array that stands for the samples ("Main.samples[T4]"), or any other. typ
// has a size, as in [Server.AddTypes]. Clients find it by name and use it by name or handle,
// not by address and not in a subscription; it is not in the symbol table. A handle that is
// open when the symbol is removed keeps it.
//
// read returns the bytes of the type, and change gets them. Without one of them, that is
// refused with [adscodec.CodeInvalidAccess]. Without both, the symbol is removed. They run
// as those of [Server.HandleRead] and [Server.HandleChange] do.
func (s *Server) HandleSymbol(name, typ string, read, change Handler) error {
	t := &s.table
	fail := func(why string) error { return fmt.Errorf("%w %q: %s", ErrSymbol, name, why) }
	key := strings.ToLower(name)
	t.mu.Lock()
	defer t.mu.Unlock()
	if read == nil && change == nil {
		delete(t.supplied, key)
		t.implied, t.typeServed, _ = t.impliedTypes(t.types, t.typeUpload, t.entries) // fewer, so they fit
		return nil
	}
	if name == "" || strings.ContainsAny(name, reserved) {
		return fail("invalid name")
	}
	if _, ok := t.findLocked(name); ok {
		return fail("exists")
	}
	size, id, flags, err := describe(t.types, typ)
	if err != nil {
		return fail(err.Error())
	}
	if size <= 0 || size > t.frame/2 {
		return fail(fmt.Sprintf("size %d", size))
	}
	if change == nil {
		flags |= adscodec.SymbolFlagReadOnly
	}
	e := entry{Symbol: adscodec.Symbol{Name: name, Type: typ, Group: adscodec.GroupProperty, Size: uint32(size), DataType: id, Flags: flags}, writable: change != nil, whole: -1}
	if _, err := t.page.AppendSymbol(nil, e.Symbol); err != nil {
		return fail(err.Error())
	}
	implied, served, err := t.impliedTypes(t.types, t.typeUpload, t.entries, typ)
	if err != nil {
		return fail(err.Error())
	}
	t.implied, t.typeServed = implied, served
	v := &supplied{entry: e}
	if read != nil {
		v.read = func(ctx context.Context, r Request) ([]byte, error) {
			b, err := read(ctx, r)
			if err == nil && len(b) != size {
				return nil, adscodec.CodeDeviceError
			}
			return b[:min(len(b), r.ReadLength)], err
		}
	}
	if change != nil {
		v.change = func(ctx context.Context, r Request) ([]byte, error) {
			if len(r.Data) != size {
				return nil, adscodec.CodeInvalidSize
			}
			_, err := change(ctx, r)
			return nil, err
		}
	}
	t.supplyLocked(v)
	return nil
}

func (t *table) supplyLocked(v *supplied) {
	if t.supplied == nil {
		t.supplied = map[string]*supplied{}
	}
	key := strings.ToLower(v.entry.Name)
	t.supplied[key] = v
	longer(&t.longest.symbol, v.entry.Name)
	longer(&t.longest.supplied, v.entry.Name)
	t.beginsLocked(key)
}

// jsonGroup reports whether an index group is one of JSON. Beckhoff does not document enough
// for the server to answer them itself, so they are for handlers.
func jsonGroup(id uint32) bool { return id >= adscodec.GroupJSON && id <= adscodec.GroupJSONLength }

// maxPublished is how many addresses a server can publish. Nothing removes one.
const maxPublished = 1 << 16

// Publish gives the value that clients subscribed to an address of the application get,
// in an index group that [Server.HandleRead] could have. Without it, a subscription there is
// refused. The first call makes the address, and data has the same size in each later one.
//
// The server samples the value with the cycle of each subscription, as TwinCAT does: a
// client gets the newest, and not each. Reads and writes of the address go to the handlers
// as before, so a handler for reads has to return the same value.
func (s *Server) Publish(indexGroup, indexOffset uint32, data []byte) error {
	fail := func(why string) error { return fmt.Errorf("ads: publish %#x:%#x: %s", indexGroup, indexOffset, why) }
	if len(data) == 0 || len(data)+adscodec.NotificationOverhead > s.table.frame {
		return fail(fmt.Sprintf("size %d", len(data)))
	}
	if err := s.setGroup(indexGroup, func(*group) {}); err != nil {
		return err
	}
	data = slices.Clone(data)
	s.deviceMu.Lock()
	defer s.deviceMu.Unlock()
	at := [2]uint32{indexGroup, indexOffset}
	old, ok := s.published[at]
	switch {
	case ok && len(old) != len(data):
		return fail(fmt.Sprintf("size %d, was %d", len(data), len(old)))
	case !ok && len(s.published) == maxPublished:
		return fail("too many addresses")
	case s.published == nil:
		s.published = map[[2]uint32][]byte{}
	}
	s.published[at] = data
	return nil
}

func (s *Server) publishedAt(group, offset uint32) []byte {
	s.deviceMu.Lock()
	defer s.deviceMu.Unlock()
	if b := s.axisAt(group, offset); b != nil {
		return b
	}
	return s.published[[2]uint32{group, offset}] // never changed, only replaced
}

func (s *Server) setGroup(id uint32, set func(*group)) error {
	imageCommand := id == adscodec.GroupInputClear || id == adscodec.GroupOutputClear || id == adscodec.GroupImageExchange || id == adscodec.GroupImageWatchdog
	kind, inArea := areaOf(id)
	if inArea && kind == 0 || id >= 0xF000 && id <= 0xFFFF && !imageCommand && !jsonGroup(id) {
		return fmt.Errorf("ads: index group %#x belongs to the server", id)
	}
	s.deviceMu.Lock()
	defer s.deviceMu.Unlock()
	if s.files != nil && fileGroup(id) {
		return fmt.Errorf("ads: index group %d is one of the files", id)
	}
	if inArea {
		if _, taken := s.table.areaSize(areaKinds[kind].size); taken {
			return fmt.Errorf("ads: index group %#x is that of an area", id)
		}
	}
	g := s.groups[id]
	if g.service != "" {
		return fmt.Errorf("ads: index group %#x is one of the %s", id, g.service)
	}
	set(&g)
	s.groups[id] = g
	return nil
}

// HandleControl sets the handler for WriteControl requests. Without one they
// are refused. The server does not change its state: the handler calls
// SetState if it wants to.
func (s *Server) HandleControl(h Handler) {
	s.deviceMu.Lock()
	defer s.deviceMu.Unlock()
	s.control = h
}

func (s *Server) group(id uint32) group {
	s.deviceMu.Lock()
	defer s.deviceMu.Unlock()
	return s.groups[id]
}

func (s *Server) servedFiles() *served {
	s.deviceMu.Lock()
	defer s.deviceMu.Unlock()
	return s.files
}

// filesOf returns the files when a request to the index group goes to them, and nil when
// it goes elsewhere.
func (s *Server) filesOf(id uint32) *served {
	s.deviceMu.Lock()
	defer s.deviceMu.Unlock()
	return s.filesLocked(id)
}

func (s *Server) filesLocked(id uint32) *served {
	if !fileGroup(id) {
		return nil
	}
	return s.files
}

// changes is what a request is that changes something through a service of the system,
// by the name of the service. A service that is not here changes as any write does.
var changes = map[string]Operation{"routes": OperationRoute}

// does returns what a request to an index group is by who carries it out: the files, or
// a service of the system that changes something of a kind. It is 0 for a group that
// says nothing about its requests. The same table gives a request its handler, so what
// a request is asked as and what carries it out cannot differ.
func (s *Server) does(id uint32) Operation {
	s.deviceMu.Lock()
	defer s.deviceMu.Unlock()
	if s.filesLocked(id) != nil {
		return OperationFile
	}
	if g := s.groups[id]; g.change != nil {
		return changes[g.service]
	}
	return 0
}
