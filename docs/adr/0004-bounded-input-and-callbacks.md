# ADR 0004: Limits on input, and callbacks outside protocol workers

- Status: Proposed
- Date: 2026-12-24

## Context

A peer controls several lengths: the AMS/TCP length, the AMS data length, the number and size of symbols and types, the items of a sum command, and the stamps and samples of a notification. Types can refer to each other, and so to themselves. All are 32-bit fields or smaller, so a frame can announce up to 4 GiB.

Peers also get lengths wrong. In a notification of the .NET server (8.0.123), the stream length is 4 less than the bytes that follow. AdsLib and ads-client accept it. ads-rs 0.4.4 drops the notification without an error, so its user sees nothing.

Notifications run application code. otfabric/engineering ADR-0020 asks that this code runs without internal locks, cannot stop the protocol, and has bounded queues.

## Decision

1. Every limit has a default and an option: frame size, size of a symbol and of a type upload, number of symbols and types, depth of nested types, items of a sum command, and requests and notifications waiting.
2. A decoder checks a length against the bytes it has and the limit before it allocates. It has a fuzz target and a test with a hostile length.
3. A recursive type is an error, found while the table is read.
4. An answer longer than the request asked for is an error.
5. A field that contradicts the frame is an error, unless a named implementation is known to send it and the meaning is clear. Such an exception is written in STANDARDS.md as observed, with its source and a test. The stream length above is the first: the client accepts exactly that difference of 4, reads by the frame, and never reads past it.
6. A frame that is dropped is counted and reported to the logger and the metrics hook. Nothing is dropped in silence.
7. Each notification subscription has its own bounded queue and one goroutine that calls the application, in order and without locks. When the queue is full, the oldest sample is dropped, and the next one that is delivered carries the number lost.
8. The reader of the connection never waits for application code. Close stops delivery, waits for a running callback up to the caller's context, and says so if it did not end.
9. The same holds for the handlers of a server: a bounded number run at once, and further requests get the ADS error for a busy device.

## Consequences

- A slow application loses old samples and knows it. One that needs every sample raises the queue length or copies faster.
- One goroutine for each subscription is a cost; the limit on subscriptions bounds it.

## Alternatives

- **Blocking the reader when a queue is full.** No sample is lost in the client, but answers to other requests wait too, and the device drops the samples instead.
- **Dropping the newest sample.** The application would keep an old value while the current one is known.
- **Strict decoding only.** Correct by the published layout, but notifications from Beckhoff's own .NET server would not work.
