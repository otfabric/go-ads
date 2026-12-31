# Feature status

Levels: **tested** (in this repository), **independently verified** (against an implementation not written here, see [INTEROPERABILITY.md](../INTEROPERABILITY.md)). Nothing is certified, and nothing was tested against a TwinCAT runtime. [Recorded devices](#recorded-devices) has what recordings of devices show.

| Feature | Client | Server |
|---|---|---|
| ReadDeviceInfo, ReadState | independently verified | independently verified |
| Read, Write, ReadWrite | independently verified | independently verified |
| WriteControl | independently verified; what a device does with the data was not tested | independently verified, without data |
| Symbol table, handles, access by name | independently verified | independently verified |
| Conversion of elementary types and strings, times and dates too | independently verified at the limits of each type | independently verified, same |
| Notifications on change | independently verified | independently verified |
| Cyclic notifications | independently verified; the unit of the time not with TwinCAT | independently verified, same |
| Several samples in a frame, maximum delay | tested | independently verified |
| Notifications of the symbol version (0xF008) | tested | independently verified |
| State of the device by notification (0xF100) | tested | tested |
| `STRING` in UTF-8 for a whole program | tested | independently verified, with the .NET client |
| Names and comments in UTF-8 | tested | independently verified |
| Notifications in context, also of a task by its number | tested, with the server here. No other implementation takes them | tested: taken for symbols, and sampled as without a context. Another task number than that of the symbol, and an address that is no symbol, are refused |
| Allow list of clients | n/a | independently verified for clients with a route; refusal tested |
| Sum read without results (0xF080, offset 0) | not offered: it hides which item failed | tested |
| Sum read (0xF080) | independently verified; with a failing item against recorded answers of devices only | independently verified, with a failing item too |
| Sum write (0xF081), sum read-write (0xF082) | independently verified, with a failing item too | independently verified, with a failing item too |
| Sum read with lengths (0xF083) | tested | independently verified, with a failing item too |
| Sum read with only the bytes read (0xF084) | tested | independently verified, with a failing item too |
| Sum add and delete notification (0xF085, 0xF086) | tested | independently verified with ads-rs, with a failing item too; with the .NET client for handles that are not there |
| Single requests in place of a sum command, when asked for | independently verified with the .NET server | n/a |
| Type table (0xF00E) | independently verified; a table recorded from TwinCAT 3.1.4026 too | independently verified |
| One type by name (0xF011), one value by name (0xF004) | tested | independently verified for the value |
| Reading structures, arrays, enumerations and aliases | independently verified, types of the fixture | independently verified, same |
| Writing them | independently verified, types of the fixture | independently verified, same |
| Reading and writing nested structures, and arrays with two dimensions | independently verified | independently verified |
| Values as Go types: structures, arrays and nested ones | independently verified | n/a |
| Several variables by name or open, with a result for each | tested; the sum commands below it independently verified | n/a |
| More reads or writes than one sum command takes | tested; each command independently verified | n/a |
| A server with the symbol table of another device (`Server.AddSymbols`) | n/a | tested |
| Types and symbols from a `.tmc` file | tested, with files of three projects | independently verified for one project, with .NET and ads-client: names, types and sizes of all symbols, and values of some |
| Start values and callable methods from a `.tmc` file | tested; the start values of two projects of Beckhoff agree with their PLC sources | n/a |
| A simulated device with tasks and scenarios (`twin`) | n/a | tested: the same values in 100 runs in simulated time, and whole steps for reads, sums and subscriptions under contention |
| Faults, restarts and online changes on demand (`server.SetFaults`, `Server.Restart`, `Server.OnlineChange`, `twin`) | n/a | tested, with our client against our server: each kind for each operation, and what survives each change |
| Writes that the application accepts first (`Server.HandleWrite`), and symbols that cannot be read for a time (`Server.SetUnreadable`) | n/a | tested, with our client against our server: each way to write and to read, sums and subscriptions. What other clients do with the sample without data was not tried |
| Go code from a `.tmc` file (`tmcgen`) | tested: every symbol of three projects read and written back, against the server of this module | n/a |
| Subscriptions to an address in an index group of the application | independently verified, as any other | tested |
| Search for symbols, members and elements by pattern | independently verified for a member | n/a |
| Handle, size and type in one request (long answer of 0xF003) | tested | independently verified, with ads-client |
| Reading unions, bit members, subranges and addresses | tested, with recorded types | unions, bits, subranges, pointers and references with their targets independently verified, with .NET and ads-client |
| Writing a union, the members of a function block, and an address | tested | the first two independently verified as single writes by name; an address tested |
| Single bits by name | tested | independently verified, with .NET and ads-client |
| `VARIANT` | tested, with bytes that the .NET client sent | independently verified with the .NET client: it reads all, and writes a string and an empty one |
| Properties by name | tested | independently verified, with the .NET client |
| Oversampling arrays: the element for all samples | tested | independently verified, with the .NET client |
| An array whose length another variable has | tested | tested; the .NET client reads the declared part only |
| Memory and process image by address | tested; bytes of `%M` independently verified | the same |
| The end of symbol and type entries: extended flags, task, comments of values | tested; no recording has them | tested |
| Symbols of older devices, without 0xF00F and 0xF009 | tested; the .NET server and ads-async have no 0xF00C | n/a |
| JSON data interface and JSON document | tested. No other implementation has them | tested; the application answers |
| Axes of the NC: state, flags, reset and stop | tested. No other implementation has them | tested |
| Parts of a symbol by name, such as `Main.motor.speed` | independently verified: the device finds them | independently verified |
| Method calls, with arrays and `VAR_IN_OUT` | independently verified, methods of the fixture | independently verified, same |
| Method calls with a pointer to bytes of a given length | tested | tested, also with the bytes that the .NET client sent |
| Transactions applied by the PLC program, contract version 0 | tested, with the reference server and a program of ads-interop, not with TwinCAT | internal reference server, for tests |
| Reconnection, with subscriptions by name | independently verified for a lost connection; a program that stops or changes: tested, not with TwinCAT | n/a |
| Several devices behind one address | independently verified | independently verified |
| A program on a local router: TCP and Unix socket | independently verified, on the .NET router | independently verified, on the .NET router and with four clients of others |
| Router for local programs | n/a | independently verified, with programs of .NET, ads-rs and ads-client |
| Forwarding to a device on another machine | n/a | independently verified, with the eight clients and the servers of .NET, ads-rs, ads-async and pyads; over plain ADS, and with Secure ADS on both sides |
| A restart of the device while the connection stays; restart and wait | tested | with handlers of the application |
| Delete notifications of an earlier connection | tested | n/a |
| Connect with an address only, and add a route | tested; the steps independently verified | n/a |
| Names of route flags and system flags | tested | n/a |
| Description, full host name and fingerprint in the identification | tested | tested |
| Identification (UDP) | independently verified | independently verified |
| Search by broadcast (UDP) | tested on loopback | tested on loopback |
| Adding a route with a password (UDP) | independently verified, refusal too | independently verified, refusal too |
| A route over MQTT of a device enabled and disabled (`Device.SwitchRoute`, `RouteService.Switch`) | tested. No server of another implementation has the service | independently verified, with aioads |
| Route table over ADS: list, add, remove | the list independently verified, with Beckhoff's package SystemServer; add and remove tested | tested |
| Files: open, read, close | independently verified, with one file that never changes | independently verified, also what is on the disk |
| Files: write a whole file, append, delete | tested, with the file server of ads-interop, whose files are our own code; AdsLib reads the content back | independently verified, also what is on the disk |
| Files: rename, with and without replacing | the same | independently verified with AdsLib, also what is on the disk |
| Files: list a directory | tested, with the same server | independently verified |
| State of the system service (index group 240) | tested, with the same server | `Server.ServeSystemState`: tested, and its answer read by Beckhoff .NET |
| Target description (700) | independently verified, with Beckhoff's package SystemServer | tested; the same bytes as recorded |
| Registry: list, read, write and delete keys and values | tested | independently verified with Beckhoff's adstool, also what is in the registry after an import. One value by name: tested, the same bytes as recorded from devices |
| Licences | tested | independently verified with Beckhoff's adstool |
| Real-time system: settings, latency and its reset, shared cores | tested | independently verified with Beckhoff's adstool, also what the application was asked for |
| Load of the processor, counters of a task, name of the computer | tested | tested; the same bytes as recorded from devices |
| PCI search and EtherCAT masters among the I/O devices | tested | independently verified with Beckhoff's adstool |
| EtherCAT master: addresses and states of the slaves, clocks, and the command that counts slaves | tested | independently verified with Beckhoff's adstool |
| EtherCAT master: its own state and changing states, frame counters, errors and identity of slaves, other commands | tested | tested |
| Objects (CoE) and drive parameters (SoE) of a slave, hardware diagnosis | tested | tested |
| Starting a program | tested | independently verified with Beckhoff's adstool: path, directory, arguments and hidden |
| Messages of the logger | tested | independently verified with ads-async: time, port, sender and text, not the kind of a message |
| Lines of one's own for the logger, memory and ports of a router, version of TwinCAT, project, clock of the device (one source), shutdown | tested | tested |
| Position in a file, directories | not implemented | not implemented |
| Secure ADS: shared CA | independently verified, with Beckhoff's .NET router | independently verified, with Beckhoff's .NET router and AdsLib |
| Secure ADS: fingerprint | independently verified as far as the test target of AdsLib goes: the handshake, the identification and the state | independently verified, with Beckhoff's .NET router and AdsLib |
| Secure ADS: a login that adds a route | tested; no independent server that accepts one is known | independently verified, with AdsLib and Beckhoff's .NET router |
| Secure ADS: pre-shared key | not implemented: `crypto/tls` of Go has no external keys | not implemented |
| ADS over MQTT, in the module [adsmqtt](../adsmqtt/README.md) | independently verified, with Beckhoff's .NET server | independently verified, with Beckhoff's .NET client and aioads |
| ADS over a serial line, in the module [adsserial](../adsserial/README.md) | tested, also with the example of Beckhoff. No other implementation has it | tested |
| ADS over MQTT: TLS, login and rights at the broker | tested, with Mosquitto | tested, with Mosquitto |

Packages that work through the client. They have no server side of their own:

| Feature | Evidence |
|---|---|
| Snapshots of persistent variables (package `snapshot`): take, compare, validate, restore | independently verified with Beckhoff's .NET server: all variables saved, four changed and restored. A restore that is cut at each request: tested, with the server here |
| Archives of the boot project (package `bootproject`) | tested, with the server here only |
| A recording explained (package `capture`) | tested with the [recorded traffic](#recorded-devices) of devices: its counts are those of the manifest, which was compared with Wireshark (tshark 5.0.1). Every night the same for the recordings that are not in the repository |
| The traffic of a running client (`capture.Recorder`, `client.WithRecorder`) | tested, with TCP. Every night its file is compared with what tshark 5.0.1 finds in it, for TCP and for TLS. With MQTT and a serial line it was tried once by hand ([ADR 0020](adr/0020-live-tracing.md)): no test in the repository |

## Recorded devices

What the [recorded traffic](../testdata/captures/README.md) of Beckhoff devices and TwinCAT installations has. A recording was replayed and is no test against a device, so it changes no level above. That the server gives the same answer means that it frames and dispatches like the device: most of the answers were given to it for the test. The sum read went through the client as a `ReadWrite`, and not through `SumRead`.

**Request and answer, replayed with the client and the server:**

| Feature | Recorded from | Client | Server |
|---|---|---|---|
| ReadDeviceInfo, ReadState | CX1020 with TwinCAT 2.11, TwinCAT 3.1.4024 | The same requests and values | The same answers |
| An AMS port that does not exist: AMS error 6 without data | CX1020 | An error | The same answer |
| Read and ReadWrite with a result that is not 0: the result and a length of 0 | CX1020 | An error | The same answer |
| WriteControl | TwinCAT 3.1.4024, to the ports 200 and 300 | The same requests | The same answers |
| Subscribe and unsubscribe | CX1020 | The same requests | The same answers, for a symbol. The recorded ones are for the log at port 100, which the server takes with `ServeLog` |
| Handles by name, reads by handle, sum read (0xF080) of 23 types | Controller with TwinCAT 3 | The same requests, and the values that the program declares | The same answers |
| Load of the processor, 1123 times in the recordings of the repository; counters of a task; name of the computer; target description; one registry value | CX1020, TwinCAT 3.1.4024 and others, some not in the repository | The same requests | The same answers, from the decoded content |
| Identification, adding a route | CX1020 | The same datagrams | The same, without the version of Windows |
| A read of 0xF00F that is too short, and a sum write whose data is shorter than announced: 0x705 | CX9000 and CX8190, recording not in the repository | | The same answers |

**Request and answer, replayed with the client only.** The server would need the program of that PLC:

| Feature | Recorded from |
|---|---|
| Samples of a subscription, also to 0xF008 | TwinCAT 3.1.4024, and controllers with TwinCAT 3, not in the repository |
| Symbol and type tables, and one value by name (0xF004) | The same |
| Write by address, and by handle | CX8190, and a PLC with TwinCAT 3, not in the repository |
| Several samples in a frame, one of them for no subscription of the connection | A PLC with TwinCAT 3, not in the repository |
| Refused access: 0x723 | CX with TwinCAT/BSD, not in the repository |

**Another transport:** a Write over EtherCAT (AoE) to an EL6224 terminal and its answer, not in the repository. The codecs read both, and the client makes the same message. go-ads has no EtherCAT transport.

**Only the format of the data:** the tables of TwinCAT 2.11 and 3.1.4026 in [adscodec/testdata/types](../adscodec/testdata/types/README.md), and sum reads with a failing item.

**Recorded, and not implemented.** The client reads the bytes with raw requests, and what they mean is not published: connections of the router (port 1, group 3), groups 220, 701, 703 and 900 of the system service, group 0x850000E and others of the PLC runtime that the engineering tool uses.

**In no recording:** method calls, files, sum write and sum read-write with a success, 0xF083 to 0xF086, the route table over ADS, an online change, a refused route, notifications in context, more than one sample for a subscription with a known cycle time, ADS over MQTT, Secure ADS, a serial line, the NC, the JSON interfaces, and the files of a boot project.
