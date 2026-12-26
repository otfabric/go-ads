//go:build interop

// SPDX-License-Identifier: MIT

package interop

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/discovery"
	"github.com/otfabric/go-ads/server"
)

const subnet = "10.214.0."

var clients = []string{"beckhoff-dotnet", "adslib", "ads-rs", "ads-client"}

// references are the clients of all implementations.
var references = []string{"beckhoff-dotnet", "adslib", "ads-rs", "ads-client", "ads-async", "plc4x", "pyads"}

// The images of ads-interop v0.6.0, from the manifest.json of its release.
var images = map[string]string{
	"beckhoff-dotnet": "ghcr.io/otfabric/ads-interop-beckhoff-dotnet@sha256:fdf07282ad681211a68c65a42120828a1d686f7a8cb5795e55fdbd60fa34291e",
	"adslib":          "ghcr.io/otfabric/ads-interop-adslib@sha256:b5ad9fd016988e158ecee1bf356258061b7ee42774989b4ebc57a900d21eedbd",
	"ads-rs":          "ghcr.io/otfabric/ads-interop-ads-rs@sha256:2a0de7645344e1284321d56ff5a824b6e52fe1175fa34da7273c068ad90d6068",
	"ads-client":      "ghcr.io/otfabric/ads-interop-ads-client@sha256:bc2c887e6dc931729fff66f5d161fb608695980a7f4d2d1bdbcc550da349e175",
	"ads-async":       "ghcr.io/otfabric/ads-interop-ads-async@sha256:f4b4452133705069466b46ce37d75f4a6cef181ca685352cc3edf81990a9ec8e",
	"plc4x":           "ghcr.io/otfabric/ads-interop-plc4x@sha256:b7d7fbaa2ae45f94ce68eb3cbf9d08300c8ed4084f60ad491b2591c1b7776580",
	"pyads":           "ghcr.io/otfabric/ads-interop-pyads@sha256:4128bebd23a9e52e50ec862af2c8ea2befdea498e46fc1d381ea32af1b2533cc",
}

// image returns the image of an adapter: the pinned one, unless
// ADS_INTEROP_<ADAPTER>_IMAGE names another.
func image(adapter string) string {
	if v := os.Getenv("ADS_INTEROP_" + strings.ToUpper(strings.ReplaceAll(adapter, "-", "_")) + "_IMAGE"); v != "" {
		return v
	}
	return images[adapter]
}

func docker(t testing.TB, args ...string) string {
	t.Helper()
	var stderr bytes.Buffer
	cmd := exec.Command("docker", args...)
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("docker %s: %v\n%s%s", strings.Join(args, " "), err, out, &stderr)
	}
	return strings.TrimSpace(string(out))
}

// require fails without Docker or the images when INTEROP_REQUIRED is set, and
// skips otherwise.
func require(t *testing.T) {
	t.Helper()
	for _, a := range references {
		if exec.Command("docker", "image", "inspect", image(a)).Run() == nil {
			continue
		}
		var out []byte
		err := errors.New("not pulled")
		for try := 0; try < 4 && err != nil; try++ { // GHCR is slow or limits the rate at times
			time.Sleep(time.Duration(try) * 5 * time.Second)
			out, err = exec.Command("docker", "pull", "-q", image(a)).CombinedOutput()
		}
		if err != nil {
			msg := fmt.Sprintf("image %s: %v: %s", image(a), err, out)
			if os.Getenv("INTEROP_REQUIRED") != "" {
				t.Fatal(msg)
			}
			t.Skip(msg)
		}
	}
}

func network(t *testing.T) string {
	t.Helper()
	name := fmt.Sprintf("go-ads-interop-%d", os.Getpid())
	docker(t, "network", "create", "--subnet", subnet+"0/24", name)
	t.Cleanup(func() { docker(t, "network", "rm", name) })
	return name
}

func container(t *testing.T, args ...string) string {
	t.Helper()
	id := docker(t, append([]string{"run", "-d"}, args...)...)
	t.Cleanup(func() {
		if t.Failed() {
			log, _ := exec.Command("docker", "logs", id).CombinedOutput()
			t.Logf("container log:\n%s", log)
		}
		docker(t, "rm", "-f", id)
	})
	return id
}

func fixture(t *testing.T, name string) (Fixture, []byte) {
	t.Helper()
	b := []byte(docker(t, "run", "--rm", image("beckhoff-dotnet"), "print-fixture", name))
	f, err := ParseFixture(b)
	if err != nil {
		t.Fatal(err)
	}
	return f, b
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); !ok(); time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("timeout: ", what)
		}
	}
}

// TestInterop has one subtest for each direction. The tests with the reference
// server run one after the other, because it keeps one connection for an
// address. Every reference client has its own server and runs in parallel.
func TestInterop(t *testing.T) {
	require(t)
	net := network(t)
	f, raw := fixture(t, "baseline")
	if len(f.Symbols) < 16 || len(f.Types) < 3 {
		t.Fatalf("the fixture has %d symbols and %d types", len(f.Symbols), len(f.Types))
	}
	target, err := f.Addr()
	if err != nil {
		t.Fatal(err)
	}
	t.Run("client", func(t *testing.T) { t.Parallel(); testClient(t, net, f, target) })
	t.Run("server", func(t *testing.T) { t.Parallel(); testServer(t, net, f, raw) })
	t.Run("sum", func(t *testing.T) { t.Parallel(); testSum(t, net, f, target) })
	t.Run("udp", func(t *testing.T) { t.Parallel(); testUDP(t, net, f, target, raw) })
	t.Run("methods", func(t *testing.T) { t.Parallel(); testMethods(t, net) })
	t.Run("declarations", func(t *testing.T) { t.Parallel(); testDeclarations(t, net) })
	t.Run("types", func(t *testing.T) { t.Parallel(); testTypes(t, net) })
	t.Run("transactions", func(t *testing.T) { t.Parallel(); testTransactions(t, net) })
}

type capabilities struct {
	Client []string `json:"clientOperations"`
}

func capabilitiesOf(t *testing.T, adapter string) (c capabilities) {
	t.Helper()
	doc := docker(t, "run", "--rm", image(adapter), "print-capabilities")
	if err := json.Unmarshal([]byte(doc), &c); err != nil {
		t.Fatalf("capabilities %s, %v", doc, err)
	}
	return c
}

