// SPDX-License-Identifier: MIT

package server_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"net"
	"net/netip"
	"reflect"
	"runtime"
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
	"github.com/otfabric/go-ads/internal/transport"
	"github.com/otfabric/go-ads/server"
)

var (
	plc      = ams.Addr{NetID: ams.NetID{192, 0, 2, 10, 1, 1}, Port: 851}
	clientID = ams.NetID{192, 0, 2, 20, 1, 1}
	clientIP = netip.MustParseAddr("192.0.2.20")
	source   = ams.Addr{NetID: clientID, Port: 33000}
)

type bench struct {
	*server.Server
	ln     *pipe.Listener
	mu     sync.Mutex
	events []server.Event
}

func (b *bench) kinds() (out []string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, e := range b.events {
		k := e.Kind.String()
		if e.Code != 0 {
			k += fmt.Sprintf("(%#x)", uint32(e.Code))
		}
		out = append(out, k)
	}
	return out
}

// run gives the test a server in a bubble: time is not real, and a goroutine
// left at the end fails the test.
func run(t *testing.T, opts []server.Option, test func(t *testing.T, b *bench)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		b := &bench{ln: pipe.Listen("192.0.2.10:48898")}
		base := []server.Option{server.WithRoute(clientID, clientIP), server.WithInfo(adscodec.DeviceInfo{Name: "test", Major: 1, Minor: 2, Build: 3}),
			server.WithEvents(func(e server.Event) { b.mu.Lock(); b.events = append(b.events, e); b.mu.Unlock() })}
		var err error
		if b.Server, err = server.New(plc, append(base, opts...)...); err != nil {
			t.Fatal(err)
		}
		for _, s := range []server.Symbol{
			{Name: "Main.ro", Type: "INT", Data: []byte{1, 0}},
			{Name: "Main.rw", Type: "INT", Writable: true, Comment: "a comment"},
			{Name: "Main.rw2", Type: "DINT", Writable: true},
			{Name: "Main.text", Type: "STRING(9)", Writable: true},
			{Name: "Main.other", Type: "ST_X", Size: 3},
		} {
			if err := b.AddSymbol(s); err != nil {
				t.Fatal(err)
			}
		}
		served := make(chan error, 1)
		go func() { served <- b.Serve(b.ln) }()
		test(t, b)
		_ = b.Close()
		_ = b.Close()
		if err := <-served; !errors.Is(err, server.ErrClosed) {
			t.Error(err)
		}
		if err := b.Wait(context.Background()); err != nil {
			t.Error(err)
		}
		if s := b.Stats(); s.Memory != 0 || s.Connections != 0 || s.Handlers != 0 {
			t.Errorf("not released: %+v", s)
		}
	})
}

func dial(t *testing.T, b *bench, opts ...client.Option) *client.Device {
	t.Helper()
	c, err := client.Dial(t.Context(), "plc", append([]client.Option{client.WithDialer(b.ln.Dialer("192.0.2.20:5000"))}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close(); <-c.Done() })
	return c.Device(plc)
}

func code(t *testing.T, name string, err error, want adscodec.ReturnCode) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Errorf("%s: %v, want %v", name, err, want)
	}
}

func TestInfoAndState(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		d := dial(t, b)
		if i, err := d.Info(t.Context()); err != nil || i != (adscodec.DeviceInfo{Name: "test", Major: 1, Minor: 2, Build: 3}) {
			t.Error(i, err)
		}
		if s, err := d.State(t.Context()); err != nil || s.ADS != adscodec.StateRun {
			t.Error(s, err)
		}
		b.SetState(adscodec.DeviceState{ADS: adscodec.StateStop, Device: 7})
		if s, err := d.State(t.Context()); err != nil || s != (adscodec.DeviceState{ADS: adscodec.StateStop, Device: 7}) || s != b.State() {
			t.Error(s, err)
		}
		if b.Addr() != plc || d.Addr() != plc {
			t.Error("address")
		}
	})
}

