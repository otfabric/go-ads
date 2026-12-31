// SPDX-License-Identifier: MIT

package server_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/internal/handshake"
	"github.com/otfabric/go-ads/internal/testcert"
	"github.com/otfabric/go-ads/internal/transport"
	"github.com/otfabric/go-ads/secure"
	"github.com/otfabric/go-ads/server"
)

var routerID = ams.NetID{192, 0, 2, 1, 1, 1} // not that of the device

// bubble is for certificates that are valid in a bubble too, where it is the year
// 2000.
var bubble = testcert.Valid(-40*365*24*time.Hour, time.Hour)

// trust returns the settings of a client and a server that trust each other, by
// fingerprint or with a CA.
func trust(t *testing.T, shared bool) (secure.Client, secure.Server) {
	t.Helper()
	if !shared {
		c, s := testcert.New(t, nil, bubble), testcert.New(t, nil, bubble)
		return secure.Client{Certificate: c.Certificate, Fingerprints: []secure.Fingerprint{s.Fingerprint()}},
			secure.Server{Certificate: s.Certificate, NetID: routerID, Peers: []secure.Peer{{NetID: clientID, Fingerprints: []secure.Fingerprint{c.Fingerprint()}}}}
	}
	ca := testcert.New(t, nil, bubble, testcert.Authority())
	c, s := testcert.New(t, ca, bubble, testcert.DNS("client")), testcert.New(t, ca, bubble, testcert.DNS("plc"))
	return secure.Client{Certificate: c.Certificate, Roots: ca.Pool()},
		secure.Server{Certificate: s.Certificate, NetID: routerID, Roots: ca.Pool(), Peers: []secure.Peer{{NetID: clientID, Name: "client"}}}
}

// withTLS is run with a server for Secure ADS, and the settings of a client for it.
func withTLS(t *testing.T, shared bool, opts []server.Option, test func(t *testing.T, b *bench, c secure.Client)) {
	t.Helper()
	c, s := trust(t, shared)
	run(t, append(opts, server.WithTLS(s)), func(t *testing.T, b *bench) { test(t, b, c) })
}

