// SPDX-License-Identifier: MIT

package transaction_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"net"
	"net/netip"
	"strings"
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
	"github.com/otfabric/go-ads/internal/transaction/model"
	"github.com/otfabric/go-ads/internal/transaction/reference"
	"github.com/otfabric/go-ads/server"
)

var (
	plc    = ams.Addr{NetID: ams.NetID{192, 0, 2, 10, 1, 1}, Port: 851}
	schema = transaction.Schema{1, 2, 3}
	config = reference.Config{Name: "Main.recipe", Values: "ST_Recipe", Target: "Main.active", Schema: model.Schema(schema),
		Revision: model.Revision{OnlineChanges: 3, Timestamp: 1700000000}, Records: 4, Reserved: 1, Previous: 1}
	recipeType = adscodec.DataType{Name: "ST_Recipe", DataType: 65, Size: 8, Members: []adscodec.DataType{
		{Name: "speed", Type: "DINT", DataType: 3, Size: 4}, {Name: "limit", Type: "DINT", DataType: 3, Size: 4, Offset: 4}}}
)

func recipe(speed int) map[string]any { return map[string]any{"speed": speed, "limit": 2 * speed} }

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func want[T comparable](t *testing.T, what string, got, want T) {
	t.Helper()
	if got != want {
		t.Errorf("%s: got %v, want %v", what, got, want)
	}
}

// outcomes are the errors of which an unsettled transaction has exactly one.
var outcomes = map[transaction.Outcome]error{
	transaction.NotSent: client.ErrNotSent, transaction.Unknown: client.ErrOutcomeUnknown, transaction.Pending: transaction.ErrPending}

// expect checks a result with its error: exactly the one of the outcome, and
// the causes.
func expect(t *testing.T, what string, r transaction.Result, err error, o transaction.Outcome, causes ...error) {
	t.Helper()
	if r.Outcome != o {
		t.Errorf("%s: %v, want %v (%v)", what, r.Outcome, o, err)
	}
	for other, sentinel := range outcomes {
		if errors.Is(err, sentinel) != (other == o) {
			t.Errorf("%s: %v: the error does not agree on %v: %v", what, o, sentinel, err)
		}
	}
	for _, c := range causes {
		if !errors.Is(err, c) {
			t.Errorf("%s: %v, want %v", what, err, c)
		}
	}
	if (err == nil) != (o.Final() && causes == nil) {
		t.Errorf("%s: %v with the error %v", what, o, err)
	}
}

// bench is a server in a synctest bubble.
type bench struct {
	t  *testing.T
	s  *server.Server
	ln *pipe.Listener
}

func serve(t *testing.T, test func(t *testing.T, b *bench)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		s := must(server.New(plc, server.WithRoute(ams.NetID{192, 0, 2, 20, 1, 1}, netip.MustParseAddr("192.0.2.20"))))
		b := &bench{t: t, s: s, ln: pipe.Listen("192.0.2.10:48898")}
		served := make(chan struct{})
		go func() { _ = s.Serve(b.ln); close(served) }()
		defer func() {
			_ = s.Close()
			<-served
			if err := s.Wait(context.Background()); err != nil {
				t.Error(err)
			}
		}()
		test(t, b)
	})
}

// run serves the reference implementation of the contract.
func run(t *testing.T, change func(*reference.Config), test func(t *testing.T, b *bench, program *reference.Block)) {
	t.Helper()
	serve(t, func(t *testing.T, b *bench) {
		if err := b.s.AddTypes(recipeType); err != nil {
			t.Fatal(err)
		}
		cfg := config
		if change != nil {
			change(&cfg)
		}
		test(t, b, must(reference.New(b.s, cfg)))
	})
}

// calls of the methods as the client writes them, behind the TCP header: the
// AMS header, that of a ReadWrite, the identity and the values.
const (
	askFrame    = 32 + 16 + contract.IdentitySize
	submitFrame = askFrame + 8
)

// line is a connection that can lose the frame of a call, or its answer.
type line struct {
	net.Conn
	p   *peer
	cut atomic.Bool
}

func (l *line) Write(b []byte) (int, error) {
	if l.p.write != nil {
		l.p.write(b)
	}
	if int64(len(b)) == l.p.lose.Load() {
		if l.p.request.Load() { // it never arrives
			_ = l.Close()
			return 0, net.ErrClosed
		}
		l.cut.Store(true)
	}
	return l.Conn.Write(b)
}

func (l *line) Read(b []byte) (int, error) {
	n, err := l.Conn.Read(b)
	if l.cut.Load() { // the server has answered, so the method ran
		_ = l.Close()
		return 0, net.ErrClosed
	}
	return n, err
}

// peer is a client in a process of its own.
type peer struct {
	t       *testing.T
	c       *client.Client
	d       *client.Device
	write   func(b []byte) // called with each frame, before it is written
	lose    atomic.Int64   // size of the frame to lose
	request atomic.Bool    // the request itself, not the answer
}

func (b *bench) dial(opts ...client.Option) *peer {
	b.t.Helper()
	p := &peer{t: b.t}
	c, err := client.Dial(b.t.Context(), "plc", append(opts, client.WithDialer(func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := b.ln.Dialer("192.0.2.20:5000")(ctx, network, address)
		return &line{Conn: conn, p: p}, err
	}))...)
	if err != nil {
		b.t.Fatal(err)
	}
	p.c, p.d = c, c.Device(plc)
	b.t.Cleanup(p.close)
	return p
}

func (p *peer) close() { _ = p.c.Close(); <-p.c.Done() }

