// SPDX-License-Identifier: MIT

package reference_test

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/internal/pipe"
	"github.com/otfabric/go-ads/internal/transaction"
	"github.com/otfabric/go-ads/internal/transaction/contract"
	"github.com/otfabric/go-ads/internal/transaction/reference"
	"github.com/otfabric/go-ads/server"
)

var (
	plc    = ams.Addr{NetID: ams.NetID{192, 0, 2, 10, 1, 1}, Port: 851}
	schema = transaction.Schema{1, 2, 3}
	config = reference.Config{Name: "Main.recipe", Values: "ST_Recipe", Target: "Main.active", Schema: schema,
		Revision: transaction.Revision{OnlineChanges: 3, Timestamp: 1700000000}, Records: 4, Reserved: 1, Previous: 1}
)

func newServer(t *testing.T) *server.Server {
	t.Helper()
	s, err := server.New(plc, server.WithRoute(ams.NetID{192, 0, 2, 20, 1, 1}, netip.MustParseAddr("192.0.2.20")))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddTypes(adscodec.DataType{Name: "ST_Recipe", DataType: 65, Size: 8, Members: []adscodec.DataType{
		{Name: "speed", Type: "DINT", DataType: 3, Size: 4}, {Name: "limit", Type: "DINT", DataType: 3, Size: 4, Offset: 4}}}); err != nil {
		t.Fatal(err)
	}
	return s
}

// bench is a block on a server in a synctest bubble.
type bench struct {
	*reference.Block
	t  *testing.T
	s  *server.Server
	ln *pipe.Listener
}

func run(t *testing.T, change func(*reference.Config), test func(t *testing.T, b *bench)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		cfg := config
		if change != nil {
			change(&cfg)
		}
		b := &bench{t: t, s: newServer(t), ln: pipe.Listen("192.0.2.10:48898")}
		var err error
		if b.Block, err = reference.New(b.s, cfg); err != nil {
			t.Fatal(err)
		}
		served := make(chan struct{})
		go func() { _ = b.s.Serve(b.ln); close(served) }()
		defer func() {
			_ = b.s.Close()
			<-served
			if err := b.s.Wait(context.Background()); err != nil {
				t.Error(err)
			}
		}()
		test(t, b)
	})
}

// submitFrame is the size of a call of Submit as the client writes it, behind
// the TCP header: the AMS header, that of a ReadWrite, the identity and the values.
const submitFrame = 32 + 16 + contract.IdentitySize + 8

// cutter ends the connection instead of passing on the answer to a Submit.
type cutter struct {
	net.Conn
	lose *atomic.Bool
	cut  atomic.Bool
}

func (c *cutter) Write(p []byte) (int, error) {
	if len(p) == submitFrame && c.lose.Load() {
		c.cut.Store(true)
	}
	return c.Conn.Write(p)
}

func (c *cutter) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if c.cut.Load() { // the server has answered, so the method ran
		_ = c.Close()
		return 0, net.ErrClosed
	}
	return n, err
}

// peer calls the block as a client in another process does.
type peer struct {
	t     *testing.T
	d     *client.Device
	types *client.Types
	lose  atomic.Bool // the answer to the next Submit, with the connection
}

func (b *bench) dial() *peer {
	b.t.Helper()
	p := &peer{t: b.t}
	c, err := client.Dial(b.t.Context(), "plc", client.WithDialer(func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := b.ln.Dialer("192.0.2.20:5000")(ctx, network, address)
		return &cutter{Conn: conn, lose: &p.lose}, err
	}))
	if err != nil {
		b.t.Fatal(err)
	}
	b.t.Cleanup(func() { _ = c.Close(); <-c.Done() })
	p.d = c.Device(plc)
	p.read()
	return p
}

func (p *peer) read() {
	p.t.Helper()
	var err error
	if p.types, err = p.d.Types(p.t.Context()); err != nil {
		p.t.Fatal(err)
	}
}

func (p *peer) call(method string, in map[string]any) (any, error) {
	r, err := p.d.CallMethod(p.t.Context(), p.types, "Main.recipe", method, in)
	return r.Return, err
}

func (p *peer) describe() transaction.Description {
	p.t.Helper()
	v, err := p.call(contract.Describe, nil)
	if err != nil {
		p.t.Fatal(err)
	}
	d, err := contract.ToDescription(v)
	if err != nil {
		p.t.Fatal(err)
	}
	return d
}

func recipe(speed int) map[string]any { return map[string]any{"speed": speed, "limit": 2 * speed} }

