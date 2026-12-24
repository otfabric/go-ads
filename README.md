# go-ads

[![Go Reference](https://pkg.go.dev/badge/github.com/otfabric/go-ads.svg)](https://pkg.go.dev/github.com/otfabric/go-ads)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

A Go implementation of ADS (Automation Device Specification) and AMS, the protocol of Beckhoff TwinCAT devices. No cgo, no dependencies outside the standard library.

**Status: at the start, not released.** Only the address types and the AMS header codec exist (package `ams`). There is no client and no server yet: this module cannot talk to a device. [docs/ROADMAP.md](docs/ROADMAP.md) has the order of work.

## Example

```go
addr, err := ams.ParseAddr("192.0.2.1.1.1:851")
if err != nil {
	return err
}
fmt.Println(addr.NetID, addr.Port) // 192.0.2.1.1.1 851
```

## Related repositories

- [adsctl](https://github.com/otfabric/adsctl): the command-line tool on this library
- [ads-interop](https://github.com/otfabric/ads-interop): independent ADS implementations in containers, for interoperability tests

## Documentation

| Document | Content |
|---|---|
| [API.md](API.md) | What the packages offer |
| [ERRORS.md](ERRORS.md) | Errors and how to test for them |
| [LIMITATIONS.md](LIMITATIONS.md) | What is missing or unverified |
| [docs/ROADMAP.md](docs/ROADMAP.md) | Planned releases |
| [docs/STANDARDS.md](docs/STANDARDS.md) | Sources of the wire format |
| [docs/adr/](docs/adr/README.md) | Architecture decisions, all proposed so far |
| [TESTING.md](TESTING.md) | How to test |
| [CONTRIBUTING.md](CONTRIBUTING.md) | How to contribute |
| [SECURITY.md](SECURITY.md) | Reporting a vulnerability |
| [RELEASE.md](RELEASE.md) | Release notes |

## License

[MIT](LICENSE). This project is not affiliated with or endorsed by Beckhoff. Beckhoff and TwinCAT are trademarks of Beckhoff Automation.
