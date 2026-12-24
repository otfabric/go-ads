# ADR 0002: One connection for each device, and no implicit retry

- Status: Proposed
- Date: 2026-12-24

## Context

**Connections.** An AMS router keeps one TCP connection for each remote IP address. The documentation of ads-rs says so for TwinCAT. We saw it with Beckhoff's own .NET router (8.0.123): when ads-interop opened a second connection from the same address, requests on the first one timed out from time to time. It has not been tested here with a TwinCAT runtime.

One device has several AMS ports, for example 851 for the first PLC and 10000 for the system service. A connection for each port would break the others.

**Retries.** When a connection breaks after a write was sent, the client cannot know whether the device did it. Sending it again may repeat a method call, append to a file twice, or restart a runtime.

## Decision

1. A client value is one connection to one router. All AMS target ports are used over it, and answers are matched by invoke ID, source and target.
2. The documentation says to share one client between goroutines, and that a second client or process on the same machine can break the first one. The library does not enforce it: it cannot see other processes.
3. The client never opens a second connection by itself, not even to find out why a request failed, while the first is open.
4. The library repeats no request. A request whose outcome is unknown returns an error that says so, which `errors.Is` can find.
5. Reconnecting is off by default. When an application turns it on, only the connection comes back, with a growing, randomised delay. Handles and notifications belong to the old connection: the application is told, and sets them up again.
6. A sample for a notification handle the client does not know is counted and dropped. The .NET server keeps subscriptions of a closed connection and sends them to the next one from the same AMS address.

## Consequences

- An application that needs a local router and a library client on one machine must go through that router.
- Applications write their own retry for reads. They know which ones are safe.

## Alternatives

- **A connection pool.** Usual for request and response protocols, but it breaks here.
- **Retry of reads only.** Safe for most symbols, but a read by index group may have side effects in a device, and the caller's deadline would hide it.
- **Restoring notifications after a reconnect.** Convenient, but a gap in the samples would go unnoticed. Possible later as an option that reports the gap.
