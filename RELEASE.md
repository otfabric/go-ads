# Release notes

Each release gets a section here before it is made. The Release workflow publishes that section as the notes of the GitHub release, and stops when it is missing. Until v1.0.0 a minor version may change the API; its notes then say how to migrate.

## v0.2.0

**Date:** 2026-12-25
**Previous release:** v0.1.0

Sum commands, device discovery and route management.

**Migration from v0.1.0:** none. The API only grew, and code for v0.1.0 compiles as it is.

### Added

- **Sum commands** in `client` and `server`: `Device.SumRead`, `SumWrite` and `SumReadWrite` do several operations in one request, with a result for each item. `Limits.SumItems` bounds them.
  - Supported: sum read (0xF080), sum write (0xF081) and sum read-write (0xF082).
  - Not supported: 0xF083 to 0xF086, the reads with a length for each item and the notifications. The server refuses them with 0x701.
- **`discovery`**, a new package for UDP port 48899: `Identify` asks one device who it is, `Search` a network, and `AddRoute` adds a route with a user name and password. `Responder` is the device's side.
- **The route table over ADS** in `client`: `Device.Routes`, `AddRoute` and `RemoveRoute`. They need a route to the device, and send no password.
- **`adscodec`**: the wire format of all of these, with fuzz targets.

### Security

- `discovery.AddRoute` sends the password in clear, as the protocol wants it. It sends nothing without `InsecureSendPasswordInClear()`, not even an empty password. It sends one datagram, never repeats it, and never sends to a broadcast, multicast or network address.

### Behaviour to know about

- The server now answers the three sum commands. v0.1.0 refused them with 0x701.
- A sum write is not atomic and can succeed in part: an item that fails does not undo the others. Check the result of every item, not only the error of the call.
- Devices were seen to answer a wrong password with a message that is not valid. `discovery.AddRoute` then returns `ErrOutcomeUnknown` with `ErrInvalidAnswer`: whether the route was added is not known.

### Verification

- Tested against ads-interop v0.3.0, which adds the server of ads 0.4.4 (Rust), and ads-async 0.3.1 (Python), to the implementations of v0.1.0: [INTEROPERABILITY.md](https://github.com/otfabric/go-ads/blob/v0.2.0/INTEROPERABILITY.md).
- The tests of `AddRoute` show that the messages agree, not that a TwinCAT device installs the route: the reference server keeps none.
- Not tested: a TwinCAT runtime or a Beckhoff device, the route table over ADS against another implementation, and a search by broadcast on a network.

### Known limitations

- No structures or arrays, no reconnection, no AMS router, no ADS over MQTT and no Secure ADS. No removal of a route over UDP, and no route requests with an encrypted password: [LIMITATIONS.md](https://github.com/otfabric/go-ads/blob/v0.2.0/LIMITATIONS.md).

---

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
