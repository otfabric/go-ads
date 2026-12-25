// SPDX-License-Identifier: MIT

package server_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/server"
)

// faulty is a connection that changes the answer to a method call. change gets
// the whole frame; nothing arrives when it returns nil.
type faulty struct {
	net.Conn
	change func(frame []byte) ([]byte, error)

	mu    sync.Mutex
	sent  []byte          // of a request that is not complete
	calls map[uint32]bool // the invoke IDs of method calls
	count int             // of them
	rest  bytes.Buffer
}

const (
	amsData  = 6 + 32 // behind the two headers
	invokeAt = 6 + 28
)

func (c *faulty) Write(b []byte) (int, error) {
	c.mu.Lock()
	c.sent = append(c.sent, b...)
	for len(c.sent) >= 6 {
		n := 6 + int(binary.LittleEndian.Uint32(c.sent[2:]))
		if len(c.sent) < n {
			break
		}
		f := c.sent[:n]
		if binary.LittleEndian.Uint16(f[6+16:]) == adscodec.CmdReadWrite && binary.LittleEndian.Uint32(f[amsData:]) == adscodec.GroupValueByHandle {
			c.calls[binary.LittleEndian.Uint32(f[invokeAt:])] = true
			c.count++
		}
		c.sent = c.sent[n:]
	}
	c.mu.Unlock()
	return c.Conn.Write(b)
}

func (c *faulty) Read(b []byte) (int, error) {
	for c.rest.Len() == 0 {
		head := make([]byte, 6)
		if _, err := io.ReadFull(c.Conn, head); err != nil {
			return 0, err
		}
		frame := append(head, make([]byte, binary.LittleEndian.Uint32(head[2:]))...)
		if _, err := io.ReadFull(c.Conn, frame[6:]); err != nil {
			return 0, err
		}
		c.mu.Lock()
		call := c.calls[binary.LittleEndian.Uint32(frame[invokeAt:])]
		c.mu.Unlock()
		if call {
			var err error
			if frame, err = c.change(frame); err != nil {
				return 0, err
			}
		}
		c.rest.Write(frame)
	}
	return c.rest.Read(b)
}

// resized returns the frame with the data after the headers.
func resized(frame, data []byte) []byte {
	out := append(bytes.Clone(frame[:amsData]), data...)
	binary.LittleEndian.PutUint32(out[2:], uint32(32+len(data)))
	binary.LittleEndian.PutUint32(out[6+20:], uint32(len(data)))
	return out
}

