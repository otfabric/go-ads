# Security policy

## Reporting a vulnerability

Do not open a public issue. Report it in a [private advisory](https://github.com/otfabric/go-ads/security/advisories/new) or to **security@otfabric.io**, with a description, the steps to reproduce it and the affected version.

## Supported versions

| Version | Supported |
|---|---|
| Latest release (none yet) | Yes |
| `main` before the first release | Fixes land here |

## Threat model

Plain ADS has no encryption and no authentication of a peer. Anyone who can reach the port of a device can use it, within what the device's routes allow. Keep it on a protected network.

What the server does about it:

- It lets nobody in until the application names a client with `WithRoute`: an AMS NetID and the IP address it connects from. Both can be forged by someone on the network path. `InsecureAllowAnyClient` turns the check off.
- It listens on loopback unless it gets another address.
- A symbol is read-only unless it was added as `Writable`, by whichever command a client tries to write it. Index groups and WriteControl need a handler.
- `WithEvents` reports connections and changes, without their data.

Bytes from the network are untrusted input. Lengths are checked against limits before memory is allocated, wrong framing ends the connection, and every decoder and the request path of the server have a fuzz target. The limits of connections, handlers and memory are for the whole client or server; a client with a route can still use them up.