// testUDP runs package discovery in both directions: its functions against the
// server of ads-rs, and three reference clients against its Responder. The
// servers have the user Administrator with the password 1.
func testUDP(t *testing.T, net string, f Fixture, target ams.Addr, raw []byte) {
	v := f.DeviceVersion
	t.Run("client", func(t *testing.T) {
		t.Parallel()
		id := container(t, "--network", net, "--ip", subnet+"13", "-p", "127.0.0.1::48899/udp", image("ads-rs"), "server")
		eventually(t, "the server is healthy", func() bool { return docker(t, "inspect", "-f", "{{.State.Health.Status}}", id) == "healthy" })
		address := docker(t, "port", id, "48899/udp")
		ctx := t.Context()
		d, err := discovery.Identify(ctx, address)
		if err != nil || d.Addr.NetID != target.NetID || d.Name != f.DeviceName || d.Version != (discovery.Version{Major: v.Major, Minor: v.Minor, Build: v.Build}) {
			t.Errorf("%+v, %v", d, err)
		}
		route := discovery.Route{Name: "me", NetID: ams.NetID{192, 0, 2, 32, 1, 1}, Address: "192.0.2.32", UserName: "Administrator", Password: "1"}
		if err := discovery.AddRoute(ctx, address, route, discovery.InsecureSendPasswordInClear()); err != nil {
			t.Error(err)
		}
		route.Password = "wrong"
		if err := discovery.AddRoute(ctx, address, route, discovery.InsecureSendPasswordInClear()); !errors.Is(err, adscodec.CodeInvalidAccess) {
			t.Error(err)
		}
	})
	t.Run("server", func(t *testing.T) {
		t.Parallel()
		args := serverArgs(t, net, raw)
		for i, adapter := range []string{"adslib", "ads-rs", "ads-async"} {
			t.Run(adapter, func(t *testing.T) {
				t.Parallel()
				host, local := fmt.Sprintf("%s%d", subnet, 50+i), fmt.Sprintf("192.0.2.%d.1.1", 60+i)
				id := container(t, append(append([]string{"--ip", host}, args...), "-udp", ":48899")...)
				eventually(t, "the server runs", func() bool { return docker(t, "inspect", "-f", "{{.State.Running}}", id) == "true" })
				run := func(op string, flags ...string) string {
					cmd := exec.Command("docker", append([]string{"run", "--rm", "--network", net, "--ip", fmt.Sprintf("%s%d", subnet, 60+i), image(adapter), "client", op,
						"--host", host, "--target-netid", f.NetID, "--target-port", fmt.Sprint(f.Port), "--local-netid", local}, flags...)...)
					out, _ := cmd.Output()
					var a answer
					if err := json.Unmarshal(out, &a); err != nil {
						t.Fatalf("%s: %q, %v", op, out, err)
					}
					if a.OK {
						return string(a.Result)
					}
					if a.Error.ADSError != nil {
						return fmt.Sprint(a.Error.Code, " ", *a.Error.ADSError)
					}
					return a.Error.Code
				}
				// What the library does not tell is null.
				name, version := fmt.Sprintf("%q", f.DeviceName), "null"
				switch adapter {
				case "adslib":
					name = "null"
				case "ads-rs":
					version = fmt.Sprintf(`{"build":%d,"major":%d,"minor":%d}`, v.Build, v.Major, v.Minor)
				}
				var got, want map[string]any
				identity := run("identify")
				if err := errors.Join(json.Unmarshal([]byte(identity), &got), json.Unmarshal(fmt.Appendf(nil, `{"netId":%q,"name":%s,"version":%s}`, f.NetID, name, version), &want)); err != nil || fmt.Sprint(got) != fmt.Sprint(want) {
					t.Errorf("identify: %s, want %v (%v)", identity, want, err)
				}
				add := []string{"--route-name", "me", "--route-address", fmt.Sprintf("%s%d", subnet, 60+i), "--username", "Administrator", "--password"}
				if got := run("add-route", append(add, "1")...); got != "{}" {
					t.Errorf("add-route: %s", got)
				}
				refusal := fmt.Sprint("ads-error ", int(adscodec.CodeInvalidAccess))
				if adapter == "ads-async" { // it knows only the malformed answer of devices, see LIMITATIONS.md
					refusal = "timeout"
				}
				if got := run("add-route", append(add, "wrong")...); got != refusal {
					t.Errorf("add-route with a wrong password: %s, want %s", got, refusal)
				}
				// The server got the route as the client was told to send it.
				if want := fmt.Sprintf(`route "me" to %s at "%s%d", user "Administrator", temporary false`, local, subnet, 60+i); !strings.Contains(docker(t, "logs", id), want) {
					t.Errorf("the server did not log %s", want)
				}
			})
		}
	})
}

// testClient runs package client against the ADS server of Beckhoff's .NET
// packages. The host reaches it from the gateway address of the network.
// dialAnd is a dialer that tells about each connection.
func dialAnd(made func(io.Closer)) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		c, err := new(net.Dialer).DialContext(ctx, network, address)
		if err == nil {
			made(c)
		}
		return c, err
	}
}

