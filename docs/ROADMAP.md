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
| v0.13.0 | Secure ADS, for the modes a real TwinCAT runtime confirms ([ADR 0005](adr/0005-secure-ads-tls.md)) |
| v1.0.0 | Validated with TwinCAT, the gaps found there closed, a stable API |

[GAP-ANALYSIS.md](GAP-ANALYSIS.md) has the content of each release in detail, and why in this order.

**Transactions** that the PLC program applies ([ADR 0007](adr/0007-plc-side-transactions.md)) are a milestone of their own and hold up no release. The contract stays experimental with version 0. Until experiments with a TwinCAT device are done, the client is internal: a release has its source and neither exposes nor supports it ([TRANSACTIONS.md](TRANSACTIONS.md)). After them the contract is frozen, the client becomes public, and code for the PLC is published.

ADS over MQTT comes after v1.0.0, in a module of its own.

The client and the server are tested against the reference implementations of [ads-interop](https://github.com/otfabric/ads-interop).

Out of scope: EtherCAT, TwinCAT engineering, and changes to licences or boot projects.
