// SPDX-License-Identifier: MIT

package adscodec

import (
	"bytes"
	"encoding/hex"
	"errors"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func unhex(t testing.TB, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(strings.ReplaceAll(s, " ", ""))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The bytes are written by hand from the published field tables.
func TestRequests(t *testing.T) {
	check := func(name, want string, got []byte, err error, parsed, orig any, perr error) {
		t.Helper()
		if err != nil || !bytes.Equal(got, unhex(t, want)) {
			t.Errorf("%s: %x, %v; want %s", name, got, err, want)
		}
		if perr != nil || !reflect.DeepEqual(parsed, orig) {
			t.Errorf("%s: parsed %+v, %v; want %+v", name, parsed, perr, orig)
		}
	}
	r := ReadRequest{0x4020, 1, 2}
	b := r.Append(nil)
	pr, perr := ParseReadRequest(b)
	check("read", "20400000 01000000 02000000", b, nil, pr, r, perr)

	w := WriteRequest{0xF005, 7, []byte{1, 2}}
	b, err := w.Append(nil)
	pw, perr := ParseWriteRequest(b)
	check("write", "05f00000 07000000 02000000 0102", b, err, pw, w, perr)

	rw := ReadWriteRequest{0xF003, 0, 4, []byte("a\x00")}
	b, err = rw.Append(nil)
	prw, perr := ParseReadWriteRequest(b)
	check("read-write", "03f00000 00000000 04000000 02000000 6100", b, err, prw, rw, perr)

	c := WriteControlRequest{StateStop, 1, []byte{9}}
	b, err = c.Append(nil)
	pc, perr := ParseWriteControlRequest(b)
	check("write control", "0600 0100 01000000 09", b, err, pc, c, perr)

	a := AddNotificationRequest{Group: 0xF005, Offset: 3, Length: 2, Mode: TransOnChange, MaxDelay: time.Millisecond, Cycle: 10 * time.Millisecond}
	b, err = a.Append(nil)
	pa, perr := ParseAddNotificationRequest(b, false)
	check("add notification", "05f00000 03000000 02000000 04000000 10270000 a0860100"+strings.Repeat("00", 16), b, err, pa, a, perr)

	d := DeviceInfo{"ads-interop", 3, 1, 4024}
	b, err = d.Append(nil)
	pd, perr := ParseDeviceInfo(b)
	check("device info", "03 01 b80f 6164732d696e7465726f70 0000000000", b, err, pd, d, perr)

	s := DeviceState{StateRun, 2}
	b = s.Append(nil)
	ps, perr := ParseDeviceState(b)
	check("state", "0500 0200", b, nil, ps, s, perr)
}

func TestNotificationTimeRange(t *testing.T) {
	for _, d := range []time.Duration{-1, 430 * time.Second} {
		if _, err := (AddNotificationRequest{Cycle: d}).Append(nil); !errors.Is(err, ErrMalformed) {
			t.Errorf("cycle %v: %v", d, err)
		}
	}
}

func TestMalformedRequests(t *testing.T) {
	parsers := map[string]func([]byte) error{
		"read":          func(b []byte) error { _, err := ParseReadRequest(b); return err },
		"write":         func(b []byte) error { _, err := ParseWriteRequest(b); return err },
		"read-write":    func(b []byte) error { _, err := ParseReadWriteRequest(b); return err },
		"write control": func(b []byte) error { _, err := ParseWriteControlRequest(b); return err },
		"add":           func(b []byte) error { _, err := ParseAddNotificationRequest(b, false); return err },
		"handle":        func(b []byte) error { _, err := ParseHandle(b); return err },
		"device info":   func(b []byte) error { _, err := ParseDeviceInfo(b); return err },
		"state":         func(b []byte) error { _, err := ParseDeviceState(b); return err },
		"counted":       func(b []byte) error { _, err := ParseCounted(b); return err },
		"result":        func(b []byte) error { _, _, err := SplitResult(b); return err },
		"symbol":        func(b []byte) error { _, _, err := ParseSymbol(b); return err },
		"upload info":   func(b []byte) error { _, err := ParseUploadInfo(b); return err },
	}
	hostile := bytes.Repeat([]byte{0xFF}, 17) // every length is far beyond the input
	for name, parse := range parsers {
		for _, b := range [][]byte{nil, {1, 2, 3}, hostile} {
			if name == "result" && len(b) == 17 {
				continue
			}
			if err := parse(b); !errors.Is(err, ErrMalformed) {
				t.Errorf("%s of %d bytes: %v", name, len(b), err)
			}
		}
	}
}

func TestResults(t *testing.T) {
	b, err := AppendCounted(AppendResult(nil, CodeOK), []byte{1, 2})
	if err != nil || !bytes.Equal(b, unhex(t, "00000000 02000000 0102")) {
		t.Fatalf("%x, %v", b, err)
	}
	code, rest, err := SplitResult(b)
	if err != nil || code != CodeOK {
		t.Fatal(code, err)
	}
	if data, err := ParseCounted(rest); err != nil || !bytes.Equal(data, []byte{1, 2}) {
		t.Fatal(data, err)
	}
	if h, err := ParseHandle(AppendHandle(nil, 77)); err != nil || h != 77 {
		t.Fatal(h, err)
	}
}

func TestReturnCode(t *testing.T) {
	if CodeOK.Err() != nil {
		t.Error("CodeOK is an error")
	}
	if err := CodeSymbolNotFound.Err(); !errors.Is(err, CodeSymbolNotFound) || errors.Is(err, CodeBusy) || err.Error() != "ads: symbol not found (0x710)" {
		t.Error(err)
	}
	if got := ReturnCode(0x9999).Error(); got != "ads: error 0x9999" {
		t.Error(got)
	}
	if StateRun.String() != "Run" || State(99).String() != "State(99)" {
		t.Error("state names")
	}
}

// One stamp, one sample of two bytes: what the .NET server sends, and the
// same with the published length.
const oneSample = "01000000 0080e2f2cd01db01 01000000 07000000 02000000 0a00"

func parseAll(b []byte, short bool) ([]Sample, NotificationLength, error) {
	n, err := ParseNotification(b, short)
	return slices.Collect(n.Samples()), n.Length, err
}

// A frame can hold very many empty samples: decoding them must not multiply
// its memory.
func TestNotificationAllocations(t *testing.T) {
	t0 := time.Unix(1, 0)
	in := make([]Sample, 10000)
	for i := range in {
		in[i].Time = t0
	}
	b, err := AppendNotification(nil, in)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	if n := testing.AllocsPerRun(10, func() {
		n, err := ParseNotification(b, false)
		if err != nil {
			t.Error(err)
		}
		for range n.Samples() {
			if count++; count%3 == 0 { // the caller may stop early
				break
			}
		}
	}); n > 3 {
		t.Errorf("%v allocations", n)
	}
	one, err := AppendNotification(nil, in[:1])
	if err != nil || len(one) != NotificationOverhead {
		t.Errorf("%d bytes, %v", len(one), err)
	}
}

func TestNotification(t *testing.T) {
	exact, short := unhex(t, "1a000000"+oneSample), unhex(t, "16000000"+oneSample)
	for _, accept := range []bool{false, true} {
		got, length, err := parseAll(exact, accept)
		if err != nil || length != LengthExact || len(got) != 1 || got[0].Handle != 7 || !bytes.Equal(got[0].Data, []byte{10, 0}) {
			t.Fatalf("%+v %v %v", got, length, err)
		}
		if again, err := AppendNotification(nil, got); err != nil || !bytes.Equal(again, exact) {
			t.Fatalf("%x, %v", again, err)
		}
	}
	_, err := ParseNotification(short, false)
	var le *NotificationLengthError
	if !errors.As(err, &le) || !le.Short() || !errors.Is(err, ErrMalformed) {
		t.Fatalf("strict: %v", err)
	}
	if got, length, err := parseAll(short, true); err != nil || length != LengthShort || len(got) != 1 {
		t.Fatalf("compatible: %+v %v %v", got, length, err)
	}
	// Only a difference of exactly 4 is accepted.
	for _, first := range []byte{0x15, 0x17, 0x19, 0x1b, 0x1e} {
		b := bytes.Clone(exact)
		b[0] = first
		if _, err := ParseNotification(b, true); !errors.Is(err, ErrMalformed) {
			t.Errorf("length %#x: %v", first, err)
		}
	}
}

func TestNotificationMalformed(t *testing.T) {
	for name, s := range map[string]string{
		"no stamp count":     "00000000",
		"stamp missing":      "04000000 01000000",
		"sample missing":     "10000000 01000000 0000000000000000 01000000",
		"sample too long":    "18000000 01000000 0000000000000000 01000000 07000000 01000000",
		"bytes at the end":   "05000000 00000000 00",
		"hostile stamps":     "04000000 ffffffff",
		"hostile samples":    "10000000 01000000 0000000000000000 ffffffff",
		"hostile sample len": "18000000 01000000 0000000000000000 01000000 07000000 ffffffff",
	} {
		if _, err := ParseNotification(unhex(t, s), true); !errors.Is(err, ErrMalformed) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestNotificationStamps(t *testing.T) {
	t0 := time.Date(2026, 12, 24, 1, 2, 3, 400, time.UTC)
	in := []Sample{{1, t0, []byte{1}}, {2, t0, []byte{}}, {1, t0.Add(time.Second), []byte{3, 4}}}
	b, err := AppendNotification(nil, in)
	if err != nil {
		t.Fatal(err)
	}
	if b[4] != 2 {
		t.Errorf("%d stamps, want 2", b[4])
	}
	if out, _, err := parseAll(b, false); err != nil || !reflect.DeepEqual(out, in) {
		t.Errorf("%+v, %v", out, err)
	}
	if got := fromFiletime(0).Year(); got != 1601 {
		t.Errorf("FILETIME 0 is in %d", got)
	}
}

func TestSymbols(t *testing.T) {
	in := []Symbol{
		{Name: "Main.a", Type: "INT", Comment: "caf\u00e9", Group: 0x4020, Offset: 2, Size: 2, DataType: 2, Flags: SymbolFlagReadOnly},
		{Name: "Main.b", Type: "BOOL", Group: 0x4020, Offset: 4, Size: 1, DataType: 33},
	}
	var b []byte
	var err error
	for _, s := range in {
		if b, err = s.Append(b); err != nil {
			t.Fatal(err)
		}
	}
	want := "2e000000 20400000 02000000 02000000 02000000 20000000 0600 0300 0400 4d61696e2e6100 494e5400 636166e900"
	if first := unhex(t, want); !bytes.Equal(b[:len(first)], first) {
		t.Errorf("%x", b[:len(first)])
	}
	if out, err := ParseSymbols(b, 2); err != nil || !reflect.DeepEqual(out, in) {
		t.Errorf("%+v, %v", out, err)
	}
	for _, n := range []uint32{1, 3, math.MaxUint32} {
		if _, err := ParseSymbols(b, n); !errors.Is(err, ErrMalformed) {
			t.Errorf("count %d: %v", n, err)
		}
	}
	// A device adds fields at the end of an entry: they are skipped.
	longer := append(bytes.Clone(b[:0x2e]), 9, 9)
	longer[0] += 2
	if s, rest, err := ParseSymbol(longer); err != nil || len(rest) != 0 || !reflect.DeepEqual(s, in[0]) {
		t.Errorf("%+v, %v", s, err)
	}
	noEnd := bytes.Clone(b[:0x2e])
	noEnd[36] = 1 // the terminator of the name
	if _, _, err := ParseSymbol(noEnd); !errors.Is(err, ErrMalformed) {
		t.Error(err)
	}
	for _, s := range []Symbol{{Name: "\u20ac"}, {Name: strings.Repeat("x", 0x10000)}} {
		if _, err := s.Append(nil); err == nil {
			t.Error("accepted a name that cannot be encoded")
		}
	}
	u := UploadInfo{1, 2, 3, 4, 5, 6}
	if got, err := ParseUploadInfo(u.Append(nil)); err != nil || got != u {
		t.Error(got, err)
	}
	if got, err := ParseUploadInfo(u.Append(nil)[:8]); err != nil || got != (UploadInfo{Symbols: 1, SymbolBytes: 2}) {
		t.Error(got, err)
	}
	for _, d := range []DeviceInfo{{Name: strings.Repeat("x", 17)}, {Name: "\u20ac"}} {
		if _, err := d.Append(nil); err == nil {
			t.Error("accepted a device name that cannot be encoded")
		}
	}
}

func TestValues(t *testing.T) {
	for _, c := range []struct {
		typ  string
		in   any
		want string
		out  any
	}{
		{"BOOL", true, "01", true}, {"BOOL", false, "00", false},
		{"SINT", -5, "fb", int64(-5)}, {"BYTE", uint8(200), "c8", uint64(200)},
		{"INT", int16(-32768), "0080", int64(-32768)}, {"UINT", 65535, "ffff", uint64(65535)},
		{"DINT", int32(-2), "feffffff", int64(-2)}, {"UDINT", uint32(4000000000), "00286bee", uint64(4000000000)},
		{"LINT", int64(math.MinInt64), "0000000000000080", int64(math.MinInt64)},
		{"ULINT", uint64(math.MaxUint64), "ffffffffffffffff", uint64(math.MaxUint64)},
		{"LWORD", uint(1), "0100000000000000", uint64(1)}, {"int", int8(1), "0100", int64(1)}, {"WORD", uint16(2), "0200", uint64(2)},
		{"REAL", float32(1.5), "0000c03f", 1.5}, {"LREAL", -0.25, "000000000000d0bf", -0.25},
		{"LREAL", -2, "00000000000000c0", -2.0}, {"REAL", 2, "00000040", 2.0},
		{"STRING(3)", "ab", "61620000", "ab"}, {"STRING(2)", "\u00e9\u00e9", "e9e900", "\u00e9\u00e9"},
		{"WSTRING(2)", "\u20ac", "ac2000000000", "\u20ac"},
	} {
		b, err := EncodeValue(c.typ, c.in)
		if err != nil || !bytes.Equal(b, unhex(t, c.want)) {
			t.Errorf("%s %v: %x, %v", c.typ, c.in, b, err)
			continue
		}
		if v, err := DecodeValue(c.typ, b); err != nil || !reflect.DeepEqual(v, c.out) {
			t.Errorf("%s %x: %v (%T), %v", c.typ, b, v, v, err)
		}
		if n, err := SizeOf(c.typ); err != nil || n != len(b) {
			t.Errorf("%s: size %d, %v", c.typ, n, err)
		}
	}
	if n, _ := SizeOf("STRING"); n != 81 {
		t.Error("STRING is not STRING(80)")
	}
	if id, err := DataTypeID("INT"); err != nil || id != 2 {
		t.Error(id, err)
	}
}

func TestValuesRefused(t *testing.T) {
	for _, c := range []struct {
		typ string
		v   any
	}{
		{"BOOL", 1}, {"SINT", 128}, {"SINT", -129}, {"BYTE", -1}, {"BYTE", 256}, {"INT", 1.5}, {"INT", "1"}, {"LINT", uint64(1 << 63)},
		{"REAL", 1e300}, {"REAL", "x"}, {"STRING(2)", "abc"}, {"STRING(5)", "\u20ac"}, {"STRING(5)", "a\x00b"}, {"WSTRING(1)", "ab"}, {"STRING(2)", 1},
	} {
		if _, err := EncodeValue(c.typ, c.v); !errors.Is(err, ErrValue) {
			t.Errorf("%s %v: %v", c.typ, c.v, err)
		}
	}
	for _, typ := range []string{"", "ST_X", "STRING(", "STRING(x)", "STRING(99999999)", "ARRAY [0..1] OF INT"} {
		if _, err := EncodeValue(typ, 1); !errors.Is(err, ErrUnsupportedType) {
			t.Errorf("%q: %v", typ, err)
		}
		if _, err := DecodeValue(typ, nil); !errors.Is(err, ErrUnsupportedType) {
			t.Errorf("%q: %v", typ, err)
		}
	}
	if _, err := DecodeValue("INT", []byte{1}); !errors.Is(err, ErrMalformed) {
		t.Error(err)
	}
}

func FuzzParseNotification(f *testing.F) {
	f.Add(unhex(f, "1a000000"+oneSample), false)
	f.Add(unhex(f, "16000000"+oneSample), true)
	f.Fuzz(func(t *testing.T, b []byte, short bool) {
		samples, length, err := parseAll(b, short)
		if err != nil {
			return
		}
		n := 0
		for _, s := range samples {
			n += len(s.Data) + 8
		}
		if n > len(b) || length == LengthShort && !short {
			t.Fatalf("%d bytes of samples from %d, length %v", n, len(b), length)
		}
	})
}

func FuzzParseSymbols(f *testing.F) {
	b, _ := Symbol{Name: "Main.a", Type: "INT"}.Append(nil)
	f.Add(b, uint32(1))
	f.Fuzz(func(t *testing.T, b []byte, n uint32) {
		if out, err := ParseSymbols(b, n); err == nil && len(out) != int(n) {
			t.Fatalf("%d symbols, want %d", len(out), n)
		}
	})
}

func FuzzParseRequests(f *testing.F) {
	f.Add([]byte{1, 0, 0, 0, 2, 0, 0, 0, 0, 0, 0, 0})
	f.Add(make([]byte, 40))
	f.Fuzz(func(t *testing.T, b []byte) {
		if r, err := ParseWriteRequest(b); err == nil {
			if again, err := r.Append(nil); err != nil || !bytes.Equal(again, b) {
				t.Fatalf("%x, %v", again, err)
			}
		}
		if r, err := ParseReadWriteRequest(b); err == nil {
			if again, err := r.Append(nil); err != nil || !bytes.Equal(again, b) {
				t.Fatalf("%x, %v", again, err)
			}
		}
		_, _ = ParseReadRequest(b)
		_, _ = ParseWriteControlRequest(b)
		_, _ = ParseAddNotificationRequest(b, false)
		_, _ = ParseDeviceInfo(b)
		_, _ = ParseUploadInfo(b)
		_, _ = ParseCounted(b)
	})
}

func FuzzDecodeValue(f *testing.F) {
	f.Add("INT", []byte{1, 2})
	f.Add("WSTRING(2)", []byte{1, 0, 0, 0, 0, 0})
	f.Fuzz(func(t *testing.T, typ string, b []byte) {
		v, err := DecodeValue(typ, b)
		if err != nil {
			return
		}
		again, err := EncodeValue(typ, v)
		if strings.Contains(strings.ToUpper(typ), "STRING") {
			return // unpaired surrogates and bytes after the terminator are not kept
		}
		if f, ok := v.(float64); ok && f != f {
			return // the payload of a NaN is not kept
		}
		if err != nil || !bytes.Equal(again, b) && !strings.EqualFold(strings.TrimSpace(typ), "BOOL") {
			t.Fatalf("%s %x became %v became %x, %v", typ, b, v, again, err)
		}
	})
}
