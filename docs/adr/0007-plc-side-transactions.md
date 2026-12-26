# ADR 0007: Transactions that the PLC program applies

- Status: Accepted (maintainer, 2026-12-26), with the amendments of two reviews. Experimental: contract version 0, not validated with TwinCAT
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
| Identifier | 128 random bits that the caller makes for one transaction |
| Generation | 128 bits that name one unbroken memory of the program for records. The program makes a new one each time it can have lost records, or is about to drop some, and never uses one again |
| Digest | SHA-256 over the encoded values, as they are sent |
| Record | What the program remembers about a transaction: its identifier, its state, the revision and the digest, and the values as long as it can apply them |
| Receipt | What the caller keeps to find a transaction again: see decision 8 |

### Who does what

1. **The PLC program applies the values.** The client hands them over in one request, and the program copies them to its variables. The client writes to none of these variables itself.

2. **The values are a structure that the program declares**, such as `ST_Recipe`, and the program has the code that takes it over. There is no general service that writes any variable by name or address. The compiler then knows the types on both sides of each assignment, and a client can change only what the program offers.

3. **The program applies all values in one cycle of the task that owns the variables**, after it has checked all of them. When a value is not acceptable, it applies none. Between the first assignment and the last there is nothing that can fail or wait.

   **What "atomic" means here, and no more:** the task that owns the variables never runs its logic with a part of the values. Any other reader, such as another task, an HMI or an ADS client that reads the variables, needs synchronization that the program provides, or can see a mix. The library cannot check that, so the documentation has to say it.

   It does not mean that a transaction survives a power failure, that outputs or drives change at the same moment, or that several tasks or devices change together.

### The contract

4. The program offers a function block with four methods, called as ADR 0006 has it:

   | Method | Purpose | Changes |
   |---|---|---|
   | `Describe` | Version of the contract, identity of the schema of the values, the current generation, how many records are kept and are free | Nothing |
   | `Submit` | Hands over a transaction: a header and the values | Makes a record, or refuses the request; the values follow in the task |
   | `Status` | The record for an identifier | Nothing |
   | `Cancel` | Makes sure that a transaction is not applied from now on | Makes a record, or changes one that is `Pending`; never a value |

   The names, the types and the version are fixed when an implementation has run on a device, not before.

5. **`Submit` is a versioned contract of its own.** Its signature is fixed for a version of the contract, and is never edited: a change is a new version, with a method of another name next to the old one. Its first input is a header with the version, the identifier, the generation, the identity of the schema, the digest of the values, and the revision of the program that the client converted the values with: the count of online changes and the time the program was compiled.

   - The identity of the schema is a constant that the program declares with the structure of the values, and that its author changes with it. The client compares it with the one it was made for, and the program with its own. It finds an author's change that the revision does not explain, not a forgotten constant, so it does not replace the revision.
   - A header in a fixed place does not prove that the TwinCAT runtime hands over the original bytes when an online change comes between the call and the method. **This is an assumption until a device shows it.** One alternative to try there: the method takes the values as bytes in a structure of fixed size with their length, so that its signature stays the same when the values change, and the program converts them after it has compared the header.

6. **The program compares the revision with its own**, twice: when it receives the transaction, before it looks at the values, and in the cycle in which it applies them, before the first assignment. When it differs, nothing is applied. This closes the gap of ADR 0006 for the values, provided that the program sees its new counter whenever it runs with a new layout. That is the first question for a device.

7. **A transaction is applied at most once.** That is about its complete identity: the generation and the identifier in it, not the identifier alone over all generations. When `Submit` comes with an identity that has a record, the program applies nothing because of it. With the same digest and revision it answers with the record. With others it refuses the request, and the record stays what it was. `Cancel` with another digest or revision is refused in the same way: it is about another transaction.

   The digest is made by the library from the bytes that it sends. The program keeps and compares it, and does not have to work it out itself.

   **The library never gives an existing transaction another generation or identifier**, not after a refusal, a reconnect or a restart either. Trying again under a new identity is a new transaction, which only the caller can ask for.