func encoded(speed int) []byte {
	b := binary.LittleEndian.AppendUint32(nil, uint32(speed))
	return binary.LittleEndian.AppendUint32(b, uint32(2*speed))
}

func (p *peer) prepare(speed int) *transaction.Tracker {
	p.t.Helper()
	r := p.types.Revision()
	tr, err := transaction.Prepare(p.describe(), schema, transaction.Revision{OnlineChanges: r.OnlineChanges, Timestamp: r.Timestamp}, encoded(speed))
	if err != nil {
		p.t.Fatal(err)
	}
	return tr
}

// tell passes the answer to the tracker, or that there is none.
func (p *peer) tell(tr *transaction.Tracker, v any, err error) (transaction.Reply, error) {
	p.t.Helper()
	if err != nil {
		if errors.Is(err, client.ErrNotSent) {
			tr.NotSent()
		} else {
			tr.Lost()
		}
		return transaction.Reply{}, err
	}
	r, err := contract.ToReply(v)
	if err != nil {
		p.t.Fatal(err)
	}
	tr.Answered(r)
	return r, nil
}

func (p *peer) submit(tr *transaction.Tracker, speed int) (transaction.Reply, error) {
	p.t.Helper()
	if err := tr.Submitting(encoded(speed)); err != nil {
		p.t.Fatal(err)
	}
	v, err := p.call(contract.Submit, map[string]any{contract.Identity: contract.FromIdentity(tr.Identity()), contract.Values: recipe(speed)})
	return p.tell(tr, v, err)
}

func (p *peer) mustSubmit(tr *transaction.Tracker, speed int) transaction.Reply {
	p.t.Helper()
	r, err := p.submit(tr, speed)
	if err != nil {
		p.t.Fatal(err)
	}
	return r
}

func (p *peer) ask(method string, tr *transaction.Tracker) transaction.Reply {
	p.t.Helper()
	v, err := p.call(method, map[string]any{contract.Identity: contract.FromIdentity(tr.Identity())})
	if err != nil {
		tr.Lost()
		p.t.Fatal(err)
	}
	r, _ := p.tell(tr, v, nil)
	return r
}

func want[T comparable](t *testing.T, what string, got, want T) {
	t.Helper()
	if got != want {
		t.Errorf("%s: got %v, want %v", what, got, want)
	}
}

func (b *bench) active(speed int) {
	b.t.Helper()
	v, err := b.s.Value("Main.active")
	if err != nil || string(v) != string(encoded(speed)) {
		b.t.Errorf("the variables hold % x, %v; want the values for %d", v, err, speed)
	}
}

func TestApplyAndCancel(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		p := b.dial()
		want(t, "free", p.describe().FreeForSubmit, 3)
		first, second := p.prepare(10), p.prepare(20)
		p.mustSubmit(first, 10)
		p.mustSubmit(second, 20)
		want(t, "before the cycle", first.Outcome(), transaction.Pending)
		b.active(0)
		want(t, "cancel requested", p.ask(contract.Cancel, second).Record.CancelRequested, true)
		b.Cycle()
		p.ask(contract.Status, first)
		p.ask(contract.Status, second)
		want(t, "first", first.Outcome(), transaction.Applied)
		want(t, "second", second.Outcome(), transaction.Cancelled)
		b.active(10)

		// A cancellation that comes first keeps out the Submit after it.
		late := p.prepare(30)
		p.ask(contract.Cancel, late)
		p.mustSubmit(late, 30)
		b.Cycle()
		want(t, "late", p.ask(contract.Status, late).Record.State, transaction.StateCancelled)
		b.active(10)
		other := first.Identity()
		other.Schema[0]++
		want(t, "another receipt", p.ask(contract.Cancel, transaction.Restore(other)).Answer, transaction.RefusedOther)
	})
}

// The answer to Submit is lost with the connection. A new process has only the
// receipt, and finds out what happened.
func TestLostAnswer(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		p := b.dial()
		tr := p.prepare(10)
		p.lose.Store(true)
		if _, err := p.submit(tr, 10); !errors.Is(err, client.ErrOutcomeUnknown) {
			t.Fatal(err)
		}
		want(t, "after the loss", tr.Outcome(), transaction.Unknown)

		q := b.dial()
		restored := transaction.Restore(tr.Identity())
		q.ask(contract.Status, restored)
		want(t, "restored", restored.Outcome(), transaction.Pending)
		q.mustSubmit(restored, 10) // applies nothing twice
		b.Cycle()
		b.Cycle()
		q.ask(contract.Status, restored)
		want(t, "restored", restored.Outcome(), transaction.Applied)
		want(t, "submit again", q.mustSubmit(restored, 10).Record.State, transaction.StateApplied)
		want(t, "used records", 3-q.describe().FreeForSubmit, 1)
		b.active(10)
	})
}

