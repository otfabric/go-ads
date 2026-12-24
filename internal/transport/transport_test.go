// SPDX-License-Identifier: MIT

package transport

import (
	"bytes"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/otfabric/go-ads/ams"
)

func frame(t testing.TB, data []byte) []byte {
	t.Helper()
	h := ams.Header{Command: 2, StateFlags: 4, Length: uint32(len(data)), InvokeID: 9}
	return append(h.Append(nil), data...)
}

func TestRoundTrip(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := net.Pipe()
		out, in := NewTCP(a, 10000, time.Second), NewTCP(b, 10000, time.Second)
		big := bytes.Repeat([]byte{7}, 9000) // more than the read buffer
		go func() {
			for _, data := range [][]byte{{1, 2}, big, nil, {3}} {
				if n, err := out.Write(frame(t, data)); err != nil || n != 38+len(data) {
					t.Errorf("wrote %d, %v", n, err)
				}
			}
			_ = out.Close()
		}()
		for i, want := range [][]byte{{1, 2}, nil, {}, {3}} {
			h, err := in.Next()
			if err != nil {
				t.Fatal(err)
			}
			if i == 1 {
				if h.Length != 9000 {
					t.Error(h.Length)
				}
				continue // not read: Next skips it
			}
			if got, err := in.Body(); err != nil || !bytes.Equal(got, want) {
				t.Errorf("frame %d: %x, %v", i, got, err)
			}
		}
		if _, err := in.Next(); !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrClosedPipe) { // net.Pipe says either
			t.Error(err)
		}
	})
}

func TestFraming(t *testing.T) {
	good := frame(t, []byte{1})
	head := func(s string) []byte { b, _ := hex.DecodeString(s); return b }
	tooLong := frame(t, nil)
	tooLong[20] = 101
	for name, c := range map[string]struct {
		in   []byte
		want error
	}{
		"reserved bytes":         {append(head("010021000000"), good...), ErrFraming},
		"lengths differ":         {append(head("000022000000"), good...), ErrFraming},
		"shorter than a header":  {append(head("00001f000000"), good...), ErrFraming},
		"over the limit":         {append(head("000085000000"), tooLong...), ErrFraming},
		"ends in the header":     {append(head("000021000000"), good[:9]...), io.ErrUnexpectedEOF},
		"ends in the first word": {[]byte{0}, io.ErrUnexpectedEOF},
	} {
		synctest.Test(t, func(t *testing.T) {
			a, b := net.Pipe()
			go func() { _, _ = a.Write(c.in); time.Sleep(time.Millisecond); _ = a.Close() }()
			if _, err := NewTCP(b, 100, time.Second).Next(); !errors.Is(err, c.want) {
				t.Errorf("%s: %v, want %v", name, err, c.want)
			}
			_ = b.Close()
			time.Sleep(time.Second)
		})
	}
	synctest.Test(t, func(t *testing.T) {
		for _, body := range []bool{true, false} {
			a, b := net.Pipe()
			go func() {
				_, _ = a.Write(append(head("000021000000"), good[:32]...))
				time.Sleep(time.Millisecond)
				_ = a.Close()
			}()
			c := NewTCP(b, 100, time.Second)
			if _, err := c.Next(); err != nil {
				t.Fatal(err)
			}
			read := c.Body
			if !body {
				read = func() ([]byte, error) { _, err := c.Next(); return nil, err }
			}
			if _, err := read(); !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Error(err)
			}
		}
	})
}

func TestTimeouts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := net.Pipe()
		c := NewTCP(b, 100, time.Second)
		go func() {
			time.Sleep(time.Hour) // waiting for a frame has no limit
			_, _ = a.Write([]byte{0, 0})
		}()
		start := time.Now()
		if _, err := c.Next(); !errors.Is(err, os.ErrDeadlineExceeded) || time.Since(start) != time.Hour+time.Second {
			t.Errorf("%v after %v", err, time.Since(start))
		}
		if n, err := c.Write(frame(t, nil)); !errors.Is(err, os.ErrDeadlineExceeded) || n != 0 {
			t.Errorf("wrote %d, %v", n, err)
		}
		if n, err := c.Write(frame(t, make([]byte, 101))); !errors.Is(err, ErrFraming) || n != 0 {
			t.Errorf("wrote %d, %v", n, err)
		}
		_ = c.Close()
		for _, err := range []error{func() error { _, err := c.Next(); return err }(), func() error { _, err := c.Write(frame(t, nil)); return err }()} {
			if !errors.Is(err, io.ErrClosedPipe) {
				t.Error(err)
			}
		}
	})
}

type script struct {
	net.Conn
	io.Reader
}

func (s script) Read(b []byte) (int, error)    { return s.Reader.Read(b) }
func (script) SetReadDeadline(time.Time) error { return nil }

// A length that is not backed by data must not be allocated: the limit is
// checked in Next, and Body reads what Next accepted.
func FuzzNext(f *testing.F) {
	f.Add(append([]byte{0, 0, 33, 0, 0, 0}, frame(f, []byte{1})...))
	f.Add([]byte(strings.Repeat("\xff", 38)))
	f.Fuzz(func(t *testing.T, b []byte) {
		c := NewTCP(script{Reader: bytes.NewReader(b)}, 1000, time.Second)
		for {
			h, err := c.Next()
			if err != nil {
				return
			}
			if h.Length > 1000 {
				t.Fatal("over the limit")
			}
			if h.InvokeID%2 == 0 {
				if body, err := c.Body(); err == nil && len(body) != int(h.Length) {
					t.Fatal("wrong length")
				}
			}
		}
	})
}
