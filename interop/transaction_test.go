//go:build interop

// SPDX-License-Identifier: MIT

package interop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/internal/transaction"
	"github.com/otfabric/go-ads/internal/transaction/contract"
	"github.com/otfabric/go-ads/internal/transaction/model"
)

// What a test writes to Test.command, see docs/TRANSACTIONS.md of ads-interop.
const (
	onlineChange = iota + 1
	restartWithRecords
	restartWithoutRecords
	restartWithoutGeneration
	endGeneration
	loseAnswer
)

// recipeBench is a connection to the program of the fixture "transactions".
type recipeBench struct {
	*testing.T
	ctx   context.Context
	c     *client.Client
	d     *client.Device
	types *client.Types
	dial  func() *client.Client
}

// hexOf gives an array of bytes as text.
func hexOf(v any) (out string) {
	for _, b := range v.([]any) {
		out += fmt.Sprintf("%02x", b)
	}
	return out
}

func value(speed int) map[string]any {
	return map[string]any{"enabled": true, "speed": speed, "ratio": float64(speed) / 8, "name": "é"}
}

func (b *recipeBench) write(name string, v any) {
	b.Helper()
	h, err := b.d.OpenTyped(b.ctx, b.types, "Test."+name)
	if err == nil {
		err = errors.Join(h.Write(b.ctx, v), h.Close(b.ctx))
	}
	if err != nil {
		b.Fatal(name, err)
	}
}

func (b *recipeBench) read(name string) any {
	b.Helper()
	h, err := b.d.OpenTyped(b.ctx, b.types, name)
	if err != nil {
		b.Fatal(name, err)
	}
	v, err := h.Read(b.ctx)
	if err := errors.Join(err, h.Close(b.ctx)); err != nil {
		b.Fatal(name, err)
	}
	return v
}

// speed checks the variables that the program assigns.
func (b *recipeBench) speed(want int) {
	b.Helper()
	got := b.read("Main.active").(map[string]any)["speed"]
	if got != int64(want) {
		b.Errorf("the speed is %v, want %d", got, want)
	}
}

func (b *recipeBench) open() *transaction.Block {
	b.Helper()
	block, err := transaction.Open(b.ctx, b.d, b.types, "Main.recipe", recipeSchema)
	if err != nil {
		b.Fatal(err)
	}
	return block
}

func (b *recipeBench) prepare(block *transaction.Block, speed int) transaction.Receipt {
	b.Helper()
	r, err := block.Prepare(b.ctx, value(speed))
	if err != nil {
		b.Fatal(err)
	}
	return r
}

func (b *recipeBench) want(r transaction.Result, err error, outcome transaction.Outcome, targets ...error) {
	b.Helper()
	if r.Outcome != outcome || (err == nil) != (len(targets) == 0) {
		b.Errorf("%v, %v; want %v", r, err, outcome)
	}
	for _, target := range targets {
		if !errors.Is(err, target) {
			b.Errorf("%v does not match %v", err, target)
		}
	}
}

var recipeSchema = transaction.Schema([]byte("ads-interop-rec1"))

