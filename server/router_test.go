// SPDX-License-Identifier: MIT

package server_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/internal/pipe"
	"github.com/otfabric/go-ads/server"
)

var (
	second  = ams.Addr{NetID: plc.NetID, Port: 852}
	another = ams.Addr{NetID: ams.NetID{192, 0, 2, 11, 1, 1}, Port: 851}
)

type routed struct {
	*server.Router
	ln     *pipe.Listener
	mu     sync.Mutex
	events []server.Event
}

// route gives the test a router in a bubble.
func route(t *testing.T, opts []server.Option, test func(t *testing.T, r *routed)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		r := &routed{ln: pipe.Listen("192.0.2.10:48898")}
		base := []server.Option{server.WithRoute(clientID, clientIP), server.WithEvents(func(e server.Event) { r.mu.Lock(); r.events = append(r.events, e); r.mu.Unlock() })}
		var err error
		if r.Router, err = server.NewRouter(append(base, opts...)...); err != nil {
			t.Fatal(err)
		}
		served := make(chan error, 1)
		go func() { served <- r.Serve(r.ln) }()
		test(t, r)
		_ = r.Close()
		if err := <-served; !errors.Is(err, server.ErrClosed) {
			t.Error(err)
		}
		if err := r.Wait(context.Background()); err != nil {
			t.Error(err)
		}
		if s := r.Stats(); s.Memory != 0 || s.Connections != 0 {
			t.Errorf("left: %+v", s)
		}
	})
}

// device makes a server with the symbol Main.x, which has the value v.
func device(t *testing.T, addr ams.Addr, v byte) *server.Server {
	t.Helper()
	s, err := server.New(addr)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddSymbol(server.Symbol{Name: "Main.x", Type: "INT", Writable: true, Data: []byte{v, 0}}); err != nil {
		t.Fatal(err)
	}
	return s
}

func join(t *testing.T, r *routed, servers ...*server.Server) {
	t.Helper()
	for _, s := range servers {
		if err := r.Add(s); err != nil {
			t.Fatal(err)
		}
	}
}

