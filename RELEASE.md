# Release notes

Each release gets a section here before it is made. The Release workflow publishes that section as the notes of the GitHub release, and stops when it is missing. Until v1.0.0 a minor version may change the API; its notes then say how to migrate.

## v0.11.1

**Status:** draft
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
