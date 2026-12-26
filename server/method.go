// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync/atomic"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
)

// Call is a method call of a client.
type Call struct {
	Symbol, Method string         // of the instance and the method, as they were added
	Inputs         map[string]any // by name, as [adscodec.Types.Decode] gives them
	Request        Request
}

// Result is what a method returns.
type Result struct {
	Return  any            // nil for a method without a return value
	Outputs map[string]any // by name; each is needed
}

// MethodHandler carries out a method call. An error that wraps an
// [adscodec.ReturnCode] is sent to the client, any other becomes
// [adscodec.CodeDeviceError]. No code tells a client that nothing happened.
type MethodHandler func(ctx context.Context, c Call) (Result, error)

// callee is a method of one symbol, or of a part of one. The entry is that of
// the instance: a handle and a handler belong together only when it is the same.
type callee struct {
	instance entry
	method   string // as the type lists it
}

type methodKey struct{ instance, method string }

func (c callee) same(other callee) bool {
	return c.method == other.method && c.instance.same(other.instance)
}

func (c callee) key() methodKey { return methodKey{c.instance.Name, c.method} }

// method is a method with a handler.
type method struct {
	callee callee
	codec  *adscodec.MethodCodec
	fn     MethodHandler
}

// HandleMethod sets the handler for a method of a symbol. The type of the symbol
// has to list it, see [Server.AddTypes] and [adscodec.DataType]. Without a
// handler, a call is refused with [adscodec.CodeServiceNotSupported]; nil takes
// the handler away. It may be called while the server runs.
//
// It fails for a method that [adscodec.Types.MethodCodec] refuses: add every type
// of its values first. As long as the method has a handler, [Server.AddTypes]
// and [Server.AddSymbol] refuse what would change its address or its values.
//
// Every call counts as a change, also one without inputs and outputs. Before the
// handler runs, the server checks that the inputs have the declared size, and
// that the client asked for the whole result: [adscodec.CodeInvalidSize]
// otherwise. What the handler returns can only be checked after it ran. When that
// does not fit the declaration, the client gets [adscodec.CodeDeviceError] and
// the event has a Reason.
//
// The handler runs as those of [Server.HandleChange] do: outside the locks of
// the server, and in one of [Limits].Handlers. The inputs are converted in there
// too, and what that takes counts against [Limits].Memory until the handler
// returns. It changes symbols with [Server.SetValue]. Two calls can run at the same time.
func (s *Server) HandleMethod(symbol, name string, fn MethodHandler) error {
	t := &s.table
	fail := func(err error) error { return fmt.Errorf("%w %q: %w", ErrSymbol, symbol+"#"+name, err) }
	address, err := adscodec.MethodAddress(symbol, name)
	if err != nil {
		return fail(err)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	to, m, err := t.calleeLocked(address)
	if err != nil {
		return fail(err)
	}
	if fn == nil {
		delete(t.methods, to.key())
		return nil
	}
	codec, err := t.types.MethodCodec(m)
	if err != nil {
		return fail(err)
	}
	limits := s.cfg.limits
	if n := limits.FrameData / 2; codec.InputSize() > n || codec.ResultSize() > n {
		return fail(fmt.Errorf("%w: the values are too large for a frame", adscodec.ErrTypeLimit))
	}
	if need := codec.Memory() + 2*int64(codec.InputSize()+codec.ResultSize()); need > int64(limits.Memory) {
		return fail(fmt.Errorf("%w: a call can take %d bytes of memory, the limit is %d", adscodec.ErrTypeLimit, need, limits.Memory))
	}
	if t.methods == nil {
		t.methods = map[methodKey]method{}
	}
	t.methods[to.key()] = method{to, codec, fn}
	return nil
}

// calleeLocked finds a method that a type lists by its address. The caller
// holds the lock.
func (t *table) calleeLocked(address string) (callee, adscodec.Method, error) {
	instance, name, err := adscodec.SplitMethodAddress(address)
	if err != nil {
		return callee{}, adscodec.Method{}, err
	}
	e, ok := t.findLocked(instance)
	if !ok {
		return callee{}, adscodec.Method{}, adscodec.ErrNoMethod
	}
	m, err := t.types.Method(e.Type, name)
	return callee{e, m.Name}, m, err
}

func (t *table) callee(address string) (*callee, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	c, _, err := t.calleeLocked(address)
	return &c, err == nil
}

func (t *table) handler(c *callee) method {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.methods[c.key()]
}

// methodsHoldLocked checks that every method with a handler is still found by its
// address, and that its values are what they were.
func (t *table) methodsHoldLocked() error {
	for key, m := range t.methods {
		to, described, err := t.calleeLocked(key.instance + "#" + key.method)
		if err == nil && (!to.same(m.callee) || !reflect.DeepEqual(described, m.codec.Method())) {
			err = errors.New("it would be another one")
		}
		if err == nil {
			_, err = t.types.MethodCodec(described)
		}
		if err != nil {
			return fmt.Errorf("the method %s#%s has a handler: %w", key.instance, key.method, err)
		}
	}
	return nil
}

// call converts the inputs, runs the handler, and converts its result. why is for
// the event, when the code does not tell it.
func (m method) call(ctx context.Context, call Call) (code adscodec.ReturnCode, data []byte, why string) {
	var err error
	if call.Inputs, err = m.codec.DecodeInputs(call.Request.Data); err != nil {
		return adscodec.CodeInvalidData, nil, ""
	}
	if ctx.Err() != nil { // the client has its answer already, or is gone
		return adscodec.CodeDeviceTimeout, nil, ""
	}
	out, err := m.fn(ctx, call)
	if err != nil {
		code, data = result(nil, err, 0)
		return code, data, ""
	}
	if data, err = m.codec.EncodeResult(out.Return, out.Outputs); err != nil {
		return adscodec.CodeDeviceError, nil, "the handler returned a result that does not fit: " + err.Error()
	}
	return adscodec.CodeOK, data, ""
}

// call carries out a call of the method of a handle. It returns true when a
// handler took over the body.
func (c *conn) call(h ams.Header, r adscodec.ReadWriteRequest, to *callee) bool {
	var reason atomic.Value // why the result was not sent
	event := func(code adscodec.ReturnCode, why string) {
		if text, ok := reason.Load().(string); ok && why == "" {
			why = text
		}
		c.changeEvent(h, r.Group, r.Offset, code, why)
	}
	refuse := func(code adscodec.ReturnCode) bool {
		event(code, "")
		c.answer(h, code, nil)
		return false
	}
	m := c.s.table.handler(to)
	switch {
	case m.fn == nil:
		return refuse(adscodec.CodeServiceNotSupported)
	case !m.callee.same(*to): // the name stands for another instance than it did
		return refuse(adscodec.CodeSymbolVersionInvalid)
	case len(r.Data) != m.codec.InputSize(), uint64(r.ReadLength) < uint64(m.codec.ResultSize()):
		return refuse(adscodec.CodeInvalidSize)
	}
	// The request itself has its memory already.
	memory := m.codec.Memory()
	if !c.h.reserve(memory) {
		return refuse(adscodec.CodeNoMemory)
	}
	call := Call{Symbol: to.instance.Name, Method: to.method, Request: Request{ConnID: c.id, Remote: c.remote, Source: h.Source, Command: h.Command, Group: r.Group, Offset: r.Offset, ReadLength: c.readLength(r.ReadLength), Data: r.Data}}
	taken := c.run(h, call.Request.ReadLength, int64(h.Length)+memory, event, func(ctx context.Context) (adscodec.ReturnCode, []byte) {
		code, data, why := m.call(ctx, call)
		if why != "" {
			reason.Store(why)
		}
		return code, data
	})
	if !taken {
		c.h.memory.Add(-memory)
	}
	return taken
}
