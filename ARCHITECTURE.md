# Architecture

```text
go-ads/
├── ams/                  AMS addresses and header
├── adscodec/             data of the ADS commands, symbols, types, notifications, values
├── client/               one connection to a router; devices, handles, subscriptions; the session that reconnects
├── server/               one device: symbols, handlers, notifications; the router for several
├── secure/               who is trusted with Secure ADS: settings and errors, no I/O
├── tmc/                  types, symbols and start values from the .tmc file of a TwinCAT project
├── tmcgen/               Go code from what tmc reads
├── twin/                 a device from a project: a server with tasks, scenarios and a clock
├── snapshot/             values of a device in a file: taken, compared, restored
├── bootproject/          the boot directory of a device in a ZIP: taken, compared, restored
├── capture/              a recording of ADS traffic explained: exchanges, names, times, errors
├── metrics/              what the counters are: names, units and kinds for a metrics system
├── discovery/            UDP: finds devices, adds routes; the responder for both
├── connect/              a device by its address alone: discovery, route, connection
├── internal/
│   ├── transport/        frames on a connection: limits and time limits
│   ├── handshake/        Secure ADS: TLS, the certificates, and who each side is
│   ├── events/           bounded queue to application code that observes; log rate limit
│   ├── transaction/      client of the transactions of ADR 0007: receipts and outcomes
│   │   ├── model/        the rules of the program, without a wire format
│   │   ├── contract/     its methods and structures on the wire, version 0
│   │   └── reference/    a function block for `server` that follows the model
│   ├── capture/          reads the recorded traffic of testdata/captures, for tests
│   ├── cmd/captures/     the tool that fetches, generates and verifies those recordings
│   ├── pipe/             a network in memory, for tests
│   ├── testcert/         certificates for tests
│   └── leakcheck/        finds goroutines a test left behind
├── adsmqtt/              a module of its own: connections and a listener over an MQTT broker
├── adsserial/            a module of its own: connections and a listener over a serial line
├── examples/metrics/     a module of its own that is never released: Prometheus and OpenTelemetry
├── e2e/                  client against server on loopback TCP
└── interop/              against other implementations (build tag)
    └── testserver/       the server that the reference clients are run against
```

`client`, `server` and `discovery` do not import each other. `connect` uses `client` and `discovery`, and `snapshot` and `bootproject` use `client`. `capture` uses none of them: it reads a file, or what `client` gives to its recorder. `metrics` has types only, which `client`, `server` and `discovery` return. The decisions behind this are in [docs/adr/](docs/adr/README.md).

## Client

One goroutine reads frames and one writes them. A request registers its invoke ID, queues its frame and waits for the answer, its context or the end of the connection. The writer claims a request under the same lock that a caller takes to give up. So a request that ended with `ErrNotSent` is never sent, and one that the writer has claimed ends with `ErrOutcomeUnknown`.

Every subscription has a goroutine that calls its handler, and a queue bounded in samples and bytes. The reader never waits for a handler or the logger.

A `Session` makes one `Client` after the other, and closes one before it makes the next. It has a goroutine that connects, and one for each subscription, which subscribes again. A `Client` knows nothing of it, so its handles, types and errors keep their meaning: they belong to one connection. What survives a loss is only the name of a symbol and its definition: its entry, and the entries of all types in it. A subscription comes back only when the definition is the same ([ADR 0008](docs/adr/0008-router-and-reconnection.md)).

A device has a generation in each client: a number that a restart raises. Handles, type tables, subscriptions and open files keep the one they were made in, and every request that uses them is checked against it under the lock that registers the request. So nothing of an earlier generation can be sent after the restart was seen, and no answer reaches a request of the next one.

The writer also decides whether a notification of an earlier connection is deleted (`WithPruning`). It is the only one that sends, so no subscription can be made between the check and the request.

## Server

`Server` and `Router` have the same network side: listeners, routes, limits, handler slots, events. A `Router` finds the device of each request by its target address, after it checked the route. What a client has at a device, its handles and subscriptions, belongs to the pair of connection and device. The numbers of handles count up for the connection, so no device gets a number that another one, or the same one before it was removed, has given out. They start again only after 2^32. The limits count for the connection or the whole router. A handle, a subscription or an open file belongs to a logical client, which is an AMS address on one connection: behind a router, several share one. A program that is registered has a number that is not used again, and each request remembers it. So an answer never reaches the next owner of the same port. A device that leaves its router ends its subscriptions with one sample without data for each, which is never left out for a slow client.

