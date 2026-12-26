# Gap analysis, December 2026

What go-ads and adsctl lack, what lacks evidence, and in which order to work on it before v1.0.0. The maintainer reviewed it; the [decisions](#decisions) are at the end, and [ROADMAP.md](ROADMAP.md) follows them.

**Closed since, in v0.9.0:** G1 to G5. What stays open of them needs a device: D2 and D6.

**Closed in v0.10.0:** G6, G8 to G10, G19 to G21, G23, T1, T2 and T4. T3 is closed for the server; for the client no reference server has all it needs. Of G8, the modes in context wait for a device (D10). Of G21, bit fields of more than one bit stay refused, as no source for their layout was found.

**Basis:** the [functionality matrix](https://github.com/otfabric/ads-interop/blob/v0.6.0/docs/FUNCTIONALITY.md) of ads-interop v0.6.0, with 167 features and seven reference implementations, each read in the source of its pinned version. **No TwinCAT runtime was tested**, so nothing here says how a device behaves.

| | Provides, of the features that apply | Behaviour confirmed by another implementation | Only a part of it | Only that a request is answered |
|---|---|---|---|---|
| go-ads client | 91 of 162 | 52 | 6 | 4 |
| go-ads server | 84 of 156 | 50 | 6 | 6 |
| adsctl client | 86 of 162 | 40 | 5 | 4 |
| adsctl server | 63 of 156 | 20 | 3 | 2 |

The seven references together provide 130 of 162 in a client and 94 in a server. Two independent ones agree on the behaviour of 48.

**Size**: S under 200 lines with tests, M under 800, L more. **Priority**: P1 before v1.0.0, P2 useful before v1.0.0, P3 later or on demand. References in brackets have the feature but gave no independent evidence for it. pyads uses AdsLib for its client and is not named next to it.

## Summary

1. **Correctness comes before features.** Five gaps can give a wrong value, miss a change of the program, or leave something behind on a device (G1 to G5). They are small.
2. **The router is the feature that is missed most**: without it a program on a TwinCAT PC cannot share the port of the local router, and two programs on one host compete for one route.
3. **Sum reads with variable lengths (0xF083, 0xF084) are the only missing sum commands with a layout that is clear enough.** The notification sum commands (0xF085, 0xF086) agree only between the client and the test server of one library.
4. **Some questions only a TwinCAT device can answer**: section 6 has the list. They hold up no release ([decision 2](#decisions)).
5. **Transactions must not block the releases behind them.** They wait for experiments, so their package was taken out of the public API. See [Decisions](#decisions).

## 1. In the specification, missing from go-ads

| # | Gap | Industrial use | References | Needs | Size | Priority | Milestone |
|---|---|---|---|---|---|---|---|
| G1 | `Client.Close` sends no DeleteNotification. A device that keeps the subscriptions of a closed connection collects them; Beckhoff's .NET server does | Gateways that reconnect for months | AdsLib, ads-client, .NET, ads-rs remove them | An orderly end, `Shutdown(ctx)` | S | P1 | v0.9.0 |
| G2 | The attribute `TcEncoding` is not read: a UTF-8 STRING is decoded and written as Latin-1, without a warning | Recipes, batch names, operator texts | ads-client, .NET | Attributes of types and symbols | M | P1 | v0.9.0 |
| G6 | Sum read with lengths: 0xF083 and 0xF084 | Strings and arrays of varying length in one cycle | ads-rs, .NET. No reference server has 0xF084 | | M | P1 | v0.10.0 |
| G7 | Sum add and delete notification: 0xF085, 0xF086 | Hundreds of tags subscribed at start | (ads-rs), .NET client. The descriptions contradict each other | A device to confirm the layout | M | P2 | after the device |
| G8 | Transmission modes "in context", and the maximum delay in the server | Samples in step with the PLC cycle; less load by batches | AdsLib, .NET, ads-async | A device for in context | S | P2 | v0.10.0 |
| G9 | Notifications of 0xF008 in the server. PLC4X does not open a symbol without them | Clients that watch for a download | PLC4X, .NET server | | S | P1 | v0.10.0 |
| G10 | Value by name in one request (0xF004), one type by name (0xF011) in the client | Fewer round trips on slow links; devices with large type tables | ads-client, .NET | | S | P2 | v0.10.0 |
| G11 | Files: open, read, write, seek, close, delete, find | Recipes, logs, boot files | AdsLib, ads-rs, ads-async | A device, as the one test server simulates a single file | M | P2 | v0.12.0 |
| G12 | System service: time, router and target information, state of the system | Asset inventory, diagnostics | AdsLib, .NET, ads-client, each a part | Several AMS ports for the server; a device | M | P3 | v0.12.0 |
| G13 | Secure ADS | Plants that forbid plain text on the network | .NET | [ADR 0005](adr/0005-secure-ads-tls.md); a device | L | P1 for production use | v0.13.0 |
| G14 | ADS over MQTT | Machines behind NAT, central brokers | None of the seven | A module of its own; a device | L | P3 | after v1.0.0 |
| G15 | CoE, SoE, EtherCAT master, NC | Drives and terminals | AdsLib for the master | Raw requests carry them today | M each | P3 | on demand |
| G16 | Process image: clear, exchange, sizes; JSON by ADS; address by handle | Commissioning | None | A device | S each | P3 | on demand |

## 2. In other implementations, missing from go-ads

| # | Gap | Industrial use | References | Needs | Size | Priority | Milestone |
|---|---|---|---|---|---|---|---|
| G3 | The bounds of a subrange are not checked: 99 is written to an `INT (1..5)` | Setpoints with limits | Six do not check them; for .NET it was not established. The bounds are in the type name | | S | P1 | v0.9.0 |
| G4 | Members of the base type of a function block. If a device lists only those of the derived one, a read leaves the others out without an error | Object-oriented PLC libraries | ads-client, .NET | A recorded table with `EXTENDS` | S to M | P1 | v0.9.0 |
| G5 | A change of the program can be missed in two places: the evidence found with one `Types` does not count for tables that were read separately, and a typed write to a member does not look at the description of the structure around it, where a device may give the only address flag | Writes after an online change or a download | Not compared: the check is this library's own, see section 7 | The behaviour of a device: D2 | S to M | P1 | v0.9.0 |
| G17 | AMS router: several programs and ports behind one address (`server.Router`, v0.11.0), and registration with a local TwinCAT router (open: D12) | Gateways, containers on one host, software on the TwinCAT PC | .NET (both); AdsLib, ads-rs, ads-client (registration) | Several ports for the server | L | P1 | v0.11.0 |
| G18 | Reconnection with subscriptions | Every gateway that runs unattended | ads-client, .NET, ads-async | G1; an ADR. Changes are never repeated | M | P1 | v0.11.0 |
| G19 | Splitting sums above 500 items | Large tag lists | pyads | A decision: a write in parts can succeed in part | S | P2, reads only | v0.10.0 |
| G20 | TIME, DATE and the like as durations and dates | Every report and shift record | .NET, PLC4X. The others give the number | | S to M | P1 | v0.10.0 |
| G21 | Attributes, GUIDs and bit fields of more than one bit | Units and descriptions for tag import | ads-client, .NET | With G2 | M | P2 | v0.10.0 |
| G22 | Method calls with arrays and `VAR_IN_OUT` | PLC libraries with buffers | .NET | The layout from a device | M | P2 | after the device |
| G23 | Batches in the server: several samples in a frame | Tests of clients | .NET server | G8 | M | P3 | v0.10.0 |

Not proposed, although others have it: sending a STRING as UTF-8 without knowing the encoding (pyads), one error for a whole sum (ads-async, PLC4X), and a type by its size alone (AdsLib).

## 3. In go-ads, missing from adsctl

| # | Gap | Use | Size | Priority | Release of adsctl |
|---|---|---|---|---|---|
| C1 | Times as text: `T#1h30m` and dates instead of a number | Every operator | S, after G20 | P1 | with go-ads v0.10.0 |
| C2 | Raw ReadWrite, with `--yes` | Diagnosis of any service | S | P1 | next |
| C3 | The type table: `adsctl types` | Tag import, support | S | P1 | next |
| C4 | `.tmc` files in `serve`, and types from one for `read` and `write` | Simulation of a machine without its PLC | S | P2 | next |
| C5 | Sum read-write; handles taken in one sum in `sum read` | Long tag lists | S | P2 | with v0.10.0 |
| C6 | Methods, a counter of online changes and settable flags in `serve` | Tests of clients | S each | P3 | with v0.10.0 |
| C7 | Transactions | Recipes | M | wait | only when the contract is final |
| C8 | Exit code of a read with a malformed answer: the text says "outcome unknown", which matters only for a change | Scripts | S | P2 | next |

`serve` refuses new routes on purpose.

## 4. Implemented, insufficiently tested

These can be closed with the references of today, or with one more fixture.

| # | What | Missing test | Size | Priority |
|---|---|---|---|---|
| T1 | Several requests at a time | Against a foreign server | S | P1 |
| T2 | Several subscriptions on one connection, and their end | Against a foreign server and client | S | P1 |
| T3 | Handles in sums: read, write and release in the client | ads-rs wants the release in another place; .NET has the commands in its client only | S | P2 |
| T4 | Elements and members of members by name, in the server | A request of a foreign client for `a[1].b` | S | P2 |
| T5 | Unions, bit members and subranges | A fixture for the .NET server | M | P2 |
| T6 | adsctl: value by address, arrays of structures, tables of `serve` | The adapters have them now | S | P2 |
| T7 | Loss of samples, batches | A slow consumer against the .NET server | S | P2 |

## 5. Cannot be independently verified today

No reference server has it, so a test would only compare this module with itself.

| What | Why |
|---|---|
| 0xF084 | Only the .NET client knows it; no server |
| 0xF085, 0xF086 | Client and server of ads-rs only, and one author wrote both |
| Sum read where one item fails | The servers of ads-async and pyads fail as a whole or do not answer. Covered by answers recorded from TwinCAT 2.11 and 3.1.4026 |
| Files | AdsLib agrees with the server of ads-rs on open, read, write and delete. That server simulates one file and returns the same bytes whatever was written, so this says little about the content |
| Route table over ADS | No reference server has it |
| Counter of online changes | The .NET server has a constant one |
| Secure ADS, MQTT | No open server |

## 6. Only a TwinCAT device can tell

The project has no device, so these stay open and are documented as unverified. They are no condition for a release. Answers from others are welcome. The order is by the damage a wrong assumption can do.

| # | Question | Decides |
|---|---|---|
| D1 | Unit of the cycle time and the maximum delay: 1 ms or 100 ns. Two pages of Beckhoff disagree, and so do the clients | Whether every subscription is 10,000 times too slow or too fast |
| D2 | Handles, types and the counters across an online change and a download | The safety of typed writes |
| D3 | What happens to subscriptions when a connection ends | G1 |
| D4 | Layout of method calls | RPC leaves experimental |
| D5 | The transaction contract | Version 1 of it |
| D6 | Type table: base types, `TcEncoding`, unions, bit fields, packing. Whether `LDATE` and `LDT` are signed | G2, G4, T5 |
| D7 | Sum commands: a failing item, the limit of 500, 0xF084 to 0xF086 | G6, G7, G19 |
| D8 | Adding and removing routes, and which address is stored | Recommendation for production |
| D9 | WriteControl: states and data that a runtime takes | `adsctl control` |
| D10 | Files, 0xF011, notifications of 0xF008, in context | G8 to G11 |
| D11 | Secure ADS | G13 |
| D12 | How a program registers with a local TwinCAT router. Beckhoff specifies no wire format for it ([ADR 0008](adr/0008-router-and-reconnection.md)) | The rest of G17 |

## 7. Only in OT Fabric

None of the seven references has these. They have no peer to test against, so their evidence is their own tests and, for transactions, a second implementation by the same maintainer.

| What | Value | Risk |
|---|---|---|
| A typed write is refused when the program changed | No value lands in another variable after a download | D2 |
| Outcomes: not sent, refused, unknown; no silent repetition | Safe automation | |
| Transactions applied by the PLC program, with receipts | Recipes as a whole or not at all | D5; experimental, version 0 |
| `--yes` for every change, and a separate consent for a password in clear text | Operators | |
| Types from `.tmc` files in a client | Work without a type table | The size and layout compared with a device: D6 |
| Limits for memory, frames, handles and subscriptions in client and server | Hostile or broken peers | |

## Proposed roadmap

Version numbers give the order. Compatibility is no argument before v1.0.0.

| Release | Content | Leaves out |
|---|---|---|
| Before v0.9.0 | `transaction` left the public API, see decision 1 | |
| v0.9.0 | **Correct values and an orderly end**: subscriptions (G1), character encoding (G2), subranges (G3), inherited types (G4), revisions of the program (G5) | |
| v0.10.0 | **Complete sums and notifications**: G6, G8 to G10, G19, G23, T1 to T4. Also times as durations, and attributes: G20, G21 | G7 until D7 |
| v0.11.0 | **Router and reconnection**: G17, G18 | |
| v0.12.0 | Files and the system service: G11, G12 | |
| v0.13.0 | An experimental TLS transport for Secure ADS: G13 | The claim to support Secure ADS, until D11 |
| v1.0.0 | T1 to T7 are closed, and the API is frozen, without what is experimental | D1 to D12, which stay documented as unverified |
| Later | MQTT (G14), G15, G16, G22 | |

**An independent milestone, tied to none of these:** the transaction contract is validated with TwinCAT (D5) when somebody with a device does so, then finalized, then published as an API.

The sequence matters more than the numbers. Changes to the roadmap before this: correctness comes first, sums and notifications get a release of their own, files move behind the router, and MQTT moves behind v1.0.0, because no reference has it and it does not change the API.

## Decisions

By the maintainer, December 2026.

1. **Releases go on while transactions are held.** Skipping v0.9.0 would not be enough, as v0.10.0 would publish the package too. So `transaction` is an internal package until D5 ([TRANSACTIONS.md](TRANSACTIONS.md)). Nothing outside this repository imported it, its tests keep running, and there is no second module to version.
2. **No release needs a test with a TwinCAT device.** This replaces the decision that v1.0.0 needs one for D1 to D4 and D6 to D9. The project has none, and relies on [automated tests that anyone can repeat](ROADMAP.md#evidence). What was not verified is documented as such.
3. **Secure ADS stays an experimental TLS transport**, also in v1.0.0, until a runtime confirms it (D11).
4. **Correctness comes before features.**
5. **Compatibility is not kept before v1.0.0**, where the API gets better without it.
