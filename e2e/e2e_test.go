// SPDX-License-Identifier: MIT

// Package e2e tests the client against the server on loopback TCP. The tests
// of the packages use a network in memory and a clock that is not real.
package e2e

import (
	"bytes"
	"errors"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/client"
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
}
