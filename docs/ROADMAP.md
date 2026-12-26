# Roadmap

Planned, not promised. The version numbers show the order.

| Release | Content |
|---|---|
| v0.1.0 | AMS/TCP, the ADS commands, client and server, notifications, reading and writing symbols |
| v0.2.0 | Sum commands, discovery and routes |
| v0.3.0 | Complex data types: type descriptions, structures, arrays and enumerations |
| v0.4.0 | Sum commands by symbol handle, types from `.tmc` files |
| v0.5.0 | Symbols opened with the handle first |
| v0.6.0 | Online changes noticed through the counters of TwinCAT 3 |
| v0.7.0 | A symbol and its types opened together, tied to one revision of the program; typed access only that way |
| v0.8.0 | Remote method calls ([ADR 0006](adr/0006-remote-method-calls.md)), experimental |
| v0.9.0 | Correct values and an orderly end: subscriptions removed when a client closes, the encoding of strings, subranges, inherited types, and program changes that can be missed today |
| v0.10.0 | More sum commands and notifications, times and attributes |
| v0.11.0 | Several devices behind one address, and a session that reconnects ([ADR 0008](adr/0008-router-and-reconnection.md)) |
| v0.12.0 | File access and the system service |
| v0.13.0 | An experimental TLS transport for Secure ADS ([ADR 0005](adr/0005-secure-ads-tls.md)) |
| v1.0.0 | A stable API, and the evidence of [automated tests](#evidence) for it |

[GAP-ANALYSIS.md](GAP-ANALYSIS.md) has the content of each release in detail, and why in this order.

## Evidence

No release waits for a test with a TwinCAT device. The project has none, and does not plan on one. What a release needs can be repeated by anyone, in CI on amd64 and arm64:

- interoperability with implementations written by others: Beckhoff's .NET server and AdsLib, and the open clients and servers of [ads-interop](https://github.com/otfabric/ads-interop)
- the type tables that another project recorded from a TwinCAT 3.1.4026 runtime
- tests in virtual time, which give the same result every time
- injected faults: cut and silent connections, refused, late and malformed answers, changes of the program

go-ads against go-ads proves little on its own, because both sides can share a mistake.

**TwinCAT devices stay an unverified environment**, and every document and release note that touches on them says so. What only a device can confirm is not claimed: method calls, transactions and Secure ADS stay experimental, also in v1.0.0, and outside its promise of a stable API. Reports of tests with a device are welcome, with the exact version and a capture or a log. [GAP-ANALYSIS.md](GAP-ANALYSIS.md#6-only-a-twincat-device-can-tell) has the questions.

The next round of hardening makes the client count a connection as answering only after an answer was matched to a request and checked. Today any frame that is marked as an answer is enough, so a peer that sends only answers to nothing keeps a session from trying another connection.

## Apart from the releases

**Transactions** that the PLC program applies ([ADR 0007](adr/0007-plc-side-transactions.md)) are a milestone of their own and hold up no release. The contract stays experimental with version 0. Until experiments with a TwinCAT device are done, the client is internal: a release has its source and neither exposes nor supports it ([TRANSACTIONS.md](TRANSACTIONS.md)). After them the contract is frozen, the client becomes public, and code for the PLC is published.

ADS over MQTT comes after v1.0.0, in a module of its own.

Out of scope: EtherCAT, TwinCAT engineering, and changes to licences or boot projects.
