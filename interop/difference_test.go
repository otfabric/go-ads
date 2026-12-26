//go:build interop

// SPDX-License-Identifier: MIT

package interop

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	mathrand "math/rand/v2"
	"slices"
	"strings"

	"github.com/otfabric/go-ads/client"
	model "github.com/otfabric/go-ads/internal/transaction"
	"github.com/otfabric/go-ads/internal/transaction/contract"
)

// sameAnswers gives the model of this module and the program of ads-interop the
// same requests and events, and compares every answer. Both follow ADR 0007, and
// share no code. Where they differ, the record leaves something open.
//
// Generations are random on both sides, so an identity has the number of its
// generation here.
func sameAnswers(b *recipeBench, seed uint64, saw func(request string, a model.Answer)) {
	rnd := mathrand.New(mathrand.NewPCG(seed, 0))
	revision := model.Revision{OnlineChanges: 3, Timestamp: 1766707200} // of the fixture
	generationOff := false
	active := make([]byte, 32)
	submits, applied := uint64(0), uint64(0) // counted here, and by the program in Main.log
	p, err := model.NewProgram(model.Config{Schema: model.Schema(recipeSchema), Revision: revision, Size: 32, Records: 8, Reserved: 2, Previous: 1,
		NewGeneration: func() (g model.Generation, ok bool) {
			_, _ = rand.Read(g[:])
			return g, !generationOff
		},
		Check: func(v []byte) bool {
			speed := int32(binary.LittleEndian.Uint32(v[4:])) // #nosec G115 -- a DINT
			return speed >= 0 && speed <= 1000
		},
		Assign: func(v []byte) bool { copy(active, v); applied++; return true }})
	if err != nil {
		b.Fatal(err)
	}

	methods := map[string]*client.MethodHandle{}
	open := func() { // after an online change the client wants the types again
		if b.types, err = b.d.Types(b.ctx); err != nil {
			b.Fatal(err)
		}
		for _, name := range []string{contract.Describe, contract.Submit, contract.Status, contract.Cancel} {
			if h := methods[name]; h != nil {
				_ = h.Close(b.ctx)
			}
			if methods[name], err = b.d.OpenMethod(b.ctx, b.types, "Main.recipe", name); err != nil {
				b.Fatal(err)
			}
		}
	}
	open()
	call := func(name string, inputs map[string]any) any {
		b.Helper()
		r, err := methods[name].Call(b.ctx, inputs)
		if err != nil {
			b.Fatal(name, err)
		}
		return r.Return
	}

	// The generations of the model and of the program, in the order they began.
	var generations [2][]model.Generation
	describe := func() (out [2]model.Description) {
		b.Helper()
		if out[0], err = p.Describe(); err != nil {
			b.Fatal(err)
		}
		if out[1], err = contract.ToDescription(call(contract.Describe, nil)); err != nil {
			b.Fatal(err)
		}
		for i, d := range out {
			if d.Generation != (model.Generation{}) && !slices.Contains(generations[i], d.Generation) {
				generations[i] = append(generations[i], d.Generation)
			}
		}
		if len(generations[0]) != len(generations[1]) || (out[0].Generation == model.Generation{}) != (out[1].Generation == model.Generation{}) {
			b.Fatalf("generations: the model says %+v, the program %+v", out[0], out[1])
		}
		return out
	}

	// unknown is the number of a generation that neither side has or will have.
	// The next free number would become a real one later.
	const unknown = -1
	type request struct {
		model.Identity // without the generation
		generation     int
		values         map[string]any
	}
	// on gives the identity as one side knows it.
	on := func(side int, r request) model.Identity {
		id := r.Identity
		id.Generation = model.Generation{0xFF} // of unknown: 128 random bits are never this
		if r.generation != unknown {
			id.Generation = generations[side][r.generation]
		}
		return id
	}
	// plain replaces the generation in a reply by its number.
	plain := func(side int, r model.Reply) string {
		n := slices.Index(generations[side], r.Record.Generation)
		r.Record.Generation = model.Generation{}
		return fmt.Sprintf("answer %d, %+v, generation %d", r.Answer, r.Record, n)
	}
	// Every request that was made, also with a changed identity, once.
	var asked []request
	same := func(r request) func(request) bool {
		return func(o request) bool { return o.Identity == r.Identity && o.generation == r.generation }
	}
	var log []string
	compare := func(what string, r request) {
		b.Helper()
		if !slices.ContainsFunc(asked, same(r)) {
			asked = append(asked, r)
		}
		inputs := map[string]any{contract.Identity: contract.FromIdentity(on(1, r))}
		var mine model.Reply
		switch what {
		case contract.Submit:
			encoded, err := b.types.Encode("ST_Recipe", r.values)
			if err != nil {
				b.Fatal(err)
			}
			inputs[contract.Values] = r.values
			submits++
			mine, err = p.Submit(on(0, r), encoded)
			if err != nil {
				b.Fatal(err)
			}
		case contract.Status:
			mine, err = p.Status(on(0, r))
		default:
			mine, err = p.Cancel(on(0, r))
		}
		if err != nil {
			b.Fatal(err)
		}
		theirs, err := contract.ToReply(call(what, inputs))
		if err != nil {
			b.Fatal(what, err)
		}
		log = append(log, fmt.Sprintf("%s of %x in generation %d: %s", what, r.ID[:2], r.generation, plain(0, mine)))
		if got, want := plain(1, theirs), plain(0, mine); got != want {
			b.Fatalf("seed %d, %s:\nthe model   %s\nthe program %s\nafter:\n%s", seed, what, want, got, strings.Join(log, "\n"))
		}
		saw(what, mine.Answer)
	}

	var pool []request
	settle := func() {
		b.Helper()
		for range 10 {
			p.Cycle()
		}
		b.write("hold", false)
		eventually(b.T, "the program is idle", func() bool {
			d, err := contract.ToDescription(call(contract.Describe, nil))
			if err != nil {
				b.Fatal(err)
			}
			for _, r := range asked {
				id := on(1, r)
				reply, err := contract.ToReply(call(contract.Status, map[string]any{contract.Identity: contract.FromIdentity(id)}))
				if err != nil {
					b.Fatal(err)
				}
				if reply.Record.State == model.StatePending {
					return false
				}
			}
			return !d.Closing
		})
		b.write("hold", true)
	}
	event := func(name string) {
		b.Helper()
		log = append(log, name)
		switch name {
		case "settle":
			settle()
		case "online change":
			revision.OnlineChanges++
			p.OnlineChange(revision, true)
			b.write("command", onlineChange)
			open()
		case "restart with records":
			p.Stop()
			p.Restart(revision, true)
			b.write("command", restartWithRecords)
		case "restart without records":
			generationOff = false
			p.Stop()
			p.Restart(revision, false)
			b.write("command", restartWithoutRecords)
		case "restart without generation":
			generationOff = true
			p.Stop()
			p.Restart(revision, false)
			b.write("command", restartWithoutGeneration)
		case "end generation":
			p.EndGeneration()
			b.write("command", endGeneration)
		}
	}
	events := []string{"settle", "settle", "settle", "online change", "restart with records", "end generation", "end generation", "restart without records", "restart without generation"}

	b.write("hold", true)
	describe()
	for range 150 {
		if rnd.IntN(4+int(seed%2)*12) == 0 { // with few events the records run out
			event(events[rnd.IntN(len(events))])
		} else {
			if len(pool) == 0 || rnd.IntN(3) == 0 {
				speed := []int{rnd.IntN(1000), rnd.IntN(1000), 1001}[rnd.IntN(3)]
				encoded, err := b.types.Encode("ST_Recipe", value(speed))
				if err != nil {
					b.Fatal(err)
				}
				r := request{values: value(speed), generation: len(generations[0]) - 1,
					Identity: model.Identity{Schema: model.Schema(recipeSchema), Revision: revision, Digest: model.DigestOf(encoded)}}
				binary.LittleEndian.PutUint64(r.ID[:], rnd.Uint64())
				pool = append(pool, r)
			}
			r := pool[max(0, len(pool)-1-rnd.IntN(6))]
			switch rnd.IntN(12) { // each part of the identity
			case 0:
				r.Version++
			case 1:
				r.Schema[0]++
			case 2:
				r.Revision.OnlineChanges++
			case 3:
				r.Revision.Timestamp++
			case 4:
				r.Digest[0]++
			case 5:
				r.generation = rnd.IntN(len(generations[0])+1) - 1 // or unknown
			}
			compare([]string{contract.Submit, contract.Submit, contract.Status, contract.Cancel}[rnd.IntN(4)], r)
		}
		d := describe()
		for i := range d {
			d[i].Generation = model.Generation{}
		}
		if d[0] != d[1] {
			b.Fatalf("seed %d: the model describes %+v, the program %+v, after:\n%s", seed, d[0], d[1], strings.Join(log, "\n"))
		}
		// The same values twice would not show in the variables.
		if l := b.read("Main.log").(map[string]any); l["submits"] != submits || l["applied"] != applied {
			b.Fatalf("seed %d: %d submitted and %d applied, the program counts %v and %v, after:\n%s", seed, submits, applied, l["submits"], l["applied"], strings.Join(log, "\n"))
		}
		got, err := b.types.Encode("ST_Recipe", b.read("Main.active"))
		if err != nil {
			b.Fatal(err)
		}
		if !bytes.Equal(got, active) {
			b.Fatalf("seed %d: the variables are % x and % x, after:\n%s", seed, active, got, strings.Join(log, "\n"))
		}
	}
	for _, r := range slices.Clone(asked) { // what is remembered in the end
		compare(contract.Status, r)
	}
}