func TestSymbols(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		d, ctx := dial(t, b), t.Context()
		symbols, err := d.Symbols(ctx)
		if err != nil || len(symbols) != 5 {
			t.Fatal(symbols, err)
		}
		want := adscodec.Symbol{Name: "Main.rw", Type: "INT", Comment: "a comment", Group: server.SymbolGroup, Offset: 2, Size: 2, DataType: 2}
		if !reflect.DeepEqual(symbols[1], want) || symbols[0].Flags&adscodec.SymbolFlagReadOnly == 0 {
			t.Errorf("%+v", symbols[:2])
		}
		if s, err := d.Symbol(ctx, "MAIN.RW"); err != nil || !reflect.DeepEqual(s, want) {
			t.Errorf("%+v, %v", s, err)
		}
		_, err = d.Open(ctx, "Main.nope")
		code(t, "unknown symbol", err, adscodec.CodeSymbolNotFound)
		for _, v := range []any{int64(-7), int64(9)} {
			if err := d.WriteValue(ctx, "Main.rw", v); err != nil {
				t.Error(err)
			}
			if got, err := d.ReadValue(ctx, "Main.rw"); err != nil || got != v {
				t.Error(got, err)
			}
		}
		if err := d.WriteValue(ctx, "Main.text", "abc"); err != nil {
			t.Error(err)
		}
		if got, _ := b.Value("main.text"); !bytes.Equal(got, []byte("abc\x00\x00\x00\x00\x00\x00\x00")) {
			t.Errorf("%q", got)
		}
		if err := d.WriteValue(ctx, "Main.rw", 1<<20); !errors.Is(err, adscodec.ErrValue) || !errors.Is(err, client.ErrNotSent) {
			t.Error(err)
		}
		if _, err := d.ReadValue(ctx, "Main.other"); !errors.Is(err, adscodec.ErrUnsupportedType) {
			t.Error(err)
		}
		h, err := d.Open(ctx, "Main.rw2")
		if err != nil {
			t.Fatal(err)
		}
		if h.Symbol().Size != 4 {
			t.Error(h.Symbol())
		}
		if err := h.Write(ctx, []byte{1, 2, 3, 4}); err != nil {
			t.Error(err)
		}
		if got, err := h.Read(ctx); err != nil || !bytes.Equal(got, []byte{1, 2, 3, 4}) {
			t.Error(got, err)
		}
		code(t, "write too long", h.Write(ctx, make([]byte, 5)), adscodec.CodeInvalidSize)
		if err := h.Close(ctx); err != nil {
			t.Error(err)
		}
		if err := h.Close(ctx); err != nil {
			t.Error(err)
		}
		for _, err := range []error{func() error { _, err := h.Read(ctx); return err }(), h.Write(ctx, nil),
			func() error {
				_, err := h.Subscribe(ctx, client.SubscribeRequest{}, func(client.Sample) {})
				return err
			}()} {
			if !errors.Is(err, client.ErrHandleClosed) || !errors.Is(err, client.ErrNotSent) {
				t.Error(err)
			}
		}
	})
}

func TestSymbolServices(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		d, ctx := dial(t, b), t.Context()
		name := []byte("Main.ro\x00")
		if got, err := d.ReadWrite(ctx, adscodec.GroupValueByName, 0, 100, name); err != nil || !bytes.Equal(got, []byte{1, 0}) {
			t.Error(got, err)
		}
		if got, err := d.ReadByName(ctx, "Main.ro", 1); err != nil || !bytes.Equal(got, []byte{1}) {
			t.Error(got, err)
		}
		if got, err := d.ReadWrite(ctx, adscodec.GroupInfoByName, 0, 12, name); err != nil || !bytes.Equal(got, []byte{0x20, 0x40, 0, 0, 0, 0, 0, 0, 2, 0, 0, 0}) {
			t.Error(got, err)
		}
		if got, err := d.Read(ctx, adscodec.GroupSymbolVersion, 0, 1); err != nil || got[0] != 5 {
			t.Error(got, err)
		}
		if got, err := d.Read(ctx, adscodec.GroupUploadInfo, 0, 8); err != nil || got[0] != 5 {
			t.Error(got, err)
		}
		if got, err := d.Read(ctx, adscodec.GroupTypeUpload, 0, 9); err != nil || len(got) != 0 {
			t.Error(got, err)
		}
		if got, err := d.Read(ctx, server.SymbolGroup, 1, 2); err != nil || !bytes.Equal(got, []byte{0, 0}) {
			t.Error(got, err)
		}
		read := func(group, offset uint32, n int) error { _, err := d.Read(ctx, group, offset, n); return err }
		rw := func(group uint32, n int, data []byte) error {
			_, err := d.ReadWrite(ctx, group, 0, n, data)
			return err
		}
		for _, c := range []struct {
			name string
			err  error
			want adscodec.ReturnCode
		}{
			{"offset beyond the end", read(server.SymbolGroup, 100, 1), adscodec.CodeInvalidIndexOffset},
			{"length beyond the end", read(server.SymbolGroup, 0, 100), adscodec.CodeInvalidSize},
			{"nothing", read(server.SymbolGroup, 0, 0), adscodec.CodeInvalidSize},
			{"table too long for the client", read(adscodec.GroupSymbolUpload, 0, 5), adscodec.CodeInvalidSize},
			{"unknown handle", read(adscodec.GroupValueByHandle, 99, 1), adscodec.CodeSymbolNotFound},
			{"write to an unknown handle", d.Write(ctx, adscodec.GroupValueByHandle, 99, []byte{1}), adscodec.CodeSymbolNotFound},
			{"release of an unknown handle", d.Write(ctx, adscodec.GroupReleaseHandle, 0, []byte{9, 0, 0, 0}), adscodec.CodeSymbolNotFound},
			{"release of nonsense", d.Write(ctx, adscodec.GroupReleaseHandle, 0, []byte{9}), adscodec.CodeSymbolNotFound},
			{"unknown group", read(1, 0, 1), adscodec.CodeInvalidIndexGroup},
			{"sum command that is not implemented", rw(0xF085, 1, nil), adscodec.CodeServiceNotSupported},
			{"no room for a handle", rw(adscodec.GroupHandleByName, 3, name), adscodec.CodeInvalidSize},
			{"absurd name", rw(adscodec.GroupHandleByName, 4, bytes.Repeat([]byte("x"), 70000)), adscodec.CodeSymbolNotFound},
		} {
			code(t, c.name, c.err, c.want)
		}
		if err := b.AddSymbol(server.Symbol{Name: "Main.late", Type: "BOOL"}); err != nil {
			t.Error(err)
		}
		if s, err := d.Symbols(ctx); err != nil || len(s) != 6 {
			t.Error(s, err)
		}
	})
}

