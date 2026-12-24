# ADR 0004: Limits on input, and callbacks outside protocol workers

- Status: Accepted (maintainer, 2026-12-24)
- Date: 2026-12-24, amended the same day after review

## Context

A peer controls several lengths: the AMS/TCP length, the AMS data length, the number and size of symbols and types, the items of a sum command, and the stamps and samples of a notification. Types can refer to each other, and so to themselves. All are 32-bit fields or smaller, so a frame can announce up to 4 GiB.

Peers also get lengths wrong. In a notification of the .NET server (8.0.123), the stream length is 4 less than the bytes that follow. AdsLib and ads-client accept it. ads-rs 0.4.4 drops the notification without an error, so its user sees nothing. ads-rs is written for TwinCAT, so real controllers probably send the right length; that has not been tested here.

Notifications run application code. otfabric/engineering ADR-0020 asks that this code runs without internal locks, cannot stop the protocol, and has bounded queues.

## Decision

**Limits**

1. Every limit has a default and an option:
   - for one input: frame size, size of a symbol and of a type upload, number of symbols and types, depth of nested types, items of a sum command
   - for one connection: requests waiting, symbol handles, subscriptions
   - for one queue: samples and bytes
   - for a client or a server as a whole: the bytes held in all its queues, uploads and waiting requests. A queue that needs more follows its overflow policy; anything else gets an error.
2. A decoder checks a length against the bytes it has and the limit before it allocates. It has a fuzz target and a test with a hostile length.
3. A type that contains itself by value is an error, found while the table is read. A type that refers to itself through a pointer or a reference is valid; its size is that of the pointer.
4. An answer longer than the request asked for is an error.
5. A frame that is dropped is counted and reported to the metrics hook and the logger. The log is rate limited, the counters are not.

**Known deviations**

6. Decoding is strict by default. What an error does depends on whether the next frame can still be found:
   - The AMS frame is complete and its payload is wrong: the frame is dropped, and the connection stays. A request that waited for it gets the error.
   - The framing itself is wrong: a bad AMS/TCP header, a length over the limit, or an AMS length that contradicts the AMS/TCP length. The connection is closed, because nothing after that point can be trusted.
7. A deviation of a known implementation is accepted only when the application turns it on by name, for example `WithCompatibility(DotNetNotificationLength)`. Each one is listed in STANDARDS.md with its source and has tests. For the stream length above:
   - only a difference of exactly 4 is accepted
   - the AMS frame, every stamp and every sample are checked, and together they use up the payload exactly
   - each use is counted
   - the error of the strict decoder names the option, so that a user of that server finds it
8. The server of this library never sends such a frame.

**Notifications and callbacks**

9. Each subscription has its own bounded queue and one goroutine that calls the application, in order and without locks.
10. Each subscription has an overflow policy. `DropOldest` is the default and suits current values. `FailOnOverflow` ends the subscription with an error and suits events and sequences.
11. Losses can be seen without another sample arriving: a subscription has a counter to read, and a channel that closes when it ends, with the reason. The next sample delivered also carries the number lost before it.
12. The reader of the connection never waits for application code.
13. Starting a shutdown and waiting for it are separate, because Go cannot tell whether a caller is inside a callback. `Close` and `Unsubscribe` stop delivery and never wait for application code, so a callback may call them. `Done` returns a channel that closes when the last callback has returned, and `Wait(ctx)` waits for that. A callback must not call `Wait`; the documentation says so.
14. The same holds for the handlers of a server: a bounded number run at once, and further requests get the ADS error for a busy device.

## Consequences

- A slow application loses old samples and knows it. One that needs every sample selects `FailOnOverflow` and a longer queue.
- A client of the .NET server gets no notifications until it turns the option on. ads-interop runs with it on for that server, and once with it off to check the error.
- One goroutine for each subscription is a cost; the limit on subscriptions bounds it.

## Alternatives

- **Blocking the reader when a queue is full.** No sample is lost in the client, but answers to other requests wait too, and the device drops the samples instead.
- **Dropping the newest sample.** The application would keep an old value while the current one is known.
- **Accepting the wrong length always.** The first draft did. It would weaken decoding for every device because of one server.
- **Strict decoding without an option.** Notifications from Beckhoff's own .NET server would not work.
