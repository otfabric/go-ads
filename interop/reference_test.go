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
	"os/exec"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/client"
)

// The other limit of each type of the fixture "types", which starts with one.
var limits = []struct{ symbol, value string }{
	{"bool", `true`}, {"byte", `255`}, {"word", `65535`}, {"dword", `4294967295`}, {"lword", `18446744073709551615`},
	{"sint", `127`}, {"usint", `255`}, {"int", `32767`}, {"uint", `65535`}, {"dint", `2147483647`}, {"udint", `4294967295`},
	{"lint", `9223372036854775807`}, {"ulint", `18446744073709551615`},
	{"real", `3.4028234663852886e+38`}, {"lreal", `1.7976931348623157e+308`},
	{"string", `"ABCDEFGHIé"`}, {"wstring", `"ÄÖÜ€漢字ABCD"`},
	{"time", `4294967295`}, {"date", `4294944000`}, {"tod", `86399999`}, {"dt", `4294967295`},
	{"ltime", `18446744073709551615`}, {"ldate", `9223286400000000000`}, {"ltod", `86399999999999`}, {"ldt", `9223372036854775807`},
	{"enum", `300`}, {"negative", `[-300,32767,-32768]`}, {"grid", `[[6,5,4],[3,2,-1]]`},
	{"outer", `{"flag":false,"inner":{"small":255,"large":-9007199254740993},"list":[-1,-2,-3,-4]}`},
	{"inners", `[{"small":3,"large":9223372036854775807},{"small":4,"large":-9223372036854775808}]`},
}

func (f Fixture) symbol(t *testing.T, name string) Symbol {
	t.Helper()
	i := slices.IndexFunc(f.Symbols, func(s Symbol) bool { return strings.EqualFold(s.Name, name) })
	if i < 0 {
		t.Fatalf("the fixture has no %s", name)
	}
	return f.Symbols[i]
}