// ADR 0003: no way around the write protection of a symbol.
func TestReadOnly(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		d, ctx := dial(t, b), t.Context()
		h, err := d.Open(ctx, "Main.ro")
		if err != nil {
			t.Fatal(err)
		}
		before, _ := b.Value("Main.rw")
		for name, err := range map[string]error{
			"by handle":           h.Write(ctx, []byte{9, 9}),
			"by address":          d.Write(ctx, server.SymbolGroup, 0, []byte{9}),
			"its last byte":       d.Write(ctx, server.SymbolGroup, 1, []byte{9, 9}),
			"with its neighbours": d.Write(ctx, server.SymbolGroup, 0, make([]byte, 18)),
			"from before":         d.Write(ctx, server.SymbolGroup, 17, []byte{9, 9}),
		} {
			code(t, name, err, adscodec.CodeInvalidAccess)
		}
		_, err = d.ReadWrite(ctx, adscodec.GroupValueByName, 0, 2, append([]byte("Main.ro\x00"), 9, 9))
		if err != nil {
			t.Error(err) // it reads: what follows the name is no value
		}
		code(t, "write control", d.WriteControl(ctx, adscodec.StateStop, 0, nil), adscodec.CodeServiceNotSupported)
		code(t, "nothing", d.Write(ctx, server.SymbolGroup, 2, nil), adscodec.CodeInvalidSize)
		code(t, "beyond", d.Write(ctx, server.SymbolGroup, 2, make([]byte, 100)), adscodec.CodeInvalidSize)
		code(t, "far beyond", d.Write(ctx, server.SymbolGroup, math.MaxUint32, []byte{1, 2}), adscodec.CodeInvalidIndexOffset)
		if ro, _ := b.Value("Main.ro"); !bytes.Equal(ro, []byte{1, 0}) {
			t.Error("the symbol changed:", ro)
		}
		if rw, _ := b.Value("Main.rw"); !bytes.Equal(rw, before) {
			t.Error("its neighbour changed:", rw)
		}
		if err := d.Write(ctx, server.SymbolGroup, 2, make([]byte, 16)); err != nil {
			t.Error("three writable symbols at once:", err)
		}
		synctest.Wait()
		k := b.kinds()
		if n := len(k); k[0] != "ConnectionAccepted" || k[n-1] != "ChangeDone" || n != 11 {
			t.Error(k)
		}
	})
}

func TestNotifications(t *testing.T) {
	run(t, []server.Option{server.WithMinCycle(50 * time.Millisecond)}, func(t *testing.T, b *bench) {
		d, ctx := dial(t, b), t.Context()
		h, err := d.Open(ctx, "Main.rw")
		if err != nil {
			t.Fatal(err)
		}
		got := make(chan client.Sample, 100)
		onChange, err := h.Subscribe(ctx, client.SubscribeRequest{Cycle: time.Millisecond}, func(s client.Sample) { got <- s })
		if err != nil {
			t.Fatal(err)
		}
		first := <-got
		if !bytes.Equal(first.Data, []byte{0, 0}) {
			t.Errorf("%+v", first)
		}
		time.Sleep(time.Second)
		if len(got) != 0 {
			t.Error("a sample without a change")
		}
		_ = b.SetValue("Main.rw", []byte{1, 0})
		start := time.Now()
		if s := <-got; !bytes.Equal(s.Data, []byte{1, 0}) || time.Since(start) > 50*time.Millisecond {
			t.Errorf("%+v after %v", s, time.Since(start))
		}
		cyclic, err := d.Subscribe(ctx, client.SubscribeRequest{Group: server.SymbolGroup, Offset: 0, Length: 2, Mode: adscodec.TransCyclic, Cycle: 200 * time.Millisecond}, func(s client.Sample) { got <- s })
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second + 50*time.Millisecond)
		if len(got) != 6 {
			t.Errorf("%d cyclic samples in 1 s, want 6", len(got))
		}
		for _, s := range []*client.Subscription{onChange, cyclic} {
			if err := s.Unsubscribe(ctx); err != nil {
				t.Error(err)
			}
		}
		n := len(got)
		time.Sleep(time.Second)
		if len(got) != n || b.Stats().Notifications != 8 {
			t.Errorf("%d samples after unsubscribing, %+v", len(got)-n, b.Stats())
		}
		sub := func(r client.SubscribeRequest) error {
			_, err := d.Subscribe(ctx, r, func(client.Sample) {})
			return err
		}
		code(t, "group", sub(client.SubscribeRequest{Group: 1, Length: 1}), adscodec.CodeInvalidIndexGroup)
		code(t, "handle", sub(client.SubscribeRequest{Group: adscodec.GroupValueByHandle, Offset: 99, Length: 1}), adscodec.CodeSymbolNotFound)
		code(t, "length", sub(client.SubscribeRequest{Group: adscodec.GroupValueByHandle, Offset: 1, Length: 3}), adscodec.CodeInvalidSize)
		code(t, "mode", sub(client.SubscribeRequest{Group: server.SymbolGroup, Length: 1, Mode: 99}), adscodec.CodeTransModeNotSupported)
	})
}

