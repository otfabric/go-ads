// SPDX-License-Identifier: MIT

package server_test

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/internal/leakcheck"
	"github.com/otfabric/go-ads/internal/pipe"
	"github.com/otfabric/go-ads/server"
)

const notReady = adscodec.CodeNotReady

// Every way to read a symbol gives the code while it cannot be read, and the others go on.
func TestSetUnreadable(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		yard(t, b)
		d, ctx := dial(t, b), t.Context()
		type way struct {
			name string
			read func() ([]byte, error)
		}
		byAddress := func(name string, more uint32, n int) way {
			s := lookup(t, b, name)
			return way{fmt.Sprintf("%s+%d by address", name, more), func() ([]byte, error) { return d.Read(ctx, s.Group, s.Offset+more, n) }}
		}
		byHandle := func(name string) way {
			h, err := d.Open(ctx, name)
			if err != nil {
				t.Fatal(name, err)
			}
			return way{name + " by handle", func() ([]byte, error) { return h.Read(ctx) }}
		}
		byName := func(name string, n int) way {
			return way{name + " by name", func() ([]byte, error) { return d.ReadByName(ctx, name, n) }}
		}
		check := func(what string, want adscodec.ReturnCode, ways ...way) {
			t.Helper()
			for _, w := range ways {
				if v, err := w.read(); want == 0 && err != nil || want != 0 && (!errors.Is(err, want) || len(v) != 0) {
					t.Errorf("%s, %s: % x, %v; want the code %#x", what, w.name, v, err, uint32(want))
				}
			}
		}
		set := func(code adscodec.ReturnCode, names ...string) {
			t.Helper()
			if err := b.SetUnreadable(code, names...); err != nil {
				t.Fatal(err)
			}
		}
		speed := []way{byAddress("P.a.speed", 0, 4), byAddress("P.a.speed", 3, 1), byHandle("P.a.speed"), byName("P.a.speed", 4), byHandle("P.a"), byName("P.a", 16), byAddress("P.a", 0, 5)}
		others := []way{byHandle("P.a.state"), byAddress("P.a", 0, 4), byAddress("P.a", 8, 8), byHandle("P.b"), byName("Main.rw", 2)}
		set(notReady, "p.A.speed")
		check("a member", notReady, speed...)
		check("a member", 0, others...)
		if v, err := b.Value("P.a.speed"); err != nil || len(v) != 4 {
			t.Error("the application:", v, err)
		}

		// The later call counts for the bytes that both are about.
		set(adscodec.CodeBusy, "P.a", "P.b")
		check("the whole", adscodec.CodeBusy, append(speed, others[:4]...)...)
		set(0, "P.a.speed")
		check("without a member", 0, speed[:4]...)
		check("without a member", adscodec.CodeBusy, append(speed[4:], others[:4]...)...)
		set(0, "P.a", "P.b")
		check("over", 0, append(speed, others...)...)

		bit := []way{byHandle("Q.bits.x"), byAddress("Q.bits.x", 0, 1), byName("Q.bits.x", 1), byHandle("Q.bits")}
		set(notReady, "Q.bits.x", "P.list[3]")
		check("a bit", notReady, bit...)
		check("a bit", 0, way{"the bit before", func() ([]byte, error) {
			return d.Read(ctx, adscodec.GroupMemoryBit, lookup(t, b, "Q.bits.x").Offset-1, 1)
		}})
		check("an element", notReady, byHandle("P.list[3]"), byHandle("P.list"))
		check("an element", 0, byHandle("P.list[2]"), byHandle("P.list[4]"))
		set(0, "Q.bits.x")
		check("a bit", 0, bit...)

		read, _ := variant(t, d, "Q.any")
		value := []way{{"Q.any$ by handle", read}, byName(adscodec.VariantName("Q.any"), 100)}
		check("VARIANT", 0, value...)
		set(notReady, "Q.any")
		check("VARIANT", notReady, value...)
		set(0, "Q.any")
		check("VARIANT", 0, value...)

		// A write is no refusal, and does not end it either.
		at := lookup(t, b, "P.list").Offset
		if err := errors.Join(d.Write(ctx, server.SymbolGroup, at+4, []byte{7, 0}), b.SetValue("P.list[3]", []byte{8, 0})); err != nil {
			t.Error(err)
		}
		check("written", notReady, byHandle("P.list[3]"))

		// All of the names, or none.
		if err := b.SetUnreadable(notReady, "Main.rw", "Main.nope"); !errors.Is(err, server.ErrSymbol) {
			t.Error(err)
		}
		for _, c := range []adscodec.ReturnCode{0x6, 0x700, 0x7FF, 0x740} {
			if b.SetUnreadable(c, "Main.rw") == nil {
				t.Errorf("%#x is taken", uint32(c))
			}
		}
		check("refused", 0, byName("Main.rw", 2))
	})
}

