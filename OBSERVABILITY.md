# Observability

Nothing is logged or reported unless the application asks for it.

## Counters

`Stats` of a client, a server and a router returns a snapshot with JSON names. It has no labels; the application adds its own. An application that wants metrics reads `Stats` at its own rate: [below](#in-a-metrics-system) is how these counters get into Prometheus, OpenTelemetry or another system.

| Client | Meaning |
|---|---|
| `requests`, `answers`, `notifications` | Traffic. A request counts when it is given to the connection, so it is counted when its call returns |
| `deviceErrors` | Requests that were answered with an ADS error code. Which code is in the error of the call, and for a whole recording in `capture`: a counter for each code would have as many names as devices have codes |
| `timeouts` | Requests that ended by the request timeout or the deadline of their context, sent or not |
| `cancelled` | Requests that ended because their context was cancelled, sent or not |
| `connectionLost` | Requests that ended with the connection, by its loss or by `Close`, and those that found none |
| `notSent` | Requests that were refused in the client for another reason: a limit, or what the request asks for |
| `invalid` | Requests whose answer could not be used (`ErrInvalidAnswer`): one that does not fit its request, and one that arrived whole and is not what the call asked for. The second kind was answered, so its time is in `answerTime`, and it counts in `malformed` too |
| `answerTime` | A histogram of how long the answers took, those with an error code included: `count`, `sum` in nanoseconds, and `buckets` for up to 1, 2, 5, 10, 20, 50, 100, 200 and 500 ms, 1, 2 and 5 s (`client.LatencyBounds`), and for longer. It is measured from the call to its return, so it has the queue of the client and the network in it. For each kind of request, `capture` has the times of a recording |
| `samplesLost` | Samples dropped by full notification queues or the memory limit |
| `malformed` | Frames that were dropped or ended the connection |
| `unmatched` | Late answers, and samples nobody waits for |
| `pruned`, `pruneFailed` | Notifications of earlier connections that were deleted at the device, or could not be (`WithPruning`) |
| `compatibility` | Frames accepted because of `WithCompatibility` |
| `logDropped` | Log records lost because the logger was slow |
| `pending`, `subscriptions`, `handles`, `memory` | Now |

The counters of outcomes count requests, and not calls. Every request that a call asks the client for counts in exactly one of `deviceErrors`, `timeouts`, `cancelled`, `connectionLost`, `notSent` and `invalid`, or in none when it was answered without an error and the call took the answer. `invalid` is for an answer that arrived and that the call does not take: one that cannot be decoded, and one with more than a limit of the client allows, such as more symbols than `Limits.Symbols`. A call that makes several requests counts each of them, so a call can count more than once: `OpenHandle` with an entry that cannot be decoded counts that answer, and releases the handle with another request, which counts too when it fails. A call that refuses its arguments before it asks for a request (`ErrNotSent` for a name without letters, or a group that `AreaSize` does not know) counts nothing, and a message for the log of a device (`Log.Write`) has no answer and counts as sent only. `TestEveryCallCountsItsRequests` checks this against each kind of answer for the calls of a `Client`, a `Device`, a `Handle` and the services of the system that take a context, and `TestCallsOnWhatADeviceGaveCountTheirRequests` for the calls that need what only an answer of a device gives: those of `Types`, a `MethodHandle`, a `Variable` and a `Subscription`, and `Device.OpenMethod`, `Device.CallMethod` and `Device.SumUnsubscribe`, against a device with a type table, a method, a variable and a subscription that answers, answers with an error or does not answer, and with a context that was cancelled and a connection that ended. Both find the calls in the types, and a check of the source fails for a type with such a call that neither has. That is every call that asks for a request. Those that ask for none are not made: `Client.Shutdown`, `Client.Wait` and `Subscription.Wait`. A `Session` and a `SessionSubscription` make their requests with these calls of the client that the session has then, and count in it. An unsubscribe after the connection has ended asks for nothing and counts nothing: the subscription ended with the connection. Counting is an atomic addition on the goroutine of the call; nothing of the application runs for it. With no logger and no recorder a request allocates what it did before these counters: `TestRequestAllocations` pins the number, with the Go version it was measured on, and the test of the same name in package server does so for a server without events, logger and authorizer.

`adsmqtt` and `adsserial` have no requests of their own: they carry the frames of a `client.Client`, whose `Stats` has these counters for them too. Their own `Stats` count frames and what the line or the broker did.

`client.Session.Stats` has `connections` (made, the first included), `failedAttempts`, `subscriptions`, and `total`: the counters above of every connection, however short. Each connection counts into it in the same step as into its own counters, also after it has ended, so a request that ends after its connection is in the total, and nothing is in it twice (`TestSessionTotalIsThatOfItsConnections`). The last four and `pending` are what is in use now. The counters of a `Client` begin again with each connection.

`client.SessionSubscription.Stats` has, over all connections, `subscribed` (times it was made at the device), `samples` and `gaps` (given to the handler), `unknown` and `unanswered` (see `SessionSubscription.State` below), and `lost` (samples that were dropped by the queue or the memory limit). `SessionSubscription.State` says where a subscription is now. A subscription that waits for an answer that does not come is `SubscriptionUnanswered` after the request timeout: nothing else reports it, as the handler got its `Gap` when the interruption began. How many samples are missing in a gap is not known, and `lost` does not have them. `samplesLost` in `total` can be higher than the sum of all `lost`: it also has subscriptions that ended.

| Server | Meaning |
|---|---|
| `accepted`, `refused` | Connections |
| `requests`, `notifications` | Traffic |
| `malformed` | Frames that were refused, dropped or ended a connection |
| `delayed` | Samples put off because the client was slow or the memory limit was reached |
| `unrouted` | Frames of local programs, and of devices that requests are forwarded to, that were dropped: with another source than theirs, or for somebody who is gone or does not read |
| `compatibility` | Requests accepted because of `WithCompatibility` |
| `handlersBusy` | Requests refused because every handler slot was taken |
| `handlersLate` | Handlers that returned after their request had ended |
| `unauthorized` | Requests refused at `WithAuthorizer`, by its answer or because it failed |
| `authorizerFailed` | Those of them where it panicked, was late, had no free place or lost its connection |
| `authorizerBusy` | Requests refused because they got no place for their decision: the connection had its share with decisions that did not return, or none came free in time. They are in `authorizerFailed` too |
| `authorizerWaited` | Times that a request waited for a place: of its address, or of the server |
| `panics` | Functions of the application that panicked or ended their goroutine, each once: a handler (also of a method, of a service and of an item of a sum), the authorizer, `secure.Server.Login`, the function of `WithEvents`. Also a fault on a goroutine of a connection, or a connection or a listener whose methods do that: it ends that connection |
| `faults` | Panics of the server itself while it held the lock of what all connections share. After the first one the server closes, as with `Close`: 0 or 1 |
| `limitsReached` | Refusals because of a limit of connections, handshakes, memory, clients, handles, subscriptions, handlers or learned routes |
| `firstFrameLate` | Connections closed by `WithFirstFrameTimeout` |
| `routesForgotten` | Routes from logins that made room for a newer one. Each has a `RouteForgotten` event |
| `refusedUnlisted` | Refused connections without an event of their own, because more than 32 were refused in that second and it was not the first of its source. The next event that the queue takes has their number |
| `eventsDropped` | Events of changes (`ChangeDone`, `ChangeRefused`, `ChangeUnknown`) lost because the function of `WithEvents` was slow, or that came after the last goroutine of the server had ended |
| `refusedEventsDropped` | The same for `ConnectionRefused` |
| `requestEventsDropped` | The same for the events of refused requests (`RequestRefused`, `ForwardRefused`, `ProgramRefused`) and for `LimitReached` |
| `securityEventsDropped` | The same for every other event: connections, routes, programs and devices |
| `requestsUnlisted` | Refused requests without an event of their own, because more than 32 of that connection were refused in that second. The next such event of the connection that the queue takes has their number, and its `ConnectionClosed` what is left |
| `sourceEventsUnlisted` | Events about connections, programs and routes without an event of their own, because their source had its share of the queue, or gave a place to a source with less. The next event of that source has their number, or a `LimitReached` with `CauseEventLimit` |
| `logDropped` | Log records lost because the logger was slow |
| `connections`, `handlers`, `authorizers`, `memory` | Now. `memory` is 0 when no request is under way, no answer waits and no subscription is held: who reserves memory for a frame gives it back by a deferred call, so that holds after a panic on a connection too |

No counter has a label, and no name in it comes from a peer: the set is fixed. A router counts for all its devices.

`discovery.Responder.Stats` has `requests`, `ignored` (datagrams that were no valid request), `answers`, `routeRequests`, `routesRefused`, `handlerBusy`, `handlerLate`, `panics` and `logDropped`.

## In a metrics system

`Stats` has a method `Metrics`, for a client, a session, a subscription of a session, a server, a router and a responder. It returns the counters above as a list of `metrics.Metric`: name, help, unit, kind, and a value or a distribution.

```go
for _, m := range sess.Stats().Metrics() {
	fmt.Println(m.Name, m.Kind, m.Value, m.Unit)
}
```

- **Names** are `ads.`, what was counted, and the name of the field in the tables above in snake case: `samplesLost` of a client is `ads.client.samples_lost`. The parts are `ads.client`, `ads.session`, `ads.subscription`, `ads.server` (a router too) and `ads.responder`. A session has its own and, as `ads.client.*`, the total of its connections.
- **Kinds**: a `Counter` only grows, a `Gauge` is what is so now, and `ads.client.answer_time` is a `Histogram` in seconds. Its buckets are not cumulative, and Prometheus wants them so: the example adds them up.
- **Labels** are for the program, which knows which PLC it means. With several clients it needs one, as their names are the same.
- **It is safe at any time and from several goroutines**, also after `Close`. It calls nothing, starts nothing, and keeps nothing. The caller owns the list.
- **Use a `Session` for something that runs long.** The counters of a `Client` begin again with each connection.

[examples/metrics](examples/metrics/README.md) has a program for Prometheus and one for OpenTelemetry, with about 40 lines to copy from each. go-ads itself has neither as a dependency, and has no exporter: [ADR 0022](docs/adr/0022-metrics.md) has the reasons.

**What to watch**: `ads.client.timeouts` and `ads.client.connection_lost` for the network and the device, `ads.client.samples_lost` for a program that is too slow, `ads.client.answer_time` for the load, and at a server `ads.server.limits_reached`, `ads.server.refused` and `ads.server.panics`.

## Traffic of the client

`client.WithRecorder` keeps the last frames in memory, for the moment when something goes wrong:

```go
r := capture.NewRecorder(0) // the last 4 MiB
s, err := client.DialSession(ctx, address, client.Reconnect{}, client.WithRecorder(r))
// later, after an error
for _, t := range r.Recording().Traffic() {
	fmt.Println(t.Device, t.Operation(), t.Requests, t.Errors, t.Times.Median, t.Times.Max)
}
_, err = r.WriteTo(file) // for Wireshark, with the values in it
```

It needs no rights. It is tested with TCP and with TLS. With MQTT and a serial line it was tried once by hand and has no test in the repository: see the [ADR](docs/adr/0020-live-tracing.md). The report has names, addresses, sizes, times and errors. **Only the file has the values that were read and written, also those that TLS protected.** Neither has a login. The file says that it is reconstructed: it is no recording of a network, and its times are those in the program, with the network, TLS and the transport in them. `Quality.Dropped` counts the frames that are gone, and `Quality.Complete` tells whether anything is missing. The [ADR](docs/adr/0020-live-tracing.md) says what the times mean.

## Log records of the client

`client.WithLogger` takes a `*slog.Logger`. Every record has the attributes `router` and `local`.

| Level | Message | Other attributes |
|---|---|---|
| Info | `ads client: connected` | |
| Info | `ads client: disconnected` | `reason` |
| Warn | `ads client: dropped` | `kind` (`malformed`, `unmatched`), `reason`, `suppressed`: how many of this kind were not logged. At most one of a kind each second |
| Warn | `ads client: not released on the device` | `reason`: a handle or subscription that may still exist on the device |

`reason` is the text of an error of this library. It can quote what the device sent where that is what was wrong: a name, or the beginning of a text that is not in its code page. It has no control character, no character that changes the direction of text and no byte that is no UTF-8: each is written as an escape such as `\u000a` or `\xff`, and the whole is 256 bytes at most.

## Log records of the server

`server.WithLogger` takes a `*slog.Logger`, for a server or a router. The default logs nothing. The messages and the names of the attributes are fixed, and part of the API:

| Level | Message | Attributes |
|---|---|---|
| Info | `ads server: listening` | `address` |
| Info | `ads server: connection accepted` | `conn`, `remote`, `identity` (`claimed`, `verified`, `transport`, `local`); with Secure ADS `netid` and `fingerprint` |
| Warn | `ads server: connection refused` | `cause`, `conn`, `remote`, `suppressed` |
| Info | `ads server: connection closed` | `conn`, `remote`, `cause` |
| Info | `ads server: route added` | `conn`, `remote`, `netid`, `fingerprint`: a login that `secure.Server.Login` accepted |
| Warn | `ads server: authorizer failed` | `cause`, `conn`, `remote`, `suppressed` |
| Warn | `ads server: limit reached` | `cause`, and `conn` and `remote` when it was that of a connection; `suppressed` |
| Warn | `ads server: accept failed` | `suppressed` |
| Error | `ads server: callback panicked` | `callback`: `handler`, `authorizer`, `login`, `events`, `connection`, `notifications`, `close` or `server` |
| Error | `ads server: fault in the state of the server: it closes` | |
| Info | `ads server: shutting down`, `ads server: closed` | |

`conn` is the number that events have as `ConnID`. `cause` is the text of a `server.Cause`. A Warn record comes at most once a second for each message and cause, and `suppressed` says how many were left out since the one before. A request that the authorizer refuses is an event and a counter, and no record: it can come as often as a client likes.

No record has a value, the name of a symbol or a file, a user, a password, a key, a certificate, a frame, the text of an error or the value of a panic. `fingerprint` is the SHA-256 of a certificate, which is not a secret.

`discovery.WithLogger` does the same for a `Responder`:

| Level | Message | Attributes |
|---|---|---|
| Info | `ads discovery: listening` | `address` |
| Info, Warn | `ads discovery: route request` | `remote`, `netid`, `result` (`added` at Info, `refused` at Warn), `suppressed` |
| Warn | `ads discovery: route handler failed` | `remote`, `netid`, `cause` (`late`, `busy`), `suppressed` |
| Error | `ads discovery: callback panicked` | `callback`: `route handler` |
| Info | `ads discovery: closed` | |

Each of the records with `suppressed` comes at most once a second. None has the name, the address, the user or the password of a route request.

## Events of the server

An event has `Cause`, a value that says why: `server.CauseNoRoute`, `CauseLogin`, `CauseCertificate`, `CauseHandshake`, `CauseConnectionLimit`, `CauseHandshakeLimit`, `CauseRouteLimit`, `CauseFirstFrame`, `CauseMalformed`, `CauseForeignSource`, `CauseTransport`, `CauseClosed`, `CauseAuthorizer`, `CauseAuthorizerFailed`, `CauseFault`, `CauseEventLimit` and the limits. `Reason` stays a text for people.

| Event | Says |
|---|---|
| `ConnectionAccepted` | `Identity`: how the peer is known. With Secure ADS `Secure` has what was verified: the NetID of its router (also in `Source`), the SHA-256 fingerprint of its certificate, the verified name when a CA was used, and the common name, serial number and end of validity of the certificate. The common name is what the certificate says, and proves nothing by itself |
| `ConnectionRefused` | `Cause`. After a handshake that got as far as a certificate, `Secure` has what the peer showed, which was not accepted: `Identity` stays empty |
| `ConnectionClosed` | `Cause`. With `CauseNoRoute` or `CauseForeignSource` also `Source`, the address that the client claimed and that nobody has verified: the one to add when it is right. Every `ConnectionAccepted` has one, also when the `Close` of the connection panics or ends its goroutine. `Suppressed` has the refused requests of the connection that no event told of |
| `RouteAdded` | `Secure`, as above. It is made in one step with the route: a login that the application accepted has both, also when its connection ended before the answer |
| `RouteForgotten` | The route of a login, with the NetID in `Source` and the address in `Remote`, made room for a newer one |
| `RequestRefused` | A request that `WithAuthorizer` refused: `Operation`, `Identity`, the addresses, the command, the index group and offset, the `Code` that the client got, and as `Cause` `CauseAuthorizer` or `CauseAuthorizerFailed` |
| `LimitReached` | `Cause` names the limit. At most one in a second for each limit, with `Suppressed`. With `CauseEventLimit` it says how many events of the source in `Remote` had no place in the queue: the IPv4 address, or the first address of the IPv6 network (/64), with port 0. It has no address for the events of connections without one, and for those of sources beyond the 1024 that the server knows at a time |

`adscodec.CommandName` gives the name of the `Command` of an event. Neither an event nor a log record has the certificate itself, a key, a user or a password.

The events have four classes, each with its own room in the queue and its own counter of losses: changes (512), refused connections (128), refused requests and limits (128: `RequestRefused`, `ForwardRefused`, `ProgramRefused`, `LimitReached`), and everything else (384: connections, routes, programs and devices). Refused connections are also limited to 32 events in a second, and beyond those the first of each source (an IPv4 address or an IPv6 network of 64 bits) passes until 32 sources had an event in that second: so one that is refused often does not hide that others are refused. `Suppressed` of the next one and the counter `refusedUnlisted` have the rest. Refused requests are limited to 32 events in a second for each connection; `Suppressed` of the next such event of that connection and the counter `requestsUnlisted` have the rest. `LimitReached` comes at most once a second for each limit. So somebody without a route cannot push out the events of admitted clients, and a client that was let in cannot push out the events of connections and routes, however many of its requests are refused: what it can lose is events of refused requests, its own and those of others, and `requestEventsDropped` counts them.

In the class of connections, routes, programs and devices the 384 places are shared by the sources. A source is an IPv4 address, or an IPv6 network of 64 bits: the addresses of one host there are one source. Connections without an address (programs on a Unix socket, a `PeerConn`) are one source together. The share of a source is 384 divided by the number of sources that have events waiting, at least 1 and at most 48. What that guarantees:

- A source that has its share gets no more places: its events over that are counted in `sourceEventsUnlisted`, and their number is in `Suppressed` of its next event, or of a `LimitReached` with `CauseEventLimit` and its address behind its last one, or behind the next event that is delivered when it has none waiting.
- A source below its share gets a place also when all 384 are taken: the newest waiting event of the source that has the most waiting is taken out for it and counted for that source, as above. A source with exactly one event more gives it only when it had events left out and the new one had none: so sources that flood make room for one that does not, and not for each other.
- So of the events of a source that makes few, as many as its share reach the function, whatever the others do, and the rest is told with its own address: all of 10 events beside 8 flooding sources, 7 of 10 beside 48, 1 of 10 beside 384 (`TestQuietSourceIsToldWhileOthersFlood`, with IPv4 addresses, IPv6 networks, and 384 addresses of one host, which are one source). An address that makes and ends connections as fast as it can, one that logs in again and again, or a program that takes a port and gives it back, cannot push out the events of other sources.
- Only when the 384 places are taken by sources that each have no more waiting than the new one, an event is counted without a place: for its source as above, and in `securityEventsDropped`.

The order of events of this class is the order of coming. An event that got the place of one that was taken out can reach the function before an event of another class that came between the two.

A number in `Suppressed` is told once and not lost: when the queue has no room for the event that carries it, the number stays with its source, connection or limit for the next event that the queue takes. `Reason` and the names in `Secure` have 256 bytes at most, with escapes for control characters, so the full queue of 1152 events holds 2.5 MiB at most (measured: 2.13 MB).

A function of `WithEvents` that panics loses that event and gets the next one; the counter `panics` has it.

A panic of the server itself on the goroutine of a connection ends that connection alone: its `ConnectionClosed` has `CauseFault`, unless the server closed at that moment, and `panics` counts it. That holds for every goroutine that works for a connection: the one that reads, the one that writes, those of its notifications, handlers and decisions, and its timers. On the goroutine of a handshake of Secure ADS it ends that connection, which has no events yet, and gives the place of the handshake back. On the goroutines that read from and write to a device on another machine it ends the connection to that device, with `DeviceLost`, and the clients stay. A goroutine that works for no connection closes the server as described below. Every goroutine and every timer of the server starts in one place that recovers, and a test reads the source for that: no panic of the server ends the process. Every lock of the server is released by a deferred call, so no panic leaves one held; the same holds for `discovery` and for the handshake of Secure ADS, which call functions of the application too. The memory that a request, a subscription, a sample or a frame had reserved is given back by a deferred call of who reserved it, unless it was handed to who keeps it (a test reads the source for that too), and a connection has its `ConnectionClosed` also when the server failed while it ended what the connection had. When the panic came while the server held the lock of what all connections share (the connections, the clients, the programs and the forwardings), nothing can say what that state is worth: the server stops accepting and ends every connection, as `Close` does, `Done` is closed, `faults` is 1, and the log has `fault in the state of the server: it closes`. Start a new server then.

With Secure ADS, a failed handshake is a `ConnectionRefused` event with the reason, and counts in `Refused`. A refusal that the handshake answers is counted, and its event made, before the answer is written: who sees it finds it in `Stats`. The reason can hold the NetID and the names that an unknown client sent.

`server.WithEvents` takes a function that gets the security-relevant facts, in order: `ConnectionAccepted`, `ConnectionRefused`, `ConnectionClosed`, `ChangeDone` and `ChangeRefused`, and for local programs `ProgramRegistered`, `ProgramRefused` and `ClientEnded`. For devices on other machines there are `DeviceConnected`, `DeviceLost`, `ForwardRefused` with the reason, and `ChangeUnknown`: a request that may have changed the device, and was not answered. `RouteAdded` is a peer that `secure.Server.Login` let in, and `RouteForgotten` a route of that kind that made room for a newer one. No event, error, log record or counter has a user name or a password. A `server.Router` has the counters and events for all its devices. An event names the connection, the addresses of the client and the device, the command, the index group and offset, and the return code. It never has the data. A method call is a change, also one without inputs; it has the index group 0xF005 and the handle as offset. When its handler returned something that does not fit, the event has a reason. A sum command gives one event for each item that changes something, or one with the index group of the command when it is refused or fails as a whole. A change that a handler finishes after `Close` is reported too: wait for `Done` of the server or router to have every event.

`Clients` of a server or router lists who holds handles, subscriptions and files, and when each last sent a request.

The logger and the event function run on goroutines of their own behind a bounded queue. A slow one loses records and delays nothing else.

## The transports in modules of their own

`adsmqtt.Config` and `adsserial.Config` have `Logger` and `Counters`. Both are silent without them. A `Counters` can be shared by several configurations, its `Stats` has no label, and counting never waits.

| `adsmqtt.Stats` | Meaning |
|---|---|
| `connections` | Connections to the broker that were set up; for a session or `Serve`, those after the first are made again |
| `lost` | Of them, ended by the broker or the network and not by a `Close` |
| `sent`, `received` | Frames given to the broker, and frames given to the client or the server |
| `dropped` | Messages that were not given on: retained, no frame, for another NetID, over a limit, or a document that cannot be read |
| `queueFull` | Of them, because of the limits `Queue` or `Peers` |
| `peersGone` | Stations that left or started again while they were in use |
| `limited` | Times that the broker allowed less than wanted |
| `eventsDropped` | Events, with their log records, that had no room because the function of `Events` or the logger was slow |
| `panics` | Of the function of `Events` |

| Level | Message of `adsmqtt` | Attributes |
|---|---|---|
| Info | `ads over mqtt: connected` | `network`, `local` |
| Info, Warn | `ads over mqtt: disconnected` | `cause` (`closed` at Info, `lost` at Warn), `network`, `local` |
| Warn | `ads over mqtt: message dropped` | `cause` (`retained`, `no frame`, `another target`, `frame limit`, `queue limit`, `peer limit`, `document`), `netid` as the frame claims it, `suppressed`, `network`, `local` |
| Info | `ads over mqtt: peer gone` | `netid`, `suppressed`, `network`, `local` |
| Warn | `ads over mqtt: limited by the broker` | `network`, `local` |
| Error | `ads over mqtt: callback panicked` | `callback`: `events` |

The records of dropped messages and of peers come at most once a second for each cause. None has the login at the broker, a topic, the name of a station or the reason of an event, which can have text of a peer. The function of `Events` and the logger are called on one goroutine for each connection to the broker, apart from the one that receives: 64 events wait for them, the end of the connection has room of its own, and `Close` returns after the function has returned for it. `Close` waits 5 seconds at most for a function or a logger that does not return. `Close` and `CloseContext` of the listener of `adsmqtt.Listen` then return `adsmqtt.ErrEventsRunning`, when a call runs at that moment; `Close` and `Shutdown` of a client of `adsmqtt.Dial`, `Shutdown` of a server and `adsmqtt.Serve` do not return it. No call begins after a `Close` has returned, and the events that were left are counted in `eventsDropped`.

| `adsserial.Stats` | Meaning |
|---|---|
| `connections` | Times that the port was taken over |
| `lost` | Of them, ended by the line or the other end and not by a `Close` |
| `sent` | Data frames that the other end confirmed |
| `repeats` | Times that a data frame was sent again, which only `Repeats` of the configuration allows |
| `unconfirmed` | Data frames that were given up; each ended its connection |
| `received` | Data frames given to the client or the server |
| `duplicates` | Data frames that came again: confirmed, and not given on |
| `discarded` | Frames of other addresses, and data frames with a number that was not expected or without room |
| `resets` | Reset frames of the other end |

| Level | Message of `adsserial` | Attributes |
|---|---|---|
| Info | `ads over a serial line: opened` | |
| Info, Warn | `ads over a serial line: closed` | `cause`: `closed` at Info; `no acknowledgement`, `frame too long`, `line` at Warn |

They are written on a goroutine of their own, so a logger that is slow delays nothing else.