Every connection has a goroutine that reads requests, one that writes answers, and one that sends notifications. Requests for symbols are answered by the reader. A request for application code runs on a goroutine of its own, with a time limit; the number of those is bounded for the whole server, and a handler that ignores its time limit keeps its place until it returns.

A sum command runs its items in order, each through the code of a single request. If one of them is for application code, the whole command takes one handler place and has one time limit; items that have not begun when it passes are left out. The answer is bounded by what the items ask for, and its memory is reserved before the first item runs.

A slot for a handler has two holders: the handler, until it returns, and the answer to its request, until the writer of the connection takes it from the queue to send it. So an answer about a timeout counts as well. To free the slot earlier would let a client that does not read collect any number of waiting handlers; later would refuse the next request of a client that has its answer.

All writes of clients to symbols go through one function, which checks every symbol that the range touches before it changes a byte.

The type table is built and checked when `AddTypes` is called. It refuses a type that would change the size, the data type or the flags of a symbol that exists: a client may have read that symbol, and one that does not read the table goes by it alone. A name that is no symbol is looked up as a part of one, so `Main.motor.speed` gets a handle to its bytes inside `Main.motor`, with the access rights of that symbol.

## Forwarding

`Router.Forward` lets clients reach a device on another machine ([ADR 0015](docs/adr/0015-forwarding.md)). There is one connection to each such device, made when the first request comes. Every client has a source port of its own there, so the device keeps their notifications apart.

The router reads each request and each answer. It replaces the handles of symbols, subscriptions and files by numbers of its own, which it never gives twice as long as it runs, and remembers whose they are. An item of a sum with a handle of somebody else is left out of the request, and has its return code in the answer. So a client sees what a device alone would answer.

A device can send the first sample of a subscription before the answer with its handle, and Beckhoff's .NET client drops a sample whose handle it does not know. So the router keeps such samples until that answer went to the client, 1 MiB for each client, and then sends them in their order. Above that it keeps the first ones. A number that a client had before is an exception: a sample for it can be a late one of the old subscription, and is dropped until the answer is there. The router remembers 16,384 such numbers for a connection, until its clients end; after that no sample waits for the clients of that connection.

It repeats nothing. A request that did not leave gets 0x1B. One that left and has no answer gets none. When the connection ends, all handles of all clients end with it, whatever the device keeps, and each subscription gets a sample without data.

All of this is under the mutex of the router, and nothing waits for the network while it is held: a goroutine connects and reads, another one writes. A client that does not read loses its connection when its queue is full.

## ADS over MQTT

The nested module [adsmqtt](adsmqtt/README.md) ([ADR 0016](docs/adr/0016-ads-over-mqtt.md)) gives `client` a `net.Conn`, through `WithDialer`, and `server` a `net.Listener`. Both carry frames of AMS/TCP inside the process, and each frame is one message at the broker. So the core knows nothing of MQTT. The one thing it has for it is `server.PeerConn`: a connection without an IP address, whose listener says which NetID is there. The listener makes such a connection for each NetID that sends something. What waits to be read is limited for all of them together, and what does not fit is dropped and reported. The nested module [adsserial](adsserial/README.md) does the same for a serial line, whose listener tells the server with `MaxData` how short its frames have to be.

## Secure ADS

`internal/handshake` turns a TCP connection into one that both sides have verified. It does the TLS handshake, checks the certificate, and exchanges the identification that follows. Then `internal/transport` reads and writes frames on it, without the AMS/TCP header. Everything above does not know the difference, except that a server compares the NetID of each request with that of the connection.

TLS can send a part of what it was given. The connection counts the encrypted bytes that went out, so that a request is only reported as not sent when there were none. The server does each handshake on a goroutine of its own, so that a slow one holds up no other.

## Types

`adscodec.Types` holds a type table and does not change. `NewTypes` finds types that contain themselves, so no later step can run without end. A conversion counts every part it makes against `TypeLimits.Values`, because a few bytes can describe very many: arrays in arrays, bits and members without bytes included. `TypeLimits.Bytes` bounds the size of a value to write, before its buffer is allocated, and what the members of a union read from the same bytes. The client sets it to `Limits.FrameData`.

The server finds parts of a symbol with `Types.Composed`, so it follows aliases by the same rules as the codec.

