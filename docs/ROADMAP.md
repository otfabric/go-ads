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
| v0.9.0 | Client for transactions that the PLC program applies ([ADR 0007](adr/0007-plc-side-transactions.md)), experimental |
| v0.10.0 | AMS router, file access |
| v0.11.0 | ADS over MQTT, in a module of its own |
| v0.12.0 | Secure ADS, for the modes a real TwinCAT runtime confirms ([ADR 0005](adr/0005-secure-ads-tls.md)) |

The client and the server are tested against the reference implementations of [ads-interop](https://github.com/otfabric/ads-interop). Reconnection has no release yet: a client ends with its connection. Transactions stay experimental with version 0 of the contract. ads-interop has a second implementation of the program. The contract is frozen, and code for the PLC is published, only after experiments with a TwinCAT device.

Before v1.0.0:

- Evidence of a program change found with one `Types` counts for the whole device, also for tables that were read separately.
- A typed write to a member looks at the description of the structure it is in, so an address flag that a device gives only there is noticed.

Out of scope: EtherCAT, TwinCAT engineering, and changes to licences or boot projects.