func (p *peer) open() *transaction.Block {
	p.t.Helper()
	return must(transaction.Open(p.t.Context(), p.d, must(p.d.Types(p.t.Context())), "Main.recipe", schema))
}

func (p *peer) prepare(b *transaction.Block, speed int) transaction.Receipt {
	p.t.Helper()
	return must(b.Prepare(p.t.Context(), recipe(speed)))
}

// stored writes a receipt and reads it back, as another process does.
func stored(t *testing.T, r transaction.Receipt) (again transaction.Receipt) {
	t.Helper()
	if err := json.Unmarshal(must(json.Marshal(r)), &again); err != nil {
		t.Fatal(err)
	}
	return again
}

func (b *bench) active(speed int) {
	b.t.Helper()
	v := must(b.s.Value("Main.active"))
	if binary.LittleEndian.Uint32(v) != uint32(speed) || binary.LittleEndian.Uint32(v[4:]) != uint32(2*speed) {
		b.t.Errorf("the variables hold % x, want the values for %d", v, speed)
	}
}

// within returns a context for a call that has to end on its own time limit.
func within(t *testing.T, d time.Duration) context.Context {
	ctx, cancel := context.WithTimeout(t.Context(), d)
	t.Cleanup(cancel)
	return ctx
}

func TestApplied(t *testing.T) {
	var digest model.Digest
	run(t, func(c *reference.Config) {
		c.Check = func(v []byte) bool { digest = model.DigestOf(v); return v[0] != 99 }
	}, func(t *testing.T, b *bench, program *reference.Block) {
		ctx := t.Context()
		stop := b.task(program)
		defer stop()
		p := b.dial()
		block := p.open()
		receipt := p.prepare(block, 10)
		b.active(0)
		want(t, "device", receipt.Device(), plc)
		want(t, "instance", receipt.Instance(), "Main.recipe")
		r, err := block.Submit(ctx, receipt, recipe(10))
		expect(t, "submit", r, err, transaction.Applied)
		b.active(10)

		// The digest of the receipt is that of the bytes that arrived.
		var f struct{ Digest string }
		if err := json.Unmarshal(must(json.Marshal(receipt)), &f); err != nil {
			t.Fatal(err)
		}
		want(t, "digest", f.Digest, fmt.Sprintf("%x", digest[:]))

		// Again, and from another process: applied once, and never undone.
		other := p.prepare(block, 20)
		r, err = block.Submit(ctx, other, recipe(20))
		expect(t, "another", r, err, transaction.Applied)
		r, err = block.Submit(ctx, receipt, recipe(10))
		expect(t, "submit again", r, err, transaction.Applied)
		q := b.dial()
		r, err = q.open().Submit(ctx, stored(t, receipt), recipe(10))
		expect(t, "submit in another process", r, err, transaction.Applied)
		r, err = transaction.Cancel(ctx, q.c, stored(t, receipt))
		expect(t, "cancel after it was applied", r, err, transaction.Applied)
		b.active(20)

		bad := p.prepare(block, 99)
		r, err = block.Submit(ctx, bad, recipe(99))
		expect(t, "values", r, err, transaction.Rejected)
		want(t, "reason", r.Reason, transaction.ReasonValues)
		r, err = transaction.Status(ctx, q.c, stored(t, bad))
		expect(t, "values", r, err, transaction.Rejected)
		want(t, "reason", r.Reason, transaction.ReasonValues)
	})
}

// The caller changes the values while Submit runs, before each of its requests
// in turn. What goes out always has the digest that goes out with it, and that
// of the receipt. Found in review, where other values were applied.
func TestValuesChangeDuringSubmit(t *testing.T) {
	sent, refused := 0, 0
	for when := range 40 {
		run(t, nil, func(t *testing.T, b *bench, program *reference.Block) {
			stop := b.task(program)
			defer stop()
			p := b.dial()
			block := p.open()
			receipt := p.prepare(block, 10)
			var f struct{ Digest string }
			if err := json.Unmarshal(must(json.Marshal(receipt)), &f); err != nil {
				t.Fatal(err)
			}
			values, n, submits := recipe(10), 0, 0
			p.write = func(frame []byte) {
				if n++; n == when { // the frame was made, and what comes later was not
					values["speed"], values["limit"] = 20, 40
				}
				if len(frame) == submitFrame {
					submits++
					id, data := frame[submitFrame-8-contract.IdentitySize:submitFrame-8], frame[submitFrame-8:]
					digest := model.DigestOf(data)
					if !bytes.Equal(id[60:92], digest[:]) || fmt.Sprintf("%x", digest[:]) != f.Digest {
						t.Errorf("changed at %d: the values % x do not have the digest of the receipt", when, data)
					}
				}
			}
			r, err := block.Submit(t.Context(), receipt, values)
			if submits == 1 {
				sent++
				expect(t, "submit", r, err, transaction.Applied)
				b.active(10)
				return
			}
			refused++
			want(t, "calls", submits, 0)
			expect(t, "submit", r, err, transaction.NotSent, transaction.ErrValuesChanged)
			b.active(0)
		})
	}
	if sent < 10 || refused < 5 {
		t.Errorf("%d sent and %d refused", sent, refused)
	}
}

