# Transactions, internal and not supported

A set of values that the PLC program applies in one cycle, all of them or none, and what became of it. The design is [ADR 0007](adr/0007-plc-side-transactions.md).

**This is no API.** The client is the package `internal/transaction`, so only this module can import it. The contract with the program has version 0 and can change. The package moves out of `internal` when the contract was validated with a TwinCAT device and is final ([roadmap](ROADMAP.md)). Until then its source is in every release of the module, but it is neither exposed nor supported: do not copy it into a program.

## The package

| Identifier | Purpose |
|---|---|
| `Open`, `Block`, `Schema` | A function block instance that takes transactions. `Open` checks the contract, the schema of the values, and that the device tells about online changes |
| `Block.Prepare`, `Receipt` | Makes a transaction for values and changes nothing. The receipt identifies it: store it as JSON before you submit. Its checksum finds accidental damage, and not a change made on purpose. `Device`, `Instance`, `String` |
| `Block.Submit` | Sends the values once, after it compared their bytes with the digest of the receipt, and waits until the program has decided or the context ends |
| `Status`, `Cancel` | Ask about a transaction, or make sure that it is not applied from now on. They need a connection and a receipt, also in another process and after an online change |
| `Result`, `Outcome`, `Reason` | What is known: `Applied`, `Rejected` with `ReasonRevision`, `ReasonValues` or `ReasonRestart`, `Cancelled`, `Pending`, `NotSent`, `Unknown`; `Outcome.Final` |
| `ErrPending`, `ErrIncompatible`, `ErrNoTransactions`, `ErrValuesChanged`, `ErrReceipt`, `ErrClosing`, `ErrFull`, `ErrGenerationEnded`, `ErrNoRecord`, `ErrOtherTransaction` | See [Errors](#errors) |

Without an error the outcome is final. It can be `Rejected`, so look at it. A transaction is never submitted twice by the package, and there is no fallback to an ordinary write.

## Errors

An error of `transaction.Block.Submit`, `transaction.Status` or `transaction.Cancel` says what is known about the transaction, and not about one request. It matches exactly one of these:

| Error | What is known |
|---|---|
| `client.ErrNotSent` | Nothing was submitted with this receipt since `Prepare` made it. Another process that has a copy can have done so |
| `transaction.ErrPending` | The program has it and can still apply it |
| `client.ErrOutcomeUnknown` | Nothing. Ask with `Status`, or call `Cancel` for a final outcome |

It also matches the cause. None of these is an outcome:

| Error | Returned when |
|---|---|
| `transaction.ErrFull` | The program has no room for another record |
| `transaction.ErrClosing` | The program accepts no new transactions until it begins a new generation |
| `transaction.ErrGenerationEnded` | The program no longer has the memory that the receipt belongs to. The transaction can have been applied, and when the records are gone nobody can tell |
| `transaction.ErrNoTransactions` | The program accepts none now, because it cannot show that its memory is new |
| `transaction.ErrNoRecord` | The program does not know the transaction. A `Submit` can still be on its way |
| `transaction.ErrOtherTransaction` | The identifier belongs to a transaction with another revision, digest, schema or version |
| `transaction.ErrIncompatible` | The device does not have the contract, or has another version or schema |
| an error of the client | No valid answer came: `client.ErrTimeout`, `client.ErrConnectionLost`, `client.ErrInvalidAnswer`, `client.ErrStaleTypes`, an `adscodec.ReturnCode` |

A transaction that the program rejected is no error: look at `Result.Outcome`.

`Submit` sends nothing when the receipt is empty or for another function block (`transaction.ErrReceipt`), or when the bytes of the values do not have the digest of the receipt (`transaction.ErrValuesChanged`). When that receipt was settled before, a `Submit` that ends before the values were compared still returns its error, next to the final outcome: these can be other values. That error matches none of the three above. To read a stored receipt that was changed or is not complete also gives `transaction.ErrReceipt`.

`transaction.Open` and `Block.Prepare` change nothing. Their errors match `client.ErrNotSent` and the cause.

## Limits

- **The device needs a function block that is not published.** Nothing is kept compatible, stored receipts included. The client was tested with the reference server of this module, which follows a model in Go, and with a program in C# of [ads-interop](https://github.com/otfabric/ads-interop/blob/main/docs/TRANSACTIONS.md), which shares no code with it. Both follow the same record and have the same maintainer, and neither is a PLC program. That says nothing about TwinCAT: whether a runtime can follow the rules is open ([ADR 0007](adr/0007-plc-side-transactions.md#questions-for-a-device)).
- `transaction.Status` and `transaction.Cancel` read the whole type table of the device, and each question to the program takes up to 28 requests, most of them to check the revision.
- When the program lost its records, the outcome of a transaction that was not settled stays unknown for good.
