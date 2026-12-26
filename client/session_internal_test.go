// SPDX-License-Identifier: MIT

package client

import (
	"context"
	"errors"
	"net/netip"
	"testing"
	"testing/synctest"

	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/internal/pipe"
	"github.com/otfabric/go-ads/server"
)

// Unsubscribe can come between the answer to a new subscription and the moment it
// is known. Then the subscription is removed, also when the device refuses that.
func TestUnsubscribeInBetween(t *testing.T) {
	for _, gone := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			router, err := server.NewRouter(server.WithRoute(ams.NetID{192, 0, 2, 20, 1, 1}, netip.MustParseAddr("192.0.2.20")))
			if err != nil {
				t.Fatal(err)
			}
			plc, err := server.New(plcAddr)
			if err != nil {
				t.Fatal(err)
			}
			if err := errors.Join(plc.AddSymbol(server.Symbol{Name: "Main.x", Type: "INT"}), router.Add(plc)); err != nil {
				t.Fatal(err)
			}
			ln := pipe.Listen("192.0.2.10:48898")
			go func() { _ = router.Serve(ln) }()
			s, err := DialSession(t.Context(), "192.0.2.10", Reconnect{}, WithDialer(ln.Dialer("192.0.2.20:50000")))
			if err != nil {
				t.Fatal(err)
			}
			u := &SessionSubscription{s: s, addr: plcAddr, name: "Main.x", handler: func(Update) {}, ctx: context.Background(), closed: !gone}
			in, err := u.again()
			c, _ := s.Client()
			if gone {
				if err != nil {
					t.Fatal(err)
				}
				if err := router.Remove(plcAddr); err != nil {
					t.Fatal(err)
				}
				in.release()
			} else if !errors.Is(err, ErrClosed) {
				t.Error(err)
			}
			if st := c.Stats(); st.Subscriptions != 0 || st.Handles != 0 {
				t.Errorf("%+v", st)
			}
			_ = s.Close()
			<-s.Done()
			_ = router.Close()
			<-router.Done()
		})
	}
}
