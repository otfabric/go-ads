// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/internal/measure"
)

// deviceOfNames is a device with a part that has 1000 attributes, a method and a symbol of the
// application.
func deviceOfNames(t *testing.T, opts ...Option) *conn {
	t.Helper()
	s, err := New(ams.Addr{}, opts...)
	if err != nil {
		t.Fatal(err)
	}
	many := make([]adscodec.Attribute, 1000)
	for i := range many {
		many[i] = adscodec.Attribute{Name: fmt.Sprint("a", i), Value: "1"}
	}
	if err := errors.Join(
		s.AddTypes(adscodec.DataType{Name: "ST", DataType: 65, Size: 2, Members: []adscodec.DataType{{Name: "m", Type: "INT", DataType: 2, Size: 2, Attributes: many}},
			Methods: []adscodec.Method{{Name: "Start"}}, Flags: adscodec.TypeFlagMethods}),
		s.AddSymbol(Symbol{Name: "Main.st", Type: "ST"}), s.AddSymbol(Symbol{Name: "Main.\u00c4\u00d6", Type: "INT"}),
		s.HandleSymbol("Main.given", "INT", two(), nil),
	); err != nil {
		t.Fatal(err)
	}
	return newConn(&link{h: s.host, frame: s.cfg.limits.FrameData, ctx: t.Context()}, s, ams.Addr{})
}

func two() Handler {
	return func(context.Context, Request) ([]byte, error) { return make([]byte, 2), nil }
}

// What the server allocates for a name in a request has one bound, whatever the name is:
// found, not found or too long, a symbol, a part, a type or a method, in each code page.
// So the 500 of a sum allocate 8 MiB at most, which is more than they can have in use at a
// time.
func TestBoundsOfRequestedNames(t *testing.T) {
	const perName, items = 16 << 10, 50 // each costs the same: 500 have ten times as much
	of := func(piece string, n int) string { return strings.Repeat(piece, n/len(piece)) }
	names := map[string][]byte{
		"a part with 1000 attributes":          []byte("MAIN.ST.M"),
		"not found, 4096 bytes":                []byte(of("A", 4096)),
		"not found, 4097 bytes":                []byte(of("A", 4097)),
		"not found, 32,000 bytes":              []byte(of("A", 32000)),
		"separators, 4096 bytes":               []byte("MAIN.ST" + of(".A", 4089)),
		"behind the zero byte":                 append([]byte("Main.st\x00"), of("A", 32000)...),
		"a method, 4096 bytes":                 []byte("MAIN.ST#" + of("A", 4088)),
		"a method, 32,000 bytes":               []byte("MAIN.ST#" + of("A", 32000)),
		"a method of 32,000 bytes of instance": []byte(of("A", 32000) + "#Start"),
	}
	for page, more := range map[string]map[string][]byte{
		"1252": {
			"1365 characters, 4095 bytes":   []byte(of("\x80", 1365)),
			"1366 characters, 4098 bytes":   []byte(of("\x80", 1366)),
			"4096 characters, 12,288 bytes": []byte(of("\x80", 4096)),
			"32,000 characters":             []byte(of("\x80", 32000)),
			"capitals":                      []byte(of("\xc4", 2048)),
		},
		"UTF-8": {
			"small letters of fewer bytes": []byte(of("\u212a", 4096)),
			"a capital I with a dot":       []byte(of("\u0130", 4096)),
			"its parts":                    []byte("Main.st" + of(".\u0130", 4089)),
			"32,000 bytes":                 []byte(of("\u212a", 32000)),
			"no text":                      []byte(of("\x80", 32000)),
		},
	} {
		var opts []Option
		if page == "UTF-8" {
			opts = append(opts, WithUTF8Names())
		}
		c := deviceOfNames(t, opts...)
		for _, set := range []map[string][]byte{names, more} {
			for what, raw := range set {
				for _, group := range []uint32{adscodec.GroupTypeByName, adscodec.GroupHandleByName, adscodec.GroupValueByName, adscodec.GroupInfoByName} {
					look := func() any {
						for range items { // as sumItems and sumItem do
							_, _ = c.external(adscodec.CmdReadWrite, group, 0, raw)
							if o, own := c.readWriteOwn(adscodec.ReadWriteRequest{Group: group, ReadLength: 2, Data: raw}); !own || o.add == nil && o.code == adscodec.CodeOK {
								t.Fatalf("%s: %v", what, o.code)
							}
						}
						return nil
					}
					look() // makes what is made once
					if got := measure.Sum(look); got.Allocated > items*perName {
						t.Errorf("%s, %s, %#x: %d bytes for each name, want at most %d", page, what, group, got.Allocated/items, perName)
					} else if testing.Verbose() {
						t.Logf("%s, %s, %#x: %d", page, what, group, got.Allocated/items)
					}
				}
			}
		}
	}
}

