//go:build interop

// SPDX-License-Identifier: MIT

package interop

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/server"
)

const subnet = "10.214.0."

var clients = []string{"beckhoff-dotnet", "adslib", "ads-rs", "ads-client"}

// The images of ads-interop v0.1.0, from the manifest.json of its release.
var images = map[string]string{
	"beckhoff-dotnet": "ghcr.io/otfabric/ads-interop-beckhoff-dotnet@sha256:f0aa2e18f10f674e6ba5c52b2cb7c71f932ffa1531fcbad922d231f683d6e170",
	"adslib":          "ghcr.io/otfabric/ads-interop-adslib@sha256:c8faade2d3914163ca4caf7dd11f949a737497a54c15982d5c64877cc657455e",
	"ads-rs":          "ghcr.io/otfabric/ads-interop-ads-rs@sha256:f5ad9078d460bb2d8a4c67ef5b8204238adfb76cdb819e472ff9f729a2be9afc",
	"ads-client":      "ghcr.io/otfabric/ads-interop-ads-client@sha256:24e754fcfffef0655510fa3bfd9cabe6298490cb290efc2f66bc89d2d12824bc",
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
	for _, a := range clients {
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

func fixture(t *testing.T) (Fixture, []byte) {
	t.Helper()
	b := []byte(docker(t, "run", "--rm", image("beckhoff-dotnet"), "print-fixture"))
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
	f, raw := fixture(t)
	target, err := f.Addr()
	if err != nil {
		t.Fatal(err)
	}
	t.Run("client", func(t *testing.T) { t.Parallel(); testClient(t, net, f, target) })
	t.Run("server", func(t *testing.T) { t.Parallel(); testServer(t, net, f, raw) })
}

// testClient runs package client against the ADS server of Beckhoff's .NET
// packages. The host reaches it from the gateway address of the network.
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
		listed := map[string]adscodec.Symbol{}
		for _, s := range symbols {
			listed[strings.ToLower(s.Name)] = s
		}
		for _, s := range f.Symbols {
			t.Run(s.Name, func(t *testing.T) {
				want, err := s.Data()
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
				value, err := h.ReadValue(ctx)
				if again, err2 := adscodec.EncodeValue(s.Type, value); err != nil || err2 != nil || !bytes.Equal(again, want) {
					t.Errorf("value %v, %v, %v", value, err, err2)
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
	t.Run("notifications/compatible", func(t *testing.T) {
		if c, _ := watch(t, client.WithCompatibility(client.DotNetNotificationLength)); c.Stats().Compatibility < 2 || c.Stats().Malformed != 0 {
			t.Errorf("%+v", c.Stats())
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

// testServer runs every reference client against package server.
func testServer(t *testing.T, net string, f Fixture, raw []byte) {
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
	args := []string{"--network", net, "-v", dir + ":/srv:ro", "--entrypoint", "/srv/testserver", "--no-healthcheck", image("adslib"),
		"-fixture", "/srv/fixture.json", "-listen", ":48898"}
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
			var caps struct {
				Operations []string `json:"clientOperations"`
			}
			doc := docker(t, "run", "--rm", image(adapter), "print-capabilities")
			if err := json.Unmarshal([]byte(doc), &caps); err != nil || len(caps.Operations) == 0 {
				t.Fatalf("capabilities %s, %v", doc, err)
			}
			can := map[string]bool{}
			for _, o := range caps.Operations {
				can[o] = true
			}
			run := func(op string, flags ...string) answer {
				t.Helper()
				args := append([]string{"run", "--rm", "--network", net, "--ip", fmt.Sprintf("%s%d", subnet, 40+i), image(adapter), "client", op, "--host", host,
					"--target-netid", f.NetID, "--target-port", fmt.Sprint(f.Port), "--local-netid", netID(i)}, flags...)
				var stderr bytes.Buffer
				cmd := exec.Command("docker", args...)
				cmd.Stderr = &stderr
				out, _ := cmd.Output()
				var a answer
				if err := json.Unmarshal(out, &a); err != nil {
					t.Fatalf("%s %v: %q, %s", op, flags, out, &stderr)
				}
				return a
			}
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
				data, err := s.Data()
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
					value, _ := json.Marshal(s.Value)
					if adapter == "ads-client" { // it reads the description of every type, see LIMITATIONS.md
						refused("read-value", adscodec.CodeInvalidIndexGroup, "--symbol", s.Name)
					} else {
						check("read-value", fmt.Sprintf(`{"value":%s}`, value), "--symbol", s.Name)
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
			refused("read", adscodec.CodeSymbolNotFound, "--symbol", "Main.nope", "--length", "2")
			refused("write", adscodec.CodeInvalidAccess, "--symbol", "Main.int1", "--data", "0100")
			refused("write-raw", adscodec.CodeInvalidAccess, "--index-group", fmt.Sprint(server.SymbolGroup), "--index-offset", "0", "--data", "01")

			before, after := run("read", "--symbol", "Main.watched", "--length", "2"), fmt.Sprintf("%02x5a", i)
			var now struct{ Data string }
			_ = json.Unmarshal(before.Result, &now)
			check("notify", fmt.Sprintf(`{"samples":[%q,%q]}`, now.Data, after), "--symbol", "Main.watched", "--data", after)
			if out := docker(t, "inspect", "-f", "{{.State.Running}}", id); out != "true" {
				t.Error("the server ended")
			}
		})
	}
}
