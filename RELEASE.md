# Release notes

Each release gets a section here before it is made. The Release workflow publishes that section as the notes of the GitHub release, and stops when it is missing. Before v1.0.0 a minor version could change the API; its notes say how to migrate.

## Unreleased

For a server that shows the values of another device, such as a gateway. [ADR 0024](docs/adr/0024-values-of-another-device.md) has the design. A program that uses neither function sees no change but one field of an event.

### Added

- `server.Server.HandleWrite` sets a function that is asked before the memory takes what a client writes to symbols: by address, by handle, a bit, a part, and each item of a sum. It gets the name of the symbol, the place in it and the bytes, and refuses with a return code. What the application sets itself never asks it. `server.WriteHandler` and `server.WrittenPart` are its types.
- `server.Server.SetUnreadable` gives symbols a return code for reads, until it is called with `adscodec.CodeOK`. A subscription stays: it gets one sample without data, and later the value, also when it is the one of before. **Not every client goes on with a subscription after such a sample**: see [LIMITATIONS.md](LIMITATIONS.md).
- `server.Program.Unreadable` says the same for a program of `Server.OnlineChange` and `Server.Restart`, in the same moment. So no client reads the start value of a new symbol whose value is not known yet.
- `Event.Source` of a `ConnectionClosed` is the AMS address that had no route, with `CauseNoRoute`, or that did not belong on the connection, with `CauseForeignSource`. It was empty, and only the text of `Reason` had the NetID.

---

## v1.0.0

**Date:** 2026-12-30

**Previous release:** v0.31.0

The API of go-ads as it stays. There is no new function, and a program that uses the packages of the library needs no change from v0.31.0.

**v1.0.0 is a promise about the API, and not about devices.** Nothing was tested with a TwinCAT runtime or a Beckhoff controller. [FEATURE-STATUS.md](docs/FEATURE-STATUS.md) says for each feature what it was tested with, and [LIMITATIONS.md](LIMITATIONS.md) what is not known. For 25 features of the client and 35 of the server there are tests of our own only, although another implementation has at least a part of the other side.

### What stays