// The program changes before each request of a Submit in turn. The outcome says
// whether the Submit went out, and nothing is applied after the change.
func TestChangeDuringSubmit(t *testing.T) {
	seen := map[transaction.Outcome]int{}
	for when := range 60 {
		run(t, nil, func(t *testing.T, b *bench, program *reference.Block) {
			p := b.dial()
			block := p.open()
			receipt := p.prepare(block, 10)
			n, submits := 0, 0
			p.write = func(frame []byte) {
				if n++; n == when+1 {
					program.OnlineChange(true)
				}
				if len(frame) == submitFrame {
					submits++
				}
			}
			stop := b.task(program)
			defer stop()
			r, err := block.Submit(t.Context(), receipt, recipe(10))
			seen[r.Outcome]++
			if submits == 0 {
				expect(t, "not sent", r, err, transaction.NotSent, client.ErrStaleTypes)
			} else {
				expect(t, "sent", r, err, r.Outcome)
			}
			want(t, "more than one Submit", submits > 1, false)
			if r.Outcome == transaction.Applied {
				b.active(10)
			} else {
				b.active(0)
			}
		})
	}
	if seen[transaction.NotSent] < 10 || seen[transaction.Rejected] == 0 || seen[transaction.Applied] == 0 || len(seen) != 3 {
		t.Errorf("outcomes: %v", seen)
	}
}

// task runs the cycles until the returned function is called.
func (b *bench) task(program *reference.Block) (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { program.Run(ctx, 10*time.Millisecond); close(done) }()
	return func() { cancel(); <-done }
}

func TestPendingAndCancel(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench, program *reference.Block) {
		ctx := t.Context()
		p := b.dial()
		block := p.open()
		receipt := p.prepare(block, 10)

		r, err := transaction.Status(ctx, p.c, receipt)
		expect(t, "status before submit", r, err, transaction.NotSent, transaction.ErrNoRecord)
		copied := stored(t, receipt)
		r, err = transaction.Status(ctx, p.c, copied)
		expect(t, "status of a copy", r, err, transaction.Unknown, transaction.ErrNoRecord)

		// No cycle runs, so nothing is decided.
		begin := time.Now()
		r, err = block.Submit(within(t, 2*time.Second), receipt, recipe(10))
		expect(t, "submit", r, err, transaction.Pending, client.ErrTimeout, context.DeadlineExceeded)
		want(t, "waited", time.Since(begin), 2*time.Second)
		r, err = transaction.Status(ctx, p.c, copied)
		expect(t, "status", r, err, transaction.Pending)
		want(t, "the program broke the contract", errors.Is(err, client.ErrInvalidAnswer), false)
		cancelled, stop := context.WithCancel(ctx)
		time.AfterFunc(time.Second, stop)
		r, err = transaction.Cancel(cancelled, p.c, copied)
		expect(t, "cancel requested", r, err, transaction.Pending, context.Canceled)
		program.Cycle()
		r, err = transaction.Status(ctx, p.c, receipt)
		expect(t, "after the cycle", r, err, transaction.Cancelled)
		b.active(0)

		// The cancellation comes first and keeps out the Submit after it.
		late := p.prepare(block, 20)
		r, err = transaction.Cancel(ctx, p.c, late)
		expect(t, "cancel first", r, err, transaction.Cancelled)
		r, err = block.Submit(ctx, late, recipe(20))
		expect(t, "submit after it", r, err, transaction.Cancelled)
		program.Cycle()
		b.active(0)
	})
}

// The answer, or the call itself, is lost with the connection. What the client
// says is what it can know, and the stored receipt settles it.
func TestLost(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench, program *reference.Block) {
		ctx := t.Context()
		p := b.dial()
		block := p.open()
		answer, request := p.prepare(block, 10), p.prepare(block, 20)
		p.lose.Store(submitFrame)
		r, err := block.Submit(ctx, answer, recipe(10))
		expect(t, "answer lost", r, err, transaction.Unknown, client.ErrConnectionLost)
		r, err = transaction.Status(ctx, p.c, answer)
		expect(t, "the connection is gone", r, err, transaction.Unknown, client.ErrConnectionLost)
		r, err = block.Submit(ctx, request, recipe(20))
		expect(t, "no connection", r, err, transaction.NotSent, client.ErrConnectionLost)

		p = b.dial()
		p.lose.Store(submitFrame)
		p.request.Store(true)
		request = p.prepare(p.open(), 20)
		r, err = p.open().Submit(ctx, request, recipe(20))
		expect(t, "request lost", r, err, transaction.Unknown, client.ErrConnectionLost)

		program.Cycle()
		q := b.dial()
		r, err = transaction.Status(ctx, q.c, stored(t, answer))
		expect(t, "settled", r, err, transaction.Applied)
		r, err = transaction.Status(ctx, q.c, request)
		expect(t, "no proof", r, err, transaction.Unknown, transaction.ErrNoRecord)
		q.lose.Store(askFrame)
		r, err = transaction.Cancel(ctx, q.c, request)
		expect(t, "cancellation lost", r, err, transaction.Unknown, client.ErrConnectionLost)
		r, err = transaction.Cancel(ctx, b.dial().c, request)
		expect(t, "cancelled", r, err, transaction.Cancelled)
		b.active(10)
	})
}

// A client that stops waiting for the answer asks nothing more.
func TestContextEnds(t *testing.T) {
	serve(t, func(t *testing.T, b *bench) {
		b.fake(func(method string, id model.Identity) (any, error) {
			if method == contract.Describe {
				return nil, nil
			}
			time.Sleep(time.Second)
			return contract.FromReply(model.Reply{Answer: model.AnswerNoRecord}), nil
		})
		p := b.dial()
		block := p.open()
		receipt := p.prepare(block, 1)
		r, err := block.Submit(within(t, 100*time.Millisecond), receipt, recipe(1))
		expect(t, "submit", r, err, transaction.Unknown, client.ErrTimeout)
		ended, stop := context.WithCancel(t.Context())
		stop()
		r, err = transaction.Cancel(ended, p.c, receipt)
		expect(t, "cancel", r, err, transaction.Unknown, context.Canceled)
		time.Sleep(time.Second)
	})
}

