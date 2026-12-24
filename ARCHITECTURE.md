# Architecture

```text
go-ads/
├── ams/                  AMS addresses and header
├── adscodec/             data of the ADS commands, symbols, notifications, values
├── client/               one connection to a router; devices, handles, subscriptions
├── server/               one device: symbols, handlers, notifications
├── internal/
│   ├── transport/        frames on a connection: limits and time limits
│   ├── events/           bounded queue to application code that observes; log rate limit
│   ├── pipe/             a network in memory, for tests
│   └── leakcheck/        finds goroutines a test left behind
├── e2e/                  client against server on loopback TCP
└── interop/              against other implementations (build tag)
```

`client` and `server` do not import each other. The decisions behind this are in [docs/adr/](docs/adr/README.md).

## Client

One goroutine reads frames and one writes them. A request registers its invoke ID, queues its frame and waits for the answer, its context or the end of the connection. Whether the writer had taken the frame decides between `ErrNotSent` and `ErrOutcomeUnknown`.

Every subscription has a goroutine that calls its handler, and a queue bounded in samples and bytes. The reader never waits for a handler or the logger.

## Server

Every connection has a goroutine that reads requests, one that writes answers, and one that sends notifications. Requests for symbols are answered by the reader. A request for application code runs on a goroutine of its own, with a time limit; the number of those is bounded for the whole server, and a handler that ignores its time limit keeps its place until it returns.

All writes of clients to symbols go through one function, which checks every symbol that the range touches before it changes a byte.

## Memory

Lengths are checked against the limits before anything is allocated. Requests, answers, queued samples and subscriptions are counted against one limit for each client or server.
