# Feature status

Levels: **tested** (in this repository), **independently verified** (against an implementation not written here, see [INTEROPERABILITY.md](../INTEROPERABILITY.md)). Nothing is certified, and nothing was tested against a TwinCAT runtime.

| Feature | Client | Server |
|---|---|---|
| ReadDeviceInfo, ReadState | independently verified | independently verified |
| Read, Write, ReadWrite | independently verified | independently verified |
| WriteControl | tested | tested |
| Symbol table, handles, access by name | independently verified | independently verified |
| Conversion of elementary types and strings | independently verified, types of the fixture | independently verified, same |
| Notifications on change | independently verified | independently verified |
| Cyclic notifications | tested | tested |
| Allow list of clients | n/a | independently verified for clients with a route; refusal tested |
| Sum read (0xF080) | independently verified; with a failing item against recorded answers of devices only | independently verified, with a failing item too |
| Sum write (0xF081), sum read-write (0xF082) | independently verified, with a failing item too | independently verified, with a failing item too |
| Other sum commands (0xF083 to 0xF086) | not implemented | not implemented |
| Type table (0xF00E) | independently verified; a table recorded from TwinCAT 3.1.4026 too | independently verified |
| One type by name (0xF011) | not used | tested |
| Reading structures, arrays, enumerations and aliases | independently verified, types of the fixture | independently verified, same |
| Writing them | independently verified, types of the fixture | tested |
| Reading unions, bit members, nested arrays, subranges and addresses | tested, with recorded types | n/a |
| Parts of a symbol by name, such as `Main.motor.speed` | independently verified: the device finds them | independently verified |
| Method calls, experimental | independently verified, methods of the fixture | independently verified, same |
| Transactions applied by the PLC program, experimental, contract version 0 | tested, with the reference server and a program of ads-interop, not with TwinCAT | internal reference server, for tests |
| Reconnection | not implemented | n/a |
| Identification (UDP) | independently verified | independently verified |
| Search by broadcast (UDP) | tested on loopback | n/a |
| Adding a route with a password (UDP) | independently verified, refusal too | independently verified, refusal too |
| Route table over ADS: list, add, remove | tested | with handlers of the application only |
| ADS over MQTT, Secure ADS | not implemented | not implemented |
