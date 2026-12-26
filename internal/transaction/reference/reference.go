// SPDX-License-Identifier: MIT

// Package reference makes the model of the transactions of ADR 0007 available
// through ADS: a function block of a [server.Server] with the methods of the
// contract.
//
// It shows that a client and the rules agree, over a real connection. It is
// not evidence of what a TwinCAT runtime does.
package reference

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/internal/transaction"
	"github.com/otfabric/go-ads/internal/transaction/contract"
	"github.com/otfabric/go-ads/server"
)

// The variables a client reads the revision of the program from.
const (
	onlineChanges = "TwinCAT_SystemInfoVarList._AppInfo.OnlineChangeCnt"
	appTimestamp  = "TwinCAT_SystemInfoVarList._AppInfo.AppTimestamp"
)

// Config describes a [Block].
type Config struct {
	Name   string // of the function block instance, such as "Main.recipe"
	Values string // type of the values: a structure that the server has
	Target string // symbol that the values are assigned to. New adds it, with that type; clients cannot write it
	Schema transaction.Schema

	Revision                    transaction.Revision
	Records, Reserved, Previous int // see [transaction.Config]

	// EndWhenFull begins a new generation as soon as no Submit finds room.
	EndWhenFull bool
	// NewGeneration is as in [transaction.Config]. Nil takes 128 random bits of
	// the operating system, which is new enough for a process on a computer. A
	// PLC needs a source of its own.
	NewGeneration func() (transaction.Generation, bool)
	// Check tells whether encoded values are acceptable. Nil accepts all. It
	// must not use the block.
	Check func(values []byte) bool
}

// Block is a function block with transactions, and the task that owns its
// variables. It is safe for concurrent use.
type Block struct {
	cfg     Config
	server  *server.Server
	program *transaction.Program

	mu       sync.Mutex // one change of the program at a time
	revision transaction.Revision
}

// New adds a function block to s, with the types of the contract, the variable
// that the values are assigned to, and the variables that tell the revision of
// the program. A server can have one. After
// an error, s may have a part of it and should not be used.
func New(s *server.Server, cfg Config) (*Block, error) {
	fail := func(err error) (*Block, error) { return nil, fmt.Errorf("transactions of %q: %w", cfg.Name, err) }
	// A symbol of its own has the type of the values for certain. The server
	// never removes or changes one, or gives its name to something else.
	if err := s.AddSymbol(server.Symbol{Name: cfg.Target, Type: cfg.Values}); err != nil {
		return fail(err)
	}
	now, _ := s.Value(cfg.Target) // exists now
	b := &Block{cfg: cfg, server: s, revision: cfg.Revision}
	if cfg.Check == nil {
		cfg.Check = func([]byte) bool { return true }
	}
	if cfg.NewGeneration == nil {
		cfg.NewGeneration = random
	}
	var err error
	b.program, err = transaction.NewProgram(transaction.Config{
		Schema: cfg.Schema, Revision: cfg.Revision, Size: len(now),
		Records: cfg.Records, Reserved: cfg.Reserved, Previous: cfg.Previous,
		NewGeneration: cfg.NewGeneration, Check: cfg.Check,
		// All values change under one lock of the server, so no client reads a
		// part of them.
		Assign: func(values []byte) bool { return s.SetValue(cfg.Target, values) == nil },
	})
	if err != nil {
		return fail(err)
	}

	blockType := "FB_Transactions"
	if err := s.AddTypes(append(contract.Types(), contract.BlockType(blockType, cfg.Values, uint32(len(now))))...); err != nil {
		return fail(err)
	}
	for _, sym := range []server.Symbol{
		{Name: cfg.Name, Type: blockType},
		{Name: onlineChanges, Type: "UDINT", Data: udint(cfg.Revision.OnlineChanges)},
		{Name: appTimestamp, Type: "UDINT", Data: udint(cfg.Revision.Timestamp)},
	} {
		if err := s.AddSymbol(sym); err != nil {
			return fail(err)
		}
	}
	for name, fn := range map[string]func(c server.Call, id transaction.Identity) (map[string]any, error){
		contract.Describe: b.describe, contract.Submit: b.submit, contract.Status: b.status, contract.Cancel: b.cancel,
	} {
		err := s.HandleMethod(cfg.Name, name, func(_ context.Context, c server.Call) (server.Result, error) {
			var id transaction.Identity
			var out map[string]any
			var err error
			if name != contract.Describe {
				id, err = contract.ToIdentity(c.Inputs[contract.Identity])
			}
			if err == nil {
				out, err = fn(c, id)
			}
			if errors.Is(err, transaction.ErrStopped) {
				err = adscodec.CodeInvalidState // a program that does not run has no answer
			}
			return server.Result{Return: out}, err
		})
		if err != nil {
			return fail(err)
		}
	}
	return b, nil
}

func random() (g transaction.Generation, ok bool) {
	_, _ = rand.Read(g[:]) // never fails, see crypto/rand
	return g, true
}

func udint(n uint32) []byte { return binary.LittleEndian.AppendUint32(nil, n) }

func (b *Block) describe(server.Call, transaction.Identity) (map[string]any, error) {
	d, err := b.program.Describe()
	return contract.FromDescription(d), err
}

func (b *Block) submit(c server.Call, id transaction.Identity) (map[string]any, error) {
	// The server has checked the length of the inputs.
	return reply(b.program.Submit(id, c.Request.Data[contract.IdentitySize:]))
}

func (b *Block) status(_ server.Call, id transaction.Identity) (map[string]any, error) {
	return reply(b.program.Status(id))
}

func (b *Block) cancel(_ server.Call, id transaction.Identity) (map[string]any, error) {
	return reply(b.program.Cancel(id))
}

func reply(r transaction.Reply, err error) (map[string]any, error) {
	return contract.FromReply(r), err
}

// Cycle runs the task once. It decides at most one transaction, besides the
// cancellations.
func (b *Block) Cycle() {
	b.program.Cycle()
	if d, err := b.program.Describe(); err == nil && b.cfg.EndWhenFull && d.FreeForSubmit == 0 {
		b.program.EndGeneration()
	}
}

// Run calls Cycle at the given interval until ctx ends.
func (b *Block) Run(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			b.Cycle()
		}
	}
}

// EndGeneration refuses new transactions, and begins a new generation when the
// ones that were accepted are decided.
func (b *Block) EndGeneration() { b.program.EndGeneration() }

// OnlineChange counts an online change. kept is false when it initialized the
// records.
func (b *Block) OnlineChange(kept bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.revision.OnlineChanges++
	b.program.OnlineChange(b.revision, kept)
	b.show()
}

// Stop ends the program between two cycles. Its methods then answer
// [adscodec.CodeInvalidState].
func (b *Block) Stop() { b.program.Stop() }

// Restart starts the program again, with or without its records.
func (b *Block) Restart(kept bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.program.Restart(b.revision, kept)
}

// Download replaces the program by one that was compiled at the given time. The
// records are gone, and the online changes count from 0.
func (b *Block) Download(timestamp uint32) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.program.Stop()
	b.revision = transaction.Revision{Timestamp: timestamp}
	b.show()
	b.program.Restart(b.revision, false)
}

// show writes the revision where clients read it. A client that reads it before
// or after the program has it sends a transaction that is rejected.
func (b *Block) show() {
	_ = b.server.SetValue(onlineChanges, udint(b.revision.OnlineChanges)) // both exist, as UDINT
	_ = b.server.SetValue(appTimestamp, udint(b.revision.Timestamp))
}