func TestOnlineChange(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		p := b.dial()
		want(t, "online changes", p.types.Revision().OnlineChanges, 3)
		pending, old := p.prepare(10), p.prepare(20)
		p.mustSubmit(pending, 10)
		b.OnlineChange(true)
		if _, err := p.submit(old, 20); !errors.Is(err, client.ErrStaleTypes) {
			t.Fatal(err)
		}
		want(t, "old types", old.Outcome(), transaction.NotSent)

		p.read()
		r := p.mustSubmit(old, 20)
		want(t, "old revision", old.Outcome(), transaction.Rejected)
		want(t, "reason", r.Record.Reason, transaction.ReasonRevision)
		b.Cycle()
		p.ask(contract.Status, pending) // the receipt works after the change
		want(t, "pending at the change", pending.Outcome(), transaction.Rejected)
		b.active(0)

		tr := p.prepare(30)
		p.mustSubmit(tr, 30)
		b.OnlineChange(false)
		p.read()
		want(t, "records initialized", p.ask(contract.Cancel, tr).Answer, transaction.RefusedGeneration)
		want(t, "records initialized", tr.Outcome(), transaction.Unknown)
		b.Cycle()
		b.active(0)
	})
}

func TestRestart(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench) {
		p := b.dial()
		tr := p.prepare(10)
		p.mustSubmit(tr, 10)
		b.Stop()
		_, err := p.call(contract.Describe, nil)
		want(t, "stopped", errors.Is(err, adscodec.CodeInvalidState), true)
		_, err = p.submit(tr, 10)
		want(t, "stopped", errors.Is(err, client.ErrOutcomeUnknown), true)
		b.Restart(true)
		p.ask(contract.Status, tr)
		want(t, "with records", tr.Outcome(), transaction.Rejected)

		tr = p.prepare(20)
		p.mustSubmit(tr, 20)
		before := p.describe().Generation
		b.Stop()
		b.Restart(false)
		want(t, "another generation", p.describe().Generation != before, true)
		want(t, "without records", p.ask(contract.Status, tr).Answer, transaction.RefusedGeneration)

		b.Download(1700000001)
		p.read()
		want(t, "online changes", p.types.Revision().OnlineChanges, 0)
		want(t, "compiled", p.types.Revision().Timestamp, 1700000001)
		tr = p.prepare(30)
		p.mustSubmit(tr, 30)
		b.Cycle()
		b.active(30)
	})
}

func TestRefused(t *testing.T) {
	names := byte(0)
	run(t, func(c *reference.Config) {
		c.EndWhenFull = true
		c.Check = func(v []byte) bool { return v[0] != 99 }
		c.NewGeneration = func() (transaction.Generation, bool) { names++; return transaction.Generation{names}, names != 2 }
	}, func(t *testing.T, b *bench) {
		p := b.dial()
		bad := p.prepare(99)
		p.mustSubmit(bad, 99)
		b.Cycle()
		want(t, "values", p.ask(contract.Status, bad).Record.Reason, transaction.ReasonValues)
		b.active(0)
		want(t, "no record", p.ask(contract.Status, p.prepare(1)).Answer, transaction.AnswerNoRecord)

		p.mustSubmit(p.prepare(10), 10)
		p.mustSubmit(p.prepare(20), 20)
		want(t, "full", p.mustSubmit(p.prepare(30), 30).Answer, transaction.RefusedFull)
		b.Cycle()
		want(t, "closing", p.describe().Closing, true)
		want(t, "closing", p.mustSubmit(p.prepare(30), 30).Answer, transaction.RefusedClosing)
		b.Cycle() // decides the last one, and gets no new generation
		want(t, "generation", p.describe().Generation, transaction.Generation{1})
		b.active(20)
		b.Cycle()
		want(t, "generation", p.describe().Generation, transaction.Generation{3})
		b.EndGeneration()
		want(t, "closing", p.describe().Closing, true)
	})
}

