// SPDX-License-Identifier: MIT

package adscodec

import (
	"bytes"
	"encoding/hex"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/otfabric/go-ads/internal/measure"
)

func TestFileMode(t *testing.T) {
	m := (FileModeRead | FileModeBinary).WithRoot(FileRootBoot)
	if m != 0x40011 || m.Root() != FileRootBoot || m.WithRoot(FileRootGeneric) != 0x10011 {
		t.Errorf("%#x", m)
	}
}

func TestCheckFilePath(t *testing.T) {
	for _, p := range []string{"a", `C:\Data\a b.txt`, "%TC_INSTALLPATH%/x", strings.Repeat("a", MaxFilePath)} {
		if err := CheckFilePath(p, false); err != nil {
			t.Error(p, err)
		}
	}
	for _, p := range []string{"", "a\x00b", "a\nb", "\x7f", "caf\u00e9", strings.Repeat("a", MaxFilePath+1)} {
		if err := CheckFilePath(p, true); !errors.Is(err, ErrValue) {
			t.Errorf("%q: %v", p, err)
		}
	}
	for _, p := range []string{"*", "a?"} {
		if err := CheckFilePath(p, true); err != nil {
			t.Error(p, err)
		}
		if err := CheckFilePath(p, false); !errors.Is(err, ErrValue) {
			t.Error(p, err)
		}
	}
}

func TestFileRename(t *testing.T) {
	b := AppendFileRename(nil, "old", "new")
	if string(b) != "old\x00new\x00" {
		t.Errorf("%q", b)
	}
	if from, to, err := ParseFileRename(b); from != "old" || to != "new" || err != nil {
		t.Error(from, to, err)
	}
	for _, s := range []string{"", "a", "a\x00", "a\x00b", "a\x00b\x00c", "a\x00b\x00\x00"} {
		if _, _, err := ParseFileRename([]byte(s)); !errors.Is(err, ErrMalformed) {
			t.Errorf("%q: %v", s, err)
		}
	}
}

// The offsets are those of WIN32_FIND_DATAA, after the handle.
func TestFileEntry(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 600, time.UTC)
	e := FileEntry{Handle: 0x01020304, Attributes: FileAttributes(false, true), Created: at, Modified: at.Add(time.Hour), Size: 1<<32 | 5, Name: []byte("a.txt")}
	b, err := e.Append([]byte{9})
	if err != nil || len(b) != 1+FileEntryLen {
		t.Fatal(len(b), err)
	}
	b = b[1:]
	if got := hex.EncodeToString(b[:8]); got != "0403020101000000" {
		t.Error(got)
	}
	if got := hex.EncodeToString(b[32:40]); got != "0100000005000000" { // the high half comes first
		t.Error(got)
	}
	if string(b[48:54]) != "a.txt\x00" || !bytes.Equal(b[16:24], make([]byte, 8)) {
		t.Errorf("%q", b)
	}
	for _, n := range []int{FileEntryLen, FileEntryLen - 2} { // AdsLib has no padding
		if got, err := ParseFileEntry(b[:n]); err != nil || !reflect.DeepEqual(got, e) {
			t.Errorf("%+v %v", got, err)
		}
	}
	for _, n := range []int{0, FileEntryLen - 3} {
		if _, err := ParseFileEntry(b[:n]); !errors.Is(err, ErrMalformed) {
			t.Error(n, err)
		}
	}
	if _, err := ParseFileEntry(append(b, 0)); !errors.Is(err, ErrMalformed) {
		t.Error(err)
	}
	if _, err := ParseFileEntry(make([]byte, FileEntryLen)); !errors.Is(err, ErrMalformed) {
		t.Error("no name:", err)
	}
	for _, name := range []string{"", "a\x00b", strings.Repeat("a", 260)} {
		if _, err := (FileEntry{Name: []byte(name)}).Append(nil); !errors.Is(err, ErrValue) {
			t.Error(len(name), err)
		}
	}
	if !(FileEntry{Attributes: FileAttributes(true, false)}).IsDir() || e.IsDir() {
		t.Error("directory")
	}
	// A name that fills the field has no zero byte.
	copy(b[48:308], bytes.Repeat([]byte("x"), 260))
	if e, err := ParseFileEntry(b); err != nil || len(e.Name) != 260 {
		t.Error(len(e.Name), err)
	}
}