func testClient(t *testing.T, net string, f Fixture, target ams.Addr) {
	local := ams.Addr{NetID: ams.NetID{192, 0, 2, 30, 1, 1}, Port: 33000}
	id := container(t, "--network", net, "--ip", subnet+"10", "-p", "127.0.0.1::48898", image("beckhoff-dotnet"),
		"server", "--route", local.NetID.String()+"="+subnet+"1")
	eventually(t, "the server is healthy", func() bool { return docker(t, "inspect", "-f", "{{.State.Health.Status}}", id) == "healthy" })
	address := docker(t, "port", id, "48898/tcp")

	connect := func(t *testing.T, opts ...client.Option) (*client.Client, *client.Device, context.Context) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		var c *client.Client
		// The router of the server has one connection for an AMS address. Until
		// it has noticed the end of the last one, answers go there.
		eventually(t, "the server answers", func() bool {
			var err error
			if c, err = client.Dial(ctx, address, append([]client.Option{client.WithLocalAddr(local)}, opts...)...); err != nil {
				return false
			}
			once, stop := context.WithTimeout(ctx, time.Second)
			defer stop()
			if _, err = c.Device(target).State(once); err != nil {
				_ = c.Close()
			}
			return err == nil
		})
		t.Cleanup(func() { _ = c.Close(); cancel() })
		return c, c.Device(target), ctx
	}

	t.Run("requests", func(t *testing.T) {
		c, d, ctx := connect(t)
		v := f.DeviceVersion
		if i, err := d.Info(ctx); err != nil || i != (adscodec.DeviceInfo{Name: f.DeviceName, Major: v.Major, Minor: v.Minor, Build: v.Build}) {
			t.Errorf("info %+v, %v", i, err)
		}
		if s, err := d.State(ctx); err != nil || uint16(s.ADS) != f.ADSState || s.Device != f.DeviceState {
			t.Errorf("state %+v, %v", s, err)
		}
		symbols, err := d.Symbols(ctx)
		if err != nil {
			t.Fatal(err)
		}
		types, err := d.Types(ctx)
		if err != nil {
			t.Fatal(err)
		}
		// The reference is no TwinCAT 3 runtime, and says so with a code the
		// client takes for that.
		if r := types.Revision(); r.HasOnlineChanges || r.HasTimestamp {
			t.Errorf("revision: %v", r)
		}
		if name, ok := types.EnumName("E_Color", 3); !ok || name != "Green" {
			t.Errorf("E_Color 3 is %q", name)
		}
		listed := map[string]adscodec.Symbol{}
		for _, s := range symbols {
			listed[strings.ToLower(s.Name)] = s
		}
		for _, s := range f.Symbols {
			t.Run(s.Name, func(t *testing.T) {
				want, err := f.Data(s)
				if err != nil {
					t.Fatal(err)
				}
				entry := listed[strings.ToLower(s.Name)]
				if int(entry.Size) != len(want) || !strings.EqualFold(entry.Type, s.Type) {
					t.Errorf("listed as %+v", entry)
				}
				h, err := d.Open(ctx, s.Name)
				if err != nil {
					t.Fatal(err)
				}
				if got, err := h.Read(ctx); err != nil || !bytes.Equal(got, want) {
					t.Errorf("by handle %x, %v; want %x", got, err, want)
				}
				typed, err := d.OpenTyped(ctx, types, s.Name)
				if err != nil {
					t.Fatal(err)
				}
				if value, err := typed.Read(ctx); err != nil || !reflect.DeepEqual(value, s.Value) {
					t.Errorf("value %#v, %v; want %#v", value, err, s.Value)
				}
				if typed.Revision().HasOnlineChanges {
					t.Error("the reference has a counter of online changes")
				}
				if err := typed.Close(ctx); err != nil {
					t.Error(err)
				}
				if _, err := adscodec.SizeOf(s.Type); err == nil {
					if value, err := d.ReadValue(ctx, s.Name); err != nil || value != s.Value {
						t.Errorf("value %v, %v", value, err)
					}
				} else if _, err := d.ReadValue(ctx, s.Name); !errors.Is(err, adscodec.ErrUnsupportedType) {
					t.Error(err)
				}
				if got, err := d.Read(ctx, entry.Group, entry.Offset, len(want)); err != nil || !bytes.Equal(got, want) {
					t.Errorf("by address %x, %v; want %x", got, err, want)
				}
				if err := h.Close(ctx); err != nil {
					t.Error(err)
				}
			})
		}
		if err := d.WriteValue(ctx, "Main.scratchDint", -123456); err != nil {
			t.Error(err)
		}
		if got, err := d.ReadValue(ctx, "Main.scratchDint"); err != nil || got != int64(-123456) {
			t.Error(got, err)
		}
		if err := d.WriteValue(ctx, "Main.scratchString", "caf\u00e9"); err != nil {
			t.Error(err)
		}
		if got, err := d.ReadValue(ctx, "Main.scratchString"); err != nil || got != "caf\u00e9" {
			t.Error(got, err)
		}
		// Structures, arrays and enumerations are written and read back.
		for name, v := range map[string]any{
			"Main.struct1": map[string]any{"flag": false, "count": int64(-5), "ratio": 0.5}, "Main.array1": []any{int64(5), int64(4), int64(3), int64(2), int64(-1)}, "Main.enum1": int64(2),
		} {
			before, err := d.ReadTyped(ctx, types, name)
			if err != nil {
				t.Error(err)
			}
			for _, v := range []any{v, before} {
				if err := d.WriteTyped(ctx, types, name, v); err != nil {
					t.Error(err)
				}
				if got, err := d.ReadTyped(ctx, types, name); err != nil || !reflect.DeepEqual(got, v) {
					t.Errorf("%s: %v, %v; want %v", name, got, err, v)
				}
			}
			h, err := d.OpenTyped(ctx, types, name)
			if err != nil {
				t.Fatal(err)
			}
			for _, v := range []any{v, before} {
				if err := h.Write(ctx, v); err != nil {
					t.Error(err)
				}
				if got, err := h.Read(ctx); err != nil || !reflect.DeepEqual(got, v) {
					t.Errorf("%s with one handle: %v, %v; want %v", name, got, err, v)
				}
			}
			if err := h.Close(ctx); err != nil {
				t.Error(err)
			}
		}
		if err := types.Check(ctx); err != nil {
			t.Error(err)
		}
		// Parts of a structure and an array have names of their own.
		for name, want := range map[string]int64{"Main.struct1.count": 77, "Main.array1[1]": -2} {
			if v, err := d.ReadValue(ctx, name); err != nil || v != want {
				t.Errorf("%s: %v, %v", name, v, err)
			}
		}
		e := listed["main.scratchdint"]
		if err := d.Write(ctx, e.Group, e.Offset, []byte{1, 2, 3, 4}); err != nil {
			t.Error(err)
		}
		if got, err := d.Read(ctx, e.Group, e.Offset, 4); err != nil || !bytes.Equal(got, []byte{1, 2, 3, 4}) {
			t.Error(got, err)
		}
		if _, err := d.Open(ctx, "Main.nope"); !errors.Is(err, adscodec.CodeSymbolNotFound) {
			t.Error(err)
		}
		if _, err := c.Device(ams.Addr{NetID: target.NetID, Port: target.Port + 1}).State(ctx); err == nil || !errors.Is(err, adscodec.CodeTargetPortNotFound) {
			t.Logf("a port that does not exist: %v", err) // what a router does is not specified here
		}
		// This server has no sum commands.
		if _, err := d.SumRead(ctx, []adscodec.ReadRequest{{Group: e.Group, Offset: e.Offset, Length: 4}}); !errors.Is(err, adscodec.CodeServiceNotSupported) {
			t.Error(err)
		}
		if s := c.Stats(); s.Malformed != 0 || s.Handles != 0 {
			t.Errorf("%+v", s)
		}
	})

	watch := func(t *testing.T, opts ...client.Option) (*client.Client, chan client.Sample) {
		c, d, ctx := connect(t, opts...)
		h, err := d.Open(ctx, "Main.watched")
		if err != nil {
			t.Fatal(err)
		}
		got := make(chan client.Sample, 10)
		sub, err := h.Subscribe(ctx, client.SubscribeRequest{Cycle: 20 * time.Millisecond}, func(s client.Sample) { got <- s })
		if err != nil {
			t.Fatal(err)
		}
		data := make([]byte, h.Symbol().Size)
		data[0] = 0x5A
		// The first sample has to be there before the value changes.
		if len(opts) > 0 {
			data[0]++
			select {
			case <-got:
			case <-ctx.Done():
				t.Fatal("no first sample")
			}
		} else {
			eventually(t, "a malformed notification", func() bool { return c.Stats().Malformed >= 1 })
		}
		if err := h.Write(ctx, data); err != nil {
			t.Fatal(err)
		}
		if len(opts) > 0 {
			select {
			case s := <-got:
				if !bytes.Equal(s.Data, data) || time.Since(s.Time).Abs() > time.Hour {
					t.Errorf("%+v, want %x", s, data)
				}
			case <-ctx.Done():
				t.Error("no sample")
			}
		} else {
			eventually(t, "malformed notifications", func() bool { return c.Stats().Malformed >= 2 })
		}
		if err := sub.Unsubscribe(ctx); err != nil {
			t.Error(err)
		}
		return c, got
	}
	// The known deviation of this server, with and without the option.
	t.Run("notifications/strict", func(t *testing.T) {
		if c, got := watch(t); len(got) != 0 || c.Stats().Compatibility != 0 || c.Err() != nil {
			t.Errorf("%d samples, %+v, %v", len(got), c.Stats(), c.Err())
		}
	})
	t.Run("shutdown", func(t *testing.T) {
		c, d, ctx := connect(t, client.WithCompatibility(client.DotNetNotificationLength))
		h, err := d.Open(ctx, "Main.watched")
		if err != nil {
			t.Fatal(err)
		}
		for range 3 {
			if _, err := h.Subscribe(ctx, client.SubscribeRequest{}, func(client.Sample) {}); err != nil {
				t.Fatal(err)
			}
		}
		if err := c.Shutdown(ctx); err != nil { // the server confirmed each removal
			t.Error(err)
		}
	})
	t.Run("requests at a time", func(t *testing.T) {
		c, d, ctx := connect(t)
		var g sync.WaitGroup
		for _, s := range f.Symbols {
			want, err := f.Data(s)
			if err != nil {
				t.Fatal(err)
			}
			if strings.HasPrefix(s.Name, "Main.scratch") || s.Name == "Main.watched" {
				continue // other tests write them
			}
			g.Go(func() {
				for range 20 {
					if got, err := d.ReadByName(ctx, s.Name, len(want)); err != nil || !bytes.Equal(got, want) {
						t.Errorf("%s: %x, %v; want %x", s.Name, got, err, want)
						return
					}
				}
			})
		}
		g.Wait()
		if s := c.Stats(); s.Malformed != 0 || s.Unmatched != 0 {
			t.Errorf("%+v", s)
		}
		all, err := d.Types(ctx)
		if err != nil {
			t.Fatal(err)
		}
		want, _ := all.Lookup("E_Color")
		if got, err := d.Type(ctx, "E_Color"); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("one type: %+v, %v; want %+v", got, err, want)
		}
	})
	t.Run("several subscriptions", func(t *testing.T) {
		c, d, ctx := connect(t, client.WithCompatibility(client.DotNetNotificationLength))
		cyclic := client.SubscribeRequest{Mode: adscodec.TransCyclic, Cycle: 20 * time.Millisecond}
		names := []string{"Main.struct1", "Main.array1", "Main.enum1"}
		var subs []*client.Subscription
		var counts [3]atomic.Int64
		for i, name := range names {
			h, err := d.Open(ctx, name)
			if err != nil {
				t.Fatal(err)
			}
			want, err := h.Read(ctx)
			if err != nil {
				t.Fatal(err)
			}
			sub, err := h.Subscribe(ctx, cyclic, func(s client.Sample) {
				if !bytes.Equal(s.Data, want) {
					t.Errorf("%s: %x, want %x", name, s.Data, want)
				}
				counts[i].Add(1)
			})
			if err != nil {
				t.Fatal(err)
			}
			subs = append(subs, sub)
		}
		eventually(t, "every subscription has samples", func() bool { return counts[0].Load() > 2 && counts[1].Load() > 2 && counts[2].Load() > 2 })
		// The end of one does not end the others.
		if err := errors.Join(subs[1].Unsubscribe(ctx), subs[1].Wait(ctx)); err != nil {
			t.Error(err)
		}
		ended, first, last := counts[1].Load(), counts[0].Load(), counts[2].Load()
		eventually(t, "the others go on", func() bool { return counts[0].Load() > first+5 && counts[2].Load() > last+5 })
		if n := counts[1].Load(); n != ended || c.Err() != nil {
			t.Errorf("%d samples after the end, %v", n-ended, c.Err())
		}
	})
	t.Run("session", func(t *testing.T) {
		probe, _, ctx := connect(t)
		_ = probe.Close() // the server has one connection for a NetID
		var mu sync.Mutex
		var conn io.Closer
		s, err := client.DialSession(ctx, address, client.Reconnect{MinWait: 200 * time.Millisecond}, client.WithLocalAddr(ams.Addr{NetID: local.NetID, Port: 33001}),
			client.WithCompatibility(client.DotNetNotificationLength), client.WithDialer(dialAnd(func(c io.Closer) {
				mu.Lock()
				defer mu.Unlock()
				conn = c
			})))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		updates := make(chan client.Update, 1000)
		// Not the variable of the other tests: while the server has a subscription of
		// a connection before, it sends the samples of all that have its variable.
		want, err := f.Data(f.symbol(t, "Main.int1"))
		if err != nil {
			t.Fatal(err)
		}
		var u *client.SessionSubscription
		eventually(t, "the server answers", func() bool {
			once, stop := context.WithTimeout(ctx, time.Second)
			defer stop()
			c, err := s.WaitClient(once)
			if err != nil {
				return false
			}
			_, err = c.Device(target).State(once)
			return err == nil
		})
		if u, err = s.Subscribe(ctx, target, "Main.int1", client.SubscribeRequest{Mode: adscodec.TransCyclic, Cycle: 50 * time.Millisecond}, func(got client.Update) { updates <- got }); err != nil {
			t.Fatal(err)
		}
		// A structure comes back when its definition, read from the server each time, is
		// the same.
		var gaps, after atomic.Int64
		structure, err := s.Subscribe(ctx, target, "Main.struct1", client.SubscribeRequest{Mode: adscodec.TransCyclic, Cycle: 50 * time.Millisecond}, func(got client.Update) {
			if got.Gap != nil {
				gaps.Add(1)
				after.Store(0)
			} else {
				after.Add(1)
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		next := func(what string) client.Update {
			t.Helper()
			select {
			case got := <-updates:
				return got
			case <-time.After(20 * time.Second):
				t.Fatalf("no %s: %v", what, u.Err())
				return client.Update{}
			}
		}
		for range 3 { // interruptions
			for range 3 {
				if got := next("sample"); got.Gap != nil || !bytes.Equal(got.Sample.Data, want) {
					t.Fatalf("%+v", got)
				}
			}
			mu.Lock()
			_ = conn.Close()
			mu.Unlock()
			got := next("gap")
			for ; got.Gap == nil; got = next("gap") {
			}
			if !errors.Is(got.Gap.Reason, client.ErrConnectionLost) {
				t.Errorf("%+v", got.Gap)
			}
		}
		if got := next("sample"); got.Gap != nil {
			t.Errorf("a second gap: %+v", got.Gap)
		}
		c, err := s.WaitClient(ctx)
		if err != nil {
			t.Fatal(err)
		}
		// This server keeps the subscriptions of the connections before. Their samples
		// arrive on the new one, and are dropped.
		eventually(t, "a sample of an old subscription", func() bool { return c.Stats().Unmatched > 0 })
		eventually(t, "the structure is back", func() bool { return structure.Err() != nil || gaps.Load() >= 3 && after.Load() > 0 })
		if structure.Err() != nil {
			t.Error(structure.Err())
		}
		if st := s.Stats(); st.Connections < 4 || st.Subscriptions != 2 {
			t.Errorf("%+v", st)
		}
		if err := s.Shutdown(ctx); err != nil {
			t.Error(err)
		}
	})
	t.Run("notifications/compatible", func(t *testing.T) {
		if c, _ := watch(t, client.WithCompatibility(client.DotNetNotificationLength)); c.Stats().Compatibility < 2 || c.Stats().Malformed != 0 {
			t.Errorf("%+v", c.Stats())
		}
	})
}

// testSum runs the sum commands of package client against the servers that have
// them: ads-async has 0xF080, ads-rs the others and 0xF083.
func testSum(t *testing.T, net string, f Fixture, target ams.Addr) {
	serve := func(t *testing.T, adapter string, n int) (*client.Client, *client.Device, context.Context) {
		t.Helper()
		local := ams.Addr{NetID: ams.NetID{192, 0, 2, 31, 1, 1}, Port: 33000}
		id := container(t, "--network", net, "--ip", fmt.Sprintf("%s%d", subnet, n), "-p", "127.0.0.1::48898", image(adapter), "server", "--route", local.NetID.String()+"="+subnet+"1")
		eventually(t, "the server is healthy", func() bool { return docker(t, "inspect", "-f", "{{.State.Health.Status}}", id) == "healthy" })
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		c, err := client.Dial(ctx, docker(t, "port", id, "48898/tcp"), client.WithLocalAddr(local))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close(); <-c.Done(); cancel() })
		return c, c.Device(target), ctx
	}
	valid := func(t *testing.T, c *client.Client) {
		t.Helper()
		if s := c.Stats(); s.Malformed != 0 || c.Err() != nil {
			t.Errorf("%+v, %v", s, c.Err())
		}
	}
	t.Run("ads-async", func(t *testing.T) {
		t.Parallel()
		c, d, ctx := serve(t, "ads-async", 11)
		var items []adscodec.ReadRequest
		var want [][]byte
		for _, s := range f.Symbols {
			if strings.HasPrefix(strings.ToUpper(s.Type), "WSTRING") {
				continue // the server does not have it
			}
			data, err := f.Data(s)
			if err != nil {
				t.Fatal(err)
			}
			e, err := d.Symbol(ctx, s.Name)
			if err != nil || int(e.Size) != len(data) {
				t.Fatalf("%s: %+v, %v", s.Name, e, err)
			}
			items, want = append(items, adscodec.ReadRequest{Group: e.Group, Offset: e.Offset, Length: e.Size}), append(want, data)
		}
		got, err := d.SumRead(ctx, items)
		if err != nil || len(got) != len(items) || len(got) < 10 {
			t.Fatalf("%d of %d results, %v", len(got), len(items), err)
		}
		for i, r := range got {
			if r.Err() != nil || !bytes.Equal(r.Data, want[i]) {
				t.Errorf("item %d: %x, %v; want %x", i, r.Data, r.Err(), want[i])
			}
		}
		// It answers the whole command with the error of an item.
		var code adscodec.ReturnCode
		if got, err := d.SumRead(ctx, append(items, adscodec.ReadRequest{Group: 1, Length: 2})); !errors.As(err, &code) || got != nil {
			t.Error(got, err)
		}
		valid(t, c)
	})
	// Written by others than ads-async. It gives no answer at all for an item
	// that it does not have.
	t.Run("pyads", func(t *testing.T) {
		t.Parallel()
		c, d, ctx := serve(t, "pyads", 16)
		entry := func(name string) adscodec.Symbol {
			i := slices.IndexFunc(f.Symbols, func(s Symbol) bool { return s.Name == name })
			data, err := f.Data(f.Symbols[i])
			if err != nil {
				t.Fatal(err)
			}
			// Its entry has a blank where the null of a string belongs.
			if e, err := d.Symbol(ctx, name); !errors.Is(err, adscodec.ErrMalformed) {
				t.Errorf("symbol %s: %+v, %v", name, e, err)
			}
			b, err := d.ReadWrite(ctx, adscodec.GroupInfoByNameEx, 0, 256, append([]byte(name), 0))
			if err != nil || len(b) < 30 {
				t.Fatalf("%s: %x, %v", name, b, err)
			}
			return adscodec.Symbol{Group: binary.LittleEndian.Uint32(b[4:]), Offset: binary.LittleEndian.Uint32(b[8:]), Size: uint32(len(data))}
		}
		a, b := entry("Main.scratchDint"), entry("Main.scratchString")
		text := append([]byte("caf\xe9"), make([]byte, b.Size-4)...)
		wrote, err := d.SumWrite(ctx, []adscodec.WriteRequest{{Group: a.Group, Offset: a.Offset, Data: []byte{1, 2, 3, 4}}, {Group: b.Group, Offset: b.Offset, Data: text}})
		if err != nil || len(wrote) != 2 || wrote[0].Err() != nil || wrote[1].Err() != nil {
			t.Errorf("sum write: %v, %v", wrote, err)
		}
		got, err := d.SumRead(ctx, []adscodec.ReadRequest{{Group: b.Group, Offset: b.Offset, Length: b.Size}, {Group: a.Group, Offset: a.Offset, Length: a.Size}})
		if err != nil || len(got) != 2 || !bytes.Equal(got[0].Data, text) || !bytes.Equal(got[1].Data, []byte{1, 2, 3, 4}) {
			t.Errorf("sum read: %v, %v", got, err)
		}
		if err := d.WriteControl(ctx, adscodec.State(6), 0, nil); err != nil {
			t.Error(err)
		}
		if got := c.Stats(); got.Malformed != 2 || got.Unmatched != 0 { // the two entries
			t.Errorf("%+v", got)
		}
	})
	t.Run("ads-rs", func(t *testing.T) {
		t.Parallel()
		c, d, ctx := serve(t, "ads-rs", 12)
		const group = 0x4020
		got, err := d.SumWrite(ctx, []adscodec.WriteRequest{{Group: group, Offset: 40, Data: []byte{1, 2, 3}}, {Group: 1, Data: []byte{9}}, {Group: group, Offset: 50, Data: []byte{4}}})
		if err != nil || len(got) != 3 || got[0].Err() != nil || got[1].Code != adscodec.CodeInvalidIndexGroup || got[2].Err() != nil {
			t.Errorf("sum write: %v, %v", got, err)
		}
		for offset, want := range map[uint32][]byte{40: {1, 2, 3}, 50: {4}} {
			if got, err := d.Read(ctx, group, offset, len(want)); err != nil || !bytes.Equal(got, want) {
				t.Errorf("after the sum write: %x, %v; want %x", got, err, want)
			}
		}
		// Its only symbol; an answer has no bytes of the items that failed.
		handle := adscodec.ReadWriteRequest{Group: adscodec.GroupHandleByName, ReadLength: 4, Data: []byte("SYMBOL")}
		unknown := handle
		unknown.Data = []byte("NOPE")
		got, err = d.SumReadWrite(ctx, []adscodec.ReadWriteRequest{handle, unknown, {Group: 1, ReadLength: 2, Data: []byte{0}}, handle})
		if err != nil || len(got) != 4 || !bytes.Equal(got[0].Data, []byte{77, 0, 0, 0}) || got[1].Code != adscodec.CodeSymbolNotFound || got[2].Code != adscodec.CodeInvalidIndexGroup || !bytes.Equal(got[3].Data, got[0].Data) {
			t.Errorf("sum read-write: %v, %v", got, err)
		}
		// What SumWriteHandles sends, but for the name: this server wants it without
		// a terminator, and has no entry for the symbol. It takes the handle to
		// release from the index offset, which is not where Beckhoff has it.
		number := binary.LittleEndian.Uint32(got[0].Data)
		wrote, err := d.SumWrite(ctx, []adscodec.WriteRequest{{Group: adscodec.GroupValueByHandle, Offset: number, Data: []byte{6, 7, 8, 9}}, {Group: adscodec.GroupValueByHandle, Offset: number + 1, Data: []byte{0}}, {Group: adscodec.GroupValueByHandle, Offset: number, Data: []byte{5}}})
		if err != nil || len(wrote) != 3 || wrote[0].Err() != nil || wrote[1].Code != adscodec.CodeSymbolNotFound || wrote[2].Err() != nil {
			t.Errorf("sum write by handle: %v, %v", wrote, err)
		}
		if got, err := d.Read(ctx, adscodec.GroupValueByHandle, number, 4); err != nil || !bytes.Equal(got, []byte{5, 7, 8, 9}) {
			t.Errorf("after the sum write by handle: %x, %v", got, err)
		}
		if err := d.WriteControl(ctx, adscodec.State(6), 3, nil); err != nil {
			t.Error(err)
		}
		if s, err := d.State(ctx); err != nil || s != (adscodec.DeviceState{ADS: 6, Device: 3}) {
			t.Errorf("after a WriteControl: %+v, %v", s, err)
		}
		if _, err := d.SumRead(ctx, []adscodec.ReadRequest{{Group: group, Length: 1}}); !errors.Is(err, adscodec.CodeInvalidIndexGroup) {
			t.Error("the server has a sum read now, test it:", err)
		}
		// But it has 0xF083, with the length of each item.
		items := []adscodec.ReadRequest{{Group: group, Offset: 40, Length: 3}, {Group: 1, Length: 2}, {Group: group, Offset: 40, Length: 1}}
		if got, err := d.SumReadEx(ctx, items); err != nil || len(got) != 3 || !bytes.Equal(got[0].Data, []byte{1, 2, 3}) || got[1].Code != adscodec.CodeInvalidIndexGroup || !bytes.Equal(got[2].Data, []byte{1}) {
			t.Errorf("sum read with lengths: %v, %v", got, err)
		}
		valid(t, c)
	})
}