// Start adds one to Main.rw2, so the symbol tells how often it ran. Whatever
// happens to the answer, that is once, and the client never sends the call again.
func TestMethodRunsOnce(t *testing.T) {
	same := func(f []byte) ([]byte, error) { return f, nil }
	answer := func(data ...byte) func([]byte) ([]byte, error) {
		return func(f []byte) ([]byte, error) { return resized(f, data), nil }
	}
	in := map[string]any{"speed": 1}
	for name, c := range map[string]struct {
		change func([]byte) ([]byte, error)
		in     map[string]any
		then   func(b *bench, ctx context.Context) (server.Result, error) // after the effect; nil for a valid result
		want   []error                                                    // the first is the outcome; none for a success
		runs   byte
		sent   int
	}{
		"success":              {change: same, in: in, runs: 1, sent: 1},
		"inputs do not fit":    {change: same, in: map[string]any{"speed": 70000}, want: []error{client.ErrNotSent, adscodec.ErrValue}},
		"answer lost":          {change: func([]byte) ([]byte, error) { return nil, nil }, in: in, want: []error{client.ErrOutcomeUnknown, client.ErrTimeout}, runs: 1, sent: 1},
		"connection lost":      {change: func([]byte) ([]byte, error) { return nil, io.ErrUnexpectedEOF }, in: in, want: []error{client.ErrOutcomeUnknown, client.ErrConnectionLost}, runs: 1, sent: 1},
		"answer without code":  {change: answer(0, 0), in: in, want: []error{client.ErrOutcomeUnknown, client.ErrInvalidAnswer}, runs: 1, sent: 1},
		"answer too long":      {change: answer(0, 0, 0, 0, 6, 0, 0, 0, 1, 7, 0, 0, 0, 0), in: in, want: []error{client.ErrOutcomeUnknown, client.ErrInvalidAnswer}, runs: 1, sent: 1},
		"count does not fit":   {change: answer(0, 0, 0, 0, 9, 0, 0, 0, 1), in: in, want: []error{client.ErrMethodResultUnavailable, client.ErrInvalidAnswer}, runs: 1, sent: 1},
		"result too short":     {change: answer(0, 0, 0, 0, 1, 0, 0, 0, 1), in: in, want: []error{client.ErrMethodResultUnavailable, adscodec.ErrMalformed}, runs: 1, sent: 1},
		"says it is not found": {change: answer(0x10, 7, 0, 0, 0, 0, 0, 0), in: in, want: []error{client.ErrOutcomeUnknown, adscodec.CodeSymbolNotFound}, runs: 1, sent: 1},
		"says it is outdated":  {change: answer(0x11, 7, 0, 0, 0, 0, 0, 0), in: in, want: []error{client.ErrOutcomeUnknown, client.ErrStaleTypes}, runs: 1, sent: 1},
		"handler takes too long": {change: same, in: in, then: func(_ *bench, ctx context.Context) (server.Result, error) { <-ctx.Done(); return server.Result{}, nil },
			want: []error{client.ErrOutcomeUnknown, adscodec.CodeDeviceTimeout}, runs: 1, sent: 1},
		"handler fails": {change: same, in: in, then: func(*bench, context.Context) (server.Result, error) { return server.Result{}, adscodec.CodeBusy },
			want: []error{client.ErrOutcomeUnknown, adscodec.CodeBusy}, runs: 1, sent: 1},
		"handler panics": {change: same, in: in, then: func(*bench, context.Context) (server.Result, error) { panic("after the effect") },
			want: []error{client.ErrOutcomeUnknown, adscodec.CodeDeviceError}, runs: 1, sent: 1},
		"result does not fit": {change: same, in: in, then: func(*bench, context.Context) (server.Result, error) { return server.Result{Return: 1}, nil },
			want: []error{client.ErrOutcomeUnknown, adscodec.CodeDeviceError}, runs: 1, sent: 1},
		"program changes meanwhile": {change: same, in: in, then: func(b *bench, _ context.Context) (server.Result, error) {
			return server.Result{Return: true, Outputs: map[string]any{"job": 1}}, b.AddSymbol(server.Symbol{Name: "Main.new", Type: "INT"})
		}, want: []error{client.ErrMethodResultUnavailable, client.ErrStaleTypes}, runs: 1, sent: 1},
	} {
		t.Run(name, func(t *testing.T) {
			withPump(t, []server.Option{server.WithHandlerTimeout(time.Second)}, func(t *testing.T, b *bench, watcher *client.Device, _ *client.Types) {
				if err := b.HandleMethod("Main.pump", "Start", func(ctx context.Context, _ server.Call) (server.Result, error) {
					v, err := b.Value("Main.rw2")
					if err != nil {
						return server.Result{}, err
					}
					v[0]++
					if err := b.SetValue("Main.rw2", v); err != nil {
						return server.Result{}, err
					}
					if c.then != nil {
						return c.then(b, ctx)
					}
					return server.Result{Return: true, Outputs: map[string]any{"job": 7}}, nil
				}); err != nil {
					t.Fatal(err)
				}
				var conn *faulty
				d := dial(t, b, client.WithRequestTimeout(5*time.Second), client.WithDialer(func(ctx context.Context, network, address string) (net.Conn, error) {
					inner, err := b.ln.Dialer("192.0.2.20:6000")(ctx, network, address)
					conn = &faulty{Conn: inner, change: c.change, calls: map[uint32]bool{}}
					return conn, err
				}))
				types, err := d.Types(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				_, err = d.CallMethod(t.Context(), types, "Main.pump", "Start", c.in, undetected)
				if (err == nil) != (len(c.want) == 0) {
					t.Errorf("error %v", err)
				}
				for i, target := range c.want {
					if !errors.Is(err, target) {
						t.Errorf("%v does not match %v", err, target)
					}
					for _, outcome := range []error{client.ErrNotSent, client.ErrOutcomeUnknown, client.ErrMethodResultUnavailable} {
						if i == 0 && errors.Is(err, outcome) != errors.Is(target, outcome) {
							t.Errorf("%v and %v", err, outcome)
						}
					}
				}
				time.Sleep(time.Hour) // in the bubble: time enough for a repetition
				if v, err := watcher.Read(t.Context(), server.SymbolGroup, 4, 4); err != nil || !bytes.Equal(v, []byte{c.runs, 0, 0, 0}) {
					t.Errorf("ran % x times, %v; want %d", v, err, c.runs)
				}
				conn.mu.Lock()
				defer conn.mu.Unlock()
				if conn.count != c.sent {
					t.Errorf("sent %d times, want %d", conn.count, c.sent)
				}
			})
		})
	}
}
