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
| Structures, arrays, sum commands | not implemented | not implemented |
| Reconnection | not implemented | n/a |
| Discovery, ADS over MQTT, Secure ADS | not implemented | not implemented |