func TestHandlers(t *testing.T) {
	const group = 0x100
	run(t, []server.Option{server.WithHandlerTimeout(time.Second), server.WithLimits(server.Limits{Handlers: 2})}, func(t *testing.T, b *bench) {
		d, ctx := dial(t, b, client.WithRequestTimeout(time.Minute)), t.Context()
		gate := make(chan struct{})
		var seen server.Request
		must := func(err error) {
			if err != nil {
				t.Fatal(err)
			}
		}
		must(b.HandleRead(group, func(_ context.Context, r server.Request) ([]byte, error) {
			switch r.Offset {
			case 9:
				seen = r
			case 1:
				return nil, fmt.Errorf("wrapped: %w", adscodec.CodeNotReady)
			case 2:
				return nil, errors.New("private detail")
			case 3:
				panic("handler")
			case 4:
				runtime.Goexit()
			case 5:
				return make([]byte, r.ReadLength+1), nil
			case 6:
				<-gate // ignores its context
			}
			return []byte{byte(r.Offset)}, nil
		}))
		if got, err := d.Read(ctx, group, 9, 4); err != nil || !bytes.Equal(got, []byte{9}) {
			t.Error(got, err)
		}
		if want := (server.Request{ConnID: 1, Remote: netip.MustParseAddrPort("192.0.2.20:5000"), Source: source, Command: 2, Group: group, Offset: 9, ReadLength: 4}); !reflect.DeepEqual(seen, want) {
			t.Errorf("%+v", seen)
		}
		read := func(offset uint32) error { _, err := d.Read(ctx, group, offset, 4); return err }
		for offset, want := range map[uint32]adscodec.ReturnCode{1: adscodec.CodeNotReady, 2: adscodec.CodeDeviceError, 3: adscodec.CodeDeviceError, 4: adscodec.CodeDeviceError, 5: adscodec.CodeDeviceError} {
			code(t, fmt.Sprint("read ", offset), read(offset), want)
		}
		code(t, "write without a handler", d.Write(ctx, group, 1, []byte{1}), adscodec.CodeInvalidAccess)
		_, err := d.ReadWrite(ctx, group, 1, 1, nil)
		code(t, "read-write without a handler", err, adscodec.CodeInvalidAccess)

		must(b.HandleChange(group, func(_ context.Context, r server.Request) ([]byte, error) { return r.Data, nil }))
		if got, err := d.ReadWrite(ctx, group, 0, 9, []byte("echo")); err != nil || string(got) != "echo" {
			t.Error(got, err)
		}
		if err := d.Write(ctx, group, 0, []byte("x")); err != nil {
			t.Error(err)
		}
		b.HandleControl(func(_ context.Context, r server.Request) ([]byte, error) {
			b.SetState(adscodec.DeviceState{ADS: r.ADSState, Device: r.DeviceState})
			return nil, nil
		})
		if err := d.WriteControl(ctx, adscodec.StateStop, 3, []byte{1}); err != nil || b.State().Device != 3 {
			t.Error(err, b.State())
		}

		// C1, C5, C6: blocked handlers keep their slots after the time limit.
		var wg sync.WaitGroup
		for range 2 {
			wg.Go(func() { code(t, "blocked", read(6), adscodec.CodeDeviceTimeout) })
		}
		wg.Wait()
		code(t, "no slot", read(9), adscodec.CodeBusy)
		if _, err := d.State(ctx); err != nil {
			t.Error("a blocked handler holds up the connection:", err)
		}
		if s := b.Stats(); s.Handlers != 2 || s.HandlersBusy != 1 || s.HandlersLate != 0 {
			t.Errorf("%+v", s)
		}
		close(gate)
		synctest.Wait()
		if s := b.Stats(); s.Handlers != 0 || s.HandlersLate != 2 {
			t.Errorf("%+v", s)
		}
		if err := read(9); err != nil {
			t.Error(err)
		}
		if b.HandleRead(0xF005, nil) == nil || b.HandleChange(server.SymbolGroup, nil) == nil {
			t.Error("took over an index group of the server")
		}
	})
}

// C11, C7, L10: Close with a handler that does not end, and one that closes.
func TestCloseWithHandlers(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		gate := make(chan struct{})
		_ = b.HandleChange(1, func(context.Context, server.Request) ([]byte, error) { <-gate; return nil, nil })
		d := dial(t, b)
		failed := make(chan error)
		go func() { failed <- d.Write(t.Context(), 1, 0, []byte{1}) }()
		synctest.Wait()
		_ = b.Close()
		if err := <-failed; !errors.Is(err, client.ErrOutcomeUnknown) || !errors.Is(err, client.ErrConnectionLost) {
			t.Error(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if err := b.Wait(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Error(err)
		}
		close(gate)
		<-b.Done()
		if s := b.Stats(); s.HandlersLate != 1 {
			t.Errorf("%+v", s)
		}
		if err := b.Serve(b.ln); !errors.Is(err, server.ErrClosed) {
			t.Error(err)
		}
		if err := b.ListenAndServe("127.0.0.1:0"); !errors.Is(err, server.ErrClosed) {
			t.Error(err)
		}
	})
	run(t, nil, func(t *testing.T, b *bench) {
		_ = b.HandleRead(1, func(context.Context, server.Request) ([]byte, error) { return nil, b.Close() })
		if _, err := dial(t, b).Read(t.Context(), 1, 0, 1); !errors.Is(err, client.ErrConnectionLost) {
			t.Error(err)
		}
	})
}

