# Limitations

## Not implemented

- Structures, arrays, enumerations and aliases: they are read and written as bytes. `ReadValue`, `WriteValue` and the server's symbols convert elementary types and strings only.
- Data type descriptions. The server has none to give, so a client that asks for one before it converts a value cannot use it for that: `ads-client` does ([INTEROPERABILITY.md](INTEROPERABILITY.md)).
- Sum commands. The server refuses them with 0x701.
- Paths into structures and arrays, such as `Main.st.x`, in the server. The client sends a name as it is, so a device may accept them.
- Reconnection. A client ends with its connection.
- Discovery, adding routes, an AMS router, remote method calls, file access, ADS over MQTT and Secure ADS. See [docs/ROADMAP.md](docs/ROADMAP.md).

## Behaviour to know about

- An AMS router keeps one connection for each IP address. A client on a machine that already runs an AMS router, such as TwinCAT, can break that router's connection to the device.
- The symbol table has to fit one frame: `client.Limits.FrameData`, 16 MiB by default.
- Names and `STRING` values are converted as Latin-1. The code page a device reports is not used.
- The server sends the first sample of a subscription up to 20 ms after its answer. It looks at values once in each cycle, so a value that changes twice within a cycle gives one sample.
- The server ignores the maximum delay a client asks for: it sends each sample at once.
- `ams.ParseHeader` does not check the data length against the input or a limit; the caller must.

## Verification

- No test ran against a TwinCAT runtime or a Beckhoff device.
- WriteControl was tested only between the client and the server of this module.
- Certification: none.