// In a sum the item has the code. The form without codes fails as a whole.
func TestSetUnreadableSum(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		d, ctx := dial(t, b), t.Context()
		if err := errors.Join(b.SetValue("Main.rw", []byte{5, 6}), b.SetUnreadable(notReady, "Main.rw"), b.HandleRead(0x4040, func(context.Context, server.Request) ([]byte, error) { return []byte{9}, nil })); err != nil {
			t.Fatal(err)
		}
		items := []adscodec.ReadRequest{rd(server.SymbolGroup, 0, 2), rd(server.SymbolGroup, 2, 2), rd(server.SymbolGroup, 0, 1)}
		for name, sum := range map[string]func(context.Context, []adscodec.ReadRequest) ([]res, error){"0xF080": d.SumRead, "0xF083": d.SumReadEx, "0xF084": d.SumReadEx2} {
			for _, with := range [][]adscodec.ReadRequest{items, append(slices.Clone(items), rd(0x4040, 0, 1))} { // with a handler the sum runs elsewhere
				got, err := sum(ctx, with)
				if err != nil || got[0].Code != 0 || got[1].Code != notReady || got[2].Code != 0 || !slices.Equal(got[2].Data, []byte{1}) {
					t.Errorf("%s: %+v, %v", name, got, err)
				}
				for _, v := range got[1].Data {
					if v != 0 {
						t.Errorf("%s: the client has the value: % x", name, got[1].Data)
					}
				}
			}
		}
		got, err := d.SumReadWrite(ctx, []adscodec.ReadWriteRequest{rw(adscodec.GroupValueByName, 0, 2, []byte("Main.rw\x00")), rw(adscodec.GroupValueByName, 0, 2, []byte("Main.ro\x00"))})
		same(t, "by name", got, err, fail(notReady), res{Data: []byte{1, 0}})

		for _, more := range [][]adscodec.ReadRequest{nil, {rd(0x4040, 0, 1)}} {
			all := append(slices.Clone(items), more...)
			_, err := d.ReadWrite(ctx, adscodec.GroupSumRead, 0, 5+len(more), adscodec.AppendSumReadRequest(nil, all))
			code(t, "without codes", err, notReady)
			if v, err := d.ReadWrite(ctx, adscodec.GroupSumRead, 0, 3+len(more), adscodec.AppendSumReadRequest(nil, slices.Delete(all, 1, 2))); err != nil || v[2] != 1 {
				t.Errorf("without codes, the others: %s, %v", hex.EncodeToString(v), err)
			}
		}
	})
}

// seen keeps what a subscription got: the first byte of each sample, or -1.
type seen struct {
	mu  sync.Mutex
	got []int
}

func (s *seen) add(in client.Sample) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := -1
	if len(in.Data) > 0 {
		v = int(in.Data[0])
	}
	s.got = append(s.got, v)
}

func (s *seen) want(t *testing.T, what string, want ...int) {
	t.Helper()
	time.Sleep(time.Second)
	synctest.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	if !slices.Equal(s.got, want) {
		t.Errorf("%s: samples %v, want %v", what, s.got, want)
	}
	s.got = nil
}