// A change whose request ended is still reported.
func TestLateChangeEvent(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		_ = b.HandleChange(1, func(context.Context, server.Request) ([]byte, error) { time.Sleep(time.Minute); return nil, nil })
		code(t, "write", dial(t, b).Write(t.Context(), 1, 0, []byte{1}), adscodec.CodeDeviceTimeout)
		time.Sleep(time.Hour)
		synctest.Wait()
		if k := b.kinds(); !slices.Equal(k, []string{"ConnectionAccepted", "ChangeRefused(0x719)", "ChangeDone"}) || b.events[2].Reason == "" {
			t.Error(k)
		}
	})
}

// A change that a handler finishes after Close is reported too, and Done waits
// for the report, though Close does not.
func TestChangeEventAfterClose(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		gate := make(chan struct{})
		_ = b.HandleChange(1, func(context.Context, server.Request) ([]byte, error) { <-gate; return nil, nil })
		d := dial(t, b)
		go func() { _ = d.Write(t.Context(), 1, 0, []byte{1}) }()
		synctest.Wait()
		_ = b.Close()
		synctest.Wait()
		if k := b.kinds(); !slices.Equal(k, []string{"ConnectionAccepted", "ConnectionClosed"}) {
			t.Error(k)
		}
		close(gate)
		<-b.Done()
		if k := b.kinds(); len(k) != 3 || k[2] != "ChangeDone" || b.Stats().EventsDropped != 0 {
			t.Error(k)
		}
	})
}

// A sample that no frame can hold is refused, not sent.
func TestSampleLargerThanFrame(t *testing.T) {
	limits := server.WithLimits(server.Limits{FrameData: 1000})
	run(t, []server.Option{limits}, func(t *testing.T, b *bench) {
		for _, name := range []string{"a", "b", "c"} {
			if err := b.AddSymbol(server.Symbol{Name: name, Type: "BLOB", Size: 400}); err != nil {
				t.Fatal(err)
			}
		}
		d, got := dial(t, b), make(chan client.Sample, 9)
		sub := func(n int) error {
			_, err := d.Subscribe(t.Context(), client.SubscribeRequest{Group: server.SymbolGroup, Length: n}, func(s client.Sample) { got <- s })
			return err
		}
		const most = 1000 - adscodec.NotificationOverhead
		code(t, "too long", sub(most+1), adscodec.CodeInvalidSize)
		if err := sub(most); err != nil {
			t.Fatal(err)
		}
		if s := <-got; len(s.Data) != most {
			t.Errorf("%d bytes", len(s.Data))
		}
		synctest.Wait()
		if s := b.Stats(); s.Connections != 1 || s.Notifications != 1 {
			t.Errorf("%+v", s)
		}
	})
}

// The memory of a sample is reserved before it is read; without room it waits.
func TestSampleWithoutMemory(t *testing.T) {
	run(t, []server.Option{server.WithLimits(server.Limits{Memory: 1000})}, func(t *testing.T, b *bench) {
		if err := b.AddSymbol(server.Symbol{Name: "big", Type: "BLOB", Size: 500}); err != nil {
			t.Fatal(err)
		}
		d := dial(t, b)
		if _, err := d.Subscribe(t.Context(), client.SubscribeRequest{Group: server.SymbolGroup, Length: 500}, func(client.Sample) {}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
		if s := b.Stats(); s.Delayed == 0 || s.Notifications != 0 || s.Connections != 1 {
			t.Errorf("%+v", s)
		}
	})
}

func TestRoutes(t *testing.T) {
	try := func(b *bench, from string, local ams.Addr) error {
		c, err := client.Dial(context.Background(), "x", client.WithDialer(b.ln.Dialer(from)), client.WithLocalAddr(local))
		if err != nil {
			return err
		}
		defer func() { _ = c.Close(); <-c.Done() }()
		_, err = c.Device(plc).State(context.Background())
		return err
	}
	other := ams.Addr{NetID: ams.NetID{192, 0, 2, 99, 1, 1}, Port: 1}
	run(t, []server.Option{server.WithRoute(other.NetID, netip.MustParseAddr("::ffff:192.0.2.99"))}, func(t *testing.T, b *bench) {
		for _, c := range []struct {
			from  string
			local ams.Addr
			ok    bool
		}{{"192.0.2.20:1", source, true}, {"192.0.2.99:1", other, true}, {"[::ffff:192.0.2.20]:1", source, true},
			{"192.0.2.21:1", source, false}, {"192.0.2.99:1", source, false}} {
			if err := try(b, c.from, c.local); (err == nil) != c.ok || err != nil && !errors.Is(err, client.ErrConnectionLost) {
				t.Errorf("%s as %s: %v", c.from, c.local, err)
			}
		}
		synctest.Wait()
		if s := b.Stats(); s.Refused != 1 || s.Accepted != 4 {
			t.Errorf("%+v", s)
		}
	})
	run(t, []server.Option{server.InsecureAllowAnyClient()}, func(t *testing.T, b *bench) {
		if err := try(b, "192.0.2.77:1", other); err != nil {
			t.Error(err)
		}
	})
}

func TestOtherTargets(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		c, err := client.Dial(t.Context(), "x", client.WithDialer(b.ln.Dialer("192.0.2.20:1")))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = c.Close(); <-c.Done() }()
		_, err = c.Device(ams.Addr{NetID: plc.NetID, Port: 1}).State(t.Context())
		code(t, "port", err, adscodec.CodeTargetPortNotFound)
		_, err = c.Device(ams.Addr{NetID: clientID, Port: 851}).State(t.Context())
		code(t, "NetID", err, adscodec.CodeTargetMachineNotFound)
	})
}

