// SPDX-License-Identifier: MIT

package adscodec

import (
	"bytes"
	"errors"
	"math"
	"reflect"
	"testing"
)

func TestSumRequests(t *testing.T) {
	reads := []ReadRequest{{0x4020, 1, 2}, {0xF005, 7, 4}}
	b := AppendSumReadRequest(nil, reads)
	if want := unhex(t, "20400000 01000000 02000000 05f00000 07000000 04000000"); !bytes.Equal(b, want) {
		t.Errorf("sum read %x", b)
	}
	if got, err := ParseSumReadRequest(b, 2); err != nil || !reflect.DeepEqual(got, reads) {
		t.Error(got, err)
	}
	writes := []WriteRequest{{0x4020, 1, []byte{1, 2}}, {0x4020, 9, []byte{}}, {0xF005, 7, []byte{3}}}
	b, err := AppendSumWriteRequest(nil, writes)
	if want := unhex(t, "20400000 01000000 02000000 20400000 09000000 00000000 05f00000 07000000 01000000 0102 03"); err != nil || !bytes.Equal(b, want) {
		t.Errorf("sum write %x, %v", b, err)
	}
	gotW, err := ParseSumWriteRequest(b, 3)
	if err != nil || !reflect.DeepEqual(gotW, writes) {
		t.Error(gotW, err)
	}
	_ = append(gotW[0].Data, 9) // must not reach the next item
	if gotW[2].Data[0] != 3 {
		t.Error("an item can write into the next one")
	}
	both := []ReadWriteRequest{{0xF003, 0, 4, []byte("a\x00")}, {0xF003, 0, 4, []byte("b\x00")}}
	b, err = AppendSumReadWriteRequest(nil, both)
	if want := unhex(t, "03f00000 00000000 04000000 02000000 03f00000 00000000 04000000 02000000 6100 6200"); err != nil || !bytes.Equal(b, want) {
		t.Errorf("sum read-write %x, %v", b, err)
	}
	gotB, err := ParseSumReadWriteRequest(b, 2)
	if err != nil || !reflect.DeepEqual(gotB, both) {
		t.Error(gotB, err)
	}
	_ = append(gotB[0].Data, 9)
	if gotB[1].Data[0] != 'b' {
		t.Error("an item can write into the next one")
	}
}

func TestSumRequestsMalformed(t *testing.T) {
	item := bytes.Repeat([]byte{0xFF}, 16)
	for name, n := range map[string]uint32{"none": 0, "more than there are": 3, "absurd": math.MaxUint32} {
		_, err1 := ParseSumReadRequest(item, n)
		_, err2 := ParseSumWriteRequest(item, n)
		_, err3 := ParseSumReadWriteRequest(item, n)
		for i, err := range []error{err1, err2, err3} {
			if !errors.Is(err, ErrMalformed) {
				t.Errorf("%s, command %d: %v", name, i, err)
			}
		}
	}
	_, err1 := ParseSumReadRequest(item, 1)
	_, err2 := ParseSumWriteRequest(item, 1) // announces 4 GiB
	_, err3 := ParseSumReadWriteRequest(item, 1)
	_, err4 := ParseSumWriteRequest(make([]byte, 13), 1)
	_, err5 := ParseSumReadWriteRequest(make([]byte, 17), 1)
	for i, err := range []error{err1, err2, err3, err4, err5} {
		if !errors.Is(err, ErrMalformed) {
			t.Errorf("%d: %v", i, err)
		}
	}
}