// A subscription stays: one sample without data takes the value back, and the next value
// comes also when it is the one of before.
func TestSetUnreadableSubscription(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		d, ctx := dial(t, b), t.Context()
		subscribe := func(name string, r client.SubscribeRequest) *seen {
			t.Helper()
			h, err := d.Open(ctx, name)
			if err != nil {
				t.Fatal(err)
			}
			got := &seen{}
			if _, err := h.Subscribe(ctx, r, got.add); err != nil {
				t.Fatal(name, err)
			}
			return got
		}
		set := func(code adscodec.ReturnCode) {
			t.Helper()
			if err := b.SetUnreadable(code, "Main.ro"); err != nil {
				t.Fatal(err)
			}
		}
		fast := client.SubscribeRequest{Cycle: 100 * time.Millisecond}
		ro, late, other := subscribe("Main.ro", fast), subscribe("Main.ro", client.SubscribeRequest{Cycle: 100 * time.Millisecond, MaxDelay: 150 * time.Millisecond}), subscribe("Main.rw", fast)
		cyclic := subscribe("Main.ro", client.SubscribeRequest{Mode: adscodec.TransCyclic, Cycle: 400 * time.Millisecond})
		ro.want(t, "the first", 1)
		late.want(t, "the first, delayed", 1)
		other.want(t, "the first", 0)
		set(notReady)
		time.Sleep(time.Second)
		cyclic.mu.Lock()
		if n := len(cyclic.got); n < 3 || cyclic.got[n-1] != -1 || slices.Index(cyclic.got, -1) != n-1 {
			t.Error("cyclic:", cyclic.got)
		}
		cyclic.got = nil
		cyclic.mu.Unlock()
		set(adscodec.CodeBusy) // another reason is no news
		ro.want(t, "unreadable", -1)
		late.want(t, "unreadable, delayed", -1)
		cyclic.want(t, "unreadable for longer")

		fresh := subscribe("Main.ro", fast)
		fresh.want(t, "a new one has no value to take back")
		if err := b.SetValue("Main.ro", []byte{4, 0}); err != nil {
			t.Fatal(err)
		}
		ro.want(t, "a value that nobody can read")
		if err := b.SetValue("Main.ro", []byte{1, 0}); err != nil {
			t.Fatal(err)
		}
		set(0)
		ro.want(t, "the same value again", 1)
		late.want(t, "the same value again, delayed", 1)
		fresh.want(t, "the first value of the new one", 1)
		other.want(t, "nothing")

		// Between two cycles nobody saw it.
		set(notReady)
		set(0)
		ro.want(t, "a moment")
	})
}

// A value that still waits for its delay comes before the sample that takes it back. Many
// subscriptions at once need more than one frame.
func TestSetUnreadableMany(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		d, ctx := dial(t, b), t.Context()
		const n = 400
		all := make([]*seen, n)
		for i := range all {
			all[i] = &seen{}
			if _, err := d.Subscribe(ctx, client.SubscribeRequest{Length: 2, Group: server.SymbolGroup, Cycle: 10 * time.Second, MaxDelay: time.Minute}, all[i].add); err != nil {
				t.Fatal(err)
			}
		}
		time.Sleep(time.Second) // the first samples wait in the server
		if err := b.SetUnreadable(notReady, "Main.ro"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Second) // one cycle, and not two
		for i, s := range all {
			s.mu.Lock()
			if !slices.Equal(s.got, []int{1, -1}) {
				t.Fatalf("subscription %d: %v", i, s.got)
			}
			s.mu.Unlock()
		}
	})
}

// The Session of package client takes the sample without data as the end, and subscribes
// again. It says that there is no value, and has the next one.
func TestSetUnreadableSession(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		s, err := client.DialSession(t.Context(), "plc", client.Reconnect{}, client.WithPruning(), client.WithDialer(b.ln.Dialer("192.0.2.20:5000")))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = s.Close() }()
		var mu sync.Mutex
		var got []string
		if _, err := s.Subscribe(t.Context(), plc, "Main.ro", client.SubscribeRequest{Cycle: 100 * time.Millisecond}, func(u client.Update) {
			mu.Lock()
			defer mu.Unlock()
			if u.Gap != nil {
				got = append(got, "gap")
				return
			}
			got = append(got, hex.EncodeToString(u.Sample.Data))
		}); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			time.Sleep(time.Minute)
			if err := b.SetUnreadable(notReady, "Main.ro"); err != nil {
				t.Fatal(err)
			}
			time.Sleep(time.Minute)
			if err := b.SetUnreadable(0, "Main.ro"); err != nil {
				t.Fatal(err)
			}
		}
		time.Sleep(time.Minute)
		mu.Lock()
		defer mu.Unlock()
		if want := []string{"0100", "gap", "0100", "gap", "0100"}; !slices.Equal(got, want) {
			t.Errorf("%q, want %q", got, want)
		}
		// It does not release what it had, so each interruption leaves one subscription at the
		// server. The client deletes these with WithPruning, and only then.
		c, err := s.Client()
		if err != nil {
			t.Fatal(err)
		}
		if n := c.Stats().Pruned; n != 2 {
			t.Errorf("%d subscriptions were left, want 2", n)
		}
	})
}