// A name that is longer than any that the table has costs nothing: it is measured in the
// bytes of the request. One of the longest is found, by its own length in characters.
func TestNamesAtAndOverTheirLength(t *testing.T) {
	const capital, small = "\u00c4", "\u00e4" // one byte in Windows-1252
	for _, utf := range []bool{false, true} {
		var opts []Option
		if utf {
			opts = append(opts, WithUTF8Names())
		}
		c := deviceOfNames(t, opts...)
		s, page := c.s, c.s.table.page
		symbol, typ, method := "S"+strings.Repeat(small, 4999), "T"+strings.Repeat(small, 5999), "M"+strings.Repeat(small, 4499)
		given := "G" + strings.Repeat(small, 4699)
		if err := errors.Join(s.AddTypes(adscodec.DataType{Name: typ, DataType: 65, Size: 2, Methods: []adscodec.Method{{Name: method}}, Flags: adscodec.TypeFlagMethods}),
			s.AddSymbol(Symbol{Name: symbol, Type: typ}), s.HandleSymbol(given, "INT", two(), nil)); err != nil {
			t.Fatal(err)
		}
		for _, x := range []struct {
			group uint32
			name  string
			found bool
		}{
			{adscodec.GroupInfoByName, symbol, true},
			{adscodec.GroupInfoByName, "s" + strings.Repeat(capital, 4999), true},
			{adscodec.GroupInfoByName, symbol + small, false},
			{adscodec.GroupInfoByName, given, true},
			{adscodec.GroupInfoByName, given + small, false},
			{adscodec.GroupInfoByName, symbol + "#" + method, false},
			{adscodec.GroupHandleByName, symbol + "#" + method, true},
			{adscodec.GroupHandleByName, symbol + small + "#" + method, false},
			{adscodec.GroupHandleByName, symbol + "#" + method + small, false},
			{adscodec.GroupHandleByName, "Main.st#start", true},
			{adscodec.GroupTypeByName, typ, true},
			{adscodec.GroupTypeByName, "\u00a0INT", true},
			{adscodec.GroupTypeByName, typ + small, false},
		} {
			raw, err := page.EncodeName(x.name)
			if err != nil {
				t.Fatal(err)
			}
			o, own := c.readWriteOwn(adscodec.ReadWriteRequest{Group: x.group, ReadLength: 4, Data: raw})
			if !own || (o.code == adscodec.CodeOK) != x.found {
				t.Errorf("%#x, %.8q of %d bytes: %v, want it found: %t", x.group, x.name, len(raw), o.code, x.found)
			}
		}
		raw, _ := page.EncodeName(typ + small)
		for _, group := range []uint32{adscodec.GroupTypeByName, adscodec.GroupHandleByName, adscodec.GroupValueByName} {
			if n := testing.AllocsPerRun(10, func() {
				_, _ = c.external(adscodec.CmdReadWrite, group, 0, raw)
				c.readWriteOwn(adscodec.ReadWriteRequest{Group: group, ReadLength: 4, Data: raw})
			}); n != 0 {
				t.Errorf("%#x: %v allocations for a name of one character too many", group, n)
			}
		}
		if v, _ := c.external(adscodec.CmdReadWrite, adscodec.GroupValueByName, 0, []byte("Main.GIVEN\x00")); v == nil {
			t.Error("the symbol of the application is not found")
		}
	}
}

