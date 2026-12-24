# Release notes

Each release gets a section here before it is made. The Release workflow publishes that section as the notes of the GitHub release, and stops when it is missing. Until v1.0.0 a minor version may change the API; its notes then say how to migrate.

## v0.1.0

**Date:** 2026-12-24

The first release: an ADS client and an ADS server over TCP, in pure Go without dependencies.

### Added

- **`client`**: device information and state, WriteControl, reads and writes by address, by symbol name and by handle, the symbol table, conversion of elementary types and strings, and notifications with a bounded queue for each subscription. Every failed request says whether it was sent. Nothing is retried.
- **`server`**: a device with symbols, handlers for index groups and WriteControl, notifications on change and cyclic. Clients need a route, and symbols are read-only by default.
- **`adscodec`** and **`ams`**: the wire format, without I/O, with a fuzz target for each decoder.
- **Limits** on frames, connections, handlers, queues and memory, all with defaults.
- **Compatibility options** for two deviations of Beckhoff's .NET packages, off by default.

### Verification

- Tested against Beckhoff's .NET packages 8.0.123 (client and server) and the clients of AdsLib v113.0.33, ads 0.4.4 (Rust) and ads-client 2.2.0: [INTEROPERABILITY.md](https://github.com/otfabric/go-ads/blob/v0.1.0/INTEROPERABILITY.md).
- Not tested against a TwinCAT runtime or a Beckhoff device.

### Known limitations

- No structures, arrays or sum commands, no reconnection, no discovery, no ADS over MQTT and no Secure ADS: [LIMITATIONS.md](https://github.com/otfabric/go-ads/blob/v0.1.0/LIMITATIONS.md).

---