// An online change keeps the code of what it keeps the value of, wherever the bytes are now.
func TestSetUnreadableReplace(t *testing.T) {
	for _, online := range []bool{true, false} {
		run(t, nil, func(t *testing.T, b *bench) {
			if _, err := b.OnlineChange(before()); err != nil {
				t.Fatal(err)
			}
			if err := b.SetUnreadable(notReady, "M.same.b", "M.kept", "M.wide", "M.bits.x", "M.v"); err != nil {
				t.Fatal(err)
			}
			replace, want := b.OnlineChange, map[string]bool{"M.same": true, "M.same.b": true, "M.kept": true, "M.bits.x": true, "M.v$": true}
			if !online {
				replace, want = b.Restart, map[string]bool{"M.kept": true}
			}
			if _, err := replace(after()); err != nil {
				t.Fatal(err)
			}
			d, ctx := dial(t, b), t.Context()
			for _, name := range []string{"M.same", "M.same.a", "M.same.b", "M.kept", "M.wide", "M.bits.x", "M.first", "M.new", "M.v$"} {
				_, err := d.ReadByName(ctx, name, 100)
				if want[name] != errors.Is(err, notReady) || !want[name] && err != nil {
					t.Errorf("online %v, %s: %v", online, name, err)
				}
			}
		})
	}
}

// A program says which of its symbols cannot be read. That goes over what was kept, and a
// program that is not valid changes nothing, not even a VARIANT that stays.
func TestProgramUnreadable(t *testing.T) {
	for _, online := range []bool{true, false} {
		run(t, nil, func(t *testing.T, b *bench) {
			if _, err := b.OnlineChange(before()); err != nil {
				t.Fatal(err)
			}
			if err := b.SetUnreadable(notReady, "M.same", "M.kept", "M.v"); err != nil {
				t.Fatal(err)
			}
			d, ctx := dial(t, b), t.Context()
			check := func(what string, want map[string]adscodec.ReturnCode, names ...string) {
				t.Helper()
				d := d
				if !online {
					d = dial(t, b) // the connection ended with the program
				}
				for _, name := range names {
					if _, err := d.ReadByName(ctx, name, 100); want[name] != 0 && !errors.Is(err, want[name]) || want[name] == 0 && err != nil {
						t.Errorf("online %v, %s, %s: %v", online, what, name, err)
					}
				}
			}
			replace := b.OnlineChange
			if !online {
				replace = b.Restart
			}
			p := after()
			all := []server.Unreadable{{Code: 0, Names: []string{"M.same.a", "M.kept", "M.v"}}, {Code: notReady, Names: []string{"M.new", "M.first"}}, {Code: adscodec.CodeBusy, Names: []string{"M.new[1]"}}}
			for _, wrong := range []server.Unreadable{{Code: notReady, Names: []string{"M.nope"}}, {Code: 0x6, Names: []string{"M.new"}}} {
				p.Unreadable = append(slices.Clone(all), wrong)
				if _, err := replace(p); err == nil {
					t.Error("it is taken:", wrong)
				}
			}
			check("not valid", map[string]adscodec.ReturnCode{"M.same.a": notReady, "M.kept": notReady, "M.v$": notReady}, "M.same.a", "M.kept", "M.v$", "M.gone")
			p.Unreadable = all
			if _, err := replace(p); err != nil {
				t.Fatal(err)
			}
			want := map[string]adscodec.ReturnCode{"M.first": notReady, "M.new[0]": notReady, "M.new[1]": adscodec.CodeBusy, "M.new[2]": notReady, "M.new": notReady}
			if online {
				want["M.same.b"] = notReady
			}
			check("replaced", want, "M.first", "M.new", "M.new[0]", "M.new[1]", "M.new[2]", "M.same.a", "M.same.b", "M.kept", "M.v$", "M.mode")
		})
	}
}