// The time limit passes during a question. What the program said before holds.
func TestContextEndsWhilePending(t *testing.T) {
	serve(t, func(t *testing.T, b *bench) {
		b.fake(func(method string, id model.Identity) (any, error) {
			switch method {
			case contract.Describe:
				return nil, nil
			case contract.Status:
				time.Sleep(time.Second)
			}
			return contract.FromReply(model.Reply{Answer: model.AnswerRecord, Record: model.Record{Identity: id, State: model.StatePending}}), nil
		})
		block := b.dial().open()
		r, err := block.Submit(within(t, 500*time.Millisecond), must(block.Prepare(t.Context(), recipe(1))), recipe(1))
		expect(t, "submit", r, err, transaction.Pending, client.ErrTimeout)
		time.Sleep(time.Second)
	})
}

// The program changes while it answers, so the answer cannot be used. Neither a
// Submit nor a Cancel is sent again: the status tells.
func TestChangeDuringCall(t *testing.T) {
	serve(t, func(t *testing.T, b *bench) {
		calls, changes := map[string]int{}, byte(3)
		b.fake(func(method string, id model.Identity) (any, error) {
			if calls[method]++; method == contract.Describe {
				return nil, nil
			}
			if method != contract.Status || calls[method] == 1 {
				changes++
				if err := b.s.SetValue("TwinCAT_SystemInfoVarList._AppInfo.OnlineChangeCnt", []byte{changes, 0, 0, 0}); err != nil {
					return nil, err
				}
			}
			return contract.FromReply(model.Reply{Answer: model.AnswerRecord, Record: model.Record{Identity: id, State: model.StateCancelled}}), nil
		})
		p := b.dial()
		block := p.open()
		receipt := p.prepare(block, 1)
		r, err := block.Submit(t.Context(), receipt, recipe(1))
		expect(t, "submit", r, err, transaction.Cancelled)
		r, err = transaction.Cancel(t.Context(), p.c, receipt)
		expect(t, "cancel", r, err, transaction.Cancelled)
		want(t, "calls of Submit", calls[contract.Submit], 1)
		want(t, "calls of Cancel", calls[contract.Cancel], 1)
		want(t, "calls of Status", calls[contract.Status], 3)
	})
}

func TestOnlineChange(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench, program *reference.Block) {
		ctx := t.Context()
		p := b.dial()
		block := p.open()

		// The program changes while Submit waits. The question goes on with the
		// new types, and the program rejects what it had.
		pending, old := p.prepare(block, 10), p.prepare(block, 20)
		time.AfterFunc(time.Second, func() { program.OnlineChange(true); program.Cycle() })
		r, err := block.Submit(ctx, pending, recipe(10))
		expect(t, "submit", r, err, transaction.Rejected)
		want(t, "reason", r.Reason, transaction.ReasonRevision)

		r, err = block.Submit(ctx, old, recipe(20))
		expect(t, "stale block", r, err, transaction.NotSent, client.ErrStaleTypes)
		_, err = block.Prepare(ctx, recipe(1))
		want(t, "stale block", errors.Is(err, client.ErrStaleTypes) && errors.Is(err, client.ErrNotSent), true)
		_, err = transaction.Open(ctx, p.d, must(p.d.Types(ctx)), "Main.none", schema)
		want(t, "no symbol", errors.Is(err, adscodec.CodeSymbolNotFound) && errors.Is(err, client.ErrNotSent), true)

		block = p.open()
		r, err = block.Submit(ctx, old, recipe(20))
		expect(t, "old receipt", r, err, transaction.Rejected)
		want(t, "reason", r.Reason, transaction.ReasonRevision)

		// The records are gone, and that proves nothing.
		lost := p.prepare(block, 30)
		time.AfterFunc(time.Second, func() { program.OnlineChange(false) })
		r, err = block.Submit(ctx, lost, recipe(30))
		expect(t, "records initialized", r, err, transaction.Unknown, transaction.ErrGenerationEnded)
		r, err = transaction.Cancel(ctx, p.c, lost)
		expect(t, "records initialized", r, err, transaction.Unknown, transaction.ErrGenerationEnded)
		b.active(0)
	})
}

func TestRestart(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench, program *reference.Block) {
		p := b.dial()
		block := p.open()
		receipt := p.prepare(block, 10)
		program.Stop()
		r, err := block.Submit(t.Context(), receipt, recipe(10))
		expect(t, "stopped", r, err, transaction.Unknown, adscodec.CodeInvalidState)
		if code, ok := errors.AsType[adscodec.ReturnCode](err); !ok || code != adscodec.CodeInvalidState {
			t.Errorf("the code is %v", code)
		}
		_, err = block.Prepare(t.Context(), recipe(10))
		want(t, "stopped", errors.Is(err, client.ErrNotSent) && !errors.Is(err, client.ErrOutcomeUnknown), true)
		program.Restart(true)

		time.AfterFunc(time.Second, func() { program.Stop(); program.Restart(true) })
		r, err = block.Submit(t.Context(), receipt, recipe(10))
		expect(t, "restarted", r, err, transaction.Rejected)
		want(t, "reason", r.Reason, transaction.ReasonRestart)
	})
}

