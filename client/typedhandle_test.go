// SPDX-License-Identifier: MIT

package client

import (
	"bytes"
	"errors"
	"reflect"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/otfabric/go-ads/adscodec"
)

var motor = map[string]any{"a": int64(5), "b": int64(6)}

// opened runs test with the types of a program and a symbol opened with them.
func opened(t *testing.T, before func(p *program), test func(t *testing.T, p *program, cl *Client, h *TypedHandle)) {
	t.Helper()
	run(t, []Option{WithRequestTimeout(time.Second)}, func(t *testing.T, cl *Client, d *device) {
		p := newProgram(t)
		if before != nil {
			before(p)
		}
		go p.run(t, d, nil)
		dev := cl.Device(plcAddr)
		types, err := dev.Types(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		h, err := dev.OpenTyped(t.Context(), types, "x")
		if err != nil {
			t.Fatal(err)
		}
		test(t, p, cl, h)
	})
}

func TestTypedHandle(t *testing.T) {
	opened(t, nil, func(t *testing.T, p *program, cl *Client, h *TypedHandle) {
		if v, err := h.Read(t.Context()); err != nil || !reflect.DeepEqual(v, map[string]any{"a": int64(1), "b": int64(2)}) {
			t.Error(v, err)
		}
		for range 2 {
			if err := h.Write(t.Context(), motor); err != nil {
				t.Error(err)
			}
		}
		if len(p.written) != 2 || !bytes.Equal(p.written[0], []byte{5, 0, 6, 0}) {
			t.Errorf("wrote %x", p.written)
		}
		if h.Symbol().Type != "S" || h.Types().Revision() != h.Revision() || !h.Revision().HasOnlineChanges {
			t.Errorf("%+v, %v", h.Symbol(), h.Revision())
		}
		if b, err := h.Raw().Read(t.Context()); err != nil || len(b) != 4 {
			t.Errorf("%x, %v", b, err)
		}
		asked := p.asked
		want(t, h.Write(t.Context(), map[string]any{"a": 1}), ErrNotSent, adscodec.ErrValue)
		if err := h.Close(t.Context()); err != nil {
			t.Error(err)
		}
		want(t, h.Close(t.Context()))
		want(t, h.Write(t.Context(), motor), ErrNotSent, ErrHandleClosed)
		_, err := h.Read(t.Context())
		want(t, err, ErrNotSent, ErrHandleClosed)
		if p.asked != asked+1 || p.open != 0 || cl.Stats().Handles != 0 {
			t.Errorf("%d requests, %d and %d handles left", p.asked-asked, p.open, cl.Stats().Handles)
		}
	})
}

// The program changes before each request of OpenTyped in turn, also to one in
// which the symbol has the same name, type and size, and other members.
func TestOnlineChangeWhileOpening(t *testing.T) {
	otherLayout := typeTable(t, adscodec.DataType{Name: "S", DataType: 65, Size: 4, Members: []adscodec.DataType{
		{Name: "b", Type: "INT", DataType: 2, Size: 2}, {Name: "a", Type: "INT", DataType: 2, Offset: 2, Size: 2}}})
	for name, change := range map[string]func(p *program){
		"online change": func(p *program) { p.vars[onlineChanges], p.types = number(4), otherLayout },
		"compiled":      func(p *program) { p.vars[appTimestamp] = number(1) },
		"download":      func(p *program) { p.version++ },
		"no counter":    func(p *program) { delete(p.vars, onlineChanges) },
		"no access": func(p *program) {
			p.refused = map[string]adscodec.ReturnCode{onlineChanges: adscodec.CodeInvalidAccess}
		},
	} {
		refused := 0
		for n := range 18 { // two looks of eight requests, the handle and the entry
			run(t, nil, func(t *testing.T, cl *Client, d *device) {
				p := newProgram(t)
				var start int
				go p.run(t, d, func(int) {
					if start > 0 && p.asked == start+n {
						change(p)
					}
				})
				dev := cl.Device(plcAddr)
				types, err := dev.Types(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				start = p.asked
				h, err := dev.OpenTyped(t.Context(), types, "x")
				if err == nil {
					// The change came after the last look at what changed. The next
					// one finds it.
					err = h.Write(t.Context(), motor)
					want(t, err, ErrNotSent)
					_ = h.Close(t.Context())
				} else {
					refused++
				}
				if name == "no access" {
					want(t, err, adscodec.CodeInvalidAccess)
				} else if !errors.Is(err, ErrStaleTypes) && !errors.Is(err, ErrInvalidAnswer) { // the value of a variable that is gone
					t.Errorf("%s before request %d: %v", name, n, err)
				}
				if len(p.written) != 0 || p.open != 0 || cl.Stats().Handles != 0 {
					t.Errorf("%s before request %d: wrote %x, %d and %d handles left", name, n, p.written, p.open, cl.Stats().Handles)
				}
			})
		}
		if refused < 12 {
			t.Errorf("%s: only %d refused", name, refused)
		}
	}
}

// Whichever request of OpenTyped fails, no handle is left.
func TestOpenTypedFails(t *testing.T) {
	for n := range 18 {
		run(t, nil, func(t *testing.T, cl *Client, d *device) {
			p := newProgram(t)
			go p.run(t, d, nil)
			dev := cl.Device(plcAddr)
			types, err := dev.Types(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			at, releases := p.asked+n, 0
			p.fail = func(request int) bool { return request == at }
			h, err := dev.OpenTyped(t.Context(), types, "x")
			if want(t, err, adscodec.CodeBusy); h != nil {
				t.Error("a handle and an error")
			}
			// The device keeps a handle that it refused to release: requests 3 and 6
			// of a look.
			if look := n % 10; look == 3 || look == 6 {
				releases = 1
			}
			if p.open != releases || cl.Stats().Handles != 0 {
				t.Errorf("request %d: %d and %d handles left", n, p.open, cl.Stats().Handles)
			}
		})
	}
	for name, c := range map[string]struct {
		entry adscodec.Symbol
		err   error
	}{
		"another size":   {adscodec.Symbol{Name: "x", Type: "S", Size: 6}, adscodec.ErrUnsupportedType},
		"unknown type":   {adscodec.Symbol{Name: "x", Type: "T", Size: 4}, adscodec.ErrUnsupportedType},
		"unknown symbol": {adscodec.Symbol{}, adscodec.CodeSymbolNotFound},
	} {
		run(t, nil, func(t *testing.T, cl *Client, d *device) {
			p := newProgram(t)
			if p.entry = c.entry; c.entry.Name == "" {
				delete(p.vars, "x")
			}
			go p.run(t, d, nil)
			dev := cl.Device(plcAddr)
			types, err := dev.Types(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			_, err = dev.OpenTyped(t.Context(), types, "x")
			if want(t, err, c.err); p.open != 0 || cl.Stats().Handles != 0 {
				t.Errorf("%s: %d and %d handles left", name, p.open, cl.Stats().Handles)
			}
		})
	}
}

// Types from elsewhere are refused before anything is sent.
func TestOpenTypedForeignTypes(t *testing.T) {
	opened(t, nil, func(t *testing.T, p *program, cl *Client, h *TypedHandle) {
		other := plcAddr
		other.Port++
		types, asked := h.Types(), p.asked
		for name, c := range map[string]struct {
			d     *Device
			types *Types
		}{
			"another device": {cl.Device(other), types},
			"another client": {cl.Device(plcAddr), newTypes(types.table, &Device{&Client{}, plcAddr}, types.revision, 0)},
			"no table":       {cl.Device(plcAddr), nil},
			"the zero value": {cl.Device(plcAddr), &Types{}},
		} {
			_, err := c.d.OpenTyped(t.Context(), c.types, "x")
			want(t, err, ErrStaleTypes)
			want(t, c.d.WriteTyped(t.Context(), c.types, "x", motor), ErrStaleTypes, ErrNotSent)
			if p.asked != asked {
				t.Errorf("%s: %d requests", name, p.asked-asked)
			}
		}
	})
}

// After a change was found, nothing is sent with the handle but its release, also
// when the revision is the old one again.
func TestTypedHandleStaysStale(t *testing.T) {
	for name, find := range map[string]func(t *testing.T, p *program, h *TypedHandle){
		"write": func(t *testing.T, p *program, h *TypedHandle) {
			p.vars[onlineChanges] = number(4)
			want(t, h.Write(t.Context(), motor), ErrNotSent, ErrStaleTypes)
			p.vars[onlineChanges] = number(3)
		},
		"check": func(t *testing.T, p *program, h *TypedHandle) {
			p.version++
			want(t, h.Check(t.Context()), ErrStaleTypes)
			p.version--
		},
		"the counter is gone": func(t *testing.T, p *program, h *TypedHandle) {
			delete(p.vars, onlineChanges)
			want(t, h.Write(t.Context(), motor), ErrNotSent, ErrStaleTypes)
			p.vars[onlineChanges] = number(3)
		},
		"the handle is invalid, read": func(t *testing.T, p *program, h *TypedHandle) {
			p.broken = map[string]adscodec.ReturnCode{"x": adscodec.CodeSymbolVersionInvalid}
			_, err := h.Read(t.Context())
			want(t, err, adscodec.CodeSymbolVersionInvalid, ErrStaleTypes)
			p.broken = nil
		},
		"the handle of the counter is invalid": func(t *testing.T, p *program, h *TypedHandle) {
			p.stuck = map[string]adscodec.ReturnCode{onlineChanges: adscodec.CodeSymbolVersionInvalid}
			want(t, h.Write(t.Context(), motor), ErrNotSent, ErrStaleTypes, adscodec.CodeSymbolVersionInvalid)
			p.stuck = nil
		},
	} {
		opened(t, nil, func(t *testing.T, p *program, cl *Client, h *TypedHandle) {
			find(t, p, h)
			asked := p.asked
			_, err := h.Read(t.Context())
			for _, err := range []error{err, h.Write(t.Context(), motor), h.Check(t.Context())} {
				want(t, err, ErrStaleTypes)
			}
			if p.asked != asked || len(p.written) != 0 {
				t.Errorf("%s: %d requests after it, wrote %x", name, p.asked-asked, p.written)
			}
			if err := h.Close(t.Context()); err != nil || p.open != 0 {
				t.Errorf("%s: %v, %d handles left", name, err, p.open)
			}
		})
	}
	// The device refuses the write itself: it was sent, and nothing repeats it.
	opened(t, nil, func(t *testing.T, p *program, cl *Client, h *TypedHandle) {
		at := p.asked + 8
		p.invalid = func(request int) bool { return request == at }
		if err := h.Write(t.Context(), motor); !errors.Is(err, adscodec.CodeSymbolVersionInvalid) || !errors.Is(err, ErrStaleTypes) || errors.Is(err, ErrNotSent) {
			t.Error(err)
		}
		if p.asked != at+1 {
			t.Errorf("%d requests, want 9", p.asked-at+8)
		}
		want(t, h.Write(t.Context(), motor), ErrNotSent, ErrStaleTypes)
	})
}

// When the revision is not known, nothing is written. The next write asks again:
// nothing said that the program changed.
func TestTypedHandleRevisionUnknown(t *testing.T) {
	for name, c := range map[string]struct {
		code adscodec.ReturnCode
		err  error
	}{"no access": {adscodec.CodeInvalidAccess, adscodec.CodeInvalidAccess}, "no answer": {0, ErrTimeout}} {
		opened(t, nil, func(t *testing.T, p *program, cl *Client, h *TypedHandle) {
			p.refused = map[string]adscodec.ReturnCode{onlineChanges: c.code}
			err := h.Write(t.Context(), motor)
			if want(t, err, ErrNotSent, c.err); errors.Is(err, ErrStaleTypes) || errors.Is(err, ErrOutcomeUnknown) || len(p.written) != 0 {
				t.Errorf("%s: %v, wrote %x", name, err, p.written)
			}
			synctest.Wait() // for the device, after a timeout
			p.refused = nil
			if err := h.Write(t.Context(), motor); err != nil || len(p.written) != 1 {
				t.Errorf("%s: %v, wrote %x", name, err, p.written)
			}
		})
	}
}

// A device without the counter cannot tell, and Revision says so.
func TestTypedHandleWithoutCounter(t *testing.T) {
	opened(t, func(p *program) { delete(p.vars, onlineChanges) }, func(t *testing.T, p *program, cl *Client, h *TypedHandle) {
		if h.Revision().HasOnlineChanges {
			t.Errorf("%v", h.Revision())
		}
		if err := h.Write(t.Context(), motor); err != nil {
			t.Error(err)
		}
		if i := slices.Index(p.reads, onlineChanges); i >= 0 {
			t.Errorf("read %d is of the counter", i)
		}
	})
}

// The program changes before each request of a typed read. No value comes back
// when the last look can tell.
func TestOnlineChangeWhileReading(t *testing.T) {
	for n := range 19 { // eight requests, the handle, the entry, the value, eight
		run(t, nil, func(t *testing.T, cl *Client, d *device) {
			p := newProgram(t)
			start := 0
			go p.run(t, d, func(int) {
				if start > 0 && p.asked == start+n {
					p.vars[onlineChanges] = number(4)
				}
			})
			dev := cl.Device(plcAddr)
			types, err := dev.Types(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			start = p.asked
			v, err := dev.ReadTyped(t.Context(), types, "x")
			if n <= 16 { // the counter is read with request 16
				if want(t, err, ErrStaleTypes); v != nil {
					t.Errorf("request %d: %v", n, v)
				}
			} else if err != nil {
				t.Errorf("request %d: %v", n, err)
			}
			if p.open != 0 || cl.Stats().Handles != 0 {
				t.Errorf("request %d: %d handles left", n, p.open)
			}
		})
	}
}

// swapped is the type table after S got its members in another order.
func swapped(t *testing.T) *program {
	return &program{types: typeTable(t, adscodec.DataType{Name: "S", DataType: 65, Size: 4, Members: []adscodec.DataType{
		{Name: "b", Type: "INT", DataType: 2, Size: 2}, {Name: "a", Type: "INT", DataType: 2, Offset: 2, Size: 2}}})}
}

// What one handle finds holds for the type table, and so for all that use it,
// also when the revision is the old one again and the layout is not.
func TestStaleTypesAreShared(t *testing.T) {
	opened(t, nil, func(t *testing.T, p *program, cl *Client, first *TypedHandle) {
		dev, types := cl.Device(plcAddr), first.Types()
		second, err := dev.OpenTyped(t.Context(), types, "x")
		if err != nil {
			t.Fatal(err)
		}
		p.vars[onlineChanges], p.types = number(4), swapped(t).types
		want(t, first.Write(t.Context(), motor), ErrNotSent, ErrStaleTypes)
		p.vars[onlineChanges] = number(3)
		asked := p.asked
		_, read := second.Read(t.Context())
		_, open := dev.OpenTyped(t.Context(), types, "x")
		_, once := dev.ReadTyped(t.Context(), types, "x")
		for what, err := range map[string]error{"write": second.Write(t.Context(), motor), "read": read, "check": second.Check(t.Context()), "types": types.Check(t.Context()),
			"open": open, "read once": once, "write once": dev.WriteTyped(t.Context(), types, "x", motor)} {
			if !errors.Is(err, ErrStaleTypes) || !errors.Is(err, ErrNotSent) {
				t.Errorf("%s: %v", what, err)
			}
		}
		if p.asked != asked || len(p.written) != 0 {
			t.Errorf("%d requests, wrote %x", p.asked-asked, p.written)
		}
		// Types that are read again are of use.
		if types, err = dev.Types(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err := dev.WriteTyped(t.Context(), types, "x", motor); err != nil || len(p.written) != 1 || !bytes.Equal(p.written[0], []byte{6, 0, 5, 0}) {
			t.Errorf("wrote %x, %v", p.written, err)
		}
	})
}

// The members of a structure change places: no value comes back under the wrong
// names.
func TestReadAfterOnlineChange(t *testing.T) {
	opened(t, nil, func(t *testing.T, p *program, cl *Client, h *TypedHandle) {
		p.vars[onlineChanges], p.types = number(4), swapped(t).types
		v, err := h.Read(t.Context())
		if want(t, err, ErrStaleTypes); v != nil {
			t.Error(v)
		}
	})
}

// 0x711 at any request of opening means that the program changed.
func TestOpenTypedInvalidVersion(t *testing.T) {
	for n := range 18 {
		run(t, nil, func(t *testing.T, cl *Client, d *device) {
			p := newProgram(t)
			go p.run(t, d, nil)
			dev := cl.Device(plcAddr)
			types, err := dev.Types(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			at := p.asked + n
			p.invalid = func(request int) bool { return request == at }
			_, err = dev.OpenTyped(t.Context(), types, "x")
			if !errors.Is(err, ErrStaleTypes) || !errors.Is(err, adscodec.CodeSymbolVersionInvalid) || cl.Stats().Handles != 0 {
				t.Errorf("request %d: %v, %d handles", n, err, cl.Stats().Handles)
			}
			asked := p.asked
			if err := types.Check(t.Context()); !errors.Is(err, ErrStaleTypes) || p.asked != asked {
				t.Errorf("request %d: then %v, %d requests", n, err, p.asked-asked)
			}
		})
	}
}

// Elementary types need no type table, and are checked in the same way.
func TestElementaryTypes(t *testing.T) {
	for name, c := range map[string]struct {
		typ   string // of x after the change; none for ""
		value any
		err   error
	}{"unchanged": {"", int64(1), nil}, "DINT to REAL": {"REAL", nil, ErrStaleTypes}} {
		run(t, nil, func(t *testing.T, cl *Client, d *device) {
			p := newProgram(t)
			p.entry.Type, p.vars["x"] = "DINT", number(1)
			var at int
			go p.run(t, d, func(int) {
				// After the symbol was opened: eight requests, the handle and the
				// entry.
				if c.typ != "" && at > 0 && p.asked == at+10 {
					p.vars[onlineChanges], p.entry.Type = number(4), c.typ
				}
			})
			dev := cl.Device(plcAddr)
			types, err := dev.ElementaryTypes(t.Context())
			if err != nil || p.asked != 8 || len(types.List()) != 0 || !types.Revision().HasOnlineChanges {
				t.Fatalf("%v, %d requests, %v", err, p.asked, types.List())
			}
			h, err := dev.OpenTyped(t.Context(), types, "x")
			if err != nil {
				t.Fatal(err)
			}
			at = p.asked
			got, err := dev.ReadValue(t.Context(), "x")
			if got != c.value || !errors.Is(err, c.err) {
				t.Errorf("%s: read once: %v, %v", name, got, err)
			}
			if c.typ != "" { // back to before, for the write
				p.vars[onlineChanges], p.entry.Type = number(3), "DINT"
			}
			at = p.asked
			err = dev.WriteValue(t.Context(), "x", 1)
			if !errors.Is(err, c.err) || errors.Is(err, ErrNotSent) != (c.err != nil) {
				t.Errorf("%s: written once: %v", name, err)
			}
			at = 0
			_, err = h.Read(t.Context())
			if !errors.Is(err, c.err) || !errors.Is(h.Write(t.Context(), 1), c.err) {
				t.Errorf("%s: %v", name, err)
			}
			if c.err != nil && len(p.written) != 0 || c.err == nil && (len(p.written) != 2 || !bytes.Equal(p.written[1], number(1))) {
				t.Errorf("%s: wrote %x", name, p.written)
			}
			_ = h.Close(t.Context())
			if p.open != 0 || cl.Stats().Handles != 0 {
				t.Errorf("%s: %d handles left", name, p.open)
			}
		})
	}
	// Neither a structure nor a program whose revision is not known.
	run(t, nil, func(t *testing.T, cl *Client, d *device) {
		p := newProgram(t)
		go p.run(t, d, nil)
		dev := cl.Device(plcAddr)
		_, err := dev.ReadValue(t.Context(), "x")
		want(t, err, ErrNotSent, adscodec.ErrUnsupportedType)
		want(t, dev.WriteValue(t.Context(), "x", 1), ErrNotSent, adscodec.ErrUnsupportedType)
		p.refused = map[string]adscodec.ReturnCode{onlineChanges: adscodec.CodeInvalidAccess}
		p.entry.Type = "DINT"
		_, err = dev.ElementaryTypes(t.Context())
		want(t, err, adscodec.CodeInvalidAccess)
		_, err = dev.ReadValue(t.Context(), "x")
		want(t, err, adscodec.CodeInvalidAccess)
		if want(t, dev.WriteValue(t.Context(), "x", 1), ErrNotSent, adscodec.CodeInvalidAccess); len(p.written) != 0 || p.open != 0 {
			t.Errorf("wrote %x, %d handles left", p.written, p.open)
		}
	})
}

// The device refuses to release a handle because the program changed. That does
// not change the result of the operation before it, and the types are stale.
func TestReleaseFindsChange(t *testing.T) {
	busy := func(name string) func(p *program) {
		return func(p *program) { p.broken = map[string]adscodec.ReturnCode{name: adscodec.CodeBusy} }
	}
	for name, c := range map[string]struct {
		stuck   string // the handle that is not released
		prepare func(p *program)
		do      func(t *testing.T, dev *Device, types *Types) error
		err     error
		written int
	}{
		"read": {"x", nil, func(t *testing.T, dev *Device, types *Types) error {
			v, err := dev.ReadTyped(t.Context(), types, "x")
			if err == nil && !reflect.DeepEqual(v, map[string]any{"a": int64(1), "b": int64(2)}) {
				t.Error(v)
			}
			return err
		}, nil, 0},
		"write": {"x", nil, func(t *testing.T, dev *Device, types *Types) error {
			return dev.WriteTyped(t.Context(), types, "x", motor)
		}, nil, 1},
		"failed read": {"x", busy("x"), func(t *testing.T, dev *Device, types *Types) error {
			_, err := dev.ReadTyped(t.Context(), types, "x")
			return err
		}, adscodec.CodeBusy, 0},
		"failed conversion": {"x", nil, func(t *testing.T, dev *Device, types *Types) error {
			return dev.WriteTyped(t.Context(), types, "x", 1)
		}, adscodec.ErrValue, 0},
		"opening, another size": {"x", func(p *program) { p.entry.Size = 6 }, func(t *testing.T, dev *Device, types *Types) error {
			_, err := dev.OpenTyped(t.Context(), types, "x")
			return err
		}, adscodec.ErrUnsupportedType, 0},
		"opening, no entry": {"x", func(p *program) {
			at := p.asked + 9 // after the check and the request for the handle
			p.fail = func(n int) bool { return n == at }
		}, func(t *testing.T, dev *Device, types *Types) error {
			_, err := dev.OpenTyped(t.Context(), types, "x")
			return err
		}, adscodec.CodeBusy, 0},
		"opening, the check after it": {"x", func(p *program) {
			at := p.asked + 10
			p.fail = func(n int) bool { return n == at }
		}, func(t *testing.T, dev *Device, types *Types) error {
			_, err := dev.OpenTyped(t.Context(), types, "x")
			return err
		}, adscodec.CodeBusy, 0},
		"the counter": {onlineChanges, busy(onlineChanges), func(t *testing.T, dev *Device, types *Types) error { return types.Check(t.Context()) }, adscodec.CodeBusy, 0},
	} {
		run(t, nil, func(t *testing.T, cl *Client, d *device) {
			p := newProgram(t)
			go p.run(t, d, nil)
			dev := cl.Device(plcAddr)
			types, err := dev.Types(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if c.prepare != nil {
				c.prepare(p)
			}
			p.stuck = map[string]adscodec.ReturnCode{c.stuck: adscodec.CodeSymbolVersionInvalid}
			if err := c.do(t, dev, types); !errors.Is(err, c.err) {
				t.Errorf("%s: %v", name, err)
			}
			p.stuck, p.broken, p.fail, p.entry.Size = nil, nil, nil, 4
			asked := p.asked
			if err := dev.WriteTyped(t.Context(), types, "x", motor); !errors.Is(err, ErrStaleTypes) || !errors.Is(err, ErrNotSent) || p.asked != asked || len(p.written) != c.written {
				t.Errorf("%s: then %v, %d requests, wrote %x", name, err, p.asked-asked, p.written)
			}
			if n := cl.Stats().Handles; n != 0 {
				t.Errorf("%s: %d handles", name, n)
			}
		})
	}
}

// The device flags the symbol as an address, and its type does not show it.
func TestFlaggedSymbolIsNotWritten(t *testing.T) {
	for _, flag := range []uint32{adscodec.SymbolFlagReference, adscodec.SymbolFlagInterfacePointer, 1 << 7} {
		opened(t, func(p *program) { p.entry.Flags = flag }, func(t *testing.T, p *program, _ *Client, h *TypedHandle) {
			asked := p.asked
			want(t, h.Write(t.Context(), motor), ErrNotSent, adscodec.ErrUnsupportedType)
			if p.asked != asked || len(p.written) != 0 {
				t.Errorf("%#x: %d requests, wrote %x", flag, p.asked-asked, p.written)
			}
			if _, err := h.Read(t.Context()); err != nil {
				t.Error(err)
			}
		})
	}
}
