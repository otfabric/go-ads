// SPDX-License-Identifier: MIT

package client

import (
	"bytes"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/otfabric/go-ads/adscodec"
)

// program is a PLC program that can change while a client works with it. The
// device it runs on answers one request after the other.
type program struct {
	vars    map[string][]byte              // the values, by name
	refused map[string]adscodec.ReturnCode // the answers to requests for a handle; none at all for 0
	broken  map[string]adscodec.ReturnCode // the answers to reads by handle
	entry   adscodec.Symbol                // of the variable x
	types   []byte
	version byte

	names   []string // the name of each handle, from 1
	open    int      // handles that were not released
	written [][]byte // to x
	reads   []string // the names that were read, or "version"
}

// run serves the program until the connection ends. before is called for each
// request with its number, before the answer.
func (p *program) run(t *testing.T, d *device, before func(n int)) {
	for n := 0; ; n++ {
		h, err := d.Next()
		if err != nil {
			return
		}
		b, _ := d.Body()
		if before != nil {
			before(n)
		}
		answer := number(uint32(adscodec.CodeInvalidIndexGroup))
		switch h.Command {
		case adscodec.CmdRead:
			r, _ := adscodec.ParseReadRequest(b)
			switch r.Group {
			case adscodec.GroupSymbolVersion:
				p.reads = append(p.reads, "version")
				answer = counted(p.version)
			case adscodec.GroupUploadInfo2:
				answer = counted(adscodec.UploadInfo{Types: 1, TypeBytes: uint32(len(p.types))}.Append(nil)...)
			case adscodec.GroupTypeUpload:
				answer = counted(p.types...)
			case adscodec.GroupValueByHandle:
				name := p.names[r.Offset-1]
				p.reads = append(p.reads, name)
				if answer = counted(p.vars[name]...); p.broken[name] != 0 {
					answer = number(uint32(p.broken[name]))
				}
			}
		case adscodec.CmdReadWrite:
			r, _ := adscodec.ParseReadWriteRequest(b)
			name := string(bytes.TrimSuffix(r.Data, []byte{0}))
			if r.Group == adscodec.GroupInfoByNameEx {
				e, _ := p.entry.Append(nil)
				answer = counted(e...)
				break
			}
			code, refused := p.refused[name]
			if refused && code == 0 {
				continue
			}
			if _, ok := p.vars[name]; !ok && !refused {
				code = adscodec.CodeSymbolNotFound
			}
			if answer = number(uint32(code)); code == 0 {
				p.names = append(p.names, name)
				p.open++
				answer = counted(number(uint32(len(p.names)))...)
			}
		case adscodec.CmdWrite:
			r, _ := adscodec.ParseWriteRequest(b)
			if answer = ok(); r.Group == adscodec.GroupReleaseHandle {
				p.open--
			} else {
				p.written = append(p.written, r.Data)
			}
		default:
			t.Errorf("request %d", h.Command)
		}
		d.send(answerTo(h), answer)
	}
}

func newProgram(t *testing.T) *program {
	return &program{version: 7, entry: adscodec.Symbol{Name: "x", Type: "S", Size: 4},
		vars: map[string][]byte{onlineChanges: number(3), appTimestamp: number(1700000000), "x": {1, 0, 2, 0}},
		types: typeTable(t, adscodec.DataType{Name: "S", DataType: 65, Size: 4, Members: []adscodec.DataType{
			{Name: "a", Type: "INT", DataType: 2, Size: 2}, {Name: "b", Type: "INT", DataType: 2, Offset: 2, Size: 2}}})}
}