func TestRefused(t *testing.T) {
	names := byte(0)
	run(t, func(c *reference.Config) {
		c.NewGeneration = func() (model.Generation, bool) { names++; return model.Generation{names}, names != 2 }
	}, func(t *testing.T, b *bench, program *reference.Block) {
		ctx := t.Context()
		p := b.dial()
		block := p.open()
		for i := range 3 {
			r, err := transaction.Cancel(ctx, p.c, p.prepare(block, i))
			expect(t, "cancel", r, err, transaction.Cancelled)
		}
		full := p.prepare(block, 10)
		r, err := block.Submit(ctx, full, recipe(10))
		expect(t, "full", r, err, transaction.Unknown, transaction.ErrFull)
		r, err = transaction.Cancel(ctx, p.c, full)
		expect(t, "one place is for Cancel", r, err, transaction.Cancelled)
		full = p.prepare(block, 10)
		r, err = transaction.Cancel(ctx, p.c, full)
		expect(t, "nothing was submitted", r, err, transaction.NotSent, transaction.ErrFull)

		program.EndGeneration()
		r, err = block.Submit(ctx, full, recipe(10))
		expect(t, "closing", r, err, transaction.Unknown, transaction.ErrClosing)
		program.Restart(false) // finds no new generation
		_, err = block.Prepare(ctx, recipe(1))
		want(t, "no generation", errors.Is(err, transaction.ErrNoTransactions) && errors.Is(err, client.ErrNotSent), true)
		r, err = block.Submit(ctx, full, recipe(10))
		expect(t, "no generation", r, err, transaction.Unknown, transaction.ErrNoTransactions)
	})
}

// Calls that are refused before anything is sent leave what is known.
func TestMisuse(t *testing.T) {
	run(t, nil, func(t *testing.T, b *bench, program *reference.Block) {
		ctx := t.Context()
		p := b.dial()
		block := p.open()
		receipt := p.prepare(block, 10)
		r, err := block.Submit(ctx, transaction.Receipt{}, recipe(10))
		expect(t, "no receipt", r, err, transaction.NotSent, transaction.ErrReceipt)
		r, err = transaction.Status(ctx, p.c, transaction.Receipt{})
		expect(t, "no receipt", r, err, transaction.Unknown, transaction.ErrReceipt)
		r, err = transaction.Cancel(ctx, p.c, transaction.Receipt{})
		expect(t, "no receipt", r, err, transaction.Unknown, transaction.ErrReceipt)
		r, err = block.Submit(ctx, receipt, recipe(11))
		expect(t, "other values", r, err, transaction.NotSent, transaction.ErrValuesChanged)
		r, err = block.Submit(ctx, stored(t, receipt), recipe(11))
		expect(t, "other values for a copy", r, err, transaction.Unknown, transaction.ErrValuesChanged)
		r, err = block.Submit(ctx, receipt, 7)
		expect(t, "no values", r, err, transaction.NotSent, adscodec.ErrValue)
		for name, other := range map[string]string{
			"block":  transaction.Sealed(t, "192.0.2.10.1.1:851", "Main.other", "01020300000000000000000000000000"),
			"device": transaction.Sealed(t, "192.0.2.11.1.1:851", "Main.recipe", "01020300000000000000000000000000"),
			"schema": transaction.Sealed(t, "192.0.2.10.1.1:851", "Main.recipe", "01020400000000000000000000000000"),
		} {
			var elsewhere transaction.Receipt
			if err := json.Unmarshal([]byte(other), &elsewhere); err != nil {
				t.Fatal(err)
			}
			r, err = block.Submit(ctx, elsewhere, recipe(10))
			expect(t, "another "+name, r, err, transaction.Unknown, transaction.ErrReceipt)
			if !strings.HasPrefix(err.Error(), "submit transaction 0011") || !strings.Contains(err.Error(), "transaction unknown, because of: transaction: invalid receipt") {
				t.Error(err)
			}
		}
		_, err = block.Prepare(ctx, 7)
		want(t, "no values", errors.Is(err, adscodec.ErrValue) && errors.Is(err, client.ErrNotSent), true)
		b.active(0)

		time.AfterFunc(time.Second, program.Cycle)
		r, err = block.Submit(ctx, receipt, recipe(10))
		expect(t, "submit", r, err, transaction.Applied)
		r, err = block.Submit(ctx, receipt, recipe(11))
		expect(t, "other values after it was settled", r, err, transaction.Applied, transaction.ErrValuesChanged)
		p.close()
		r, err = block.Submit(ctx, receipt, recipe(11))
		expect(t, "no connection after it was settled", r, err, transaction.Applied, client.ErrClosed)
		p = b.dial()

		types := must(p.d.Types(ctx))
		_, err = transaction.Open(ctx, p.d, types, "Main.recipe", transaction.Schema{9})
		want(t, "schema", errors.Is(err, transaction.ErrIncompatible) && errors.Is(err, client.ErrNotSent), true)
		_, err = transaction.Open(ctx, p.d, types, "Main.active", schema)
		want(t, "another block", errors.Is(err, transaction.ErrIncompatible) && errors.Is(err, client.ErrNotSent), true)
		_, err = transaction.Open(ctx, p.d, nil, "Main.recipe", schema)
		want(t, "no types", errors.Is(err, client.ErrStaleTypes) && errors.Is(err, client.ErrNotSent), true)
		_, err = transaction.Open(ctx, b.dial().d, types, "Main.recipe", schema)
		want(t, "types of another client", errors.Is(err, client.ErrStaleTypes) && errors.Is(err, client.ErrNotSent), true)
	})
}

