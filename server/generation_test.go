// SPDX-License-Identifier: MIT

package server_test

import (
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/server"
)

// machine is a device with two symbols of the same type.
func machine(t *testing.T) *server.Server {
	t.Helper()
	s, err := server.New(plc)
	if err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"Main.speed", "Main.pressure"} {
		if err := s.AddSymbol(server.Symbol{Name: name, Type: "INT", Writable: true, Data: []byte{byte(i + 1), 0}}); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

// What a client kept from a device that left the router means nothing to the one
// that comes after it, on the same connection: not the same server again, and not
// another one with its address.
func TestHandlesOfAnotherGeneration(t *testing.T) {
	for name, again := range map[string]bool{"the same server": true, "another server": false} {
		t.Run(name, func(t *testing.T) {
			route(t, nil, func(t *testing.T, r *routed) {
				s := machine(t)
				join(t, r, s)
				c := r.client(t)
				defer shut(t, c)
				d, ctx := c.Device(plc), t.Context()
				open := func(name string) *client.Handle {
					t.Helper()
					h, err := d.Open(ctx, name)
					if err != nil {
						t.Fatal(err)
					}
					return h
				}
				var mu sync.Mutex
				got := map[string][]int{} // the first byte of each sample, -1 without data
				subscribe := func(name string, h *client.Handle) *client.Subscription {
					t.Helper()
					sub, err := h.Subscribe(ctx, client.SubscribeRequest{Cycle: 10 * time.Millisecond}, func(s client.Sample) {
						mu.Lock()
						defer mu.Unlock()
						v := -1
						if len(s.Data) > 0 {
							v = int(s.Data[0])
						}
						got[name] = append(got[name], v)
					})
					if err != nil {
						t.Error(err)
					}
					time.Sleep(time.Second)
					return sub
				}
				want := func(name string, want ...int) {
					t.Helper()
					mu.Lock()
					defer mu.Unlock()
					if !slices.Equal(got[name], want) {
						t.Errorf("%s: samples %v, want %v", name, got[name], want)
					}
				}

				speed, stale := open("Main.speed"), open("Main.speed")
				old := subscribe("old", speed)
				if err := r.Remove(plc); err != nil {
					t.Fatal(err)
				}
				if !again {
					s = machine(t)
				}
				join(t, r, s)
				pressure, second := open("Main.pressure"), open("Main.pressure")

				// A write and a release with the old handles.
				if err := speed.Write(ctx, []byte{99, 0}); err == nil {
					t.Error("a handle of the device before was written to")
				}
				if _, err := stale.Read(ctx); err == nil {
					t.Error("a handle of the device before was read")
				}
				if err := stale.Close(ctx); err == nil {
					t.Error("a handle of the device before was released")
				}
				for _, h := range []*client.Handle{pressure, second} {
					if b, err := h.Read(ctx); err != nil || b[0] != 2 {
						t.Errorf("the pressure is %v, %v", b, err)
					}
				}
				current := subscribe("new", pressure)
				if t.Failed() {
					return
				}
				// The end of the old subscription does not end the new one, and their
				// samples stay apart.
				if err := old.Unsubscribe(ctx); err == nil {
					t.Error("the device has the subscription of the one before")
				}
				if err := s.SetValue("Main.pressure", []byte{7, 0}); err != nil {
					t.Fatal(err)
				}
				time.Sleep(time.Second)
				want("old", 1, -1)
				want("new", 2, 7)
				if err := current.Unsubscribe(ctx); err != nil {
					t.Error(err)
				}
			})
		})
	}
}

// Two devices on one connection give no number twice either.
func TestHandlesAreUniqueOnAConnection(t *testing.T) {
	route(t, nil, func(t *testing.T, r *routed) {
		join(t, r, device(t, plc, 1), device(t, second, 2))
		c := r.client(t)
		defer shut(t, c)
		seen := map[uint32]bool{}
		for _, d := range []*client.Device{c.Device(plc), c.Device(second), c.Device(plc)} {
			b, err := d.ReadWrite(t.Context(), adscodec.GroupHandleByName, 0, 4, []byte("Main.x\x00"))
			if err != nil {
				t.Fatal(err)
			}
			handle, err := adscodec.ParseHandle(b)
			if err != nil || seen[handle] {
				t.Errorf("handle %d again, %v", handle, err)
			}
			seen[handle] = true
		}
	})
}