// A handle of a method counts with its name against the limit of memory, until it is
// released or its client is gone. Handles of symbols have no name.
func TestMemoryOfMethodHandles(t *testing.T) {
	const each = 256 + len("Main.st")
	c := deviceOfNames(t, WithLimits(Limits{Memory: 8 * (10*each + each/2)}))
	open := func(name string) (uint32, adscodec.ReturnCode) {
		o, _ := c.readWriteOwn(adscodec.ReadWriteRequest{Group: adscodec.GroupHandleByName, ReadLength: 4, Data: []byte(name)})
		if o.code != adscodec.CodeOK {
			return 0, o.code
		}
		b, _ := o.add(nil)
		return binary.LittleEndian.Uint32(b), o.code
	}
	held := func(want int) {
		t.Helper()
		if n := c.h.memory.Load(); n != int64(want) {
			t.Errorf("%d bytes held, want %d", n, want)
		}
	}
	open("Main.st")
	held(0)
	var last uint32
	for range 10 {
		handle, code := open("Main.st#Start")
		if last = handle; code != adscodec.CodeOK {
			t.Fatal(code)
		}
	}
	held(10 * each)
	if _, code := open("Main.st#Start"); code != adscodec.CodeNoMemory || c.link.handles.Load() != 11 {
		t.Errorf("one more: %v, %d handles", code, c.link.handles.Load())
	}
	if code, _ := c.writeOwn(ams.Header{}, adscodec.WriteRequest{Group: adscodec.GroupReleaseHandle, Data: binary.LittleEndian.AppendUint32(nil, last)}); code != adscodec.CodeOK {
		t.Error(code)
	}
	held(9 * each)
	c.end()
	held(0)
	if _, code := open("Main.st#Start"); code != adscodec.CodeNoMoreHandles {
		t.Errorf("after the end: %v", code)
	}
	held(0)
}

// What the handles of methods of one connection keep, with names of parts of a symbol that
// are as short and as long as they can be, is what is counted for them, within a quarter.
// Where an address has 32 bits they keep less: up to half of it.
func TestMethodHandlesTakeWhatIsCounted(t *testing.T) {
	for _, letters := range []int{1, 4000} {
		c := deviceOfNames(t, WithLimits(Limits{Memory: 256 << 20})) // an eighth has all of them
		member := strings.Repeat("m", letters)
		if err := errors.Join(c.s.AddTypes(adscodec.DataType{Name: "OUTER", DataType: 65, Size: 2, Members: []adscodec.DataType{{Name: member, Type: "ST", DataType: 65, Size: 2}}}),
			c.s.AddSymbol(Symbol{Name: "Main.o", Type: "OUTER"})); err != nil {
			t.Fatal(err)
		}
		request := adscodec.ReadWriteRequest{Group: adscodec.GroupHandleByName, ReadLength: 4, Data: []byte("Main.o." + member + "#Start")}
		c.readWriteOwn(request) // makes the shapes
		c.end()
		c.handles = map[uint32]target{}
		before := live()
		for range c.h.cfg.limits.Handles {
			if o, _ := c.readWriteOwn(request); o.code != adscodec.CodeOK {
				t.Fatal(o.code)
			}
		}
		kept, counted := more(before), uint64(c.h.memory.Load())
		t.Logf("%d handles of a name of %d bytes: %d bytes kept, %d counted", len(c.handles), len("Main.o.")+letters, kept, counted)
		spare := kept / 4
		if strconv.IntSize == 32 {
			spare = kept
		}
		if kept > counted+counted/4 || counted > kept+spare {
			t.Errorf("names of %d bytes: %d bytes kept, %d counted", len("Main.o.")+letters, kept, counted)
		}
		c.end()
	}
}

