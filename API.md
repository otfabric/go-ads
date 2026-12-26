# API

The reference with every signature is on [pkg.go.dev](https://pkg.go.dev/github.com/otfabric/go-ads). Until v1.0.0 a minor version may change it; [RELEASE.md](RELEASE.md) says how to migrate.

## Package `client`

| Identifier | Purpose |
|---|---|
| `Dial`, `DefaultPort`, `Client` | One connection to an AMS router; share it between goroutines and devices |
| `Client.LocalAddr` | The AMS address of the client |
| `Client.Device`, `Device` | One AMS address behind the router |
| `Device.Info`, `Device.State`, `Device.WriteControl` | Name and version, ADS state, a request to change the state |
| `Device.Read`, `Device.Write`, `Device.ReadWrite` | Access by index group and offset |
| `Device.SumRead`, `Device.SumWrite`, `Device.SumReadWrite` | Several of them in one command, with a result for each item |
| `Device.Routes`, `Device.AddRoute`, `Device.RemoveRoute` | The route table of a TwinCAT device, through its system service (`adscodec.PortSystemService`) |
| `Device.Symbols`, `Device.Symbol` | The symbol table, or one entry |
| `Device.ReadValue`, `Device.WriteValue` | One access to a symbol of an elementary type or a string, with conversion and the checks of `TypedHandle` |
| `Device.Types`, `Types` | The type table of a device, tied to the device, the client and the revision of the program |
| `Device.ElementaryTypes` | `Types` with the elementary types and strings only, without reading the table of the device |
| `Device.Revision`, `Types.Revision`, `Revision` | What tells one state of a PLC program from another: symbol version, count of online changes, compile time, and which of them the device has. A series of observations, not a snapshot |
| `Types.List`, `Types.Lookup`, `Types.SizeOf`, `Types.EnumName`, `Types.Decode`, `Types.Encode` | Read it and convert with it, as with an `adscodec.Types` |
| `Types.Method` | The description of a method, if it can be called. Sends nothing |
| `Types.Check` | Whether the revision has changed since. Once anything found a change, the table is stale for all that use it |
| `Device.OpenTyped`, `TypedHandle` | Repeated access to a symbol with its types. The symbol, the types and their revision belong together. `Read` and `Write` check the revision each time; `Check`, `Symbol`, `Types`, `Revision`, `Close`; `Raw` is the `Handle` below |
| `Device.OpenMethod`, `MethodHandle` | **Experimental.** Calls of a method of a function block. `Call` takes the inputs by name, checks the revision before and after, and sends the call once; `Method`, `Check`, `Types`, `Revision`, `Close` |
| `Device.CallMethod`, `MethodResult` | The same for one call; the return value and the outputs by name |
| `AllowUndetectedOnlineChange`, `MethodOption` | Permits calls on a device without a counter of online changes |
| `WithInputCheck` | A check of the application on the encoded inputs of each call, before it is sent. It gets the bytes that go out |
| `Device.ReadTyped`, `Device.WriteTyped` | The same for one access |
| `Device.Open`, `Handle` | Repeated access to the bytes of a symbol, without conversion and without checks |
| `Device.SumOpen`, `OpenResult`, `Device.SumClose` | Open and close several symbols with sum commands |
| `Device.SumReadHandles`, `Device.SumWriteHandles`, `HandleWrite` | Read or write several open symbols in one command, by handle |
| `Device.Subscribe`, `Handle.Subscribe`, `SubscribeRequest`, `Subscription`, `Sample` | Notifications, with a queue and an `OverflowPolicy` (`DropOldest`, `FailOnOverflow`) for each subscription |
| `Subscription.Unsubscribe`, `Done`, `Wait`, `Err`, `Lost` | The end of a subscription, and how many samples its queue dropped |
| `Client.Close`, `Disconnected`, `Done`, `Wait`, `Err` | The end of a connection |
| `Client.Stats` | Counters, see [OBSERVABILITY.md](OBSERVABILITY.md) |
| `WithLocalAddr`, `WithRequestTimeout`, `WithFrameTimeout`, `WithLimits`, `WithLogger`, `WithDialer` | Options (`Option`, `Limits`) |
| `WithCompatibility`, `Compatibility`, `DotNetNotificationLength` | Accept a known deviation |
| `ErrNotSent`, `ErrOutcomeUnknown`, `ErrTimeout`, `ErrClosed`, `ErrConnectionLost`, `ErrLimit`, `ErrInvalidAnswer`, `ErrOverflow`, `ErrHandler`, `ErrNoHandle`, `ErrHandleClosed`, `ErrStaleTypes`, `ErrProgramChanged`, `ErrNoOnlineChangeDetection`, `ErrMethodResultUnavailable` | See [ERRORS.md](ERRORS.md) |

A client does not reconnect and never repeats a request. `Close` and `Unsubscribe` do not wait for a notification handler; `Done` and `Wait` do.

## Package `transaction`

**Experimental**, with version 0 of a contract that no TwinCAT device was tried with ([ADR 0007](docs/adr/0007-plc-side-transactions.md)). The device needs a function block that follows it.

| Identifier | Purpose |
|---|---|
| `Open`, `Block`, `Schema` | A function block instance that takes transactions. `Open` checks the contract, the schema of the values, and that the device tells about online changes |
| `Block.Prepare`, `Receipt` | Makes a transaction for values and changes nothing. The receipt identifies it: store it as JSON before you submit. Its checksum finds accidental damage, and not a change made on purpose. `Device`, `Instance`, `String` |
| `Block.Submit` | Sends the values once, after it compared their bytes with the digest of the receipt, and waits until the program has decided or the context ends |
| `Status`, `Cancel` | Ask about a transaction, or make sure that it is not applied from now on. They need a connection and a receipt, also in another process and after an online change |
| `Result`, `Outcome`, `Reason` | What is known: `Applied`, `Rejected` with `ReasonRevision`, `ReasonValues` or `ReasonRestart`, `Cancelled`, `Pending`, `NotSent`, `Unknown`; `Outcome.Final` |
| `ErrPending`, `ErrIncompatible`, `ErrNoTransactions`, `ErrValuesChanged`, `ErrReceipt`, `ErrClosing`, `ErrFull`, `ErrGenerationEnded`, `ErrNoRecord`, `ErrOtherTransaction` | See [ERRORS.md](ERRORS.md#transactions) |

Without an error the outcome is final. It can be `Rejected`, so look at it. A transaction is never submitted twice by the package, and there is no fallback to an ordinary write.

## Package `server`

| Identifier | Purpose |
|---|---|
| `New`, `Server` | One ADS device |
| `WithRoute`, `InsecureAllowAnyClient` | Who may connect; without either, nobody |
| `AddSymbol`, `Symbol`, `SymbolGroup`, `Value`, `SetValue` | Symbols, all in one index group; a client can write those with `Writable` only |
| `AddTypes` | Describe the types of symbols, before the symbols are added: a type that would change what an existing symbol says is refused. Clients can then convert structures, and reach a part such as `Main.motors[1].speed` by name |
| `HandleRead`, `HandleChange`, `HandleControl`, `Handler`, `Request` | Application code for index groups and for WriteControl |
| `HandleMethod`, `MethodHandler`, `Call`, `Result` | Application code for a method of a symbol whose type lists it |
| `SetState`, `State` | The ADS state |
| `ListenAndServe`, `Serve`, `Close`, `Done`, `Wait` | Lifecycle; `DefaultAddress` is on loopback |
| `Stats`, `WithEvents`, `Event`, `EventKind` | See [OBSERVABILITY.md](OBSERVABILITY.md) |
| `WithInfo`, `WithLimits`, `WithHandlerTimeout`, `WithFrameTimeout`, `WithMinCycle` | Options (`Option`, `Limits`) |
| `WithCompatibility`, `Compatibility`, `DotNetAddNotification` | Accept a known deviation |
| `ErrClosed`, `ErrSymbol`, `ErrType` | See [ERRORS.md](ERRORS.md) |

## Package `discovery`

The system service of a device on UDP port 48899.

| Identifier | Purpose |
|---|---|
| `Identify`, `Device`, `Version` | Who a device says it is |
| `Search`, `Broadcasts` | Every device that answers; the broadcast addresses of this machine's networks |
| `AddRoute`, `Route`, `InsecureSendPasswordInClear` | Ask a device to add a route, with a user name and password in clear |
| `WithTimeout`, `WithLocalAddress`, `WithMaxDevices` | Options (`Option`) |
| `NewResponder`, `Responder`, `Info`, `RouteHandler`, `RouteRequest` | The other side: answers for one device |
| `Responder.ListenAndServe`, `Serve`, `Close`, `DefaultAddress`, `DefaultPort` | Its lifecycle; `DefaultAddress` is on loopback |
| `ErrPasswordInClear`, `ErrNotSent`, `ErrOutcomeUnknown`, `ErrTimeout`, `ErrInvalidAnswer`, `ErrLimit`, `ErrClosed` | See [ERRORS.md](ERRORS.md) |

Every call sends each datagram once and repeats nothing. `Close` does not wait for a route handler.

## Package `adscodec`

The data of the ADS commands. It does no I/O.

| Identifier | Purpose |
|---|---|
| `CmdReadDeviceInfo`, `CmdRead`, `CmdWrite`, `CmdReadState`, `CmdWriteControl`, `CmdAddNotification`, `CmdDeleteNotification`, `CmdNotification`, `CmdReadWrite` | Command IDs |
| `FlagResponse`, `FlagCommand`, `Flags` | State flags of the AMS header |
| `GroupHandleByName`, `GroupValueByName`, `GroupValueByHandle`, `GroupReleaseHandle`, `GroupInfoByName`, `GroupSymbolVersion`, `GroupInfoByNameEx`, `GroupSymbolUpload`, `GroupUploadInfo`, `GroupTypeUpload`, `GroupTypeByName`, `GroupUploadInfo2` | Index groups of the symbol services |
| `GroupSumRead`, `GroupSumWrite`, `GroupSumReadWrite` | Index groups of the sum commands |
| `AppendSumReadRequest`, `AppendSumWriteRequest`, `AppendSumReadWriteRequest`, `ParseSumReadRequest`, `ParseSumWriteRequest`, `ParseSumReadWriteRequest` | The items of a sum command |
| `SumResult`, `SumResult.Err`, `ParseSumReadAnswer`, `ParseSumWriteAnswer`, `ParseSumReadWriteAnswer`, `SumReadAnswerLen`, `SumReadWriteAnswerLen` | The results of its items |
| `ReadRequest`, `WriteRequest`, `ReadWriteRequest`, `WriteControlRequest`, `AddNotificationRequest`, `TransMode` | Requests |
| `ParseReadRequest`, `ParseWriteRequest`, `ParseReadWriteRequest`, `ParseWriteControlRequest`, `ParseAddNotificationRequest`, `AddNotificationLen` | Their decoders |
| `ParseHandle`, `AppendHandle` | Handles of symbols and notifications |
| `ParseCounted`, `AppendCounted` | Data with its length in front, as in the answer to a Read |
| `ReturnCode`, `SplitResult`, `AppendResult` | The return code at the start of every answer; a `ReturnCode` is an `error` |
| `DeviceInfo`, `ParseDeviceInfo`, `DeviceState`, `ParseDeviceState`, `State` | Answers |
| `ParseNotification`, `Notification`, `Notification.Samples`, `AppendNotification`, `NotificationOverhead`, `Sample` | Notification streams, decoded one sample at a time |
| `NotificationLength`, `NotificationLengthError`, `NotificationLengthError.Short` | A stream length that does not fit |
| `Symbol`, `ParseSymbol`, `ParseSymbols` | Symbol tables |
| `SymbolFlagPersistent`, `SymbolFlagBitValue`, `SymbolFlagReference`, `SymbolFlagTypeGUID`, `SymbolFlagInterfacePointer`, `SymbolFlagReadOnly` | Flags of a symbol |
| `UploadInfo`, `ParseUploadInfo`, `UploadInfoLen` | The size of a symbol table |
| `ServiceMessage`, `ServiceMessage.Append`, `ServiceMessage.Tag`, `ParseServiceMessage`, `ServiceMessageLen`, `ServiceIdentify`, `ServiceAddRoute`, `ServiceAnswer` | The datagrams of the system service |
| `ServiceTag`, `ServiceTag.Text`, `TextTag`, `TagID`, `OSVersion`, `ParseOSVersion` | Their tags; the IDs are the `Tag` constants |
| `RouteEntry`, `RouteEntry.Append`, `ParseRouteEntry`, `AppendRouteName`, `RouteTransportTCP`, `RouteFlagTemporary` | An entry of the route table |
| `GroupAddRoute`, `GroupRemoveRoute`, `GroupListRoutes`, `PortSystemService` | Where the route table is |
| `DataType`, `DataType.Append`, `Dimension`, `EnumValue`, `OffsetNone`, `ParseDataType`, `ParseDataTypes` | Type tables |
| `TypeFlagDataType`, `TypeFlagDataItem`, `TypeFlagBitValues`, `TypeFlagProperty`, `TypeFlagGUID`, `TypeFlagCopyMask`, `TypeFlagMethods`, `TypeFlagAttributes`, `TypeFlagEnum`, `TypeFlagStatic` | Flags of a type or a member |
| `NewTypes`, `Types`, `TypeLimits` | A table that converts values |
| `Types.Decode`, `Types.Encode`, `Types.EncodeSymbol`, `Types.EnumName`, `Types.SizeOf`, `Types.Lookup`, `Types.Composed`, `Types.AddressFlags`, `Types.CheckElementary`, `Types.List` | Its methods. Use `EncodeSymbol` for a value that is written to a symbol: the type alone does not tell that a member is an address |
| `Method`, `Parameter`, `DataType.Methods` | The methods that a type lists |
| `MethodFlagPLCCall`, `MethodFlagCallUnlocked`, `MethodFlagNotCallable`, `MethodFlagAttributes` | `Method.Flags` |
| `ParameterFlagIn`, `ParameterFlagOut`, `ParameterFlagReference`, `ParameterFlagAttributes` | `Parameter.Flags` |
| `Types.Method`, `ErrNoMethod` | Finds a method by name |
| `Types.MethodCodec`, `MethodCodec` | Checks that the values of a method can be converted safely, and converts them: `EncodeInputs`, `DecodeInputs`, `EncodeResult`, `DecodeResult`, `InputSize`, `ResultSize`, `Memory`, `Method` |
| `MethodAddress`, `SplitMethodAddress` | The name `instance#method` of a method, and its parts |
| `EncodeValue`, `DecodeValue`, `SizeOf`, `DataTypeID` | IEC 61131-3 elementary types and strings |
| `ErrMalformed`, `ErrUnsupportedType`, `ErrValue`, `ErrTypeLimit` | See [ERRORS.md](ERRORS.md) |

`Types.Decode` gives a structure as `map[string]any`, an array as `[]any` and an enumeration as its number. `Types.Encode` takes the same, every member and element included, and enumerations by name too. It refuses pointers (`PVOID` too), unions, function blocks and structures with bytes that no member explains: see [LIMITATIONS.md](LIMITATIONS.md#behaviour-to-know-about).

## Package `tmc`

Reads the `.tmc` file that TwinCAT writes when it builds a PLC project. It needs no device and does no I/O.

| Identifier | Purpose |
|---|---|
| `Parse`, `Options` | Reads a file. `Options.PointerSize` chooses between 32 and 64 bits when the file has both |
| `File`, `Module` | Its types, for `adscodec.NewTypes`, and the symbols of each module |
| `File.Incomplete` | The types whose layout the file does not give, or not clearly. Code that needs every type should refuse a file that has any it uses |

```go
f, err := tmc.Parse(b, tmc.Options{})
types, err := adscodec.NewTypes(f.Types, adscodec.TypeLimits{})
v, err := types.Decode("ST_Motor", data)
```

The file describes a build, and nothing in it tells whether the device runs that build. The client writes structures only with the types of the device (`Device.Types`).

## Package `ams`

Addresses and the header of AMS, the routing layer that carries ADS commands. It does no I/O.

| Identifier | Purpose |
|---|---|
| `NetID`, `ParseNetID`, `NetID.String` | The six-byte address of an AMS router, such as `192.0.2.1.1.1` |
| `Addr`, `ParseAddr`, `Addr.String` | A NetID and an AMS port, such as `192.0.2.1.1.1:851` |
| `Header`, `Header.Append`, `ParseHeader`, `HeaderLen` | The 32-byte AMS header |
| `ErrInvalidAddress`, `ErrShortHeader` | See [ERRORS.md](ERRORS.md) |

Parsing accepts the canonical text only: no leading zeros, signs or spaces. `ParseHeader` does not check `Header.Length`; check it against a limit before you allocate.
