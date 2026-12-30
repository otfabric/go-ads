# go-ads

[![Go Version](https://img.shields.io/badge/Go-1.26%2B-00ADD8?style=flat&logo=go)](https://go.dev/)
[![Go Reference](https://pkg.go.dev/badge/github.com/otfabric/go-ads.svg)](https://pkg.go.dev/github.com/otfabric/go-ads)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)
[![CI Status](https://github.com/otfabric/go-ads/actions/workflows/ci.yml/badge.svg)](https://github.com/otfabric/go-ads/actions/workflows/ci.yml)
[![Interop](https://github.com/otfabric/go-ads/actions/workflows/interop.yml/badge.svg)](https://github.com/otfabric/go-ads/actions/workflows/interop.yml)
[![Code Coverage](https://codecov.io/gh/otfabric/go-ads/graph/badge.svg)](https://codecov.io/gh/otfabric/go-ads)
[![go-ads release](https://img.shields.io/github/v/release/otfabric/go-ads?filter=v*&label=go-ads)](https://github.com/otfabric/go-ads/releases)
[![adsmqtt release](https://img.shields.io/badge/dynamic/json?url=https%3A%2F%2Fproxy.golang.org%2Fgithub.com%2Fotfabric%2Fgo-ads%2Fadsmqtt%2F%40latest&query=%24.Version&label=adsmqtt&color=blue)](https://github.com/otfabric/go-ads/releases?q=adsmqtt%2F)
[![adsserial release](https://img.shields.io/badge/dynamic/json?url=https%3A%2F%2Fproxy.golang.org%2Fgithub.com%2Fotfabric%2Fgo-ads%2Fadsserial%2F%40latest&query=%24.Version&label=adsserial&color=blue)](https://github.com/otfabric/go-ads/releases?q=adsserial%2F)

A Go implementation of ADS (Automation Device Specification) and AMS, the protocol of Beckhoff TwinCAT devices. No cgo, no dependencies outside the standard library, except in the separate modules `adsmqtt` and `adsserial`.

**Status: close to production use.** Until v1.0.0 a minor version may still change the API. The client and the server work over TCP. They are tested against eight other implementations, Beckhoff's own among them, but not against a TwinCAT runtime or a real device: see [INTEROPERABILITY.md](INTEROPERABILITY.md). [LIMITATIONS.md](LIMITATIONS.md) lists what is missing.

- `client`: a session that reconnects and can notice a restart of the device, a program on a local router, device information and state, reads and writes by address or symbol name, several of them in one command, symbol table, structures, unions and arrays, notifications, the route table, calls of PLC methods, files of the device, and the services of the system such as the registry, load, logger, licences and EtherCAT
- `discovery`: finds devices over UDP and adds routes to them
- `connect`: reaches a device by its address alone, and adds a route when you permit it
- `server`: one or several devices, a program on a local router, or a router that forwards to devices on other machines, with symbols, handlers for index groups and methods, files of a directory, services of the system that the application enables, notifications, and an allow list of clients
- `secure`: who is trusted with Secure ADS, for the client and the server
- `tmc`: reads the types, symbols, start values and callable methods of a TwinCAT project from its `.tmc` file
- `tmcgen`: writes Go code from that file: structures, enumerations, and a typed name for each symbol
- `twin`: a simulated device from that file, with values that change over time, by Go functions or by a scenario in JSON, with faults, restarts and online changes on demand, and with a clock that a test can move
- `snapshot`: keeps the persistent variables of a device in a file, compares them, and restores them
- `bootproject`: keeps the boot project of a device in an archive with checksums, compares it, and puts it back
- `capture`: says what a recording of ADS traffic has in it: who asked what, how long it took, and what failed. Its recorder does that for a running client, and writes a file for Wireshark
- `metrics`: the counters of a client, session, server or router for Prometheus, OpenTelemetry or another system, [with an example for each](examples/metrics/README.md) and no dependency
- `adscodec` and `ams`: the wire format, without I/O
- [`adsmqtt`](adsmqtt/README.md): ADS over MQTT, a module of its own with its own version and dependencies
- [`adsserial`](adsserial/README.md): ADS over a serial line, a module of its own on [go-serial](https://github.com/otfabric/go-serial)

New to ADS? Start with [PROTOCOL.md](PROTOCOL.md).

Guides, for which you need neither TwinCAT nor a controller:

- [Test without a PLC](docs/guides/test-without-a-plc.md): a simulated PLC for a client in any language
- [Generate type-safe Go code from TwinCAT projects](docs/guides/generate-go-code.md)
- [Test connection failures and recovery](docs/guides/test-failures-and-recovery.md)

ADS has no encryption and no authentication. Use it on a protected network, and read [SECURITY.md](SECURITY.md). Secure ADS, which is ADS over TLS, encrypts and proves both sides, but **a TwinCAT router with its default settings cannot be reached with it**: see [LIMITATIONS.md](LIMITATIONS.md#secure-ads).

## Install

```bash
go get github.com/otfabric/go-ads@latest
```

It needs Go 1.26 or later.

## Example

This program reads and writes a variable, and shows what a failed request means. Without `-address` it starts a simulated device in the same process, so it needs no hardware: `go run ./examples/quickstart` in a copy of the repository. It is [examples/quickstart](examples/quickstart/main.go), and a test keeps the two the same.

<!-- quickstart -->
```go
package main

import (
	"context"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/server"
)

func main() {
	address := flag.String("address", "", "AMS router of the device, a host with an optional port; empty for a simulated device")
	netID := flag.String("netid", "192.0.2.10.1.1", "AMS NetID of the device")
	local := flag.String("local", "192.0.2.20.1.1", "AMS NetID of this program; the device needs a route for it")
	flag.Parse()

	device, err := ams.ParseNetID(*netID)
	if err != nil {
		fmt.Fprintln(os.Stderr, "quickstart: -netid:", err)
		os.Exit(2)
	}
	me, err := ams.ParseNetID(*local)
	if err != nil {
		fmt.Fprintln(os.Stderr, "quickstart: -local:", err)
		os.Exit(2)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err = run(ctx, os.Stdout, *address, ams.Addr{NetID: device, Port: 851}, ams.Addr{NetID: me, Port: 33000})
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "quickstart:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, w io.Writer, address string, device, local ams.Addr) (err error) {
	if address == "" {
		var stop func() error
		if address, stop, err = simulate(device, local.NetID); err != nil {
			return fmt.Errorf("simulated device: %w", err)
		}
		defer func() { err = errors.Join(err, stop()) }()
	}
	// Output that cannot be written, as to a closed pipe, is the error of run.
	var printed error
	printf := func(format string, args ...any) {
		if printed == nil {
			_, printed = fmt.Fprintf(w, format, args...)
		}
	}
	// Every request below ends with this context at the latest, whatever the
	// device does.
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	// One Client is one connection to one AMS router. Share it: a router keeps one
	// connection for each IP address.
	c, err := client.Dial(ctx, address, client.WithLocalAddr(local))
	if err != nil {
		return fmt.Errorf("connect to %s: %w", address, err)
	}
	defer func() { _ = c.Close() }() // for the returns below; see the end
	plc := c.Device(device)

	// ADS has no handshake. The first request tells whether the device has a route
	// for the NetID of this program: without one it does not answer.
	info, err := plc.Info(ctx)
	if err != nil {
		return fmt.Errorf("no answer from %v (does it have a route for %v?): %w", device, local.NetID, err)
	}
	state, err := plc.State(ctx)
	if err != nil {
		return fmt.Errorf("state: %w", err)
	}
	printf("device %s %d.%d.%d, state %v\n", info.Name, info.Major, info.Minor, info.Build, state.ADS)

	level, err := client.Read[int16](ctx, plc, "Main.level")
	if err != nil {
		return fmt.Errorf("read Main.level: %w", err)
	}
	printf("Main.level: %d\n", level)

	// The client never sends a request twice. After a failed write, the error says
	// whether sending it again is safe.
	if err := client.Write[int16](ctx, plc, "Main.level", level+1); err != nil {
		return fmt.Errorf("write Main.level: %s: %w", outcome(err), err)
	}
	if level, err = client.Read[int16](ctx, plc, "Main.level"); err != nil {
		return fmt.Errorf("read Main.level: %w", err)
	}
	printf("Main.level after the write: %d\n", level)

	// Three requests that fail, each in another way.
	_, err = client.Read[int16](ctx, plc, "Main.missing")
	printf("read Main.missing: %s\n", outcome(err))
	err = client.Write[int32](ctx, plc, "Main.counter", 0)
	printf("write Main.counter: %s\n", outcome(err))
	if err := c.Close(); err != nil {
		return fmt.Errorf("close: %w", err)
	}
	err = client.Write[int16](ctx, plc, "Main.level", 0)
	printf("write after Close: %s\n", outcome(err))
	return printed
}

// outcome says what a failed request means for the caller.
func outcome(err error) string {
	code, refused := errors.AsType[adscodec.ReturnCode](err)
	switch {
	case err == nil:
		return "done"
	case refused && code == adscodec.CodeSymbolNotFound:
		return "the device has no such symbol"
	case refused:
		// The answer of the device itself: it did not do what was asked.
		return fmt.Sprintf("refused by the device: %v", code)
	case errors.Is(err, client.ErrNotSent):
		// Nothing left this program. Trying again cannot do it twice.
		return "not sent"
	case errors.Is(err, client.ErrOutcomeUnknown):
		// A timeout or a lost connection after the request left. The device may have
		// done it: read the value before deciding to write again.
		return "outcome unknown"
	default:
		return err.Error()
	}
}

// simulate serves a device with two variables on a free loopback port, for a client
// with the NetID local that connects from this machine. stop ends it and returns why
// it stopped serving, if that was not stop itself.
func simulate(device ams.Addr, local ams.NetID) (address string, stop func() error, err error) {
	s, err := server.New(device,
		server.WithRoute(local, netip.MustParseAddr("127.0.0.1")),
		server.WithInfo(adscodec.DeviceInfo{Name: "quickstart", Major: 1}))
	if err != nil {
		return "", nil, err
	}
	// A server keeps the bytes of a value: an INT and a DINT are little-endian.
	symbols := []server.Symbol{
		{Name: "Main.level", Type: "INT", Writable: true, Data: binary.LittleEndian.AppendUint16(nil, 41)},
		{Name: "Main.counter", Type: "DINT", Data: binary.LittleEndian.AppendUint32(nil, 7)},
	}
	for _, sym := range symbols {
		if err := s.AddSymbol(sym); err != nil {
			return "", nil, err
		}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	served := make(chan error, 1)
	go func() { served <- s.Serve(ln) }()
	stop = func() error {
		err := s.Close()
		if e := <-served; !errors.Is(e, server.ErrClosed) {
			err = errors.Join(err, e)
		}
		// Close does not wait for the goroutines of the server; Wait does.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return errors.Join(err, s.Wait(ctx))
	}
	return ln.Addr().String(), stop, nil
}
```

[examples/README.md](examples/README.md) lists the other examples by what they show: typed values, several values in one request, subscriptions, sessions, simulated devices, routing, Secure ADS, MQTT, serial lines, snapshots, recordings, logging, and what an application can and cannot do about access. Each has a test that runs it against a simulated device, and the list says what evidence stands behind each feature.

Values of structures, and several values at once:

```go
c, err := client.Dial(ctx, "192.0.2.1", client.WithLocalAddr(local)) // the device needs a route to local
if err != nil {
	return err
}
defer c.Close()

plc := c.Device(ams.Addr{NetID: netID, Port: 851})
n, err := client.Read[int32](ctx, plc, "Main.counter")

type Motor struct {
	Speed float64
	On    bool `ads:"bEnabled"` // the name in the PLC, when it is another one
}
types, err := plc.Types(ctx) // describes structures, arrays and enumerations
motor, err := client.Open[Motor](ctx, types, "Main.motor")
if err != nil {
	return err
}
defer motor.Close(ctx)
value, err := motor.Read(ctx) // a Motor

speeds, err := client.ReadMany[float64](ctx, types, []string{"Main.motor.speed", "Main.pump.speed"})
```

A Go type is compared with the type table of the device first. When a name, a type or a size does not fit, the error says which, and nothing is read or written. With `any` in place of `Motor`, a structure is a `map[string]any`.

Without the NetID, and with a route that is made when it is missing:

```go
found, err := connect.Dial(ctx, "192.0.2.1", connect.Options{
	Route:     &discovery.Route{UserName: user, Password: password}, // without it, nothing is changed
	Discovery: []discovery.Option{discovery.InsecureSendPasswordInClear()},
})
if err != nil {
	return err // a *connect.Error: what failed, and what is known about the route
}
defer found.Client.Close()
plc := found.Client.Device(ams.Addr{NetID: found.NetID, Port: 851})
```

On the machine of a TwinCAT router no route is needed:

```go
c, err := client.Dial(ctx, client.LocalRouterAddress(), client.WithRegistration(0))
```

A method of a function block with the attribute `TcRpcEnable` can be called. The error says what is known about the call: see [ERRORS.md](ERRORS.md#method-calls).

```go
result, err := plc.CallMethod(ctx, types, "Main.pump", "Start", map[string]any{"speed": 1200})
// result.Return, result.Outputs["accepted"]
```

## Related repositories

- [adsctl](https://github.com/otfabric/adsctl): the command-line tool on this library
- [ads-interop](https://github.com/otfabric/ads-interop): independent ADS implementations in containers, for interoperability tests

## Documentation

| Document | Content |
|---|---|
| [PROTOCOL.md](PROTOCOL.md) | ADS for newcomers |
| [examples/README.md](examples/README.md) | Example programs, by what they show |
| [API.md](API.md) | What the packages offer |
| [ERRORS.md](ERRORS.md) | Errors and how to test for them |
| [ARCHITECTURE.md](ARCHITECTURE.md) | Packages, goroutines and locks |
| [OBSERVABILITY.md](OBSERVABILITY.md) | Counters, log records and events |
| [INTEROPERABILITY.md](INTEROPERABILITY.md) | What was tested against which implementation |
| [docs/FEATURE-STATUS.md](docs/FEATURE-STATUS.md) | Every feature and its evidence |
| [LIMITATIONS.md](LIMITATIONS.md) | What is missing or unverified |
| [docs/ROADMAP.md](docs/ROADMAP.md) | What each release delivered, the current work, and what comes next |
| [docs/TRANSACTIONS.md](docs/TRANSACTIONS.md) | Transactions applied by the PLC program: in development, internal and not supported |
| [docs/GAP-ANALYSIS.md](docs/GAP-ANALYSIS.md) | What other implementations have and this one lacks |
| [docs/OPPORTUNITIES.md](docs/OPPORTUNITIES.md) | What to do better than the others, ranked |
| [docs/STANDARDS.md](docs/STANDARDS.md) | Sources of the wire format |
| [docs/adr/](docs/adr/README.md) | Architecture decisions |
| [TESTING.md](TESTING.md) | How to test |
| [CONTRIBUTING.md](CONTRIBUTING.md) | How to contribute |
| [SECURITY.md](SECURITY.md) | Reporting a vulnerability |
| [RELEASE.md](RELEASE.md) | Release notes |
| [docs/upgrading.md](docs/upgrading.md) | What to change in your code for each release that broke something |

## License

[MIT](LICENSE). This project is not affiliated with or endorsed by Beckhoff. Beckhoff and TwinCAT are trademarks of Beckhoff Automation.