// raw is a client that sends what the library would not.
type raw struct {
	t *testing.T
	*transport.TCP
	net net.Conn
}

func rawDial(t *testing.T, b *bench) raw {
	c, err := b.ln.Dialer("192.0.2.20:7")(t.Context(), "", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return raw{t, transport.NewTCP(c, 1<<20, time.Hour), c}
}

func (r raw) send(cmd, flags uint16, data []byte) error {
	h := ams.Header{Target: plc, Source: source, Command: cmd, StateFlags: flags, Length: uint32(len(data)), InvokeID: 5}
	_, err := r.Write(append(h.Append(nil), data...))
	return err
}

func (r raw) code() adscodec.ReturnCode {
	r.t.Helper()
	h, err := r.Next()
	if err != nil {
		r.t.Fatal(err)
	}
	b, _ := r.Body()
	c, _, err := adscodec.SplitResult(b)
	if err != nil || h.InvokeID != 5 || h.StateFlags != 5 || h.Target != source || h.Source != plc {
		r.t.Errorf("%+v %x", h, b)
	}
	return c
}

func TestMalformedRequests(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		r := rawDial(t, b)
		hostile := bytes.Repeat([]byte{0xFF}, 41)
		for _, cmd := range []uint16{adscodec.CmdRead, adscodec.CmdWrite, adscodec.CmdReadWrite, adscodec.CmdWriteControl, adscodec.CmdAddNotification, adscodec.CmdDeleteNotification,
			adscodec.CmdReadDeviceInfo, adscodec.CmdReadState} {
			if err := r.send(cmd, 4, hostile); err != nil {
				t.Fatal(err)
			}
			if c := r.code(); c != adscodec.CodeInvalidSize {
				t.Errorf("command %d: %v", cmd, c)
			}
		}
		_ = r.send(77, 4, nil)
		if c := r.code(); c != adscodec.CodeServiceNotSupported {
			t.Error(c)
		}
		_ = r.send(adscodec.CmdDeleteNotification, 4, []byte{9, 0, 0, 0})
		if c := r.code(); c != adscodec.CodeInvalidNotifyHandle {
			t.Error(c)
		}
		_ = r.send(adscodec.CmdReadState, 5, nil) // an answer: dropped
		_ = r.send(adscodec.CmdReadState, 0, nil) // no ADS command: dropped
		_ = r.send(adscodec.CmdReadState, 4, nil)
		if c := r.code(); c != adscodec.CodeOK {
			t.Error(c)
		}
		if s := b.Stats(); s.Malformed != 10 || s.Connections != 1 {
			t.Errorf("%+v", s)
		}
		go func() { _, _ = r.net.Write(hostile) }()
		if _, err := r.Next(); err == nil {
			t.Error("the connection survived wrong framing")
		}
	})
}

func TestLimits(t *testing.T) {
	limits := server.WithLimits(server.Limits{Connections: 1, Handles: 1, Subscriptions: 1, Memory: 500, FrameData: 4000})
	run(t, []server.Option{limits}, func(t *testing.T, b *bench) {
		if err := b.AddSymbol(server.Symbol{Name: "big", Type: "BLOB", Size: 1000, Writable: true}); err != nil {
			t.Fatal(err)
		}
		d, ctx := dial(t, b), t.Context()
		if h, err := d.Open(ctx, "Main.rw"); err != nil {
			t.Error(err)
		} else {
			_, err = d.Open(ctx, "Main.rw2")
			code(t, "handles", err, adscodec.CodeNoMoreHandles)
			sub := func(r client.SubscribeRequest) error {
				_, err := h.Subscribe(ctx, r, func(client.Sample) {})
				return err
			}
			if err := sub(client.SubscribeRequest{}); err != nil {
				t.Error(err)
			}
			code(t, "subscriptions", sub(client.SubscribeRequest{}), adscodec.CodeNoMoreHandles)
		}
		_, err := d.Read(ctx, server.SymbolGroup, 30, 900)
		code(t, "memory for an answer", err, adscodec.CodeNoMemory)
		code(t, "memory for a request", d.Write(ctx, server.SymbolGroup, 30, make([]byte, 900)), adscodec.CodeNoMemory)
		_, err = d.Subscribe(ctx, client.SubscribeRequest{Group: server.SymbolGroup, Offset: 30, Length: 900}, func(client.Sample) {})
		code(t, "memory for a subscription", err, adscodec.CodeNoMemory)
		if _, err := d.State(ctx); err != nil {
			t.Error(err)
		}
		other, err := client.Dial(ctx, "x", client.WithDialer(b.ln.Dialer("192.0.2.20:2")))
		if err != nil {
			t.Fatal(err)
		}
		<-other.Disconnected() // one connection is the limit
		<-other.Done()
	})
}