8. **A transaction has a complete identity, the receipt**, and the caller stores it before `Submit` is sent:

   | Part | Why |
   |---|---|
   | AMS address of the device, and the name of the function block instance | Where to ask |
   | Version of the contract, and identity of the schema | What the program was asked with |
   | Generation | Whose memory can answer |
   | Identifier | Which transaction |
   | Revision of the program that the values were converted with | `Status` returns it, so that a mix-up shows |
   | Digest of the encoded values | That the values of `Submit` are those of `Prepare`. `Status` returns it too |

   The library gives the receipt before it sends anything, in a form to store, and takes it back after a restart of the client. `Submit` compares the digest of the values it is given with that in the receipt, and sends nothing when they differ. A record whose digest or revision is not that of the receipt is not taken as an answer about this transaction: the outcome is unknown.

   `Status` and `Cancel` need no more than a receipt. They read the methods of the program as it is now, and send the original identity: the revision in it is not compared with that of the program, because asking about an old transaction has to work after an online change. When the device no longer has a version of the contract that can answer, the outcome stays unknown.

   A NetID can be given to another device. The generation is random, so the other device does not know it.

### Records, generations and restarts

9. **A record is never forgotten while its identifier can still be accepted.** Both are tied to the generation: the program accepts a `Submit` or a `Cancel` only for the generation it is in, and drops records only together with their generation.

   - The number of records is fixed. `Submit` and `Cancel` for an identifier without a record both need a free one.
   - **When none is free, the program refuses the request with "full"**, and changes nothing. It does not drop an old record to make room, also not a cancelled one: that record is what keeps a late `Submit` out.
   - A `Cancel` that is refused because of that settles nothing. To make this rare, the program keeps a part of the records for `Cancel` only, and `Describe` says how many are free.
   - The program ends a generation when it decides to, for example when the records are nearly full. It stops accepting new transactions, which it refuses with "closing", waits until those it has are final, and then makes a new generation. A `Cancel` is still accepted in the meantime.
   - **What was admitted belongs to the generation.** A generation does not end while a submission or a cancellation that the program accepted waits in a queue, or while a method is between comparing the generation and queueing the request. Admitting, draining and changing the generation are therefore synchronized with each other: a request is either decided in the generation it was admitted for, or refused.
   - After a change the program keeps the records of the previous one as long as it can, for `Status` only.
   - `Submit` with a generation that ended is refused, also when its record is still there. That is about the request: see decision 11.

10. **A generation must be new after everything that can lose records**: a cold start, a download, a reset of the variables, a restore of an older state of persistent variables, and an online change that initializes the function block again.

    - A counter in a normal or a persistent variable is not enough, because each of these can set it back. Neither is the clock alone, which can be set back too.
    - The program must be able to show, from what the runtime gives it, that its generation is new. **When it cannot, it has no generation, and refuses every `Submit` and `Cancel`** until one is made in a way that is known to be new. How it does that is a question for a device.
    - Letting a client hand random bits to a program that has no generation is **not enough by itself**. When that message comes late or twice, a program that restarted again takes bits that it used before, and cannot know it. A contract that does this has to rule that case out first.
    - After a warm restart with persistent records, a transaction that was `Pending` is not applied. When the program can tell that none of its values was assigned, it becomes `Rejected`. Otherwise the generation ends, and the outcome is unknown.

### States and outcomes

11. **The answer to a request and the state of a transaction are two things**, and the contract returns them in separate fields.

    The state of a record:

    | State | Meaning | Final |
    |---|---|---|
    | `Pending` | Received and not applied yet | No |
    | `Applied` | All values were assigned, in one cycle | Yes |
    | `Rejected`, with a reason | Nothing was applied and nothing will be: another revision when it was to be applied, or a value that is not acceptable | Yes |
    | `Cancelled` | Nothing was applied and nothing will be, also when `Submit` arrives after this | Yes |

    **A final state never changes.** What a request can be answered with:

    | Answer | To | What it says about the transaction |
    |---|---|---|
    | Record | All | Its state. The only answer that gives one |
    | No record | `Status` | That there is none in this generation. `Submit` can still be on its way |
    | Refused: other values | `Submit`, `Cancel` | The identifier has a record made with another digest or revision. The answer includes its state, which stays: `Applied` stays `Applied` |
    | Refused: generation | All | **Nothing.** The transaction can have been applied in that generation |
    | Refused: full, closing, version, schema, revision, or no generation | `Submit`, `Cancel` | This request did nothing, and there is no record of the identifier in this generation |

    So the program looks for a record first, and gives a refusal of the last row only when there is none.

12. **Cancelling and applying exclude each other.** The step from `Pending` to `Applied` with the assignments, and the step from `Pending` to `Cancelled`, are each indivisible with respect to the other. `Cancel` changes a record only when it is `Pending`, and makes one when there is none. It leaves `Applied`, `Rejected` and `Cancelled` as they are and returns them.

    A way to do this without a lock: only the task that owns the variables changes the state of a record. The methods put requests in a queue, and `Cancel` answers "Pending, cancel requested" until the task has decided. The client asks again with `Status`. Where a method can interrupt the task, or the other way round, the queue itself needs the means of the runtime for this.

