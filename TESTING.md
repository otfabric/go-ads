# Testing

| Command | What it does | In CI |
|---|---|---|
| `make check` | Everything the pull request gate runs, except fuzzing and cross-compilation | |
| `make test` | Every test without a build tag, with the race detector | Yes |
| `make e2e` | The client against the server on loopback TCP; part of `make test` | Yes |
| `make fuzz` | Every fuzz target for `FUZZTIME` (10 s by default) | Yes; 5 minutes each in the Nightly workflow |
| `make coverage-check coverage-pkg-check` | The coverage gates: 90 % in total, 80 % per package | Yes |
| `make cross` | Compiles for the supported platforms, 32-bit ARM included | Yes |
| `make interop` | Against other implementations, in Docker | Yes, on amd64 and arm64; also every night |

No test needs hardware.

The constants of `adscodec` are compared with a copy of Beckhoff's `AdsDef.h` in [adscodec/testdata/beckhoff](adscodec/testdata/beckhoff/README.md). The Nightly workflow runs `make adsdef-upstream`, which compares that copy with Beckhoff's current file.

The files in [tmc/testdata](tmc/testdata/README.md) are `.tmc` files of public projects; the README there gives source and licence. `TestExpansion`, `TestAliasChain` and `TestBudget` check that a small file cannot take much memory, and `TestForgedNames` that a file cannot give a type the name of another one.

`TestMethodCallChecks` lets each request of a method call fail in turn, and `TestMethodCallOutcome` tries what a device can answer: the error always matches exactly one of the three outcomes.

`TestMethodRunsOnce` calls a method that counts how often it ran, and loses, cuts or changes the answer on the way. The count is 1 in each case, also an hour later.

`server/safety_test.go` has the cases in which a method could get something else than the client sent: addresses that only a flag tells about, types that are added later, and ambiguous names. The handlers fail the test when they run. The requests are also sent without the checks of the client.

`TestMethodCodec` compares inputs and results with [adscodec/testdata/methods](adscodec/testdata/methods/README.md), the output of an encoder that shares no code with this module.

`internal/transaction/model` has model-based tests, a pattern for other protocols with states. They test the model in Go, not a PLC:

- A sequence of steps is a string of bytes, one byte for each step and its argument. Steps are requests, repeated and lost messages, late answers, cycles, online changes, crashes, restarts and changes of the generation.
- After every step, all invariants are checked against a separate account of what was assigned, and of the receipt each record was made for. It never uses the records or conclusions under test.
- `TestModelShort` runs every sequence of four steps, for 17 steps and four beginnings. `TestModelLong` runs 10,000 random ones with fixed seeds, each with its own choice of steps, and fails when an answer, a state or an outcome was never reached. `FuzzModel` uses the same bytes.
- A sequence that fails is shortened and printed with the names of its steps. Add it to the seeds of `FuzzModel`.

`TestConcurrent` runs requests, cycles and changes of the generation at the same time.

`internal/transaction/reference` is tested through `client`, over a network in memory: a lost answer that a second process settles with the stored receipt, online changes, restarts, full records, and four clients at once. Client and server are both from this module, so this is no evidence of interoperability.

`internal/transaction` is tested against that reference server, and for answers that break the contract against handlers of the test. Every check of a result also checks that its error matches exactly the outcome it stands for. `TestRandom` runs several clients with stored receipts, lost calls and answers, short time limits, online changes, restarts and ends of generations, and compares what they say with what the variables held after each cycle. `FuzzReceipt` reads stored receipts.

The interoperability tests have a second program, which shares no code with the model. `sameAnswers` gives both the same random requests and events and compares every answer. After each step it also compares the description, the values and how often they were assigned: the same values assigned twice would not show otherwise. In the end it asks for every identity that was ever sent, also the changed ones. A difference means that one of them is wrong, or that the record leaves something open. The first review of that program found three such cases.

The type tables in [adscodec/testdata/types](adscodec/testdata/types/README.md) were recorded from a TwinCAT 3.1.4026 runtime by another project, and from Beckhoff's .NET server. The README there gives source and licence.

## Interoperability tests

`make interop` uses the published images of ads-interop v0.6.0, pinned by digest in `interop/interop_test.go`. A reference client that answers otherwise than expected needs an entry in `differences` in `interop/reference_test.go`. An entry names every case it is for and the whole outcome, for a write with all bytes of the device that changed. Each of those cases has to run and to differ in that way: a case that passes, does not run, or differs in another way fails the test. These variables name other images, for example the `:dev` images that the Makefile of ads-interop builds (target `images`): `ADS_INTEROP_BECKHOFF_DOTNET_IMAGE`, `ADS_INTEROP_ADSLIB_IMAGE`, `ADS_INTEROP_ADS_RS_IMAGE`, `ADS_INTEROP_ADS_CLIENT_IMAGE`, `ADS_INTEROP_ADS_ASYNC_IMAGE`, `ADS_INTEROP_PLC4X_IMAGE`, `ADS_INTEROP_PYADS_IMAGE`. The tests use the Docker network 10.214.0.0/24.