// dial connects to a server in a container from the host.
func dial(t *testing.T, id string, local ams.NetID, opts ...client.Option) *client.Client {
	t.Helper()
	c, err := client.Dial(t.Context(), docker(t, "port", id, "48898/tcp"), append(opts, client.WithLocalAddr(ams.Addr{NetID: local, Port: 33000}))...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func healthy(t *testing.T, id string) {
	t.Helper()
	eventually(t, "the server is healthy", func() bool { return docker(t, "inspect", "-f", "{{.State.Health.Status}}", id) == "healthy" })
}

// testTypes reads and writes every elementary type at its limits, in both
// directions.
func testTypes(t *testing.T, net string) {
	f, raw := fixture(t, "types")
	target, err := f.Addr()
	if err != nil {
		t.Fatal(err)
	}
	t.Run("client", func(t *testing.T) { t.Parallel(); testTypesClient(t, net, f, target) })
	t.Run("server", func(t *testing.T) { t.Parallel(); testTypesServer(t, net, f, raw, target) })
}

func testTypesClient(t *testing.T, net string, f Fixture, target ams.Addr) {
	local := ams.NetID{192, 0, 2, 34, 1, 1}
	id := container(t, "--network", net, "--ip", subnet+"15", "-p", "127.0.0.1::48898", image("beckhoff-dotnet"),
		"server", "--fixture", "types", "--route", local.String()+"="+subnet+"1")
	healthy(t, id)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	c := dial(t, id, local, client.WithCompatibility(client.DotNetNotificationLength))
	d := c.Device(target)
	types, err := d.Types(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range limits {
		t.Run(l.symbol, func(t *testing.T) {
			s := f.symbol(t, "Types."+l.symbol)
			before, err := f.Data(s)
			if err != nil {
				t.Fatal(err)
			}
			value, after, err := f.Convert(s.Type, l.value)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := d.Open(ctx, s.Name)
			if err != nil {
				t.Fatal(err)
			}
			h, err := d.OpenTyped(ctx, types, s.Name)
			if err != nil {
				t.Fatal(err)
			}
			same := func(value any, data []byte) {
				t.Helper()
				if got, err := raw.Read(ctx); err != nil || !bytes.Equal(got, data) {
					t.Errorf("the server has %x, %v; want %x", got, err, data)
				}
				if got, err := h.Read(ctx); err != nil || !reflect.DeepEqual(got, value) {
					t.Errorf("value %#v, %v; want %#v", got, err, value)
				}
			}
			same(s.Value, before)
			if err := h.Write(ctx, value); err != nil {
				t.Fatal(err)
			}
			same(value, after)
			if err := errors.Join(h.Close(ctx), raw.Close(ctx)); err != nil {
				t.Error(err)
			}
		})
	}
	t.Run("control", func(t *testing.T) {
		before, err := d.State(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := d.WriteControl(ctx, adscodec.State(6), 3, nil); err != nil {
			t.Error(err)
		}
		if s, err := d.State(ctx); err != nil || s != (adscodec.DeviceState{ADS: 6, Device: 3}) {
			t.Errorf("%+v, %v", s, err)
		}
		if err := d.WriteControl(ctx, before.ADS, before.Device, []byte{1, 2}); err != nil {
			t.Error(err)
		}
		if s, err := d.State(ctx); err != nil || s != before {
			t.Errorf("%+v, %v", s, err)
		}
	})
	// The server takes the times of a request for units of 100 ns. That is what
	// this package sends; what TwinCAT does is not known, see docs/STANDARDS.md.
	t.Run("cyclic", func(t *testing.T) {
		var got [2][]time.Time
		for i, cycle := range []time.Duration{100 * time.Millisecond, 200 * time.Millisecond} {
			samples := make(chan client.Sample, 100)
			h, err := d.Open(ctx, "Types.int")
			if err != nil {
				t.Fatal(err)
			}
			sub, err := h.Subscribe(ctx, client.SubscribeRequest{Mode: adscodec.TransCyclic, Cycle: cycle}, func(s client.Sample) { samples <- s })
			if err != nil {
				t.Fatal(err)
			}
			for len(got[i]) < 8 {
				select {
				case s := <-samples:
					got[i] = append(got[i], s.Time)
				case <-ctx.Done():
					t.Fatalf("%d samples", len(got[i]))
				}
			}
			if err := errors.Join(sub.Unsubscribe(ctx), h.Close(ctx)); err != nil {
				t.Error(err)
			}
			if apart := median(got[i]); apart < cycle*9/10 || apart > cycle*3/2 {
				t.Errorf("a cycle of %v: the samples are %v apart", cycle, apart)
			}
		}
	})
}

// median returns the median of the times between samples.
func median(times []time.Time) time.Duration {
	var apart []time.Duration
	for i := 1; i < len(times); i++ {
		apart = append(apart, times[i].Sub(times[i-1]))
	}
	slices.Sort(apart)
	return apart[len(apart)/2]
}

// peer is a reference client in a container that stays, so that an operation
// does not have to start one.
type peer struct {
	id      string
	command []string
	target  []string
}

func newPeer(t *testing.T, net, adapter string, ip int, local, host string, f Fixture) peer {
	t.Helper()
	p := peer{target: []string{"--host", host, "--target-netid", f.NetID, "--target-port", fmt.Sprint(f.Port), "--local-netid", local}}
	if err := json.Unmarshal([]byte(docker(t, "inspect", "-f", "{{json .Config.Entrypoint}}", image(adapter))), &p.command); err != nil {
		t.Fatal(err)
	}
	p.id = container(t, "--init", "--network", net, "--ip", fmt.Sprintf("%s%d", subnet, ip), "--entrypoint", "sleep", image(adapter), "infinity")
	return p
}

func (p peer) run(t *testing.T, op string, flags ...string) answer {
	t.Helper()
	var stderr bytes.Buffer
	cmd := exec.CommandContext(t.Context(), "docker", slices.Concat([]string{"exec", p.id}, p.command, []string{"client", op}, p.target, flags)...)
	cmd.Stderr = &stderr
	out, _ := cmd.Output()
	var a answer
	if err := json.Unmarshal(out, &a); err != nil {
		t.Fatalf("%s %v: %q, %s", op, flags, out, &stderr)
	}
	return a
}

func (a answer) String() string {
	switch {
	case a.OK:
		return string(a.Result)
	case a.Error.ADSError != nil:
		return fmt.Sprint(a.Error.Code, " ", *a.Error.ADSError)
	}
	return a.Error.Code
}

// allTypes are the names in limits.
const allTypes = "bool byte word dword lword sint usint int uint dint udint lint ulint real lreal string wstring time date tod dt ltime ldate ltod ldt enum negative grid outer inners"

// differences are the cases for which a reference client does not give the
// expected answer with package server, with the whole outcome (a regular
// expression) and why. Each case has to run and to differ in just this way.
var differences = []struct {
	adapter      string
	cases        []string
	outcome, why string
}{
	{"beckhoff-dotnet", []string{"lword first"}, `\{"value":"AAAAAAAAAAA="\}`, "gives an LWORD as bytes when the type table has no entry for it, as here"},
	{"beckhoff-dotnet", []string{"lword last"}, `\{"value":"//////////8="\}`, "gives an LWORD as bytes when the type table has no entry for it, as here"},
	{"beckhoff-dotnet", []string{"lword write"}, `protocol-error, nothing changed`, "the same, with a NullReferenceException"},
	{"beckhoff-dotnet", []string{"sum notify"}, `unsupported`, "the package subscribes to handles only"},
	{"adslib", []string{"sint write"}, `\{\}, stored 31`, "SymbolAccess::Write has no case for a SINT: it writes the text 127, cut to one byte, and reports success"},
	{"adslib", []string{"lint write"}, `\{\}, stored 3932323333373230`, "the same for a LINT: the text 92233720"},
	{"adslib", each("sint lint wstring negative grid outer inners", "first last"), `unsupported`, "the library does not convert the type"},
	{"adslib", each("wstring negative grid outer inners", "write"), `unsupported, nothing changed`, "the library does not convert the type"},
	{"ads-client", each("ldate ltod ldt", "first last"), `protocol-error`, "the library does not know the type"},
	{"ads-client", each("ldate ltod ldt", "write"), `protocol-error, nothing changed`, "the library does not know the type"},
	{"ads-client", []string{"grid write"}, `\{\}, stored 06000500040003000200ffff, changed \+12 to 00, changed \+20 to 00`, "counts the size of an element once for each dimension, and sends 24 bytes for 12: zeros go over the next variable, which had two other bytes there, and the caller gets a success"},
	{"ads-client", []string{"handles"}, `protocol-error`, "asks for the size and the type behind each handle, which this server does not send"},
	{"ads-async", each("lword lint ulint ltime ldate ltod ldt", "first last"), `protocol-error`, "takes these types for 4 bytes on Linux"},
	{"ads-async", each("lword lint ulint ltime ldate ltod ldt", "write"), `protocol-error, nothing changed`, "takes these types for 4 bytes on Linux"},
	{"ads-async", each("wstring negative grid outer inners", "first last"), `protocol-error`, "the library does not convert the type"},
	{"ads-async", each("wstring negative grid outer inners", "write"), `protocol-error, nothing changed`, "the library does not convert the type"},
	{"ads-async", []string{"string write"}, `protocol-error, nothing changed`, "the library writes ASCII only"},
	{"ads-async", []string{"no device on the port"}, `\{"name":"","version":\{"major":0,"minor":0,"build":0\}\}`, "ignores the error code in the AMS header, and takes the empty answer for a success"},
	{"ads-async", []string{"add-route-refused"}, `timeout`, "knows another layout of a refusal"},
	{"ads-async", []string{"cyclic"}, `every 1\d ms`, "sends milliseconds where the field has units of 100 ns"},
	{"ads-rs", []string{"cyclic"}, `every 1\d ms`, "sends milliseconds where the field has units of 100 ns"},
	{"plc4x", each("bool byte word dword lword sint usint int uint dint udint lint ulint real lreal string wstring", "first last"), `protocol-error`, "looks up elementary types in the type table too, and the fixture has no entries for them"},
	{"plc4x", each("bool byte word dword lword sint usint int uint dint udint lint ulint real lreal string wstring", "write"), `protocol-error, nothing changed`, "the same"},
	{"plc4x", []string{"on-change", "unknown"}, `protocol-error`, "the same for a UINT, and it gives no ADS error for an unknown symbol"},
	{"plc4x", each("enum", "first last"), `\{"value":\{\}\}`, "gives an enumeration as a structure without members"},
	{"plc4x", each("enum ltime", "write"), `protocol-error, nothing changed`, "does not write an enumeration, nor the largest LTIME"},
	{"plc4x", []string{"ltime last"}, `\{"value":-1\}`, "keeps an LTIME as a signed number"},
	{"plc4x", []string{"ldate last"}, `\{"value":9223286400000000000000\}`, "gives a thousand times the number"},
	{"plc4x", []string{"ldt last"}, `\{"value":9223372036854000775807\}`, "gives another number, with too many digits for the milliseconds"},
	{"plc4x", []string{"symbols"}, `(?s)\{"symbols":\[.*"type":null.*`, "the adapter gives no names of types"},
	{"plc4x", []string{"cyclic"}, `every 1\d ms`, "sends milliseconds where the field has units of 100 ns"},
	{"plc4x", []string{"sum read", "sum write"}, `protocol-error`, "gives no ADS error when an item fails"},
	{"pyads", []string{"string write"}, `ads-error 1797, nothing changed`, "sends a STRING as UTF-8, which is too long"},
	{"pyads", []string{"string last"}, `protocol-error`, "reads a STRING as UTF-8, and this one is not"},
	{"pyads", each("negative grid outer inners", "first last"), `protocol-error`, "the library does not convert the type"},
	{"pyads", each("negative grid outer inners", "write"), `protocol-error, nothing changed`, "the library does not convert the type"},
	{"pyads", []string{"add-route-refused"}, `protocol-error`, "knows another layout of a refusal"},
}

// report collects what a reference client answered.
type report struct {
	adapter string
	mu      sync.Mutex
	seen    map[string]bool // the cases that ran and have a difference
}

// check takes the outcome of one case: the expected one, or the whole of the
// difference listed for this very case.
func (r *report) check(t *testing.T, what, outcome string, ok bool) {
	t.Helper()
	listed, matches := difference(r.adapter, what, outcome)
	if listed {
		r.mu.Lock()
		r.seen[what] = true
		r.mu.Unlock()
	}
	switch {
	case ok && listed:
		t.Errorf("%s: no difference any more, remove it", what)
	case !ok && !matches:
		t.Errorf("%s: %s", what, outcome)
	}
}

// difference reports whether a case is listed, and with this outcome.
func difference(adapter, what, outcome string) (listed, matches bool) {
	for _, d := range differences {
		if d.adapter == adapter && slices.Contains(d.cases, what) {
			return true, regexp.MustCompile(`^(?:` + d.outcome + `)$`).MatchString(outcome)
		}
	}
	return false, false
}

// finish fails for every listed case that did not run.
func (r *report) finish(t *testing.T) {
	for _, d := range differences {
		for _, what := range d.cases {
			if d.adapter == r.adapter && !r.seen[what] {
				t.Errorf("%s: listed as a difference, and did not run", what)
			}
		}
	}
}

// each is every one of the names with every one of the steps.
func each(names, steps string) (cases []string) {
	for _, name := range strings.Fields(names) {
		for _, step := range strings.Fields(steps) {
			cases = append(cases, name+" "+step)
		}
	}
	return cases
}

func TestDifferences(t *testing.T) {
	seen := map[string]bool{}
	for _, d := range differences {
		for _, what := range d.cases {
			if key := d.adapter + " " + what; seen[key] {
				t.Errorf("%s is there twice", key)
			} else {
				seen[key] = true
			}
		}
	}
	if _, matches := difference("adslib", "sint write", "{}, stored 31"); !matches {
		t.Error("a listed outcome does not match")
	}
	for _, outcome := range []string{"{}, stored 31, changed +1 to ff", "{}, stored 3132", "x{}, stored 31"} {
		if listed, matches := difference("adslib", "sint write", outcome); !listed || matches {
			t.Errorf("%s passes for {}, stored 31", outcome)
		}
	}
	before := []byte{1, 2, 3, 4, 5, 6}
	for want, after := range map[string][]byte{
		"nothing changed": before,
		"stored 0909":     {1, 2, 9, 9, 5, 6},
		"stored 0304, changed -2 to 08, changed +2 to 0907": {8, 2, 3, 4, 9, 7},
	} {
		if got := changes(before, after, 2, 4); got != want {
			t.Errorf("%s, want %s", got, want)
		}
	}
}

// testTypesServer has every reference client read and write the types on package
// server, and use the other operations. Package client reads the bytes that
// arrived.
func testTypesServer(t *testing.T, net string, f Fixture, raw []byte, target ams.Addr) {
	args := serverArgs(t, net, raw)
	host := ams.NetID{192, 0, 2, 35, 1, 1}
	for i, adapter := range references {
		t.Run(adapter, func(t *testing.T) {
			t.Parallel()
			r := &report{adapter: adapter, seen: map[string]bool{}}
			can := capabilitiesOf(t, adapter)
			t.Run("part", func(t *testing.T) {
				for part := range parts {
					t.Run(fmt.Sprint(part), func(t *testing.T) {
						t.Parallel()
						n := i*parts + part
						address, local := fmt.Sprintf("%s%d", subnet, 190+n), fmt.Sprintf("192.0.2.%d.1.1", 220+n)
						flags := append([]string{"--ip", address, "-p", "127.0.0.1::48898"}, args...)
						flags = append(flags, "-udp", ":48899", "-route", fmt.Sprintf("%s=%s%d", local, subnet, 220+n), "-route", host.String()+"="+subnet+"1")
						if adapter == "beckhoff-dotnet" {
							flags = append(flags, "-dotnet")
						}
						id := container(t, flags...)
						eventually(t, "the server runs", func() bool { return docker(t, "inspect", "-f", "{{.State.Running}}", id) == "true" })
						// Docker accepts connections before the server listens, and ends them.
						eventually(t, "the server answers", func() bool {
							c := dial(t, id, host)
							defer func() { _ = c.Close() }()
							_, err := c.Device(target).State(t.Context())
							return err == nil
						})
						d, p := dial(t, id, host).Device(target), newPeer(t, net, adapter, 220+n, local, address, f)
						if part == 0 {
							testOperations(t, r, p, can, d, f)
						}
						testValues(t, r, p, can, d, f, part)
					})
				}
			})
			r.finish(t)
		})
	}
}

// changes tells what a write did to the memory: what the variable at from has
// now, and every other byte that is not as it was.
func changes(before, after []byte, from, to int) string {
	if bytes.Equal(before, after) {
		return "nothing changed"
	}
	out := fmt.Sprintf("stored %x", after[from:to])
	for i := 0; i < len(after); i++ {
		at := i
		for i < len(after) && (i < from || i >= to) && after[i] != before[i] {
			i++
		}
		if i > at {
			out += fmt.Sprintf(", changed %+d to %x", at-from, after[at:i])
		}
	}
	return out
}

// parts is how many servers share the types: a start of a client takes most of
// the time.
const parts = 3

func testValues(t *testing.T, r *report, p peer, can capabilities, d *client.Device, f Fixture, part int) {
	// The memory of all variables, to see what else a write changes.
	last := f.symbol(t, limitName(len(limits)-1))
	e, err := d.Symbol(t.Context(), last.Name)
	if err != nil {
		t.Fatal(err)
	}
	size := int(e.Offset + e.Size)
	memory := func() []byte {
		b, err := d.Read(t.Context(), e.Group, 0, size)
		if err != nil || len(b) != size {
			t.Fatal(len(b), err)
		}
		return b
	}
	for i, l := range limits {
		if i%parts != part {
			continue
		}
		s := f.symbol(t, limitName(i))
		entry, err := d.Symbol(t.Context(), s.Name)
		if err != nil {
			t.Fatal(err)
		}
		from, to := int(entry.Offset), int(entry.Offset+entry.Size)
		_, after, err := f.Convert(s.Type, l.value)
		if err != nil {
			t.Fatal(err)
		}
		read := func(when, want string) {
			if slices.Contains(can.Client, "read-value") {
				got := p.run(t, "read-value", "--symbol", s.Name)
				r.check(t, l.symbol+" "+when, got.String(), got.OK && sameJSON(t, got.Result, fmt.Sprintf(`{"value":%s}`, want), s.Type))
			}
		}
		read("first", s.JSON)
		first := memory()
		want, before := bytes.Clone(first), bytes.Clone(first[from:to])
		copy(want[from:], after)
		if slices.Contains(can.Client, "write-value") {
			a := p.run(t, "write-value", "--symbol", s.Name, "--value", l.value)
			got := memory()
			outcome := a.String() + ", " + changes(first, got, from, to)
			r.check(t, l.symbol+" write", outcome, a.OK && bytes.Equal(got, want))
			if err := d.Write(t.Context(), e.Group, 0, want); err != nil {
				t.Fatal(err)
			}
			read("last", l.value)
		}
		// As bytes every client has every type.
		if a := p.run(t, "write", "--symbol", s.Name, "--data", hex.EncodeToString(before)); !a.OK {
			t.Errorf("write %s: %s", s.Name, a)
		}
		copy(want[from:], before)
		if got := memory(); !bytes.Equal(got, want) {
			t.Errorf("after the write of %s: %x, want %x", s.Name, got, want)
		}
		if a := p.run(t, "read", "--symbol", s.Name, "--length", fmt.Sprint(len(before))); a.String() != fmt.Sprintf(`{"data":%q}`, hex.EncodeToString(before)) {
			t.Errorf("read %s: %s, want %x", s.Name, a, before)
		}
	}
}

func limitName(i int) string { return "Types." + limits[i].symbol }

// testOperations uses the operations of a client that have no values.
func testOperations(t *testing.T, r *report, p peer, can capabilities, d *client.Device, f Fixture) {
	e, err := d.Symbol(t.Context(), "Types.int")
	if err != nil {
		t.Fatal(err)
	}
	at := fmt.Sprintf("%d:%d", e.Group, e.Offset)
	const unknown, unsupported = "ads-error 1808", "ads-error 1793"
	v := f.DeviceVersion
	info := fmt.Sprintf(`{"name":"Types.int","type":"INT","size":2,"indexGroup":%d,"indexOffset":%d}`, e.Group, e.Offset)
	for _, c := range []struct {
		what, op, want string // a JSON document, or an error
		flags          []string
	}{
		{"info", "device-info", fmt.Sprintf(`{"name":%q,"version":{"major":%d,"minor":%d,"build":%d}}`, f.DeviceName, v.Major, v.Minor, v.Build), nil},
		{"control", "write-control", `{}`, []string{"--ads-state", "6", "--device-state", "3"}},
		{"state", "state", `{"adsState":6,"deviceState":3}`, nil},
		{"second device", "device-info", `{"name":"Second","version":{"major":1,"minor":2,"build":3}}`, []string{"--target-port", fmt.Sprint(f.Port + 1)}},
		{"no device on the port", "device-info", "ads-error 6", []string{"--target-port", fmt.Sprint(f.Port + 2)}},
		{"read-write", "read-write", `{"data":"0080"}`, []string{"--index-group", "61444", "--index-offset", "0", "--length", "2", "--data", hex.EncodeToString([]byte("Types.int\x00"))}},
		{"by name", "read-by-name", `{"data":"0080"}`, []string{"--symbol", "Types.int", "--length", "2"}},
		{"by unknown name", "read-by-name", unknown, []string{"--symbol", "Types.nope", "--length", "2"}},
		// Parts of parts: the server finds them, whatever the client knows of types.
		{"member of a member", "read", `{"data":"0100000000002000"}`, []string{"--symbol", "Types.outer.inner.large", "--length", "8"}},
		{"member of an element", "read", `{"data":"02"}`, []string{"--symbol", "Types.inners[1].small", "--length", "1"}},
		{"element of a member", "read", `{"data":"0300"}`, []string{"--symbol", "Types.outer.list[2]", "--length", "2"}},
		{"element of two dimensions", "read", `{"data":"0600"}`, []string{"--symbol", "Types.grid[1,2]", "--length", "2"}},
		{"symbol", "symbol-info", info, []string{"--symbol", "Types.int"}},
		{"unknown symbol", "symbol-info", unknown, []string{"--symbol", "Types.nope"}},
		{"version", "symbol-version", ``, nil},
		{"handles", "sum-handles", `{"items":[{"adsError":0},{"adsError":1808}],"released":[{"adsError":0}]}`, []string{"--symbols", "Types.int,Types.nope"}},
		{"sum write", "sum-write", `{"items":[{"adsError":0},{"adsError":1794}]}`, []string{"--items", at + ":0080,1:0:0000"}},
		{"sum read", "sum-read", `{"items":[{"adsError":0,"data":"0080"},{"adsError":1794,"data":""}]}`, []string{"--items", at + ":2,1:0:2"}},
		{"sum read ex", "sum-read-ex", `{"items":[{"adsError":0,"data":"0080"},{"adsError":1794,"data":""}]}`, []string{"--items", at + ":2,1:0:2"}},
		{"sum read ex 2", "sum-read-ex2", `{"items":[{"adsError":0,"data":"0080"},{"adsError":1794,"data":""}]}`, []string{"--items", at + ":2,1:0:2"}},
		// What this server does not have, see LIMITATIONS.md.
		{"sum notify", "sum-notify", unsupported, []string{"--items", at + ":2,1:0:2"}},
		{"unknown", "subscribe", unknown, []string{"--symbol", "Types.nope", "--mode", "cyclic", "--cycle-ms", "50", "--max-delay-ms", "0", "--count", "1"}},
	} {
		if c.op == "device-info" && !slices.Contains(can.Client, c.op) {
			t.Error("the adapter does not offer device-info: the devices of the router were not tested")
		}
		if !slices.Contains(can.Client, c.op) {
			continue
		}
		a := p.run(t, c.op, c.flags...)
		ok := a.String() == c.want || c.want == "" && a.OK
		if a.OK && strings.HasPrefix(c.want, "{") {
			ok = sameJSON(t, a.Result, c.want, "")
		}
		r.check(t, c.what, a.String(), ok)
	}
	for _, op := range []string{"symbols", "types"} {
		if slices.Contains(can.Client, op) {
			a := p.run(t, op)
			r.check(t, op, a.String(), a.OK && strings.Contains(string(a.Result), `"Types.outer"`) == (op == "symbols") && strings.Contains(string(a.Result), "ST_Outer"))
		}
	}
	// The .NET client follows the symbol version by itself, and the adapter does not
	// tell that sample, of one byte, from those that were asked for.
	version := func(data []string) int {
		if r.adapter == "beckhoff-dotnet" && len(data) > 0 && len(data[0]) == 2 {
			return 1
		}
		return 0
	}
	// Notifications on change, and every 100 ms.
	a := p.run(t, "subscribe", "--symbol", "Types.uint", "--mode", "on-change", "--cycle-ms", "20", "--max-delay-ms", "0", "--count", "3", "--writes", "0100,0000")
	data, _ := samplesOf(a)
	extra := version(data)
	r.check(t, "on-change", a.String(), slices.Equal(data[extra:], []string{"0000", "0100", "0000"}[:3-extra]))
	a = p.run(t, "subscribe", "--symbol", "Types.uint", "--mode", "cyclic", "--cycle-ms", "100", "--max-delay-ms", "0", "--count", "12")
	data, times := samplesOf(a)
	extra = version(data)
	data, times = data[extra:], times[extra:]
	if len(times) == 12-extra && !slices.ContainsFunc(data, func(s string) bool { return s != "0000" }) {
		apart := median(times)
		r.check(t, "cyclic", fmt.Sprintf("every %d ms", apart.Milliseconds()), apart > 85*time.Millisecond && apart < 150*time.Millisecond)
	} else {
		r.check(t, "cyclic", a.String(), false)
	}
	if slices.Contains(can.Client, "identify") {
		if a := p.run(t, "identify"); !a.OK || !strings.Contains(string(a.Result), fmt.Sprintf("%q", f.NetID)) {
			t.Errorf("identify: %s", a)
		}
		route := []string{"--route-name", "me", "--route-address", "192.0.2.36", "--username", "Administrator", "--password"}
		if a := p.run(t, "add-route", append(route, "1")...); a.String() != "{}" {
			t.Errorf("add-route: %s", a)
		}
		a := p.run(t, "add-route", append(route, "wrong")...)
		r.check(t, "add-route-refused", a.String(), a.String() == fmt.Sprint("ads-error ", int(adscodec.CodeInvalidAccess)))
	}
}

func samplesOf(a answer) (data []string, times []time.Time) {
	var doc struct {
		Samples []struct {
			Data      string
			Timestamp time.Time
		}
	}
	if !a.OK || json.Unmarshal(a.Result, &doc) != nil {
		return nil, nil
	}
	for _, s := range doc.Samples {
		data, times = append(data, s.Data), append(times, s.Timestamp)
	}
	return data, times
}

// sameJSON compares JSON documents with all digits of their integers. A REAL is
// any decimal that rounds to it.
func sameJSON(t *testing.T, got []byte, want, typ string) bool {
	t.Helper()
	var docs [2]any
	for i, text := range []string{string(got), want} {
		d := json.NewDecoder(strings.NewReader(text))
		d.UseNumber()
		if err := d.Decode(&docs[i]); err != nil {
			t.Fatalf("%s: %v", text, err)
		}
		if m, ok := docs[i].(map[string]any); ok {
			if n, ok := m["value"].(json.Number); ok && strings.HasSuffix(typ, "REAL") {
				v, _ := n.Float64()
				if typ == "REAL" {
					v = float64(float32(v))
				}
				m["value"] = v
			}
		}
	}
	return reflect.DeepEqual(docs[0], docs[1])
}
