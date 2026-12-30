# Examples

Programs that show how to use go-ads. Each one but `recovery` is a `main` package with a `run` function, and a test that calls `run` and compares all of its output. Nothing here needs a device: without flags, a program starts a simulated one in its own process and talks to it.

```
go run ./examples/quickstart
go run ./examples/types
go run ./examples/subscribe -address 192.0.2.10 -device 192.0.2.10.1.1:851 -local 192.0.2.20.1.1:33000
```

`make examples` builds all of them and runs their tests. `make mqtt` and `make serial` do the same for the two nested modules.

The packages have short examples too, which pkg.go.dev shows next to the documentation: `client`, `server`, `adscodec`, `capture`, `tmc` and `snapshot`.

## What stands behind a feature

The last column of the tables says what evidence go-ads has for the feature that a program shows. It is taken from [docs/FEATURE-STATUS.md](../docs/FEATURE-STATUS.md) and [INTEROPERABILITY.md](../INTEROPERABILITY.md), which have the details.

- **own tests**: tested in this repository only, with our client against our server.
- **independent**: also run against an implementation that was not written here, such as Beckhoff's .NET packages or AdsLib.
- **recorded**: also compared with traffic that others recorded from Beckhoff devices. A recording was replayed. That is no test against a device.

Nothing was tested against a TwinCAT runtime or a physical controller. The test of an example shows that the program does what its output says with the simulated device, and nothing about a real one.

## With your own device

The programs that take `-address` talk to a real device when you give them its address, its AMS address with `-device`, and the AMS address of your computer with `-local`. The device needs a route for that NetID. Most of them read and write the variables of the simulated PLC, such as `Main.level` and `Main.motor`, so against another program they stop at the first name that is not there. Take them as code to start from.

Several of them write. Do not point them at a machine that runs.

## Client

| Program | Shows | Needs | Evidence | Limits |
|---|---|---|---|---|
| [quickstart](quickstart/main.go) | Connect, device info and state, read and write by name, and the three ways a request fails: refused, not sent, outcome unknown. It is the program in the README of the module | nothing | independent, recorded | |
| [types](types/main.go) | Structures, arrays and enumerations as Go types; members by name; search by pattern; what happens when a struct does not fit | nothing | independent, with the types of the fixture | `Types.EnumName` wants a plain integer, not a named Go type |
| [sum](sum/main.go) | Several variables with one request: by name, open, and raw; an error for each item; the same with single requests | nothing | independent for the sum commands; own tests for the functions on top | The simulated device always has sum commands, so `WithSingleRequests` is shown against a device that does not need it. The counts that the program prints include the checks for an online change |
| [subscribe](subscribe/main.go) | Values on change and by cycle, the state of the device, a slow handler with both overflow policies | nothing | independent for notifications; own tests for the state by notification | |
| [session](session/main.go) | A connection that comes back: subscriptions by name are made again, a write during the gap fails with an error that says whether it was sent, and nothing is sent twice | nothing | independent for a lost connection; own tests for a device that restarts | The state of a session is visible through errors, counters and log records only. There is no event for "connected again". The simulated restart is a new server: all values start again |
| [snapshot](snapshot/main.go) | Save the persistent variables to a file, compare, and write them back with a backup first; a restore is refused while the PLC runs | nothing | independent, with Beckhoff's .NET server | The simulated device needs two symbols of TwinCAT's system information so that a restore can see an online change |
| [bootproject](bootproject/main.go) | Back up the boot project of a device over the file service, compare it, and restore it in Config mode | nothing | own tests for writing files and for the state of the system service; reading files is independent | A restore replaces the program that the device runs after its next start. It was never run against a device |
| [recorder](recorder/main.go) | Keep the last frames of a client in memory, report them, and write a file for Wireshark | nothing | own tests | The file has the values that were read and written. The times are those in the program, not on the network |
| [capture](capture/main.go) | Read a recording of the network: who did what, how often, how long it took, what was refused | a `.pcap` file; the default is one of the repository | recorded: the file is traffic of a Beckhoff CX1020 | A recording can be incomplete, and the program says when it is |
| [observability](observability/main.go) | Log records of a client with `log/slog`, and its counters as JSON | nothing | own tests | A server and a router have counters, events and log records too |
| [metrics](metrics/README.md) | The counters of a session in Prometheus, and in OpenTelemetry: two programs, each with a file to copy | nothing | own tests, with the libraries of both | A module of its own, so that go-ads does not depend on either: run them in `examples/metrics` |

## Server and simulation

