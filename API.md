# API

The reference with every signature is on [pkg.go.dev](https://pkg.go.dev/github.com/otfabric/go-ads). Since v1.0.0 it stays compatible: [ADR 0023](docs/adr/0023-api-freeze.md#what-v100-promises) has what that covers and what not.

## Names

The packages use one word for one thing:

| Thing | Name | Examples |
|---|---|---|
| An address with a type: `ams.Addr`, `netip.Addr` | `Addr` | `Client.LocalAddr`, `Device.Addr`, `Server.Addr`, `client.WithLocalAddr`, `discovery.WithLocalAddr`, `snapshot.Device.Addr` |
| An address as text, a host with or without a port, and a place in the memory of a PLC | `Address` | `DefaultAddress`, `LocalRouterAddress`, `Route.Address`, `adsmqtt.Config.Address`, `Device.ReadAddress` |
| A limit of time for one thing | `Timeout`, with what it is for | `WithRequestTimeout`, `WithFrameTimeout`, `WithHandlerTimeout`, `Forwarding.Timeout`, `adsserial.Config.AckTimeout`. `discovery.WithTimeout` has no word in front: the functions of that package send one request |
| A time between attempts | `Wait` | `Reconnect.MinWait`, `MaxWait` |
| Waiting for the end of something | the method `Wait(ctx)`, with `Done` | `Client.Wait`, `Server.Wait` |
| Bounds on memory and counts | a type `Limits`, set with `WithLimits` or a field `Limits` | `client.Limits`, `server.Limits`, `adsmqtt.Limits`, `adscodec.TypeLimits` |
| A snapshot of counters | a type that ends in `Stats`, from a method `Stats` | `client.Stats`, `SessionStats`, `server.Stats`, `discovery.ResponderStats`, `adsmqtt.Stats` |
| What counts for a transport that has no value of its own to ask | `Counters` in its configuration | `adsmqtt.Counters`, `adsserial.Counters`. |
| Counters for a metrics system | the method `Metrics` of a `Stats`, with the types of package `metrics` | `client.Stats.Metrics`. No interface has this name: in other libraries of OT Fabric it is one that the application implements |
| A logger | `WithLogger`, or a field `Logger` | `client`, `server`, `discovery`, `adsmqtt`, `adsserial` |
| What an operator may want to know | `WithEvents` or a field `Events`, with a type `Event` | `server`, `adsmqtt` |
| What one value is in now | a type that ends in `State`; `Status` is a struct with a state and more | `SubscriptionState`, `SessionState`, `Session.Status` |
| An end in order, and an end at once | `Shutdown(ctx)` and `Close` | `Server.Shutdown`, `Responder.Shutdown`, `Session.Shutdown`. The exception is `Twin.Close(ctx)`, which also waits. `ShutDown` in two words is the computer of a device being shut down |
| Something that is unsafe | `Insecure` in front | `InsecureAllowAnyClient`, `InsecureSendPasswordInClear`, `adsmqtt.Config.InsecurePlain` |

`client`, `server` and `discovery` take options as functions; `adsmqtt`, `adsserial`, `connect`, `secure` and `server.Forwarding` take a struct, whose zero value is the default. Options that both sides of a connection have carry the same name in `client` and `server`: `WithTLS`, `WithLimits`, `WithLogger`, `WithFrameTimeout`, `WithCompatibility`, `WithUTF8Strings`.

`Server` and `Router` have the same methods for the network: `Serve`, `ListenAndServe`, `Close`, `Shutdown`, `Done`, `Wait`, `Stats`, `Clients` and `ReleaseClient`. Each has them as methods of its own, such as `Server.Shutdown` and `Router.Shutdown`, with their documentation.

## Package `client`

| Identifier | Purpose |
|---|---|
| `Dial`, `DefaultPort`, `Client` | One connection to an AMS router; share it between goroutines and devices |
| `Client.LocalAddr` | The AMS address of the client |
| `Client.Device`, `Device` | One AMS address behind the router |
| `Device.Info`, `Device.State`, `Device.WriteControl` | Name and version, ADS state, a request to change the state |
| `Device.Read`, `Device.Write`, `Device.ReadWrite` | Access by index group and offset |
| `Device.SumRead`, `Device.SumWrite`, `Device.SumReadWrite` | Several of them in one command, with a result for each item |
| `Device.SumSubscribe`, `Device.SumUnsubscribe`, `SubscribeItem`, `SubscribeResult` | Add and remove several subscriptions in one command (0xF085, 0xF086), with a result for each |
| `Device.SumReadEx`, `Device.SumReadEx2` | Sum reads with a length for each item in the answer (0xF083, 0xF084). 0xF084 tells how many bytes the device had; with 0xF083 a device can give the length that was asked for, and both forms of its answer are read |
| `Device.SumReadAll` | Any number of reads, in as many commands as they need. The values are then not from one moment |
| `Device.SumWriteAll` | The same for writes that do not depend on each other. Some can be written when others are not, and the error says which |
| `Device.Routes`, `Device.AddRoute`, `Device.RemoveRoute` | The route table of a TwinCAT device, through its system service (`adscodec.PortSystemService`) |
| `Device.SwitchRoute` | Enables or disables a route over MQTT of a device, for good or until its restart |
| `Device.Symbols`, `Device.Symbol` | The symbol table, or one entry |
| `Device.ReadAddress`, `Device.WriteAddress` | The bytes at an address of the PLC, such as `%MW10`, `%IX0.3` or `%QD4`, without a symbol. A bit is one byte, 0 or 1 |
| `Device.AreaSize` | How many bytes an area of the memory or of the process image has |
| `Device.ReadByName` | The bytes of a symbol in one request, without a handle |
| `Device.Type` | One entry of the type table, by name |
| `Read[T]`, `Write[T]` | One access to a symbol by name, as a Go type: a struct for a structure, or `any`. See [Go types](#go-types) |
| `Open[T]`, `Variable[T]` | Repeated access. The symbol, the types and their revision belong together. `Read`, `ReadInto` and `Write` check the revision each time; `Subscribe` gives a `TypedSample[T]`; `Decode` converts bytes that were read otherwise; `Writable`, `Check`, `Symbol`, `Types`, `Revision`, `Close`; `Raw` is the `Handle` below |
| `Symbol[T]`, `NewSymbol`, `ReadOnlySymbol[T]`, `NewReadOnlySymbol`, `ReadOnlyVariable[T]` | A name with its Go type, without a connection: `Read`, `Write` and `Open` take the types of a device. `Symbol.ReadOnly` gives the read-only one, which has no `Write`. Package `tmcgen` writes them |
| `ReadMany[T]`, `WriteMany[T]`, `Elements` | Many symbols by name with a few sum commands, and one check of the revision |
| `OpenMany[T]`, `CloseMany[T]`, `ReadAll`, `WriteAll`, `Variable.Into`, `Variable.With`, `ReadItem`, `WriteItem` | Repeated access to many variables, of different types too |
| `WriteMembers` | Writes a structure, a function block or the members of a union one by one, in one sum command: only what the value has. For what `Write` refuses as a whole |
| `ReadMembers` | Reads a variable with every `VARIANT` in it, each with a request of its own. `Read` refuses such a variable |
| `WritePointer` | Writes an address to a pointer or a reference. Nothing else does |
| `ReadVariant`, `WriteVariant` | The value of a `VARIANT` with its type, as an `adscodec.Variant` |
| `SizedElements` | The names of the elements of an array whose length another variable has, for `ReadMany` and `WriteMany` |
| `Device.JSON` | Sends a request of the JSON data interface (0xF070), and returns the answer |
| `Device.JSONDocument`, `SetJSONDocument`, `DeleteJSONDocument`, `ClearJSONDocument` | The JSON document of a device: a part of it by path |
| `ItemsError` | Which of several variables failed |
| `Source` | Where the types come from: a `Types`, or a `Device` that reads what one call needs |
| `Device.Types`, `Types` | The type table of a device, tied to the device, the client and the revision of the program |
| `Device.ElementaryTypes` | `Types` with the elementary types and strings only, without reading the table of the device |
| `Device.SumReadParts`, `Device.SumWriteParts` | How many items the two calls above put in each command. They send nothing |
| `Types.Table` | The type table without the device, to convert values that were read before |
| `Device.Revision`, `Types.Revision`, `Revision` | What tells one state of a PLC program from another: symbol version, count of online changes, compile time, and which of them the device has. A series of observations, not a snapshot |
| `Types.List`, `Types.Lookup`, `Types.SizeOf`, `Types.EnumName`, `Types.Decode`, `Types.Encode` | Read it and convert with it, as with an `adscodec.Types` |
| `Types.Method` | The description of a method, if it can be called. Sends nothing |
| `Types.Find` | The symbols, members and elements whose names match a pattern, such as `Main.*.speed` or `Main.motors[*].on` |
| `Types.Check` | Whether the revision has changed since. Once anything of the client found a change, every table of the device that was read before is stale |
| `Device.OpenMethod`, `MethodHandle` | Calls of a method of a function block. `Call` takes the inputs by name, checks the revision before and after, and sends the call once; `Method`, `Check`, `Types`, `Revision`, `Close` |
| `Device.CallMethod`, `MethodResult` | The same for one call; the return value and the outputs by name |
| `AllowUndetectedOnlineChange`, `MethodOption` | Permits calls on a device without a counter of online changes |
| `WithInputCheck` | A check of the application on the encoded inputs of each call, before it is sent. It gets the bytes that go out |
| `Device.Open`, `Handle` | Repeated access to the bytes of a symbol, without conversion and without checks |
| `Device.OpenHandle` | The same with one request, for the handle, the size and the type together. Not every device answers it |
| `Device.SumOpen`, `OpenResult`, `Device.SumClose` | Open and close several symbols with sum commands |
| `Device.SumReadHandles`, `Device.SumWriteHandles`, `HandleWrite` | Read or write several open symbols in one command, by handle |
| `Device.SubscribeState`, `StateSample` | The state of a device, now and with each change |
| `Device.Subscribe`, `Handle.Subscribe`, `SubscribeRequest`, `Subscription`, `Sample` | Notifications, with a queue and an `OverflowPolicy` (`DropOldest`, `FailOnOverflow`) for each subscription |
| `Subscription.Unsubscribe`, `Done`, `Wait`, `Err`, `Lost` | The end of a subscription, and how many samples its queue dropped |
| `Client.Shutdown` | Removes the subscriptions at the device, then ends the connection. For the orderly end of a program. It returns when its context ends, or up to half a second later when the connection itself takes longer to close (a serial line, or one of `WithDialer`): the error says so then. Every other connection is closed when it returns, also when another call of `Close` or `Shutdown` closes it; `ErrPortKept` says that the router had not confirmed by then that it took the port of `WithRegistration` back |
| `Client.Close`, `Disconnected`, `Done`, `Wait`, `Err` | The end of a connection. `Close` ends it at once and tells the device nothing about subscriptions |
| `Client.SystemService`, `SystemService` | The system service of a device, on AMS port 10000: `State`, `TargetDescription`, `Files`, `BootFiles`, and `Device` for its route table |
| `Files` | Files of the device: `ReadFile`, `WriteFile`, `AppendFile`, `DeleteFile`, `RenameFile`, `List`, `Stat`. See [Files](#files) |
| `ReadOptions`, `WriteOptions`, `AppendOptions`, `RenameOptions` | What a caller permits: a file that grows, replacing a file, checking the size only |
| `FileReport`, `FileState`, `FileUnchanged`, `FileChanged`, `FileUnknown`, `Verification`, `VerificationNone`, `VerificationSize`, `VerificationSHA256` | What was sent, acknowledged and verified, and what is known about the file |
| `FileError`, `ErrFileContent`, `ErrFileChanged`, `ErrFileExists`, `ErrDirectory`, `ErrSearchOpen`, `ErrFileOpen` | See [ERRORS.md](ERRORS.md#files) |
| `Client.Stats`, `Stats`, `Latency`, `LatencyBounds` | Counters, how requests ended, and a histogram of the time of the answers with fixed buckets; see [OBSERVABILITY.md](OBSERVABILITY.md) |
| `WithTLS`, `DefaultSecurePort`, `Client.Secure` | Secure ADS, and what is known about the router at the other end. See [Package `secure`](#package-secure) |
| `WithRegistration`, `LocalRouterAddress` | For a program on the machine of an AMS router: it gets a port of that router and needs no route |
| `RegisterSecure` | The first route with Secure ADS: sends a user and a password once, after the certificate matched a fingerprint. `Dial` never sends a password |
| `Session.WatchRestarts`, `RestartWatch`, `Restart`, `DefaultRestartInterval` | Notices that TwinCAT started again while the connection stayed, and ends what came from before: see [Restarts](#restarts) |
| `Session.Restart` | Asks a device to start TwinCAT again, once, and waits until it did |
| `WithSingleRequests` | For devices without sum commands: a request for each item instead |
| `WithPruning` | Deletes notifications of an earlier connection at the device. **Only for the sole user of an AMS address** |
| `WithLocalAddr`, `WithRequestTimeout`, `WithFrameTimeout`, `WithLimits`, `WithLogger`, `WithRecorder`, `WithDialer` | Options (`Option`, `Limits`) |
| `WithUTF8Strings` | Take every `STRING` for UTF-8, on a device that does not say so |
| `WithCompatibility`, `Compatibility`, `DotNetNotificationLength` | Accept a known deviation |
| `ErrNotSent`, `ErrOutcomeUnknown`, `ErrSkipped`, `ErrTimeout`, `ErrClosed`, `ErrConnectionLost`, `ErrLimit`, `ErrInvalidAnswer`, `ErrPortRefused`, `ErrRouterStopped`, `ErrPortKept`, `ErrRestarted`, `ErrNoRestartCounter`, `ErrOtherDevice`, `ErrOverflow`, `ErrHandler`, `ErrNoHandle`, `ErrHandleClosed`, `ErrStaleTypes`, `ErrProgramChanged`, `ErrInvalidated`, `ErrNotConfirmed`, `ErrSlavesChanged`, `ErrNoOnlineChangeDetection`, `ErrMethodResultUnavailable` | See [ERRORS.md](ERRORS.md) |

| `DialSession`, `Session`, `Reconnect` | One client after the other for one address: it connects again after a loss |
| `Session.Client`, `Session.WaitClient` | The client of now, or `ErrNotSent` at once; or wait for one |
| `Session.Subscribe`, `SessionSubscription`, `Update`, `Gap` | A subscription to a symbol by name that comes back, and says when samples may be missing |
| `Session.Shutdown`, `Close`, `Done`, `Wait`, `Stats`, `SessionStats` | Its lifecycle, and its counters over all connections. A `Shutdown` during another one takes part in it |
| `Session.Status`, `SessionStatus`, `SessionState`, `SessionConnected`, `SessionReconnecting`, `SessionClosed` | Whether there is a connection, why not, how many were made, and a channel that is closed at the next change: also after a connection that was lost and made again in between |
| `MaxUnfinished` | How many lost connections can wait for handlers that do not return. With that many the session does not connect again until one has ended, and `SessionStats.Unfinished` counts them |
| `SessionSubscription.Stats`, `SessionSubscriptionStats` | What a subscription got and lost over all connections, how often it waits for the next connection because nobody knows what the device did (`Unknown`), and how often a request to make it again had no answer in time (`Unanswered`) |
| `SessionSubscription.State`, `SubscriptionState` | Where it is now: `SubscriptionActive`, `SubscriptionInterrupted`, `SubscriptionUnanswered` (a request to make it again has no answer yet, and nothing is sent again), `SubscriptionUnknown` (it waits for the next connection), `SubscriptionEnded` |

A client does not reconnect, and neither a client nor a session repeats a request. `Close` and `Unsubscribe` do not wait for a notification handler; `Done` and `Wait` do.

### Go types

```go
motor, err := client.Read[struct {
	Speed float64
	On    bool     `ads:"bEnabled"` // the member has another name
	Steps [4]int16
	Notes string   `ads:"-"`        // no member
}](ctx, plc, "Main.motor")

speed, err := client.Read[struct {
	_     struct{} `ads:",partial"` // leaves members out: can be read and not written
	Speed float64
}](ctx, plc, "Main.motor")
```

A Go type fits when it can hold every value of the type in the PLC:

| PLC | Go |
|---|---|
| `BOOL`, a bit | `bool` |
| Integers, enumerations, subranges | An integer type with the whole range. `UINT` fits `uint16` and `int32`, and not `int16`. `int` and `uint` count as 32 bits |
| `REAL`; `LREAL` | `float32` or `float64`; `float64` |
| `STRING`, `WSTRING` | `string` |
| `TIME`, `LTIME`, times of day | `time.Duration`, or an unsigned integer |
| Dates | `time.Time`, or an unsigned integer |
| Arrays | An array of the same length, or a slice |
| Structures | A struct with a field for each member. Upper and lower case do not matter |
| Anything | `any`: `int64`, `uint64`, `float64`, `string`, `map[string]any`, `[]any` |

Anything else is refused with `adscodec.ErrMapping` when the symbol is opened, and nothing is read or written.

```go
types, err := plc.Types(ctx) // keep it: with plc in its place, each call reads the table
err = client.WriteMany(ctx, types, []string{"Main.motor.speed", "Main.motor.on"}, []any{1.5, true})
part, err := client.ReadMany[int16](ctx, types, client.Elements("Main.list", 10, 20))

found, err := types.Find(ctx, "Main.*.speed")
```

For variables that are read again and again, open them once:

```go
var s float64
var on []bool
speed, err := client.Open[float64](ctx, types, "Main.motor.speed")
valves, err := client.Open[[]bool](ctx, types, "Main.valves")
err = client.ReadAll(ctx, speed.Into(&s), valves.Into(&on)) // one sum command, one check
```

[ADR 0011](docs/adr/0011-values-as-go-types.md) has the reasons.

### Restarts

Behind a router or a gateway, TwinCAT can start again and the connection stays. Handles, type tables and subscriptions are of no use then, and a number can belong to something else.

```go
w, err := s.WatchRestarts(ctx, netID, 0, func(r client.Restart) { log.Print("restarted: ", r.Device) })
if err != nil {
	return err
}
defer w.Stop()
```

It reads the state of the system service every 2 s, and does nothing unless you ask for it. After a restart, everything from before gives `ErrRestarted` with `ErrNotSent`, on every port of that device and on no other device. Nothing is opened again, and no change is repeated. Only a `Session.Subscribe` comes back, with a `Gap`.

[ADR 0012](docs/adr/0012-routes-and-connections.md) has the reasons.

### Files

```go
files := c.SystemService(netID).Files()
report, err := files.WriteFile(ctx, `C:\Recipes\7.xml`, r, client.WriteOptions{Overwrite: true})
```

`WriteFile` writes a temporary file in the same directory, reads it back, compares its SHA-256 with that of the bytes that were sent, and then renames it. The old file is never opened for writing, and never deleted to make the rename succeed. This is a verified upload in steps, and **not an atomic replacement**: what the device does inside the rename is not published.

After an error, `FileReport.Target` says what is known about the file, and `FileUnknown` means that you have to look. `FileReport.Temporary` names a file that may be left. `Acknowledged` counts bytes for which the device sent no error, which does not say that they are in the file: Beckhoff documents that a write to a full disk can fail without one.

`AppendFile` changes the file itself. It reads the file afterwards, and checks its length and what was added, but not what was there before.

`ReadFile` compares size and time before and after. That finds most changes, and does not make it a snapshot. A server that answers that it has no search (0x701 or 0x702 to index group 133) is read without the comparison, as with `ReadOptions.AllowGrowing`. Uploads, appends and deletes need the search.

`List` leaves out `.` and `..`. A directory that is not there is an error that matches `adscodec.CodeNotFound`, and an empty one is an empty list: the device answers both in the same way, so `List` asks for the directory itself when nothing was listed.

Limits of the client: `Limits.FileBlock`, `Limits.FileBytes` and `Limits.FileEntries`. [ADR 0009](docs/adr/0009-files-and-system-service.md) has the reasons.

### Services of the system

What TwinCAT has besides the PLC. Beckhoff documents only a part of the requests, and no device was tested: [STANDARDS.md](docs/STANDARDS.md#services-of-the-system) has the source of each. Reads are ordinary reads. A change is sent once, and is `ErrOutcomeUnknown` without an answer. What ends or stops the whole device or bus, starts a program or deletes a key needs `Confirm: true`, and returns `ErrNotConfirmed` without it. Other changes do not, and can still matter to a machine: a slave whose state changes can switch its outputs off. None of it is in a `Session`.

| Identifier | Purpose |
|---|---|
| `SystemService.HostName`, `SystemService.Platform`, `SystemService.Project`, `SystemService.ProductVersion` | The name of the computer, its platform, the active project and the version of TwinCAT |
| `SystemService.Time`, `SystemService.LocalTime`, `SystemService.SetTime`, `SetTime` | The clock of the device. Setting it needs `Confirm` |
| `SystemService.StartProgram`, `StartProgram`; `SystemService.ShutDown`, `ShutDown`; `SystemService.SetSharedCores`, `SharedCores` | Start a program, shut down or restart the computer, and set how many cores Windows shares. All three need `Confirm`. That a request was accepted does not say that it is done |
| `SystemService.Registry`, `Registry`, `Registry.Keys`, `Registry.Values`, `Registry.Data`, `Registry.SetValue`, `Registry.DeleteKey`, `DeleteKey` | The registry of Windows. `DeleteKey` needs `Confirm`, and takes everything below the key |
| `SystemService.Diagnosis`, `Diagnosis`, `Diagnosis.Modules`, `Diagnosis.Read`, `Diagnosis.Write`, `Module`, `Module.Object` | The hardware diagnosis of an industrial PC (MDP): the modules, and any entry by its address. The ID of a module can change with a start of the device |
| `Client.Realtime`, `Realtime`, `Realtime.Load`, `Realtime.LoadLimit`, `Realtime.Settings`, `Realtime.Latency`, `Realtime.ResetLatency` | The real-time system |
| `Client.Task`, `Task`, `Task.Counters`, `Task.Exceeded`, `Task.ResetExceeded`, `LoadOf`, `TaskLoad` | A task, at an AMS port of its own. `LoadOf` computes the load between two readings |
| `Client.RouterService`, `RouterService`, `RouterService.Status`, `RouterService.Ports`, `RouterService.SearchPCI` | The router of a device: memory, ports, and a search for PCI devices |
| `Client.Licenses`, `Licenses`, `Licenses.SystemID`, `Licenses.Platform`, `Licenses.Volume`, `Licenses.List`, `Licenses.Name`, `Licenses.OrderNumber` | The licences. The system ID identifies a device: do not publish it |
| `Client.Log`, `Log`, `Log.Subscribe`, `LogMessage`, `Log.Write` | The messages of the logger from now on, and a line of your own. The logger does not answer a line, so nobody knows whether it took it |
| `Client.NC`, `NC`, `NC.Axes`, `NC.CycleTimes` | The NC, which moves the axes |
| `NC.Axis`, `Axis`, `Axis.ID`, `Axis.Info`, `Axis.State`, `Axis.Status`, `Axis.WatchState`, `AxisSample` | What an axis is, where it is, and what it is ready for |
| `Axis.Reset`, `Axis.Stop` | End the error of an axis, and stop it. No safety functions. Nothing here moves an axis |
| `Client.IO`, `IO`, `IO.Devices`, `IODevice` | The I/O devices, with the NetID of an EtherCAT master |
| `Client.EtherCATMaster`, `EtherCATMaster`, `EtherCATMaster.State`, `EtherCATMaster.Slaves`, `SlaveInfo`, `EtherCATMaster.SlaveState`, `EtherCATMaster.Identity`, `EtherCATMaster.Errors`, `EtherCATMaster.Frames`, `EtherCATMaster.Clocks`, `EtherCATMaster.Command` | An EtherCAT master and what it knows of its slaves. `Slaves` reads their addresses and identities before and after the states, and returns `ErrSlavesChanged` when they differ. That is a best-effort observation, not a snapshot |
| `EtherCATMaster.SetState`, `SetEtherCATState`, `EtherCATMaster.ChangeCommand`, `EtherCATChange` | Another state for the master, and commands that write to the bus. Both need `Confirm` |
| `EtherCATMaster.SetSlaveState`, `EtherCATMaster.ResetFrames`, `EtherCATMaster.StartClocks`, `EtherCATMaster.StopClocks`, `EtherCATMaster.ClearClocks` | Other changes at the master |
| `EtherCATMaster.Slave`, `EtherCATSlave`, `EtherCATSlave.Objects`, `EtherCATSlave.ReadObject`, `EtherCATSlave.WriteObject`, `Object`, `EtherCATSlave.ReadParameter`, `EtherCATSlave.WriteParameter`, `Parameter` | Objects (CoE) and drive parameters (SoE) of a slave |

## Package `server`

| Identifier | Purpose |
|---|---|
| `New`, `Server` | One ADS device |
| `WithRoute`, `InsecureAllowAnyClient` | Who may connect; without either, nobody |
| `PeerConn` (`PeerNetID`), `WithPeer` | The same for a transport without IP addresses, whose listener says who is at the other end, such as [adsmqtt](adsmqtt/README.md) or [adsserial](adsserial/README.md) |
| `AddSymbol`, `Symbol`, `SymbolGroup`, `Value`, `SetValue`, `SetValues`, `Lookup`, `Types` | Symbols, all in one index group; a client can write those with `Writable` only. A write to another one is answered with `Symbol.Refusal`, such as `adscodec.CodeAccessDenied`, and with `adscodec.CodeInvalidAccess` without one. One that is a part of another symbol has its bytes there |
| `AddSymbols` | The symbols of a description, such as a `.tmc` file or the symbol table of another device: all, or none |
| `AddArea`, `ValueAt`, `SetValueAt` | Memory and process image by address: `%M`, `%I`, `%Q` and the retain and data areas. Clients reach the bits too |
| `HandleSymbol` | A symbol whose value the application gives, without bytes in the memory: a property, or the element of an oversampling array that stands for all samples |
| `HandleWrite`, `WriteHandler`, `WrittenPart` | A function that is asked before the memory takes what a client writes to a symbol, and can refuse it with a return code: for values that belong to another device |
| `SetUnreadable`, `Unreadable` | Gives symbols a return code in place of a value, while the application does not know it. A subscription gets one sample without data, and the value when there is one. `Program.Unreadable` says it for the symbols of a new program, from its first moment on |
| `SetVariant`, `Variant` | The value of a symbol that is a `VARIANT`, also of a member of a structure |
| `SetPointer` | Makes a pointer or a reference point to a symbol or a part of one. A client reaches it as `Main.p^`, and what a reference stands for by the name of the reference |
| `AddTypes` | Describe the types of symbols, before the symbols are added: a type that would change what an existing symbol says is refused. Clients can then convert structures, and reach a part such as `Main.motors[1].speed` by name. The type table has an entry for each elementary type that a symbol or a type names too, which the server makes; one of the application with that name takes its place. A symbol that is an array has the data type ID of its elements |
| `MaxNameLength` | The most bytes of the name of a symbol, a type or a member: 65,535, the range of the length of a name in an entry |
| `HandleRead`, `HandleChange`, `HandleControl`, `Handler`, `Request` | Application code for index groups and for WriteControl |
| `Publish` | The value that clients subscribed to an address in such an index group get |
| `HandleMethod`, `MethodHandler`, `Call`, `Result` | Application code for a method of a symbol whose type lists it |
| `SetState`, `State` | The ADS state |
| `Restart`, `OnlineChange`, `Program`, `ProgramStart`, `Replaced` | Gives the device another program at once, as a download with a restart or as an online change: what keeps its value, its handles and its subscriptions is in their documentation. Nothing changes when the program is not valid |
| `SetFaults`, `Fault`, `FaultKind`, `FaultRequest`, `MaxDelayed` | A function of a test that lets something go wrong with a request: `FaultRefuse`, `FaultDelay`, `FaultSilence`, `FaultLoseAnswer`, `FaultDisconnect`, `FaultCutAnswer` |
| `Scope`, `Select`, `Selection` | Which requests a fault is for: those about some symbols, of some operations, or of one client |
| `HoldSamples` | Sends no samples to subscriptions for a time |
| `ListenAndServe`, `Serve`, `Close`, `Done`, `Wait` | Lifecycle; `DefaultAddress` is on loopback |
| `Shutdown` | Takes no new connection and no new request, lets the requests that run have their answers until its context ends, and then closes. `Close` stays immediate. Both can be called more than once, and together |
| `WithAuthorizer`, `Authorizer`, `AccessRequest`, `Operation`, `Identity`, `WithAuthorizerTimeout` | A function of the application that can refuse a request before the server acts on it, by its class (`OperationRead`, `OperationWrite`, `OperationControl`, `OperationSubscribe`, `OperationFile`, `OperationMethod`, `OperationRoute`) and by who sent it. `Identity` says what the source is worth: `IdentityClaimed` on plain ADS, `IdentityVerified` with Secure ADS, `IdentityTransport`, `IdentityLocal`. It only restricts, and a call that fails refuses. A sum command is decided item by item: it is asked about each item as if the item had been sent alone, with the index group of the sum in `AccessRequest.Sum`, and an item that it refuses has the code in its place in the answer. See [SECURITY.md](SECURITY.md#access-decisions) |
| `WithLogger` | A `*slog.Logger` for a server or a router. See [OBSERVABILITY.md](OBSERVABILITY.md#log-records-of-the-server) |
| `WithFirstFrameTimeout` | Closes a connection that sends nothing in this time. The default is no limit |
| `Server.Register`, `Registration` | Serves at the AMS router of this machine, under a port of it |
| `Router.ServeLocal` | Is such a router for the programs of this machine, on a Unix socket or a loopback address |
| `Clients`, `ReleaseClient`, `ClientInfo` | Who holds what: handles, subscriptions and files belong to an AMS address on a connection. Ends what one of them has |
| `NewRouter`, `Router` | Several devices behind one address. It has the routes, limits and events, and the lifecycle of a `Server` |
| `Router.Add`, `Remove`, `Devices` | Its devices, each a `Server` with an address of its own |
| `Router.Forward`, `StopForwarding`, `Forwarding`, `ForwardRule`, `Access`, `Observe`, `Full` | Lets named clients reach a device on another machine, over one connection. See [ARCHITECTURE.md](ARCHITECTURE.md#forwarding) and [SECURITY.md](SECURITY.md#forwarding) |
| `WithTLS`, `DefaultSecureAddress` | Secure ADS, on loopback without another address. See [Package `secure`](#package-secure) |
| `Stats`, `WithEvents`, `Event`, `EventKind`, `Cause` | See [OBSERVABILITY.md](OBSERVABILITY.md). `Cause` says why a connection ended or something was refused, as a value to compare: `CauseNoRoute`, `CauseLogin`, `CauseCertificate`, `CauseAuthorizer`, `CauseConnectionLimit` and the others. `CauseFault` is a connection that a panic of the server ended; `Stats.Faults` counts the one after which the server closes, because it came while the server changed what all connections share |
| `WithInfo`, `WithLimits`, `WithHandlerTimeout`, `WithFrameTimeout`, `WithMinCycle` | Options (`Option`, `Limits`) |
| `WithUTF8Strings`, `WithUTF8Names` | Say that every `STRING` is UTF-8; write names and comments in UTF-8 |
| `WithCompatibility`, `Compatibility`, `DotNetAddNotification` | Accept a known deviation |
| `Server.ServeFiles`, `OpenFiles`, `Files`, `FileOptions` | Gives clients the files of a directory. Reading, `Write` and `Delete` are separate permissions, and there are limits. Those for open files and listings are for a connection, all its source addresses together. A new call of `ServeFiles` closes what clients have open. `Files.Close` ends it |
| `ErrClosed`, `ErrDevice`, `ErrForwarding`, `ErrSymbol`, `ErrType`, `ErrRegistry`, `ErrPortRefused`, `ErrRouterStopped`, `ErrDecisionFailed`, `ErrDecisionTimedOut`, `ErrDecisionEnded`, `ErrDecisionBusy` | See [ERRORS.md](ERRORS.md) |

### Services of the system, in the server

A server has a service only after the application enabled it. In each `...Service`, a function that is nil is refused for clients, so the reads can be enabled without the changes. **Nothing here reaches the operating system of the computer that runs the server**: a request calls the function that you give, and no other. Any client with a route can send one.

| Identifier | Purpose |
|---|---|
| `Server.ServeComputer`, `ComputerService`, `ProgramStart`, `ShutDownRequest`, `SharedCoresRequest`, `SetTimeRequest` | Name, version, description and clock of a computer; programs, shutdown and shared cores as requests to your functions |
| `Server.ServeRoutes`, `RouteService` | The route table over ADS, as functions of yours. It says nothing about who may connect: `WithRoute` does |
| `Server.ServeRegistry`, `Registry`, `NewRegistry`, `RegistryOptions`, `Registry.SetValue`, `Registry.Keys`, `Registry.Values`, `Registry.DeleteKey` | A registry in memory, with limits. Clients can write and delete only when the options say so |
| `Server.ServeRealtime`, `RealtimeService`, `Server.ServeTask`, `TaskService` | The real-time system and a task |
| `Server.ServeSystemState` | The state of the system service, with the index of its starts |
| `Server.ServeNC`, `NCService`, `NCAxis`, `Server.SetAxis` | An NC with axes, whose state the application sets |
| `Server.ServeJSON`, `JSONService` | The JSON data interface and the JSON document. The application answers |
| `Server.ServeRouterInfo`, `RouterInfo` | The state of a router. It says nothing of the `Router` by itself |
| `Server.ServeLicenses`, `LicenseService`, `Product` | Licences |
| `Server.ServeLog`, `LogService`, `LogLine`, `Server.Log` | A logger: messages for the clients that subscribed, and the lines that clients write |
| `Server.ServeIO`, `IODevice` | A list of I/O devices |
| `Server.ServeEtherCAT`, `EtherCATService`, `EtherCATSlave` | An EtherCAT master with its slaves |
| `Server.ServeMailbox`, `MailboxService`, `Object`, `Parameter` | Objects and parameters of a slave, also for the hardware diagnosis |

## Package `secure`

Who is trusted with Secure ADS. See [SECURITY.md](SECURITY.md#secure-ads).

| Identifier | Purpose |
|---|---|
| `Client` | For `client.WithTLS`: the own certificate, and the router that is trusted, by `Fingerprints` or by `Roots` and `Name`. `TLS13Only` refuses TLS 1.2, and `AllowLegacyCommonName` takes the common name of a certificate without subject alternative names |
| `Server`, `Peer` | For `server.WithTLS`: the own certificate and NetID, and in `Peers` the routers that may connect, each a NetID with fingerprints or a name. `TLS13Only` and `AllowLegacyCommonName` are those of `Client` |
| `NewLogin`, `Login`, `LoginRequest`, `Server.Login` | A user and a password for `client.RegisterSecure`, and the function that decides about them, with `Login.Is`, `Login.User` and `Login.Password`. A `Login` never shows what it has |
| `Fingerprint`, `FingerprintOf`, `ParseFingerprint` | The SHA-256 of a certificate |
| `Connection` | What `Client.Secure` returns, and what an event and an `AccessRequest` of a server have: the NetID and name that the peer gave, the fingerprint of its certificate, the version and cipher suite of TLS, and from the certificate `Name` (the verified name, with a CA), `CommonName`, `SerialNumber` and `NotAfter`. It never has the certificate, a key or a login |
| `Refusal`, `ErrConfig`, `ErrUntrusted`, `ErrNoCommonTLS`, `ErrMalformed`, `ErrRefused` | See [ERRORS.md](ERRORS.md#secure-ads) |

## Package `discovery`

The system service of a device on UDP port 48899.

| Identifier | Purpose |
|---|---|
| `Identify`, `Device`, `Version` | Who a device says it is |
| `Search`, `Broadcasts` | Every device that answers; the broadcast addresses of this machine's networks |
| `AddRoute`, `Route`, `InsecureSendPasswordInClear` | Ask a device to add a route, with a user name and password in clear |
| `WithTimeout`, `WithLocalAddr`, `WithMaxDevices` | Options (`Option`). A search keeps at most 4 KiB of answers for each device of `WithMaxDevices`, and an answer with more than 64 tags is an invalid one |
| `NewResponder`, `Responder`, `Info`, `RouteHandler`, `RouteRequest` | The other side: answers for one device, also with its full host name, description and fingerprint |
| `Responder.ListenAndServe`, `Serve`, `Close`, `Shutdown`, `DefaultAddress`, `DefaultPort` | Its lifecycle; `DefaultAddress` is on loopback. `Shutdown` reads nothing new and lets the request that is being answered have its answer |
| `ResponderOption`, `WithLogger`, `WithHandlerTimeout`, `Responder.Stats`, `ResponderStats` | A logger, the time that a `RouteHandler` has (5 seconds), and counters. The handler runs on a goroutine of its own: one that panics or is late refuses, and while one that was given up still runs, route requests are refused with `adscodec.CodeBusy` |
| `ErrPasswordInClear`, `ErrNotSent`, `ErrOutcomeUnknown`, `ErrTimeout`, `ErrInvalidAnswer`, `ErrLimit`, `ErrClosed` | See [ERRORS.md](ERRORS.md) |

Every call sends each datagram once and repeats nothing. `Close` does not wait for a route handler.

## Package `connect`

Reaches a device by its network address: asks for the NetID, connects, reads the state, and adds a route when you permit it.

| Identifier | Purpose |
|---|---|
| `Dial`, `Options` | `Options.NetID` refuses every other device. Without `Options.Route`, nothing is changed |
| `Connection` | The client, the NetID, the state, and whether a route was added |
| `Error`, `Stage`, `StageIdentify`, `StageConnect`, `StageRoute`, `StageReconnect` | Which step failed |
| `RouteState`, `RouteNotAdded`, `RouteAdded`, `RouteUnknown` | What is known about the route after an error |
| `ErrRouteMissing` | See [ERRORS.md](ERRORS.md#connect-by-address) |

## Package `adscodec`

The data of the ADS commands. It does no I/O.

| Identifier | Purpose |
|---|---|
| `CommandName` | The name of an ADS command, such as "ReadWrite", for a log line or a label |
| `CmdReadDeviceInfo`, `CmdRead`, `CmdWrite`, `CmdReadState`, `CmdWriteControl`, `CmdAddNotification`, `CmdDeleteNotification`, `CmdNotification`, `CmdReadWrite` | Command IDs |
| `FlagResponse`, `FlagCommand` | State flags of the AMS header |
| `GroupHandleByName`, `GroupValueByName`, `GroupValueByHandle`, `GroupReleaseHandle`, `GroupInfoByName`, `GroupSymbolVersion`, `GroupDeviceState`, `GroupInfoByNameEx`, `GroupSymbolUpload`, `GroupUploadInfo`, `GroupTypeUpload`, `GroupTypeByName`, `GroupUploadInfo2` | Index groups of the symbol services |
| `GroupSumRead`, `GroupSumWrite`, `GroupSumReadWrite`, `GroupSumReadEx`, `GroupSumReadEx2`, `GroupSumAddNotification`, `GroupSumDeleteNotification` | Index groups of the sum commands |
| `AppendSumReadRequest`, `AppendSumWriteRequest`, `AppendSumReadWriteRequest`, `ParseSumReadRequest`, `ParseSumWriteRequest`, `ParseSumReadWriteRequest` | The items of a sum command |
| `AppendSumAddNotificationRequest`, `ParseSumAddNotificationRequest`, `AppendSumDeleteNotificationRequest`, `ParseSumDeleteNotificationRequest`, `SumHandle`, `SumHandle.Err`, `AppendSumHandles`, `ParseSumHandles` | The sum commands for notifications |
| `SumResult`, `SumResult.Err`, `ParseSumReadAnswer`, `ParseSumWriteAnswer`, `ParseSumReadWriteAnswer`, `ParseSumReadExAnswer`, `ParseSumReadEx2Answer`, `SumReadAnswerLen`, `SumReadExAnswerLen`, `SumReadWriteAnswerLen` | The results of its items |
| `ParseAddress`, `Address`, `Address.Bit` | An address of the PLC such as `%MW10` as an index group, an offset and a size |
| `GroupMemory`, `GroupMemoryBit`, `GroupMemorySize`, `GroupRetain`, `GroupRetainSize`, `GroupData`, `GroupDataSize`, `GroupDataBit0` | Index groups of the memory of the PLC |
| `GroupInput`, `GroupInputBit`, `GroupInputSize`, `GroupInputClear`, `GroupOutput`, `GroupOutputBit`, `GroupOutputSize`, `GroupOutputClear`, `GroupImageExchange`, `GroupImageWatchdog` | Index groups of the process image. Nothing here sends the ones that clear or exchange it |
| `GroupProperty` | In the entry of a symbol without an address |
| `GroupJSON`, `GroupJSONGet`, `GroupJSONSet`, `GroupJSONDelete`, `GroupJSONLength` | The JSON data interface, and the JSON document of a device |
| `ReadRequest`, `WriteRequest`, `ReadWriteRequest`, `WriteControlRequest`, `AddNotificationRequest`, `TransMode` | Requests |
| `ParseReadRequest`, `ParseWriteRequest`, `ParseReadWriteRequest`, `ParseWriteControlRequest`, `ParseAddNotificationRequest`, `AddNotificationLen` | Their decoders |
| `ParseHandle`, `AppendHandle` | Handles of symbols and notifications |
| `HandleInfo`, `CodePage.ParseHandleInfo`, `CodePage.AppendHandleInfo` | A handle with the size and the type of its symbol |
| `ParseCounted`, `AppendCounted` | Data with its length in front, as in the answer to a Read |
| `ReturnCode`, `SplitResult`, `AppendResult` | The return code at the start of every answer; a `ReturnCode` is an `error`. `ReturnCode.Documented` reports whether Beckhoff has published the code |
| `DeviceInfo`, `ParseDeviceInfo`, `DeviceState`, `ParseDeviceState`, `State` | Answers |
| `ParseNotification`, `Notification`, `Notification.Samples`, `AppendNotification`, `NotificationOverhead`, `Sample` | Notification streams, decoded one sample at a time |
| `NotificationLength`, `NotificationLengthError`, `NotificationLengthError.Short` | A stream length that does not fit |
| `Symbol`, `ParseSymbol`, `ParseSymbols` | Symbol tables |
| `SymbolFlagPersistent`, `SymbolFlagBitValue`, `SymbolFlagReference`, `SymbolFlagTypeGUID`, `SymbolFlagInterfacePointer`, `SymbolFlagReadOnly`, `SymbolFlagMethodAccess`, `SymbolFlagMethodDeref`, `SymbolFlagsContext`, `SymbolFlagAttributes`, `SymbolFlagStatic`, `SymbolFlagInitOnReset`, `SymbolFlagExtended`, `Symbol.Context` | Flags of a symbol, and the task context in them |
| `SymbolExtendedPointer`, `SymbolExtendedRedundancyIgnore`, `SymbolExtendedRefactorInfo`, `SymbolExtendedOnlineChangePointer`, `SymbolExtendedVariant`, `ExtendedFlagsUnknown` | `Symbol.ExtendedFlags`; the last says that they could not be read, also in `DataType.ExtendedFlags` |
| `UploadInfo`, `ParseUploadInfo`, `UploadInfoLen`, `UploadFlag64Bit`, `UploadFlagBaseTypes`, `UploadFlagUTF8Strings` | The size of the tables, their code page, and what the device says about itself |
| `CodePage`, `CodePageWindows1252`, `CodePageUTF8`, `CodePageASCII`, `CodePageUnknown`, `CodePage.ParseSymbol`, `CodePage.ParseSymbols`, `CodePage.ParseDataType`, `CodePage.ParseDataTypeLayout`, `CodePage.ParseDataTypes`, `CodePage.AppendSymbol`, `CodePage.AppendDataType`, `CodePage.SymbolLen`, `CodePage.DataTypeLen`, `CodePage.EncodeName`, `CodePage.DecodeName` | Names, comments and attributes in the code page of the device. `ParseDataTypeLayout` is `ParseDataType` without the comments and the methods, which it passes over by their length: for a reader that only converts values, an entry costs what is kept of it |
| `ServiceMessage`, `ServiceMessage.Append`, `ServiceMessage.Tag`, `ParseServiceMessage`, `ServiceMessageLen`, `ServiceIdentify`, `ServiceAddRoute`, `ServiceAnswer` | The datagrams of the system service |
| `ServiceTag`, `ServiceTag.Text`, `TextTag`, `TagID`, `OSVersion`, `ParseOSVersion` | Their tags; the IDs are the `Tag` constants |
| `RouteEntry`, `RouteEntry.Append`, `ParseRouteEntry`, `AppendRouteName`, `ParseRouteName`, `RouteTransportTCP`, `RouteFlags`, `RouteFlags.Names`, `RouteFlagTemporary`, `RouteFlagUnidirectional`, `RouteFlagVirtual` | An entry of the route table |
| `GroupAddRoute`, `GroupRemoveRoute`, `GroupListRoutes`, `GroupSwitchRoute`, `PortSystemService` | Where the route table is |
| `RouteSwitch`, `MQTTRoute`, `AppendRouteSwitch` | What `Device.SwitchRoute` sends |
| `GroupFileOpen`, `GroupFileClose`, `GroupFileRead`, `GroupFileWrite`, `GroupFileDelete`, `GroupFileRename`, `GroupFileFind` | Index groups of files |
| `FileMode`, `FileMode.WithRoot`, `FileMode.Root`, `FileModeRead`, `FileModeWrite`, `FileModeAppend`, `FileModePlus`, `FileModeBinary`, `FileModeText`, `FileModeEnsureDir`, `FileModeEnableDir`, `FileModeOverwrite` | The index offset of a request for a file |
| `FileRoot`, `FileRootGeneric`, `FileRootBoot`, `CheckFilePath`, `MaxFilePath` | Where a path starts, and which paths can be sent |
| `AppendFileRename`, `ParseFileRename`, `FileEntry`, `FileEntry.IsDir`, `FileEntry.Append`, `ParseFileEntry`, `FileEntryLen`, `FileAttributes` | The data of a rename and of a listing |
| `GroupSystemState`, `SystemState`, `SystemState.Append`, `ParseSystemState`, `SystemStateLen`, `GroupTargetDescription` | State and description of the system |
| `SystemState.CountsStarts`, `SystemState.RestartedSince` | Whether TwinCAT started again between two states |
| `SystemFlags`, `SystemFlags.Names`, `SystemFlags.Starts`, `SystemRouterOnly`, `SystemInOperation`, `SystemRedundant`, `SystemPrimary`, `SystemActive`, `SystemSuspended`, `SystemDataFolder` | `SystemState.Flags`, with the state of a redundant controller |
| `ProductVersion`, `ParseProductVersion`, `ProductVersionLen`, `AppendFileTime`, `ParseFileTime`, `FileTimeLen`, `ProgramStart`, `ParseProgramStart`, `MaxProgramStart`, `OffsetTargetPlatform`, `OffsetTargetProject` | Data of requests to the computer |
| `RegistryRoot`, `RegistryRoot.Group`, `RegistryRoot.DeleteGroup`, `RegistryType`, `RegistryValue`, `RegistryValue.Uint`, `RegistryValue.Texts`, `RegistryValue.Check`, `RegistryValue.Append`, `ParseRegistryValue`, `AppendRegistryName`, `AppendRegistryWrite`, `ParseRegistryWrite` | The registry |
| `ProcessorSettings`, `ProcessorSettings.Processors`, `ParseProcessorSettings`, `ProcessorSettingsLen`, `Latency`, `ParseLatency`, `LatencyLen`, `TaskCounters`, `TaskCounters.Since`, `ParseTaskCounters`, `TaskCountersLen` | The real-time system and its tasks |
| `RouterStatus`, `ParseRouterStatus`, `RouterStatusLen`, `RouterStatus64Len`, `RouterPort`, `PortAttributes`, `ParseRouterPorts`, `RouterPortLen`, `PCIID`, `ParsePCIID`, `PCIIDLen`, `PCIDevice`, `ParsePCIDevices`, `AppendPCIDevices`, `PCIDevicesLen`, `MaxPCIDevices` | The router and its search |
| `License`, `LicenseStatus`, `LicenseStatus.Valid`, `ParseLicenses`, `LicenseLen`, `LicenseNameLen`, `LicenseOrderLen` | Licences |
| `LogEntry`, `LogKind`, `ParseLogEntry`, `LogLine`, `ParseLogLine`, `MaxLogText` | The logger. The kinds are the `Log` constants |
| `EtherCATState`, `SlaveState`, `SlaveFault`, `LinkStatus`, `ParseSlaveStates`, `SlaveStateLen`, `SlaveIdentity`, `ParseSlaveIdentity`, `SlaveIdentityLen`, `FrameCounters`, `ParseFrameCounters`, `FrameCountersLen`, `ClockStatistics`, `ParseClockStatistics`, `ClockStatisticsLen` | EtherCAT |
| `EtherCATCommand`, `EtherCATCommandType`, `EtherCATCommandType.OnlyReads`, `ParseEtherCATCommand`, `EtherCATCommandLen` | A command for the bus, with 4 bytes of data |
| `CoEOffset`, `ParseCoEOffset`, `SoEOffset`, `ParseSoEOffset`, `SoEElement`, `MaxSoEDrive` | The index offsets of objects and parameters |
| `PortRouter`, `PortLicense`, `PortLog`, `PortRealtime`, `PortIO`, `PortEtherCATMaster` | AMS ports |
| `PortNC`, `GroupNCParameter`, `GroupNCState`, `GroupNCAxisParameter`, `GroupNCAxisState`, `GroupNCAxisFunction`, `GroupNCAxisCyclic`, `MaxAxisID` | The NC and its index groups. Those of an axis have its ID added |
| `OffsetNCCycleSAF`, `OffsetNCCycleSVB`, `OffsetNCAxisCount`, `OffsetNCAxisIDs`, `OffsetAxisID`, `OffsetAxisName`, `OffsetAxisType`, `OffsetAxisCycle`, `OffsetAxisUnit`, `OffsetAxisState`, `OffsetAxisReset`, `OffsetAxisStop`, `AxisNameLen`, `AxisUnitLen` | Offsets in them, and the lengths of texts |
| `AxisInfo`, `AxisType`, `AxisState`, `ParseAxisState`, `AxisStateLen`, `AxisStatus`, `AxisStatusField`, `AxisStatusField.Set`, `AxisStatusFields`, `AxisMotion` | An axis |
| `AxisContinuous`, `AxisDiscrete`, `AxisStepper`, `AxisEncoder`, `AxisPressure`, `AxisTimeBase` | Kinds of axes |
| `MotionInactive`, `MotionRunning`, `MotionOverrideZero`, `MotionConstantVelocity`, `MotionAccelerating`, `MotionDecelerating`, `MotionPrePhase`, `MotionSynchronizing`, `MotionSynchronous`, `MotionExternal1`, `MotionExternal2` | What an axis does |
| `MonitorPositionRange`, `MonitorTargetWindow`, `MonitorLoopDistance`, `MonitorMotion`, `MonitorPEHTime`, `MonitorBacklash`, `MonitorDelayedError`, `MonitorModulo`, `MonitorPositionLag`, `MonitorVelocityLag`, `MonitorEndPositionMin`, `MonitorEndPositionMax`, `MonitorCorrection` | The checks that are on, in `AxisStatus` |
| `GroupProductVersion`, `GroupStartProgram`, `GroupHostName`, `GroupSharedCores`, `GroupTime`, `OffsetTimeUTC`, `OffsetTimeLocal`, `OffsetStartHidden`, `DeviceStateShutDown`, `DeviceStateRestart`, `GroupRegistry`, `GroupRegistryDelete`, `OffsetRegistryKeys`, `OffsetRegistryValues` | Index groups, offsets and states of the system service |
| `GroupRealtime`, `OffsetRealtimeLatency`, `OffsetRealtimeLoad`, `OffsetRealtimeLoadLimit`, `OffsetRealtimeLatencyReset`, `OffsetRealtimeSettings`, `GroupTask`, `OffsetTaskCounters`, `OffsetTaskExceeded`, `GroupLog`, `OffsetLog` | Those of the real-time system, a task and the logger |
| `GroupRouterSystem`, `GroupRouterPorts`, `GroupRouterHardware`, `OffsetRouterStatus`, `OffsetRouterPorts`, `OffsetSearchPCI`, `GroupLicenseSystem`, `GroupLicenses`, `GroupLicenseName`, `GroupLicenseOrder`, `OffsetSystemID`, `OffsetPlatformID`, `OffsetVolumeLicense` | Those of the router and the licences |
| `GroupIODevices`, `OffsetIODeviceIDs`, `OffsetIODeviceCount`, `OffsetIODeviceName`, `OffsetIODeviceNetID`, `OffsetIODeviceType`, `GroupEtherCATState`, `GroupEtherCATSlaveCount`, `GroupEtherCATAddresses`, `GroupEtherCATSlaveStates`, `GroupEtherCATFrames`, `GroupEtherCATIdentity`, `GroupEtherCATErrorCounters`, `OffsetEtherCATMasterState`, `GroupEtherCATCommand`, `GroupEtherCATClocks`, `OffsetClocksClear`, `OffsetClocksStart`, `OffsetClocksStop`, `GroupCoE`, `GroupCoEList`, `GroupSoE` | Those of I/O devices, EtherCAT masters and slaves |
| `GUID`, `GUID.String` | Names a type, in `DataType.GUID` and `Symbol.TypeGUID` |
| `DataType`, `DataType.Append`, `Attribute`, `Dimension`, `EnumValue`, `OffsetNone`, `ParseDataType`, `ParseDataTypes` | Type tables |
| `TypeFlagDataType`, `TypeFlagDataItem`, `TypeFlagOversampling`, `TypeFlagBitValues`, `TypeFlagProperty`, `TypeFlagGUID`, `TypeFlagCopyMask`, `TypeFlagMethods`, `TypeFlagAttributes`, `TypeFlagEnum`, `TypeFlagStatic`, `TypeFlagAnySize`, `TypeFlagRefactor`, `TypeFlagTargets`, `TypeFlagEnumInfo`, `TypeFlagExtended` | Flags of a type or a member |
| `AttributeArrayLength` | The attribute `TcArrayLengthIs` of a pointer to an array |
| `NewTypes`, `Types`, `TypeLimits` | A table that converts values. `TypeLimits.Entries` bounds the types and members, inherited ones included; without it there is no bound but the memory. `TypeLimits.Memory` bounds the estimated memory of a table, by default 4 MiB and four times what its entries take; `client.Limits.TypeMemory` sets it for a client, where it also bounds the types of one symbol that are read one by one. `DataType.Memory` is an upper bound of what one entry keeps, with the room of its lists; the limit of the types of one symbol goes by it |
| `Bind[T]`, `Binding[T]`, `ErrMapping` | Compares a Go type with a symbol, and converts between them: `Decode`, `DecodeInto`, `Encode`, `Writable`. The client uses it; it needs no connection |
| `Types.Find` | The symbols, members and elements whose names match a pattern, one by one |
| `Types.Child`, `Types.Decode`, `Types.DecodeSymbol`, `Types.DecodeSymbolWithin`, `Types.DecodeParts`, `Types.Encode`, `Types.EncodeSymbol`, `Types.WithUTF8Strings`, `Types.WithUnknownStrings`, `Types.Declaration`, `Types.EnumName`, `Types.SizeOf`, `Types.TypeOf`, `Types.Lookup`, `Types.Composed`, `Types.AddressFlags`, `Types.CheckElementary`, `Types.List` | Its methods. Use `EncodeSymbol` for a value that is written to a symbol: the type alone does not tell that a member is an address. For a symbol of TwinCAT 2, set its type to the result of `TypeOf` first: `client` does that itself |
| `Types.SizeOfSymbol` | The size of the value of a symbol, also when the device gives 0 |
| `Types.WalkSymbol`, `ValueWalker`, `ValueWalker.BeginStruct`, `ValueWalker.Member`, `ValueWalker.EndStruct`, `ValueWalker.BeginArray`, `ValueWalker.EndArray`, `ValueWalker.Value`, `ValueWalker.Stopped` | Converts the bytes of a symbol as `DecodeSymbolWithin` does, and gives the value to the caller part by part in place of making it: the members of a structure in the order of their names, as `encoding/json` writes a map, and the elements of an array in their order. It allocates nothing for a structure or an array, so a caller that compares or writes a value needs no memory for it; the order of the members of a type is worked out once for a table. `Stopped` ends the walk early, without an error. `snapshot.Read` compares the text of a value with its bytes this way |
| `Types.EncodePointer` | An address for a pointer or a reference, which `Encode` refuses |
| `Types.Parts`, `Part` | Takes the value of a structure or a function block apart into members that can be written one by one |
| `VariantType`, `VariantName`, `Variant`, `Types.IsVariant`, `Types.CheckVariant`, `Types.DecodeVariant`, `Types.EncodeVariant` | A `VARIANT`: the value, its type, and the name under which a device gives it |
| `Method`, `Parameter`, `DataType.Methods` | The methods that a type lists |
| `MethodFlagPLCCall`, `MethodFlagCallUnlocked`, `MethodFlagNotCallable`, `MethodFlagAttributes` | `Method.Flags` |
| `ParameterFlagIn`, `ParameterFlagOut`, `ParameterFlagReference`, `ParameterFlagOutPointer`, `ParameterFlagAttributes` | `Parameter.Flags` |
| `Types.Method`, `ErrNoMethod` | Finds a method by name |
| `Types.MethodCodec`, `MethodCodec` | Checks that the values of a method can be converted safely, and converts them: `EncodeInputs`, `DecodeInputs`, `EncodeResult`, `DecodeResult`, `InputSize`, `ResultSize`, `Memory`, `Method`. `Counted` tells that an input has the length of another parameter: then `Sizes` has the sizes of one call |
| `Types.Children` | The members of a structure or the elements of an array, as symbols with an address |
| `Types.CheckBytes` | Whether bytes that were read of a symbol can be written to it again: not those of a function block, or with an address in them |
| `Types.StringEncoding` | How the program stores a `STRING` |
| `MethodAddress`, `SplitMethodAddress` | The name `instance#method` of a method, and its parts |
| `EncodeValue`, `DecodeValue`, `SizeOf`, `DataTypeID` | IEC 61131-3 elementary types and strings. `TIME`, `LTIME` and the times of day are `time.Duration`; the dates are `time.Time` in UTC and show the clock of the device, whose time zone is not known |
| `ErrMalformed`, `ErrUnsupportedType`, `ErrValue`, `ErrTypeLimit` | See [ERRORS.md](ERRORS.md) |

`Types.Decode` gives a structure as `map[string]any`, an array as `[]any` and an enumeration as its number. `Types.Encode` takes the same, every member and element included, and enumerations by name too. For a union it takes one member that fills it. It refuses pointers (`PVOID` too), function blocks and structures with bytes that no member explains: see [LIMITATIONS.md](LIMITATIONS.md#behaviour-to-know-about).

## Package `tmc`

Reads the `.tmc` file that TwinCAT writes when it builds a PLC project. It needs no device and does no I/O.

| Identifier | Purpose |
|---|---|
| `Parse`, `Options` | Reads a file. `Options.PointerSize` chooses between 32 and 64 bits when the file has both |
| `File`, `Module` | Its types, for `adscodec.NewTypes`, and the symbols of each module |
| `File.StartValues`, `StartValue`, `Unused` | What each symbol is when the PLC starts, as bytes for `Server.SetValue`, and what the file says that was not used: `Unused.Err` is `ErrStartForm`, `ErrStartPlace` or `ErrStartValue`. The values take at most `DefaultStartMemory` unless told otherwise |
| `File.Incomplete` | The types whose layout the file does not give, or not clearly. Code that needs every type should refuse a file that has any it uses |

```go
f, err := tmc.Parse(b, tmc.Options{})
types, err := adscodec.NewTypes(f.Types, adscodec.TypeLimits{})
v, err := types.Decode("ST_Motor", data)
start, unused, err := f.StartValues(0)
```

The file describes a build, and nothing in it tells whether the device runs that build. The client writes structures only with the types of the device (`Device.Types`).

## Package `tmcgen`

Writes Go code from what `tmc` reads. The same file and options give the same code, byte for byte.

| Identifier | Purpose |
|---|---|
| `Generate`, `Options` | The code for all symbols, or for those that a pattern chooses, with the types that they need. `Rename` is for two names that become one in Go, and `Size` bounds the code (`DefaultSize`). Errors: `ErrName`, `ErrPattern`, `ErrLimit` |
| `Code`, `Symbol`, `Omitted` | The file, the typed names in it, and what has no code with the reason. Look at `Omitted`: the code does not show that something is missing |

```go
code, err := tmcgen.Generate(f, tmcgen.Options{Package: "plc"})

// in a program that uses the code:
motor, err := plc.MainMotor.Read(ctx, types)   // a plc.STMotor
err = plc.MainMotorSpeed.Write(ctx, types, 12.5)
```

Before a value is read or written, the client compares the type with the one of the device: the members, and what a Go type cannot say, such as the length of a text, the bounds of an array or a range, and the names of an enumeration. `adscodec.Types.TypeText` has the text for that, and `Types.CheckType` compares it with a symbol. A tag has it as `ads:"sName,type=STRING(80)"`, also in a struct of your own, and a Go type can give it with `ADSType` (`adscodec.TypeTexter`). Another type is `adscodec.ErrMapping`. That it fits does not say that the device runs the same project.

## Package `twin`

A simulated device from the `.tmc` file of a TwinCAT project. It has the start values of the project, and runs no PLC code.

| Identifier | Purpose |
|---|---|
| `New`, `Options`, `Twin`, `DefaultAddr`, `Name` | The device. `Twin.Server` is the `server.Server` to serve and to give method handlers. `Report` lists what of the project it does not have; `Close` waits for the tasks |
| `Every`, `Task`, `TaskStats`, `MinPeriod` | A Go function that runs in a cycle. `Start` begins again after a failed step, `Stop` ends it |
| `Step`, `Get[T]`, `Set[T]`, `Do` | One run of it, or a single one. `Time` and `Count` say which one, and `Context` ends with it. What it sets is applied at its end, all of it or nothing. A `Get` or `Set` that fails makes the step fail |
| `Options.Simulated`, `Advance`, `Now` | Time that passes only when a test says so. The values and events are then the same in every run |
| `ParseScenario`, `Scenario`, `ScenarioLimits`, `DefaultCycle` | Values over time and results of methods from a JSON file, without Go code |
| `Fault`, `SetFault`, `EndFault`, `FaultCount` | Requests that are refused, late or not answered, and connections that end: for all, or for symbols, operations, a client, a time, or a number of requests. The kinds are those of `server.FaultKind` |
| `Twin.Stop`, `Twin.Start` | The state of the PLC. No task runs in between, and the time goes on |
| `Restart`, `Options.Persistent` | Start values, but for persistent symbols; connections end, and the time begins at zero |
| `OnlineChange` | Another project. What has the same name and type keeps its value, handles and subscriptions. `server.Replaced` says what ended |
| `Event`, `EventKind`, `TaskFailed`, `EventsDropped`, `FaultHappened`, `DeviceStopped`, `DeviceStarted`, `DeviceRestarted`, `ProgramChanged` | What happened in the twin, for `Options.Events` |
| `Limits`, `DefaultBudget` | Bounds. A step has a budget in real time only: in simulated time the context of `Advance` ends it |
| `ErrClosed`, `ErrLimit`, `ErrTask`, `ErrBudget`, `ErrStopped`, `ErrPanic`, `ErrScenario`, `ErrFault`, `ErrReplaced` | Errors |

## Package `ams`

Addresses and the header of AMS, the routing layer that carries ADS commands. It does no I/O.

| Identifier | Purpose |
|---|---|
| `NetID`, `ParseNetID`, `NetID.String` | The six-byte address of an AMS router, such as `192.0.2.1.1.1` |
| `Addr`, `ParseAddr`, `Addr.String` | A NetID and an AMS port, such as `192.0.2.1.1.1:851` |
| `Header`, `Header.Append`, `ParseHeader`, `HeaderLen` | The 32-byte AMS header |
| `ErrInvalidAddress`, `ErrShortHeader` | See [ERRORS.md](ERRORS.md) |

Parsing accepts the canonical text only: no leading zeros, signs or spaces. `ParseHeader` does not check `Header.Length`; check it against a limit before you allocate.

## Package `snapshot`

Keeps the values of variables in a file, compares such files with each other and with a device, and restores them. [ADR 0014](docs/adr/0014-snapshots.md) has the rules and the reasons.

| Identifier | Purpose |
|---|---|
| `Take`, `Options` | Reads the persistent variables of a device, or those that `Patterns` name, without those of `Except`. `ReadTwice` reads all again and names what changed |
| `Snapshot`, `Taken`, `Device`, `Program`, `Variable` | What was read, where and when. `Complete` reports whether every variable has its value |
| `Snapshot.Write`, `Read` | The file: JSON with the types, the values and the bytes, and a SHA-256. `Write` writes what `ReadWithin` can read, also what is over the default limits of `Read`. The bytes of every value are in the file; the text beside them is left out where it is long |
| `Diff`, `Difference`, `Status` | Compares two snapshots without a device |
| `TypeDifference` | The first thing in which two types differ, on every level |
| `Snapshot.Validate`, `Plan`, `Plan.Problems` | Compares a snapshot with a device, and writes nothing |
| `Snapshot.Restore`, `RestoreOptions`, `NoBackup` | Writes what differs, by handle. Every risk needs a consent of its own, a field of `RestoreOptions`: `OtherDevice` for another AMS address, `WhileRunning` for a PLC in Run, `UndetectedOnlineChange` for a device that does not tell about online changes, and `ByAddress` for writes to addresses when the device has no handles |
| `Result`, `Write`, `Outcome`, `Verification`, `ProblemsError` | What happened to each variable. Only `Result.Complete` says that all of it is written and verified |
| `ErrFile`, `ErrLimit`, `ErrNotFound`, `ErrNotRestorable`, `ErrOtherDevice`, `ErrState`, `ErrBackup`, `ErrOverlap` | See [ERRORS.md](ERRORS.md#snapshots) |
| `ReadWithin`, `Limits`, `DefaultFile`, `DefaultVariables`, `DefaultTypes` | `Read` takes a file of `DefaultFile` bytes (8 MiB) with `DefaultVariables` variables (20,000) and `DefaultTypes` types and members (10,000) at most: defaults for a gateway with a few hundred MiB of memory, with which reading has 77 MiB in use at one time at most. `ReadWithin` reads with other `Limits`, each up to the most below; limits above the most are `ErrLimit` |
| `MaxFile`, `MaxFile32`, `MaxVariables`, `MaxTypes` | The most that `Limits` can allow, and what a snapshot in memory can have: 256 MiB, 200,000 and 100,000. Where an address has 32 bits a file has `MaxFile32` bytes at most, 32 MiB, since reading one of `MaxFile` can have 1.42 GiB in use at one time. A file also has at most 16 enumeration values, attributes, dimensions and programs that wrote while it was taken for each type and member that its limits allow, counted together, members at most 64 deep, and the value of a variable is compared with its bytes only when the file has its text, with no more work than eight parts for each byte of that text: a text that needs more is not that of the bytes, which is `ErrFile`. The text of a value (`value`) is optional in a file: it is for people, and the bytes (`hex`) are what is compared and restored. `Write` writes it for every variable whose bytes its type describes; with the text or without it, the bytes have the size that the variable says and the size of its type where the table of the file has the type, or the file is `ErrFile`, and so is a snapshot in memory for `Write`, `Validate` and `Restore`; `Read` converts nothing for a variable without the text, and refuses a text that is not that of the bytes; `Diff`, `Validate` and `Restore` go by the bytes alone. The names of the members are exact: one in other letters, such as `Variables`, one that is not known, one that is written with an escape, and one that an object has twice are `ErrFile`. All of this is checked before the file is decoded; [LIMITATIONS.md](LIMITATIONS.md#files-and-recordings) has what reading takes of memory |

```go
s, err := snapshot.Take(ctx, plc, snapshot.Options{})
err = s.Write(file)

r, err := s.Restore(ctx, plc, snapshot.RestoreOptions{
	Backup: func(ctx context.Context, before *snapshot.Snapshot) error { return keep(before) }, // yours: there is no undo
})
if err == nil && !r.Complete() {
	// Something was refused, or has another value when it is read again: see r.Writes.
}
```

**The backup is the duty of the caller.** `Restore` hands over the values that it is about to replace, and does not look at what becomes of them. Write them to a disk and read them back before the function returns.

## Package `bootproject`

Keeps the boot directory of a device in a ZIP with a manifest and checksums, compares such archives with each other and with a device, and puts them back. [ADR 0017](docs/adr/0017-boot-project-archives.md) has the rules and the reasons.

| Identifier | Purpose |
|---|---|
| `Backup`, `Options` | Reads all files of the boot directory, without those of `Except`. Writes nothing |
| `Archive`, `Taken`, `Device`, `File` | What was read, where and when. `Complete` reports whether every file has its content and none changed meanwhile |
| `Archive.Write`, `Read` | The file. `Read` checks all of it, and writes nothing to a disk |
| `Diff`, `Difference`, `Version`, `Status` | Compares two archives by content, without a device |
| `Archive.Validate`, `Plan`, `Plan.Problems` | Compares an archive with a device, and writes nothing |
| `Archive.Restore`, `RestoreOptions`, `NoBackup` | Writes what differs or is missing. Every risk needs a consent of its own, a field of `RestoreOptions`: `OtherDevice` for another NetID, `NotInConfig` for a TwinCAT that is not in Config, and `UndetectedRestart` for a device that does not tell about its starts |
| `Result`, `Write`, `Outcome`, `ProblemsError` | What happened to each file. Only `Result.Complete` says that all of it is written and was read back |
| `ErrArchive`, `ErrLimit`, `ErrNotFound`, `ErrNotRestorable`, `ErrOtherDevice`, `ErrState`, `ErrBackup`, `ErrChanged` | See [ERRORS.md](ERRORS.md#boot-projects) |
| `MaxBytes`, `MaxFiles`, `MaxArchive` | What an archive can have; its manifest also names at most twice `MaxFiles` files that changed during the backup. `MaxArchive` is how many bytes the archive has as a file, 576 MiB: `Read` refuses a larger one, and a ZIP directory with more entries than `MaxFiles` and the manifest or with more than 512 bytes for each of them, with `ErrLimit` before it reads the directory. All of it is kept in memory. The names of the members of the manifest are exact: one in other letters, such as `Files`, one that is not known, and one that an object has twice are `ErrArchive` |

```go
system := c.SystemService(netID)
a, err := bootproject.Backup(ctx, system, bootproject.Options{})
err = a.Write(file)

r, err := a.Restore(ctx, system, bootproject.RestoreOptions{
	Backup: func(ctx context.Context, before *bootproject.Archive) error { return keep(before) }, // yours: there is no undo
})
if err != nil && r != nil {
	// The directory has files of two projects: see r.Writes. Do not start TwinCAT.
}
```

**A restore replaces the program that the machine runs after its next start.** It never starts or stops TwinCAT, deletes nothing, and stops before the first change when the device does not have a directory that the archive has files for.

## Nested modules

Two transports are Go modules of their own, each with its version, release notes and dependencies. Their identifiers are in their READMEs, and not here.

- [adsmqtt](adsmqtt/README.md): ADS over an MQTT broker. Its events are in that README, and its `Logger`, `Counters` and `Stats` in [OBSERVABILITY.md](OBSERVABILITY.md#the-transports-in-modules-of-their-own).
- [adsserial](adsserial/README.md): ADS over a serial line. Its errors are in [ERRORS.md](ERRORS.md#serial-lines), and its `Logger`, `Counters` and `Stats` in [OBSERVABILITY.md](OBSERVABILITY.md#the-transports-in-modules-of-their-own).

## Package `metrics`

What the counters are, for a metrics system. It has types only. [OBSERVABILITY.md](OBSERVABILITY.md#in-a-metrics-system) has the names and how to use them, and [ADR 0022](docs/adr/0022-metrics.md) the reasons.

| Identifier | Purpose |
|---|---|
| `Metric` | A name, help, unit and `Kind`, with a value or a `Distribution` |
| `Kind`: `Counter`, `Gauge`, `Histogram` | How the value behaves over time |
| `Distribution` | A histogram: count, sum, bounds and buckets that are not cumulative |
| `Metrics` of `client.Stats`, `client.SessionStats`, `client.SessionSubscriptionStats`, `server.Stats`, `discovery.ResponderStats` | The counters as a list, which belongs to the caller |

## Package `capture`

Says what a recording of ADS traffic has in it, from a pcap, pcapng or Network Monitor file. It opens no connection. [ADR 0019](docs/adr/0019-analysis-of-captures.md) has the rules and the reasons.

| Identifier | Purpose |
|---|---|
| `Open`, `Read` | Reads a file of up to `MaxFile` bytes. `ErrFormat` is for one that is no recording |
| `Recording` | The exchanges, the subscriptions, and where logins are |
| `Quality` (`Complete`) | What is missing in the recording or was not read. Look at it first |
| `Exchange` (`Answered`, `Failed`, `Operation`), `Item` | A request with its answer, frame numbers, time and error, and the name of the symbol behind a handle. `Item` is a part of a sum command; `MaxItems` parts and subscriptions are kept, both together, and fewer in a small recording: see [LIMITATIONS.md](LIMITATIONS.md#files-and-recordings) |
| `Subscription` | A notification and how many samples it had |
| `Recording.Traffic`, `Traffic`, `Times` | Requests, errors, bytes and response times for each client, device and kind of request |
| `Recorder`: `NewRecorder`, `Recording`, `WriteTo`, `Connection`; `Tap.Record` | The last traffic of running clients, in at most `MaxRecorder` bytes (`DefaultRecorder` when 0), as the same report without values, or with them as a pcapng file that says that it is reconstructed. [ADR 0020](docs/adr/0020-live-tracing.md) |

```go
r, err := capture.Open("problem.pcapng")
for _, e := range r.Exchanges {
	if e.Failed() {
		fmt.Println(e.Frame, e.Device, e.Operation(), e.Name, e.Code)
	}
}
```

**A recording is a secret when `Recording.Logins` is not empty**: these packets have a user name and a password in clear. The package does not return them. It does return the bytes of requests and answers, which can have values of a plant.
