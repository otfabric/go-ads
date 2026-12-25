// SPDX-License-Identifier: MIT

package server_test

import (
	"context"
	"net"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/internal/pipe"
	"github.com/otfabric/go-ads/server"
)

// watched calls sent before each write to a connection.
type watched struct {
	net.Listener
	sent func()
}

type watchedConn struct {
	net.Conn
	sent func()
}

func (l *watched) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	return watchedConn{c, l.sent}, err
}

func (c watchedConn) Write(b []byte) (int, error) {
	c.sent()
	return c.Conn.Write(b)
}

// A client that has its answer can send the next request: the slot of the
// handler has to be free by then. It was freed at about the same time, so that
// the next request was refused as busy now and then.
func TestSlotFreeBeforeAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ln := pipe.Listen("192.0.2.10:48898")
		s, err := server.New(plc, server.WithRoute(clientID, clientIP), server.WithLimits(server.Limits{Handlers: 1}))
		if err != nil {
			t.Fatal(err)
		}
		_ = s.HandleRead(1, func(context.Context, server.Request) ([]byte, error) { return []byte{1}, nil })
		_ = s.HandleChange(1, func(context.Context, server.Request) ([]byte, error) { return nil, adscodec.CodeInvalidData })
		var taken atomic.Int32
		go func() {
			_ = s.Serve(&watched{ln, func() { taken.Add(int32(s.Stats().Handlers)) }})
		}()
		c, err := client.Dial(t.Context(), "plc", client.WithDialer(ln.Dialer("192.0.2.20:5000")))
		if err != nil {
			t.Fatal(err)
		}
		d, ctx := c.Device(plc), t.Context()
		const rounds = 500
		for range rounds {
			if _, err := d.Read(ctx, 1, 0, 1); err != nil {
				t.Fatal(err)
			}
			code(t, "refused by the handler", d.Write(ctx, 1, 0, nil), adscodec.CodeInvalidData)
			if got, err := d.SumRead(ctx, []adscodec.ReadRequest{rd(1, 0, 1)}); err != nil || got[0].Err() != nil {
				t.Fatal(got, err)
			}
		}
		if n := taken.Load(); n != 0 {
			t.Errorf("%d of %d answers were sent with the slot still taken", n, 3*rounds)
		}
		_ = c.Close()
		_ = s.Close()
		<-c.Done()
		<-s.Done()
	})
}

// The answers a client does not read keep their slots, so it cannot make any
// number of handlers run and wait.
func TestSlotsOfSlowClient(t *testing.T) {
	const slots = 4
	run(t, []server.Option{server.WithLimits(server.Limits{Handlers: slots})}, func(t *testing.T, b *bench) {
		var calls atomic.Int32
		_ = b.HandleRead(1, func(context.Context, server.Request) ([]byte, error) { calls.Add(1); return []byte{1}, nil })
		r := rawDial(t, b)
		go func() {
			for range 300 {
				if r.send(adscodec.CmdRead, 4, rd(1, 0, 1).Append(nil)) != nil {
					return
				}
				time.Sleep(time.Millisecond) // lets the handler end
			}
		}()
		time.Sleep(time.Second)
		// One more: the answer that is being written has given its slot back.
		if n, s := calls.Load(), b.Stats(); n != slots+1 || s.Handlers != slots {
			t.Errorf("%d calls of the handler, %+v", n, s)
		}
		time.Sleep(10 * time.Second) // the frame timeout ends the connection
		if s := b.Stats(); s.Handlers != 0 || s.Connections != 0 {
			t.Errorf("not released: %+v", s)
		}
	})
}

// The same for handlers that pass their time limit: the answer that says so
// keeps the slot, also when the handler ends while it waits.
func TestSlotsAfterTimeout(t *testing.T) {
	const slots, limit = 4, 100 * time.Millisecond
	for name, wait := range map[string]func(context.Context){
		"ends when cancelled": func(ctx context.Context) { <-ctx.Done() },
		"ends later":          func(context.Context) { time.Sleep(3 * limit) },
		"ends at the limit":   func(context.Context) { time.Sleep(limit) },
	} {
		t.Run(name, func(t *testing.T) {
			run(t, []server.Option{server.WithLimits(server.Limits{Handlers: slots}), server.WithHandlerTimeout(limit)}, func(t *testing.T, b *bench) {
				var calls atomic.Int32
				_ = b.HandleRead(1, func(ctx context.Context, _ server.Request) ([]byte, error) {
					calls.Add(1)
					wait(ctx)
					return []byte{1}, nil
				})
				r := rawDial(t, b)
				go func() {
					for r.send(adscodec.CmdRead, 4, rd(1, 0, 1).Append(nil)) == nil {
						time.Sleep(limit) // slow enough that a slot could be free again
					}
				}()
				time.Sleep(5 * time.Second)
				if n, s := calls.Load(), b.Stats(); n != slots+1 || s.Handlers != slots {
					t.Errorf("%d calls of the handler, %+v", n, s)
				}
				time.Sleep(10 * time.Second) // the frame timeout ends the connection
				if s := b.Stats(); s.Handlers != 0 || s.Connections != 0 || s.Memory != 0 {
					t.Errorf("not released: %+v", s)
				}
			})
		})
	}
}

// A client that reads gets the slot back when both the answer has gone out and
// the handler has ended.
func TestSlotOfLateHandler(t *testing.T) {
	run(t, []server.Option{server.WithLimits(server.Limits{Handlers: 1}), server.WithHandlerTimeout(time.Second)}, func(t *testing.T, b *bench) {
		_ = b.HandleRead(1, func(context.Context, server.Request) ([]byte, error) {
			time.Sleep(2 * time.Second)
			return []byte{1}, nil
		})
		r := rawDial(t, b)
		for _, want := range []adscodec.ReturnCode{adscodec.CodeDeviceTimeout, adscodec.CodeBusy} {
			if err := r.send(adscodec.CmdRead, 4, rd(1, 0, 1).Append(nil)); err != nil {
				t.Fatal(err)
			}
			if c := r.code(); c != want {
				t.Errorf("%v, want %v", c, want)
			}
		}
		time.Sleep(1500 * time.Millisecond)
		if s := b.Stats(); s.Handlers != 0 || s.HandlersLate != 1 {
			t.Errorf("%+v", s)
		}
	})
}

// A handler is cancelled at its time limit, also when the queue of answers is
// full.
func TestCancelWithFullQueue(t *testing.T) {
	const limit = time.Second
	run(t, []server.Option{server.WithHandlerTimeout(limit)}, func(t *testing.T, b *bench) {
		took := make(chan time.Duration, 1)
		_ = b.HandleRead(1, func(ctx context.Context, _ server.Request) ([]byte, error) {
			start := time.Now()
			<-ctx.Done()
			took <- time.Since(start)
			return nil, nil
		})
		r := rawDial(t, b)
		go func() {
			err := r.send(adscodec.CmdRead, 4, rd(1, 0, 1).Append(nil))
			for err == nil { // nobody reads these answers
				err = r.send(adscodec.CmdReadState, 4, nil)
			}
		}()
		if d := <-took; d != limit {
			t.Errorf("cancelled after %v, want %v", d, limit)
		}
	})
}