// The handles of methods of one connection have an eighth of the memory, and those of one
// source a quarter, so that other clients have the rest. Each has one handle at least.
func TestShareOfMethodHandles(t *testing.T) {
	const each = 256 + len("Main.st")
	ask := adscodec.ReadWriteRequest{Group: adscodec.GroupHandleByName, ReadLength: 4, Data: []byte("Main.st#Start")}
	for _, tt := range []struct {
		name                   string
		memory                 int
		ofConnection, ofSource int
	}{
		{"shares", 16 * each, 2, 4},
		{"one at least", 3 * each, 1, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := deviceOfNames(t, WithLimits(Limits{Memory: tt.memory}))
			// all opens as many handles as the connection gets, and returns the code of the end.
			all := func(c *conn) (n int, code adscodec.ReturnCode) {
				for {
					o, _ := c.readWriteOwn(ask)
					if o.code != adscodec.CodeOK {
						return n, o.code
					}
					n++
				}
			}
			at := func(address string) *conn {
				l := &link{h: c.h, frame: c.frame, ctx: t.Context(), remote: netip.AddrPortFrom(netip.MustParseAddr(address), 5000)}
				return newConn(l, c.s, ams.Addr{})
			}
			var conns []*conn
			opened := 0
			for _, one := range []struct {
				address string
				first   bool // of its source
			}{
				{"192.0.2.1", true}, {"::ffff:192.0.2.1", false}, {"192.0.2.1", false},
				{"2001:db8::1", true}, {"2001:db8::2", false}, {"2001:db8::3", false},
			} {
				c := at(one.address)
				conns = append(conns, c)
				want := tt.ofConnection
				if one.first {
					opened = 0
				}
				want = min(want, tt.ofSource-opened)
				n, code := all(c)
				if opened += n; n != want || code != adscodec.CodeNoMemory || int(c.link.handles.Load()) != n {
					t.Errorf("%s: %d handles and %v, want %d", one.address, n, code, want)
				}
			}
			if n := int(c.h.memory.Load()); n != 2*tt.ofSource*each {
				t.Errorf("%d bytes held", n)
			}
			if o, _ := conns[0].readWriteOwn(adscodec.ReadWriteRequest{Group: adscodec.GroupHandleByName, ReadLength: 4, Data: []byte("Main.st")}); o.code != adscodec.CodeOK {
				t.Error("the handle of a symbol:", o.code)
			}
			// What is given back can be taken again, by another connection of the source too.
			for handle, to := range conns[0].handles {
				if to.method != nil {
					if code, _ := conns[0].writeOwn(ams.Header{}, adscodec.WriteRequest{Group: adscodec.GroupReleaseHandle, Data: adscodec.AppendHandle(nil, handle)}); code != adscodec.CodeOK {
						t.Fatal(code)
					}
					break
				}
			}
			if n, _ := all(conns[2]); n != 1 {
				t.Errorf("%d handles after one was released", n)
			}
			for _, c := range conns {
				c.end()
			}
			if c.h.memory.Load() != 0 || len(c.h.methods) != 0 || conns[0].methods != 0 || conns[2].methods != 0 {
				t.Errorf("in the end %d bytes, %v", c.h.memory.Load(), c.h.methods)
			}
			// A handle that is refused for another reason costs nothing of the share.
			c.h.cfg.limits.Handles = 0
			if n, code := all(at("192.0.2.1")); n != 0 || code != adscodec.CodeNoMoreHandles || len(c.h.methods) != 0 {
				t.Errorf("%d handles, %v, %v", n, code, c.h.methods)
			}
		})
	}
}