// testDeclarations has two clients decode values of package server whose meaning
// is not in the type alone. Where they differ from this module, the text says so.
func testDeclarations(t *testing.T, net string) {
	f, raw := fixture(t, "baseline")
	args := serverArgs(t, net, raw)
	for i, adapter := range []string{"beckhoff-dotnet", "ads-client"} {
		t.Run(adapter, func(t *testing.T) {
			t.Parallel()
			host, from := fmt.Sprintf("%s%d", subnet, 100+i), fmt.Sprintf("%s%d", subnet, 102+i)
			local := fmt.Sprintf("192.0.2.%d.1.1", 102+i)
			id := container(t, append(append([]string{"--ip", host}, args...), "-dotnet", "-declarations", "-route", local+"="+from)...)
			eventually(t, "the server runs", func() bool { return docker(t, "inspect", "-f", "{{.State.Running}}", id) == "true" })
			want := map[string]string{
				"text": `"€"`, "plain": `"é"`, "texts": `{"text":"€","plain":"é"}`, "holder": `{"list":["€","€"]}`, "list": `["€","€"]`,
				// Only the type has the attribute. Both read Latin-1, and this module
				// refuses to guess.
				"alias": `"\u00e2\u201a\u00ac"`,
				"all":   `{"a":1,"b":2}`, "own": `{"a":1,"b":2}`,
			}
			if adapter == "ads-client" {
				want["list"] = `["\u00e2\u201a\u00ac","\u00e2\u201a\u00ac"]` // it does not give the encoding to the elements
			} else {
				want["own"] = `{"b":2}` // its members without those of the base, which the library has in another list
			}
			for name, text := range want {
				cmd := exec.Command("docker", "run", "--rm", "--network", net, "--ip", from, image(adapter), "client", "read-value",
					"--host", host, "--target-netid", f.NetID, "--target-port", fmt.Sprint(f.Port), "--local-netid", local, "--symbol", "Declared."+name)
				out, _ := cmd.Output()
				var a answer
				if err := json.Unmarshal(out, &a); err != nil {
					t.Fatalf("%s: %q, %v", name, out, err)
				}
				var got struct{ Value any }
				_ = json.Unmarshal(a.Result, &got)
				var value any
				if err := json.Unmarshal([]byte(text), &value); err != nil {
					t.Fatal(err)
				}
				if !a.OK || !reflect.DeepEqual(got.Value, value) {
					t.Errorf("%s: %s, %+v; want %s", name, a.Result, a.Error, text)
				}
			}
		})
	}
}