// Everything that works without TLS works with it: it is only another transport.
func TestSecure(t *testing.T) {
	for name, shared := range map[string]bool{"fingerprints": false, "shared CA": true} {
		t.Run(name, func(t *testing.T) {
			withTLS(t, shared, nil, func(t *testing.T, b *bench, s secure.Client) {
				if err := b.AddTypes(adscodec.DataType{Name: "FB_Pump", DataType: 65, Size: 2, Flags: adscodec.TypeFlagMethods,
					Members: []adscodec.DataType{{Name: "speed", Type: "INT", DataType: 2, Size: 2}},
					Methods: []adscodec.Method{{Name: "Start", ReturnType: "BOOL", ReturnSize: 1, ReturnDataType: 33}}}); err != nil {
					t.Fatal(err)
				}
				big := bytes.Repeat([]byte("0123456789"), 20000) // many records of TLS
				for _, x := range []server.Symbol{{Name: "Main.pump", Type: "FB_Pump"}, {Name: "Main.big", Type: "ARRAY [1..200000] OF BYTE", Size: len(big), Writable: true}} {
					if err := b.AddSymbol(x); err != nil {
						t.Fatal(err)
					}
				}
				if err := b.HandleMethod("Main.pump", "Start", func(context.Context, server.Call) (server.Result, error) { return server.Result{Return: true}, nil }); err != nil {
					t.Fatal(err)
				}
				dir := t.TempDir()
				store, err := server.OpenFiles(dir, server.FileOptions{Write: true})
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = store.Close() }()
				if err := b.ServeFiles(store); err != nil {
					t.Fatal(err)
				}

				d, ctx := dial(t, b, client.WithTLS(s)), t.Context()
				if i, err := d.Info(ctx); err != nil || i.Name != "test" {
					t.Error(i, err)
				}
				if st, err := d.State(ctx); err != nil || st.ADS != adscodec.StateRun {
					t.Error(st, err)
				}
				if all, err := d.Symbols(ctx); err != nil || len(all) != 7 {
					t.Error(len(all), err)
				}
				types, err := d.Types(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if r, err := d.CallMethod(ctx, types, "Main.pump", "Start", nil, undetected); err != nil || r.Return != true {
					t.Error(r, err)
				}
				h, err := d.Open(ctx, "Main.big")
				if err != nil {
					t.Fatal(err)
				}
				if err := h.Write(ctx, big); err != nil {
					t.Error(err)
				}
				if got, err := h.Read(ctx); err != nil || !bytes.Equal(got, big) {
					t.Error(len(got), err)
				}
				if got, err := d.SumRead(ctx, []adscodec.ReadRequest{rd(server.SymbolGroup, 0, 2), rd(1, 2, 3)}); err != nil || len(got) != 2 || got[0].Code != adscodec.CodeOK || !bytes.Equal(got[0].Data, []byte{1, 0}) || got[1].Code != adscodec.CodeInvalidIndexGroup || len(got[1].Data) != 0 {
					t.Error(got, err)
				}

				samples := make(chan []byte, 10)
				follow(t, d, 2, adscodec.TransOnChange, 10*time.Millisecond, 0, func(s client.Sample) { samples <- s.Data })
				<-samples
				// Each of 20 goroutines has a byte of its own in the large symbol.
				at, err := d.Symbol(ctx, "Main.big")
				if err != nil {
					t.Fatal(err)
				}
				var wg sync.WaitGroup
				for i := range 20 {
					wg.Go(func() {
						if err := d.Write(ctx, at.Group, at.Offset+uint32(i), []byte{0xA0 + byte(i)}); err != nil {
							t.Error(err)
						}
						if v, err := client.Read[any](ctx, d, "Main.ro"); err != nil || v != int64(1) {
							t.Error(v, err)
						}
						if got, err := d.Read(ctx, at.Group, at.Offset+uint32(i), 1); err != nil || got[0] != 0xA0+byte(i) {
							t.Error(got, err)
						}
					})
				}
				wg.Wait()
				want := bytes.Clone(big)
				for i := range 20 {
					want[i] = 0xA0 + byte(i)
				}
				if has, err := b.Value("Main.big"); err != nil || !bytes.Equal(has, want) {
					t.Errorf("the device does not have what was written: %x..., %v", has[:min(len(has), 24)], err)
				}
				if err := client.Write[any](ctx, d, "Main.rw", 5); err != nil {
					t.Error(err)
				}
				if v := <-samples; !bytes.Equal(v, []byte{5, 0}) {
					t.Errorf("a sample with %x", v)
				}
				synctest.Wait()
				list, st := b.Clients(), b.Stats()
				if len(list) != 1 || list[0].Handles != 1 || list[0].Subscriptions != 1 || list[0].Client != source || st.Malformed != 0 || st.Accepted != 1 || st.Handlers != 0 || len(samples) != 0 {
					t.Errorf("%+v, %+v, %d samples more", list, st, len(samples))
				}
			})
		})
	}
}

// secured returns the client of dial, which has the connection.
func secured(t *testing.T, b *bench, opts ...client.Option) (*client.Client, error) {
	t.Helper()
	c, err := client.Dial(t.Context(), "plc", append([]client.Option{client.WithDialer(b.ln.Dialer("192.0.2.20:5001")), client.WithRequestTimeout(time.Second)}, opts...)...)
	if err == nil {
		t.Cleanup(func() { _ = c.Close(); <-c.Done() })
	}
	return c, err
}

func TestSecureFiles(t *testing.T) {
	c, s := trust(t, true)
	withFiles(t, all, func(t *testing.T, b *bench, _ files) {
		k, err := secured(t, b, client.WithTLS(c))
		if err != nil {
			t.Fatal(err)
		}
		f := k.SystemService(plc.NetID).Files()
		content := strings.Repeat("recipe", 30000)
		if _, err := f.WriteFile(t.Context(), "a.txt", strings.NewReader(content), client.WriteOptions{}); err != nil {
			t.Fatal(err)
		}
		var got strings.Builder
		if _, err := f.ReadFile(t.Context(), "a.txt", &got, client.ReadOptions{}); err != nil || got.String() != content {
			t.Error(got.Len(), err)
		}
	}, server.WithTLS(s))
}

// What is known about the other side: the router is not the device.
func TestSecureConnection(t *testing.T) {
	withTLS(t, false, nil, func(t *testing.T, b *bench, s secure.Client) {
		c, err := secured(t, b, client.WithTLS(s))
		if err != nil {
			t.Fatal(err)
		}
		if about, ok := c.Secure(); !ok || about.Router != routerID || about.Fingerprint != s.Fingerprints[0] || about.Version != tls.VersionTLS13 {
			t.Errorf("%+v, %t", about, ok)
		}
	})
	run(t, nil, func(t *testing.T, b *bench) {
		c, err := secured(t, b)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := c.Secure(); ok {
			t.Error("a connection without TLS is secure")
		}
	})
}