## Time and goroutines

Tests of `client`, `server` and `internal/transport` run in a `testing/synctest` bubble on `internal/pipe`, a network in memory. Time limits are exact and take no real time, and a goroutine left at the end fails the test. `e2e` runs on real TCP and `discovery` on real UDP, both on loopback; they use `internal/leakcheck`.

## Coverage policy

Coverage counts every package except `e2e`, `interop`, `internal/pipe` and `internal/leakcheck`, which are test code.

## Contract test matrix

Rows of the lifecycle and concurrency standards of otfabric/engineering. Long-lived types: `client.Client`, `client.Subscription`, `client.Session`, `client.SessionSubscription`, `server.Server`, `server.Router`.

| Row | Client | Server |
|---|---|---|
| L1 Close twice | `TestClose` | every test (`run`) |
| L2 Concurrent Close | `TestClose` | `TestLoad` (e2e): Close while clients close |
| L3 Close during a blocked read | `TestClose` | every test (`run`) |
| L4 Close during a write | `TestBlockedWrite` | `TestSlowClient` |
| L5 Close during a handshake | n/a: ADS has none. Dial is cancelled in `TestDialFails` | n/a |
| L6 Cancel a pending request | `TestCancelAndLateAnswer`, `TestCancelBetweenHandoverAndClaim`, `TestNotSentIsNeverSent` | n/a: the server sends no requests |
| L7 Late answer | `TestCancelAndLateAnswer` | n/a |
| L8 Answer after reconnect | `TestSession`, `TestSessionRepeatsNothing`, and "session" in `TestInterop` for samples | n/a |
| L9 Callback calls a method | `TestHandlers` | `TestReentrantAndRepeatedTimeouts` |
| L10 Callback calls Close | `TestHandlers` | `TestCloseWithHandlers` |
| L11 Slow callback | `TestDropOldestAlone`, `TestBlockedLogger` | `TestHandlers`, `TestBlockedEvents` |
| L12 Queue at capacity | `TestDropOldest`, `TestFailOnOverflow` | `TestSlowClient`, `TestBlockedEvents` |
| L13 Concurrent sessions | n/a: one connection | `TestLoad` (e2e), `TestSlowClient` |
| L14 Failure during start | `TestDialFails` | `TestNewRefused`, `TestAcceptErrors` |
| L15 Shutdown | n/a: `Close` does not drain, `Wait` waits for application code | n/a, same |
| L16 Close racing reconnect | `TestSessionCloseInDial`, `TestSessionEnd` | n/a |
| C1 Callback blocks | `TestCloseWithBlockedHandler`, `TestDropOldestAlone` | `TestHandlers` |
| C2, C3 Callback calls the library | `TestHandlers` | `TestReentrantAndRepeatedTimeouts` |
| C4 Callback calls Close | `TestHandlers` | `TestCloseWithHandlers` |
| C5 Every slot occupied | n/a: a subscription has its own goroutine | `TestHandlers` |
| C6 Repeated timeouts | n/a: handlers have no time limit | `TestReentrantAndRepeatedTimeouts` |
| C7 Late result | n/a: handlers return nothing | `TestHandlers`, `TestLateChangeEvent`, `TestChangeEventAfterClose` |
| C8 Observer blocks or fails | `TestBlockedLogger` | `TestBlockedEvents` |
| C9 Store fails after a commit | n/a: nothing is stored | n/a |
| C10 Panic, `runtime.Goexit` | `TestHandlers` | `TestHandlers` |
| C11 Close with an abandoned callback | `TestCloseWithBlockedHandler` | `TestCloseWithHandlers` |
| C12 Cost without a callback | n/a: there is no earlier version to compare with | n/a |

`discovery.Responder` has no connections, sessions, queues or time limits, so only these rows apply:

| Row | Test |
|---|---|
| L1 Close twice, L3 Close during a blocked read | `TestResponderLifecycle`, `TestResponderListen` |
| L15 Shutdown, C1 Callback blocks, C11 Close with an abandoned callback | `TestResponderLifecycle` |
| L14 Failure during start | `TestResponderListen`, `TestResponderIgnoresAndRefuses` |
| C10 Panic | `TestAddRoute` |