// Answers of real devices, recorded by the PLC4X project
// (plc4go/internal/ads/SumRead_test.go at bc5a0093a9a1): the second item asks
// for an index group the device does not have, and its bytes are there all the
// same.
func TestSumReadAnswerOfDevices(t *testing.T) {
	bad := SumResult{Code: CodeInvalidIndexGroup}
	for name, c := range map[string]struct {
		sizes  []uint32
		answer string
		want   []SumResult
	}{
		"TwinCAT 2.11":                  {[]uint32{2, 2, 2, 2}, "00000000 02070000 00000000 00000000 b800 0000 b800 b800", []SumResult{{Data: []byte{0xb8, 0}}, bad, {Data: []byte{0xb8, 0}}, {Data: []byte{0xb8, 0}}}},
		"TwinCAT 3.1.4026":              {[]uint32{2, 2, 2, 2}, "00000000 02070000 00000000 00000000 0b00 0000 0b00 0b00", []SumResult{{Data: []byte{0xb, 0}}, bad, {Data: []byte{0xb, 0}}, {Data: []byte{0xb, 0}}}},
		"TwinCAT 2.11, different sizes": {[]uint32{1, 4, 2}, "00000000 02070000 00000000 00 00000000 0a00", []SumResult{{Data: []byte{0}}, bad, {Data: []byte{0xa, 0}}}},
	} {
		var items []ReadRequest
		for _, n := range c.sizes {
			items = append(items, ReadRequest{Length: n})
		}
		if got, err := ParseSumReadAnswer(unhex(t, c.answer), items); err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v, %v", name, got, err)
		}
	}
}

// The answers of the two sum reads with lengths differ only in the bytes that were
// not read.
func TestSumReadExAnswers(t *testing.T) {
	items := []ReadRequest{{Length: 4}, {Length: 2}, {Length: 3}}
	const head = "00000000 01000000 10070000 02000000 00000000 03000000"
	want := []SumResult{{Data: []byte{0xaa}}, {Code: CodeSymbolNotFound}, {Data: []byte{1, 2, 3}}}
	for name, c := range map[string]struct {
		parse   func([]byte, []ReadRequest) ([]SumResult, error)
		good    string
		bad     []string
		tooMuch string
	}{
		"0xF083": {ParseSumReadExAnswer, head + "aa000000 ffff 010203", []string{"", head, head + "aa000000 ffff 0102", head + "aa000000 ffff 01020304"}, "00000000 05000000 01020304"},
		"0xF084": {ParseSumReadEx2Answer, head + "aa ffff 010203", []string{"", head, head + "aa ffff 0102", head + "aa ffff 01020304"}, "00000000 05000000 0102030405"},
	} {
		got, err := c.parse(unhex(t, c.good), items)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v, %v", name, got, err)
		}
		if cap(got[0].Data) != 1 {
			t.Errorf("%s: room to append", name)
		}
		for _, b := range c.bad {
			if _, err := c.parse(unhex(t, b), items); !errors.Is(err, ErrMalformed) {
				t.Errorf("%s, %q: %v", name, b, err)
			}
		}
		if _, err := c.parse(unhex(t, c.tooMuch), items[:1]); !errors.Is(err, ErrMalformed) {
			t.Errorf("%s, more than asked for: %v", name, err)
		}
	}
	if n := SumReadExAnswerLen([]ReadRequest{{Length: math.MaxUint32}, {Length: math.MaxUint32}}); n != 16+2*math.MaxUint32 {
		t.Error(n)
	}
}