// Neither side falls back to ADS without TLS, nor tries again.
func TestNoDowngrade(t *testing.T) {
	withTLS(t, false, nil, func(t *testing.T, b *bench, _ secure.Client) {
		c, err := secured(t, b)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Device(plc).Write(t.Context(), server.SymbolGroup, 2, []byte{9, 9}); err == nil {
			t.Error("a server for TLS answered without it")
		}
		if v, _ := b.Value("Main.rw"); v[0] != 0 || b.Stats().Accepted != 0 {
			t.Errorf("value %x, %+v", v, b.Stats())
		}
	})
	own, _ := trust(t, false)
	run(t, nil, func(t *testing.T, b *bench) {
		dials := 0
		_, err := secured(t, b, client.WithTLS(own), client.WithDialer(func(ctx context.Context, network, address string) (net.Conn, error) {
			dials++
			return b.ln.Dialer("192.0.2.20:5001")(ctx, network, address)
		}))
		if err == nil || dials != 1 {
			t.Errorf("%v after %d connections", err, dials)
		}
	})
}

// raw is a client with a certificate that says who it is, and then sends what the
// library would not.
func rawSecure(t *testing.T, b *bench, s secure.Client) (raw, error) {
	t.Helper()
	h, err := handshake.NewClient(s, "plc")
	if err != nil {
		t.Fatal(err)
	}
	nc, err := b.ln.Dialer("192.0.2.20:7")(t.Context(), "", "")
	if err != nil {
		t.Fatal(err)
	}
	c, _, err := h.Connect(t.Context(), nc, time.Second, clientID)
	if err != nil {
		return raw{}, err
	}
	t.Cleanup(func() { _ = c.Close() })
	return raw{t, transport.NewBare(c, 1<<20, time.Hour), c}, nil
}

// A certificate is for one NetID. A route of another one does not help, nor that
// any client is allowed.
func TestSecureNetID(t *testing.T) {
	other := ams.NetID{192, 0, 2, 21, 1, 1}
	for name, opts := range map[string][]server.Option{"route": {server.WithRoute(other, clientIP)}, "any client": {server.InsecureAllowAnyClient()}} {
		t.Run(name, func(t *testing.T) {
			withTLS(t, false, opts, func(t *testing.T, b *bench, s secure.Client) {
				r, err := rawSecure(t, b, s)
				if err != nil {
					t.Fatal(err)
				}
				if err := r.send(adscodec.CmdReadState, adscodec.FlagCommand, nil); err != nil {
					t.Fatal(err)
				}
				if c := r.code(); c != 0 {
					t.Error(c)
				}
				data, err := adscodec.WriteRequest{Group: server.SymbolGroup, Offset: 2, Data: []byte{9, 9}}.Append(nil)
				if err != nil {
					t.Fatal(err)
				}
				h := ams.Header{Target: plc, Source: ams.Addr{NetID: other, Port: 1}, Command: adscodec.CmdWrite, StateFlags: adscodec.FlagCommand, Length: uint32(len(data)), InvokeID: 6}
				if _, err := r.Write(append(h.Append(nil), data...)); err != nil {
					t.Fatal(err)
				}
				if _, err := r.Next(); err == nil {
					t.Error("the connection is open")
				}
				if v, _ := b.Value("Main.rw"); v[0] != 0 {
					t.Errorf("another NetID wrote %x", v)
				}
				synctest.Wait()
				b.mu.Lock()
				defer b.mu.Unlock()
				if e := b.events[len(b.events)-1]; e.Kind != server.ConnectionClosed || e.Cause != server.CauseForeignSource || e.Source != (ams.Addr{NetID: other, Port: 1}) || !strings.Contains(e.Reason, other.String()) {
					t.Errorf("%+v", e)
				}
			})
		})
	}
}

// A verified client still needs a route from its address.
func TestSecureRoute(t *testing.T) {
	c, s := trust(t, false)
	elsewhere := server.WithRoute(ams.NetID{192, 0, 2, 21, 1, 1}, netip.MustParseAddr("192.0.2.30"))
	run(t, []server.Option{elsewhere, server.WithTLS(s)}, func(t *testing.T, b *bench) {
		for from, want := range map[string]error{"192.0.2.30:1": secure.ErrRefused, "192.0.2.31:1": nil} {
			_, err := secured(t, b, client.WithTLS(c), client.WithLocalAddr(source), client.WithDialer(b.ln.Dialer(from)))
			if err == nil || want != nil && !errors.Is(err, want) {
				t.Errorf("from %s: %v", from, err)
			}
		}
		synctest.Wait()
		if s := b.Stats(); s.Accepted != 0 || s.Refused != 2 {
			t.Errorf("%+v", s)
		}
	})
}

