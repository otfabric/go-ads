# Interoperability

`make interop` tests this module against the reference implementations of [ads-interop](https://github.com/otfabric/ads-interop).

**Evidence:** the Interop workflow runs on linux/amd64 and linux/arm64 for every pull request that changes code, and every night. It uses the images of ads-interop v0.5.0, pinned by digest in [interop/interop_test.go](interop/interop_test.go).

| Implementation | Version |
|---|---|
| Beckhoff.TwinCAT.Ads (.NET packages) | 8.0.123 |
| Beckhoff/ADS (AdsLib) | v113.0.33 |
| ads (Rust) | 0.4.4 |
| ads-client (Node.js) | 2.2.0 |
| ads-async (Python) | 0.3.1 |

No TwinCAT runtime and no Beckhoff device was tested.

## Our client against the .NET server

| Operation | Result |
|---|---|
| Device information, state | Works |
| Symbol table; handles; reads by handle and by address | Works for 15 symbols: BOOL, BYTE, integers, REAL, LREAL, STRING, WSTRING |
| Type table | Works: 16 types |
| A structure, an array, an enumeration and an alias | Read; the first three also written and read back |
| Parts by name: `Main.struct1.count`, `Main.array1[1]` | Works |
| Writes by name and by address | Works |
| Unknown symbol | `CodeSymbolNotFound` |
| Notifications | Works with `client.WithCompatibility(client.DotNetNotificationLength)`. Without it they are dropped and counted, and the connection stays open |
| Method calls, with `client.AllowUndetectedOnlineChange` because this server has no counter | Works: mixed sizes, outputs between inputs, strings, a structure in and out, no parameters. A refused call is an unknown outcome with the code 1 |

## Our client's transactions

The package `internal/transaction`, which is [not released](docs/TRANSACTIONS.md), against a program in C# of [ads-interop](https://github.com/otfabric/ads-interop/blob/main/docs/TRANSACTIONS.md), behind the .NET server. It is a second implementation of the rules in [ADR 0007](docs/adr/0007-plc-side-transactions.md), written from that record without code of this module. It has the same maintainer. The contract is experimental and not from Beckhoff, and **this is no evidence that it works with TwinCAT**.

| What | Result |
|---|---|
| Applied; submitted again from a stored receipt; rejected without a partial assignment | Works. The SHA-256 that the server computed of the values that arrived is that of the receipt |
| The answer to `Submit` is lost | The outcome is unknown, and `Status` on another connection settles it |
| Cancelled before the submission, and while pending | Works |
| Online change before the submission, and while pending | Not sent, and rejected. The change is a counter that goes up: no type changes |
| Restarts with and without records, a new generation, no free records | Works, and stays unknown where the record is lost |
| Contradictory answers, and contracts that do not fit | Refused: an unknown outcome, or an error of `Open` |
| The model in `internal/transaction/model`, given the same random requests and events | The same answers, and each kind of answer occurs |

## Our client's sum commands

| Command | Server | Result |
|---|---|---|
| Sum read (0xF080) | ads-async | Works for the symbols of the fixture, WSTRING excepted. When an item fails, this server answers the whole command with an error |
| Sum write (0xF081) | ads-rs | Works, with an error for the item that fails |
| Sum read-write (0xF082) | ads-rs | Works, with an error for each item that fails |
| Sum write by handle: 0xF005 in 0xF081, with a handle from 0xF082 | ads-rs | Works, with an error for the item with an unknown handle. Its only symbol was used, through `SumReadWrite` and `SumWrite` |
| Release of handles: 0xF006 in 0xF081 | none | ads-rs wants the handle in another place than Beckhoff, see [docs/STANDARDS.md](docs/STANDARDS.md#sum-commands) |
| Sum read | Beckhoff .NET | It has no sum commands: `CodeServiceNotSupported` |

The server of ads-rs is the device that the tests of that crate run against.

## Discovery and routes over UDP

These tests show that the messages agree, not that a TwinCAT device installs a route: the server of ads-rs builds its answers with the message type of that crate, checks the user and keeps no route.

| Our side | Other side | Identify | Add a route | Wrong password |
|---|---|---|---|---|
| `discovery.Identify`, `AddRoute` | server of ads-rs | Works | Works | `CodeInvalidAccess` |
| `discovery.Responder` | AdsLib | Works: the NetID, which is all it reads | Works | Refused with 0x704 |
| | ads (Rust) | Works | Works | Refused with 0x704 |
| | ads-async | Works | Works | It does not understand the answer and reports a timeout, see [LIMITATIONS.md](LIMITATIONS.md) |

The route table over ADS was not tested against another implementation.

## Other clients against our server

| Client | Works | Does not work |
|---|---|---|
| Beckhoff .NET | Information, state, symbol table, reads, writes, value conversion, notifications | Notifications need `server.WithCompatibility(server.DotNetAddNotification)` |
| AdsLib | What the adapter offers: information, state, symbol table, reads, writes, notifications | |
| ads (Rust) | What the adapter offers | |
| ads-client | What the adapter offers | |

Value conversion covers every symbol of the fixture: elementary types, strings, a structure, an array, an enumeration and an alias. ads-client uses the type table of the server for it. The .NET client also asks for the parts of the structure and the array by name.

Sum commands, each with items that succeed and items that fail:

| Client | Sum read | Sum write | Sum read-write |
|---|---|---|---|
| Beckhoff .NET | Works | Works | Works |
| ads-client | Works | Works | Works |
| ads (Rust) | Refused: it uses 0xF083 | Works | Works |
| AdsLib | Not offered by the adapter | the same | the same |

Method calls, with the same methods as above and one that the handler refuses with 0x706:

| Client | Result |
|---|---|
| Beckhoff .NET | Works |
| ads-client | Works |
| AdsLib, ads (Rust) | Not offered by the adapters |

Every client also gets the right return code for an unknown symbol, and for a write to a read-only symbol by handle and by address.

What was learned about the implementations is in [docs/STANDARDS.md](docs/STANDARDS.md#observed).