// fake adds the contract with methods of the test.
func (b *bench) fake(answer func(method string, id model.Identity) (any, error)) {
	b.t.Helper()
	udint := func(n uint32) []byte { return binary.LittleEndian.AppendUint32(nil, n) }
	if err := b.s.AddTypes(append(contract.Types(), recipeType, contract.BlockType("FB_Fake", "ST_Recipe", 8))...); err != nil {
		b.t.Fatal(err)
	}
	for _, s := range []server.Symbol{{Name: "Main.recipe", Type: "FB_Fake"},
		{Name: "TwinCAT_SystemInfoVarList._AppInfo.OnlineChangeCnt", Type: "UDINT", Data: udint(3)},
		{Name: "TwinCAT_SystemInfoVarList._AppInfo.AppTimestamp", Type: "UDINT", Data: udint(1700000000)}} {
		if err := b.s.AddSymbol(s); err != nil {
			b.t.Fatal(err)
		}
	}
	for _, method := range []string{contract.Describe, contract.Submit, contract.Status, contract.Cancel} {
		if err := b.s.HandleMethod("Main.recipe", method, func(_ context.Context, c server.Call) (server.Result, error) {
			var id model.Identity
			if method != contract.Describe {
				id, _ = contract.ToIdentity(c.Inputs[contract.Identity])
			}
			v, err := answer(method, id)
			if v == nil && err == nil {
				v = contract.FromDescription(model.Description{Schema: model.Schema(schema), Generation: model.Generation{1}, Records: 2, FreeForSubmit: 1, FreeForCancel: 2})
			}
			return server.Result{Return: v}, err
		}); err != nil {
			b.t.Fatal(err)
		}
	}
}

// A program that breaks the contract is not believed.
func TestInvalidAnswers(t *testing.T) {
	record := func(id model.Identity, s model.State) model.Reply {
		return model.Reply{Answer: model.AnswerRecord, Record: model.Record{Identity: id, State: s}}
	}
	serve(t, func(t *testing.T, b *bench) {
		var submit, status, cancel func(id model.Identity) any
		b.fake(func(method string, id model.Identity) (any, error) {
			f := map[string]func(model.Identity) any{contract.Submit: submit, contract.Status: status, contract.Cancel: cancel}[method]
			if f == nil {
				return nil, nil
			}
			return f(id), nil
		})
		p := b.dial()
		block := p.open()
		none := func(model.Identity) any { return contract.FromReply(model.Reply{Answer: model.AnswerNoRecord}) }
		for name, f := range map[string]func(model.Identity) any{
			"another receipt": func(id model.Identity) any { id.Digest[0]++; return contract.FromReply(record(id, model.StateApplied)) },
			"refused with the right receipt": func(id model.Identity) any {
				r := record(id, model.StateApplied)
				r.Answer = model.RefusedOther
				return contract.FromReply(r)
			},
			"no record for Submit": none,
			"not of the contract": func(id model.Identity) any {
				return contract.FromReply(model.Reply{Answer: model.AnswerRecord, Record: model.Record{Identity: id, State: 9}})
			},
		} {
			submit, status = f, none
			r, err := block.Submit(t.Context(), p.prepare(block, 1), recipe(1))
			expect(t, name, r, err, transaction.Unknown, client.ErrInvalidAnswer, transaction.ErrNoRecord)
		}

		// The status settles what the answer to Submit did not.
		submit, status = none, func(id model.Identity) any { return contract.FromReply(record(id, model.StateApplied)) }
		receipt := p.prepare(block, 1)
		r, err := block.Submit(t.Context(), receipt, recipe(1))
		expect(t, "status", r, err, transaction.Applied)
		cancel = func(id model.Identity) any { return contract.FromReply(record(id, model.StateCancelled)) }
		r, err = transaction.Cancel(t.Context(), p.c, receipt)
		expect(t, "a final state changed", r, err, transaction.Unknown, client.ErrInvalidAnswer)

		// Pending, and Cancel does not say that it was requested.
		cancel = func(id model.Identity) any { return contract.FromReply(record(id, model.StatePending)) }
		r, err = transaction.Cancel(t.Context(), p.c, p.prepare(block, 1))
		expect(t, "cancel not requested", r, err, transaction.Applied) // from the status
		cancel = func(id model.Identity) any {
			id.Digest[0]++
			return contract.FromReply(model.Reply{Answer: model.RefusedOther, Record: model.Record{Identity: id, State: model.StateApplied}})
		}
		r, err = transaction.Cancel(t.Context(), p.c, p.prepare(block, 1))
		expect(t, "other identity", r, err, transaction.NotSent, transaction.ErrOtherTransaction)
		cancel = func(model.Identity) any { return contract.FromReply(model.Reply{Answer: model.RefusedVersion}) }
		r, err = transaction.Cancel(t.Context(), p.c, p.prepare(block, 1))
		expect(t, "version", r, err, transaction.NotSent, transaction.ErrIncompatible)
	})
}

// Found in review: the block was opened and a receipt made for it, and only the
// Submit failed.
func TestOpenChecksSignature(t *testing.T) {
	serve(t, func(t *testing.T, b *bench) {
		fb := contract.BlockType("FB_Fake", "ST_Recipe", 8)
		fb.Methods[1].Parameters[0].DataType = 3
		if err := b.s.AddTypes(append(contract.Types(), recipeType, fb)...); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"OnlineChangeCnt", "AppTimestamp"} {
			if err := b.s.AddSymbol(server.Symbol{Name: "TwinCAT_SystemInfoVarList._AppInfo." + name, Type: "UDINT"}); err != nil {
				t.Fatal(err)
			}
		}
		if err := b.s.AddSymbol(server.Symbol{Name: "Main.recipe", Type: "FB_Fake"}); err != nil {
			t.Fatal(err)
		}
		p := b.dial()
		_, err := transaction.Open(t.Context(), p.d, must(p.d.Types(t.Context())), "Main.recipe", schema)
		for _, target := range []error{transaction.ErrIncompatible, adscodec.ErrUnsupportedType, client.ErrNotSent} {
			want(t, target.Error(), errors.Is(err, target), true)
		}
	})
}

