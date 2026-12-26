# Observability

Nothing is logged or reported unless the application asks for it.

## Counters

`Stats` of a client, a server and a router returns a snapshot with JSON names. It has no labels; the application adds its own.

| Client | Meaning |
|---|---|
| `requests`, `answers`, `notifications` | Traffic |
| `samplesLost` | Samples dropped by full notification queues or the memory limit |
| `malformed` | Frames that were dropped or ended the connection |
| `unmatched` | Late answers, and samples nobody waits for |
| `compatibility` | Frames accepted because of `WithCompatibility` |
| `logDropped` | Log records lost because the logger was slow |
| `pending`, `subscriptions`, `handles`, `memory` | Now |

`client.Session.Stats` has `connections` (made, the first included), `failedAttempts` and `subscriptions`. The counters of a `Client` begin again with each connection.

| Server | Meaning |
|---|---|
| `accepted`, `refused` | Connections |
| `requests`, `notifications` | Traffic |
| `malformed` | Frames that were refused, dropped or ended a connection |
| `delayed` | Samples put off because the client was slow or the memory limit was reached |
| `compatibility` | Requests accepted because of `WithCompatibility` |
| `handlersBusy` | Requests refused because every handler slot was taken |
| `handlersLate` | Handlers that returned after their request had ended |
| `eventsDropped` | Events lost because their function was slow or panicked, or that came after the last goroutine of the server had ended |
| `connections`, `handlers`, `memory` | Now |

## Log records of the client

`client.WithLogger` takes a `*slog.Logger`. Every record has the attributes `router` and `local`.

| Level | Message | Other attributes |
|---|---|---|
| Info | `ads client: connected` | |
| Info | `ads client: disconnected` | `reason` |
| Warn | `ads client: dropped: <kind>` | `reason`, `suppressed`: how many of this kind were not logged. At most one of a kind each second |
| Warn | `ads client: not released on the device` | `reason`: a handle or subscription that may still exist on the device |

## Events of the server

`server.WithEvents` takes a function that gets the security-relevant facts, in order: `ConnectionAccepted`, `ConnectionRefused`, `ConnectionClosed`, `ChangeDone` and `ChangeRefused`. A `server.Router` has the counters and events for all its devices. An event names the connection, the addresses of the client and the device, the command, the index group and offset, and the return code. It never has the data. A method call is a change, also one without inputs; it has the index group 0xF005 and the handle as offset. When its handler returned something that does not fit, the event has a reason. A sum command gives one event for each item that changes something, or one with the index group of the command when it is refused or fails as a whole. A change that a handler finishes after `Close` is reported too: wait for `Done` of the server or router to have every event.

The logger and the event function run on goroutines of their own behind a bounded queue. A slow one loses records and delays nothing else.
