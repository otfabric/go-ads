# Security policy

## Reporting a vulnerability

Do not open a public issue. Report it in a [private advisory](https://github.com/otfabric/go-ads/security/advisories/new) or to **security@otfabric.io**, with a description, the steps to reproduce it and the affected version.

## Supported versions

| Version | Supported |
|---|---|
| Latest release | Yes |
| Older releases | No |

## Threat model

Plain ADS has no encryption and no authentication of a peer. Anyone who can reach the port of a device can use it, within what the device's routes allow. Keep it on a protected network.

What the server does about it:

- It lets nobody in until the application names a client with `WithRoute`: an AMS NetID and the IP address it connects from. Both can be forged by someone on the network path. `InsecureAllowAnyClient` turns the check off.
- It listens on loopback unless it gets another address.
- A symbol is read-only unless it was added as `Writable`, by whichever command a client tries to write it, sum commands included. Index groups and WriteControl need a handler.
- `WithEvents` reports connections and changes, without their data.

Discovery and routes over UDP (package `discovery`):

- A request for a route carries the user name and password of the device in clear. `AddRoute` sends nothing without `InsecureSendPasswordInClear`, whatever the password is. It never sends to a broadcast, multicast or network address, and sends one datagram only.
- `Route` and `RouteRequest` do not show the password when they are formatted, logged or encoded as JSON.
- An answer proves nothing about its sender. A random invoke ID only keeps out those who have not seen the request.
- `Responder` listens on loopback unless it gets another address, and refuses every route without a handler. Its answers can be larger than a request, so do not offer it to an untrusted network.

Bytes from the network are untrusted input. Lengths are checked against limits before memory is allocated, wrong framing ends the connection, and every decoder, the request path of the server and the responder have a fuzz target. The limits of connections, handlers and memory are for the whole client or server; a client with a route can still use them up.
