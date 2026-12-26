# Interoperability

`make interop` tests this module against the reference implementations of [ads-interop](https://github.com/otfabric/ads-interop).

**Evidence:** the Interop workflow runs on linux/amd64 and linux/arm64 for every pull request that changes code, and every night. It uses the images of ads-interop v0.6.0, pinned by digest in [interop/interop_test.go](interop/interop_test.go).

| Implementation | Version |
|---|---|
| Beckhoff.TwinCAT.Ads (.NET packages) | 8.0.123 |
| Beckhoff/ADS (AdsLib) | v113.0.33 |
| ads (Rust) | 0.4.4 |
| ads-client (Node.js) | 2.2.0 |
| ads-async (Python) | 0.3.1 |
| Apache PLC4X (Java) | 1.0.0 |
| pyads (Python) | 3.6.0. Its client is a wrapper of AdsLib and no evidence of its own; its server is |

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
| Every elementary type at both limits, WSTRING, nested structures, an array with two dimensions, one with a negative index | Read, written and read back |
| WriteControl | Works: the state changes. The server ignores the data |
| Cyclic notifications | 100 and 200 ms: samples come 109 and 209 ms apart |
| Unknown symbol | `CodeSymbolNotFound` |
| Notifications | Works with `client.WithCompatibility(client.DotNetNotificationLength)`. Without it they are dropped and counted, and the connection stays open |
| `client.Session` after a lost connection | The subscription comes back after one gap. The server goes on sending the samples of the old subscriptions; they are dropped. Now and then it answers nothing on the new connection: the session then makes another one |
| Method calls, with `client.AllowUndetectedOnlineChange` because this server has no counter | Works: mixed sizes, outputs between inputs, strings, a structure in and out, no parameters. A refused call is an unknown outcome with the code 1 |

## Our client's transactions

The package `internal/transaction`, which is [not supported for use](docs/TRANSACTIONS.md), against a program in C# of [ads-interop](https://github.com/otfabric/ads-interop/blob/main/docs/TRANSACTIONS.md), behind the .NET server. It is a second implementation of the rules in [ADR 0007](docs/adr/0007-plc-side-transactions.md), written from that record without code of this module. It has the same maintainer. The contract is experimental and not from Beckhoff, and **this is no evidence that it works with TwinCAT**.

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
| Sum read (0xF080), sum write (0xF081) | pyads | Works by address. It gives no answer when an item does not exist. Its entries of symbols are malformed, and refused |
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
| ads-async | Information, symbol table, reads, writes, notifications | Types of 64 bits, see below |
| PLC4X | Information, WriteControl, the symbol table, cyclic notifications, reads and writes of bytes, by name too, and of dates, times of day, arrays and structures by type | Elementary types by type: PLC4X looks them up in the type table, and the fixture has no entries for them |
| pyads (AdsLib) | What the adapter offers | |

Value conversion covers every symbol of the fixture: elementary types, strings, a structure, an array, an enumeration and an alias. ads-client uses the type table of the server for it. The .NET client also asks for the parts of the structure and the array by name.

Every client also asks two devices behind one `server.Router`, with the same NetID and different ports, and a third port without a device: it gets the information of each, and 0x6. ads-async does not look at the error code in the AMS header, and reports an empty answer as a success there.

### Values at their limits

Each client writes 30 values by type: both limits of every elementary type, strings, an enumeration, arrays and structures. The test compares the bytes that the server stored with the expected ones, looks for changes elsewhere, and reads the value back. The exact deviations are in [interop/reference_test.go](interop/reference_test.go); one more or one less fails the test. None of them is a defect of this module.

| Client | Deviates |
|---|---|
| Beckhoff .NET | LWORD: bytes instead of a number, and no write, when the type table has no entry for it, as here |
| AdsLib | **Writes wrong bytes for SINT and LINT and reports a success**: the text of the number. The adapter does not offer the other types that the library does not know |
| ads-client | **An array with two dimensions: writes 24 bytes for 12, over the next variable**. No LDATE, LTIME_OF_DAY and LDATE_AND_TIME |
| ads-async | Types of 64 bits, WSTRING, arrays with two dimensions or a negative index, nested structures, and STRING outside ASCII |
| pyads | Sends a STRING as UTF-8. No arrays with two dimensions or a negative index, no nested structures |
| PLC4X | Elementary types, strings and enumerations, see above; the largest LTIME, LDATE and LDT |

As bytes, by name, every client reads and writes all of them.

### Notification times

For a cycle of 100 ms, samples arrive 100 ms apart at Beckhoff .NET, AdsLib, pyads and ads-client, and 10 ms apart at ads (Rust), ads-async and PLC4X, which send milliseconds where this server and Beckhoff's .NET server read units of 100 ns. See [docs/STANDARDS.md](docs/STANDARDS.md#observed): what TwinCAT does is open.

Sum commands, each with items that succeed and items that fail:

| Client | Sum read | Sum write | Sum read-write |
|---|---|---|---|
| Beckhoff .NET | Works | Works | Works |
| ads-client | Works | Works | Works |
| ads (Rust) | Works, with 0xF083 | Works | Works |
| AdsLib | Not offered by the adapter | the same | the same |

Method calls, with the same methods as above and one that the handler refuses with 0x706:

| Client | Result |
|---|---|
| Beckhoff .NET | Works |
| ads-client | Works |
| AdsLib, ads (Rust) | Not offered by the adapters |

Values that depend on their declaration, with types and symbols of the test server of this module and not of the fixture:

| Value | Beckhoff .NET | ads-client |
|---|---|---|
| A `STRING` with `TcEncoding`, as a symbol, as a member, and in an array that is a member | UTF-8, as here | the same |
| An array of `STRING` that is a symbol | UTF-8, as here | Latin-1 |
| A `STRING` with the attribute only in the entry of its type | Latin-1. Refused here, unless it is ASCII | the same |
| A type that extends another one, whose entry has all members | All members, as here | the same |
| The same, whose entry has only its own members | Only those: the adapter shows the member list of the library, which leaves the base out | All members, as here |

This shows how clients read such entries, and not what a TwinCAT device sends.

Every client also gets the right return code for an unknown symbol, and for a write to a read-only symbol by handle and by address.

What was learned about the implementations is in [docs/STANDARDS.md](docs/STANDARDS.md#observed).