func TestRevision(t *testing.T) {
	all := Revision{SymbolVersion: 7, OnlineChanges: 3, Timestamp: 1700000000, HasOnlineChanges: true, HasTimestamp: true}
	for name, c := range map[string]struct {
		change func(p *program)
		want   Revision
		text   string
		err    error
	}{
		"all":          {func(*program) {}, all, "symbol version 7, 3 online changes, compiled at 1700000000", nil},
		"zero":         {func(p *program) { p.vars[onlineChanges] = number(0) }, Revision{7, 0, 1700000000, true, true}, "symbol version 7, 0 online changes, compiled at 1700000000", nil},
		"no counter":   {func(p *program) { delete(p.vars, onlineChanges) }, Revision{7, 0, 1700000000, false, true}, "symbol version 7, compiled at 1700000000", nil},
		"no timestamp": {func(p *program) { delete(p.vars, appTimestamp) }, Revision{7, 3, 0, true, false}, "symbol version 7, 3 online changes", nil},
		"no handles": {func(p *program) {
			p.refused = map[string]adscodec.ReturnCode{onlineChanges: adscodec.CodeServiceNotSupported, appTimestamp: adscodec.CodeInvalidIndexGroup}
		}, Revision{SymbolVersion: 7}, "symbol version 7", nil},
		// Whatever else a device answers, it is not known whether it has them.
		"no access":       {func(p *program) { p.refused = map[string]adscodec.ReturnCode{onlineChanges: 0x704} }, Revision{}, "", adscodec.ReturnCode(0x704)},
		"no access, time": {func(p *program) { p.refused = map[string]adscodec.ReturnCode{appTimestamp: 0x704} }, Revision{}, "", adscodec.ReturnCode(0x704)},
		"no answer":       {func(p *program) { p.refused = map[string]adscodec.ReturnCode{onlineChanges: 0} }, Revision{}, "", ErrTimeout},
		"lost handle": {func(p *program) {
			p.broken = map[string]adscodec.ReturnCode{onlineChanges: adscodec.CodeSymbolVersionInvalid}
		}, Revision{}, "", adscodec.CodeSymbolVersionInvalid},
		// The handle was given, so the variable is there: this is no device without it.
		"not readable": {func(p *program) {
			p.broken = map[string]adscodec.ReturnCode{onlineChanges: adscodec.CodeSymbolNotFound}
		}, Revision{}, "", adscodec.CodeSymbolNotFound},
		"short": {func(p *program) { p.vars[onlineChanges] = []byte{3, 0} }, Revision{}, "", ErrInvalidAnswer},
	} {
		run(t, []Option{WithRequestTimeout(time.Second)}, func(t *testing.T, cl *Client, d *device) {
			p := newProgram(t)
			c.change(p)
			go p.run(t, d, nil)
			got, err := cl.Device(plcAddr).Revision(t.Context())
			if got != c.want || !errors.Is(err, c.err) || err == nil && got.String() != c.text {
				t.Errorf("%s: %v, %v", name, got, err)
			}
			if n := cl.Stats().Handles; n != 0 || p.open != 0 {
				t.Errorf("%s: %d handles in the client, %d on the device", name, n, p.open)
			}
		})
	}
	run(t, []Option{WithLimits(Limits{Handles: 1})}, func(t *testing.T, cl *Client, d *device) {
		go newProgram(t).run(t, d, nil)
		dev := cl.Device(plcAddr)
		if _, err := dev.Open(t.Context(), "x"); err != nil {
			t.Fatal(err)
		}
		_, err := dev.Revision(t.Context())
		want(t, err, ErrLimit)
	})
}

// The program changes before request n of a typed write, for each n. The write
// has to be refused each time, except when the counter was read already: only
// the release of its handle is between that and the write.
func TestOnlineChangeBeforeWrite(t *testing.T) {
	value := map[string]any{"a": 5, "b": 6}
	online := func(p *program) { p.vars[onlineChanges] = number(4) }
	for name, c := range map[string]struct {
		change func(p *program)
		reads  string // the last read that notices it
	}{
		"online change": {online, onlineChanges},
		"compiled":      {func(p *program) { p.vars[appTimestamp] = number(1700000001) }, appTimestamp},
		"download":      {func(p *program) { p.version++ }, "version"},
		// A download starts the count again, and the version is only a byte.
		"256 downloads":       {func(p *program) { p.vars[onlineChanges], p.vars[appTimestamp] = number(0), number(1700000001) }, onlineChanges},
		"the counter is gone": {func(p *program) { delete(p.vars, onlineChanges) }, onlineChanges},
	} {
		refusals := 0
		for n := range 12 {
			run(t, nil, func(t *testing.T, cl *Client, d *device) {
				p := newProgram(t)
				start, noticed := -1, false
				last := 0
				go p.run(t, d, func(request int) {
					last = request
					if start >= 0 && request == start+n {
						c.change(p)
						noticed = !slices.Contains(p.reads, c.reads)
					}
				})
				dev := cl.Device(plcAddr)
				types, err := dev.Types(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				if r := types.Revision(); !r.HasOnlineChanges || r.OnlineChanges != 3 {
					t.Errorf("%v", r)
				}
				start, p.reads = last+1, nil
				err = dev.WriteTyped(t.Context(), types, "x", value)
				if noticed {
					refusals++
					want(t, err, ErrNotSent)
					// A variable that goes after its handle was given cannot be read.
					if !errors.Is(err, ErrStaleTypes) && !errors.Is(err, ErrInvalidAnswer) || len(p.written) != 0 {
						t.Errorf("%s before request %d: %v, wrote %x", name, n, err, p.written)
					}
				} else if err != nil || len(p.written) != 1 {
					t.Errorf("%s before request %d: %v, wrote %x", name, n, err, p.written)
				}
				if p.open != 0 {
					t.Errorf("%s before request %d: %d handles left", name, n, p.open)
				}
			})
		}
		if refusals < 3 {
			t.Errorf("%s: only %d writes were refused", name, refusals)
		}
	}
}

// A program that changes while its types are read gives no table.
func TestOnlineChangeWhileReadingTypes(t *testing.T) {
	for n := range 17 {
		run(t, nil, func(t *testing.T, cl *Client, d *device) {
			p := newProgram(t)
			at := ""
			go p.run(t, d, func(request int) {
				if request == n {
					p.vars[onlineChanges] = number(4)
					at = "before the first count"
					if i := len(p.reads); i >= 3 {
						at = "between"
						if i >= 6 {
							at = "after the last count"
						}
					}
				}
			})
			types, err := cl.Device(plcAddr).Types(t.Context())
			if at == "between" {
				want(t, err, ErrStaleTypes)
			} else if err != nil {
				t.Errorf("request %d, %s: %v", n, at, err)
			} else if got := types.Revision().OnlineChanges; at == "before the first count" && got != 4 {
				t.Errorf("request %d: %d online changes", n, got)
			}
		})
	}
	if (*Types)(nil).Revision() != (Revision{}) {
		t.Error("no table has a revision")
	}
}
