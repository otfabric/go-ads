# ADR 0002: One connection for each router, and no implicit retry

- Status: Accepted (maintainer, 2026-12-24), with the clarifications of the review
- Date: 2026-12-24

## Context

**Connections.** An AMS router keeps one TCP connection for each remote IP address. The documentation of ads-rs says so for TwinCAT. We saw it with Beckhoff's own .NET router (8.0.123): when ads-interop opened a second connection from the same address, requests on the first one timed out from time to time. It has not been tested here with a TwinCAT runtime.

A connection belongs to a router, not to a PLC. Behind one router are several AMS ports, for example 851 for the first PLC and 10000 for the system service, and possibly several AMS NetIDs. A connection for each would break the others.

**Retries.** When a connection breaks after a write was sent, the client cannot know whether the device did it. Sending it again may repeat a method call, append to a file twice, or restart a runtime.

## Decision

1. A client value is one connection to one router. All AMS targets behind that router are used over it, by concurrent requests. An answer is matched by invoke ID, command, source and target.
2. The documentation says to share one client between goroutines, and that a second client or process on the same machine can break the first one. The library does not enforce it: it cannot see other processes.
3. The client never opens a second connection by itself, not even to find out why a request failed, while the first is open.
4. The library repeats no request. `errors.Is` and `errors.As` tell these outcomes apart:

   | Outcome | Meaning |
   |---|---|
   | Success | A valid answer arrived |
   | ADS error | The target answered with an error code |
   | Not sent | No byte of the request reached the transport |
   | Outcome unknown | Some of it was sent, and no valid answer arrived: the device may have done it |

   A timeout or a cancelled context after sending is "outcome unknown", never proof that nothing happened.
5. Reconnecting is off by default, and it is not retrying. When an application turns it on, only the connection comes back, with a growing, randomised delay. Requests already sent end with "outcome unknown", the others with "not sent".
6. Each connection has a generation number. Symbol handles, notification handles and cached symbol tables belong to one generation. Using one of an older generation is an error that says so, and nothing is sent. The application is told about the change, and sets them up again.
7. An answer that arrives late is counted and dropped. An invoke ID is not used again in the same generation while its request waits, nor after a timeout until the other IDs have been used.
8. A notification is matched by source and target address, handle and generation, not by the handle alone. One that matches no subscription is counted and dropped. The .NET server keeps subscriptions of a closed connection and sends them to the next one from the same AMS address.

## Consequences

- An application that needs a local router and a library client on one machine must go through that router.
- Applications write their own retry for reads. They know which ones are safe.

## Alternatives

- **A connection pool.** Usual for request and response protocols, but it breaks here.
- **Retry of reads only.** Safe for most symbols, but a read by index group may have side effects in a device, and the caller's deadline would hide it.
- **Restoring notifications after a reconnect.** Convenient, but a gap in the samples would go unnoticed. Possible later as an option that reports the gap.
