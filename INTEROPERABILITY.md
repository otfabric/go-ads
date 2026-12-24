# Interoperability

`make interop` tests this module against the reference implementations of [ads-interop](https://github.com/otfabric/ads-interop).

**Evidence:** run on 2026-12-24 on linux/arm64 containers, with images built from ads-interop commit `8a5b15c`. Those images are not published yet, so no CI job repeats this run.

| Implementation | Version |
|---|---|
| Beckhoff.TwinCAT.Ads (.NET packages) | 8.0.123 |
| Beckhoff/ADS (AdsLib) | v113.0.33 |
| ads (Rust) | 0.4.4 |
| ads-client (Node.js) | 2.2.0 |

No TwinCAT runtime and no Beckhoff device was tested.

## Our client against the .NET server

| Operation | Result |
|---|---|
| Device information, state | Works |
| Symbol table; handles; reads by handle and by address | Works for 15 symbols: BOOL, BYTE, integers, REAL, LREAL, STRING, WSTRING |
| Writes by name and by address | Works |
| Unknown symbol | `CodeSymbolNotFound` |
| Notifications | Works with `client.WithCompatibility(client.DotNetNotificationLength)`. Without it they are dropped and counted, and the connection stays open |

## Other clients against our server

| Client | Works | Does not work |
|---|---|---|
| Beckhoff .NET | Information, state, symbol table, reads, writes, value conversion, notifications | Notifications need `server.WithCompatibility(server.DotNetAddNotification)` |
| AdsLib | What the adapter offers: information, state, symbol table, reads, writes, notifications | |
| ads (Rust) | What the adapter offers | |
| ads-client | What the adapter offers, except value conversion | Value conversion: it asks for data type descriptions, which the server does not have |

Every client also gets the right return code for an unknown symbol, and for a write to a read-only symbol by handle and by address.

What was learned about the implementations is in [docs/STANDARDS.md](docs/STANDARDS.md#observed).