// stall opens a connection and says nothing.
func stall(t *testing.T, b *bench) net.Conn {
	t.Helper()
	c, err := b.ln.Dialer("192.0.2.20:8")(t.Context(), "", "")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// Connections that do not finish their handshake take no room for ever, and those
// over the limit are closed.
func TestSecureLimits(t *testing.T) {
	for name, l := range map[string]server.Limits{"handshake limit": {Handshakes: 2}, "connection limit": {Connections: 2}} {
		t.Run(name, func(t *testing.T) {
			withTLS(t, false, []server.Option{server.WithLimits(l), server.WithFrameTimeout(3 * time.Second)}, func(t *testing.T, b *bench, s secure.Client) {
				stalled := []net.Conn{stall(t, b), stall(t, b)}
				if _, err := secured(t, b, client.WithTLS(s)); err == nil {
					t.Error("over the limit")
				}
				synctest.Wait()
				b.mu.Lock()
				if len(b.events) != 1 || b.events[0].Kind != server.ConnectionRefused || b.events[0].Reason != name {
					t.Errorf("%+v", b.events)
				}
				b.mu.Unlock()
				start := time.Now()
				for _, c := range stalled {
					if _, err := c.Read(make([]byte, 1)); !errors.Is(err, io.EOF) || time.Since(start) > 4*time.Second {
						t.Errorf("%v after %s", err, time.Since(start))
					}
				}
				synctest.Wait() // a connection counts until the server is done with it
				c, err := secured(t, b, client.WithTLS(s))
				if err != nil {
					t.Fatal(err)
				}
				if _, err := c.Device(plc).State(t.Context()); err != nil {
					t.Error(err)
				}
			})
		})
	}
}

// Close ends handshakes at once, and waits for them.
func TestSecureCloseDuringHandshake(t *testing.T) {
	withTLS(t, false, []server.Option{server.WithFrameTimeout(time.Hour)}, func(t *testing.T, b *bench, _ secure.Client) {
		c := stall(t, b)
		synctest.Wait()
		start := time.Now()
		if err := b.Close(); err != nil {
			t.Error(err)
		}
		if _, err := c.Read(make([]byte, 1)); !errors.Is(err, io.EOF) || time.Since(start) > time.Second {
			t.Errorf("%v after %s", err, time.Since(start))
		}
	})
}

func TestSecureOptions(t *testing.T) {
	c, s := trust(t, false)
	if _, err := server.New(plc, server.WithTLS(secure.Server{})); !errors.Is(err, secure.ErrConfig) {
		t.Error(err)
	}
	r, err := server.NewRouter(server.WithTLS(s))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	d, err := server.New(plc, server.WithTLS(s))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	if err := r.Add(d); !errors.Is(err, server.ErrDevice) {
		t.Errorf("a device with TLS of its own: %v", err)
	}

	var asked []string
	failed := errors.New("no network")
	dialer := client.WithDialer(func(_ context.Context, _, address string) (net.Conn, error) {
		asked = append(asked, address)
		return nil, failed
	})
	if _, err := client.Dial(t.Context(), "plc", client.WithTLS(secure.Client{}), dialer); !errors.Is(err, secure.ErrConfig) || len(asked) > 0 {
		t.Errorf("%v, connected to %v", err, asked)
	}
	for _, address := range []string{"plc", "plc:1", "[2001:db8::1]", "2001:db8::1"} {
		if _, err := client.Dial(t.Context(), address, client.WithTLS(c), dialer); !errors.Is(err, failed) {
			t.Error(err)
		}
	}
	if want := []string{"plc:8016", "plc:1", "[2001:db8::1]:8016", "[2001:db8::1]:8016"}; !slices.Equal(asked, want) {
		t.Errorf("%v, want %v", asked, want)
	}
}

// Without an address the server is only for this machine, at the port of Secure ADS.
// The port is taken, by the test or something else, so the error tells which it was.
func TestSecureDefaultAddress(t *testing.T) {
	if ln, err := net.Listen("tcp", server.DefaultSecureAddress); err == nil {
		defer func() { _ = ln.Close() }()
	}
	_, s := trust(t, false)
	d, err := server.New(plc, server.WithTLS(s))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	if err := d.ListenAndServe(""); err == nil || !strings.Contains(err.Error(), "127.0.0.1:8016") {
		t.Error(err)
	}
}

// cut lets a number of bytes through after it is armed, and then fails.
type cut struct {
	net.Conn
	armed  atomic.Bool
	write  int // bytes that may leave
	answer bool
}

var errCut = errors.New("cut")

func (c *cut) Write(p []byte) (int, error) {
	if !c.armed.Load() || c.answer {
		return c.Conn.Write(p)
	}
	n := min(c.write, len(p))
	c.write -= n
	if n < len(p) {
		if n > 0 {
			_, _ = c.Conn.Write(p[:n])
		}
		// The client closes the connection. If that happened here, its reader could notice
		// before it knows that nothing was sent, and it would have to say that it is unknown.
		return n, errCut
	}
	return c.Conn.Write(p)
}

func (c *cut) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if c.armed.Load() && c.answer {
		_ = c.Close()
		return 0, errCut
	}
	return n, err
}