// The subscriptions of one connection have a quarter of the memory, and those of one source
// a half, beside the limit for their number. Each has one at least, and every way in which a
// subscription ends gives both back.
func TestShareOfSubscriptions(t *testing.T) {
	const each = subscriptionOverhead + 2
	state := adscodec.AddNotificationRequest{Group: adscodec.GroupDeviceState, Length: 2, Mode: adscodec.TransCyclic, Cycle: time.Hour}
	for _, tt := range []struct {
		name                   string
		memory                 int
		ofConnection, ofSource int
	}{
		{"shares", 16 * each, 4, 8},
		{"one at least", 3 * each, 1, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			first := deviceOfNames(t, WithLimits(Limits{Memory: tt.memory}))
			h := first.h
			at := func(address string) *conn {
				l := &link{h: h, frame: first.frame, ctx: t.Context(), remote: netip.AddrPortFrom(netip.MustParseAddr(address), 5000)}
				return newConn(l, first.s, ams.Addr{})
			}
			all := func(c *conn) (made []*subscription, code adscodec.ReturnCode) {
				for {
					sub, code := c.newSubscription(state)
					if sub == nil {
						return made, code
					}
					made = append(made, sub)
				}
			}
			var conns []*conn
			var subs [][]*subscription
			for i, address := range []string{"192.0.2.1", "::ffff:192.0.2.1", "192.0.2.1", "2001:db8::1"} {
				c := at(address)
				made, code := all(c)
				want := min(tt.ofConnection, tt.ofSource-i*tt.ofConnection)
				if want = max(want, 0); i == 3 { // another source has a share of its own
					want = tt.ofConnection
				}
				if len(made) != want || code != adscodec.CodeNoMemory || int(c.link.subs.Load()) != want {
					t.Errorf("%s: %d subscriptions and %v, %d counted, want %d", address, len(made), code, c.link.subs.Load(), want)
				}
				conns, subs = append(conns, c), append(subs, made)
			}
			if n := int(h.memory.Load()); n != (tt.ofSource+tt.ofConnection)*each {
				t.Errorf("%d bytes held", n)
			}
			// Another connection of the source can take what one gives back.
			if code := conns[0].unsubscribe(subs[0][0].handle); code != adscodec.CodeOK {
				t.Fatal(code)
			}
			if made, _ := all(conns[2]); len(made) != 1 {
				t.Errorf("%d subscriptions after one ended", len(made))
			}
			// One whose value is not there any more ends by itself.
			gone := subs[3][0]
			gone.started, gone.own = true, func() []byte { return nil }
			if _, over := conns[3].takeDue(time.Now()); len(over) != 1 || conns[3].subscribed != int64((tt.ofConnection-1)*each) {
				t.Errorf("%d ended, %d bytes left", len(over), conns[3].subscribed)
			}
			for _, c := range conns {
				c.end() // the connection, or the server
			}
			if h.memory.Load() != 0 || len(h.subscribed) != 0 || conns[0].subscribed != 0 || conns[2].subscribed != 0 {
				t.Errorf("in the end %d bytes, %v", h.memory.Load(), h.subscribed)
			}
			// One that is refused for another reason costs nothing of the share.
			h.cfg.limits.Subscriptions = 0
			if made, code := all(at("192.0.2.1")); len(made) != 0 || code != adscodec.CodeNoMoreHandles || len(h.subscribed) != 0 || h.memory.Load() != 0 {
				t.Errorf("%d subscriptions, %v, %v", len(made), code, h.subscribed)
			}
		})
	}
}

// A client that subscribes to large values as long as it can leaves room for the others,
// and the end of its connection, or of the server, gives everything back.
func TestSubscriptionsLeaveRoom(t *testing.T) {
	const size = 60_000
	c := deviceOfNames(t, WithLimits(Limits{Memory: 4 << 20}))
	c.remote = netip.MustParseAddrPort("192.0.2.1:5000")
	if err := c.s.AddSymbol(Symbol{Name: "Big", Type: "BLOB", Size: size}); err != nil {
		t.Fatal(err)
	}
	big, ok := c.s.table.find("Big")
	if !ok {
		t.Fatal("no symbol")
	}
	request := adscodec.AddNotificationRequest{Group: big.Group, Offset: big.Offset, Length: size, Mode: adscodec.TransCyclic, Cycle: time.Hour}
	n := 0
	for ; ; n++ {
		sub, code := c.newSubscription(request)
		if sub == nil {
			if code != adscodec.CodeNoMemory {
				t.Error(code)
			}
			break
		}
	}
	if want := (1 << 20) / (size + subscriptionOverhead); n != want {
		t.Errorf("%d subscriptions, want %d", n, want)
	}
	if room, ok := c.h.held(3 << 20); !ok {
		t.Error("no room is left for other clients")
	} else {
		room.free()
	}
	c.end()
	if c.h.memory.Load() != 0 || len(c.h.subscribed) != 0 {
		t.Errorf("%d bytes, %v", c.h.memory.Load(), c.h.subscribed)
	}
}