func TestDescriptions(t *testing.T) {
	serve(t, func(t *testing.T, b *bench) {
		var d model.Description
		b.fake(func(string, model.Identity) (any, error) { return contract.FromDescription(d), nil })
		p := b.dial()
		types := must(p.d.Types(t.Context()))
		_, err := transaction.Open(t.Context(), p.d, types, "Main.recipe", schema)
		want(t, "contradiction", errors.Is(err, client.ErrInvalidAnswer) && errors.Is(err, client.ErrNotSent), true)
		d = model.Description{Version: 1}
		_, err = transaction.Open(t.Context(), p.d, types, "Main.recipe", transaction.Schema{})
		want(t, "version", errors.Is(err, transaction.ErrIncompatible) && errors.Is(err, client.ErrNotSent), true)
	})
}

// A device that does not tell about online changes gets no transactions, and
// neither does one that lost the contract with an online change.
func TestNoContract(t *testing.T) {
	serve(t, func(t *testing.T, b *bench) {
		if err := b.s.AddTypes(append(contract.Types(), recipeType, contract.BlockType("FB_Fake", "ST_Recipe", 8))...); err != nil {
			t.Fatal(err)
		}
		if err := b.s.AddSymbol(server.Symbol{Name: "Main.recipe", Type: "FB_Fake"}); err != nil {
			t.Fatal(err)
		}
		p := b.dial()
		_, err := transaction.Open(t.Context(), p.d, must(p.d.Types(t.Context())), "Main.recipe", schema)
		want(t, "no counter", errors.Is(err, client.ErrNoOnlineChangeDetection) && errors.Is(err, client.ErrNotSent), true)
		if err := b.s.AddSymbol(server.Symbol{Name: "TwinCAT_SystemInfoVarList._AppInfo.OnlineChangeCnt", Type: "UDINT"}); err != nil {
			t.Fatal(err)
		}
		_, err = transaction.Open(t.Context(), p.d, must(p.d.Types(t.Context())), "Main.recipe", schema)
		want(t, "no compile time", errors.Is(err, client.ErrNoOnlineChangeDetection) && errors.Is(err, client.ErrNotSent), true)
	})
	var receipt transaction.Receipt
	run(t, nil, func(t *testing.T, b *bench, _ *reference.Block) {
		p := b.dial()
		receipt = p.prepare(p.open(), 1)
	})
	serve(t, func(t *testing.T, b *bench) {
		if err := b.s.AddTypes(recipeType); err != nil {
			t.Fatal(err)
		}
		if err := b.s.AddSymbol(server.Symbol{Name: "Main.recipe", Type: "ST_Recipe"}); err != nil {
			t.Fatal(err)
		}
		c := b.dial().c
		r, err := transaction.Status(t.Context(), c, stored(t, receipt))
		expect(t, "status", r, err, transaction.Unknown, transaction.ErrIncompatible)
		r, err = transaction.Cancel(t.Context(), c, stored(t, receipt))
		expect(t, "cancel", r, err, transaction.Unknown, transaction.ErrIncompatible)
	})
}

// Several processes, with losses, online changes, restarts and ends of
// generations at random moments. What a client says is compared with what the
// variables held after each cycle.
func TestRandom(t *testing.T) {
	seen := map[transaction.Outcome]int{}
	for seed := range uint64(20) {
		run(t, func(c *reference.Config) { c.Records, c.EndWhenFull, c.Previous = 12, true, 2 }, func(t *testing.T, b *bench, program *reference.Block) {
			held := map[int]int{} // how often a cycle assigned the values
			var mu sync.Mutex
			last := 0
			stop, stopped := make(chan struct{}), make(chan struct{})
			go func() {
				defer close(stopped)
				r := rand.New(rand.NewPCG(seed, 1))
				for {
					select {
					case <-stop:
						return
					case <-time.After(5 * time.Millisecond):
					}
					switch r.IntN(120) {
					case 0:
						program.OnlineChange(r.IntN(3) > 0)
					case 1:
						program.Stop()
						program.Restart(r.IntN(3) > 0)
					}
					program.Cycle()
					v, _ := b.s.Value("Main.active")
					speed := int(binary.LittleEndian.Uint32(v))
					if binary.LittleEndian.Uint32(v[4:]) != uint32(2*speed) {
						t.Errorf("a part of the values: % x", v)
					}
					mu.Lock()
					if speed != last {
						held[speed]++
						last = speed
					}
					mu.Unlock()
				}
			}()
			applied, never := map[int]bool{}, map[int]bool{}
			var wg sync.WaitGroup
			for w := range 3 {
				wg.Go(func() {
					r := rand.New(rand.NewPCG(seed, uint64(10+w)))
					for i := range 8 {
						speed := 100*(w+1) + i
						o := b.life(r, speed)
						mu.Lock()
						seen[o]++
						applied[speed], never[speed] = o == transaction.Applied, o == transaction.Rejected || o == transaction.Cancelled
						mu.Unlock()
					}
				})
			}
			wg.Wait()
			time.Sleep(time.Second)
			close(stop)
			<-stopped
			for speed, n := range held {
				if n > 1 || never[speed] {
					t.Errorf("seed %d: the values for %d were applied %d times, and never is %v", seed, speed, n, never[speed])
				}
			}
			for speed, yes := range applied {
				if yes && held[speed] != 1 {
					t.Errorf("seed %d: the values for %d were not applied", seed, speed)
				}
			}
		})
	}
	for _, o := range []transaction.Outcome{transaction.Applied, transaction.Rejected, transaction.Cancelled, transaction.Unknown} {
		if seen[o] == 0 {
			t.Errorf("no transaction ended as %v: %v", o, seen)
		}
	}
}

