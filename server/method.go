// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"fmt"
	"strings"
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

type method struct {
	codec *adscodec.MethodCodec
	fn    MethodHandler
}

// HandleMethod sets the handler for a method of a symbol. The type of the symbol
// has to list it, see [Server.AddTypes] and [adscodec.DataType]. Without a
// handler, a call is refused with [adscodec.CodeServiceNotSupported]; nil takes
// the handler away. It may be called while the server runs.
//
// Every call counts as a change, also one without inputs and outputs. Before the
// handler runs, the server checks that the inputs have the declared size, and
// that the client asked for the whole result: [adscodec.CodeInvalidSize]
// otherwise. What the handler returns can only be checked after it ran. When that
// does not fit the declaration, the client gets [adscodec.CodeDeviceError] and
// the event has a Reason.
//
// The handler runs as those of [Server.HandleChange] do: outside the locks of
// the server, and in one of [Limits].Handlers. It changes symbols with
// [Server.SetValue]. Two calls can run at the same time.
func (s *Server) HandleMethod(symbol, name string, fn MethodHandler) error {
	t := &s.table
	fail := func(err error) error { return fmt.Errorf("%w %q: %w", ErrSymbol, symbol+"#"+name, err) }
	key, m, ok := t.method(symbol + "#" + name)
	if !ok {
		return fail(adscodec.ErrNoMethod)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	codec, err := t.types.MethodCodec(m)
	if err != nil {
		return fail(err)
	}
	if n := s.cfg.limits.FrameData / 2; codec.InputSize() > n || codec.ResultSize() > n {
		return fail(fmt.Errorf("%w: the values are too large for a frame", adscodec.ErrTypeLimit))
	}
	if t.methods == nil {
		t.methods = map[string]method{}
	}
	t.methods[key] = method{codec, fn}
	return nil
}

// method finds a method that a type lists, by "symbol#method". The key is the
// name as it was added.
func (t *table) method(name string) (key string, m adscodec.Method, ok bool) {
	at := strings.LastIndexByte(name, '#')
	if at < 0 {
		return "", m, false
	}
	e, ok := t.find(name[:at])
	if !ok {
		return "", m, false
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	m, err := t.types.Method(e.Type, name[at+1:])
	return e.Name + "#" + m.Name, m, err == nil
}

func (t *table) handler(key string) method {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.methods[key]
}

// call carries out a call of the method with that key. It returns true when a
// handler took over the body.
func (c *conn) call(h ams.Header, r adscodec.ReadWriteRequest, key string) bool {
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
	m := c.s.table.handler(key)
	switch {
	case m.fn == nil:
		return refuse(adscodec.CodeServiceNotSupported)
	case len(r.Data) != m.codec.InputSize(), uint64(r.ReadLength) < uint64(m.codec.ResultSize()):
		return refuse(adscodec.CodeInvalidSize)
	}
	inputs, err := m.codec.DecodeInputs(r.Data)
	if err != nil {
		return refuse(adscodec.CodeInvalidData)
	}
	symbol, name, _ := strings.Cut(key, "#")
	call := Call{symbol, name, inputs, Request{ConnID: c.id, Remote: c.remote, Source: h.Source, Command: h.Command, Group: r.Group, Offset: r.Offset, ReadLength: c.readLength(r.ReadLength), Data: r.Data}}
	return c.run(h, call.Request.ReadLength, int64(h.Length), event, func(ctx context.Context) (adscodec.ReturnCode, []byte) {
		out, err := m.fn(ctx, call)
		if err != nil {
			return result(nil, err, 0)
		}
		b, err := m.codec.EncodeResult(out.Return, out.Outputs)
		if err != nil {
			reason.Store("the handler returned a result that does not fit: " + err.Error())
			return adscodec.CodeDeviceError, nil
		}
		return adscodec.CodeOK, b
	})
}