// testMethods calls the methods of the fixture "methods": package client those
// of Beckhoff's .NET server, and two reference clients those of package server.
func testMethods(t *testing.T, net string) {
	f, raw := fixture(t, "methods")
	target, err := f.Addr()
	if err != nil {
		t.Fatal(err)
	}
	// calls runs fn for each call as a subtest, and returns how many there are.
	calls := func(t *testing.T, fn func(t *testing.T, m Method, c Call)) int {
		t.Helper()
		n := 0
		for _, typ := range f.Types {
			for _, m := range typ.Methods {
				for _, c := range m.Calls {
					t.Run(m.Name, func(t *testing.T) { fn(t, m, c) })
					n++
				}
			}
		}
		if n < 5 {
			t.Errorf("the fixture has %d calls", n)
		}
		return n
	}
	block := f.Symbols[0].Name
	t.Run("client", func(t *testing.T) {
		t.Parallel()
		local := ams.Addr{NetID: ams.NetID{192, 0, 2, 33, 1, 1}, Port: 33000}
		id := container(t, "--network", net, "--ip", subnet+"14", "-p", "127.0.0.1::48898", image("beckhoff-dotnet"),
			"server", "--fixture", "methods", "--route", local.NetID.String()+"="+subnet+"1")
		eventually(t, "the server is healthy", func() bool { return docker(t, "inspect", "-f", "{{.State.Health.Status}}", id) == "healthy" })
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		c, err := client.Dial(ctx, docker(t, "port", id, "48898/tcp"), client.WithLocalAddr(local))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = c.Close() }()
		d := c.Device(target)
		types, err := d.Types(ctx)
		if err != nil {
			t.Fatal(err)
		}
		// The reference has no counter of online changes.
		if _, err := d.OpenMethod(ctx, types, block, "Mixed"); !errors.Is(err, client.ErrNoOnlineChangeDetection) || !errors.Is(err, client.ErrNotSent) {
			t.Error(err)
		}
		allow := client.AllowUndetectedOnlineChange()
		calls(t, func(t *testing.T, m Method, call Call) {
			h, err := d.OpenMethod(ctx, types, block, strings.ToUpper(m.Name), allow)
			if err != nil {
				t.Fatal(err)
			}
			got, err := h.Call(ctx, call.Arguments)
			if want := (client.MethodResult{Return: call.ReturnValue, Outputs: call.Outputs}); err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("%s: %v, %v; want %v", m.Name, got, err, want)
			}
			if err := h.Close(ctx); err != nil {
				t.Error(err)
			}
		})
		// The server answers 1 for any failure, also after a method ran.
		_, err = d.CallMethod(ctx, types, block, "Mixed", map[string]any{"a": false, "b": 1.5, "c": -2}, allow)
		if !errors.Is(err, client.ErrOutcomeUnknown) || !errors.Is(err, adscodec.ReturnCode(1)) || errors.Is(err, client.ErrNotSent) {
			t.Error(err)
		}
		if s := c.Stats(); s.Malformed+s.Unmatched != 0 || s.Handles != 0 {
			t.Errorf("%+v", s)
		}
	})
	t.Run("server", func(t *testing.T) {
		t.Parallel()
		args := serverArgs(t, net, raw)
		for i, adapter := range []string{"beckhoff-dotnet", "ads-client"} {
			t.Run(adapter, func(t *testing.T) {
				t.Parallel()
				host, local := fmt.Sprintf("%s%d", subnet, 80+i), fmt.Sprintf("192.0.2.%d.1.1", 90+i)
				id := container(t, append(append([]string{"--ip", host}, args...), "-dotnet", "-route", fmt.Sprintf("%s=%s%d", local, subnet, 90+i))...)
				eventually(t, "the server runs", func() bool { return docker(t, "inspect", "-f", "{{.State.Running}}", id) == "true" })
				run := func(method, arguments string) answer {
					cmd := exec.Command("docker", "run", "--rm", "--network", net, "--ip", fmt.Sprintf("%s%d", subnet, 90+i), image(adapter), "client", "call",
						"--host", host, "--target-netid", f.NetID, "--target-port", fmt.Sprint(f.Port), "--local-netid", local,
						"--symbol", strings.ToUpper(block), "--method", method, "--arguments", arguments)
					out, _ := cmd.Output()
					var a answer
					if err := json.Unmarshal(out, &a); err != nil {
						t.Fatalf("%s: %q, %v", method, out, err)
					}
					return a
				}
				n := calls(t, func(t *testing.T, m Method, call Call) {
					a := run(m.Name, call.ArgumentsJSON)
					var got, want any
					_ = json.Unmarshal(a.Result, &got)
					if err := json.Unmarshal([]byte(call.ResultJSON), &want); err != nil {
						t.Fatal(err)
					}
					if !a.OK || !reflect.DeepEqual(got, want) {
						t.Errorf("%s: %s, %+v; want %s", m.Name, a.Result, a.Error, call.ResultJSON)
					}
				})
				if a := run("Mixed", `{"a":false,"b":1.5,"c":-2}`); a.OK || a.Error.ADSError == nil || *a.Error.ADSError != int(adscodec.CodeInvalidData) {
					t.Errorf("other arguments: %s, %+v", a.Result, a.Error)
				}
				// One event for each call: every client sent it once.
				eventually(t, fmt.Sprintf("the server ran %d calls and refused one", n), func() bool {
					log := docker(t, "logs", id)
					return strings.Count(log, "Kind:ChangeDone") == n && strings.Count(log, "Kind:ChangeRefused") == 1
				})
			})
		}
	})
}

