# ADR 0001: Packages, one transport interface, no dependencies in the core module

- Status: Accepted (maintainer, 2026-12-24)
- Date: 2026-12-24

## Context

ADS commands travel in AMS frames. The frames are the same over TCP, TLS and MQTT; only what carries them differs. TCP and TLS are in the standard library, MQTT is not. AGENTS.md rule 4 allows no third-party dependency in this module.

Applications differ too: a gateway needs only a client, a simulator only a server, and a trace tool only the codec.

## Decision

| Package | Content | I/O |
|---|---|---|
| `ams` | Addresses, AMS header (exists) | no |
| `adscodec` | ADS commands, return codes, symbol and type tables, values | no |
| `client` | Requests, notifications, symbols | through a transport |
| `server` | An ADS device: symbols, notifications, handlers for index groups | through a transport |
| `router` | Routes between AMS NetIDs | through a transport |
| `discovery` | UDP search and route requests | UDP |

- `client`, `server` and `router` use one interface that sends and receives whole AMS frames (header and data) and can be closed. The AMS/TCP implementation, which adds the 6-byte AMS/TCP header, is in this module.
- A transport that needs a dependency is a nested module with its own version, as `tlsccm` in go-ieee20305 is. ADS over MQTT will be the first.
- Decoding of traces needs no socket: `ams` and `adscodec` never import `net`.

## Consequences

- An application that does not use MQTT downloads no MQTT library.
- The client is tested over an in-memory transport, without ports.
- A change to the transport interface needs a release of this module before one of the nested module. The interface therefore stays unexported until the MQTT module needs it.
- The interface deals in frames, not in TCP. Before it is exported, its documentation defines cancellation, who owns a frame's buffer, concurrent use and shutdown. MQTT may add needs for routing, peer identity and reconnecting that TCP does not show.

## Alternatives

- **One package.** Simpler to import, but a codec user would get the client and its lifecycle.
- **MQTT in this module.** Breaks rule 4 for every user.
- **A repository for each transport.** More releases to coordinate, for a small adapter.
