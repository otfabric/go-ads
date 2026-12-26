// SPDX-License-Identifier: MIT

// Package e2e tests the client against the server on loopback TCP. The tests
// of the packages use a network in memory and a clock that is not real.
package e2e

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/discovery"
	"github.com/otfabric/go-ads/internal/leakcheck"
	"github.com/otfabric/go-ads/server"
)

var plc = ams.Addr{NetID: ams.NetID{192, 0, 2, 10, 1, 1}, Port: 851}

func local(i int) ams.Addr {
	return ams.Addr{NetID: ams.NetID{192, 0, 2, byte(100 + i), 1, 1}, Port: 33000}
}

func start(t *testing.T, clients int) (*server.Server, []*client.Client) {
	t.Helper()
	leakcheck.Check(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var opts []server.Option
	for i := range clients {
		opts = append(opts, server.WithRoute(local(i).NetID, netip.MustParseAddr("127.0.0.1")))
	}
	s, err := server.New(plc, opts...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close(); <-s.Done() })
	go func() { _ = s.Serve(ln) }()
	var cs []*client.Client
	for i := range clients {
		c, err := client.Dial(t.Context(), ln.Addr().String(), client.WithLocalAddr(local(i)))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close(); <-c.Done() })
		cs = append(cs, c)
	}
	return s, cs
}

