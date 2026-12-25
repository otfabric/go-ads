// SPDX-License-Identifier: MIT

package discovery

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/internal/leakcheck"
)

var (
	info  = Info{NetID: ams.NetID{192, 0, 2, 10, 1, 1}, Name: "BOX", Version: Version{3, 1, 4026}}
	route = Route{Name: "me", NetID: ams.NetID{192, 0, 2, 20, 1, 1}, Address: "192.0.2.20", UserName: "Administrator", Password: "s3cret", Temporary: true}
)

func listen(t *testing.T) net.PacketConn {
	t.Helper()
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

func respond(t *testing.T, i Info, h RouteHandler) string {
	t.Helper()
	r, err := NewResponder(i, h)
	if err != nil {
		t.Fatal(err)
	}
	conn, done := listen(t), make(chan error, 1)
	go func() { done <- r.Serve(conn) }()
	t.Cleanup(func() {
		r.Close()
		if err := <-done; !errors.Is(err, ErrClosed) {
			t.Error(err)
		}
	})
	return conn.LocalAddr().String()
}

// fake answers every datagram with what f returns, and counts them.
func fake(t *testing.T, f func(m adscodec.ServiceMessage) [][]byte) (string, *atomic.Int32) {
	t.Helper()
	conn, n := listen(t), new(atomic.Int32)
	done := make(chan struct{})
	go func() {
		defer close(done)
		b := make([]byte, maxDatagram)
		for {
			size, from, err := conn.ReadFrom(b)
			if err != nil {
				return
			}
			n.Add(1)
			m, err := adscodec.ParseServiceMessage(b[:size])
			if err != nil {
				t.Error(err)
			}
			for _, a := range f(m) {
				_, _ = conn.WriteTo(a, from)
			}
		}
	}()
	t.Cleanup(func() { conn.Close(); <-done })
	return conn.LocalAddr().String(), n
}

func reply(m adscodec.ServiceMessage, tags ...adscodec.ServiceTag) []byte {
	b, _ := adscodec.ServiceMessage{InvokeID: m.InvokeID, Service: m.Service | adscodec.ServiceAnswer, Source: ams.Addr{NetID: info.NetID, Port: 10000}, Tags: tags}.Append(nil)
	return b
}

func TestIdentify(t *testing.T) {
	leakcheck.Check(t)
	d, err := Identify(t.Context(), respond(t, info, nil))
	if err != nil || d.Addr != (ams.Addr{NetID: info.NetID, Port: 10000}) || d.Name != "BOX" || d.Version.String() != "3.1.4026" || len(d.Tags) != 2 || !d.Remote.Addr().IsLoopback() {
		t.Errorf("%+v, %v", d, err)
	}
}

// The answer PLC4X recorded from a device; see adscodec/service_test.go.
func TestIdentifyRecorded(t *testing.T) {
	fingerprint := strings.Repeat("3e", 32)
	system, _ := hex.DecodeString("14010000" + "0a000000" + "00000000" + "bb470000" + "02000000" + strings.Repeat("00", 256))
	address, _ := fake(t, func(m adscodec.ServiceMessage) [][]byte {
		return [][]byte{reply(m, adscodec.ServiceTag{ID: 5, Data: []byte("DESKTOP-T0N6UNB\x00")}, adscodec.ServiceTag{ID: 4, Data: system},
			adscodec.ServiceTag{ID: 3, Data: []byte{3, 1, 0xB8, 0x0F}}, adscodec.ServiceTag{ID: 18, Data: []byte(fingerprint + "\x00")})}
	})
	d, err := Identify(t.Context(), address)
	if err != nil || d.Name != "DESKTOP-T0N6UNB" || d.Version != (Version{3, 1, 4024}) || d.OS != (adscodec.OSVersion{Major: 10, Build: 18363, Platform: 2}) || d.Fingerprint != fingerprint {
		t.Errorf("%+v, %v", d, err)
	}
}

func TestIdentifyInvalid(t *testing.T) {
	leakcheck.Check(t)
	for name, f := range map[string]func(m adscodec.ServiceMessage) []byte{
		"malformed":     func(m adscodec.ServiceMessage) []byte { return append(reply(m), 1) },
		"no NetID":      func(m adscodec.ServiceMessage) []byte { b := reply(m); clear(b[12:18]); return b },
		"short version": func(m adscodec.ServiceMessage) []byte { return reply(m, adscodec.ServiceTag{ID: 3, Data: []byte{3}}) },
		"short system":  func(m adscodec.ServiceMessage) []byte { return reply(m, adscodec.ServiceTag{ID: 4, Data: []byte{3}}) },
	} {
		address, _ := fake(t, func(m adscodec.ServiceMessage) [][]byte { return [][]byte{f(m)} })
		if _, err := Identify(t.Context(), address); !errors.Is(err, ErrInvalidAnswer) || !errors.Is(err, ErrOutcomeUnknown) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Datagrams that do not answer this request must not end it.
func TestForeignAnswers(t *testing.T) {
	address, n := fake(t, func(m adscodec.ServiceMessage) [][]byte {
		other, service, request := reply(m), reply(m), reply(m)
		other[4]++
		service[8]++
		request[11] = 0
		return [][]byte{{}, {1}, other, service, request, reply(m, adscodec.ServiceTag{ID: 5, Data: []byte("real\x00")})}
	})
	if d, err := Identify(t.Context(), address); err != nil || d.Name != "real" {
		t.Errorf("%+v, %v", d, err)
	}
	if d, err := Search(t.Context(), []string{address}, WithTimeout(200*time.Millisecond)); err != nil || len(d) != 1 || d[0].Name != "real" {
		t.Errorf("%+v, %v", d, err)
	}
	if n.Load() != 2 {
		t.Errorf("%d datagrams", n.Load())
	}
}

func TestNoAnswer(t *testing.T) {
	leakcheck.Check(t)
	address, n := fake(t, func(adscodec.ServiceMessage) [][]byte { return nil })
	if _, err := Identify(t.Context(), address, WithTimeout(50*time.Millisecond)); !errors.Is(err, ErrOutcomeUnknown) || !errors.Is(err, ErrTimeout) || !errors.Is(err, context.DeadlineExceeded) {
		t.Error(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if err := AddRoute(ctx, address, route, InsecureSendPasswordInClear()); !errors.Is(err, ErrOutcomeUnknown) || !errors.Is(err, ErrTimeout) {
		t.Error(err)
	}
	if n.Load() != 2 {
		t.Errorf("%d datagrams: a request must be sent once", n.Load())
	}
	ctx, cancel = context.WithCancel(t.Context())
	time.AfterFunc(50*time.Millisecond, cancel)
	if _, err := Identify(ctx, address); !errors.Is(err, context.Canceled) || errors.Is(err, ErrTimeout) || !errors.Is(err, ErrOutcomeUnknown) {
		t.Error(err)
	}
	if _, err := Identify(ctx, address); !errors.Is(err, ErrNotSent) || !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	if d, err := Search(ctx, []string{address}); d != nil || !errors.Is(err, context.Canceled) {
		t.Error(d, err)
	}
}

func TestRefusedArguments(t *testing.T) {
	ctx := t.Context()
	for name, err := range map[string]error{
		"port":       second(Identify(ctx, "127.0.0.1:0")),
		"port text":  second(Identify(ctx, "127.0.0.1:ads")),
		"no host":    second(Identify(ctx, ":48899")),
		"host":       second(Identify(ctx, "nothing.invalid")),
		"timeout":    second(Identify(ctx, "127.0.0.1", WithTimeout(-1))),
		"local IPv6": second(Identify(ctx, "127.0.0.1", WithLocalAddress(netip.IPv6Loopback()))),
		"not local":  second(Identify(ctx, "127.0.0.1", WithLocalAddress(netip.MustParseAddr("192.0.2.77")))),
		"search":     second(Search(ctx, []string{"127.0.0.1"}, WithMaxDevices(0))),
		"search for": second(Search(ctx, []string{"127.0.0.1:0"})),
		"search from": second(Search(ctx, []string{"127.0.0.1"},
			WithLocalAddress(netip.MustParseAddr("192.0.2.77")))),
		"nowhere": second(Search(ctx, nil)),
	} {
		if !errors.Is(err, ErrNotSent) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func second[T any](_ T, err error) error { return err }

func TestSearch(t *testing.T) {
	leakcheck.Check(t)
	other := info
	other.NetID[0]++
	a, b := respond(t, info, nil), respond(t, other, nil)
	broken, _ := fake(t, func(m adscodec.ServiceMessage) [][]byte { return [][]byte{append(reply(m), 1)} })
	start := time.Now()
	found, err := Search(t.Context(), []string{a, b, a, broken}, WithTimeout(300*time.Millisecond))
	if err != nil || len(found) != 2 || time.Since(start) < 300*time.Millisecond {
		t.Fatalf("%+v, %v after %v", found, err, time.Since(start))
	}
	if !slices.ContainsFunc(found, func(d Device) bool { return d.Addr.NetID == other.NetID && d.Remote.String() == b }) {
		t.Errorf("%+v", found)
	}
	if found, err := Search(t.Context(), []string{a, b}, WithMaxDevices(1)); !errors.Is(err, ErrLimit) || len(found) != 1 {
		t.Errorf("%+v, %v", found, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(200*time.Millisecond, cancel)
	if found, err := Search(ctx, []string{a}, WithTimeout(time.Minute)); !errors.Is(err, context.Canceled) || len(found) != 1 {
		t.Errorf("%+v, %v", found, err)
	}
}

func TestBroadcasts(t *testing.T) {
	list, err := Broadcasts()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range list {
		if a, err := netip.ParseAddr(s); err != nil || !a.Is4() || a.IsLoopback() {
			t.Error(s, err)
		}
	}
	for in, want := range map[string]string{"192.0.2.9/24": "192.0.2.255", "10.1.2.3/8": "10.255.255.255", "192.0.2.1/30": "192.0.2.3", "0.0.0.0/0": "255.255.255.255", "192.0.2.1/31": "", "192.0.2.1/32": "", "2001:db8::1/64": ""} {
		got, ok := broadcast(netip.MustParsePrefix(in))
		if ok != (want != "") || ok && got.String() != want {
			t.Errorf("%s: %v %v", in, got, ok)
		}
	}
}

func TestAddRoute(t *testing.T) {
	leakcheck.Check(t)
	requests := make(chan RouteRequest, 10)
	address := respond(t, info, func(_ context.Context, r RouteRequest) error {
		requests <- r
		switch r.UserName {
		case "wrong":
			return fmt.Errorf("no: %w", adscodec.CodeInvalidAccess)
		case "other":
			return errors.New("disk full")
		case "panic":
			panic(r.UserName)
		}
		return nil
	})
	if err := AddRoute(t.Context(), address, route, InsecureSendPasswordInClear()); err != nil {
		t.Fatal(err)
	}
	if got := <-requests; got.Route != route || !got.Remote.Addr().IsLoopback() {
		t.Errorf("%+v from %v", got.Route, got.Remote)
	}
	r := route
	r.Name, r.Password, r.Temporary = "", "", false
	if err := AddRoute(t.Context(), address, r, InsecureSendPasswordInClear()); err != nil {
		t.Fatal(err)
	}
	if got := <-requests; got.Name != r.Address || got.Password != "" || got.Temporary {
		t.Error(got)
	}
	for user, want := range map[string]error{"wrong": adscodec.CodeInvalidAccess, "other": adscodec.CodeDeviceError, "panic": adscodec.CodeDeviceError} {
		r.UserName = user
		if err := AddRoute(t.Context(), address, r, InsecureSendPasswordInClear()); !errors.Is(err, want) || errors.Is(err, ErrOutcomeUnknown) {
			t.Errorf("%s: %v", user, err)
		}
	}
	if err := AddRoute(t.Context(), respond(t, info, nil), route, InsecureSendPasswordInClear()); !errors.Is(err, adscodec.CodeServiceNotSupported) {
		t.Error(err)
	}
}

// ADR 0003: without the option nothing leaves the machine, whatever the route.
func TestAddRouteNeedsOptIn(t *testing.T) {
	address, n := fake(t, func(m adscodec.ServiceMessage) [][]byte { return [][]byte{reply(m)} })
	empty := route
	empty.Password = ""
	for _, r := range []Route{route, empty, {}} {
		if err := AddRoute(t.Context(), address, r); !errors.Is(err, ErrPasswordInClear) || !errors.Is(err, ErrNotSent) {
			t.Error(err)
		}
	}
	if _, err := Identify(t.Context(), address); err != nil { // arrives after anything sent before it
		t.Error(err)
	}
	if n.Load() != 1 {
		t.Errorf("%d datagrams", n.Load())
	}
}

func TestAddRouteNotSent(t *testing.T) {
	bad := func(change func(*Route)) Route { r := route; change(&r); return r }
	for name, r := range map[string]Route{
		"no address": bad(func(r *Route) { r.Address = "" }), "no user": bad(func(r *Route) { r.UserName = "" }), "no NetID": bad(func(r *Route) { r.NetID = ams.NetID{} }),
		"password": bad(func(r *Route) { r.Password = "s3cr\u00e9t" }), "too long": bad(func(r *Route) { r.Name = strings.Repeat("a", 2000) }),
	} {
		err := AddRoute(t.Context(), "127.0.0.1:9", r, InsecureSendPasswordInClear())
		if !errors.Is(err, ErrNotSent) || !errors.Is(err, adscodec.ErrValue) || strings.Contains(err.Error(), "s3cr") {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, a := range []string{"255.255.255.255", "224.0.0.1", "0.0.0.0", "127.255.255.255", "127.0.0.1:0"} {
		if err := AddRoute(t.Context(), a, route, InsecureSendPasswordInClear()); !errors.Is(err, ErrNotSent) {
			t.Errorf("%s: %v", a, err)
		}
	}
	if err := AddRoute(t.Context(), "127.0.0.1", route, WithTimeout(0), InsecureSendPasswordInClear()); !errors.Is(err, ErrNotSent) {
		t.Error(err)
	}
	nets := []netip.Prefix{netip.MustParsePrefix("192.0.2.9/24"), netip.MustParsePrefix("198.51.100.4/31")}
	for a, want := range map[string]bool{"192.0.2.255": false, "192.0.2.0": false, "192.0.2.10": true, "198.51.100.5": true, "203.0.113.255": true} {
		if single(netip.MustParseAddr(a), nets) != want {
			t.Error(a)
		}
	}
}

func TestAddRouteInvalidAnswer(t *testing.T) {
	for _, tags := range [][]adscodec.ServiceTag{nil, {{ID: 1, Data: []byte{0}}}} {
		address, _ := fake(t, func(m adscodec.ServiceMessage) [][]byte { return [][]byte{reply(m, tags...)} })
		if err := AddRoute(t.Context(), address, route, InsecureSendPasswordInClear()); !errors.Is(err, ErrInvalidAnswer) || !errors.Is(err, ErrOutcomeUnknown) {
			t.Error(err)
		}
	}
}

// The answer to a wrong password as PLC4X recorded it (AdsDiscoverySerializerTest.xml,
// commented out there), which is no valid message. pyads knows the same bytes.
func TestAddRouteRecordedRefusal(t *testing.T) {
	b, err := hex.DecodeString("036614710000000006000080c0a802dd01011027010000000100000407000000")
	if err != nil {
		t.Fatal(err)
	}
	if _, ours, err := answer(b, 0, adscodec.ServiceAddRoute); !ours || !errors.Is(err, adscodec.ErrMalformed) || !strings.Contains(err.Error(), "wrong password") {
		t.Fatalf("answer = %t, %v; want a malformed message with a hint", ours, err)
	}
	b[28] = 6
	if _, ours, err := answer(b, 0, adscodec.ServiceAddRoute); !ours || !errors.Is(err, adscodec.ErrMalformed) || strings.Contains(err.Error(), "wrong password") {
		t.Fatalf("answer = %t, %v; want a malformed message without a hint", ours, err)
	}
}

func TestPasswordIsNotShown(t *testing.T) {
	var log strings.Builder
	r := RouteRequest{Route: route}
	slog.New(slog.NewTextHandler(&log, nil)).Info("x", "route", route, "request", r)
	js, _ := json.Marshal(r)
	for _, s := range []string{fmt.Sprint(route, r, &route), fmt.Sprintf("%v %+v %#v %s", route, r, r, route), log.String(), string(js)} {
		if strings.Contains(s, route.Password) || !strings.Contains(s, route.UserName) {
			t.Error(s)
		}
	}
}

func TestResponderIgnoresAndRefuses(t *testing.T) {
	r, err := NewResponder(info, func(context.Context, RouteRequest) error { t.Error("called"); return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	from := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1}
	encode := func(service uint32, tags []adscodec.ServiceTag) []byte {
		b, _ := adscodec.ServiceMessage{Service: service, Tags: tags}.Append(nil)
		return b
	}
	// An answer must not be answered: two responders would never stop.
	for _, b := range [][]byte{nil, {1}, encode(2, nil), encode(7, nil), encode(1|adscodec.ServiceAnswer, nil), encode(6|adscodec.ServiceAnswer, nil)} {
		if a := r.respond(b, from); a != nil {
			t.Errorf("%x was answered with %x", b, a)
		}
	}
	tags, _ := route.tags()
	bad := [][]adscodec.ServiceTag{nil, slices.Delete(slices.Clone(tags), 0, 1), slices.Delete(slices.Clone(tags), 3, 4),
		append(slices.Clone(tags[:5]), adscodec.ServiceTag{ID: adscodec.TagOptions, Data: []byte{1}})}
	for _, tags := range bad {
		m, err := adscodec.ParseServiceMessage(r.respond(encode(6, tags), from))
		if s, _ := m.Tag(adscodec.TagStatus); err != nil || adscodec.ReturnCode(binary.LittleEndian.Uint32(s.Data)) != adscodec.CodeInvalidData {
			t.Errorf("%+v, %v", m, err)
		}
	}
	for _, i := range []Info{{Name: "a"}, {NetID: info.NetID, Name: "\u00e9"}, {NetID: info.NetID, Name: strings.Repeat("a", 256)}} {
		if _, err := NewResponder(i, nil); !errors.Is(err, adscodec.ErrValue) {
			t.Error(err)
		}
	}
}

func TestResponderLifecycle(t *testing.T) {
	leakcheck.Check(t)
	entered, release := make(chan struct{}), make(chan struct{})
	r, err := NewResponder(info, func(ctx context.Context, _ RouteRequest) error {
		close(entered)
		<-ctx.Done() // Close ends it, and does not wait for the handler
		<-release
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	conn, done, added := listen(t), make(chan error, 1), make(chan error, 1)
	go func() { done <- r.Serve(conn) }()
	go func() {
		added <- AddRoute(t.Context(), conn.LocalAddr().String(), route, InsecureSendPasswordInClear(), WithTimeout(300*time.Millisecond))
	}()
	<-entered
	for range 2 {
		if err := r.Close(); err != nil {
			t.Error(err)
		}
	}
	close(release)
	if err := <-done; !errors.Is(err, ErrClosed) {
		t.Error(err)
	}
	if err := <-added; !errors.Is(err, ErrOutcomeUnknown) {
		t.Error(err)
	}
	if err := r.Serve(listen(t)); !errors.Is(err, ErrClosed) {
		t.Error(err)
	}
	if err := r.ListenAndServe(""); !errors.Is(err, ErrClosed) {
		t.Error(err)
	}
}

func TestResponderListen(t *testing.T) {
	r, err := NewResponder(info, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := r.ListenAndServe("192.0.2.77:0"); err == nil || errors.Is(err, ErrClosed) {
		t.Error(err)
	}
	done := make(chan error, 1)
	go func() { done <- r.ListenAndServe("127.0.0.1:0") }()
	for n := 0; n == 0; time.Sleep(time.Millisecond) {
		r.mu.Lock()
		n = len(r.conns)
		r.mu.Unlock()
	}
	r.Close()
	if err := <-done; !errors.Is(err, ErrClosed) {
		t.Error(err)
	}
	// The end of a socket somebody else closed is an error of its own.
	r2, _ := NewResponder(info, nil)
	defer r2.Close()
	conn := listen(t)
	conn.Close()
	if err := r2.Serve(conn); !errors.Is(err, net.ErrClosed) || errors.Is(err, ErrClosed) {
		t.Error(err)
	}
}

func FuzzResponder(f *testing.F) {
	tags, _ := route.tags()
	for _, m := range []adscodec.ServiceMessage{{Service: 1}, {Service: 6, Tags: tags}, {Service: 6}} {
		b, _ := m.Append(nil)
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		r, _ := NewResponder(info, func(context.Context, RouteRequest) error { return nil })
		defer r.Close()
		a := r.respond(b, &net.UDPAddr{})
		if a == nil {
			return
		}
		m, err := adscodec.ParseServiceMessage(a)
		if err != nil || m.Service&adscodec.ServiceAnswer == 0 {
			t.Errorf("%x: %+v, %v", b, m, err)
		}
		_, _ = device(netip.AddrPort{}, m)
	})
}
