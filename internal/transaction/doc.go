// SPDX-License-Identifier: MIT

// Package transaction hands a set of values to the PLC program, which applies
// all of them in one cycle or none, and finds out later what became of them.
//
// This is experimental. The program needs a function block for it, and the
// contract with that block has version 0: names, types and layout can change,
// and nothing is kept compatible. It was tested with a model of the rules in Go,
// behind the server of this module. That shows that client and rules agree. It
// does not show that a TwinCAT runtime can follow them: no device was tried.
// ADR 0007 in docs/adr has the rules and the open questions.
//
//	block, err := transaction.Open(ctx, plc, types, "Main.recipe", schema)
//	if err != nil {
//		return err
//	}
//	receipt, err := block.Prepare(ctx, values) // changes nothing
//	if err != nil {
//		return err
//	}
//	if err := store(receipt); err != nil { // as JSON, before you go on
//		return err
//	}
//	result, err := block.Submit(ctx, receipt, values)
//
// # Outcomes
//
// Without an error the outcome is final: [Applied], [Rejected] or [Cancelled].
// Look at it: a rejected transaction is no error. With an error of [Block.Submit],
// [Status] or [Cancel], the transaction is not settled as far as the receipt
// tells, and the error matches exactly one of these:
//
//   - [client.ErrNotSent]: no Submit was sent with this receipt since
//     [Block.Prepare] made it. Another process that has a copy can have sent one.
//   - [ErrPending]: the program has the transaction and can still apply it.
//   - [client.ErrOutcomeUnknown]: anything can be true.
//
// It also matches the cause, such as [ErrFull] or [client.ErrTimeout]. That a
// request was refused is a cause and no outcome: whoever has the receipt can
// submit it again. The one exception is a [Block.Submit] that ends before the
// values were compared with the receipt, for example with [ErrReceipt] or
// [ErrValuesChanged]: when the receipt was settled before, the result has that
// outcome, and the error matches none of the three.
//
// After ErrPending or ErrOutcomeUnknown, ask with [Status], or call [Cancel] to
// get a final outcome. Both work in another process with the stored receipt,
// and after an online change. Reading the variables does not tell: another
// client can have written them.
//
// # What it does not do
//
// A transaction is never submitted twice, and never given another identity.
// There is no fallback to an ordinary write. "Applied" says that the program
// assigned all values once. It does not say that a machine did something, or
// that the variables still have these values. Whoever reads the variables from
// outside the task that owns them can see a part of the values, unless the
// program prevents that.
package transaction
