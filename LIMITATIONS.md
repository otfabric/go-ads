# Limitations

## Not implemented

- Conversion to and from Go structs: a typed read gives `map[string]any` and `[]any`.
- The attributes of methods: a return value of the type `STRING` that is not ASCII is an error when the method has any. Of the other attributes, only `TcEncoding` has an effect.
- Method calls with pointers, references, interfaces, `VAR_IN_OUT`, `TcRpcLengthIs`, or an array as a parameter or return value. A structure with an array in it works. The same holds for a type that the table does not describe down to its elementary types, or that has a flag that is not known to be harmless, such as a copy mask. Such a method is refused when it is opened. No callable method of a TwinCAT device was seen yet, so this may refuse more than it has to.
- Method calls in a sum command.
- Bit fields of more than one bit: no source for their layout was found. A value with one is refused.
- The sum commands 0xF085 and 0xF086, which add and remove notifications. The published sources contradict each other about them, see [docs/STANDARDS.md](docs/STANDARDS.md#sum-commands). The server refuses them with 0x701.
- Notifications "in context" in the server: it refuses these modes. `Device.Subscribe` sends them, and no device was tested.
- Parts of a symbol that are bits, by name, in the server.
- Removing a route over UDP, and route requests with an encrypted password ([docs/STANDARDS.md](docs/STANDARDS.md#discovery-and-routes)). Over ADS, `client.Device.RemoveRoute` removes a route.
- Registration with the AMS router of a local TwinCAT. Beckhoff does not specify it on the wire, see [ADR 0008](docs/adr/0008-router-and-reconnection.md).
- In `server.Router`: forwarding to devices on other machines, the services of a router on AMS port 1, and the assignment of ports.
- File access, ADS over MQTT and Secure ADS. See [docs/ROADMAP.md](docs/ROADMAP.md).

## Behaviour to know about

- An AMS router keeps one connection for each IP address. A client on a machine that already runs an AMS router, such as TwinCAT, can break that router's connection to the device.
- A `client.Session` repeats no request, not even a read. After `ErrOutcomeUnknown` the application decides.
- When a subscription of a `client.Session` to a structure, an array or an enumeration comes back, the session reads the definition of the type and of every type in it, with one request for each, or the whole table when the device has no single types. That takes up to 16 requests more for the revision. The subscription ends with `ErrStaleTypes` when anything in them differs, and also when the device does not describe one of them, such as an enumeration for which it gives only the data type ID. A change right between that and the subscription can go unnoticed.
- When a device ended a subscription and the connection stayed, a `client.Session` does not release the old symbol handle: its number may belong to another one by then. If the device did keep it, it has one handle more until the connection ends.
- A `client.Session` gives up a connection on which nothing was ever answered, when the request timeout has passed since the first request was sent. One that has answered before, and then breaks without a word, is noticed by the operating system only, which can take minutes. Until then requests time out and no sample comes. Use a cyclic subscription where that has to be noticed sooner.
- After a loss, a `client.Session` can receive samples of its old subscriptions: a device may keep them. They are dropped and counted as `unmatched`.
- `Session.Subscribe` notices a stopped PLC from the notification without data that Beckhoff describes. Whether a device sends it in each case was not tested. When the client has no memory for that frame, or the network loses the connection with it, only the loss of the connection is noticed.
- The symbol table has to fit one frame: `client.Limits.FrameData`, 16 MiB by default.
- `TypedHandle.Write` and `Device.WriteTyped` write the whole symbol. If you read a structure, change a member and write it back, you also write back the other members, which the PLC may have changed in between. To change one member, write that: `Main.motor.speed`.
- They refuse what they could damage: pointers, `PVOID` and references, unions, function blocks and other types with methods, types without a description, and structures with bytes that no member explains. Write their members one by one. A flag of the type or of the symbol counts too. For a member it looks at the structure around it as well. `Device.WriteValue` reads no type table, so it does not notice when only the structure says that a member is an address. Whether a TwinCAT device does that was not tested.
- A type table is that of the PLC program when it was read. After an online change or a download, read it again. `Types.Check` tells when.
- **An online change can still go unnoticed.** The check is best effort, not a guarantee: only the PLC program itself could make a check and a write one step. Right before `TypedHandle.Write` and `Device.WriteTyped` write, they compare the `Revision` of the device with that of the type table: the symbol version, and the counter of online changes and the compile time that TwinCAT 3 keeps ([docs/STANDARDS.md](docs/STANDARDS.md#data-types)). They then can still write a structure with its old layout, and so change other members than you meant, unless the device refuses the handle:
  - when the change comes after the check read the counter, and before the write. The check is a series of requests and not a snapshot: after the counter, it releases the handle and reads the symbol version once more, and then the write goes out;
  - when the device does not have the counter, such as TwinCAT 2: `TypedHandle.Revision().HasOnlineChanges` is false then, and nothing else says so. The symbol and its types can then be from different programs too.
- `Types.Encode` refuses a number outside the bounds of a subrange. The bounds are in the name of the type only, such as `INT (1..5)`; when they are not numbers, a write is refused. A value that the device has outside the bounds is read as it is. Writes of bytes are not checked.
- Each `TypedHandle.Read` and `TypedHandle.Write` sends up to eight requests more, to check the revision, and up to three times that when goroutines see a change at the same time. For fast reads use `TypedHandle.Raw`, convert the bytes with `TypedHandle.Decode`, and call `TypedHandle.Check` now and then: a value from between two checks can be from another program.
- `Handle`, the sum commands and access by index group do not check the revision. They write the bytes they are given: what was a `DINT` can be a `REAL` by then, unless the device refuses the handle.
- Typed access needs a device that gives its symbol version, and that permits access to it. It fails with a device that answers 0x701, 0x702 or 0x704 to that, `Device.ReadValue` and `Device.WriteValue` included. The servers of the ads crate (0x702) and of ads-async (0x704) do. Use `Handle` with `adscodec.EncodeValue` and `adscodec.DecodeValue` there, without protection against a change of the program.
- A change that a `Handle` or a sum command runs into (0x711) does not make a `Types` stale. One that is found with a `Types`, with `Device.Revision` or when a table is read does, for every table of that device that the client read before.
- **Method calls are experimental.** Beckhoff does not publish how inputs and results are laid out. The layout here is what two independent implementations agree on; no TwinCAT device was tried.
- **A method call is no transaction.** Beckhoff documents that a method runs after the PLC program, in the computing time left in the cycle. That does not make it atomic, does not keep other tasks from the same variables, and a long one can exceed the cycle time.
- An online change between the check before a call and the call can go unnoticed, as for a write. The device can then run the method with wrong inputs and answer with a success: Beckhoff's .NET server was seen to do that. On a device without a counter of online changes, `OpenMethod` therefore needs `AllowUndetectedOnlineChange`.
- A method call is never repeated. After `ErrOutcomeUnknown` nothing tells whether it ran, unless the program has a way to ask. A method that starts something should take an identifier from the caller.
- **There are no transactions.** A set of values that the PLC program applies as a whole or not at all is being developed in `internal/transaction`, which programs outside this module cannot import. It becomes an API after it was validated with a TwinCAT device: see [docs/TRANSACTIONS.md](docs/TRANSACTIONS.md).
- A method that a function block inherits is found only if the device lists it for that type. Whether TwinCAT does was not tested.
- An open method costs up to 17 requests for each call, 16 of them to check the revision, and more when goroutines see a change at the same time.
- The order of members and the bytes between them come from the device, not from alignment rules here.
- A `STRING` is Latin-1, or UTF-8 when its declaration has the attribute `TcEncoding` with that value. Text that is not ASCII is neither written nor read when it is not clear which it is: the attributes cannot be read, name another encoding, or belong only to a type such as `TYPE T_Text : STRING`. So it is with `Device.ReadValue` and `Device.WriteValue` for a member of a structure, unless the device gives the attribute with the member: use the type table there. `adscodec.DecodeValue` and `Types.Decode` see only a type, and read a `STRING` as Latin-1.
- A `STRING` that should be UTF-8 and is not valid is an error, also when the PLC program cut it in the middle of a character. Read its bytes with a `Handle`.
- Names, comments and attributes are converted as Latin-1. The code page a device reports is not used.
- A function block or a structure that extends another type has the members of both, whether the device lists them all or only its own. Which of the two TwinCAT does was not tested. When the table does not describe the type that is extended, the value is refused. When it has an entry for it without members, as for an empty function block, a read leaves out the bytes of that type and a write is refused.
- The server sends the first sample of a subscription 20 ms after it wrote the answer, or one cycle if that is shorter. AdsLib drops a sample that comes before it has stored the handle, and ADS has no message that says when a client is ready. So the pause makes a lost first sample unlikely, but a client or network that stalls for longer can still lose it. With notifications on change, such a client sees the value when it changes next; one that must not miss it reads the symbol after it subscribed.
- The server refuses a subscription whose sample does not fit one frame: `server.Limits.FrameData` less 28 bytes.
- `SumRead` does not say how many bytes the device had for an item. A value shorter than asked for is filled up, so ask for the size of the symbol, or use `SumReadEx` or `SumReadEx2`. No independent server has 0xF084.
- `SumReadAll` sends several commands for a long list, so its values are not all from one moment. There is no such function for writes: a part of them could succeed.
- A date or a time has no time zone on the wire: a `time.Time` here is in UTC and shows the clock of the device. What is no such value is given as its number, a `uint64`: an `LTIME` of more than 292 years, a time of day of 24 hours or more, a `DATE` that is not at midnight, and an `LDATE` or `LDT` with the highest bit set. Beckhoff has two ranges for these, 1677 to 2262 and 1970 to 2554, so such a number can be a date before 1970 or after 2262; a write of such a date is refused.
- A sum write is not atomic: an item that fails does not undo the others.
- `SumWrite` with the index groups and offsets of symbols can write to other symbols after an online change. `SumWriteHandles` uses handles, which the device can refuse then. Neither protects a structure whose layout changed.
- `SumOpen`, `SumReadHandles`, `SumWriteHandles` and `SumClose` do not fall back to single requests on a device without sum commands.
- `Handle.Close` waits for the operations that use the handle.
- The server looks at values once in each cycle, so a value that changes twice within a cycle gives one sample.
- The server collects samples for the maximum delay that a client asks for, and sends them in one frame. It sends them sooner when the frame has 4 KiB, when the batches of a connection take 1 MiB, or when memory is short. A larger sample goes alone, and at once.
- A device can send all samples of a maximum delay at once. `SubscribeRequest.QueueSamples` has to hold them, or samples are lost.
- Devices were seen to answer a wrong password over UDP with a message that is not valid. `discovery.AddRoute` then returns `ErrOutcomeUnknown` with `ErrInvalidAnswer`, and only the text of the error speaks of the password. ads-async understands only that form, so it reports a timeout when `discovery.Responder` refuses it.
- `discovery` ignores an answer that does not repeat the invoke ID of the request. Some devices are reported to send another one.
- `discovery` uses IPv4 only, and texts in ASCII only.
- `discovery.Responder` does not add routes to a `server.Server`, whose routes are fixed when it is made.
- A device may confirm that it removed a route and keep it: list the routes to be sure.
- `ams.ParseHeader` does not check the data length against the input or a limit; the caller must.

- `tmc` does not know what a device runs. Two builds of a project can have the same names with other layouts.
- `tmc` gives symbols without an index group and offset, and leaves out methods, properties, initial values, and attributes other than `TcEncoding`.
- `tmc` reads UTF-8 and ISO-8859-1. It refuses files of more than 64 MiB, with more than a million elements for types, members, symbols and the like, with a name of more than 4096 bytes, or whose types and symbols take more than 128 MiB, where every use of a type counts with its name. The largest file seen has 350 KB, and the longest type name 87 bytes.
- `tmc` refuses a file that declares a type with the name of an elementary type, or one that starts with `ARRAY`, `POINTER TO` or `REFERENCE TO`, and one with a document type declaration.

## Verification

- `tmc` was tested with files of public projects, three of them in this repository. No type table of a device was at hand for the same build, so whether a device gives every type the same name and layout was not tested.

- No test ran against a TwinCAT runtime or a Beckhoff device, and [none is planned](docs/ROADMAP.md#evidence). So `client.Session` was not tested with a PLC that stops, starts or gets a download. What happens to handles and types in an online change was not tested either, nor whether a device lets every client read the counter of online changes.
- Types were tested with those of the ads-interop fixtures, and with a table that another project recorded from TwinCAT 3.1.4026. Unions, bit members and subranges were not read from another implementation.
- The route table over ADS (`Routes`, `AddRoute`, `RemoveRoute` of `client.Device`) was tested only against handlers written here. Its layout comes from two open-source implementations.
- Adding a route over UDP was tested against a server that checks the user but keeps no route. That shows that the messages are right, not that a TwinCAT device installs the route.
- Search was tested on loopback, not with a broadcast on a network.
- WriteControl was tested with servers that only store the state, and that ignore the data.
- PLC4X looks up elementary types in the type table too. Without entries for them it reads and writes such symbols only as bytes.
- The unit of the times of a notification is 100 ns, as in AdsLib and the .NET packages. Another page of Beckhoff says 1 ms, and no TwinCAT device was asked: see [docs/STANDARDS.md](docs/STANDARDS.md#observed).
- No independent server gives an error for a single item of a sum read. The client is tested with answers of TwinCAT 2.11 and 3.1.4026 that another project recorded.
- `SumOpen` as a whole was tested only against the server of this module. No reference server has both sum commands and entries of symbols: against ads-rs, handles, the write by handle and its errors were tested one by one.
- Method calls were tested with Beckhoff's .NET packages in both directions, and with ads-client against the server here. What a device answers to a wrong input length, or to a call after an online change, is not known.
- Certification: none.
