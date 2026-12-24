# API

The reference with every signature is on [pkg.go.dev](https://pkg.go.dev/github.com/otfabric/go-ads). Nothing is released, so everything here may change.

## Package `ams`

Addresses and the header of AMS, the routing layer that carries ADS commands. It does no I/O.

| Identifier | Purpose |
|---|---|
| `NetID`, `ParseNetID`, `NetID.String` | The six-byte address of an AMS router, such as `192.0.2.1.1.1` |
| `Addr`, `ParseAddr`, `Addr.String` | A NetID and an AMS port, such as `192.0.2.1.1.1:851` |
| `Header`, `Header.Append`, `ParseHeader`, `HeaderLen` | The 32-byte AMS header |
| `ErrInvalidAddress`, `ErrShortHeader` | See [ERRORS.md](ERRORS.md) |

Parsing accepts the canonical text only: no leading zeros, signs or spaces. `ParseHeader` does not check `Header.Length`; check it against a limit before you allocate.