- Every exported name, the errors that `errors.Is` finds, the JSON names of the counters, the names of the metrics, and the files that `snapshot`, `bootproject` and `twin` read. [ADR 0023](docs/adr/0023-api-freeze.md#what-v100-promises) has the whole list, and what may change.
- What a device does differently is a defect here. Its repair can change behaviour, and is then listed under "Breaking".
- `adsmqtt` and `adsserial` keep versions of their own, below v1. Their releases work with this one.

### What comes

The feature set is frozen. Repairs, security fixes and newer dependencies go on, and new features come when somebody needs them: [how to ask](CONTRIBUTING.md#features).

### Breaking

- Code of tests and examples is in `internal` packages, so that it is no part of the API: `e2e/generated`, `examples/recovery`, `examples/typed/tank`, and the helpers in `interop`. They were never documented as something to import. Copy the code if you did. Nothing in the packages of the library changed.
- Who is affected: of adsctl, `adsmqtt` and `adsserial`, only a test of `adsmqtt`, which stays on v0.29.0 until its next release.

---

## v0.31.0

**Date:** 2026-12-30

**Previous release:** v0.30.0

The counters of go-ads in the metrics system of your choice. [ADR 0022](docs/adr/0022-metrics.md) has the design.

### Added

- **Package `metrics`, and a method `Metrics` on every `Stats`**: of a client, a session, a subscription of a session, a server, a router and a responder. It returns the counters that were there already with a fixed name, a unit, a kind and one sentence, and the answer times as a histogram in seconds. The program asks when its metrics system does. Nothing is called, nothing runs in the background, and there is no new dependency.
- **Two programs to copy from**, for [Prometheus and OpenTelemetry](examples/metrics/README.md). They are a module of their own that is not released.

Nothing changes for a program that does not use this.

---

## v0.30.0

**Date:** 2026-12-30

**Previous release:** v0.29.0

A simulated PLC from a TwinCAT project, whose values change and that fails on demand, and Go code for the same project. [ADR 0021](docs/adr/0021-digital-twins-and-generated-code.md) has the design. It runs no PLC program, and nothing here was validated on a TwinCAT device.

### Breaking

- **Subscriptions have a share of `Limits.Memory`:** one connection a quarter, one source (an IPv4 address or an IPv6 network of 64 bits) a half, at least one subscription each. One more is refused with `CodeNoMemory`. They counted against the limit before, but one client could take all of it. At the defaults a connection has room for 1024 subscriptions, the limit for their number, to values of 16,000 bytes. Connections without an address, as over MQTT, are one source.
- **`tmc` gives function blocks their methods** that a client may call. `Types.Encode` refuses the bytes of such a block as a whole, as it does with the type table of a device. Write its members one by one.

### Added

- **Start values of a project:** `tmc.File.StartValues` has what each symbol is when the PLC starts, from the symbol, the member or the type that says it. What the file says in a way that is not understood is listed, and never a silent zero. Compared with the PLC sources of two projects of Beckhoff.
- `tmc` reads the methods with `TcRpcEnable`, for `Server.HandleMethod` and `Types.MethodCodec`.
- **Go code from a TwinCAT project:** package `tmcgen` writes a struct for each structure, a type with constants for each enumeration, and a typed name for each symbol: `plc.MainMotor.Read(ctx, types)`. What cannot be written has no `Write`.
- **A digital twin:** package `twin` makes a simulated device from a `.tmc` file, with its start values. `Every` runs a Go function in a cycle, and a scenario in JSON does simple things without Go: ramps, sines, counters, steps, noise, and results of methods. In simulated time a test moves the clock, and gets the same values in every run.
- **Things that go wrong, on demand:** a twin refuses requests, answers late or never, does something without an answer, and ends connections, for the symbols, operations, clients, times and numbers of requests that you name. `Twin.Restart` gives the start values back, but for persistent symbols, and `Twin.OnlineChange` gives another project while clients stay connected. A scenario has the faults and restarts too. A server without a twin has the same in `SetFaults`, `Restart` and `OnlineChange`.
- **Three guides**, with a small project and a scenario to start from: [Test without a PLC](docs/guides/test-without-a-plc.md), [Generate type-safe Go code from TwinCAT projects](docs/guides/generate-go-code.md) and [Test connection failures and recovery](docs/guides/test-failures-and-recovery.md). None needs TwinCAT or a controller.
- `server.Server.SetValues` sets several values together: a read, a sum of reads and the samples of one moment have all of them or none. `Lookup` and `Types` say what clients are told.
- `client.Symbol[T]` and `client.ReadOnlySymbol[T]`: a name and its Go type in one value.
- A tag can say which type of the PLC a field is for, `ads:"sName,type=STRING(80)"`, and a Go type can with `ADSType`. A device with another length, bound, range, encoding or other names of an enumeration is then refused, where the Go type alone fits. `adscodec.Types.TypeText` has the text.

### Fixed

- **A `BIT` from a `.tmc` file**, as a variable at `%MX1.0` has, could not be read from a simulated device as a value. It is a `bool` now, as from a device.

---

## v0.29.0

**Date:** 2026-12-30

**Previous release:** v0.28.0

What the hardening round of v0.28.0 left open: how connections end, and fair shares of what a server has. A soak test runs every night. No new protocol functionality, and nothing here was validated on a TwinCAT device.

### Breaking

- **A router that forwards refuses requests about files whose form is not published**: the index groups 100 to 102, 124 to 130 and 135 to 139 of the system service, alone or in a sum, with 0x723. They went to the device unchanged, as the router does not know where they have the handle of a file. A program on the machine of the router gets them as before.
- **The handles of methods have a share of `Limits.Memory`:** one connection an eighth, one source (an IPv4 address or an IPv6 network of 64 bits) a quarter. One more is refused with `CodeNoMemory`. With names of 4000 bytes that is about 1970 handles for a connection at the defaults, where it was 4096; with short names nothing changes. Connections without an address, as over MQTT, are one source.
- **`snapshot.Read` counts inherited members** against `Limits.Types`. A file with more is refused, and the error for a limit of types matches `ErrLimit` and `ErrFile`.
- **A `Close` or `Shutdown` during another one returns when the connection has been closed**, and not before. `Shutdown` still returns when its context ends.

### Added

- **`make soak`**: clients that come, work and go against a device that stays, over TCP, TLS, MQTT and a serial line that loses frames, with memory, goroutines and open files compared between rounds. The Nightly workflow runs it for 2 hours. [TESTING.md](TESTING.md#soak-test) says what it finds and what not.
- `adscodec.CodePage.SymbolLen` and `CodePage.DataTypeLen`: the length of an entry without making it.
- `adscodec.TypeLimits.Entries`: a bound for types and members, inherited ones included. There is none by default.

### Fixed

- `client.Shutdown` closes the connection with its own context, also when another call ends at the same time. A `Session.Shutdown` during another one takes part in it, and a `Server.Shutdown` waits for another one that closes the listeners.
- `server`: an entry of a symbol or a type is made when there is room for it in the answer and in `Limits.Memory`.
- `server`: the first refused connection of a source has its event, also when others have used up the 32 of that second. 63 pass in a second at most.
- `Snapshot.Validate` and `Restore` go through a type once, and not again for each variable that has it.

---

## v0.28.0

**Date:** 2026-12-29
**Previous release:** v0.27.0

A hardening round: no new protocol functionality. The server and the responder get what an application needs to run them (access decisions, events with a cause, log records, counters, an orderly shutdown), every bound that a peer can reach has a documented limit, and the server answers as the pinned references and the recorded tables of TwinCAT 3 expect in six places. No package is marked as experimental any longer: [FEATURE-STATUS.md](docs/FEATURE-STATUS.md) says what each was tested with.

What is said here about other implementations comes from the interoperability suite against the pinned references of ads-interop, and from recorded traffic. **Nothing in this release was validated on a TwinCAT device.**

### Breaking

- **`snapshot.Read` takes a file of 8 MiB with 10,000 types and members and 20,000 variables at most** (`DefaultFile`, `DefaultTypes`, `DefaultVariables`), and no longer 256 MiB, 100,000 and 200,000: defaults for a gateway with a few hundred MiB of memory, with which reading a file has 77 MiB in use at one time at most. A larger file is `ErrLimit`; read it with `snapshot.ReadWithin` and `snapshot.Limits`, up to `MaxFile`, `MaxTypes` and `MaxVariables` as before. Where an address has 32 bits a file has 32 MiB at most (`MaxFile32`). `Write`, `Diff`, `Validate` and `Restore` take a snapshot in memory with what the most allow, as before.
- **`discovery.WithLocalAddress` is `discovery.WithLocalAddr`.** Rename the call.
- **`adscodec.LogEntry.Append` returns an error** beside the bytes, for a text that its length of 32 bits cannot say. `ServiceMessage.Append` has that error for the number of its tags, and `capture.Recorder.WriteTo` for more transports than a file can number: none writes a smaller number in front of all the data.
- **`snapshot.Device.Address` is `snapshot.Device.Addr`.** Rename the field. The file format is unchanged, and files from before are read.
- **`server.Forwarding.Wait` is `server.Forwarding.Timeout`.** Rename the field. [API.md](API.md#names) has the rule behind the three names.
- **`bootproject.Version.Size` is a `uint64`**, as the device reports the size of a file. Convert where it was used as an `int64`.
- **`Limits.FrameData` below 40 is refused**, in `client` and in `server`: what makes a client, a server or a router returns an error for 1 to 39. 40 bytes is the longest fixed part of a command. Use 0 for the default, or 40 and more.
- **`Files.List` returns an error for a directory that is not there**, one that matches `adscodec.CodeNotFound`. Until v0.27.0 that was an empty list, as for an empty directory. Check the error where a missing directory is expected.
- **A symbol that is an array has the data type ID of its elements** in the symbol table of the server, and 65 only when the elements are structures. A client of your own that took 65 for "an array" has to look at the type entry instead.
- **The type table of the server has entries for elementary types.** The type upload (0xF00E) and a type by name (0xF011) now have an entry for each elementary type and string that a symbol or a type names. A program that counted the entries of the table, or expected an error for `INT` by name, sees more.
- **The answer of the server to a sum read with lengths (0xF083) changed**: each item has the length that was asked for, also one that failed or was short. A client of your own that took the length 0 for a failed item has to go by the return code.
- **A request for a free port of the own NetID of a router is answered with `adscodec.CodeTargetPortNotFound`**, also for a router with `ServeLocal` alone. It was `CodeTargetMachineNotFound` there.
- **`Limits.Handles`, `Limits.Subscriptions`, `FileOptions.Open` and `FileOptions.Searches` of a server count for a connection**, all its source addresses and, through a forwarding, all devices together. They counted for each source address. Raise them where one connection carries many clients.
- **A `client.Session` subscription no longer sends its request again on the same connection** when the outcome of the first is unknown. It waits for the answer as long as the connection lasts, or for the next connection when a router says that the device did not answer. `SessionSubscription.State` and the counters `Unknown` and `Unanswered` report it; nothing else does.
- **The log message `ads client: dropped: <kind>` is `ads client: dropped`**, with the attribute `kind`. Change a filter that matched the old text.
- **`discovery.NewResponder` takes options.** Calls compile as before; a variable of its function type does not.
- **A `RouteHandler` of a responder runs on a goroutine of its own, for 5 seconds at most.** One that is late refuses its request, and route requests are answered with `adscodec.CodeBusy` while it still runs. `discovery.WithHandlerTimeout` sets the time.
- **`secure.Server.Login` runs on a goroutine of its own, for 5 seconds at most and 8 at a time.** A call that is late or panics refuses the login. A server keeps 1024 routes from logins and 8 certificates for a NetID: with more, the one that was used longest ago and has no connection goes.
- **The server refuses more names.** A file name with a control character is answered with `adscodec.CodeNotFound`, and `AddSymbol`, `AddSymbols` and `AddTypes` refuse a type name with a zero byte.
- **`bootproject` refuses a path with a device name of Windows** (`CON`, `PRN`, `AUX`, `NUL`, `COM1` to `COM9`, `LPT1` to `LPT9`, with or without an extension) or with the form of a short name (`PROGRA~1`). Such a file of a device is named in the archive as left out, and an archive with one is refused.
- **Smaller bounds where there were none.** A type table above the memory budget is refused (`adscodec.ErrTypeLimit`; `TypeLimits.Memory`, `client.Limits.TypeMemory`), a search of `discovery` keeps 4 KiB of answers for each device and takes no answer with more than 64 tags, a snapshot file has at most 16 enumeration values, attributes and dimensions for each of `MaxTypes`, and `capture` keeps `MaxItems` parts and subscriptions together. The recorded tables of devices need a fraction of the defaults; raise the limit where yours do not.
- **`server.WithAuthorizer` is asked about each item of a sum command**, as if the item had been sent alone: with its class, command, index group, offset and length, and the index group of the sum in `AccessRequest.Sum`. It is no longer asked once for the sum. An item that it refuses has the code in its place in the answer, and the others are carried out; a router leaves a refused item out of what the device gets. A function that decided by `Group` for the index groups 0xF080 to 0xF086 decides by `Sum` now. [SECURITY.md](SECURITY.md#access-decisions)
- **A request waits for a place for its access decision** instead of being refused at once, in the order of coming and within `WithAuthorizerTimeout`. Of the places (`Limits.Handlers`, 32), one source (an IPv4 address or an IPv6 network of 64 bits) has a quarter and one connection an eighth; a connection that holds its share with decisions that did not return is refused. The counters `authorizerBusy` and `authorizerWaited` are new.
- **The events `RequestRefused`, `ForwardRefused`, `ProgramRefused` and `LimitReached` have room of their own in the queue** (128), and at most 32 refused requests of one connection are reported in a second: the next such event says in `Suppressed` how many were left out. The queue has 1152 places. The counters `requestEventsDropped` and `requestsUnlisted` are new.
- **A connection that a panic of the server ended has `CauseFault`** in its `ConnectionClosed`; it was `CauseTransport`. A panic while the server changes what all connections share closes the server, as `Close` does: `Stats.Faults`, and `Done` is closed.
- **The name of a symbol, a type or a member has at most 65,535 bytes** (`server.MaxNameLength`): what the length of a name in an entry can say. `AddSymbol`, `AddSymbols` and `AddTypes` refuse a longer one.
- **Sizes above 2 GiB are refused on 32 bits**: a structure whose size the `int` of the platform cannot hold gets an error, as an array does.
- **`capture`: a frame of a TCP connection without room for an AMS header is no message.** It is counted in `Quality.Malformed`, and what follows it is read. Counts of messages of such recordings are lower.

### Added

- **`snapshot.ReadWithin`** with **`snapshot.Limits`** reads a snapshot file with limits that the caller chooses, within the most that the package has bounds for; `DefaultFile`, `DefaultVariables`, `DefaultTypes` and `MaxFile32` are new. [LIMITATIONS.md](LIMITATIONS.md#files-and-recordings) has what reading takes with the defaults and with the most, as bounds and as measured on linux/amd64, linux/arm64 and linux/386.
- **`client.ErrPortKept`**: what `Client.Shutdown` returns when the router did not confirm in its time that it took a registered port back.
- **`server.WithAuthorizer`** (`Authorizer`, `AccessRequest`, `Operation`, `Identity`, `WithAuthorizerTimeout`): a function of the application that can refuse a request before the server or a handler acts on it, by its class (`OperationRead`, `OperationWrite`, `OperationControl`, `OperationSubscribe`, `OperationFile`, `OperationMethod`, `OperationRoute`) and by what the transport knows about the sender. **It cannot be stronger than that**: on plain ADS the NetID is `IdentityClaimed`, and proves nothing; with Secure ADS it is `IdentityVerified`, for the router of the peer; `IdentityTransport` and `IdentityLocal` are the other two. It only restricts, and a call that panics, is late, has no place or loses its connection refuses the request (`ErrDecisionFailed`, `ErrDecisionTimedOut`, `ErrDecisionBusy`, `ErrDecisionEnded` as the reason of the event). [SECURITY.md](SECURITY.md#access-decisions) says what the classes mean.
- **Events of the server say more.** `Event.Cause` is a value to compare (`server.Cause`: `CauseNoRoute`, `CauseLogin`, `CauseCertificate`, `CauseAuthorizer`, `CauseConnectionLimit` and the others), `Identity` says how the peer is known, `Secure` has what Secure ADS verified, `Operation` the class of a refused request, and `Suppressed` how many events were left out. `RequestRefused` and `LimitReached` are new kinds. The events have four classes with room and counters of their own, so refused connections and refused requests do not push out the others, and one source, an IPv4 address or an IPv6 network of 64 bits, has its share of the room for events about connections, programs and routes, at most an eighth, and a place while it is below its share (`Stats.SourceEventsUnlisted`, `CauseEventLimit`). A number of events that were left out is kept until an event that says it is delivered. `RouteForgotten` is the end of a route that a login added. The texts of an event have 256 bytes at most.
- **`secure.Connection` has `Name`, `CommonName`, `SerialNumber` and `NotAfter`** of the peer's certificate, beside the NetID and the fingerprint. It never has the certificate, a key or a login. The common name is what the certificate says and proves nothing by itself.
- **`server.WithLogger`** for a server or a router, and **`discovery.WithLogger`** for a responder: fixed messages and attributes, at most one Warn record a second for each cause, and no value, name of a symbol or file, user, password, key or certificate in any record. [OBSERVABILITY.md](OBSERVABILITY.md#log-records-of-the-server) lists them.
- **`Server.Shutdown`, `Router.Shutdown` and `discovery.Responder.Shutdown`**: no new connection and no new request, the requests that run have their answers until the context ends, then a close. `Close` stays immediate.
- **`server.WithFirstFrameTimeout`** closes a connection that sends nothing. The default is no limit.
- **Counters of the server**: `unauthorized`, `authorizerFailed`, `panics`, `limitsReached`, `firstFrameLate`, `routesForgotten`, `refusedUnlisted`, `refusedEventsDropped`, `securityEventsDropped`, `logDropped` and `authorizers`. **`discovery.Responder.Stats`** (`ResponderStats`, `ResponderOption`, `WithHandlerTimeout`).
- **`client.Stats` says how requests ended**: `DeviceErrors`, `Timeouts`, `Cancelled`, `ConnectionLost`, `NotSent` and `Invalid`, and `AnswerTime`, a histogram with fixed buckets (`Latency`, `LatencyBounds`). There are no labels and no hooks, and a request allocates what it did before: a test pins the number.
- **`Session.Status`** (`SessionStatus`, `SessionState`, `SessionConnected`, `SessionReconnecting`, `SessionClosed`) says whether there is a connection and lets a caller wait for the next change. `client.MaxUnfinished` and `SessionStats.Unfinished`: with four lost connections whose handlers do not return, a session does not connect again until one has ended.
- **`SessionSubscription.State`** (`SubscriptionState`: `SubscriptionActive`, `SubscriptionInterrupted`, `SubscriptionUnanswered`, `SubscriptionUnknown`, `SubscriptionEnded`) and the counter `SessionSubscriptionStats.Unanswered`.
- **`server.Symbol.Refusal`**: the code of a write to a symbol that is not writable, among the documented errors of a device, such as `adscodec.CodeAccessDenied` (0x723). Without one it stays 0x704.
- **`adscodec.CommandName`**, **`ReturnCode.Documented`**, **`Types.Child`** and **`Types.DecodeSymbolWithin`**. `Types.EnumName` takes Go types that are defined as integers.
- **`adscodec.Types.WalkSymbol`** with **`ValueWalker`** converts the bytes of a symbol and gives the value to the caller part by part, without making it: it allocates nothing for a structure or an array. It is what `snapshot.Read` compares the text of a value with.
- **`Server` and `Router` have the methods of the network as their own** (`Serve`, `ListenAndServe`, `Close`, `Shutdown`, `Done`, `Wait`, `Stats`, `Clients`, `ReleaseClient`), with their documentation. Calls are unchanged.
- **Example programs** in [examples](examples/README.md), each with a test that compares all of its output against a simulated device: the quick start of the README, typed values, sums, subscriptions, sessions, a device from a `.tmc` file, a router, Secure ADS, access, snapshots, boot projects and recordings. Six packages have examples for pkg.go.dev. `make examples` is part of `make check`.
- **One table of every limit and timeout**, with its default and what happens at it, in [LIMITATIONS.md](LIMITATIONS.md#limits-and-timeouts), and the rule of names in [API.md](API.md#names).
- **Tests on 32 bits run in CI** (`make test-386`, linux/386), beside the cross-compilation. `ADS_INTEROP_ADAPTERS` selects the adapters of a run of the interoperability suite, and the workflow Self-interop runs it against this module in a container: that compares the stack with itself and is no independent evidence. [TESTING.md](TESTING.md) has both, and the new end-to-end tests over TCP, TLS, a broker and a serial line.

### Changed

- **The server lists elementary types as Beckhoff's .NET server does**, byte for byte, without the GUID and the display attributes that a TwinCAT 3 device has. In the suite the .NET client now reads and writes an `LWORD`, and PLC4X reads and writes elementary types and strings by type.
- **Arrays of the server** are read by pyads and ads-async in the suite, with two dimensions as one list. AdsLib's tool decides by the data type of a symbol alone and prints the first element of an array, as it would from a device with such an entry; the entry was compared with a recorded one of TwinCAT 3.
- **`ReadFile` reads a server without the search of files** (0x701 or 0x702 to index group 133) without the comparison of size and time. Uploads, appends and deletes still need the search.
- **The client reads both forms of the answer to 0xF083** that Beckhoff describes, and a forwarding router puts a refused item into the form that the device used. What a TwinCAT device puts in the length of an item that failed is in no recording.
- **A request is counted in `client.Stats.Requests` when it is given to the connection**, so the counter has it when the call returns.
- **A router tells a program about the end of every client that it got a request of**, before the address has another owner, and a `Server` releases what that client held.
- **The texts of file and JSON requests, the entries of snapshot files and boot project archives are counted before they are decoded**, and the search for the symbol of a name does not grow with its dots. Answers are the same.
- **Conversions between sizes are checked where they are made.** What goes on the wire and what is accepted is the same.

### Fixed

- A sum read with lengths (0xF083) with a failed or a short item: a client that goes by the lengths, as Beckhoff's .NET client, read the next item from the wrong place.
- The numbers of handles of a forwarding go on for the life of the router, also when the forwarding is stopped and made again. A client without a rule gets the answer of a NetID that nobody has for every command.
- The limits of a connection hold through a forwarding, and files at a forwarded device count for the connection (256).
- The end of a port or a connection takes away what that one holds at programs, and nothing of the others. The samples of notifications made with a sum reach their client.
- A subscription to a value of an NC axis that a later `ServeNC` takes away ends with a sample without data, and a service does not take an index group that has published values.
- An answer with names that cannot be written is an error code for the client.
- `client`: the handles of several variables are released when entries are missing, and the types of one symbol have a limit of bytes when they are read one by one.
- `snapshot`: a name below an array of the device is found by its index, the values of a file share what is not their bytes, the offset of a member is shown without sign, and a comparison looks at a type once.
- `adscodec`: an array whose size the `int` of the platform cannot hold is refused. On 32 bits the clients of a host are ordered by the 64-bit number of their connection.
- `capture`: the subscriptions of a recording have a limit, as the parts of sum commands. A frame that does not fit the 32-bit length in front of it counts as dropped.
- The server finds the symbol that a name begins with in one pass over the name: one look for each `.`, `[` and `^` in it, whatever the names of the symbols are. A name costs the same for each step, over members, elements and pointers, whatever its type has and however long the name is, and has 64 steps and 16 pointers at most.
- No lock of the server stays held when a connection ends after a panic: each is released by a deferred call. So are those of `discovery` and of the handshake of Secure ADS, and a test holds every package that recovers a panic to it.
- The memory that a request reserved is given back by a deferred call of who reserved it: `Stats.Memory` is 0 after a panic on a connection. A connection has its `ConnectionClosed` also when the server failed at its end.
- A panic of the server on any of its goroutines ends what the goroutine worked for and not the process: the connection, also from the goroutine that writes and from that of a handshake, or the connection to a device on another machine (`DeviceLost`). Every goroutine and timer of the server starts in one place that recovers.
- A route from a login and its `RouteAdded` are one step: the route that stays when the connection of the login ends before the answer has its event. A refusal that the handshake answers is counted before the answer is written.
- With an authorizer, a request for a program of the machine that the router cannot read is refused and not passed on, as one for a device is: one function decides about every request, for every destination.
- The index of the names of symbols keeps 47 bytes for a piece of a name behind another, where it kept 279.
- `adscodec`: the count of PCI devices that were found is clamped to the 32 bits of its field.
- The tool that reads lists of recordings (`internal/cmd/captures`) takes files below the directory of the list only. The results of another decoder, which the tests compare a recording with, are refused above 64 MiB unpacked; before, they were read up to there as if they were all.
- `snapshot`, `bootproject`: the names of the members of a file are exact. A member in other letters than the format has (`Variables`, `Files`), one that is not known and one that an object has twice are `ErrFile` or `ErrArchive`, before anything is decoded. Files that these packages wrote are read as before; one that was written by hand with other names has to be corrected.
- `snapshot`, `bootproject`: a file is checked where its bytes are before anything is made of it: that it is JSON, the names, and the number of every kind of entry, now also the programs that wrote while a snapshot was taken, the files that changed during a backup (20,000 at most) and members more than 64 deep. One that is refused there costs its bytes; one that is decoded is decoded once, into lists of their size, and what that takes is bounded by its bytes and the number of its entries. The name of a member is not taken with an escape (`\u0076ariables`): files that these packages wrote have none.
- `client`: the types of one symbol that are read one by one take `Limits.TypeMemory` together at most, 4 MiB by default, and a symbol with more is `ErrLimit`. `adscodec.DataType.Memory` is what the limit goes by: an upper bound of what an entry keeps, so a definition keeps no more than the limit.
- `capture`: the parts of sum commands and the subscriptions that a `Recording` keeps take no more memory than 4 MiB and 8 times the bytes of its ADS messages; what has no room is counted in `Quality.LeftOut`. With its exchanges, a `Recording` keeps 4 MiB and 16 times those bytes at most.
- `client`: an answer that arrived and that the call could not use counts in `Stats.Invalid`. It counted as answered only. That includes an answer with more than a limit of the client allows, such as more symbols than `Limits.Symbols`.
- `client`: the `reason` of a log record has escapes for control characters and for bytes that are no UTF-8, and 256 bytes at most. `adscodec`: the error for a text that is not in its code page quotes its first 32 bytes.
- `server`: a connection that is refused because the server ended during its handshake is counted, and reported, before it is closed.
- `client.Shutdown`, `server.Shutdown`: a connection or a listener that waits for application code when it closes, and has a method `CloseContext(ctx)`, is closed with the context of the `Shutdown`. Those of `adsmqtt` have it from its next version: an end in order then waits for a function of `Events` that does not return until its context ends, and not for 5 seconds.
- `Snapshot.Write` checks a snapshot before it makes a file of it, and makes the file part by part, without a second copy of the types, the values or the bytes. Writing takes no more memory than reading the file does. The file is the same as before, but for values with a long text (over 1 MiB for one, or an eighth of the largest file for all): they have only their bytes in it, so that large arrays do not make a file too large to write.
- `snapshot.Take` leaves out a variable whose size is not that of its type, and says so, where the snapshot could not be written before.
- `snapshot.Read`: the bytes of a variable are converted only to compare them with the text of its value in the file, with work for the bytes of that text, and without making the value: the text is compared part by part as the bytes are converted, with 8 bytes allocated for a byte of the text at most (measured: 1.0 for structures and arrays of bytes, 3.0 for numbers and 5.8 for texts of two letters; with the race detector 5.0 and 7.4), and nothing for a structure or an array. A file of 248 MB with 124 MB of such texts is read with 311 MB allocated in all. The text of a value is optional in a file: `Write` writes it as before, and a variable without it is read without a conversion. With the text or without it, the bytes of a variable have the size of its type where the table of the file has the type: a file, and a snapshot in memory, in which they do not is `ErrFile` for `Read`, `Write`, `Validate` and `Restore`. Before, such bytes were taken when the file had no text for them.
- `adscodec.ParseDataTypes`: the list of a table has its size from the count of its entries, which the bytes of the table bound, and is not copied while it grows: 20,000 entries of 1.1 MB take 5.0 MB allocated in all, and took 25.6 MB. The text of a `WSTRING` is made with one allocation, and that of a `STRING` or `WSTRING` of one letter of ASCII with none. `MethodCodec.Memory` counts a `WSTRING` as the text that is made of it, twice its bytes and 32, and no longer five times its bytes and 64. [LIMITATIONS.md](LIMITATIONS.md#files-and-recordings) has the bounds of decoding and preparing a type table, and `TestTypeTableTakesWhatItsBytesSay` holds them.
- `bootproject.Read`: an archive of more than `MaxArchive` bytes, and a ZIP directory with more entries or bytes than an archive has, are `ErrLimit` before the directory is read.
- `client.Shutdown` and `Session.Shutdown` return when their context ends, also when the connection was closing before. When the connection itself takes longer to close, as a serial line or one of `WithDialer` can, they return within half a second more, and the error says so. `SessionStats.Total` has how a request ended that ended after its connection: every connection counts into it as it counts for itself. In `adsmqtt`, the time that a `Close` or a `CloseContext` has for the function of `Events` is that of the call, and no call of the function or the logger begins after a `Close` has returned.
- `client`: the types of a symbol that are read one by one are decoded without their comments and methods (`adscodec.CodePage.ParseDataTypeLayout`), and `adscodec.DataType.Memory` counts the entry itself as the allocator rounds it.
- `capture.Read`, `Recorder.Recording`: the lists of a recording have their size from a count, and what reading allocates in all is about half of what it was.
- [LIMITATIONS.md](LIMITATIONS.md#files-and-recordings) has what reading a snapshot, an archive, the types of a symbol and a recording takes, as three bounds each and as measured: all that is allocated, what is in use at one time, and the work in counted steps. Tests fail above each bound, in every configuration that CI runs, and read an input with exactly as many as each limit of these packages allows and one with one more (`TestEveryLimitAtItAndOneOver`).
- `discovery.Responder.Shutdown` returns when its context ends, also while a handler of the application or a read of the socket has not returned; the responder is closed then, as before.
- `client.Shutdown` of a client that registered a port at a local router has the time of its context for giving the port back. When the router has not confirmed by then, or within its second, the connection is closed at that moment, nothing of the client is left, and the error is the new `client.ErrPortKept`, with the error of the context in it when the context ended first. Before, `Shutdown` with a context that had ended returned no error for it, and with a router that does not answer it returned none after a second.
- `server`: `Request.Identity` is set for the items of a sum and for method calls, and `Event.Identity` for `ChangeDone`, `ChangeRefused` and the events of programs, as for single requests and connections.
- `server`: a handler, a method, an authorizer or a login that panics or ends its goroutine is counted once in `Stats.Panics` and logged, alone and in a sum. A `Forwarding.Dial` or a method of a connection that does so gives back what it held.
- `server`: an event of a connection that comes while the server ends is delivered or counted, and never both or neither.
- `server`: a connection whose `Close` panics or ends its goroutine is ended alone, with its `ConnectionClosed`; the server goes on.
- `server`, `adsserial`: listeners and connections are closed without a lock of the server held, so `Close` and `Shutdown` do not wait for a function of `Events` of `adsmqtt` that reads `Stats`.
- `server`: failed logins of Secure ADS are counted for an IPv6 network of 64 bits, as for an IPv4 address. With 1024 sources of them, a new source takes the place of the one with the fewest failures, and is no longer refused.
- `server`: a name in a request is decoded once, and one that is longer than any name of the server is not decoded. 500 names of a sum allocate 8 MiB at most, found or not; with names of 32,000 bytes they allocated hundreds of MiB.
- `server`: the handle of a method counts against `Limits.Memory` with its name, and is in `Stats.Memory`, until it is released. Without room the answer is `CodeNoMemory`.

---

## v0.27.0

**Date:** 2026-12-28
**Previous release:** v0.26.0

### Added

- **`capture.Recorder`** (experimental) with `client.WithRecorder` keeps the last traffic of running clients in memory, and gives the report of package `capture` for it at any time. It needs no rights, works with TLS, MQTT and a serial line, and never makes the connection wait for a report. It counts the frames that it had to drop, and the names of variables stay when older frames are gone.
- `Recorder.WriteTo` writes a pcapng file for Wireshark. Only this file has the values that were read and written, also with TLS: treat it as you treat them. It says that it is reconstructed from the frames of a client, and is no recording of a network.
- `Quality.Complete` tells whether anything is known to be missing in a recording, and `Recording.Reconstructed` whether its times are those in a program and not on a network.

---

## v0.26.0

**Date:** 2026-12-28
**Previous release:** v0.25.0

### Added

- **Package `capture`** (experimental) explains a recording of ADS traffic: each request with its answer, response time and error, the name of the symbol behind a handle, the parts of sum commands, the subscriptions, and the statistics of each client and device. It says what is missing in the recording, and which packets have a login, whose content it never returns. Its counts were compared with Wireshark for every recording in the tests, among them those of TwinCAT 2 and 3 devices.

---

## v0.25.0

**Date:** 2026-12-28
**Previous release:** v0.24.0

### Added

- **`client.NC` and `client.Axis`** (experimental) read the axes of the NC: what they are, where they are, how far they are behind, and what they are ready for. `Axis.WatchState` subscribes to that, and `Axis.Reset` and `Axis.Stop` do what they say. No function moves an axis, for the reasons in [ADR 0018](docs/adr/0018-nc-axes.md). `server.ServeNC` and `SetAxis` are the other side. All of it is written from the documentation of Beckhoff and tested with itself: no other implementation has it, and **no TwinCAT device was asked**.
- **`server.ServeJSON`** takes the requests of the JSON data interface and of the JSON document, for the application to answer.
- A `server.PeerConn` can have shorter frames than the server otherwise has, with a method `MaxData() int`. An answer or a sample that does not fit becomes an error for that client, and the others have the whole device. A transport such as a serial line needs it.

### Fixed

- With a `Limits.FrameData` below 4 KiB, the client could not read a symbol by name, nor the route table: it asked for more than it allows itself to receive. It now asks for what fits.

### Changed

- A `server.Router` tells the programs on its machine that it stops, as the router of TwinCAT was seen to do. They get `ErrRouterStopped` instead of a lost connection. A program that does not read holds up `Close` for a second at most.

---

## v0.24.0

**Date:** 2026-12-28
**Previous release:** v0.23.0

### Added

- **Package `bootproject`** (experimental) keeps the boot project of a device in a ZIP with a manifest and SHA-256 checksums, compares it with another one or with a device, and puts it back, as [ADR 0017](docs/adr/0017-boot-project-archives.md) describes it. A restore checks all files before the first change, hands over those that it is about to replace, and says for each whether it was written, not written, not sent, or is unknown. It deletes nothing and never starts or stops TwinCAT. A directory that the device does not have stops it, because no request that makes one is published. Tested with the server here only, and **not with a TwinCAT device**.
- **`server.Symbol.Flags`** has the task context of a symbol, and that it is static or not restored by a reset. `Server.AddSymbols` takes them from a description. A client can subscribe "in the context" of that task: transmission modes 5 and 6, and 16 to 31 with the number of the task. The server has no tasks and samples as always.
- **`server.ServeSystemState`** gives clients the state of the system service, with the index that changes when TwinCAT starts, and whether the controller is redundant. A program that watches for a restart can be tested with it.
- **`client.Device.SwitchRoute`** enables or disables a route over MQTT of a TwinCAT device, for good or until its restart, as Beckhoff documents it. `server.RouteService.Switch` is the other side. The server was tested with aioads, a client by others, which is now in the interop tests over TCP too. No server by others has the service, so `SwitchRoute` was tested with the server here only, and **neither with a TwinCAT device**.

---

## v0.23.0

**Date:** 2026-12-28
**Previous release:** v0.22.1

### Added

- **`server.SetPointer`** makes a pointer or a reference point to a symbol. A client then reaches the target as `Main.p^`, and by the name of a reference, with the type and size of the target. Tested with the clients of .NET and ads-client.
- **`client.ReadMembers`** reads a structure with a `VARIANT` in it, as the .NET client does: each has a name of its own. The limits of the client are for all of it together. `adscodec.Types.DecodeParts` is the conversion below it.
- `server.SetVariant` also takes a member of a structure that is a `VARIANT`, as `Main.data.value`.
- **`server.Router.Forward`** (experimental) lets several clients share one connection to a device on another machine, as [ADR 0015](docs/adr/0015-forwarding.md) describes it. A rule names the clients, the ports, and whether they may only observe or do everything. Handles belong to the client that got them, nothing is repeated, and a request whose outcome is not known gets no answer. A first sample that the device sends before the answer to its subscription waits for that answer. Read [SECURITY.md](SECURITY.md#forwarding) first. Tested with the clients and servers of ads-interop, plain and with Secure ADS. **Not with a TwinCAT device.**
- **`server.WithPeer`** and `server.PeerConn` let a client in that has no IP address, by the NetID that its listener vouches for. The new module [adsmqtt](https://github.com/otfabric/go-ads/blob/v0.23.0/adsmqtt/README.md) for ADS over MQTT needs it, and has a version and release notes of its own. go-ads itself still has no dependencies.
- **A sample that arrives before the answer to its subscription is no longer lost.** Beckhoff's .NET server over MQTT sends them in this order, and a subscription on change then never had its first value. The client keeps such samples, 1 MiB at most, until the answer tells whose they are. It keeps none with a number that the connection had before, because that can be a late one of another variable.
- `adscodec.CodeHostUnreachable` (0x1B), and the events `DeviceConnected`, `DeviceLost`, `ForwardRefused` and `ChangeUnknown`.

### Fixed

- A server that ends right after it refused a connection still reports `ConnectionRefused`. The event could be lost.
- `server.Registration.Err` returns `ErrClosed` after `Server.Close` also when the router has taken the port back in that moment. It could be an internal reason.
- `adscodec.Types.IsVariant` is false for an array of `VARIANT`s: each element is one, and the array is not. Before, `server.SetVariant` accepted the array itself and gave it one value, and `client.ReadVariant` asked the device for that.
- `Serve` takes a listener of any type. One that Go cannot compare, such as a structure with a function in it, made it panic.

---

## v0.22.1

**Date:** 2026-12-28
**Previous release:** v0.22.0

One correction to the restore of snapshots. No API change.

### Fixed

- **`snapshot.RestoreOptions.ByAddress` allows writes to addresses, and does not choose them.** In v0.22.0 it wrote to addresses also when the device has handles, which gave up the protection from an online change without need. Handles come first now. Addresses are used only when the device answers for every variable that it does not have the service for handles. After a refused access or any other error, nothing is written.
- With a device that has handles but no sum command for them, `Restore` asks for one handle after the other. Before, it failed.
- The `Detail` of a variable in the plan of the result says when it was reached by its address.

A device without any handles also has no counter of online changes that the client can read, so it needs `UndetectedOnlineChange` too.

---

## v0.22.0

**Date:** 2026-12-28
**Previous release:** v0.21.0

Persistent variables can be saved to a file, compared and restored. Functions that existed keep their signatures.

### Added

- **Package `snapshot`** (experimental), as [ADR 0014](docs/adr/0014-snapshots.md) describes it. `Take` reads the persistent variables of a device, `Diff` compares two files without a device, and `Validate` compares one with a device.
- **`Snapshot.Restore`** writes what differs. It checks everything first and writes nothing when one variable cannot be restored. Another AMS address, a PLC in Run, and a device that does not tell about online changes need a consent each. It writes by handle and not by address, unless the caller allows that (`ByAddress`). Before each request that writes, it reads the state and the revision of the program again, also with single requests.
- A restore needs a function that keeps the values it replaces: there is no undo. The result tells an acknowledged write from a value that was read back, and only both together are a success.
- `adscodec.Types.Children`, `CheckBytes` and `StringEncoding`, `client.Types.Table`, and `client.Device.SumReadParts` and `SumWriteParts`, which tell how the client splits a long sum command.

### Fixed

- `Device.SumWrite`, and with it `SumWriteHandles` and `WriteAll`, match `ErrOutcomeUnknown` when a router answers that the device did not. Before, only `SumWriteAll` and single requests did.

It was tested against our own server, with the connection cut at each request of a restore, and against Beckhoff's .NET server. **Not with a TwinCAT device.**

---

## v0.21.0

**Date:** 2026-12-28
**Previous release:** v0.20.0

A server can be made from the description of a real program, and does more by itself for which it needed handlers of the application.

### Breaking

- **A symbol that is a part of another one has its bytes there**: with `Main.motor` and `Main.motor.speed`, a write to one changes both, as in a PLC, and each client that subscribed gets it. Before, `AddSymbol` gave the second one bytes of its own. It is now refused when its type or size is not that of the member, when the type of the structure has no such member or is not described, and when the structure comes after its member. `AddSymbols` takes both in any order.
- The innermost symbol says whether clients can write a byte. A read-only member stops a write to its structure as a whole, and a member can be writable in a structure that is not.
- A name with a method stands for the same instance for good. A call with an old handle never gets 0x711 for another one.

### Added, in the server

- **`Server.AddSymbols`** adds the symbols of a `.tmc` file or of the symbol table of another device, all or none. Beckhoff's .NET client and ads-client list, read and write the symbols of a server made from the file of a TwinCAT project.
- **`Server.Publish`** gives a value to clients that subscribe to an address in an index group of the application. Such a subscription was refused before.
- **`Server.ServeRoutes`** serves the route table over ADS with functions of yours: list, add and remove. It does not change who may connect.
- **`Symbol.Persistent`** says that a value outlives a restart.
- `discovery.Info` has `FQDN`, `Description` and `Fingerprint`, which the `Responder` sends. Nothing proves a fingerprint that came in a datagram.

### Added, in the client

- **`Device.SumWriteAll`** writes any number of items, in as many commands as they need. It sends nothing twice, and stops after a command that fails as a whole. Some items can be written when others are not: the error has what is known about each.
- `adscodec.TransCyclicContext`: a subscription in the context of a task by its number. `adscodec.ParseRouteName`.

### Evidence

- The value behind a reference is read and written by the name of the reference, and that behind a pointer with `^`. Both have tests now. The upstream tests of ads-client expect the same of a PLC.

---

## v0.20.0

**Date:** 2026-12-28
**Previous release:** v0.19.1

The services of TwinCAT besides the PLC, for the client and the server: the registry, licences, load, logger, router, I/O devices, EtherCAT, and the hardware diagnosis of industrial PCs. All of it is **experimental**. Beckhoff documents a part of the requests; the others come from the source of AdsLib and other projects, some from one only. [docs/STANDARDS.md](docs/STANDARDS.md#services-of-the-system) says which. No TwinCAT device was tested.

Beckhoff's own command-line program for AdsLib, `adstool`, uses the registry, licences, latency, shared cores, PCI search, EtherCAT and program start of the server, and ads-async its logger. [INTEROPERABILITY.md](INTEROPERABILITY.md#services-of-the-system) has what was compared. The client side, and the services that these two do not use, are tested with this module's own server and with recorded answers only.

### Added, in the client

- **System service**: name, platform, project and version (`HostName`, `Platform`, `Project`, `ProductVersion`), the clock (`Time`, `LocalTime`, `SetTime`), the registry (`Registry`), `StartProgram`, `ShutDown`, `SetSharedCores`, and the hardware diagnosis (`Diagnosis`).
- The clock of the device is known from one source only, tcads-rs. No independent program was tested with it, in either direction: the evidence is this module against itself.
- **`Client.Realtime`, `Client.Task`**: load, latency and settings of the real-time system, and the counters of a task.
- **`Client.RouterService`, `Client.Licenses`**: memory and ports of the router, a search for PCI devices, licences.
- **`Client.Log`**: the messages of the logger as they come, and lines of your own.
- **`Client.IO`, `Client.EtherCATMaster`**: the I/O devices, an EtherCAT master with its slaves, frame counters, clocks and raw commands, and the objects (CoE) and drive parameters (SoE) of a slave.
- What ends or stops the whole device or bus, starts a program or deletes a key is refused with `ErrNotConfirmed` unless the call has `Confirm: true`. That holds for starting a program, setting the clock, shutting down, shared cores, the state of an EtherCAT master, deleting a registry key, and an EtherCAT command that writes. Nothing is repeated.

### Added, in the server

- **`ServeComputer`, `ServeRegistry`, `ServeRealtime`, `ServeTask`, `ServeRouterInfo`, `ServeLicenses`, `ServeLog`, `ServeIO`, `ServeEtherCAT`, `ServeMailbox`** give clients the same services. A server has none of them unless the application asks for it, and changes are enabled apart from reads. A request only calls the functions that the application gives: nothing in go-ads starts a program, shuts a computer down or touches its registry.

### Fixed

- **`Server.Register` for a server that is closed, belongs to a `Router` or has no room** took the port of the AMS router and gave it back, and the next registration of that port could be refused. It does not ask for the port any more.
- **A router that answers for a silent device, in more places.** v0.19.1 made 0x719, 0x745, 10053, 10054 and 10060 an `ErrOutcomeUnknown` for writes and subscriptions. The same now holds when a symbol handle is asked for, when a file or a listing is opened, and for `Session.Restart`. For a handle, `ErrNoHandle` does not come with these codes any more, because the device may have made one.

---

## v0.19.1

**Date:** 2026-12-27
**Previous release:** v0.19.0

Corrections for what happens when a router says that the device did not answer.

### Fixed

- **Single requests that change the device stop when a router says that the device did not answer.** With 0x719, 0x745, 10053, 10054 or 10060 as the answer to a write, v0.19.0 took it for a refusal, and sent the writes behind it. Now the item has `ErrOutcomeUnknown` together with the code, and those after it `ErrSkipped`, as after a timeout in the client. `SumRead` and the other reads are as before: the code is the result of that item.
- **Adding a subscription does the same.** With one of these codes the device can have the subscription. `Subscribe` and `SumSubscribe` now return `ErrOutcomeUnknown` together with the code, `SumSubscribe` with single requests adds none after it, and `Shutdown` reports that a device may have kept one. v0.19.0 took the code for a refusal in all three.

---

## v0.19.0

**Date:** 2026-12-27
**Previous release:** v0.18.0

Symbols, types, method calls, sum commands and notifications: what the other implementations can do with them, in the client and in the server. What the evidence does not allow is in section 3 of [docs/GAP-ANALYSIS.md](docs/GAP-ANALYSIS.md). It was tested with software of Beckhoff and other implementations, and not with TwinCAT.

### Breaking

| Before | Now |
|---|---|
| `MethodCodec.EncodeResult(returned, outputs)`, `DecodeResult(b)` | `EncodeResult(inputs, returned, outputs)`, `DecodeResult(inputs, b)`: the inputs can hold the length of a result. Pass the encoded inputs, or nil for a method where `Counted` is false |
| An `EnumValue` can be compared with `==` | It has attributes now. Compare name and value |
| A handler for index group 0x4020, 0x4021 or 0x4025 | The server answers these itself. Use `Server.AddArea` |

### Added

- **Many subscriptions at once.** `Device.SumSubscribe` and `Device.SumUnsubscribe` add and remove up to 500 with one command (0xF085, 0xF086), each with a result of its own. The server answers both. Beckhoff's documents leave the format open in two places, where this follows what the .NET client and ads-rs do. No TwinCAT was asked.
- **Devices without sum commands.** With `client.WithSingleRequests`, every function that takes a sum command sends a request for each item instead: `SumRead`, `SumOpen`, `ReadMany`, `WriteAll`, `SumSubscribe` and the others. It is never done without the option. A write that stops in the middle says for each item whether it is done, refused, unknown or skipped (`client.ErrSkipped`), and sends nothing twice. After an answer that the program changed, no other write follows. Tested with Beckhoff's .NET server, which has no sum commands.
- **Older devices.** `Device.Symbols` works on a device that has only 0xF00C for the size of its table, and `Device.Symbol`, `Open` and `SumOpen` find the place of a symbol where a device has only 0xF007: without its type, so that only its bytes can be read and written. When a device tells only the place of a structure, its members are not read or written as values, since one of them can be an address. `adscodec.Types.TypeOf` knows thirteen more names that older devices have for elementary types, such as `UINT32`. No such device was asked.
- **The end of the entries.** `Symbol.ExtendedFlags` and `Symbol.Context`, `DataType.ExtendedFlags` and `DataType.Targets`, and the comment and the attributes of each `EnumValue` are read and written, as ads-client reads them. A symbol whose extended flags say that it is a pointer is not written as a value, and neither is one whose extended flags cannot be read. No recording of a device has these fields.
- **Unions, members and pointers.** A union is written through a member that fills it. `client.WriteMembers` writes a structure or a function block member by member, and `client.WritePointer` an address, which nothing else does.
- **`VARIANT`.** `client.ReadVariant` and `WriteVariant`, `Server.SetVariant` and `Variant`: the value with its type. Beckhoff does not describe the bytes. They were seen with its .NET client.
- **Properties, oversampling arrays, and arrays whose length another variable has.** `Server.HandleSymbol` adds a symbol whose value the application gives. `client.SizedElements` names the elements that are in use.
- **Memory and process image by address.** `Device.ReadAddress("%MW10")`, `WriteAddress` and `AreaSize`, `Server.AddArea`, `ValueAt` and `SetValueAt`, `adscodec.ParseAddress`. Single bits work by address and by name, in the client and the server.
- **Method calls** with arrays, with `VAR_IN_OUT`, and with a pointer to bytes whose length an input gives.
- **JSON, experimental.** `Device.JSON` sends a request to the JSON data interface, and `Device.JSONDocument`, `SetJSONDocument`, `DeleteJSONDocument` and `ClearJSONDocument` use the JSON document of a device. No other implementation has these, and only our own tests cover them.
- **The server answers a sum read without results** (0xF080 with the index offset 0). The client does not offer it, since nothing tells which item failed.
- Return codes 0x721 and 0x722.

### Changed

- The symbols of a server can have 512 MiB together, where it was 2 GiB: every bit of them has an address now.

---

## v0.18.0

**Date:** 2026-12-27
**Previous release:** v0.17.1

Programs on the machine of a router, a device that restarts, and the first route. All of it is new and **experimental**: it was tested with software of Beckhoff and other implementations, and not with TwinCAT.

### Breaking

| Before | Now |
|---|---|
| `adscodec.SystemState.Flags` is a `uint16` | An `adscodec.SystemFlags`: convert it, or use `Names` and `Starts` |
| `adscodec.RouteEntry.Flags` and `RouteFlagTemporary` are a `uint32` | An `adscodec.RouteFlags`, with `Names` |

Of the known users, adsctl prints both flags and needs a conversion there. A constant without a type compiles as before.

The server also behaves differently in two cases:

- Handles, subscriptions and open files belong to the AMS address of a client, and no more to its connection. Clients that share a connection, as behind a router, cannot use or release those of each other. A client that changes its address in one connection loses sight of its handles.
- `server.Limits.Clients` is new: 1024 addresses that use a device, and a quarter of them on one connection. One that holds nothing makes room for the next.

### Added

- **A program next to a router.** `client.WithRegistration` with `client.LocalRouterAddress` gets a port from the AMS router of the same machine, over TCP or a Unix socket, and needs no route. `Server.Register` serves there. `Router.ServeLocal` is such a router for the programs of a machine. At a program, an address belongs to one connection until that one ends: a second connection with the same address gets 0x708, and one that has used its share of addresses 0x70A.
- **Restarts.** `Session.WatchRestarts` notices that TwinCAT started again while the connection stayed, as behind a gateway. Every handle, type table, subscription and open file of that device then gives `client.ErrRestarted` before anything is sent, and requests on their way end as outcome unknown. Only subscriptions of a session come back, with a gap. `Session.Restart` asks for a restart once, and waits for it.
- **The first route with Secure ADS.** `client.RegisterSecure` sends a user and a password after the certificate of the device matched a fingerprint. A server decides with `secure.Server.Login`. No independent server that accepts a login is known, so the client was tested with the server here only. The server was tested with AdsLib and Beckhoff's .NET router.
- **Connect with an address.** The new package `connect` asks for the NetID, connects and reads the state. It adds a route only when you give one, and its error says what failed and what is known about the route.
- `client.WithPruning` deletes notifications of an earlier connection. It is off by default, and only for the sole user of an AMS address.
- `Server.Clients` and `Router.Clients` list who holds what, and `ReleaseClient` ends what one client has.
- `discovery.Device` has the description and the full host name, when the device sends them.
- Counters `pruned` and `pruneFailed` of the client and `unrouted` of the server, and the events `ProgramRegistered`, `ProgramRefused`, `ClientEnded` and `RouteAdded`.

[ADR 0012](docs/adr/0012-routes-and-connections.md) has the reasons, and [LIMITATIONS.md](LIMITATIONS.md) what is not known.

---

## v0.17.1

**Date:** 2026-12-27
**Previous release:** v0.17.0

Three corrections of the API for Go types and many variables, new in v0.17.0. **Update from v0.17.0**: `ReadMany` could return zeros as values.

### Fixed

- **`ReadMany` could report values that were never read.** When one variable failed and the PLC program changed during the read, it returned an `*ItemsError` with only the first error, and zero for every other variable without one. It now returns no values and an error for all. Such an error of `ReadAll` and `WriteMany` no longer matches `*ItemsError` either, which means that the others were done; `errors.Is` still finds the causes. `ReadAll` never changed a destination in that case.
- **`ReadMany`, `WriteMany` and `OpenMany` could leave a handle open** on the device until the connection ended: when a variable failed and then a request about another one failed too. Every handle is now released once.
- When the device says, as such a handle is released, that the program changed, the types are stale, as after every other request.
- **A Go type is held to `TypeLimits` as `Types.Decode` is.** `Bind` did not count bytes that several members share, so a table of the device could make a value take more memory than `Bytes` allows. Together with a field of type `any`, both limits were counted for that field alone. `Bind`, or `Decode` for a field of type `any`, now fails with `ErrTypeLimit` where `Types.Decode` does.

---

## v0.17.0

**Date:** 2026-12-27
**Previous release:** v0.16.0

Values of the PLC as Go types, checked against the type table before anything is read or written, and many variables in one call.

```go
type Motor struct {
	Speed float64
	On    bool `ads:"bEnabled"`
}
motor, err := client.Read[Motor](ctx, plc, "Main.motor")
speeds, err := client.ReadMany[float64](ctx, types, []string{"Main.a.speed", "Main.b.speed"})
```

### Breaking

One generic API replaces the untyped functions of `client`. With `any` as the type, values, checks and errors are the same as before.

| Before | Now |
|---|---|
| `d.ReadValue(ctx, name)` | `client.Read[any](ctx, d, name)` |
| `d.WriteValue(ctx, name, v)` | `client.Write[any](ctx, d, name, v)` |
| `d.ReadTyped(ctx, types, name)` | `client.Read[any](ctx, types, name)` |
| `d.WriteTyped(ctx, types, name, v)` | `client.Write[any](ctx, types, name, v)` |
| `d.OpenTyped(ctx, types, name)` | `client.Open[any](ctx, types, name)` |
| `*client.TypedHandle` | `*client.Variable[any]` |

- `client.Read` and `client.Write` with a `Device` read the type table when the symbol needs it. `ReadValue` returned `adscodec.ErrUnsupportedType` for a structure.
- Better than `any` is the type itself: `client.Read[int16]`. A type that cannot hold every value of the symbol is refused with `adscodec.ErrMapping`.

### Added

- `client.Read`, `Write` and `Open` with structs, arrays, slices, strings, times and named types. Fields are matched by name or by the tag `ads:"name"`, never by their place in memory. The error names each field or member that does not fit. A struct with `ads:",partial"` can leave members out, and can then be read only.
- `client.ReadMany`, `WriteMany`, `OpenMany` and `CloseMany` for many names, `ReadAll` and `WriteAll` for open variables of different types. They use sum commands and one check of the program for all, and `ItemsError` has an error for each variable. A write that does not fit one command is refused as a whole.
- `client.Elements` for a part of an array. Some members of a structure are written with `WriteMany`, and the others are not touched.
- `Variable.Subscribe` gives converted values, and `Variable.ReadInto` uses the memory of a value again.
- `Types.Find` finds symbols, members and elements by a pattern such as `Main.*.speed`.
- `Device.OpenHandle` gets the handle, the size and the type of a symbol with one request.
- `adscodec.Bind` converts between bytes and Go types without a connection.

### Changed

- A structure is decoded into a struct without an allocation when its texts did not change. In the benchmark that takes 0.2 µs, and 3 µs with 22 allocations into a map.

### Fixed

- The server answers a request for a handle that has room for more with the size and the type too. ads-client asks that way each time, and could not open a handle.

### Not included

- The symbol and type tables in parts. What the offset means is known from one implementation only.
- Single requests in place of sum commands, for a device without them. They come in v0.19.0, and only when the caller asks for them.

---

## v0.16.0

**Date:** 2026-12-27
**Previous release:** v0.15.0

Texts of a PLC program in UTF-8, names in Windows-1252, and the state of a device by notification.

### Added

- `Device.SubscribeState` calls a function with the state of a device: the one of now, and each change, such as from Run to Stop. The server has it too, for each `Server.SetState`. It was not tested with a TwinCAT device or with another implementation.
- `client.WithUTF8Strings`, for a device whose program has UTF-8 in every `STRING` and that does not say so. `server.WithUTF8Strings` and `server.WithUTF8Names` for the server.
- `adscodec.CodePage` reads and writes the symbol and type tables in the code page of a device: Windows-1252, UTF-8 or ASCII. `Types.WithUnknownStrings` is a table for a program that does not tell how it stores a `STRING`.
- `adscodec.UploadInfo` has the number of invalid dynamic symbols, the code page and the flags of the device.
- Each return code in Beckhoff's list has a text.

### Changed

- **A device that refuses to say how it stores text (0x704) is no longer taken for one with Latin-1.** A `STRING` that is not ASCII is then neither read nor written: `adscodec.ErrUnsupportedType`. Set `client.WithUTF8Strings` if you know that it is UTF-8, or read and write the bytes with a `Handle`. Numbers are not affected.
- With a code page other than 1252 and 65001, a character that is not ASCII is read as U+FFFD, and a name with one is not sent. It was taken for Latin-1.
- `Types.Decode` and `Types.Encode` of the table of `Device.ElementaryTypes` refuse a `STRING` that is not ASCII. Values of a symbol are not affected.
- The server takes names with all characters of Windows-1252. It took those of Latin-1 only.

### Fixed

- **A `STRING` of a PLC project with the setting "UTF8 Encoding for STRING" was read and written as Latin-1**, without an error: `é` became `Ã©`. TwinCAT reports the setting from 3.1.4026 on, and the client uses it now. It asks when the first `STRING` is opened, and again when the program changed.
- Names, comments and attributes are read in the code page that the device reports, and names are sent in it: UTF-8 with 65001, and Windows-1252 with 1252. `€` in a comment was a control character.

### Tests

- Clients of Beckhoff's .NET package, AdsLib, ads-client and pyads take several samples from each frame of the server. Six clients at the same time leave nothing behind in it.

---

## v0.15.0

**Date:** 2026-12-27
**Previous release:** v0.14.0

Secure ADS: ADS over TLS, with certificates on both sides. It is **experimental**. It was tested with Beckhoff's .NET router and AdsLib, and with no TwinCAT router, and is not ready for production. The API has additions only.

**A TwinCAT 3.1.4026 router with its default settings cannot be reached.** It offers TLS 1.2 with cipher suites that Go does not have. Set it to TLS 1.3, as [LIMITATIONS.md](LIMITATIONS.md#secure-ads) shows.

### Added

- `client.WithTLS` and `server.WithTLS`, and the package `secure` with their settings. Each side verifies the other one by the fingerprint of its certificate or by a CA. Nothing turns that off, and nothing falls back to plain ADS. [SECURITY.md](SECURITY.md#secure-ads) says what it protects.
- `Client.Secure`: what is known about the router at the other end.
- A server ties each AMS NetID to a certificate, and still needs a route for it. `server.Limits.Handshakes` bounds the handshakes at the same time.
- Everything else works over TLS as it does without it: symbols, types, notifications, sessions, method calls and files.

### Fixed

- `client.Dial` takes an IPv6 address in brackets without a port, such as `[2001:db8::1]`.
- The server gives the memory of a request back before the client can see the answer. A client that sent its next request at once could be told that there is no memory (`0x70A`) when `Limits.Memory` was nearly used up.

### Not included

- Pre-shared keys, a login, and the request for a route in the handshake.

---

## v0.14.0

**Date:** 2026-12-27
**Previous release:** v0.13.0

### Added

- Traffic that others recorded from Beckhoff devices is decoded and replayed against the client and the server, in the tests: [testdata/captures](testdata/captures/README.md) has the sources, what they cover and what they do not. A recording is no test with a device.
- `adscodec.Types.TypeOf`: the type of a symbol, by the name that `Decode` and `Encode` take. It needs the whole type table of the device.

### Fixed

- `INT` variables of TwinCAT 2 can be read, written and subscribed to with their type. TwinCAT 2.11 names the type `INT16` in its symbol table, which was refused as unknown. A PLC program can have a type of its own with that name, so `Device.ReadValue` and `Device.WriteValue` ask the device for it first, with one more request for such a variable. When the device does not tell, they fail and write nothing.

---

## v0.13.0

**Date:** 2026-12-27
**Previous release:** v0.12.0

Files of a TwinCAT device, and its system service. Files are **experimental**: Beckhoff publishes what these functions do and most of the numbers, but not the bytes, which come from the source of AdsLib and ads-rs. No TwinCAT device was tested. The API has additions only.

### Added

- `Client.SystemService` with the state of the system service (`State`), the target description (`TargetDescription`), and the files of the device (`Files`, `BootFiles`).
- `Files.ReadFile`, `WriteFile`, `AppendFile`, `DeleteFile`, `RenameFile`, `List` and `Stat`.
  - `WriteFile` writes a temporary file, reads it back, compares the SHA-256, and then renames it. The old file is not opened for writing and never deleted first. It is a verified upload in steps, not an atomic replacement.
  - Nothing is replaced without `Overwrite`, and a directory is never deleted. No option turns these checks off. `VerifySizeOnly` and `AllowGrowing` are weaker, and have to be chosen.
  - `FileReport` keeps apart what was sent, acknowledged and verified. After an error, `FileError.Report.Target` is unchanged, changed or unknown. An ADS error alone does not prove that a file is unchanged. Nothing is repeated.
- `Server.ServeFiles` gives clients the files of a directory, with separate permissions to write and to delete, and limits for open files, listings and bytes. A new call closes what clients have open. A file with more than one name can only be read. No path leads out of the directory. A rename without the flag to overwrite cannot replace a file.
- `adscodec` has the requests and answers of these services, and `CodeExists` (0x70F).
- `client.Limits` has `FileBlock`, `FileBytes` and `FileEntries`.

Seek, text mode, directories, the time of the device, the registry and starting programs are not included, see [ADR 0009](docs/adr/0009-files-and-system-service.md).

---

## v0.12.0

**Date:** 2026-12-26
**Previous release:** v0.11.1

Hardening of the session that reconnects. The API has additions only. No TwinCAT device was tested.

### Added

- `SessionStats.Total` adds up the counters of every connection of a session, also of one that ended before the application saw it. What is in use now, such as requests that wait and memory, is that of the connections there are.
- `SessionSubscription.Stats` has the samples, gaps and losses of a subscription over all connections, and how often it was made.

### Changed

- [ROADMAP.md](docs/ROADMAP.md): file access and the system service move to v0.13.0, and Secure ADS to v0.14.0.
- A `Session` keeps a connection only after a valid answer to a request: invoke ID, command and source have to match, and a success has to have the size that Beckhoff specifies for the answer to that command. An error of the router or the device is a valid answer. An answer that comes after its request ended counts too. Before, any frame that was marked as an answer was enough, so a peer that sent only wrong ones kept the session from trying another connection.

---

## v0.11.1

**Date:** 2026-12-26
**Previous release:** v0.11.0

No TwinCAT device was tested.

### Fixed

- `Session.WaitClient` returns `ErrClosed` when `Close` comes while there is no connection, as documented. It waited until its context ended.

### Documentation

- The [roadmap](docs/ROADMAP.md#evidence) no longer makes a test with a TwinCAT device a condition for v1.0.0. TwinCAT devices stay an unverified environment, and method calls, transactions and Secure ADS stay experimental.

---

## v0.11.0

**Date:** 2026-12-26
**Previous release:** v0.10.0

Several devices behind one address, and a session that reconnects ([ADR 0008](docs/adr/0008-router-and-reconnection.md)). No TwinCAT device was tested.

### Added

- `client.DialSession` and `client.Session`. A session makes one client after the other for one address, and waits longer after each attempt that fails. **It repeats nothing**: a request that was in flight ends with `ErrOutcomeUnknown`, and handles and types belong to one connection.
- `Session.Subscribe` subscribes to a symbol by name and does it again after each loss. The handler gets a `Gap` first, with the time and the reason: samples may be missing. When the symbol has another type or size by then, or anything inside its type has changed, the subscription ends with `ErrStaleTypes`. It ends as well when the device does not describe the type completely, such as an enumeration without an entry: neither the revision of the program nor a data type ID is proof.
- A session gives up a connection on which nothing was answered within the request timeout after the first request was sent. The .NET server now and then leaves a new connection without answers.
- `server.Router` has several devices behind one address, each a `server.Server`. They share its routes and limits. A request for a port without a device gets 0x6, for an unknown NetID 0x7. It does not forward to other machines, and does not register with a TwinCAT router.
- `Router.Remove` ends the subscriptions at a device with the one sample without data that Beckhoff describes. The numbers of handles go on for the connection, so an old handle does not mean a symbol of the device that comes next. A number is used again only after the 32-bit count has gone round, which takes 2^32 handles on one connection.
- `server.Event.Target`: the device of the event.
- `client.ErrInvalidated`, `server.ErrDevice`.

---

## v0.10.0

**Date:** 2026-12-26
**Previous release:** v0.9.0

More sum commands and notifications, dates and times, and requests by name. No TwinCAT device was tested.

### Breaking

- **Dates and times are no numbers any more.** `TIME`, `LTIME`, `TIME_OF_DAY` and `LTIME_OF_DAY` are read as `time.Duration`; `DATE`, `DATE_AND_TIME`, `LDATE` and `LDATE_AND_TIME` as `time.Time`. ADS sends no time zone: the `time.Time` is in UTC and shows the clock of the device. A write takes these types, and numbers as before. It fails with `adscodec.ErrValue` when the type cannot hold the value exactly, such as half a millisecond in a `TIME`. Migrate code that expects a `uint64`, also in structures and arrays. What does not fit is still given as its number: an `LTIME` of more than 292 years, a time of day of 24 hours or more, a `DATE` that is not at midnight, and an `LDATE` or `LDT` after 2262, for which the pages of Beckhoff have two ranges.
- `Append` of `adscodec.DataType` and `Symbol` writes the GUID, when it is not zero.
- The server collects samples for the maximum delay that a client asks for, up to 4 KiB in a frame. It sent each at once before.

### Added

- `client.Device.SumReadEx` and `SumReadEx2` (0xF083, 0xF084): sum reads that tell how many bytes the device had for each item. The server answers both, so the sum read of the ads crate works with it. No independent server has 0xF084.
- `client.Device.SumReadAll` reads a list of any length, in as many commands as it needs. The values are then not from one moment. Writes are not divided, since a part of them could succeed.
- `client.Device.ReadByName` reads a symbol in one request, and `Device.Type` reads one entry of the type table.
- The server puts several samples in one notification, and sends notifications of the symbol version (0xF008). PLC4X needs those to use the symbol table.
- `adscodec.GUID`, in `DataType.GUID` and `Symbol.TypeGUID`.
- `adscodec.TransCyclicInContext` and `TransOnChangeInContext`. The server refuses these modes, and no device was asked.
- `adscodec.GroupSumReadEx`, `GroupSumReadEx2` and the functions for their answers.

### Changed

- `server.Stats` counts frames in `Notifications` and samples in `Delayed`.

---

## v0.9.0

**Date:** 2026-12-26
**Previous release:** v0.8.0

Correct values and an orderly end: the encoding of strings, subranges, inherited members, and program changes that could be missed. No TwinCAT device was tested.

### Breaking

- **A write of a number outside the bounds of a subrange fails** with `adscodec.ErrValue`: 6 for an `INT (1..5)` was written before. When the bounds in the name of the type are not numbers, the write fails with `adscodec.ErrUnsupportedType`.
- **A `STRING` with the attribute `TcEncoding := 'UTF-8'` is read and written as UTF-8.** It was Latin-1 before, so "é" was written as one byte that is no valid UTF-8, and read as two characters. Text that is not ASCII is an error when the encoding is not clear, or when it is not valid UTF-8. To convert the bytes of a symbol yourself, use `TypedHandle.Decode` or `adscodec.Types.DecodeSymbol` in place of `Types.Decode`, which knows only the type.
- **A value of a type that extends another one has the inherited members**, also when the device lists only its own. They were left out of a read without an error. A write needs them. When the table does not describe the type that is extended, both fail with `adscodec.ErrUnsupportedType`.
- **A program change makes every `client.Types` of the device stale that was read before**, whichever of them, or `Device.Revision`, found it.
- `adscodec.Symbol` has a new field with a slice, so `==` does not compile for it any more, and neither does a literal without field names. `adscodec.DataType` and `Parameter` have one too. For the same reason `==` does not compile for values of `client.Handle`, `TypedHandle` and `MethodHandle`; pointers to them, which the client returns, compare as before.
- `Append` of `adscodec.DataType` and `Symbol` writes the attributes, and fails for those that could not be read. `Symbol.Append` clears the flags of data that it does not write.

### Added

- `Client.Shutdown` ends all subscriptions, tells the device, and then closes the connection. An error means that a device may have kept one, also one for which `Subscribe` or `Unsubscribe` failed before. `Close` does not tell the device, and a device can keep the subscriptions of a connection that ended: Beckhoff's .NET server does. Use `Shutdown` where a program or a gateway ends or replaces a connection.
- `client.WithInputCheck` runs a check of the application on the encoded inputs of a method call, before it is sent. `client.Types.Method` describes a method if it can be called.
- `adscodec.Attribute`, and `Attributes` of `DataType`, `Symbol` and `Parameter`. `server.Symbol` has them as well, and `tmc` gives `TcEncoding`.
- `client.TypedHandle.Decode`, and `adscodec.Types.DecodeSymbol`.
- `adscodec.Types.Declaration` adds to a symbol what the structure or the array around it says.

### Fixed

- A type that extends another one is not written when the base is flagged as an address, or is a function block.
- A typed write to a member is refused when only the structure around it says that the member is an address. Opening a member or an element for that takes up to two requests more.

---

## v0.8.0

**Date:** 2026-12-26
**Previous release:** v0.7.0

Methods of PLC function blocks can be called: `Device.OpenMethod` and `Device.CallMethod`. **This is experimental.** Beckhoff does not publish the layout of a call. It was tested with Beckhoff's .NET packages and with ads-client, and not with a TwinCAT device.

A call runs code in the PLC, so read this first:

- **The error tells what is known about the call**, and matches exactly one of three: `client.ErrNotSent` when the method did not run, `client.ErrOutcomeUnknown` when it may have run, and `client.ErrMethodResultUnavailable` when the device answered with a success and the result cannot be returned. Any ADS error of the call itself is an unknown outcome.
- **A call is never repeated.**
- **A call is no transaction.** The method runs in the computing time left in a PLC cycle. That does not make it atomic, or keep other tasks from the same variables.
- **An online change can go unnoticed**, if it comes between the check before the call and the call. The method can then run with wrong inputs.

### Added

- `client.MethodHandle` with `Call`, `Method`, `Check`, `Types`, `Revision` and `Close`. `Call` takes every input by name. It compares the revision of the program before the call, and again before it converts the result.
- `client.AllowUndetectedOnlineChange`. A device without a counter of online changes, such as TwinCAT 2, needs it to open a method. Without it, opening fails with `client.ErrNoOnlineChangeDetection`.
- `server.Server.HandleMethod` for the methods that the types of a server list. A method without a handler is refused with 0x701. The size of the inputs, and the room for the result, are checked before the handler runs. The inputs are converted in the handler slot, and that memory counts against `Limits.Memory`. While a method has a handler, `AddTypes` and `AddSymbol` refuse what would change its address or its values.
- `adscodec.DataType.Methods`, `Types.Method`, and `Types.MethodCodec` with the conversion. A method with pointers, references, interfaces, `VAR_IN_OUT`, `TcRpcLengthIs`, or an array as a parameter or return value is refused before anything is called. So is one with a type that the table does not fully describe, or with a flag that is not known to be harmless.
- `adscodec.Types.EncodeSymbol` converts a value for a symbol and refuses one whose flags say that it is an address; `TypedHandle.Write` uses it. `Types.AddressFlags` and `SymbolFlagInterfacePointer` belong to it.
- `adscodec.MethodAddress` and `SplitMethodAddress` for the name `instance#method`. `#` in the name of an instance or a method is refused.

### Changed

- `adscodec.DataType.Append`, and with it `server.Server.AddTypes`, writes the methods of a type. They were left out before. `DataType` has a new field, so a literal without field names no longer compiles.
- `adscodec.Types.Encode` refuses a type or a member that the device flags as an address, such as an interface pointer with the type `ULINT`. `TypedHandle.Write` also refuses a symbol with such a flag. Before, only the name of a pointer was looked at.
- `server.Server` gives a symbol, and a member such as `Main.s.p`, the flags of an address when its type or anything on its path has one.
- `adscodec.DataType.Append`, and with it `server.Server.AddTypes`, fails for a type with a copy mask, extended flags or methods that could not be read. The flags were cleared before, which made such a type look like any other.
- `server.Server.AddTypes` refuses a type that would change the size, data type or flags of a symbol that was added before it, and an entry that describes an elementary type as something else. Add types before their symbols.
- `adscodec.Types.Encode` refuses an elementary type that the table describes as something else, such as a `ULINT` that is a pointer. `BOOL` as a `BYTE` is accepted: TwinCAT has it so. `Types.CheckElementary` reports such an entry.
- `server.Server.AddSymbol` refuses a name with `#`, and `AddTypes` a member with one.

### Fixed

- `server`: a subscription by handle read the table of handles without its lock, while a sum command in a handler slot could change it.

---

## v0.7.0

**Date:** 2026-12-25
**Previous release:** v0.6.0

Values are read and written only together with the types and the revision of the PLC program they are from. `Device.OpenTyped` opens a symbol that way, and `Handle` is for bytes. **There are breaking changes**, see below. This is still best effort: no transaction, and no protection against every online change.

### Breaking

- **`Handle` does not convert values any more.** `Handle.ReadTyped` and `Handle.WriteTyped` took any type table for a handle that was already open. `Handle.ReadValue` and `Handle.WriteValue` could write an integer to what had become a `REAL`. All four are removed. Open the symbol with its types instead:

  ```go
  // before
  h, err := plc.Open(ctx, "Main.motor")
  v, err := h.ReadTyped(ctx, types)

  // now
  h, err := plc.OpenTyped(ctx, types, "Main.motor")
  v, err := h.Read(ctx)

  // before
  h, err := plc.Open(ctx, "Main.counter")
  err = h.WriteValue(ctx, 1)

  // now: elementary types and strings do without the type table of the device
  types, err := plc.ElementaryTypes(ctx)
  h, err := plc.OpenTyped(ctx, types, "Main.counter")
  err = h.Write(ctx, 1)
  ```

- **`Device.ReadTyped`, `ReadValue` and `WriteValue` check the revision**, as `WriteTyped` does. When the program changed, they return `client.ErrStaleTypes`, and no value, or nothing is written.
- **They need a device that gives its symbol version.** With one that answers 0x701, 0x702 or 0x704 to that, `Device.ReadValue` and `Device.WriteValue` now fail. `Handle` with `adscodec.DecodeValue` and `adscodec.EncodeValue` works there, without protection.
- **A `client.Types` becomes stale for good** when anything that uses it finds that the program changed: `Types.Check` and every handle with it then fail with `client.ErrStaleTypes` and send nothing, also when the revision becomes the old one again. Read the types again.

### Added

- `Device.OpenTyped` and `client.TypedHandle`, with `Read`, `Write`, `Check`, `Symbol`, `Types`, `Revision` and `Close`. `Raw` gives the `Handle` below, for fast reads, notifications and sum commands.
- `OpenTyped` compares the revision before it opens the symbol and after it has read its entry, `Read` after it has read the bytes, and `Write` right before it writes. When opening fails, the handle is released. Nothing reads the types again, opens a symbol again or repeats a write.
- `Device.ElementaryTypes`: `Types` for elementary types and strings, without reading the type table of the device.

### Changed

- When the device answers 0x711, symbol version invalid, at any point of typed access, the error matches `client.ErrStaleTypes` too, besides the return code. When it refuses to release a handle that way after a read or a write that succeeded, the result stays, and the types are stale from then on. For a write that was sent, it does not match `client.ErrNotSent`.
- Typed access sends more requests. A check takes up to eight. `OpenTyped` makes two, each `Read` and `Write` one, and one access with a `Device` two.

Access to bytes, with `Handle`, the sum commands and index groups, is unchanged. So is the wire format.

### Limitations

- **An online change between the last check and the write is not noticed.** Only the PLC program could make both one step.
- A device without a counter of online changes, such as TwinCAT 2, does not tell about them, and nothing fails for that: `TypedHandle.Revision().HasOnlineChanges` is false then.
- `Handle`, the sum commands and `TypedHandle.Raw` do not check the revision.
- This was tested with simulated devices, and not on a TwinCAT device.

---

## v0.6.0

**Date:** 2026-12-25
**Previous release:** v0.5.0

`WriteTyped` now looks for an online change of a TwinCAT 3 program, and writes nothing with the types from before one it finds. This is detection as good as the device allows. It is no transaction, and no protection against every online change: see the limitations below. There is nothing to migrate.

### Added

- `client.Revision` tells one state of a PLC program from another. It has the symbol version, and two variables of TwinCAT 3: the count of online changes and the time the program was compiled. `Device.Revision` reads it, and `Types.Revision` is the one the type table was read with.
- `Revision.HasOnlineChanges` and `HasTimestamp` tell which of the variables the device has.
- `client.ErrProgramChanged`: the symbol version changed while the revision was read. `Types`, `Types.Check` and `WriteTyped` return it with `client.ErrStaleTypes`.

### Changed

- **`Types.Check` and `WriteTyped` compare the whole revision**, and not only the symbol version, which an online change does not change. After an online change they return `client.ErrStaleTypes`. `WriteTyped` has then written nothing: read the types again.
- `Types`, `Types.Check` and `WriteTyped` send more requests: for each check eight with TwinCAT 3 instead of one, and four on a device without these variables. They need one free symbol handle (`Limits.Handles`) while they run.
- When a device refuses access to one of the variables, refuses to release its handle, or does not answer, the revision is not known. `Types`, `Types.Check` and `WriteTyped` then fail, and nothing is written.

### Limitations

- A revision is a series of observations and not a snapshot. An online change after the counter was read and before the write is not noticed.
- On a device without the counter, such as TwinCAT 2, an online change is still not noticed. `Types.Revision().HasOnlineChanges` is false then.
- A `Handle` that was opened before the program changed does not go with a table read after it: open it again, or use `Device.WriteTyped`.
- This was tested with simulated devices, and not on a TwinCAT device.

---

## v0.5.0

**Date:** 2026-12-25
**Previous release:** v0.4.0

A fix for writes during an online change, and an error that tells why a symbol could not be opened. There is nothing to migrate.

### Fixed

- **A value could be written with the type a symbol had before an online change.** `Device.Open` read the type of the symbol first and got the handle after that. When the program changed in between and the symbol kept its size, the handle was valid and the type was not: a `DINT` could be written to what had become a `REAL`. `Open` now gets the handle first, as `SumOpen` does. This also concerns `WriteValue`, `WriteTyped`, `ReadValue` and `ReadTyped` of a `Device`. It was found with a simulated device, not on a TwinCAT device.
- An online change after `Open` is still not noticed by this module: the device has to refuse the handle.

### Added

- `client.ErrNoHandle` marks an error of `Open` and `SumOpen` that the device gave when it was asked for the handle, and not for the entry of the symbol. The return code says why. It is no proof that the device has no handles: [ERRORS.md](https://github.com/otfabric/go-ads/blob/v0.5.0/ERRORS.md) has the other reasons.

---

## v0.4.0

**Date:** 2026-12-25
**Previous release:** v0.3.2

Sum commands by symbol handle, types from `.tmc` files, and a fix in the server. There is nothing to migrate.

### Added

- `Device.SumOpen` gets handles for several symbols with two commands, and `Device.SumClose` releases them with one. The handles are ordinary `Handle` values, count against `Limits.Handles`, and each symbol has an error of its own.
- `Device.SumReadHandles` and `Device.SumWriteHandles` read and write open symbols with one command.
- Package `tmc` reads the types and symbols of a TwinCAT project from its `.tmc` file. `adscodec.NewTypes` takes the types, so a program can convert the values of a PLC without asking a device. The file does not tell whether a device runs that build, and the client still writes structures only with the types of the device.

### Fixed

- The server could refuse a request with `CodeBusy` although the client had the answer to the one before: it freed the slot of a handler at about the time it sent the answer. The slot is now free before the answer is sent.
- The answer to a handler that passed its time limit did not count against `server.Limits.Handlers`. A client that sends requests and reads no answers could so have more handlers called than the limit allows, until the frame timeout ended its connection. Every answer now keeps the slot of its handler until it is sent, so such a client can occupy as many slots as there are.
- A handler was cancelled late when such a client held up the answer about the timeout. It is now cancelled at its time limit.

### Why handles

`SumWrite` needs the index group and offset of a symbol. Those can belong to another symbol after an online change of the PLC program, and the write then changes the wrong one. A device can refuse a handle that became invalid, with `CodeSymbolVersionInvalid`. Use `SumWriteHandles` for symbols, and `SumWrite` for addresses that you mean as such.

### What this does not do

- A sum write is still not atomic: an item that is refused does not stop the others.
- A handle does not protect the layout of a structure. Read the type table again after an online change.
- Devices without sum commands answer with an error. There is no fallback to single requests.
- It was not tested on a TwinCAT device, and so not in an online change. Getting handles and writing with them was tested against the server of ads-rs, one command at a time ([INTEROPERABILITY.md](https://github.com/otfabric/go-ads/blob/v0.4.0/INTEROPERABILITY.md)).
- `tmc` was tested with files of public projects, not against the type table of a device with the same build. Types whose layout the file does not give, or not clearly, are listed in `File.Incomplete`, and their values stay bytes. Files that need too much memory are refused; [LIMITATIONS.md](https://github.com/otfabric/go-ads/blob/v0.4.0/LIMITATIONS.md) has the limits.

---

## v0.3.2

**Date:** 2026-12-25
**Previous release:** v0.3.1

A correction of the documentation. The code is that of v0.3.1.

### If you write structures

The documentation of v0.3.0 and v0.3.1 said that `WriteTyped` writes nothing with an outdated type table. **That is wrong for an online change.** `WriteTyped` compares the symbol version of the device, and according to [Beckhoff](https://infosys.beckhoff.com/content/1033/tc3_adsnetref/7312917643.html) an online change does not change that version. A structure that kept its size can then be written with its old layout, so that other members change than you meant, unless the device refuses the handle.

Read the type table again after every online change, before you write. The application has to know when that is: the module cannot tell.

- `Types.Check`, `Device.Types`, `ReadTyped`, `WriteTyped`, `Handle` and `ErrStaleTypes` now say what is noticed and what is not.
- [LIMITATIONS.md](https://github.com/otfabric/go-ads/blob/v0.3.2/LIMITATIONS.md) and [docs/STANDARDS.md](https://github.com/otfabric/go-ads/blob/v0.3.2/docs/STANDARDS.md#data-types) have the sources.

This comes from published pages. It was not tested on a TwinCAT device.

---

## v0.3.1

**Date:** 2026-12-25
**Previous release:** v0.3.0

A fix for a resource exhaustion: a device could keep a client busy for minutes with a small type table. Update if you use `Types` with devices or networks that you do not trust. The API is the same.

Only v0.3.0 is affected. adsctl v0.3.0 uses it, and gets the fix with v0.3.1. A security advisory for both follows then.

### Security

- **Names of enumerations.** `EnumName`, and `Encode` with a name, searched an enumeration from the front: up to 65,535 names for each value, and an array can have a million values. At 150 µs for a search through all names, that adds up to more than two minutes. Both lookups now use an index.
- **Names of types.** `Decode` and `Encode` examined the name of a type again for every element of an array. With a name of 65,000 bytes, 100,000 elements took 85 seconds, and the default limits allow ten times as many. The names are now examined once, when the table is made. What is left is about a microsecond for each element with such a name.

### Unchanged

- When several names of an enumeration have the same value, `EnumName` returns the first in the table. `Encode` takes the first name that is written the same way, or else the first that differs only in upper and lower case. The documentation says so now, and tests check it.

### Behaviour to know about

- `NewTypes`, and so `Device.Types`, does this work in advance: for the largest enumeration, 65,535 names, about 6 ms and 5 MB with short names, and 80 ms and 23 MB with names of 255 bytes. Part of the memory is needed only for a moment.

---

## v0.3.0

**Date:** 2026-12-25
**Previous release:** v0.2.0

Structures, arrays and enumerations.

**Migration from v0.2.0:** code compiles as it is, unless you use package `interop`. If you test the errors of `Device.WriteValue`, read the first point under "Behaviour to know about".

### Breaking

- Package `interop`, which supports the tests of this module: `Symbol.Data` is now `Fixture.Data`, because a value needs the types of its fixture. No other package is affected, and adsctl does not use it.

### Added

- **`client`**: `Device.Types` reads the type table of a device. With it, `ReadTyped` and `WriteTyped` convert structures, arrays, enumerations and aliases, on a `Device` by name and on a `Handle`.
- **`server`**: `AddTypes` describes types. Clients can read the type table (0xF00E) or one type by name (0xF011), and reach a part of a symbol by name, such as `Main.motors[1].speed`.
- **`adscodec`**: `DataType` and `Types`, the wire format and the conversion without I/O, with fuzz targets.
- **Limits** in `client`: `Types`, `TypeDepth` and `TypeValues`. `Limits.FrameData` bounds a value to write. A type that contains itself is refused when the table is read.

### Behaviour to know about

- When a write fails before it is sent, for example because the symbol cannot be opened, the error now matches `ErrNotSent` and the cause, and never `ErrOutcomeUnknown`. This also changes `Device.WriteValue`, which returned the error of the earlier request as it was. A return code can therefore come with `ErrNotSent`.
- `WriteTyped` writes the whole symbol and needs every member. To change one member, write that by its name.
- `WriteTyped` refuses what it could damage: pointers, `PVOID`, references, unions, function blocks, and structures with bytes that no member explains.
- A type table belongs to one device, one client and one symbol version. `WriteTyped` checks that before it writes, with one more request, and returns `ErrStaleTypes` and `ErrNotSent` when the program has changed: read the table again. A change between the check and the write can still go unnoticed. `ReadTyped` does not check the version: [LIMITATIONS.md](https://github.com/otfabric/go-ads/blob/v0.3.0/LIMITATIONS.md#behaviour-to-know-about).

### Verification

- Tested against ads-interop v0.3.0, in both directions: [INTEROPERABILITY.md](https://github.com/otfabric/go-ads/blob/v0.3.0/INTEROPERABILITY.md). The value conversion of ads-client 2.2.0, which needs a type table, now works with the server.
- The layout of the type table is not published. It was checked with a table that another project recorded from TwinCAT 3.1.4026, and with that of Beckhoff's .NET server.
- Not tested: a TwinCAT runtime or a Beckhoff device. Unions, bit members and arrays with several dimensions were not read from another implementation.

### Known limitations

- No conversion to Go structs, no reconnection, no AMS router, no ADS over MQTT and no Secure ADS: [LIMITATIONS.md](https://github.com/otfabric/go-ads/blob/v0.3.0/LIMITATIONS.md).

---

## v0.2.0

**Date:** 2026-12-25
**Previous release:** v0.1.0

Sum commands, device discovery and route management.

**Migration from v0.1.0:** none. The API only grew, and code for v0.1.0 compiles as it is.

### Added

- **Sum commands** in `client` and `server`: `Device.SumRead`, `SumWrite` and `SumReadWrite` do several operations in one request, with a result for each item. `Limits.SumItems` bounds them.
  - Supported: sum read (0xF080), sum write (0xF081) and sum read-write (0xF082).
  - Not supported: 0xF083 to 0xF086, the reads with a length for each item and the notifications. The server refuses them with 0x701.
- **`discovery`**, a new package for UDP port 48899: `Identify` asks one device who it is, `Search` a network, and `AddRoute` adds a route with a user name and password. `Responder` is the device's side.
- **The route table over ADS** in `client`: `Device.Routes`, `AddRoute` and `RemoveRoute`. They need a route to the device, and send no password.
- **`adscodec`**: the wire format of all of these, with fuzz targets.

### Security

- `discovery.AddRoute` sends the password in clear, as the protocol wants it. It sends nothing without `InsecureSendPasswordInClear()`, not even an empty password. It sends one datagram, never repeats it, and never sends to a broadcast, multicast or network address.

### Behaviour to know about

- The server now answers the three sum commands. v0.1.0 refused them with 0x701.
- A sum write is not atomic and can succeed in part: an item that fails does not undo the others. Check the result of every item, not only the error of the call.
- Devices were seen to answer a wrong password with a message that is not valid. `discovery.AddRoute` then returns `ErrOutcomeUnknown` with `ErrInvalidAnswer`: whether the route was added is not known.

### Verification

- Tested against ads-interop v0.3.0, which adds the server of ads 0.4.4 (Rust), and ads-async 0.3.1 (Python), to the implementations of v0.1.0: [INTEROPERABILITY.md](https://github.com/otfabric/go-ads/blob/v0.2.0/INTEROPERABILITY.md).
- The tests of `AddRoute` show that the messages agree, not that a TwinCAT device installs the route: the reference server keeps none.
- Not tested: a TwinCAT runtime or a Beckhoff device, the route table over ADS against another implementation, and a search by broadcast on a network.

### Known limitations

- No structures or arrays, no reconnection, no AMS router, no ADS over MQTT and no Secure ADS. No removal of a route over UDP, and no route requests with an encrypted password: [LIMITATIONS.md](https://github.com/otfabric/go-ads/blob/v0.2.0/LIMITATIONS.md).

---

## v0.1.0

**Date:** 2026-12-24

The first release: an ADS client and an ADS server over TCP, in pure Go without dependencies.

### Added

- **`client`**: device information and state, WriteControl, reads and writes by address, by symbol name and by handle, the symbol table, conversion of elementary types and strings, and notifications with a bounded queue for each subscription. Every failed request says whether it was sent. Nothing is retried.
- **`server`**: a device with symbols, handlers for index groups and WriteControl, notifications on change and cyclic. Clients need a route, and symbols are read-only by default.
- **`adscodec`** and **`ams`**: the wire format, without I/O, with a fuzz target for each decoder.
- **Limits** on frames, connections, handlers, queues and memory, all with defaults.
- **Compatibility options** for two deviations of Beckhoff's .NET packages, off by default.

### Verification

- Tested against Beckhoff's .NET packages 8.0.123 (client and server) and the clients of AdsLib v113.0.33, ads 0.4.4 (Rust) and ads-client 2.2.0: [INTEROPERABILITY.md](https://github.com/otfabric/go-ads/blob/v0.1.0/INTEROPERABILITY.md).
- Not tested against a TwinCAT runtime or a Beckhoff device.

### Known limitations

- No structures, arrays or sum commands, no reconnection, no discovery, no ADS over MQTT and no Secure ADS: [LIMITATIONS.md](https://github.com/otfabric/go-ads/blob/v0.1.0/LIMITATIONS.md).

---