// life runs one transaction with some bad luck, and returns the last word.
func (b *bench) life(r *rand.Rand, speed int) transaction.Outcome {
	ctx := b.t.Context()
	var receipt transaction.Receipt
	submit := func(p *peer) {
		defer p.close()
		types, err := p.d.Types(ctx)
		if err != nil {
			return
		}
		block, err := transaction.Open(ctx, p.d, types, "Main.recipe", schema)
		if err != nil {
			return
		}
		if receipt, err = block.Prepare(ctx, recipe(speed)); err != nil {
			return
		}
		receipt = stored(b.t, receipt)
		if r.IntN(2) == 0 {
			p.lose.Store(submitFrame)
			p.request.Store(r.IntN(2) == 0)
		}
		limited, stop := context.WithTimeout(ctx, time.Duration(1+r.IntN(40))*time.Millisecond)
		result, err := block.Submit(limited, receipt, recipe(speed))
		stop()
		b.agree(result, err)
	}
	for tries := 0; receipt.Instance() == ""; tries++ {
		if tries == 100 {
			b.t.Error("no transaction could be prepared")
			return transaction.Unknown
		}
		time.Sleep(time.Duration(1+r.IntN(9)) * time.Millisecond)
		submit(b.dial())
	}
	result := transaction.Result{}
	for range 4 {
		time.Sleep(time.Duration(r.IntN(30)) * time.Millisecond)
		copied, p, before := stored(b.t, receipt), b.dial(), result
		var err error
		if r.IntN(3) == 0 {
			result, err = transaction.Cancel(ctx, p.c, copied)
		} else {
			result, err = transaction.Status(ctx, p.c, copied)
		}
		p.close()
		b.agree(result, err)
		if before.Outcome.Final() && result.Outcome != before.Outcome && result.Outcome != transaction.Unknown {
			b.t.Errorf("%v became %v", before.Outcome, result.Outcome)
		}
		if before.Outcome.Final() {
			result = before
		}
	}
	return result.Outcome
}

func (b *bench) agree(r transaction.Result, err error) {
	if (err == nil) != r.Outcome.Final() || err != nil && !errors.Is(err, outcomes[r.Outcome]) {
		b.t.Errorf("%v with the error %v", r.Outcome, err)
	}
}

func TestStrings(t *testing.T) {
	want(t, "outcome", fmt.Sprint(transaction.Applied, transaction.NotSent, transaction.Outcome(9)), "applied not sent outcome 9")
	want(t, "reason", fmt.Sprint(transaction.Reason(0), "; ", transaction.ReasonRevision, "; ", transaction.ReasonValues, "; ", transaction.ReasonRestart, "; ", transaction.Reason(9)),
		"none; the program changed; a value is not acceptable; the program restarted; reason 9")
	var none transaction.Receipt
	want(t, "empty", fmt.Sprint(none, none.Instance(), none.Device()), "no transaction0.0.0.0.0.0:0")
	_, err := json.Marshal(none)
	want(t, "empty", errors.Is(err, transaction.ErrReceipt), true)
}

const example = `{"contract":0,"device":"192.0.2.10.1.1:851","instance":"Main.recipe","schema":"01020300000000000000000000000000",` +
	`"generation":"05000000000000000000000000000000","id":"00112233445566778899aabbccddeeff","onlineChanges":3,"timestamp":1700000000,` +
	`"digest":"e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855","check":"%s"}` // SHA-256 of this with an empty check, from another program

// The stored form does not change unnoticed, and neither does a stored receipt.
func TestStoredReceipt(t *testing.T) {
	good := fmt.Sprintf(example, "b7572b408c512c17")
	var r transaction.Receipt
	if err := json.Unmarshal([]byte(good), &r); err != nil {
		t.Fatal(err)
	}
	want(t, "again", string(must(json.Marshal(r))), good)
	want(t, "text", r.String(), `transaction 00112233445566778899aabbccddeeff of "Main.recipe" on 192.0.2.10.1.1:851`)
	indented := must(json.MarshalIndent(r, "", "  "))
	want(t, "indented", json.Unmarshal(indented, &r), nil)

	for i, c := range good {
		if c < '0' || c > '9' {
			continue
		}
		b := []byte(good)
		b[i] = '0' + (b[i]-'0'+1)%10
		if err := json.Unmarshal(b, new(transaction.Receipt)); !errors.Is(err, transaction.ErrReceipt) {
			t.Errorf("a changed digit at %d: %v", i, err)
		}
	}
	var fields map[string]any
	if err := json.Unmarshal([]byte(good), &fields); err != nil {
		t.Fatal(err)
	}
	for name := range fields {
		m := maps.Clone(fields)
		delete(m, name)
		if name == "contract" {
			continue // 0 is what a missing number gives
		}
		if err := json.Unmarshal(must(json.Marshal(m)), new(transaction.Receipt)); !errors.Is(err, transaction.ErrReceipt) {
			t.Errorf("without %s: %v", name, err)
		}
	}
	for name, b := range map[string]string{"null": "null", "empty": "{}", "text": `"x"`, "cut": good[:50], "long": strings.Repeat(" ", 1<<20) + good} {
		if err := new(transaction.Receipt).UnmarshalJSON([]byte(b)); !errors.Is(err, transaction.ErrReceipt) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