The application keeps the table. `client.Open` binds it to a symbol and a Go type in a `Variable`, and nothing takes a table for a handle that is already open: the handle could be from an older program than the table. `Read` and `Write` use the same code for one access, and `ReadMany`, `WriteMany` and `OpenMany` the same with sum commands. The generic functions are thin: the work is in `bound`, which has no type parameter.

`adscodec.Bind` compares the Go type with the table once and makes a plan: a tree of nodes with an offset, a size and the index of a field. `Binding.DecodeInto` and `Encode` only follow it. The plan accepts a type only when it can hold every value, so what is left to check for each value is what depends on the bytes. `any` in the plan uses the untyped codec ([ADR 0011](docs/adr/0011-values-as-go-types.md)).

| Part | Responsibility |
|---|---|
| `Handle` | Bytes, notifications, sum commands. No conversion, no checks |
| `Types` | Definitions of types, the revision they are from, and whether they are stale |
| `Variable` | One symbol as a Go type, with a check of the revision |
| `ReadAll`, `WriteAll` | Several variables, with one check of the revision for all |

A `client.Types` knows its device, its client and the `Revision` of the program that held before and after it was read. `Open` reads the revision again before it opens the symbol and after it has its entry, `Variable.Write` before each write, and `Variable.Read` after each read and before it converts the bytes. The client keeps one record for each device of the changes it has seen, and a `Types` knows after how many of them it was read. So whatever finds a change makes every table from before stale, for good: the revision can become the old one again while the layout does not. An answer with 0x711 counts as a change wherever it comes. `Device.ElementaryTypes` reads the revision and no table. Each check costs eight requests with TwinCAT 3, and four on a device without its counters: a handle, a read and a release for each of the two variables, between two reads of the symbol version. An error of any of them fails the check, also of a release: the device may refuse the handle because the program changed. The variables are read by handle and not by address, because an online change can move them too ([docs/STANDARDS.md](docs/STANDARDS.md#data-types)).

## Method calls

A `MethodHandle` is what is below a `Variable`, on `instance#method` with an `adscodec.MethodCodec`, which client and server share. The codec checks inputs, outputs and return value when it is made, so nothing runs whose result could not be read. `Call` compares the revision, sends one request, and compares the revision again before it converts the result. Once the device has answered with a success, every later error becomes `ErrMethodResultUnavailable`, which hides what that error says about its own request ([ADR 0006](docs/adr/0006-remote-method-calls.md)).

In the server a handle stands for the bytes of a symbol or for a method. A call goes to the handler of the application, in a handler slot and outside the locks, as a change does. The inputs are converted in that slot too, after the memory for them was counted against `Limits.Memory`.

A Write to a symbol ends in `table.write`, or in `table.writeStream` for a `VARIANT`. With `Server.HandleWrite` the application is asked before that, in a handler slot too. While it is asked, the table knows the question, and what the application sets at the same place goes over what the client sent. The codes of `Server.SetUnreadable` are spans of the memory, beside the bytes of the program. `table.readTo` looks at both under one lock, and every read of a client goes through it ([ADR 0024](docs/adr/0024-values-of-another-device.md)).

`adscodec/signature.go` is the one place that decides from the descriptions whether a value may be made, on every level. `Types.Encode` and `EncodeSymbol` use it to refuse addresses. `Types.MethodCodec` uses its strict form: each type is in the table, nothing contradicts itself, and there is no flag that is not known to be harmless. `DataType.Append` fails for what it cannot pass on, so an entry does not look safer after it than before. The server gives a member the address flags of everything on its path. So types that are added later cannot change what a registered method takes. `AddTypes` and `AddSymbol` check every method with a handler again before they change anything.

## Transactions

`internal/transaction/model` is a model of [ADR 0007](docs/adr/0007-plc-side-transactions.md), without a wire format. `contract` has the provisional wire form, and `reference` offers the model through ADS. `internal/transaction` is the client, which is [not supported for use](docs/TRANSACTIONS.md). They show that the rules agree with each other in Go, and that they work over an ADS connection between go-ads and itself. The interoperability tests compare the model with a second implementation. **It says nothing about TwinCAT**: whether a PLC runtime can follow the rules is open until it was tried on a device.

- `Program` is the part in the PLC. One lock covers admitting a request, deciding it and changing the generation, so a request is decided in the generation it was admitted for, or refused. The runtime of a PLC has to provide the same by its own means. Only `Cycle`, the task that owns the variables, gives a pending record its final state; `Cancel` marks a record that is pending.
- `Tracker` is what a client may conclude. Only a record with the complete identity of the receipt settles a transaction. A refused request is no outcome, because the receipt can be submitted again. A `Submit` with an obsolete revision therefore gets a record that is rejected, so it stays rejected when the program returns to that revision.
- `contract` refuses a reply or a description that a program with version 0 cannot give, such as a record without a generation, or free records without one. `Reply.Valid` and `Description.Valid` have these rules, and the tests of the model check that `Program` keeps them. A client takes what is refused as no answer.
- `reference.Block` adds the function block, the types, and the two variables with the revision to a `server.Server`. Its handlers only pass requests to the model. It also adds the variable that the values are assigned to, with the type of the values. The server never changes or removes a symbol, so the assignment cannot reach anything else. It is one `Server.SetValue`, so a client never reads a part of the values. When an assignment fails nevertheless, the program stops and the transaction is never `Applied`. A generation is 128 random bits of the operating system. That is enough for a process on a computer, and says nothing about where a PLC gets one.

The client, `internal/transaction`, uses only the public API of `client`:

- A `Receipt` has the complete identity, the device and the function block. Copies in one process share one `Tracker`, so all of them know when one was submitted. One that was read back begins with an unknown outcome. The stored form has a checksum: a changed digit would name another transaction, and to cancel that one would say nothing about the real one. It is no protection against a change made on purpose.
- `Submit` uses the types of its `Block`, and is called once. `Status` and `Cancel` read the types of the device as they are now, and again when they turn out to be stale, because a question about an old transaction has to work after an online change. A `Cancel` is repeated only if it was not sent.
- After a `Submit` or a `Cancel` without a valid answer, the status is asked once. While the program says that the transaction is pending, it is asked again, first after 20 ms and then up to every 500 ms, until the context ends.
- `failure` is the error of a transaction that is not settled. It hides what the cause says about its own request: a `Status` that was not sent does not mean that the transaction was not.
- The values of a `Submit` are converted once. `client.WithInputCheck` hands the bytes of the call to the tracker, which compares them with the digest of the receipt right before they are sent. The program does not compute the digest, so this is the only place where the two are tied.
- `contract.Check` compares the methods and structures of the device with version 0 before a receipt is made. `client.Types.Method` has the strict checks that every method call goes through: data type IDs, addresses and flags on every level, ambiguous names, bytes that nothing describes. `Reply.Answers` refuses a reply that does not fit the question.

## Discovery

A call of `discovery` opens a socket, sends, reads until its time limit and closes the socket. It leaves no goroutine. `Responder.Serve` answers one datagram after the other on the goroutine of its caller, and runs the route handler there too. So a slow handler delays the next answer, and nothing queues up but the datagrams of the operating system.

## Memory

Lengths are checked against the limits before anything is allocated. Requests, answers, notifications, queued samples and subscriptions are counted against one limit for each client or server, `Limits.Memory`, before their buffers are allocated. Samples are decoded one by one from the frame. A client without room for a notification reads over it and counts its samples as lost.

Not counted are fixed parts, such as the queues of answers without data (32 for each connection of a server) and up to 64 names for each open listing of files, and what a call returns to the application, such as a decoded symbol table (bounded by `Limits.Symbols`) or type table. A type table is bounded by `Limits.Types` entries in one frame of `Limits.FrameData`, and by an estimate of its memory, because the names of an enumeration and other small parts of an entry are larger in memory than in the frame. The recorded table of a TwinCAT 3 device takes 3.4 times its bytes when it is decoded, and 1.5 to 1.8 times what its entries take when `NewTypes` has prepared it. A table is refused when decoding it would take more than 1 MiB and 8 times its bytes, and when preparing it would take more than `Limits.TypeMemory`: by default 4 MiB and 4 times what its entries take. The types of one symbol that a client reads one by one, for a typed variable or a subscription of a session, take `Limits.TypeMemory` together at most, and 4 MiB by default; a subscription of a session keeps them while it lasts. They are counted with `DataType.Memory`, which is an upper bound of what an entry keeps and so more than the estimate for a table. A file of `snapshot` or `bootproject` is checked where its bytes are before `encoding/json` makes anything of it (`internal/exactjson`: the grammar of JSON, the exact names of the format, and the number of every kind of entry), then decoded once, into lists that have their size from the start; [LIMITATIONS.md](LIMITATIONS.md#files-and-recordings) has the bounds of that in bytes.