// A target that was a part of a structure could be hidden by a symbol that was
// added later under its name. The values then went nowhere, with an outcome
// applied.
func TestTargetIsFixed(t *testing.T) {
	run(t, func(c *reference.Config) { c.Target = "Main.plant.recipe" }, func(t *testing.T, b *bench) {
		p := b.dial()
		if err := b.s.AddTypes(adscodec.DataType{Name: "ST_Plant", DataType: 65, Size: 8, Members: []adscodec.DataType{
			{Name: "recipe", Type: "ST_Recipe", DataType: 65, Size: 8}}}); err != nil {
			t.Fatal(err)
		}
		if err := b.s.AddSymbol(server.Symbol{Name: "Main.plant", Type: "ST_Plant"}); err != nil {
			t.Fatal(err)
		}
		if err := b.s.AddSymbol(server.Symbol{Name: "main.PLANT.recipe", Type: "DINT"}); !errors.Is(err, server.ErrSymbol) {
			t.Error(err)
		}
		p.read()
		tr := p.prepare(10)
		p.mustSubmit(tr, 10)
		b.Cycle()
		p.ask(contract.Status, tr)
		want(t, "outcome", tr.Outcome(), transaction.Applied)
		v, err := b.s.Value("Main.plant.recipe")
		if err != nil || string(v) != string(encoded(10)) {
			t.Errorf("the target holds % x, %v", v, err)
		}
		// Clients cannot write it past the transactions.
		h, err := p.d.OpenTyped(t.Context(), p.types, "Main.plant.recipe")
		if err != nil {
			t.Fatal(err)
		}
		want(t, "write", errors.Is(h.Write(t.Context(), recipe(1)), adscodec.CodeInvalidAccess), true)
	})
}

// Several clients at once with a running task. Each finds out what happened to
// its own transaction, and the variables hold the values of one of them.
func TestRun(t *testing.T) {
	run(t, func(c *reference.Config) { c.Records, c.Previous, c.EndWhenFull = 8, 1000, true }, func(t *testing.T, b *bench) {
		ctx, stop := context.WithCancel(t.Context())
		task := make(chan struct{})
		go func() { b.Run(ctx, 10*time.Millisecond); close(task) }()
		var applied, refused atomic.Int32
		var wg sync.WaitGroup
		for c := range 4 {
			p := b.dial()
			wg.Go(func() {
				for i := range 25 {
					speed := 100*c + i + 1
					tr := p.prepare(speed)
					r, err := p.submit(tr, speed)
					for ; err == nil && tr.Outcome() == transaction.Pending; time.Sleep(3 * time.Millisecond) {
						p.ask(contract.Status, tr)
					}
					switch {
					case err != nil:
						t.Error(err)
					case tr.Outcome() == transaction.Applied:
						applied.Add(1)
					case r.Answer == transaction.RefusedFull || r.Answer == transaction.RefusedClosing || r.Answer == transaction.RefusedGeneration:
						refused.Add(1)
						time.Sleep(10 * time.Millisecond)
					default:
						t.Errorf("%v after %v", tr.Outcome(), r.Answer)
					}
					v, _ := b.s.Value("Main.active")
					if n := binary.LittleEndian.Uint32(v); binary.LittleEndian.Uint32(v[4:]) != 2*n {
						t.Errorf("a mix: % x", v)
					}
				}
			})
		}
		wg.Wait()
		stop()
		<-task
		if applied.Load() == 0 || applied.Load()+refused.Load() != 100 {
			t.Errorf("%d applied and %d refused", applied.Load(), refused.Load())
		}
	})
}

func TestNewRefused(t *testing.T) {
	for name, change := range map[string]func(*server.Server, *reference.Config){
		// It has the size of the values, and not their type.
		"target": func(s *server.Server, _ *reference.Config) {
			if err := s.AddSymbol(server.Symbol{Name: "Main.active", Type: "LREAL"}); err != nil {
				t.Fatal(err)
			}
		},
		"records": func(_ *server.Server, c *reference.Config) { c.Records = 0 },
		"types": func(s *server.Server, _ *reference.Config) {
			if err := s.AddTypes(contract.Types()...); err != nil {
				t.Fatal(err)
			}
		},
		"name":   func(_ *server.Server, c *reference.Config) { c.Name = "Main.active" },
		"values": func(_ *server.Server, c *reference.Config) { c.Values = "ST_None" },
		"address": func(s *server.Server, c *reference.Config) { // no method takes one
			c.Values = "ST_Address"
			if err := s.AddTypes(adscodec.DataType{Name: "ST_Address", DataType: 65, Size: 8, Members: []adscodec.DataType{
				{Name: "p", Type: "POINTER TO DINT", DataType: 65, Size: 8}}}); err != nil {
				t.Fatal(err)
			}
		},
	} {
		s, cfg := newServer(t), config
		change(s, &cfg)
		if _, err := reference.New(s, cfg); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}