func (r *routed) client(t *testing.T) *client.Client {
	t.Helper()
	c, err := client.Dial(t.Context(), "192.0.2.10", client.WithLocalAddr(source), client.WithDialer(r.ln.Dialer("192.0.2.20:50000")))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func shut(t *testing.T, c *client.Client) {
	t.Helper()
	_ = c.Close()
	if err := c.Wait(context.Background()); err != nil {
		t.Error(err)
	}
}

// A request goes to the device with its target address, and to no other.
func TestRouter(t *testing.T) {
	route(t, nil, func(t *testing.T, r *routed) {
		join(t, r, device(t, plc, 1), device(t, second, 2), device(t, another, 3))
		if got := r.Devices(); !slices.Equal(got, []ams.Addr{plc, second, another}) {
			t.Error(got)
		}
		c := r.client(t)
		defer shut(t, c)
		ctx := t.Context()
		for i, addr := range []ams.Addr{plc, second, another} {
			if v, err := c.Device(addr).ReadValue(ctx, "Main.x"); err != nil || v != int64(i+1) {
				t.Errorf("%s: %v, %v", addr, v, err)
			}
		}
		if err := c.Device(second).WriteValue(ctx, "Main.x", 7); err != nil {
			t.Fatal(err)
		}
		if v, err := c.Device(plc).ReadValue(ctx, "Main.x"); err != nil || v != int64(1) {
			t.Errorf("a write to another device changed it: %v, %v", v, err)
		}
		synctest.Wait()
		r.mu.Lock()
		if e := r.events[len(r.events)-1]; e.Kind != server.ChangeDone || e.Target != second || e.Source != source {
			t.Errorf("%+v", e)
		}
		r.mu.Unlock()

		for addr, want := range map[ams.Addr]adscodec.ReturnCode{
			{NetID: plc.NetID, Port: 853}:                           adscodec.CodeTargetPortNotFound,
			{NetID: plc.NetID, Port: 1}:                             adscodec.CodeTargetPortNotFound,
			{NetID: another.NetID, Port: 852}:                       adscodec.CodeTargetPortNotFound,
			{NetID: ams.NetID{192, 0, 2, 12, 1, 1}, Port: 851}:      adscodec.CodeTargetMachineNotFound,
			{NetID: ams.NetID{192, 0, 2, 10, 1, 2}, Port: plc.Port}: adscodec.CodeTargetMachineNotFound,
		} {
			if _, err := c.Device(addr).State(ctx); !errors.Is(err, want) {
				t.Errorf("%s: %v, want %v", addr, err, want)
			}
		}
	})
}

// A handle and a subscription belong to one device.
func TestRouterHandles(t *testing.T) {
	route(t, nil, func(t *testing.T, r *routed) {
		join(t, r, device(t, plc, 1), device(t, second, 2))
		c := r.client(t)
		defer shut(t, c)
		ctx := t.Context()
		handle, err := c.Device(plc).ReadWrite(ctx, adscodec.GroupHandleByName, 0, 4, []byte("Main.x\x00"))
		if err != nil {
			t.Fatal(err)
		}
		number, _ := adscodec.ParseHandle(handle)
		if _, err := c.Device(second).Read(ctx, adscodec.GroupValueByHandle, number, 2); !errors.Is(err, adscodec.CodeSymbolNotFound) {
			t.Error(err)
		}
		// Both devices count from 1, so the client gets the same number twice.
		got := make(chan [2]byte, 10)
		for i, addr := range []ams.Addr{plc, second} {
			h, err := c.Device(addr).Open(ctx, "Main.x")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := h.Subscribe(ctx, client.SubscribeRequest{}, func(s client.Sample) { got <- [2]byte{byte(i), s.Data[0]} }); err != nil {
				t.Fatal(err)
			}
		}
		a, b := <-got, <-got
		if a[0] == b[0] || a[1] != a[0]+1 || b[1] != b[0]+1 {
			t.Error(a, b)
		}
	})
}

// The limits of a connection hold for all devices together.
func TestRouterLimits(t *testing.T) {
	route(t, []server.Option{server.WithLimits(server.Limits{Handles: 2, Subscriptions: 2})}, func(t *testing.T, r *routed) {
		join(t, r, device(t, plc, 1), device(t, second, 2))
		c := r.client(t)
		defer shut(t, c)
		ctx := t.Context()
		open := func(addr ams.Addr) (*client.Handle, error) { return c.Device(addr).Open(ctx, "Main.x") }
		one, err := open(plc)
		if err != nil {
			t.Fatal(err)
		}
		two, err := open(second)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := open(second); !errors.Is(err, adscodec.CodeNoMoreHandles) {
			t.Error(err)
		}
		subscribe := func(h *client.Handle) (*client.Subscription, error) {
			return h.Subscribe(ctx, client.SubscribeRequest{}, func(client.Sample) {})
		}
		s, err := subscribe(one)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := subscribe(two); err != nil {
			t.Fatal(err)
		}
		if _, err := subscribe(two); !errors.Is(err, adscodec.CodeNoMoreHandles) {
			t.Error(err)
		}
		// What one device gives back, another can have. So does one that leaves.
		if err := errors.Join(s.Unsubscribe(ctx), one.Close(ctx)); err != nil {
			t.Fatal(err)
		}
		if _, err := subscribe(two); err != nil {
			t.Error(err)
		}
		if _, err := open(second); err != nil {
			t.Error(err)
		}
		if err := r.Remove(second); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		for range 2 {
			h, err := open(plc)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := subscribe(h); err != nil {
				t.Error(err)
			}
		}
	})
}

// A device that leaves ends its subscriptions with one sample without data, and is
// not found any more. The others go on.
func TestRouterRemove(t *testing.T) {
	route(t, nil, func(t *testing.T, r *routed) {
		gone := device(t, second, 2)
		release := make(chan struct{})
		if err := gone.HandleRead(0x1234, func(context.Context, server.Request) ([]byte, error) { <-release; return []byte{9}, nil }); err != nil {
			t.Fatal(err)
		}
		join(t, r, device(t, plc, 1), gone)
		c := r.client(t)
		defer shut(t, c)
		ctx := t.Context()
		var mu sync.Mutex
		got := map[string][]string{}
		const count = 300 // more than fit one batch
		for i := range count {
			for name, addr := range map[string]ams.Addr{"stays": plc, "leaves": second} {
				if name == "stays" && i > 0 {
					continue
				}
				if _, err := c.Device(addr).Subscribe(ctx, client.SubscribeRequest{Group: server.SymbolGroup, Length: 2}, func(s client.Sample) {
					mu.Lock()
					defer mu.Unlock()
					got[name] = append(got[name], string(s.Data))
				}); err != nil {
					t.Fatal(err)
				}
			}
		}
		time.Sleep(time.Second)
		slow := make(chan error, 1)
		go func() {
			b, err := c.Device(second).Read(ctx, 0x1234, 0, 1)
			if err == nil && b[0] != 9 {
				err = errors.New("another value")
			}
			slow <- err
		}()
		synctest.Wait()
		if err := r.Remove(second); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
		if _, err := c.Device(second).State(ctx); !errors.Is(err, adscodec.CodeTargetPortNotFound) {
			t.Error(err)
		}
		close(release)
		if err := <-slow; err != nil {
			t.Errorf("the handler that ran: %v", err)
		}
		if _, err := c.Device(plc).State(ctx); err != nil {
			t.Error(err)
		}
		mu.Lock()
		if len(got["stays"]) != 1 || len(got["leaves"]) != 2*count || strings.Count(strings.Join(got["leaves"], "|"), "\x02\x00") != count {
			t.Errorf("%d samples of the one that stays, %d of the one that leaves", len(got["stays"]), len(got["leaves"]))
		}
		mu.Unlock()
		if err := r.Remove(second); !errors.Is(err, server.ErrDevice) {
			t.Error(err)
		}
		// It can come back, and its old handles do not.
		if err := r.Add(gone); err != nil {
			t.Fatal(err)
		}
		if v, err := c.Device(second).ReadValue(ctx, "Main.x"); err != nil || v != int64(2) {
			t.Error(v, err)
		}
	})
}

// Samples that wait for others are sent before the end is told.
func TestRouterRemoveWithBatch(t *testing.T) {
	route(t, nil, func(t *testing.T, r *routed) {
		join(t, r, device(t, plc, 1))
		c := r.client(t)
		defer shut(t, c)
		var mu sync.Mutex
		var got []int
		if _, err := c.Device(plc).Subscribe(t.Context(), client.SubscribeRequest{Group: server.SymbolGroup, Length: 2, MaxDelay: time.Minute}, func(s client.Sample) {
			mu.Lock()
			defer mu.Unlock()
			got = append(got, len(s.Data))
		}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
		if err := r.Remove(plc); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
		mu.Lock()
		defer mu.Unlock()
		if !slices.Equal(got, []int{2, 0}) {
			t.Error(got)
		}
	})
}

// A client that is told its handle after the device left still learns that the
// subscription ended.
func TestRouterRemoveAtOnce(t *testing.T) {
	for range 50 {
		route(t, nil, func(t *testing.T, r *routed) {
			join(t, r, device(t, plc, 1))
			c := r.client(t)
			defer shut(t, c)
			var last []byte
			var mu sync.Mutex
			subscribed := make(chan error, 1)
			go func() {
				_, err := c.Device(plc).Subscribe(t.Context(), client.SubscribeRequest{Group: server.SymbolGroup, Length: 2}, func(s client.Sample) {
					mu.Lock()
					defer mu.Unlock()
					last = append([]byte{0xFF}, s.Data...)
				})
				subscribed <- err
			}()
			if err := r.Remove(plc); err != nil {
				t.Fatal(err)
			}
			err := <-subscribed
			time.Sleep(time.Second)
			mu.Lock()
			defer mu.Unlock()
			if err == nil && len(last) != 1 {
				t.Errorf("subscribed, and the last sample is %x", last)
			}
		})
	}
}

// Nothing that would have no effect is taken without a word.
func TestRouterRefuses(t *testing.T) {
	for name, o := range map[string]server.Option{"WithInfo": server.WithInfo(adscodec.DeviceInfo{}), "WithHandlerTimeout": server.WithHandlerTimeout(time.Second),
		"WithMinCycle": server.WithMinCycle(time.Second), "WithCompatibility": server.WithCompatibility(server.DotNetAddNotification)} {
		if _, err := server.NewRouter(o, server.WithEvents(func(server.Event) {})); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := server.NewRouter(server.WithLimits(server.Limits{Memory: -1})); err == nil {
		t.Error("a negative limit")
	}
	r, err := server.NewRouter(server.WithLimits(server.Limits{FrameData: 1000}))
	if err != nil {
		t.Fatal(err)
	}
	for name, o := range map[string]server.Option{"WithRoute": server.WithRoute(clientID, clientIP), "InsecureAllowAnyClient": server.InsecureAllowAnyClient(),
		"WithLimits": server.WithLimits(server.Limits{}), "WithFrameTimeout": server.WithFrameTimeout(time.Second), "WithEvents": server.WithEvents(func(server.Event) {})} {
		s, err := server.New(plc, o)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.Add(s); !errors.Is(err, server.ErrDevice) || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: %v", name, err)
		}
		_ = s.Close()
	}

	s := device(t, plc, 1)
	if err := r.Add(s); err != nil {
		t.Fatal(err)
	}
	other, err := server.NewRouter()
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Add(device(t, plc, 1)); !errors.Is(err, server.ErrDevice) {
		t.Errorf("the same address: %v", err)
	}
	if err := other.Add(s); !errors.Is(err, server.ErrDevice) {
		t.Errorf("in another router: %v", err)
	}
	if err := s.Serve(pipe.Listen("192.0.2.10:1")); err == nil || errors.Is(err, server.ErrClosed) {
		t.Errorf("serve alone: %v", err)
	}
	if err := s.AddSymbol(server.Symbol{Name: "Main.large", Type: "BLOB", Size: 600}); !errors.Is(err, server.ErrSymbol) {
		t.Errorf("too large for the router: %v", err)
	}
	large := device(t, second, 1)
	if err := large.AddSymbol(server.Symbol{Name: "Main.large", Type: "BLOB", Size: 600}); err != nil {
		t.Fatal(err)
	}
	if err := r.Add(large); !errors.Is(err, server.ErrDevice) {
		t.Errorf("too large for the router: %v", err)
	}
	closed := device(t, second, 1)
	_ = closed.Close()
	if err := r.Add(closed); !errors.Is(err, server.ErrDevice) {
		t.Errorf("a closed server: %v", err)
	}
	_ = r.Close()
	if err := r.Add(device(t, second, 1)); !errors.Is(err, server.ErrClosed) {
		t.Errorf("a closed router: %v", err)
	}
	_ = other.Close()
}
