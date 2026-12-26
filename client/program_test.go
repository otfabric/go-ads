// SPDX-License-Identifier: MIT

package client

import (
	"testing"

	"github.com/otfabric/go-ads/adscodec"
)

// A change that one table finds counts for every table that was read before, and
// for none that was read after it.
func TestChangeCountsForAllTables(t *testing.T) {
	for name, find := range map[string]func(t *testing.T, p *program, d *Device, found *TypedHandle){
		"check": func(t *testing.T, _ *program, _ *Device, found *TypedHandle) {
			want(t, found.Check(t.Context()), ErrStaleTypes)
		},
		"revision": func(t *testing.T, _ *program, d *Device, _ *TypedHandle) {
			if _, err := d.Revision(t.Context()); err != nil {
				t.Error(err)
			}
		},
		"other table": func(t *testing.T, _ *program, d *Device, _ *TypedHandle) {
			if _, err := d.ElementaryTypes(t.Context()); err != nil {
				t.Error(err)
			}
		},
		"refused": func(t *testing.T, p *program, _ *Device, found *TypedHandle) {
			at := p.asked
			p.invalid = func(n int) bool { return n == at }
			_, err := found.Read(t.Context())
			want(t, err, ErrStaleTypes, adscodec.CodeSymbolVersionInvalid)
		},
		"revision refused": func(t *testing.T, p *program, d *Device, _ *TypedHandle) {
			at := p.asked
			p.invalid = func(n int) bool { return n == at }
			_, err := d.Revision(t.Context())
			want(t, err, adscodec.CodeSymbolVersionInvalid)
		},
	} {
		t.Run(name, func(t *testing.T) {
			opened(t, nil, func(t *testing.T, p *program, cl *Client, found *TypedHandle) {
				d := cl.Device(plcAddr)
				separate, err := d.Types(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				old, err := d.OpenTyped(t.Context(), separate, "x")
				if err != nil {
					t.Fatal(err)
				}
				p.vars[onlineChanges] = number(4)
				find(t, p, d, found)
				asked := p.asked
				want(t, old.Write(t.Context(), motor), ErrNotSent, ErrStaleTypes)
				if p.asked != asked {
					t.Error("asked again")
				}

				after, err := d.Types(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				p.vars[onlineChanges] = number(3) // as at first: the old ones stay stale
				want(t, after.Check(t.Context()), ErrStaleTypes)
				last, err := d.Types(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				want(t, old.Check(t.Context()), ErrStaleTypes)
				want(t, found.Check(t.Context()), ErrStaleTypes)
				if err := d.WriteTyped(t.Context(), last, "x", motor); err != nil {
					t.Error(err)
				}
				if len(p.written) != 1 {
					t.Errorf("wrote %x", p.written)
				}
			})
		})
	}
}

// Answers can overtake each other. When two of them differ, nothing tells which is
// the later one, so none is dropped and none is taken for a change: the client asks
// again.
func TestOverlappingRevisions(t *testing.T) {
	a, b, c := Revision{SymbolVersion: 1}, Revision{SymbolVersion: 2}, Revision{SymbolVersion: 3}
	var p programState
	saw := func(news uint64, r Revision, force bool, state uint64, ok bool) {
		t.Helper()
		if gotState, gotOK := p.saw(news, r, force); gotState != state || gotOK != ok {
			t.Errorf("%v: state %d, %v; want %d, %v", r, gotState, gotOK, state, ok)
		}
	}
	_, early := p.begin()
	saw(early, b, false, 0, true) // the first one ever
	saw(early, a, false, 0, false)
	saw(early, b, false, 0, true) // the same is no question
	_, news := p.begin()
	saw(news, c, false, 1, true)
	saw(news, a, false, 0, false)
	saw(news, a, true, 2, true) // asked often enough: a change
	p.changed(1)                // known already
	if p.now() != 2 {
		t.Error("an old change counted again")
	}
	_, news = p.begin()
	p.changed(2)
	saw(news, a, false, 0, false) // it can be from before the change
	_, news = p.begin()
	saw(news, a, false, 3, true)
}

// A device that changes its revision all the time does not keep the client asking.
func TestRestlessRevision(t *testing.T) {
	opened(t, nil, func(t *testing.T, p *program, cl *Client, _ *TypedHandle) {
		d := cl.Device(plcAddr)
		ask := func() int {
			before := p.asked
			if _, err := d.Revision(t.Context()); err != nil {
				t.Fatal(err)
			}
			return p.asked - before
		}
		once, state, other := ask(), d.program(), Revision{}
		p.silent = func(int) bool { // another reader gets another revision each time
			_, news := state.begin()
			other.OnlineChanges++
			state.saw(news, other, true)
			return false
		}
		if got := ask(); got != 3*once {
			t.Errorf("%d requests, want %d", got, 3*once)
		}
	})
}

// The device tells only with the structure that a member is an address.
func TestMemberThatIsAnAddress(t *testing.T) {
	opened(t, func(p *program) {
		p.types = typeTable(t,
			adscodec.DataType{Name: "S", DataType: 65, Size: 4, Members: []adscodec.DataType{{Name: "a", Type: "INT", DataType: 2, Size: 2}, {Name: "b", Type: "INT", DataType: 2, Offset: 2, Size: 2}}},
			adscodec.DataType{Name: "Outer", DataType: 65, Size: 8, Members: []adscodec.DataType{{Name: "ref", Type: "ULINT", DataType: 21, Size: 8, Flags: 1 << 2}}})
		p.vars["M.s.ref"] = make([]byte, 8)
		p.around = map[string]adscodec.Symbol{"x": p.entry, "M.s": {Name: "M.s", Type: "Outer", Size: 8}, "M.s.ref": {Name: "M.s.ref", Type: "ULINT", Size: 8, DataType: 21}}
	}, func(t *testing.T, p *program, cl *Client, h *TypedHandle) {
		d := cl.Device(plcAddr)
		want(t, d.WriteTyped(t.Context(), h.Types(), "M.s.ref", 5), ErrNotSent, adscodec.ErrUnsupportedType)
		if v, err := d.ReadTyped(t.Context(), h.Types(), "M.s.ref"); err != nil || v != uint64(0) {
			t.Error(v, err)
		}
		p.entries = map[string]adscodec.ReturnCode{"M.s": adscodec.CodeBusy}
		want(t, d.WriteTyped(t.Context(), h.Types(), "M.s.ref", 5), ErrNotSent, adscodec.CodeBusy)
		p.entries["M.s"] = adscodec.CodeSymbolVersionInvalid
		want(t, d.WriteTyped(t.Context(), h.Types(), "M.s.ref", 5), ErrNotSent, ErrStaleTypes)
		want(t, h.Check(t.Context()), ErrStaleTypes)
		if len(p.written) != 0 || p.open != 1 {
			t.Errorf("wrote %x, %d handles", p.written, p.open)
		}
	})
}