// The .NET client leaves out the reserved bytes: refused, unless turned on.
// An error answer has the fixed fields, or clients wait for the rest of it.
func TestCompatibility(t *testing.T) {
	short, _ := adscodec.AddNotificationRequest{Group: server.SymbolGroup, Length: 2, Mode: adscodec.TransOnChange}.Append(nil)
	short = short[:24]
	for _, on := range []bool{false, true} {
		var opts []server.Option
		want := adscodec.CodeInvalidSize
		if on {
			opts, want = []server.Option{server.WithCompatibility(server.DotNetAddNotification)}, adscodec.CodeOK
		}
		run(t, opts, func(t *testing.T, b *bench) {
			r := rawDial(t, b)
			_ = r.send(adscodec.CmdAddNotification, 4, short)
			if c := r.code(); c != want {
				t.Error(on, c)
			}
			_ = r.send(adscodec.CmdAddNotification, 4, short[:23])
			if c := r.code(); c != adscodec.CodeInvalidSize {
				t.Error(on, c)
			}
			if n := b.Stats().Compatibility; (n == 1) != on {
				t.Errorf("%v: counted %d", on, n)
			}
		})
	}
}

func TestErrorAnswerLength(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		r := rawDial(t, b)
		for cmd, want := range map[uint16]uint32{adscodec.CmdRead: 8, adscodec.CmdReadWrite: 8, adscodec.CmdAddNotification: 8, adscodec.CmdWrite: 4, adscodec.CmdDeleteNotification: 4} {
			_ = r.send(cmd, 4, nil)
			h, err := r.Next()
			if err != nil || h.Length != want {
				t.Errorf("command %d: %d bytes, %v", cmd, h.Length, err)
			}
			_, _ = r.Body()
		}
	})
}

// The pause before the first sample begins when the answer is on the
// connection, not when it is queued: a client that reads late still gets it.
func TestFirstSampleAfterAnswer(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		r := rawDial(t, b)
		add, _ := adscodec.AddNotificationRequest{Group: server.SymbolGroup, Length: 2, Mode: adscodec.TransOnChange, Cycle: time.Second}.Append(nil)
		_ = r.send(adscodec.CmdAddNotification, 4, add)
		time.Sleep(5 * time.Second) // the answer waits
		if c := r.code(); c != adscodec.CodeOK {
			t.Fatal(c)
		}
		start := time.Now()
		h, err := r.Next()
		if err != nil || h.Command != adscodec.CmdNotification {
			t.Fatal(h, err)
		}
		if d := time.Since(start); d != 20*time.Millisecond {
			t.Errorf("the first sample came %v after the answer", d)
		}
		_, _ = r.Body()
	})
}

// A client that does not read: others are not held up, the memory is bounded,
// and the connection ends after the frame timeout.
func TestSlowClient(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		r := rawDial(t, b)
		add, _ := adscodec.AddNotificationRequest{Group: server.SymbolGroup, Length: 2, Mode: adscodec.TransCyclic}.Append(nil)
		_ = r.send(adscodec.CmdAddNotification, 4, add)
		if c := r.code(); c != adscodec.CodeOK {
			t.Fatal(c)
		}
		time.Sleep(9 * time.Second)
		if s := b.Stats(); s.Delayed == 0 || s.Connections != 1 {
			t.Errorf("%+v", s)
		}
		if _, err := dial(t, b).State(t.Context()); err != nil {
			t.Error(err)
		}
		time.Sleep(2 * time.Second)
		if s := b.Stats(); s.Connections != 1 {
			t.Errorf("the slow client is still connected: %+v", s)
		}
	})
}

func TestAddSymbolRefused(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		for _, s := range []server.Symbol{
			{Type: "INT"}, {Name: "a\x00", Type: "INT"}, {Name: "MAIN.RO", Type: "INT"}, {Name: "a", Type: "INT", Size: 4}, {Name: "a", Type: "ST_Y"},
			{Name: "a", Type: "INT", Data: []byte{1}}, {Name: "\u20ac", Type: "INT"}, {Name: "a", Type: "X", Size: 1 << 30},
		} {
			if err := b.AddSymbol(s); !errors.Is(err, server.ErrSymbol) {
				t.Errorf("%+v: %v", s, err)
			}
		}
		for _, err := range []error{b.SetValue("nope", nil), b.SetValue("Main.ro", nil), func() error { _, err := b.Value("nope"); return err }()} {
			if !errors.Is(err, server.ErrSymbol) {
				t.Error(err)
			}
		}
	})
}

func TestNewRefused(t *testing.T) {
	for _, o := range []server.Option{server.WithHandlerTimeout(0), server.WithFrameTimeout(0), server.WithMinCycle(0),
		server.WithLimits(server.Limits{Memory: -1}), server.WithInfo(adscodec.DeviceInfo{Name: strings.Repeat("x", 17)})} {
		if _, err := server.New(plc, o); err == nil {
			t.Error("accepted an invalid option")
		}
	}
	s, err := server.New(plc)
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	<-s.Done()
	if server.EventKind(9).String() != "EventKind(9)" {
		t.Error("event kind")
	}
}

type badListener struct {
	net.Listener
	errs []error
}

func (l *badListener) Accept() (net.Conn, error) {
	err := l.errs[0]
	l.errs = l.errs[1:]
	return nil, err
}
func (*badListener) Close() error { return nil }

func TestAcceptErrors(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := server.New(plc)
		start, busy := time.Now(), errors.New("too many open files")
		err := s.Serve(&badListener{errs: []error{busy, busy, busy, net.ErrClosed}})
		if !errors.Is(err, net.ErrClosed) || time.Since(start) != 35*time.Millisecond {
			t.Errorf("%v after %v", err, time.Since(start))
		}
		go func() { time.Sleep(time.Millisecond); _ = s.Close() }()
		if err := s.Serve(&badListener{errs: []error{busy}}); !errors.Is(err, server.ErrClosed) {
			t.Error(err)
		}
	})
}

