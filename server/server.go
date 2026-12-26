// SPDX-License-Identifier: MIT

package server

import (
	"errors"
	"fmt"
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

	state atomic.Uint32 // ADS state in the low half, device state in the high one

	deviceMu sync.Mutex
	groups   map[uint32]group
	control  Handler

	table table
}

type group struct{ read, change Handler }

// New returns a server for the device at addr. It has the ADS state Run.
func New(addr ams.Addr, opts ...Option) (*Server, error) {
	h, err := newHost(opts)
	if err != nil {
		return nil, err
	}
	s := &Server{host: h, addr: addr, groups: map[uint32]group{}}
	s.table.frame = h.cfg.limits.FrameData
	h.devices[addr] = s
	s.SetState(adscodec.DeviceState{ADS: adscodec.StateRun})
	return s, nil
}

// Addr returns the AMS address of the device.
func (s *Server) Addr() ams.Addr { return s.addr }

// SetState sets what ReadState answers.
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

func (s *Server) setGroup(id uint32, set func(*group)) error {
	if id == SymbolGroup || id >= 0xF000 && id <= 0xFFFF {
		return fmt.Errorf("ads: index group %#x belongs to the server", id)
	}
	s.deviceMu.Lock()
	defer s.deviceMu.Unlock()
	g := s.groups[id]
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