func TestFileTime(t *testing.T) {
	// The Unix epoch as a FILETIME, a number that Microsoft documents.
	if n := fileTime(time.Unix(0, 0)); n != 116444736000000000 || !timeOfFile(n).Equal(time.Unix(0, 0)) {
		t.Error(n)
	}
	for _, at := range []time.Time{{}, time.Date(1600, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(99999, 1, 1, 0, 0, 0, 0, time.UTC)} {
		if n := fileTime(at); n != 0 {
			t.Error(at, n)
		}
	}
	if !timeOfFile(0).IsZero() || !timeOfFile(1<<63).IsZero() {
		t.Error("no time")
	}
}

func TestSystemState(t *testing.T) {
	b, _ := hex.DecodeString("05000100" + "0700" + "03" + "01" + "b60f" + "02" + "0a" + "0001" + "0000")
	want := SystemState{DeviceState{StateRun, 1}, 7, 3, 1, 4022, 2, 10, 0x100}
	if s, err := ParseSystemState(b); err != nil || s != want {
		t.Errorf("%+v %v", s, err)
	}
	if got := want.Append(nil); !bytes.Equal(got, b) {
		t.Errorf("%x", got)
	}
	if _, err := ParseSystemState(b[:15]); !errors.Is(err, ErrMalformed) {
		t.Error(err)
	}
}

func TestRestartedSince(t *testing.T) {
	state := func(index uint16, count SystemFlags) SystemState {
		return SystemState{RestartIndex: index, Flags: count << 8}
	}
	for name, c := range map[string]struct {
		before, after SystemState
		want          bool
	}{
		"nothing":              {state(1, 1), state(1, 1), false},
		"the index":            {state(1, 0), state(2, 0), true},
		"the index wraps":      {state(65535, 0), state(0, 0), true},
		"the count":            {state(0, 1), state(0, 2), true},
		"the count wraps":      {state(0, 15), state(0, 1), true},
		"both":                 {state(1, 1), state(2, 2), true},
		"the count appears":    {state(0, 0), state(0, 3), false},
		"the count disappears": {state(0, 3), state(0, 0), false},
		"another flag":         {state(1, 1), SystemState{RestartIndex: 1, Flags: 1<<8 | SystemActive}, false},
	} {
		if got := c.after.RestartedSince(c.before); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
	if state(0, 0).CountsStarts() || !state(1, 0).CountsStarts() || !state(0, 1).CountsStarts() {
		t.Error("CountsStarts")
	}
	if got := (SystemRouterOnly | 1<<3 | SystemActive | 5<<8 | 1<<12).Names(); !reflect.DeepEqual(got, []string{"router-only", "0x8", "active", "0x1000"}) {
		t.Error(got)
	}
}

func FuzzFile(f *testing.F) {
	e, _ := FileEntry{Handle: 1, Size: 5, Name: []byte("a"), Modified: time.Unix(1, 0)}.Append(nil)
	f.Add(e)
	f.Add([]byte("a\x00b\x00"))
	f.Add(SystemState{Build: 4022}.Append(nil))
	f.Fuzz(func(t *testing.T, b []byte) {
		if e, err := ParseFileEntry(b); err == nil && len(e.Name) < 260 {
			enc, err := e.Append(nil)
			if err != nil {
				t.Fatal(err)
			}
			if again, err := ParseFileEntry(enc); err != nil || !reflect.DeepEqual(again, e) {
				t.Fatalf("%+v, want %+v, %v", again, e, err)
			}
		}
		if from, to, err := ParseFileRename(b); err == nil && !bytes.Equal(AppendFileRename(nil, from, to), b) {
			t.Fatal("rename")
		}
		if s, err := ParseSystemState(b); err == nil && !bytes.Equal(s.Append(nil)[:14], b[:14]) {
			t.Fatal("state")
		}
	})
}

// The decoder of a rename looks for two zero bytes and keeps nothing for each other one.
func TestFileRenameKeepsNothingForZeros(t *testing.T) {
	zeros := make([]byte, 1<<20)
	if n, most := measure.Usual(func() {
		if _, _, err := ParseFileRename(zeros); !errors.Is(err, ErrMalformed) {
			t.Error(err)
		}
	}); n > 4096 {
		t.Errorf("%d bytes allocated for a megabyte of zeros, %d at most", n, most)
	}
}
