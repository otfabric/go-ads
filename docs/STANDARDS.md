# Sources of the wire format

Every wire field is taken from a published Beckhoff page, or marked here as observed, with its source.

| Element | Source | Status |
|---|---|---|
| AMS NetID, AMS port, AMS header (32 bytes, little endian) | [TwinCAT ADS/AMS specification](https://infosys.beckhoff.com/content/1033/tcadscommon/12440276875.html) | Implemented in `ams` |
| AMS/TCP header (6 bytes), ADS commands | [TwinCAT ADS/AMS specification](https://infosys.beckhoff.com/content/1033/tcadscommon/12440276875.html), [BC9xx0 ADS protocol](https://infosys.beckhoff.com/content/1033/bc9xx0/2802214411.html) | Implemented in `internal/transport` and `adscodec` |
| Return codes | [ADS return codes](https://infosys.beckhoff.com/content/1033/tc3_ads_intro/374277003.html) | Implemented in `adscodec`, those the module uses or a device commonly returns |
| Target address that does not exist | 0x6: the target port was not found. 0x7: the target machine was not found ([ADS return codes](https://infosys.beckhoff.com/content/1033/tc3_ads_intro/374277003.html)) | `server.Router` answers 0x7 when no device has the NetID, and 0x6 when only the port is unknown, in the error code of the AMS header |
| Subscription that became invalid | One notification without data ([ADS device notification](https://infosys.beckhoff.com/content/1033/tc3_ads_intro/115883019.html)) | `Router.Remove` sends it. `client.Session` subscribes again when it gets one |
| Registration of a program with a local router | Not published. The two bytes that other clients use for it are [reserved, and must be 0](https://infosys.beckhoff.com/content/1033/tc3_ads_intro/115846283.html) | Not implemented |
| Index groups 0xF003 to 0xF00F, symbol entries | `AdsDef.h` of [Beckhoff/ADS](https://github.com/Beckhoff/ADS) | Implemented in `adscodec`. A test compares every constant that is in the header with a [pinned copy](../adscodec/testdata/beckhoff/README.md) |
| Type table (0xF00E), one type by name (0xF011) | `AdsDef.h` has the number 0xF00E only. The layout is observed, see [Data types](#data-types) | Implemented in `adscodec` |
| Sum commands 0xF080, 0xF081, 0xF082; at most 500 items | [Specification of the ADS system services](https://infosys.beckhoff.com/content/1033/tc3_ads_intro/117463563.html), `AdsDef.h` | Implemented in `adscodec`; see [Sum commands](#sum-commands) |
| Discovery, and a route with a password (UDP 48899) | The code of Beckhoff's [AdsLib v113.0.33](https://github.com/Beckhoff/ADS/blob/77953d58f2690436e82db9954e2e55878c5edaa4/AdsLib/AdsLib.cpp); no page describes the layout. The port and the broadcast search are in [Secure ADS](https://infosys.beckhoff.com/content/1033/secure_ads/6917981195.html) | Implemented in `adscodec` and `discovery`; see [Discovery and routes](#discovery-and-routes) |
| Route table over ADS (AMS port 10000, index groups 801 to 803) | Observed in open-source implementations. Beckhoff documents function blocks for it ([FB_EnumRouteEntry](https://infosys.beckhoff.com/content/1033/tcplclib_tc2_utilities/34984075.html), [FB_AddRouteEntry](https://infosys.beckhoff.com/content/1033/tcplclib_tc2_utilities/34973323.html), [FB_RemoveRouteEntry](https://infosys.beckhoff.com/content/1033/tcplclib_tc2_utilities/35020939.html)), not the layout | Implemented in `adscodec` and `client`; see [Discovery and routes](#discovery-and-routes) |
| ADS over MQTT | [ADS-over-MQTT manual](https://download.beckhoff.com/download/document/automation/twincat3/ADS-over-MQTT_en.pdf) | Planned |
| Secure ADS | [Secure ADS manual](https://download.beckhoff.com/download/document/automation/twincat3/Secure_ADS_EN.pdf) | Planned |

## Sum commands

What the published pages leave open, and what this module does:

| Question | Source | Here |
|---|---|---|
| The bytes of an item of 0xF080 that failed | Not published. Answers recorded by [PLC4X](https://github.com/apache/plc4x/blob/bc5a0093a9a1b38bb4a3bdda570899aa814c66b8/plc4go/internal/ads/SumRead_test.go) from TwinCAT 2.11 and 3.1.4026 have them, as zeros (observed there, not here) | The server sends zeros. The client needs the full length and refuses any other answer |
| The bytes of an item of 0xF082 that failed | Not published. The server of ads-rs 0.4.4 sends the length 0 and no bytes (observed) | The server does the same. The client goes by the length in the answer |
| 0xF080 with the index offset 0, which `AdsDef.h` describes as an answer without return codes | `AdsDef.h` only | Refused with 0x705 |
| 0xF083 | The page shows only return codes in front of the data. ads-rs sends and expects a length behind each, and [go-ads of RuneRoven](https://github.com/RuneRoven/go-ads/blob/ee6f3a5741a1d0be88e6045dc3a90f2f2612356d/docs/PROTOCOL.md) reports the same for TwinCAT 2 and 3 | With the lengths, as those. The bytes of each item fill the length that was asked for. A failed item has the length 0 here, and zeros |
| 0xF084 | The page and `AdsDef.h` name it. The .NET client sends it and reads only as many bytes as each length says (observed); no other server has it | The same |
| 0xF085, 0xF086 | The page and `AdsDef.h` differ | Not implemented; refused with 0x701 |
| A sum command as an item of another | Not published | Refused with 0x701, for that item |
| Symbols by handle in a sum command | A [sample of Beckhoff](https://infosys.beckhoff.com/content/1033/tc3_adsdll2/124836107.html) gets handles with 0xF082 and releases them with 0xF081, with the handle in the data and the index offset 0. The .NET API writes by handle ([SumHandleWrite](https://infosys.beckhoff.com/content/1033/tcadsnetref/7313704075.html)); its page does not show the bytes | `SumOpen` and `SumClose` do as the sample. `SumWriteHandles` sends items with 0xF005 and the handle as index offset, as for a single write. ads-rs 0.4.4 accepts that write, but wants the handle to release in the index offset (observed) |

## Data types

No published page describes an entry of the type table. The layout comes from the [protocol description of PLC4X](https://github.com/apache/plc4x/blob/bc5a0093a9a1b38bb4a3bdda570899aa814c66b8/protocols/ads/src/main/resources/protocols/ads/ads.mspec), [ads-client](https://github.com/jisotalo/ads-client) 2.2.0 and [ads-rs](https://github.com/birkenfeld/ads-rs/blob/98cfd02fd935b51778fbc4b576d7e4aeca885297/src/symbol.rs). It was checked with two tables: one that PLC4X recorded from TwinCAT 3.1.4026, and that of Beckhoff's .NET server.

| Element | Source | Here |
|---|---|---|
| The 42 bytes in front, name, type, comment, dimensions, members | All three implementations, both tables | Implemented |
| GUID, copy mask, methods, attributes, enumeration values, behind the members and each with a flag | PLC4X and ads-client | The copy mask is read over. When one of these is not as expected, the entry is used without it |
| Attributes of a symbol, behind the dimensions and the GUID; flag 0x1000. The upper half of the flags has the number of dimensions | ads-client. `AdsDef.h` does not have the flag. The clients of the .NET packages and of ads-client read what the server here sends (observed) | Implemented |
| Encoding of a `STRING` | Latin-1, or UTF-8 with the attribute `TcEncoding` in front of the declaration ([TcEncoding](https://infosys.beckhoff.com/content/1033/tc3_plc_intro/5873680907.html), [STRING](https://infosys.beckhoff.com/content/1033/tc3_plc_intro/2529410443.html)); the length counts bytes. The pages name only variables of the type `STRING`. The .NET client uses it for members and for the elements of an array as well, ads-client not for an array that is a symbol, and neither when only the type has it (observed) | As the .NET client. When only the type has it, text that is not ASCII is refused |
| Subrange | The recorded table has the bounds in the name, `INT (-4095..4095)`, and nowhere else | Checked before a write. Whether a device checks them is not known |
| A type that extends another one | Not published. ads-client puts the members of the type that the entry names in front, and does not repeat them when the entry has them (observed). A `.tmc` file lists only the own ones, with offsets from the start of the whole | The same. What TwinCAT sends was not seen |
| An entry without a type, for a name such as `Main` | Seen from the .NET server | No declaration of what is in it |
| Index group 0xF011 | ads-client; the .NET server answers it | The server answers it. `Device.Type` asks for one entry. Typed access reads the whole table |
| Version of an entry | Only 1 was seen | Any other is refused |
| Pointers and references | In the recorded table their names start with `POINTER TO` and `REFERENCE TO`. `PVOID` is a pointer too ([Special data types](https://infosys.beckhoff.com/content/1033/tc3_plc_intro/2529448075.html), [ADR](https://infosys.beckhoff.com/content/1033/tc3_plc_intro/2529015179.html)), which its entry does not show. A type or a symbol can have the flag for references too (bit 2) | Recognised by the name. A write is refused for one with the flag as well |
| Text of a GUID | The first three groups little-endian, as Windows writes it: `18071995-0000-0000-0000-…` for the types of TwinCAT in the recorded table | The same |
| `TIME`, `LTIME`, `TIME_OF_DAY`, `LTIME_OF_DAY` | Milliseconds, or nanoseconds for the long ones ([Date and time data types](https://infosys.beckhoff.com/content/1033/tc3_plc_intro/2529415819.html), [TIME/LTIME](https://infosys.beckhoff.com/content/1033/tc3_plc_intro/12189021579.html)) | `time.Duration` |
| `DATE`, `DATE_AND_TIME`, `LDATE`, `LDATE_AND_TIME` | Seconds, or nanoseconds for the long ones, since 1970 (the same pages), without a time zone. For `LDATE` and `LDT` the first page has the range 1677 to 2262, and the page on [constants](https://infosys.beckhoff.com/content/1033/tc3_plc_intro/2529300363.html) 1970 to 2554 | `time.Time` in UTC, which shows the clock of the device, from 1970 to 2262, where both agree. Anything else stays a number |
| A bit member | Flag 0x20; offset and size count bits | Read as BOOL, single bits only |
| The hidden address at the start of a function block | In the recorded table, a function block without members has 8 bytes | A structure with unexplained bytes is not written |
| A member without bytes in the structure (properties, static variables) | Offset 0xFFFFFFFF or flag 0x20000 | Left out |
| Symbol version (0xF008), one byte | The number is in `AdsDef.h`, not in the [specification of the system services](https://infosys.beckhoff.com/content/1033/tc3_ads_intro/117463563.html), so a device may not have it. It changes when the ADS server restarts, and not with an online change of a PLC program ([AdsSymbolVersionChanged](https://infosys.beckhoff.com/content/1033/tc3_adsnetref/7312917643.html)). The .NET server answers it; those of ads-rs and ads-async refuse it, with 0x702 and 0x704 | Read twice for each revision, first and last. A revision is read before and after the type table, and before a typed write. A new version proves that the table is outdated; the same version proves nothing |
| Count of online changes, `TwinCAT_SystemInfoVarList._AppInfo.OnlineChangeCnt` | UDINT, the online changes since the last complete download ([PlcAppSystemInfo](https://infosys.beckhoff.com/content/1031/tc3_plc_intro/714818699.html)). Beckhoff's own advice is to watch it together with the symbol version ([Beckhoff/ADS#90](https://github.com/Beckhoff/ADS/issues/90), [#234](https://github.com/Beckhoff/ADS/issues/234)). TwinCAT 3 only | Read with the symbol version, by handle. A device that does not know the name, or has no handles, does not have it; any other error stops the typed write |
| Compile time, `TwinCAT_SystemInfoVarList._AppInfo.AppTimestamp` | DT, when the program was compiled (the same page). Whether an online change changes it is not said | Read as well: it tells two downloads apart when the symbol version, one byte, is the same again |
| Symbol handle after an online change | It can become invalid: 0x711, and a new handle is needed ([return codes](https://infosys.beckhoff.com/content/1033/tc3_ads_intro/374277003.html)) | The error is passed on. No handle is opened again |
| Methods of a type | A flag announces them; see [Method calls](#method-calls) | A type with methods is not written as a value |
| Index of an element in a name: `a[1,2]` | Element names in the .NET packages, for one dimension; IEC 61131-3 for more | The server finds `a[1,2]`, and not `a[1][2]` for an array with two dimensions |

## Method calls

A method with the attribute [`TcRpcEnable`](https://infosys.beckhoff.com/content/1033/tc3_plc_intro/7145472907.html) can be called. Beckhoff publishes neither the layout of the data nor that of the description.

| Element | Source | Here |
|---|---|---|
| A handle for `instance#method`, then a ReadWrite to 0xF005 with the handle as index offset | [PLC method call](https://infosys.beckhoff.com/content/1033/tc3_adssamples_net/18014399555831179.html), Beckhoff's [PLC sample](https://github.com/Beckhoff-USA-Community/PLC-to-PLC-ADS-RPC) | Implemented |
| When a method runs | After the PLC program, in the computing time left in the cycle; it can exceed the cycle time (the first page) | Documented in [LIMITATIONS.md](../LIMITATIONS.md#behaviour-to-know-about) |
| Inputs follow each other in the order of the declaration, without padding | Observed: Beckhoff.TwinCAT.Ads 8.0.123, client and server; ads-client 2.2.0 does the same | Implemented |
| The result is the return value and then the outputs in the order of the declaration, without padding | The same | Implemented |
| The description: behind the members, after the GUID and the copy mask, each method and parameter with its length in front | ads-client and PLC4X; checked with a table of the .NET server. The table recorded from TwinCAT has no callable method | Implemented. When it is not as expected, the entry can be used for values, and no method of it can be opened |
| ADS data type of a parameter and of a return value | The .NET server sends 0 | The type goes by its name |
| Names | The .NET server takes a method in any case | The same |
| `#` in the name of an instance or a method | Observed nowhere; the address would be ambiguous | Refused |
| Flags that say that a value is an address: 0x4, 0x8, 0x400, 0x800000, 0x8000000 | Names in the documentation of [Beckhoff.TwinCAT.Ads](https://www.nuget.org/packages/Beckhoff.TwinCAT.Ads) (`AdsDataTypeFlags`), numbers in ads-client. 0x800000 is in the table recorded from TwinCAT, on pointers | Not written as a value. For a method, every flag that is not known to be harmless is refused |
| The same for a symbol: 0x4, 0x10, 0x80 | `ADSSYMBOLFLAG_REFERENCETO` and `ADSSYMBOLFLAG_TCCOMIFACEPTR` in [AdsDef.h](https://github.com/Beckhoff/ADS/blob/master/AdsLib/standalone/AdsDef.h); 0x80 (`MethodDeref`) in ads-client | Not written as a value. The server sets them for a member too. For an address without a flag for symbols, such as a PLC pointer, it sets 0x4: a choice of this server |
| A BOOL with the underlying type BYTE | The table recorded from TwinCAT | Accepted. Any other elementary type described as another one, or with another size, is not written as a value, and the server refuses to add it |

What was seen with the .NET server, and what the server here does instead:

| Behaviour of Beckhoff.TwinCAT.Ads.SymbolicServer 8.0.123 | Here |
|---|---|
| It runs a method whose input is longer than declared, with wrong values, and answers with a success | Refused with 0x705, and the handler does not run |
| It runs a method before it looks at the length that the client asked for, and sends more than that | The same |
| It answers 1 for every failure, also when a method ran and its result cannot be encoded | The code of the handler; 0x700 for a result that does not fit. The client takes every code for an unknown outcome |

## Module class files

No published schema of `.tmc` files was found; the files name one, `TcModuleClass`. Beckhoff describes the [editor](https://infosys.beckhoff.com/content/1033/tc3_c/721428747.html) for them. What package `tmc` relies on was seen in about 160 files of public projects from TwinCAT 3; three are in [tmc/testdata](../tmc/testdata/README.md).

| Element | Seen | Here |
|---|---|---|
| Sizes and offsets | In bits. Attribute `X64` has a second value | `X64` counts for a 64-bit platform |
| `TargetPlatform` of a module | `TwinCAT RT (x64)`, `TwinCAT OS (x64)` and others; missing in old files and for C++ | Decides about `X64`, unless `Options.PointerSize` does |
| `GUID` of a type | A use of a type often has no namespace, but the GUID of the type | The GUID counts before the name. When types with different names share it, or the file has the name with another GUID only, the value stays bytes, and the type is called `<unclear: name GUID>`. No file seen has either case |
| `Namespace` | `Tc2_Standard`, in old files `tc2_standard, 3.3.0.0 (beckhoff automation gmbh)` | In front of the name up to the comma, as in the recorded type table (`Tc2_System.T_MaxString`) |
| `ExtendsType` | The type has its own members only, with offsets that count from the start of the whole | The members of both are put together |
| `ArrayInfo` | One for each dimension. `Level` numbers arrays of arrays; `PointerTo` makes it a pointer to the array | Level 0 is the outer array, as its size and the bounds in the sources suggest |
| Enumeration values | Decimal, some as `#x0800` | Both are read |
| `CreateSymbols` of an area, `CreateSymbol` of a symbol | `true`, `1`, `0` or missing. It says whether ADS symbols are made ([Data Areas Properties](https://infosys.beckhoff.com/content/1033/tc3_c/721896587.html)) | Without `true` or `1` for the area, or with another value for the symbol, it is left out |
| Types of TwinCAT, such as `TIME`, `OTCID` and `HRESULT` | Used but not described | Size from the file. Numbers as in the recorded type table for `DT`, `LTIME`, `OTCID` and `HRESULT`. Other dates and times are UDINT or ULINT ([Date and time data types](https://infosys.beckhoff.com/content/1033/tc3_plc_intro/2529415819.html), [TIME/LTIME](https://infosys.beckhoff.com/content/1033/tc3_plc_intro/12189021579.html)) |

## Discovery and routes

A datagram has the magic number 0x71146603, an invoke ID, a service, an AMS address, and a number of tags with an ID, a length and data.

| Element | Source | Here |
|---|---|---|
| Magic number; services 1 (identify) and 6 (add route); 0x80000000 set in an answer; tags 1 (status), 2 (password), 5 (host), 7 (NetID), 12 (route name), 13 (user name) | AdsLib v113.0.33 | Implemented |
| Tags 3 (TwinCAT version), 4 (OS version), 18 (fingerprint) | Observed: [ads-rs](https://github.com/birkenfeld/ads-rs/blob/98cfd02fd935b51778fbc4b576d7e4aeca885297/src/udp.rs), and datagrams that [PLC4X](https://github.com/apache/plc4x/blob/bc5a0093a9a1b38bb4a3bdda570899aa814c66b8/protocols/ads/src/test/resources/protocols/ads/AdsDiscoverySerializerTest.xml) recorded | Implemented |
| Tag 9 (options), where 1 asks for a temporary route | Observed: ads-rs only | Sent only for `Route.Temporary` |
| Encoding of texts | Not published | ASCII is sent, anything else refused |
| Invoke ID | AdsLib and ads-rs send 0 and want 0 back | Random, and an answer has to repeat it. [go-ads of RuneRoven](https://github.com/RuneRoven/go-ads/blob/ee6f3a5741a1d0be88e6045dc3a90f2f2612356d/docs/PROTOCOL.md) reports devices that do not repeat it: their answers are ignored |
| Answer to a wrong password | AdsLib and ads-rs read a status of 4 bytes. [pyads](https://github.com/stlehmann/pyads/blob/e5041894cfc96f9ccbc324698819d75235b5872d/src/pyads/pyads_ex.py) and a recording of PLC4X have `0100 0004 07000000` instead: a status tag that claims 1024 bytes | The first gives the return code, 0x704. The second is an invalid answer, and the error text says what it probably means. The responder sends the first |
| Service 7 (delete route) | PLC4X only | Not implemented |
| A route request with an encrypted password | [Advisory 2017-002](https://download.beckhoff.com/download/document/product-security/Advisories/advisory-2017-002.pdf): the key is fixed | Not implemented: it protects nothing |
| Index groups 801 (add), 802 (remove by name) and 803 (list, the index offset is the position); the route entry | Observed: ads-rs, and [TwincatMCP](https://github.com/janwillner/TwincatMCP/tree/a7208894930fd6af91f7358ff3b004ff78fb28f0), which names a Beckhoff SDK header as its source | Implemented |
| The end of the list | Observed: 0x716 (ads-rs), 0x70C (TwincatMCP) | Both end it |

## Observed

Behaviour that differs from the published pages or is not in them, seen in runs of [ads-interop](https://github.com/otfabric/ads-interop) or of this module's interoperability tests. "Here" says what this module does about it.

| Behaviour | Seen with | Here |
|---|---|---|
| The stream length of a notification leaves out the 4 bytes of the stamp count | Beckhoff.TwinCAT.Ads.SymbolicServer 8.0.123 | Refused, unless `client.WithCompatibility(client.DotNetNotificationLength)` |
| TwinCAT 3.1.4026 stores the address a route request came from, not the one in it; some firmware reports success for 802 and keeps the route | Reported by [go-ads of RuneRoven](https://github.com/RuneRoven/go-ads/blob/ee6f3a5741a1d0be88e6045dc3a90f2f2612356d/docs/PROTOCOL.md), not seen here | Nothing. List the routes to be sure |
| The error code in the AMS header of an answer is ignored: an empty answer with 0x6 becomes a success with empty values | ads-async 0.3.1, the client | Nothing: a missing device or port has its error there |
| After a lost connection, about one of 40 new connections from the same NetID gets no answer to any request (10 of 420, each cut by the client while samples came every 50 ms) | the same | `client.Session` connects again when nothing was answered within the request timeout after the first request was sent |
| While a subscription to a variable is left from an earlier connection, a new one for changes of the same variable also gets samples without a change, with the current value | the same | Nothing |
| Subscriptions outlive their connection, and their samples go to the next connection from the same AMS address | the same | Such samples are dropped and counted as unmatched |
| A read of 0xFFFFFFFF bytes is refused with 0x705 | the same | The client asks for the length it needs |
| Index group 0xF00C and the sum commands are refused with 0x701; 0xF00F works | the same | The client uses 0xF00F |
| A read of 0xF00F for less than 64 bytes is refused with 0x705. The answer has 64 bytes, of which 24 are known | the same | The client asks for 64. The server gives 64, with zeros, to a client that asks for them |
| A read of 0xF00F has to give 64 bytes | ads (Rust) 0.4.4 | Same |
| The unit of the cycle time and the maximum delay of a notification. Beckhoff documents both 1 ms ([ADS specification](https://infosys.beckhoff.com/content/1033/tcadscommon/12440296075.html)) and 100 ns (`nCycleTime` and `nMaxDelay` of AdsLib) | For 100 ms, the clients Beckhoff.TwinCAT.Ads 8.0.123, AdsLib v113.0.33, pyads 3.6.0 (with AdsLib) and ads-client 2.2.0 send 1000000. ads-rs 0.4.4, ads-async 0.3.1 and PLC4X 1.0.0 send 100. All of these requests were [recorded](https://github.com/otfabric/ads-interop/blob/main/docs/functionality/wire.json), that of PLC4X without a sample then; the server here sends it one every 10 ms. Beckhoff's .NET server takes units of 100 ns: it sends samples 109 ms apart for 1000000, and 10 ms for 100 | Units of 100 ns, in the client and the server. **What a TwinCAT device does was not tested** |
| A request for notifications ends before the 16 reserved bytes: 24 bytes instead of 40 | Beckhoff.TwinCAT.Ads 8.0.123, the client | Refused with 0x705, unless `server.WithCompatibility(server.DotNetAddNotification)` |
| An error answer without the fields that follow the return code is dropped, and the request runs into its timeout | the same, and AdsLib v113.0.33 | The server sends them, as zeros |
| A write of a SINT, a LINT, a WSTRING, an array or a structure by type sends the bytes of the text and not of the value. The device stores them and answers with a success: 127 in a SINT gives 0x31, the character 1 | AdsLib v113.0.33 (`SymbolAccess::Write`); its command-line tool sends the same bytes | Nothing: the server cannot tell them from a value |
| `writeValue` of an array with two dimensions sends more bytes than the array has: 24 for `ARRAY [0..1,0..2] OF INT`, which has 12. The request has the index group and offset of the symbol, not a handle (recorded) | ads-client 2.2.0 | Here the next variable is overwritten: by address this server takes a write that covers several variables, as long as all of them can be written. By handle it refuses more bytes than the symbol has. Beckhoff's .NET server refuses this write with 0x705. What TwinCAT does was not tested |
| The entry of a symbol has a blank after each string, where a null belongs | The server of pyads 3.6.0 | Refused as malformed |
| It subscribes to the version of the symbol table (0xF008) when it connects | PLC4X 1.0.0 | The server has them. The number of a new version is a sample |
| A sample that arrives right behind the answer to its subscription can be lost, because the handle is stored after the answer was handled | AdsLib v113.0.33 (`AmsRouter::AddNotification`). In 20 subscriptions for each pause it lost 4 first samples without a pause, and none with 1, 5, 20 or 50 ms, some of them with 5 % of a CPU. Beckhoff.TwinCAT.Ads 8.0.123 lost none of 5 without a pause | The server sends the first sample 20 ms after it wrote the answer, or one cycle if that is shorter. That makes the loss unlikely; see [LIMITATIONS.md](../LIMITATIONS.md#behaviour-to-know-about) |