// Clients read back what they wrote, each in places of its own, while Close
// of one does not disturb the others (L13). Then the server closes under load.
func TestLoad(t *testing.T) {
	const size = 5000
	s, clients := start(t, 4)
	if err := s.AddSymbol(server.Symbol{Name: "big", Type: "BLOB", Size: 20 * size, Writable: true}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 20 {
		c := clients[i%len(clients)]
		wg.Go(func() {
			d, offset := c.Device(plc), uint32(i*size)
			for n := range 20 {
				data := bytes.Repeat([]byte{byte(i + n)}, size)
				if err := d.Write(t.Context(), server.SymbolGroup, offset, data); err != nil {
					t.Error(err)
					return
				}
				if got, err := d.Read(t.Context(), server.SymbolGroup, offset, size); err != nil || !bytes.Equal(got, data) {
					t.Error("read something else than was written", err)
					return
				}
			}
		})
	}
	wg.Wait()
	_ = clients[0].Close()
	for i := range 8 {
		d := clients[1+i%3].Device(plc)
		if _, err := d.State(t.Context()); err != nil {
			t.Error(err)
		}
		wg.Go(func() {
			for {
				if _, err := d.Read(t.Context(), server.SymbolGroup, 0, 10*size); err != nil {
					if !errors.Is(err, client.ErrConnectionLost) || !errors.Is(err, client.ErrOutcomeUnknown) && !errors.Is(err, client.ErrNotSent) {
						t.Error(err)
					}
					return
				}
			}
		})
	}
	time.Sleep(20 * time.Millisecond)
	_ = s.Close()
	wg.Wait()
}

// Every client sees the changes of the others.
func TestNotifications(t *testing.T) {
	s, clients := start(t, 3)
	if err := s.AddSymbol(server.Symbol{Name: "Main.count", Type: "DINT", Writable: true}); err != nil {
		t.Fatal(err)
	}
	seen := make([]chan struct{}, len(clients))
	for i, c := range clients {
		seen[i] = make(chan struct{})
		h, err := c.Device(plc).Open(t.Context(), "Main.count")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.Subscribe(t.Context(), client.SubscribeRequest{Cycle: 10 * time.Millisecond}, func(s client.Sample) {
			if s.Data[0] == 30 {
				close(seen[i])
			}
		}); err != nil {
			t.Fatal(err)
		}
	}
	for n := range 31 {
		if err := clients[n%3].Device(plc).WriteValue(t.Context(), "Main.count", n); err != nil {
			t.Fatal(err)
		}
	}
	for i := range seen {
		select {
		case <-seen[i]:
		case <-time.After(10 * time.Second):
			t.Errorf("client %d did not see the last value", i)
		}
	}
	for _, c := range clients {
		if err := c.Shutdown(t.Context()); err != nil {
			t.Error(err)
		}
	}
}

// A client without a route finds the device, adds its route with a password,
// lists the route table over ADS and removes the route again. The application
// connects the pieces: here it has a table of its own.
func TestRouteTable(t *testing.T) {
	leakcheck.Check(t)
	device := ams.Addr{NetID: ams.NetID{192, 0, 2, 10, 1, 1}, Port: adscodec.PortSystemService}
	me := ams.Addr{NetID: ams.NetID{192, 0, 2, 20, 1, 1}, Port: 33000}
	var mu sync.Mutex
	var table []adscodec.RouteEntry

	udp, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	r, err := discovery.NewResponder(discovery.Info{NetID: device.NetID, Name: "BOX", Version: discovery.Version{Major: 3, Minor: 1, Build: 4026}},
		func(_ context.Context, r discovery.RouteRequest) error {
			if r.UserName != "user" || r.Password != "secret" {
				return adscodec.CodeInvalidAccess
			}
			mu.Lock()
			defer mu.Unlock()
			table = append(table, adscodec.RouteEntry{Name: r.Name, NetID: r.NetID, Address: r.Address, Transport: adscodec.RouteTransportTCP})
			return nil
		})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	go func() { _ = r.Serve(udp) }()

	s, err := server.New(device, server.WithRoute(me.NetID, netip.MustParseAddr("127.0.0.1")))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, err := range []error{
		s.HandleRead(adscodec.GroupListRoutes, func(_ context.Context, r server.Request) ([]byte, error) {
			mu.Lock()
			defer mu.Unlock()
			if int(r.Offset) >= len(table) {
				return nil, adscodec.CodeNoMoreHandles
			}
			return table[r.Offset].Append(nil)
		}),
		s.HandleChange(adscodec.GroupAddRoute, func(_ context.Context, r server.Request) ([]byte, error) {
			e, err := adscodec.ParseRouteEntry(r.Data)
			if err != nil {
				return nil, adscodec.CodeInvalidData
			}
			mu.Lock()
			defer mu.Unlock()
			table = append(table, e)
			return nil, nil
		}),
		s.HandleChange(adscodec.GroupRemoveRoute, func(_ context.Context, r server.Request) ([]byte, error) {
			mu.Lock()
			defer mu.Unlock()
			for i, e := range table {
				if e.Name+"\x00" == string(r.Data) {
					table = append(table[:i], table[i+1:]...)
					return nil, nil
				}
			}
			return nil, adscodec.CodeNotFound
		}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = s.Serve(ln) }()

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	address := udp.LocalAddr().String()
	found, err := discovery.Identify(ctx, address)
	if err != nil || found.Addr != device {
		t.Fatalf("%+v, %v", found, err)
	}
	route := discovery.Route{Name: "me", NetID: me.NetID, Address: "127.0.0.1", UserName: "user", Password: "wrong"}
	if err := discovery.AddRoute(ctx, address, route, discovery.InsecureSendPasswordInClear()); !errors.Is(err, adscodec.CodeInvalidAccess) {
		t.Error(err)
	}
	route.Password = "secret"
	if err := discovery.AddRoute(ctx, address, route, discovery.InsecureSendPasswordInClear()); err != nil {
		t.Fatal(err)
	}
	c, err := client.Dial(ctx, ln.Addr().String(), client.WithLocalAddr(me))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	system := c.Device(found.Addr)
	if err := system.AddRoute(ctx, adscodec.RouteEntry{Name: "other", NetID: ams.NetID{192, 0, 2, 30, 1, 1}, Address: "192.0.2.30"}); err != nil {
		t.Error(err)
	}
	if routes, err := system.Routes(ctx); err != nil || len(routes) != 2 || routes[0].NetID != me.NetID || routes[1].Name != "other" {
		t.Errorf("%+v, %v", routes, err)
	}
	if err := system.RemoveRoute(ctx, "other"); err != nil {
		t.Error(err)
	}
	if err := system.RemoveRoute(ctx, "other"); !errors.Is(err, adscodec.CodeNotFound) {
		t.Error(err)
	}
	if routes, err := system.Routes(ctx); err != nil || len(routes) != 1 {
		t.Errorf("%+v, %v", routes, err)
	}
}

// A server that counts online changes, as TwinCAT 3 does: the types are refused
// after one, and read again they can be used.
func TestOnlineChange(t *testing.T) {
	s, cs := start(t, 1)
	ctx, d := t.Context(), cs[0].Device(plc)
	const counter = "TwinCAT_SystemInfoVarList._AppInfo.OnlineChangeCnt"
	add := func(sym server.Symbol) {
		t.Helper()
		if err := s.AddSymbol(sym); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AddTypes(adscodec.DataType{Name: "S", DataType: 65, Size: 2, Members: []adscodec.DataType{{Name: "a", Type: "INT", DataType: 2, Size: 2}}}); err != nil {
		t.Fatal(err)
	}
	add(server.Symbol{Name: "Main.s", Type: "S", Writable: true})
	if r, err := d.Revision(ctx); err != nil || r.HasOnlineChanges || r.HasTimestamp {
		t.Fatal(r, err)
	}
	add(server.Symbol{Name: counter, Type: "UDINT"})
	add(server.Symbol{Name: "TwinCAT_SystemInfoVarList._AppInfo.AppTimestamp", Type: "DT", Size: 4, Data: []byte{0, 0, 0, 1}})
	types, err := d.Types(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if r := types.Revision(); !r.HasOnlineChanges || r.OnlineChanges != 0 || r.Timestamp != 1<<24 {
		t.Error(r)
	}
	h, err := d.OpenTyped(ctx, types, "Main.s")
	if err != nil {
		t.Fatal(err)
	}
	write := func(v int) error { return d.WriteTyped(ctx, types, "Main.s", map[string]any{"a": v}) }
	if err := write(1); err != nil {
		t.Fatal(err)
	}
	if err := s.SetValue(counter, []byte{1, 0, 0, 0}); err != nil {
		t.Fatal(err)
	}
	if err := write(2); !errors.Is(err, client.ErrStaleTypes) || !errors.Is(err, client.ErrNotSent) {
		t.Error(err)
	}
	if err := h.Write(ctx, map[string]any{"a": 2}); !errors.Is(err, client.ErrStaleTypes) || !errors.Is(err, client.ErrNotSent) {
		t.Error(err)
	}
	if err := h.Close(ctx); err != nil {
		t.Error(err)
	}
	if b, err := s.Value("Main.s"); err != nil || !bytes.Equal(b, []byte{1, 0}) {
		t.Errorf("%x, %v", b, err)
	}
	if types, err = d.Types(ctx); err != nil {
		t.Fatal(err)
	}
	if err := write(3); err != nil {
		t.Error(err)
	}
}