13. **What the client reports about a transaction is one of these**, and never something in between:

    | Outcome | What is known | Based on |
    |---|---|---|
    | Applied | All values were assigned together, once | The record |
    | Rejected | Nothing was applied and nothing will be | The record |
    | Cancelled | Nothing was applied and nothing will be | The record |
    | Not sent | The program did not get the transaction | `ErrNotSent`, for a receipt whose `Submit` was never sent |
    | Not accepted | The program refused this first and only `Submit`, and nothing was applied | A refusal of the last row in decision 11, to the only `Submit` that was sent for the receipt |
    | Pending | The program has it, and can still apply it | The record. The caller stopped waiting |
    | Unknown | Any of the above can be true | No valid answer, any ADS error after `Submit` was sent, a refusal because of the generation, or records that are gone |

    - **"Not accepted" needs proof that the refused `Submit` was the first and only one.** The library counts what it sent for a transaction that it prepared itself. Being in the same process is not enough: when `Submit` was called twice, a refusal of either is an unknown outcome, because the other can still arrive. After "not accepted" the library sends no other `Submit` for that receipt, so that the answer stays true.
    - For a receipt that was stored and read back, or whose history is uncertain for another reason, a refusal alone never gives a definite negative outcome. It is unknown.
    - The library sees only its own requests. A caller that submits a copy of the receipt from another process at the same time makes "not accepted" worthless, and the documentation has to say so.
    - **Lost evidence is never turned into "rejected".** That a request is refused now does not say what happened before.
    - "Rejected" is new: ADR 0006 has no such outcome, because an ADS error does not say that a method did not run. Here the program itself says it. An ADS error still does not.
    - "Applied" is about variables at one moment. It does not say that a machine did something, or that the variables still have these values.
    - "Pending" and "Unknown" are errors in Go, and errors with an outcome in adsctl. They are never reported as a success or as a failure.

14. **An unknown outcome can be resolved as long as the records of its generation are there**, and that is their point:

    - `Status` returns the record. That there is none is no proof.
    - `Cancel` settles that, unless it is refused: the program notes the identifier, and does not apply a `Submit` that arrives later. The answer is the final state, whichever it is.
    - When the records are gone, **the outcome stays unknown for good.** Reading the variables does not change that: they show what they hold now, which another client or the program can have written since, before or after. A person can decide with that, and the library does not.
    - What is certain then is that a late `Submit` of that generation is refused.

15. **The library does not submit twice by itself**, although decision 7 would make that safe. The rule of ADR 0002 has no exceptions, and the caller decides. Asking for the status changes nothing, and may be repeated while the caller waits.

### No fallback

16. **A transaction is applied by the PLC program, or it fails.** When the device does not have the contract, has another version, or does not tell about online changes, the call fails before anything is sent, with an error of its own and `ErrNotSent`. There is no option, in the library or in adsctl, that turns a transaction into a sum write, into separate writes or into a write of the structure.

    `AllowUndetectedOnlineChange` of ADR 0006 does not apply here: without the counter the program cannot do decision 6.

17. The words are kept apart. A sum write is never called a transaction in the documentation, and nothing else has an outcome "applied".

### Client, server and evidence

18. The client is a package `transaction` in this module, on the public API of `client`. It has no wire format of its own. A sketch, to show the outcomes:

    ```go
    tx, err := transaction.Open(ctx, device, types, "Main.recipe")
    receipt, err := tx.Prepare(values)       // sends nothing; store the receipt before you go on
    r, err := tx.Submit(ctx, receipt, values) // waits for a final state, or until ctx ends

    // later, also from another process and after an online change:
    r, err = transaction.Cancel(ctx, device, receipt) // the final state, or ErrUnknown
    ```

19. **Development and validation are separate steps.**

    | Step | What | Needs a TwinCAT device |
    |---|---|---|
    | 1 | The states as a model in Go, with tests of the properties in decision 20 | No |
    | 2 | A reference server | No |
    | 3 | The client and the life of a receipt | No |
    | 4 | Fixtures for this contract in ads-interop | No |
    | 5 | Experiments with all five questions below | Yes |
    | 6 | Version 1 of the contract, with names and types, and reference code for the PLC in Structured Text that was compiled and tested there | Yes |
    | 7 | The commands of adsctl | After the library is validated |

    Until step 6 the version of the contract is 0. A client of a later version refuses it, and nothing is kept compatible with it. What is published before is marked as experimental.

    **What is verified in the Go model is not verified on TwinCAT.** The model and a server made with go-ads show that the rules and the client agree. Every document and release note says which of the two a statement is about, and nothing says that transactions work with TwinCAT before step 6.

