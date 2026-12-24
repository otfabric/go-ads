// SPDX-License-Identifier: MIT

package ams

import (
	"bytes"
	"errors"
	"testing"
)

func TestParseAddr(t *testing.T) {
	want := Addr{NetID: NetID{192, 0, 2, 1, 1, 255}, Port: 851}
	got, err := ParseAddr("192.0.2.1.1.255:851")
	if err != nil || got != want {
		t.Fatalf("ParseAddr = %v, %v; want %v", got, err, want)
	}
	if s := got.String(); s != "192.0.2.1.1.255:851" {
		t.Errorf("String = %q", s)
	}
	for _, s := range []string{
		"", "1.2.3.4.5.6", "1.2.3.4.5:851", "1.2.3.4.5.6.7:851", "1.2.3.4.5.256:851",
		"1.2.3.4.5.:851", "1.2.3.4.5.-6:851", "1.2.3.4.5.06:851", "1.2.3.4.5.6:",
		"1.2.3.4.5.6:65536", "1.2.3.4.5.6:0851", "1.2.3.4.5.6:85:1", " 1.2.3.4.5.6:851",
	} {
		if a, err := ParseAddr(s); !errors.Is(err, ErrInvalidAddress) || a != (Addr{}) {
			t.Errorf("ParseAddr(%q) = %v, %v; want ErrInvalidAddress", s, a, err)
		}
	}
}

// The bytes are laid out by hand from the field table of the AMS header, with
// a different value in every byte, so that a swapped field or byte order shows.
func TestHeaderLayout(t *testing.T) {
	wire := make([]byte, HeaderLen)
	for i := range wire {
		wire[i] = byte(i + 1)
	}
	want := Header{
		Target:     Addr{NetID{1, 2, 3, 4, 5, 6}, 0x0807},
		Source:     Addr{NetID{9, 10, 11, 12, 13, 14}, 0x100F},
		Command:    0x1211,
		StateFlags: 0x1413,
		Length:     0x18171615,
		ErrorCode:  0x1C1B1A19,
		InvokeID:   0x201F1E1D,
	}
	got, err := ParseHeader(append(wire, 0xAA)) // data after the header is ignored
	if err != nil || got != want {
		t.Fatalf("ParseHeader = %+v, %v; want %+v", got, err, want)
	}
	if b := want.Append([]byte{0xFF}); !bytes.Equal(b, append([]byte{0xFF}, wire...)) {
		t.Errorf("Append = % x", b)
	}
}

func TestParseHeaderShort(t *testing.T) {
	for n := range HeaderLen {
		if _, err := ParseHeader(make([]byte, n)); !errors.Is(err, ErrShortHeader) {
			t.Errorf("%d bytes: %v; want ErrShortHeader", n, err)
		}
	}
}

func FuzzParseHeader(f *testing.F) {
	f.Add(make([]byte, HeaderLen))
	f.Add(make([]byte, HeaderLen-1))
	f.Fuzz(func(t *testing.T, b []byte) {
		h, err := ParseHeader(b)
		if (err != nil) != (len(b) < HeaderLen) {
			t.Fatalf("%d bytes: %v", len(b), err)
		}
		if err == nil && !bytes.Equal(h.Append(nil), b[:HeaderLen]) {
			t.Fatalf("%+v does not encode to its input", h)
		}
	})
}

func FuzzParseAddr(f *testing.F) {
	f.Add("192.0.2.1.1.1:851")
	f.Add("1.2.3.4.5.6")
	f.Fuzz(func(t *testing.T, s string) {
		if a, err := ParseAddr(s); err == nil && a.String() != s {
			t.Fatalf("ParseAddr(%q).String() = %q", s, a)
		}
	})
}