| Program | Shows | Needs | Evidence | Limits |
|---|---|---|---|---|
| [server](server/main.go) | A device: symbols, an index group that the application answers, the state of the device, events for every change | nothing; it serves until it is interrupted | independent | A server keeps the bytes of a value. The application converts them |
| [tmc](tmc/main.go) | A simulated device from the `.tmc` file of a TwinCAT project: every type and symbol of the file, with zero values | a `.tmc` file; the default is one of the repository | own tests with files of three projects; independent for one of them | It has the names, types and sizes of the project, and none of its logic. Symbols without a size in the file are left out |
| [router](router/main.go) | Forward requests to a device on another machine, with a rule for each client: one may write, one may only read | nothing | independent | A request for a NetID that the router does not know gets an error and no event |

| [twin](twin/README.md) | A PLC from a small project and a scenario, for clients in any language: values that change, a method, faults and restarts, and a clock that the program moves | nothing; with `-serve` it runs until it is interrupted | own tests | It runs no PLC code. The project was written by hand |
| [typed](typed/main.go) | Go code that `go generate` made from the project of `twin`: typed names, and a refusal when the device has other types | nothing | own tests | It says that the types fit, and not which build runs |
| [recovery](recovery/recovery.go) | A write that finds out what became of it, and [its test](recovery/recovery_test.go) against a PLC that refuses, is silent, loses answers and connections, and restarts. It is a package and no program | nothing | own tests | The faults are ours, and not those of a device |

The guides explain these three: [Test without a PLC](../docs/guides/test-without-a-plc.md), [Generate type-safe Go code from TwinCAT projects](../docs/guides/generate-go-code.md) and [Test connection failures and recovery](../docs/guides/test-failures-and-recovery.md).

## Access and security

Read this before the programs. Plain ADS identifies a client by two things: the IP address that it connects from, and the AMS NetID that it claims. A route names both. There is no user, no password and no key in a request, and nothing is encrypted. A client with a route has full access to a device that go-ads serves: it reads everything and writes every writable symbol, unless the application refuses requests itself with `server.WithAuthorizer`, as `access` does. Such a rule goes by what the transport knows of a client, and on plain ADS that is claimed and not proved.

| Program | Shows | Needs | Evidence | Limits |
|---|---|---|---|---|
| [access](access/main.go) | Routes for two clients, an audit trail of connections and changes, one rule of the application that is asked for every request (`server.WithAuthorizer`: one client only reads and subscribes), and releasing what a client holds | nothing; it serves until it is interrupted | independent for routes; own tests for the refusal and the events | The rule goes by the NetID that a client claims. It keeps a well-behaved client from a mistake, and does not stop one that lies about its address. The rule sees the class of a request and not the name of a symbol, and a route cannot be taken away while the server runs. Reads are not in the trail |
| [secure](secure/main.go) | Secure ADS: ADS in TLS, both sides with a certificate that the other knows by its fingerprint; adding a route with the password of a user | nothing | independent, with Beckhoff's .NET router and AdsLib; own tests for the client side of the login | And not tested with a TwinCAT router. TLS proves which certificate is at the other end and keeps the traffic private. It adds no users and no rights: a client that is let in has full access. The password is used once, to add the route |
| [pki](pki/main.go) | Make a certificate and a key for Secure ADS, and print the fingerprint to give to the other side | nothing | own tests | The certificate signed itself. Its fingerprint is worth what the channel is worth over which you pass it on |

## Other transports

These two are in modules of their own, so that a program without MQTT or a serial port gets neither library. Run them from the directory of the module.

| Program | Shows | Needs | Evidence | Limits |
|---|---|---|---|---|
| [mqtt](../adsmqtt/examples/mqtt/main.go) | ADS over an MQTT broker: the stations of a network, read and write, and what a write without an answer means | a broker, with `-broker`; `-simulate` adds a simulated device | independent, with Beckhoff's .NET client and server; own tests with Mosquitto for TLS and logins | A broker does not say who published a message: the rights at the broker are the access control, and the broker reads every value. The test uses a small broker in its own process. No recorder: the module is built on a version of go-ads from before it |
| [serial](../adsserial/examples/serial/main.go) | ADS over a serial line: read and write, and the size limit of a frame | a serial port, with `-port`; without it, a simulated line | own tests, also with the example of Beckhoff. No other implementation has it | A request of more than 223 bytes of data is not sent: read and write large values in parts. No recorder: the module is built on a version of go-ads from before it |

## Not shown

- Waiting for a device to restart (`WatchRestarts`), and the route table. They need the system service of a device beside the PLC, which is two servers behind a router here.
- Programs at a local router (`ServeLocal`, `WithRegistration`).
- Method calls as a program. `ExampleServer_HandleMethod` in package `server` has one.
- Axes of the NC. Their reset and stop are commands to a controller and must never be taken for a safety function.