// A new symbol comes with its code: clients that read it and subscribe to it all the time never
// have the zeros that it begins with. In real time, so that they are busy at each change.
func TestProgramUnreadableWhileClientsWork(t *testing.T) {
	leakcheck.Check(t)
	ln := pipe.Listen("192.0.2.10:48898")
	b, err := server.New(plc, server.WithRoute(clientID, clientIP))
	must(t, err)
	without := server.Program{Symbols: []adscodec.Symbol{symbolOf("M.stays", "INT", 2, 0)}}
	with := without
	with.Symbols = append(slices.Clone(without.Symbols), symbolOf("M.new", "INT", 2, 0))
	with.Unreadable = []server.Unreadable{{Code: notReady, Names: []string{"M.new"}}}
	_, err = b.OnlineChange(without)
	must(t, err)
	served := running(func() error { return b.Serve(ln) })
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()

	stop := make(chan struct{})
	var all sync.WaitGroup
	var values, refused, sampled atomic.Int64
	for i := range 4 {
		c, err := client.Dial(ctx, "plc", client.WithDialer(ln.Dialer(fmt.Sprintf("192.0.2.20:%d", 5000+i))))
		must(t, err)
		d := c.Device(plc)
		read := func() {
			switch v, err := d.ReadByName(ctx, "M.new", 2); {
			case err == nil && v[0] == 0:
				t.Errorf("read % x", v)
			case err == nil:
				values.Add(1)
			case errors.Is(err, notReady):
				refused.Add(1)
			case !errors.Is(err, adscodec.CodeSymbolNotFound):
				t.Error(err)
			}
		}
		subscribe := func() {
			h, err := d.OpenHandle(ctx, "M.new")
			if err != nil {
				return // it is not there now
			}
			sub, err := h.Subscribe(ctx, client.SubscribeRequest{Length: 2, Cycle: time.Millisecond}, func(s client.Sample) {
				if len(s.Data) > 0 && s.Data[0] == 0 {
					t.Errorf("a sample % x", s.Data)
				}
				sampled.Add(1)
			})
			if err == nil {
				time.Sleep(3 * time.Millisecond)
				_ = sub.Unsubscribe(ctx) // it can be gone
			}
			_ = h.Close(ctx)
		}
		all.Go(func() {
			defer func() { _ = c.Close(); <-c.Done() }()
			for {
				select {
				case <-stop:
					return
				default:
				}
				if i == 0 {
					subscribe()
				} else {
					read()
				}
			}
		})
	}
	for n := range 1500 {
		_, err := b.OnlineChange(with)
		must(t, err)
		if n%10 == 0 { // the value is known after a while
			time.Sleep(time.Millisecond)
			must(t, b.SetValue("M.new", []byte{1, 1}), b.SetUnreadable(0, "M.new"))
			time.Sleep(5 * time.Millisecond)
		}
		_, err = b.OnlineChange(without)
		must(t, err)
	}
	close(stop)
	all.Wait()
	must(t, b.Close())
	<-served
	if values.Load() == 0 || refused.Load() == 0 || sampled.Load() == 0 {
		t.Errorf("the test saw %d values, %d refusals and %d samples", values.Load(), refused.Load(), sampled.Load())
	}
}

// Values, codes, reads and writes from many goroutines: a client never reads a value that was
// set after it could not be read any more.
func TestSetUnreadableRace(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		d, ctx := dial(t, b), t.Context()
		b.HandleWrite(func(context.Context, server.Request, []server.WrittenPart) error { return nil })
		if err := b.SetValue("Main.ro", []byte{1, 1}); err != nil {
			t.Fatal(err)
		}
		stop := make(chan struct{})
		var wg sync.WaitGroup
		wg.Go(func() {
			for range 300 {
				_ = b.SetUnreadable(notReady, "Main.ro", "Main.rw")
				_ = b.SetValue("Main.ro", []byte{0xEE, 0xEE})
				_ = b.SetValue("Main.ro", []byte{1, 1})
				_ = b.SetUnreadable(0, "Main.rw", "Main.ro")
				time.Sleep(time.Millisecond)
			}
			close(stop)
		})
		got := &seen{}
		if _, err := d.Subscribe(ctx, client.SubscribeRequest{Group: server.SymbolGroup, Length: 2, Cycle: time.Millisecond}, got.add); err != nil {
			t.Fatal(err)
		}
		for i := range 4 {
			wg.Go(func() {
				for {
					select {
					case <-stop:
						return
					default:
					}
					if v, err := d.Read(ctx, server.SymbolGroup, 0, 2); err == nil && !slices.Equal(v, []byte{1, 1}) || err != nil && !errors.Is(err, notReady) {
						t.Errorf("% x, %v", v, err)
						return
					}
					if got, err := d.SumRead(ctx, []adscodec.ReadRequest{rd(server.SymbolGroup, 0, 2), rd(server.SymbolGroup, 2, 2)}); err != nil || got[0].Code != got[1].Code {
						t.Errorf("one moment: %+v, %v", got, err)
						return
					}
					if err := d.Write(ctx, server.SymbolGroup, 2, []byte{byte(i), 0}); err != nil {
						t.Error(err)
						return
					}
					time.Sleep(100 * time.Microsecond)
				}
			})
		}
		wg.Wait()
		got.mu.Lock()
		defer got.mu.Unlock()
		if slices.ContainsFunc(got.got, func(v int) bool { return v == 0xEE }) {
			t.Error("a sample has a value that could not be read")
		}
	})
}
