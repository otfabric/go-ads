# go-ads

[![Go Version](https://img.shields.io/badge/Go-1.26%2B-00ADD8?style=flat&logo=go)](https://go.dev/)
[![Go Reference](https://pkg.go.dev/badge/github.com/otfabric/go-ads.svg)](https://pkg.go.dev/github.com/otfabric/go-ads)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)
[![CI Status](https://github.com/otfabric/go-ads/actions/workflows/ci.yml/badge.svg)](https://github.com/otfabric/go-ads/actions/workflows/ci.yml)
[![Interop](https://github.com/otfabric/go-ads/actions/workflows/interop.yml/badge.svg)](https://github.com/otfabric/go-ads/actions/workflows/interop.yml)
[![Code Coverage](https://codecov.io/gh/otfabric/go-ads/graph/badge.svg)](https://codecov.io/gh/otfabric/go-ads)
[![Latest Release](https://img.shields.io/github/v/release/otfabric/go-ads?label=release)](https://github.com/otfabric/go-ads/releases)

A Go implementation of ADS (Automation Device Specification) and AMS, the protocol of Beckhoff TwinCAT devices. No cgo, no dependencies outside the standard library.

**Status: v0, the API may change.** The client and the server work over TCP. They are tested against five other implementations, Beckhoff's own among them, but not against a TwinCAT runtime or a real device: see [INTEROPERABILITY.md](INTEROPERABILITY.md). [LIMITATIONS.md](LIMITATIONS.md) lists what is missing.

- `client`: device information and state, reads and writes by address or symbol name, several of them in one command, symbol table, structures and arrays, notifications, the route table, and calls of PLC methods (experimental)
- `transaction` (experimental, never tried on a TwinCAT device): a set of values that the PLC program applies as a whole or not at all, and what became of it. The program needs a function block for that, which is not published yet
- `discovery`: finds devices over UDP and adds routes to them
- `server`: a device with symbols, handlers for index groups and methods, notifications, and an allow list of clients
- `tmc`: reads the types and symbols of a TwinCAT project from its `.tmc` file
- `adscodec` and `ams`: the wire format, without I/O

New to ADS? Start with [PROTOCOL.md](PROTOCOL.md).

ADS has no encryption and no authentication. Use it on a protected network, and read [SECURITY.md](SECURITY.md).

## Install

```bash
go get github.com/otfabric/go-ads@latest
```

It needs Go 1.26 or later.

## Example

```go
c, err := client.Dial(ctx, "192.0.2.1", client.WithLocalAddr(local)) // the device needs a route to local
if err != nil {
	return err
}
defer c.Close()

plc := c.Device(ams.Addr{NetID: netID, Port: 851})
v, err := plc.ReadValue(ctx, "Main.counter")

types, err := plc.Types(ctx) // describes structures, arrays and enumerations
motor, err := plc.OpenTyped(ctx, types, "Main.motor")
if err != nil {
	return err
}
defer motor.Close(ctx)
value, err := motor.Read(ctx) // map[string]any
```

A method of a function block with the attribute `TcRpcEnable` can be called. This is experimental, and the error says what is known about the call: see [ERRORS.md](ERRORS.md#method-calls).

```go
result, err := plc.CallMethod(ctx, types, "Main.pump", "Start", map[string]any{"speed": 1200})
// result.Return, result.Outputs["accepted"]
```

[e2e/example_test.go](e2e/example_test.go) is a complete program with a server, a client and a notification.

## Related repositories

- [adsctl](https://github.com/otfabric/adsctl): the command-line tool on this library
- [ads-interop](https://github.com/otfabric/ads-interop): independent ADS implementations in containers, for interoperability tests

## Documentation

| Document | Content |
|---|---|
| [PROTOCOL.md](PROTOCOL.md) | ADS for newcomers |
| [API.md](API.md) | What the packages offer |
| [ERRORS.md](ERRORS.md) | Errors and how to test for them |
| [ARCHITECTURE.md](ARCHITECTURE.md) | Packages, goroutines and locks |
| [OBSERVABILITY.md](OBSERVABILITY.md) | Counters, log records and events |
| [INTEROPERABILITY.md](INTEROPERABILITY.md) | What was tested against which implementation |
| [docs/FEATURE-STATUS.md](docs/FEATURE-STATUS.md) | Every feature and its evidence |
| [LIMITATIONS.md](LIMITATIONS.md) | What is missing or unverified |
| [docs/ROADMAP.md](docs/ROADMAP.md) | Planned releases |
| [docs/GAP-ANALYSIS.md](docs/GAP-ANALYSIS.md) | What is missing or unproven before v1.0.0, a proposal for review |
| [docs/STANDARDS.md](docs/STANDARDS.md) | Sources of the wire format |
| [docs/adr/](docs/adr/README.md) | Architecture decisions |
| [TESTING.md](TESTING.md) | How to test |
| [CONTRIBUTING.md](CONTRIBUTING.md) | How to contribute |
| [SECURITY.md](SECURITY.md) | Reporting a vulnerability |
| [RELEASE.md](RELEASE.md) | Release notes |

## License

[MIT](LICENSE). This project is not affiliated with or endorsed by Beckhoff. Beckhoff and TwinCAT are trademarks of Beckhoff Automation.
