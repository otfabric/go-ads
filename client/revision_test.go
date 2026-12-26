// SPDX-License-Identifier: MIT

package client

import (
	"bytes"
	"encoding/binary"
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
	stuck   map[string]adscodec.ReturnCode // the answers to the release of a handle
	entry   adscodec.Symbol                // of the variable x
	around  map[string]adscodec.Symbol     // the entries of other names; the one of x for all when nil
	entries map[string]adscodec.ReturnCode // the answers to requests for an entry
	types   []byte
	version byte

	names   []string         // the name of each handle, from 1
	open    int              // handles that were not released
	written [][]byte         // to x
	reads   []string         // the names that were read, or "version"
	asked   int              // requests
	invalid func(n int) bool // the device answers request n with 0x711; nil for never
	fail    func(n int) bool // the device answers request n with an error; nil for never
	silent  func(n int) bool // the device does not answer request n; nil for never
	result  func() []byte    // the answer to a method call; none when it is empty
	called  [][]byte         // the inputs of the calls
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
		p.asked++
		if p.silent != nil && p.silent(n) {
			continue
		}
		if p.fail != nil && p.fail(n) {
			d.send(answerTo(h), codeOnly(adscodec.CodeBusy))
			continue
		}
		if p.invalid != nil && p.invalid(n) {
			d.send(answerTo(h), codeOnly(adscodec.CodeSymbolVersionInvalid))
			continue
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
				count := uint32(0)
				for rest := p.types; len(rest) >= 4; count++ {
					rest = rest[min(len(rest), max(4, int(binary.LittleEndian.Uint32(rest)))):]
				}
				answer = counted(adscodec.UploadInfo{Types: count, TypeBytes: uint32(len(p.types))}.Append(nil)...)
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
			if r.Group == adscodec.GroupValueByHandle {
				p.called = append(p.called, r.Data)
				if answer = p.result(); len(answer) == 0 {
					continue
				}
				break
			}
			name := string(bytes.TrimSuffix(r.Data, []byte{0}))
			if r.Group == adscodec.GroupInfoByNameEx {
				symbol, ok := p.around[name]
				if p.around == nil {
					symbol, ok = p.entry, true
				}
				e, _ := symbol.Append(nil)
				if answer = counted(e...); !ok {
					answer = codeOnly(adscodec.CodeSymbolNotFound)
				}
				if c := p.entries[name]; c != 0 {
					answer = codeOnly(c)
				}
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
				if number, _ := adscodec.ParseHandle(r.Data); p.stuck[p.names[number-1]] != 0 {
					answer = codeOnly(p.stuck[p.names[number-1]])
				}
			} else {
				p.written = append(p.written, r.Data)
			}
		default:
			t.Errorf("request %d", h.Command)
		}
		d.send(answerTo(h), answer)
	}
}

func codeOnly(c adscodec.ReturnCode) []byte { return number(uint32(c)) }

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
// has to be refused, except when what changed was read for the last time already:
// the check is a series of requests and not a snapshot. It looks twice: before it
// opens the symbol and before it writes.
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
		for n := range 21 {
			run(t, nil, func(t *testing.T, cl *Client, d *device) {
				p := newProgram(t)
				start, noticed := -1, false
				last := 0
				go p.run(t, d, func(request int) {
					last = request
					if start >= 0 && request == start+n {
						c.change(p)
						times := 0
						for _, name := range p.reads {
							if name == c.reads {
								times++
							}
						}
						noticed = times < 2 || c.reads == "version" && times < 4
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

// The device refuses to release the handle of a variable: it says that the
// program is another one now. That is a failed check, and nothing is written.
func TestReleaseRefusedBeforeWrite(t *testing.T) {
	for _, name := range []string{onlineChanges, appTimestamp} {
		run(t, nil, func(t *testing.T, cl *Client, d *device) {
			p := newProgram(t)
			go p.run(t, d, nil)
			dev := cl.Device(plcAddr)
			types, err := dev.Types(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			p.stuck = map[string]adscodec.ReturnCode{name: adscodec.CodeSymbolVersionInvalid}
			err = dev.WriteTyped(t.Context(), types, "x", map[string]any{"a": 5, "b": 6})
			want(t, err, ErrNotSent, adscodec.CodeSymbolVersionInvalid)
			if len(p.written) != 0 {
				t.Errorf("%s: wrote %x", name, p.written)
			}
			// An error of the read before it comes first, and that the program
			// changed is not lost.
			p.broken = map[string]adscodec.ReturnCode{name: adscodec.CodeBusy}
			_, err = dev.Revision(t.Context())
			want(t, err, adscodec.CodeBusy, adscodec.CodeSymbolVersionInvalid)
			if code, _ := errors.AsType[adscodec.ReturnCode](err); code != adscodec.CodeBusy {
				t.Error(err)
			}
			p.stuck[name] = adscodec.CodeInvalidAccess
			_, err = dev.Revision(t.Context())
			if want(t, err, adscodec.CodeBusy); errors.Is(err, adscodec.CodeInvalidAccess) {
				t.Error(err)
			}
			if n := cl.Stats().Handles; n != 0 {
				t.Errorf("%s: %d handles", name, n)
			}
		})
	}
}

// The symbol version is asked for before and after the variables. When it
// changed in between, there is no revision.
func TestDownloadDuringRevision(t *testing.T) {
	for n := range 9 {
		run(t, nil, func(t *testing.T, cl *Client, d *device) {
			p := newProgram(t)
			go p.run(t, d, func(request int) {
				if request == n {
					p.version++
				}
			})
			r, err := cl.Device(plcAddr).Revision(t.Context())
			switch {
			case n == 0 && (err != nil || r.SymbolVersion != 8), n == 8 && (err != nil || r.SymbolVersion != 7):
				t.Errorf("request %d: %v, %v", n, r, err)
			case n > 0 && n < 8 && (!errors.Is(err, ErrProgramChanged) || errors.Is(err, ErrStaleTypes) || r != Revision{}):
				t.Errorf("request %d: %v, %v", n, r, err)
			}
			if p.open != 0 {
				t.Errorf("request %d: %d handles left", n, p.open)
			}
		})
	}
	run(t, nil, func(t *testing.T, cl *Client, d *device) {
		p := newProgram(t)
		go p.run(t, d, func(request int) {
			if request == 3 {
				p.version++
			}
		})
		_, err := cl.Device(plcAddr).Types(t.Context())
		want(t, err, ErrStaleTypes, ErrProgramChanged)
	})
}

// A program that changes while its types are read gives no table.
func TestOnlineChangeWhileReadingTypes(t *testing.T) {
	for n := range 19 {
		run(t, nil, func(t *testing.T, cl *Client, d *device) {
			p := newProgram(t)
			at := ""
			go p.run(t, d, func(request int) {
				if request == n {
					p.vars[onlineChanges] = number(4)
					at = "before the first count"
					if i := slices.Index(p.reads, onlineChanges); i >= 0 {
						at = "between"
						if slices.Contains(p.reads[i+1:], onlineChanges) {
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