type listed struct {
	Name   string `json:"name"`
	Type   string `json:"type"`
	Size   int    `json:"size"`
	Group  int    `json:"indexGroup"`
	Offset int    `json:"indexOffset"`
}

type answer struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code     string `json:"code"`
		ADSError *int   `json:"adsError"`
		Message  string `json:"message"`
	} `json:"error"`
}

// serverArgs builds the test server and returns the arguments of docker run
// that start it in a container.
func serverArgs(t *testing.T, net string, raw []byte) []string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "fixture.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	build := exec.Command("go", "build", "-o", filepath.Join(dir, "testserver"), "./testserver")
	build.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+docker(t, "image", "inspect", "-f", "{{.Architecture}}", image("adslib")))
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return []string{"--network", net, "-v", dir + ":/srv:ro", "--entrypoint", "/srv/testserver", "--no-healthcheck", image("adslib"),
		"-fixture", "/srv/fixture.json", "-listen", ":48898"}
}

// testServer runs every reference client against package server.
func testServer(t *testing.T, net string, f Fixture, raw []byte) {
	args := serverArgs(t, net, raw)
	netID := func(i int) string { return fmt.Sprintf("192.0.2.%d.1.1", 40+i) }
	for i := range clients {
		args = append(args, "-route", fmt.Sprintf("%s=%s%d", netID(i), subnet, 40+i))
	}
	for i, adapter := range clients {
		t.Run(adapter, func(t *testing.T) {
			t.Parallel()
			host := fmt.Sprintf("%s%d", subnet, 20+i)
			args := append([]string{"--ip", host}, args...)
			if adapter == "beckhoff-dotnet" {
				args = append(args, "-dotnet")
			}
			id := container(t, args...)
			can := map[string]bool{}
			for _, o := range capabilitiesOf(t, adapter).Client {
				can[o] = true
			}
			p := newPeer(t, net, adapter, 40+i, netID(i), host, f)
			run := func(op string, flags ...string) answer { t.Helper(); return p.run(t, op, flags...) }
			// check compares the result with want, a JSON document.
			check := func(op, want string, flags ...string) {
				t.Helper()
				if !can[op] {
					t.Logf("%s: not offered by the adapter", op)
					return
				}
				a := run(op, flags...)
				if !a.OK {
					t.Errorf("%s %v: %+v", op, flags, a.Error)
					return
				}
				var got, wanted any
				_ = json.Unmarshal(a.Result, &got)
				if err := json.Unmarshal([]byte(want), &wanted); err != nil {
					t.Fatal(err)
				}
				if fmt.Sprint(got) != fmt.Sprint(wanted) {
					t.Errorf("%s %v: %s, want %s", op, flags, a.Result, want)
				}
			}
			refused := func(op string, code adscodec.ReturnCode, flags ...string) {
				t.Helper()
				if a := run(op, flags...); a.OK || a.Error.ADSError == nil || *a.Error.ADSError != int(code) {
					t.Errorf("%s %v: %+v, want %v", op, flags, a.Error, code)
				}
			}
			v := f.DeviceVersion
			check("device-info", fmt.Sprintf(`{"name":%q,"version":{"major":%d,"minor":%d,"build":%d}}`, f.DeviceName, v.Major, v.Minor, v.Build))
			check("state", fmt.Sprintf(`{"adsState":%d,"deviceState":%d}`, f.ADSState, f.DeviceState))
			offset, scratch := 0, 0
			var list []listed
			for _, s := range f.Symbols {
				data, err := f.Data(s)
				if err != nil {
					t.Fatal(err)
				}
				list = append(list, listed{s.Name, s.Type, len(data), int(server.SymbolGroup), offset})
				if s.Name == "Main.scratchDint" {
					scratch = offset
				} else if !strings.Contains(s.Name, "scratch") && !strings.Contains(s.Name, "watched") {
					hexData := fmt.Sprintf(`{"data":%q}`, hex.EncodeToString(data))
					check("read", hexData, "--symbol", s.Name, "--length", fmt.Sprint(len(data)))
					if s.Name == "Main.lreal1" {
						check("read-raw", hexData, "--index-group", fmt.Sprint(server.SymbolGroup), "--index-offset", fmt.Sprint(offset), "--length", fmt.Sprint(len(data)))
					}
					switch s.Type {
					case "SINT", "LINT", "WSTRING(20)", "ARRAY [0..4] OF INT", "ST_Sample":
						if adapter == "adslib" { // the library does not convert these
							if a := run("read-value", "--symbol", s.Name); a.String() != "unsupported" {
								t.Errorf("read-value %s: %s", s.Name, a)
							}
							break
						}
						fallthrough
					default:
						check("read-value", fmt.Sprintf(`{"value":%s}`, s.JSON), "--symbol", s.Name)
					}
				}
				offset += len(data)
			}
			if can["symbols"] { // the order is the adapter's
				a := run("symbols")
				var got struct{ Symbols []listed }
				if err := json.Unmarshal(a.Result, &got); err != nil || !a.OK {
					t.Errorf("symbols: %+v %v", a.Error, err)
				}
				slices.SortFunc(got.Symbols, func(a, b listed) int { return a.Offset - b.Offset })
				if !slices.Equal(got.Symbols, list) {
					t.Errorf("symbols: %+v, want %+v", got.Symbols, list)
				}
			}
			check("write", `{}`, "--symbol", "Main.scratchDint", "--data", "15cd5b07")
			check("read", `{"data":"15cd5b07"}`, "--symbol", "Main.scratchDint", "--length", "4")
			at := []string{"--index-group", fmt.Sprint(server.SymbolGroup), "--index-offset", fmt.Sprint(scratch)}
			check("write-raw", `{}`, append(at, "--data", fmt.Sprintf("%02x020304", i))...)
			check("read-raw", fmt.Sprintf(`{"data":"%02x020304"}`, i), append(at, "--length", "4")...)
			// Sum commands: an item that is refused does not stop the others.
			if can["sum-write"] {
				group, now := server.SymbolGroup, fmt.Sprintf("0a0b0c%02x", i)
				check("sum-write", `{"items":[{"adsError":0},{"adsError":1794},{"adsError":1796}]}`, "--items", fmt.Sprintf("%d:%d:%s,1:0:0000,%d:0:01", group, scratch, now, group))
				check("read", fmt.Sprintf(`{"data":%q}`, now), "--symbol", "Main.scratchDint", "--length", "4")
				first, err := f.Data(f.Symbols[0])
				if err != nil {
					t.Fatal(err)
				}
				good, last := fmt.Sprintf(`{"adsError":0,"data":%q}`, now), fmt.Sprintf(`{"adsError":0,"data":"%02x"}`, first[0])
				items := []string{fmt.Sprintf("%d:%d:4", group, scratch), "1:0:2", fmt.Sprintf("%d:0:1", group)}
				check("sum-read", fmt.Sprintf(`{"items":[%s,{"adsError":1794,"data":""},%s]}`, good, last), "--items", strings.Join(items, ","))
				name := func(length int, symbol string) string {
					return fmt.Sprintf("%d:0:%d:%x", adscodec.GroupValueByName, length, symbol+"\x00")
				}
				check("sum-read-write", fmt.Sprintf(`{"items":[%s,{"adsError":1808,"data":""},{"adsError":1794,"data":""},{"adsError":0,"data":"0a0b"}]}`, good),
					"--items", strings.Join([]string{name(9, "Main.scratchDint"), name(4, "Main.nope"), "1:0:2:00", name(2, "Main.scratchDint")}, ","))
			}
			refused("read", adscodec.CodeSymbolNotFound, "--symbol", "Main.nope", "--length", "2")
			refused("write", adscodec.CodeInvalidAccess, "--symbol", "Main.int1", "--data", "0100")
			refused("write-raw", adscodec.CodeInvalidAccess, "--index-group", fmt.Sprint(server.SymbolGroup), "--index-offset", "0", "--data", "01")

			before, after := run("read", "--symbol", "Main.watched", "--length", "2"), fmt.Sprintf("%02x5a", i)
			var now struct{ Data string }
			_ = json.Unmarshal(before.Result, &now)
			check("notify", fmt.Sprintf(`{"samples":[%q,%q]}`, now.Data, after), "--symbol", "Main.watched", "--data", after)
			// The second device behind the same address, and one that is not there.
			first := p.target
			at2 := func(port uint16) { p.target = append(slices.Clone(first), "--target-port", fmt.Sprint(port)) }
			at2(f.Port + 1)
			check("state", `{"adsState":6,"deviceState":9}`)
			check("read", `{"data":"d204"}`, "--symbol", "Second.value", "--length", "2")
			check("write", `{}`, "--symbol", "Second.value", "--data", "0100")
			check("read", `{"data":"0100"}`, "--symbol", "Second.value", "--length", "2")
			refused("read", adscodec.CodeSymbolNotFound, "--symbol", "Main.int1", "--length", "2")
			at2(f.Port + 2)
			t.Logf("no device on the port: %s", run("state"))
			p.target = first
			refused("read", adscodec.CodeSymbolNotFound, "--symbol", "Second.value", "--length", "2")
			if out := docker(t, "inspect", "-f", "{{.State.Running}}", id); out != "true" {
				t.Error("the server ended")
			}
		})
	}
}