// What the client says about a change that failed is compared with what the device
// did. It says that nothing was sent only when nothing was, and never repeats it.
func TestSecureOutcome(t *testing.T) {
	for name, c := range map[string]struct {
		write  int
		answer bool
		want   error
		runs   int32
	}{
		"nothing leaves":           {0, false, client.ErrNotSent, 0},
		"one byte leaves":          {1, false, client.ErrOutcomeUnknown, 0},
		"a part leaves":            {40, false, client.ErrOutcomeUnknown, 0},
		"the answer does not come": {0, true, client.ErrOutcomeUnknown, 1},
	} {
		t.Run(name, func(t *testing.T) {
			withTLS(t, false, nil, func(t *testing.T, b *bench, s secure.Client) {
				var runs atomic.Int32
				if err := b.HandleChange(0x9000, func(context.Context, server.Request) ([]byte, error) { runs.Add(1); return nil, nil }); err != nil {
					t.Fatal(err)
				}
				var conn *cut
				k, err := secured(t, b, client.WithTLS(s), client.WithDialer(func(ctx context.Context, network, address string) (net.Conn, error) {
					inner, err := b.ln.Dialer("192.0.2.20:9")(ctx, network, address)
					conn = &cut{Conn: inner, write: c.write, answer: c.answer}
					return conn, err
				}))
				if err != nil {
					t.Fatal(err)
				}
				d := k.Device(plc)
				if err := d.Write(t.Context(), 0x9000, 0, []byte{1}); err != nil || runs.Swap(0) != 1 {
					t.Fatal(err)
				}
				conn.armed.Store(true)
				err = d.Write(t.Context(), 0x9000, 0, []byte{1})
				synctest.Wait()
				if !errors.Is(err, c.want) || !errors.Is(err, client.ErrConnectionLost) || errors.Is(err, client.ErrNotSent) != errors.Is(c.want, client.ErrNotSent) || runs.Load() != c.runs {
					t.Errorf("%v, and the device did it %d times, want %d", err, runs.Load(), c.runs)
				}
			})
		})
	}
}

// A session connects with TLS again, and with nothing else.
func TestSecureSession(t *testing.T) {
	withTLS(t, false, nil, func(t *testing.T, b *bench, s secure.Client) {
		var first net.Conn
		c, err := client.DialSession(t.Context(), "plc", client.Reconnect{}, client.WithTLS(s), client.WithDialer(func(ctx context.Context, network, address string) (net.Conn, error) {
			n, err := b.ln.Dialer("192.0.2.20:5001")(ctx, network, address)
			if first == nil {
				first = n
			}
			return n, err
		}))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = c.Close(); _ = c.Wait(context.Background()) }()
		_ = first.Close()
		time.Sleep(time.Minute)
		again, err := c.Client()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := again.Device(plc).State(t.Context()); err != nil {
			t.Error(err)
		}
		if _, ok := again.Secure(); !ok || b.Stats().Accepted != 2 {
			t.Errorf("%t, %+v", ok, b.Stats())
		}
	})
}

// A client with TLS and no IPv4 address needs one that is set.
func TestSecureWithoutAddress(t *testing.T) {
	c, _ := trust(t, false)
	a, b := net.Pipe()
	defer func() { _ = b.Close() }()
	if _, err := client.Dial(t.Context(), "192.0.2.1", client.WithTLS(c), client.WithDialer(func(context.Context, string, string) (net.Conn, error) { return a, nil })); err == nil || !strings.Contains(err.Error(), "not IPv4") {
		t.Error(err)
	}
}