// testTransactions runs package transaction against a program that shares no
// code with internal/transaction. It is C# and no PLC code: this says nothing
// about TwinCAT.
func testTransactions(t *testing.T, net string) {
	hosts := atomic.Int32{} // so that no server gets an address of another test
	server := func(t *testing.T, name string) *recipeBench {
		t.Helper()
		// ParseFixture takes the types apart for tests of values, and has no
		// arrays in structures.
		var f Fixture
		if err := json.Unmarshal([]byte(docker(t, "run", "--rm", image("beckhoff-dotnet"), "print-fixture", name)), &f); err != nil {
			t.Fatal(err)
		}
		target, err := f.Addr()
		if err != nil {
			t.Fatal(err)
		}
		local := ams.Addr{NetID: ams.NetID{192, 0, 2, 34, 1, 1}, Port: 33000}
		id := container(t, "--network", net, "--ip", fmt.Sprintf("%s%d", subnet, 150+hosts.Add(1)), "-p", "127.0.0.1::48898", image("beckhoff-dotnet"),
			"server", "--fixture", name, "--route", local.NetID.String()+"="+subnet+"1")
		eventually(t, "the server is healthy", func() bool { return docker(t, "inspect", "-f", "{{.State.Health.Status}}", id) == "healthy" })
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		t.Cleanup(cancel)
		b := &recipeBench{T: t, ctx: ctx}
		b.dial = func() *client.Client {
			c, err := client.Dial(ctx, docker(t, "port", id, "48898/tcp"), client.WithLocalAddr(local), client.WithRequestTimeout(2*time.Second))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = c.Close() })
			return c
		}
		b.c = b.dial()
		b.d = b.c.Device(target)
		if b.types, err = b.d.Types(ctx); err != nil {
			t.Fatal(err)
		}
		return b
	}
	scenario := func(name string, test func(b *recipeBench)) {
		t.Run(name, func(t *testing.T) { t.Parallel(); test(server(t, "transactions")) })
	}

	scenario("applied and repeated", func(b *recipeBench) {
		block := b.open()
		first := b.prepare(block, 100)
		r, err := block.Submit(b.ctx, first, value(100))
		b.want(r, err, transaction.Applied)
		b.speed(100)
		// The server computed the digest of what arrived.
		var stored struct{ Digest string }
		j, err := json.Marshal(first)
		if err := errors.Join(err, json.Unmarshal(j, &stored)); err != nil {
			b.Fatal(err)
		}
		log := b.read("Main.log").(map[string]any)
		if got := hexOf(log["received"]); got != stored.Digest || hexOf(log["identity"].(map[string]any)["digest"]) != stored.Digest {
			b.Errorf("values with the digest %s arrived, the receipt has %s", got, stored.Digest)
		}
		second := b.prepare(block, 200)
		r, err = block.Submit(b.ctx, second, value(200))
		b.want(r, err, transaction.Applied)
		// A stored copy of the first one, as after a restart of the client.
		var again transaction.Receipt
		if err := json.Unmarshal(j, &again); err != nil {
			b.Fatal(err)
		}
		r, err = block.Submit(b.ctx, again, value(100))
		b.want(r, err, transaction.Applied)
		b.speed(200)
		if log = b.read("Main.log").(map[string]any); log["submits"] != uint64(3) || log["applied"] != uint64(2) {
			b.Errorf("%v submitted and %v applied", log["submits"], log["applied"])
		}
		if s := b.c.Stats(); s.Malformed+s.Unmatched != 0 {
			b.Errorf("%+v", s)
		}
	})
	scenario("rejected", func(b *recipeBench) {
		block := b.open()
		r, err := block.Submit(b.ctx, b.prepare(block, 1001), value(1001))
		b.want(r, err, transaction.Rejected)
		if r.Reason != transaction.ReasonValues {
			b.Errorf("the reason is %v", r.Reason)
		}
		zero := map[string]any{"enabled": false, "speed": int64(0), "ratio": 0.0, "name": ""}
		if got := b.read("Main.active"); !reflect.DeepEqual(got, zero) {
			b.Errorf("the variables are %v", got)
		}
	})
	scenario("lost answer", func(b *recipeBench) {
		block := b.open()
		receipt := b.prepare(block, 100)
		stored, err := json.Marshal(receipt)
		if err != nil {
			b.Fatal(err)
		}
		b.write("command", loseAnswer)
		ctx, cancel := context.WithTimeout(b.ctx, 500*time.Millisecond)
		defer cancel()
		r, err := block.Submit(ctx, receipt, value(100))
		b.want(r, err, transaction.Unknown, client.ErrOutcomeUnknown)
		_ = b.c.Close()
		var again transaction.Receipt
		if err := json.Unmarshal(stored, &again); err != nil {
			b.Fatal(err)
		}
		next := b.dial()
		r, err = transaction.Status(b.ctx, next, again)
		b.want(r, err, transaction.Applied)
		r, err = transaction.Cancel(b.ctx, next, again)
		b.want(r, err, transaction.Applied)
	})
	scenario("cancel", func(b *recipeBench) {
		block := b.open()
		before, pending := b.prepare(block, 100), b.prepare(block, 200)
		r, err := transaction.Cancel(b.ctx, b.c, before)
		b.want(r, err, transaction.Cancelled)
		r, err = block.Submit(b.ctx, before, value(100))
		b.want(r, err, transaction.Cancelled)
		b.write("hold", true)
		ctx, cancel := context.WithTimeout(b.ctx, time.Second)
		defer cancel()
		r, err = block.Submit(ctx, pending, value(200))
		b.want(r, err, transaction.Pending, transaction.ErrPending)
		ctx, cancel = context.WithTimeout(b.ctx, time.Second)
		defer cancel()
		r, err = transaction.Cancel(ctx, b.c, pending)
		b.want(r, err, transaction.Pending, transaction.ErrPending)
		b.write("hold", false)
		r, err = transaction.Cancel(b.ctx, b.c, pending)
		b.want(r, err, transaction.Cancelled)
		b.speed(0)
	})
	scenario("online change", func(b *recipeBench) {
		block := b.open()
		receipt := b.prepare(block, 100)
		b.write("hold", true)
		ctx, cancel := context.WithTimeout(b.ctx, time.Second)
		defer cancel()
		r, err := block.Submit(ctx, receipt, value(100))
		b.want(r, err, transaction.Pending, transaction.ErrPending)
		late := b.prepare(block, 200)
		b.write("command", onlineChange)
		r, err = block.Submit(b.ctx, late, value(200)) // the client sees it before the program does
		b.want(r, err, transaction.NotSent, client.ErrStaleTypes)
		if b.types, err = b.d.Types(b.ctx); err != nil {
			b.Fatal(err)
		}
		b.write("hold", false)
		eventually(b.T, "the program decided", func() bool {
			r, err = transaction.Status(b.ctx, b.c, receipt)
			return !errors.Is(err, transaction.ErrPending)
		})
		b.want(r, err, transaction.Rejected)
		if r.Reason != transaction.ReasonRevision {
			b.Errorf("the reason is %v", r.Reason)
		}
		b.speed(0)
	})
	scenario("restarts", func(b *recipeBench) {
		block := b.open()
		applied, unsent := b.prepare(block, 100), b.prepare(block, 200)
		r, err := block.Submit(b.ctx, applied, value(100))
		b.want(r, err, transaction.Applied)
		copied := func() transaction.Receipt {
			var out transaction.Receipt
			j, err := json.Marshal(applied)
			if err := errors.Join(err, json.Unmarshal(j, &out)); err != nil {
				b.Fatal(err)
			}
			return out
		}
		b.write("command", restartWithRecords)
		r, err = transaction.Status(b.ctx, b.c, copied())
		b.want(r, err, transaction.Applied)
		b.write("command", restartWithoutRecords)
		r, err = transaction.Status(b.ctx, b.c, copied())
		b.want(r, err, transaction.Unknown, client.ErrOutcomeUnknown, transaction.ErrGenerationEnded)
		r, err = block.Submit(b.ctx, unsent, value(200))
		b.want(r, err, transaction.Unknown, client.ErrOutcomeUnknown, transaction.ErrGenerationEnded)
		b.write("command", restartWithoutGeneration)
		if _, err := block.Prepare(b.ctx, value(300)); !errors.Is(err, transaction.ErrNoTransactions) || !errors.Is(err, client.ErrNotSent) {
			b.Error(err)
		}
		b.speed(100)
	})
	scenario("rollover and capacity", func(b *recipeBench) {
		block := b.open()
		var last transaction.Receipt
		for speed := range 6 {
			last = b.prepare(block, speed)
			r, err := block.Submit(b.ctx, last, value(speed))
			b.want(r, err, transaction.Applied)
		}
		refused := b.prepare(block, 9)
		r, err := block.Submit(b.ctx, refused, value(9))
		b.want(r, err, transaction.Unknown, transaction.ErrFull, client.ErrOutcomeUnknown)
		r, err = transaction.Cancel(b.ctx, b.c, refused) // there are records for this only
		b.want(r, err, transaction.Cancelled)
		b.speed(5)
		b.write("command", endGeneration)
		eventually(b.T, "a new generation", func() bool {
			r, err = block.Submit(b.ctx, b.prepare(block, 9), value(9))
			switch { // the old one ends before the request, or after it
			case errors.Is(err, transaction.ErrGenerationEnded):
				b.want(r, err, transaction.Unknown, transaction.ErrGenerationEnded)
			case err != nil:
				b.want(r, err, transaction.Unknown, transaction.ErrClosing)
			}
			return err == nil
		})
		b.want(r, err, transaction.Applied)
		r, err = transaction.Status(b.ctx, b.c, last)
		b.want(r, err, transaction.Applied)
		b.speed(9)
	})
	scenario("contradictions", func(b *recipeBench) {
		block := b.open()
		receipt := b.prepare(block, 100)
		stored, err := json.Marshal(receipt)
		if err != nil {
			b.Fatal(err)
		}
		r, err := block.Submit(b.ctx, receipt, value(100))
		b.want(r, err, transaction.Applied)
		fresh := func() transaction.Receipt { // it does not know the outcome
			var out transaction.Receipt
			if err := json.Unmarshal(stored, &out); err != nil {
				b.Fatal(err)
			}
			return out
		}
		for fault := 1; fault <= 8; fault++ {
			b.write("fault", fault)
			ctx, cancel := context.WithTimeout(b.ctx, 500*time.Millisecond)
			if fault != 6 && fault != 7 {
				r, err := transaction.Cancel(ctx, b.c, fresh())
				b.want(r, err, transaction.Unknown, client.ErrOutcomeUnknown)
			}
			if fault >= 6 {
				if _, err := block.Prepare(ctx, value(200)); !errors.Is(err, client.ErrNotSent) {
					b.Errorf("fault %d: %v", fault, err)
				}
			}
			cancel()
			b.write("fault", 0)
			r, err := transaction.Status(b.ctx, b.c, fresh())
			b.want(r, err, transaction.Applied)
		}
		for _, name := range []string{"withoutCancel", "valuesFirst", "extraOutput", "valuesNumber", "otherResult"} {
			_, err := transaction.Open(b.ctx, b.d, b.types, "Broken."+name, recipeSchema)
			if !errors.Is(err, transaction.ErrIncompatible) || !errors.Is(err, client.ErrNotSent) {
				b.Errorf("%s: %v", name, err)
			}
		}
	})
	t.Run("same answers as the model", func(t *testing.T) {
		var mu sync.Mutex
		seen := map[string]map[model.Answer]bool{contract.Submit: {}, contract.Status: {}, contract.Cancel: {}}
		t.Run("seeds", func(t *testing.T) {
			for seed := range uint64(6) {
				t.Run(fmt.Sprint(seed), func(t *testing.T) {
					t.Parallel()
					sameAnswers(server(t, "transactions"), seed, func(request string, a model.Answer) {
						mu.Lock()
						defer mu.Unlock()
						seen[request][a] = true
					})
				})
			}
		})
		// All that decision 11 of ADR 0007 has for each request, and no other.
		all := []model.Answer{model.AnswerRecord, model.RefusedOther, model.RefusedGeneration, model.RefusedNoGeneration}
		for request, more := range map[string][]model.Answer{
			contract.Submit: {model.RefusedVersion, model.RefusedSchema, model.RefusedClosing, model.RefusedFull},
			contract.Status: {model.AnswerNoRecord},
			contract.Cancel: {model.RefusedVersion, model.RefusedSchema, model.RefusedFull},
		} {
			want := map[model.Answer]bool{}
			for _, a := range slices.Concat(all, more) {
				want[a] = true
			}
			if !maps.Equal(seen[request], want) {
				t.Errorf("%s got the answers %v, want %v", request, seen[request], want)
			}
		}
	})
	t.Run("other layout", func(t *testing.T) {
		t.Parallel()
		b := server(t, "transactions-other-layout")
		if _, err := transaction.Open(b.ctx, b.d, b.types, "Main.recipe", recipeSchema); !errors.Is(err, transaction.ErrIncompatible) {
			t.Error(err)
		}
	})
}