20. The tests are model-based, next to ordinary regression tests. Generated sequences lose, delay, reorder and repeat every message, change the program between any two steps, restart it with and without its records, fill the records, and end generations. After every step these properties are checked:

    - Values are applied wholly or not at all, and at most once for a complete identity.
    - A final state never changes, whatever arrives later.
    - Of `Cancel` and applying, exactly one wins.
    - A generation is never used again, and does not end with admitted work.
    - What the client reports is true for what the server did, or it is unknown.
    - A receipt that was stored and read back gives the same answers.

21. `adsctl transaction apply`, `status` and `cancel` follow after the library. `apply` writes the receipt to a file before it submits, and refuses to submit when it cannot. `status` and `cancel` take that file.

## Consequences

- The program has to be changed before anyone can use this. That is the price of a promise that holds.
- It needs TwinCAT 3: the counter of online changes, and methods that can be called through ADS.
- An array has to be in a structure, and the values must be of types that `Types.MethodCodec` accepts (ADR 0006, decision 6).
- After an online change every transaction with the old revision is refused or rejected, also when the layout of its values did not change. The caller reads the types again. This refuses more than needed, and never less.
- It is no protection against an attacker. ADS has no authentication, and whoever may call the methods may change the values (ADR 0003).
- Several function blocks, tasks or devices in one transaction are not possible.
- A program that cannot make sure that its generation is new offers no transactions after a restart. That is meant: the other choice is one that can be applied twice.
- A caller that does not store the receipt cannot find out what happened after a crash.

## Alternatives

- **A sum write, with a check or a read afterwards.** The program can use the values before the check, and another client can change them. It reports a mix instead of preventing one.
- **Fall back to a sum write when the program has no support**, with a warning or an option. The caller asked for "all or nothing" and would get something else exactly where it matters.
- **A general block that gets names or addresses with bytes, and copies them.** Works for any variable without code for each set. It writes memory by address in the PLC, and an online change can move it. It also gives every client that may call it access to everything.
- **Apply the values in the method itself.** Simpler, with no pending state. The method runs in the time left in the cycle, not in the task that owns the variables, and a long one can exceed the cycle.
- **A structure for the values and a flag, written with ordinary writes.** Needs no methods. Two clients can mix their values, the flag can arrive when only a part of them is there, and there is nothing to ask after a lost answer. To be looked at again if method calls turn out not to work with TwinCAT.
- **A number that counts up, in place of random bits.** Smaller, and the program could remember only the last one. Two clients would need to agree on it, and a client that restarts would have to know where it was.
- **Drop the oldest record when there is no room.** Never refuses for lack of room. A late `Submit` for the dropped identifier would be applied, a second time or after it was cancelled.
- **Compare only a checksum of the layout of the values.** Would accept more after an online change. The program would need code that works out its own layout, and nothing we know gives it that.
- **An expiry time instead of `Cancel`.** The program cannot know how long a message was on its way, and the clocks differ.

## Questions for a device

1. Does the program see the new count of online changes, and the new compile time, in the first cycle in which it runs with a new layout? Decision 6 depends on it. Whether an online change changes the compile time is [not documented](../STANDARDS.md) either.
2. What does a method get when the call was sent before an online change that changes its inputs, and arrives after it? And when the inputs stay the same, and only the type of a value inside them changes? Decision 5 depends on it.
3. Does a method call run between two cycles of the task that owns the variables, or can it interrupt one, and the other way round? Decision 12 depends on it.
4. What happens to a pending transaction and to the records during an online change, one that initializes the function block again included?
5. What can a program use to show that its generation is new after each case of decision 10?

A negative answer to 1 or 2 changes this record. So the contract is not frozen, and no code for the PLC is published, before they are answered.

## Decided by the maintainer

On 2026-12-26:

1. The program declares the values and their types (decision 2), and there is no general service.
2. `Cancel` is part of the first version.
3. Development does not wait for a TwinCAT device: the states, the reference server and the fixtures can be built once this record is accepted. Freezing the contract and publishing code for the PLC do wait (decision 19).
4. The record is accepted with four requirements, which are in the text: at most once is about the complete identity (decision 7), the receipt is bound to the values by a digest (decision 8), "not accepted" needs a proven history (decision 13), and a generation does not end with admitted work (decision 9).