// C8: a function for events that blocks or panics changes no answer.
func TestBlockedEvents(t *testing.T) {
	calls := 0
	synctest.Test(t, func(t *testing.T) {
		gate := make(chan struct{})
		ln := pipe.Listen("192.0.2.10:48898")
		s, err := server.New(plc, server.WithRoute(clientID, clientIP), server.WithEvents(func(server.Event) {
			calls++
			<-gate
			panic("events")
		}))
		if err != nil {
			t.Fatal(err)
		}
		if err := s.AddSymbol(server.Symbol{Name: "a", Type: "INT", Writable: true}); err != nil {
			t.Fatal(err)
		}
		go func() { _ = s.Serve(ln) }()
		d := dial(t, &bench{Server: s, ln: ln})
		for range 1100 {
			if err := d.Write(t.Context(), server.SymbolGroup, 0, []byte{1, 2}); err != nil {
				t.Fatal(err)
			}
		}
		if n := s.Stats().EventsDropped; n < 76 {
			t.Errorf("%d events dropped", n)
		}
		_ = s.Close()
		close(gate)
		<-s.Done()
	})
	if calls != 1025 {
		t.Errorf("%d calls", calls)
	}
}

// C2, C3, C6: handlers use the server and a client of it, and handlers that
// time out again and again hold no more than their slots.
func TestReentrantAndRepeatedTimeouts(t *testing.T) {
	run(t, []server.Option{server.WithLimits(server.Limits{Handlers: 3})}, func(t *testing.T, b *bench) {
		d := dial(t, b, client.WithRequestTimeout(time.Minute))
		_ = b.HandleRead(1, func(ctx context.Context, _ server.Request) ([]byte, error) {
			_ = b.SetValue("Main.rw", []byte{7, 7})
			b.SetState(b.State())
			_ = b.HandleRead(2, func(context.Context, server.Request) ([]byte, error) { return []byte{byte(b.Stats().Handlers)}, nil })
			return d.Read(ctx, 2, 0, 1)
		})
		if got, err := d.Read(t.Context(), 1, 0, 1); err != nil || got[0] != 2 {
			t.Error(got, err)
		}
		gate := make(chan struct{})
		_ = b.HandleRead(3, func(context.Context, server.Request) ([]byte, error) { <-gate; return nil, nil })
		for range 100 {
			if _, err := d.Read(t.Context(), 3, 0, 1); err == nil {
				t.Error("no error")
			}
		}
		if s := b.Stats(); s.Handlers != 3 || s.HandlersBusy != 97 {
			t.Errorf("%+v", s)
		}
		close(gate)
	})
}

func FuzzServer(f *testing.F) {
	add, _ := adscodec.AddNotificationRequest{Group: server.SymbolGroup, Length: 1, Mode: 4}.Append(nil)
	f.Add(uint16(6), add)
	f.Add(uint16(2), adscodec.ReadRequest{Group: 0xF00B, Length: math.MaxUint32}.Append(nil))
	f.Add(uint16(9), append(binary.LittleEndian.AppendUint32(nil, 0xF003), 0, 0, 0, 0, 4, 0, 0, 0, 2, 0, 0, 0, 'a', 0))
	write := append(adscodec.ReadRequest{Group: 0xF081, Offset: 1, Length: 4}.Append(nil), 13, 0, 0, 0)
	f.Add(uint16(9), append(adscodec.ReadRequest{Group: server.SymbolGroup, Length: 1}.Append(write), 1))
	f.Add(uint16(9), adscodec.ReadRequest{Group: 0xF005, Offset: 1, Length: 9}.Append(append(adscodec.ReadRequest{Group: 0xF080, Offset: 1, Length: 13}.Append(nil), 12, 0, 0, 0)))
	f.Add(uint16(9), append(binary.LittleEndian.AppendUint32(nil, 0xF003), 0, 0, 0, 0, 4, 0, 0, 0, 4, 0, 0, 0, 'a', '#', 'b', 0))
	f.Fuzz(func(t *testing.T, cmd uint16, data []byte) {
		if len(data) > 1<<16 {
			return
		}
		ln := pipe.Listen("192.0.2.10:1")
		s, _ := server.New(plc, server.WithRoute(clientID, clientIP), server.WithLimits(server.Limits{FrameData: 1 << 16}))
		_ = s.AddSymbol(server.Symbol{Name: "ro", Type: "INT"})
		_ = s.AddSymbol(server.Symbol{Name: "a", Type: "INT", Writable: true})
		go func() { _ = s.Serve(ln) }()
		c, err := ln.Dialer("192.0.2.20:7")(t.Context(), "", "")
		if err != nil {
			t.Fatal(err)
		}
		r := raw{nil, transport.NewTCP(c, 1<<17, time.Second), c}
		if err := r.send(cmd, 4, data); err != nil {
			t.Fatal(err)
		}
		h, err := r.Next()
		if err != nil || h.InvokeID != 5 {
			t.Fatalf("no answer: %+v %v", h, err)
		}
		if ro, _ := s.Value("ro"); !bytes.Equal(ro, []byte{0, 0}) {
			t.Fatal("wrote a read-only symbol")
		}
		_ = c.Close()
		_ = s.Close()
		if m := s.Stats().Memory; m != 0 {
			t.Fatalf("%d bytes still counted", m)
		}
	})
}
