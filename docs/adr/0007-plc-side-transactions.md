# ADR 0007: Transactions that the PLC program applies

- Status: Proposed. No code depends on it until the maintainer accepts it
- Date: 2026-12-26

## Context

An application sometimes has to change several variables together: a recipe, a set of limits, the parameters of a movement. Nothing in go-ads can promise that today:

| What there is | What it does not do |
|---|---|
| A sum write | It is not atomic. The device writes what it can, and an item that fails does not undo the others |
| A typed write of a structure | It is one request. No source that we know says that the PLC program never sees half of it |
| The comparison of revisions before a write or a call ([ADR 0006](0006-remote-method-calls.md), decision 3) | It leaves a gap: an online change between the comparison and the write is not noticed |
| A method call | It runs [after the PLC program, in the time left in the cycle](https://infosys.beckhoff.com/content/1033/tc3_adssamples_net/18014399555831179.html). That does not keep other tasks from the same variables. When the answer is lost, nobody knows whether it ran |

A client cannot close these gaps. **The PLC program can**: it decides when values are taken over, it knows its own layout at that moment, and it can remember what it did.

So this record is about a contract between a client and code in the PLC program. A device without that code has no transactions.

## Decision

### Terms

| Term | Meaning |
|---|---|
| Transaction | One set of values that the program applies as a whole or not at all |
| Identifier | 128 random bits that the caller makes for one transaction, and keeps |
| Record | What the program remembers about a transaction: its identifier and its state |
| Start | A number that the program changes each time it loses or drops records, and never uses again |

### Who does what

1. **The PLC program applies the values.** The client hands them over in one request, and the program copies them to its variables. The client writes to none of these variables itself.

2. **The values are a structure that the program declares**, such as `ST_Recipe`, and the program has the code that takes it over. There is no general service that writes any variable by name or address. The compiler then knows the types on both sides of each assignment, and a client can change only what the program offers.

3. **The program applies all values in one cycle of the task that owns the variables**, after it has checked all of them. When a value is not acceptable, it applies none. Between the first assignment and the last there is nothing that can fail or wait.

   Whether other tasks see a mix is up to the program: it has to give the values one owner, or protect them. The documentation has to say this, because the library cannot check it.

### The contract

4. The program offers a function block with four methods, called as ADR 0006 has it:

   | Method | Purpose | Changes |
   |---|---|---|
   | `Describe` | Version of the contract, the current start, how many records are kept | Nothing |
   | `Submit` | Hands over a transaction: a header and the values | Makes a record; the values follow in the task |
   | `Status` | The record for an identifier | Nothing |
   | `Cancel` | Makes sure that a transaction is not applied from now on | Makes or changes a record, never a value |

   The names, the types and the version are fixed when an implementation has run on a device, not before.

5. **The header comes first in `Submit`, and its layout never changes** within a version of the contract. It has the version, the identifier, the start, and the revision of the program that the client converted the values with: the count of online changes and the time the program was compiled.

6. **The program compares the revision with its own**, twice: when it receives the transaction, before it looks at the values, and in the cycle in which it applies them, before the first assignment. When it differs, nothing is applied. This closes the gap of ADR 0006 for the values, provided that the program sees its new counter whenever it runs with a new layout. That is the first question for a device.

7. **An identifier is applied at most once.** When `Submit` comes with one that has a record, the program does not apply anything: it answers with the state in the record, or refuses when the values are not the same as before.

   The program keeps a fixed number of records, so it has to drop some. **Before it drops any, it changes its start**, and from then on it refuses each `Submit` and `Cancel` with a start whose records it no longer has in full. Without this rule, a repeated or late `Submit` could be applied after its record was dropped. To let running transactions finish, a program can keep the records of the current start and the one before, and accept both.

### States and outcomes

8. The states of a record:

   | State | Meaning | Final |
   |---|---|---|
   | `Pending` | Received and not applied yet | No |
   | `Applied` | All values were assigned, in one cycle | Yes |
   | `Rejected`, with a reason | Nothing was applied and nothing will be: another revision, a value that is not acceptable, busy, other values for the same identifier | Yes |
   | `Cancelled` | Nothing was applied and nothing will be, also when `Submit` arrives after this | Yes |

   A refusal because the values differ from those of the record leaves that record as it is.

9. **What the client reports is one of these**, and never something in between:

   | Outcome | What is known | Based on |
   |---|---|---|
   | Applied | All values were assigned together | The record |
   | Rejected | Nothing was applied | The record, or the answer of the program to `Submit` |
   | Cancelled | Nothing was applied and nothing will be | The record |
   | Not sent | The program did not get the transaction | `ErrNotSent` |
   | Pending | The program has it, and can still apply it | The record. The caller stopped waiting |
   | Unknown | Any of the above can be true | No valid answer, any ADS error after `Submit` was sent, or records that are gone |

   - "Rejected" is new: ADR 0006 has no such outcome, because an ADS error does not say that a method did not run. Here the program itself says it. An ADS error still does not.
   - "Applied" is about variables. It does not say that a machine did something, or that the variables still have these values.
   - "Pending" and "Unknown" are errors in Go, and errors with an outcome in adsctl. They are never reported as a success or as a failure.

10. **An unknown outcome can be resolved**, and that is the point of the record. The caller asks for it with the identifier:

    - `Status` returns the state of the record. That there is none is no proof: `Submit` can still be on its way.
    - `Cancel` settles that. The program notes the identifier, and refuses a `Submit` that arrives later. The answer is either `Applied`, when it was too late, or `Cancelled`.
    - When the program no longer has the records of that start, because it was started or downloaded, or dropped them, the outcome stays unknown, and only the variables can tell.

      A `Submit` with such a start is refused. So one that is late cannot be applied after that either.

11. **The library does not submit twice by itself**, although decision 7 would make that safe. The rule of ADR 0002 has no exceptions, and the caller decides. Asking for the status changes nothing, and may be repeated while the caller waits.

### No fallback

12. **A transaction is applied by the PLC program, or it fails.** When the device does not have the contract, has another version, or does not tell about online changes, the call fails before anything is sent, with an error of its own and `ErrNotSent`. There is no option, in the library or in adsctl, that turns a transaction into a sum write, into separate writes or into a write of the structure.

    `AllowUndetectedOnlineChange` of ADR 0006 does not apply here: without the counter the program cannot do decision 6.

13. The words are kept apart. A sum write is never called a transaction in the documentation, and nothing else has an outcome "applied".

### Client, server and evidence

14. The client is a package `transaction` in this module, on the public API of `client`. It has no wire format of its own. A sketch, to show the outcomes:

    ```go
    tx, err := transaction.Open(ctx, device, types, "Main.recipe")
    id := transaction.NewID()                      // keep it before you submit
    r, err := tx.Submit(ctx, id, values)           // waits for a final state, or until ctx ends
    if errors.Is(err, transaction.ErrUnknown) {
        r, err = tx.Cancel(ctx, id)                // Applied, or Cancelled for good
    }
    ```

15. A reference server in Go behaves as the contract says. Tests lose, delay and repeat every message, change the program between any two steps, restart it, and make it drop records. The property to test: whatever happens, values are applied wholly or not at all, at most once, and a final outcome agrees with what the server did.

16. The reference code for the PLC is Structured Text, in this repository. **It is published only after it was compiled and tested with a TwinCAT runtime.** Until then there is a description, and the package is experimental, as method calls are.

17. `adsctl transaction apply`, `status` and `cancel` follow after the library. `apply` prints the identifier before it submits, so that it is known when the process is killed.

## Consequences

- The program has to be changed before anyone can use this. That is the price of a promise that holds.
- It needs TwinCAT 3: the counter of online changes, and methods that can be called through ADS.
- An array has to be in a structure, and the values must be of types that `Types.MethodCodec` accepts (ADR 0006, decision 6).
- After an online change every transaction with the old revision is rejected, also when the layout of its values did not change. The caller reads the types again. This refuses more than needed, and never less.
- It is no protection against an attacker. ADS has no authentication, and whoever may call the methods may change the values (ADR 0003).
- Several function blocks or several devices in one transaction are not possible.

## Alternatives

- **A sum write, with a check or a read afterwards.** The program can use the values before the check, and another client can change them. It reports a mix instead of preventing one.
- **Fall back to a sum write when the program has no support**, with a warning or an option. The caller asked for "all or nothing" and would get something else exactly where it matters.
- **A general block that gets names or addresses with bytes, and copies them.** Works for any variable without code for each set. It writes memory by address in the PLC, and an online change can move it. It also gives every client that may call it access to everything.
- **Apply the values in the method itself.** Simpler, with no pending state. The method runs in the time left in the cycle, not in the task that owns the variables, and a long one can exceed the cycle.
- **A structure for the values and a flag, written with ordinary writes.** Needs no methods. Two clients can mix their values, the flag can arrive when only a part of them is there, and there is nothing to ask after a lost answer. To be looked at again if method calls turn out not to work with TwinCAT.
- **A number that counts up, in place of random bits.** Smaller, and the program could remember only the last one. Two clients would need to agree on it, and a client that restarts would have to know where it was.
- **Compare only a checksum of the layout of the values.** Would accept more after an online change. The program would need code that works out its own layout, and nothing we know gives it that.
- **An expiry time instead of `Cancel`.** The program cannot know how long a message was on its way, and the clocks differ.

## Questions for a device

1. Does the program see the new count of online changes, and the new compile time, in the first cycle in which it runs with a new layout? Decision 6 depends on it. Whether an online change changes the compile time is [not documented](../STANDARDS.md) either.
2. What does a method get when the call was sent before an online change that changes its inputs, and arrives after it? The header has to be readable then.
3. Does a method call run between two cycles of the task that owns the variables, or can it interrupt one? The hand-over from the method to the task has to work in both cases.
4. What happens to a pending transaction and to the records during an online change?
5. Can a program notice every loss of its records, and make a start that it never used before? A cold start or a download can also reset the variable that it counts in.

A negative answer to 1 or 2 changes this record. They should be answered before the package is built, not after.

## For the maintainer to decide

1. The values are declared by the program (decision 2), and there is no general service.
2. `Cancel` is part of the first version (decision 10). Without it, a lost answer can stay unknown for good.
3. Whether to build the client and the reference server as experimental before a TwinCAT runtime is available, or to wait for the answers to questions 1 and 2. **Recommended: wait**, because both can change the contract, and a prototype of the PLC code is a small program.