func TestSumAnswers(t *testing.T) {
	both := []ReadWriteRequest{{ReadLength: 4}, {ReadLength: 4}, {ReadLength: 4}}
	// Only the bytes an item announces are there; those of a failed one are skipped.
	b := unhex(t, "00000000 01000000 10070000 02000000 00000000 04000000 aa ffff 01020304")
	got, err := ParseSumReadWriteAnswer(b, both)
	if want := []SumResult{{Data: []byte{0xaa}}, {Code: CodeSymbolNotFound}, {Data: []byte{1, 2, 3, 4}}}; err != nil || !reflect.DeepEqual(got, want) {
		t.Error(got, err)
	}
	if got[0].Err() != nil || !errors.Is(got[1].Err(), CodeSymbolNotFound) {
		t.Error(got[0].Err(), got[1].Err())
	}
	if got, err := ParseSumWriteAnswer(unhex(t, "00000000 04070000"), 2); err != nil || got[0].Err() != nil || got[1].Code != 0x704 {
		t.Error(got, err)
	}
	reads := []ReadRequest{{Length: 2}, {Length: 2}}
	for name, f := range map[string]func() error{
		"read without the failed item": func() error {
			_, err := ParseSumReadAnswer(unhex(t, "00000000 02070000 0100"), reads)
			return err
		},
		"read too long":   func() error { _, err := ParseSumReadAnswer(make([]byte, 13), reads); return err },
		"write too short": func() error { _, err := ParseSumWriteAnswer(make([]byte, 7), 2); return err },
		"write too long":  func() error { _, err := ParseSumWriteAnswer(make([]byte, 12), 2); return err },
		"write, negative": func() error { _, err := ParseSumWriteAnswer(nil, -1); return err },
		"no results":      func() error { _, err := ParseSumReadWriteAnswer(b[:23], both); return err },
		"cut":             func() error { _, err := ParseSumReadWriteAnswer(b[:30], both); return err },
		"bytes left":      func() error { _, err := ParseSumReadWriteAnswer(append(bytes.Clone(b), 0), both); return err },
		"more than asked for": func() error {
			_, err := ParseSumReadWriteAnswer(unhex(t, "00000000 05000000 0102030405"), both[:1])
			return err
		},
	} {
		if err := f(); !errors.Is(err, ErrMalformed) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if n := SumReadAnswerLen([]ReadRequest{{Length: math.MaxUint32}, {Length: math.MaxUint32}}); n != 8+2*math.MaxUint32 {
		t.Error(n)
	}
}

func FuzzParseSum(f *testing.F) {
	f.Add(uint32(1), unhex(f, "20400000 01000000 02000000 0102"))
	f.Add(uint32(2), unhex(f, "03f00000 00000000 04000000 02000000 03f00000 00000000 04000000 02000000 6100 6200"))
	f.Add(uint32(2), unhex(f, "00000000 01000000 10070000 00000000 aa"))
	f.Fuzz(func(t *testing.T, n uint32, b []byte) {
		if items, err := ParseSumReadRequest(b, n); err == nil && !bytes.Equal(AppendSumReadRequest(nil, items), b) {
			t.Fatalf("read %x", b)
		}
		if items, err := ParseSumWriteRequest(b, n); err == nil {
			if again, err := AppendSumWriteRequest(nil, items); err != nil || !bytes.Equal(again, b) {
				t.Fatalf("write %x became %x, %v", b, again, err)
			}
		}
		if items, err := ParseSumReadWriteRequest(b, n); err == nil {
			if again, err := AppendSumReadWriteRequest(nil, items); err != nil || !bytes.Equal(again, b) {
				t.Fatalf("read-write %x became %x, %v", b, again, err)
			}
		}
		count := int(n % 64)
		reads, both := make([]ReadRequest, count), make([]ReadWriteRequest, count)
		for i := range count {
			reads[i].Length, both[i].ReadLength = uint32(i%5), uint32(i%5)
		}
		r1, err1 := ParseSumReadAnswer(b, reads)
		r2, err2 := ParseSumWriteAnswer(b, count)
		r3, err3 := ParseSumReadWriteAnswer(b, both)
		r4, err4 := ParseSumReadExAnswer(b, reads)
		r5, err5 := ParseSumReadEx2Answer(b, reads)
		for i, r := range [][]SumResult{r1, r2, r3, r4, r5} {
			if []error{err1, err2, err3, err4, err5}[i] == nil && len(r) != count {
				t.Fatalf("%d results, want %d", len(r), count)
			}
			for j := range r {
				if len(r[j].Data) > j%5 || r[j].Err() != nil && r[j].Data != nil {
					t.Fatalf("item %d: %+v", j, r[j])
				}
			}
		}
	})
}
