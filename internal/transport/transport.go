// SPDX-License-Identifier: MIT

// Package transport carries AMS frames. [Conn] is what a client and a server
// need of a transport; [TCP] is AMS/TCP. See docs/adr/0001.
package transport

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"github.com/otfabric/go-ads/ams"
)

// ErrFraming reports that the end of a frame is unknown, so that nothing
// after it can be read. The connection must be closed.
var ErrFraming = errors.New("ads: invalid AMS framing")

// Conn carries whole AMS frames. One goroutine reads and one writes; Close is
// safe from any goroutine, more than once, and ends both.
type Conn interface {
	// Next waits for a frame and returns its header, whose Length is within
	// the limit of the connection. It skips an unread body of the last frame.
	Next() (ams.Header, error)
	// Body reads the data of the frame of the last Next into a buffer of its
	// own, which the caller owns.
	Body() ([]byte, error)
	// Read reads the next part of that data into p, for a caller that does
	// not want to keep it. It returns io.EOF behind the last byte.
	Read(p []byte) (int, error)
	// Write sends one frame, header included. It does not keep it. With an
	// error, n says how many bytes may have left.
	Write(frame []byte) (n int, err error)
	Close() error
}

const (
	tcpHeaderLen = 6
	// readBuffer is below any useful frame limit; larger frames are read past it.
	readBuffer = 4096
)

// TCP is a [Conn] on a TCP connection.
type TCP struct {
	conn    net.Conn
	r       *bufio.Reader
	max     uint32
	timeout time.Duration
	left    uint32 // unread bytes of the body
}

// NewTCP returns a [Conn] on c. A frame with more than maxData bytes after its
// header is a framing error. A frame, once begun, has to arrive within
// timeout, and one to send has to leave within it; waiting for a frame to
// begin has no limit.
func NewTCP(c net.Conn, maxData uint32, timeout time.Duration) *TCP {
	return &TCP{conn: c, r: bufio.NewReaderSize(c, readBuffer), max: maxData, timeout: timeout}
}

// Next implements [Conn].
func (t *TCP) Next() (ams.Header, error) {
	if t.left > 0 {
		if _, err := io.CopyN(io.Discard, t.r, int64(t.left)); err != nil {
			return ams.Header{}, truncated(err)
		}
		t.left = 0
	}
	if err := t.conn.SetReadDeadline(time.Time{}); err != nil {
		return ams.Header{}, err
	}
	if _, err := t.r.Peek(1); err != nil {
		return ams.Header{}, err
	}
	if err := t.conn.SetReadDeadline(time.Now().Add(t.timeout)); err != nil {
		return ams.Header{}, err
	}
	var b [tcpHeaderLen + ams.HeaderLen]byte
	if _, err := io.ReadFull(t.r, b[:]); err != nil {
		return ams.Header{}, truncated(err)
	}
	if kind := binary.LittleEndian.Uint16(b[:]); kind != 0 {
		return ams.Header{}, fmt.Errorf("%w: AMS/TCP header starts with %#x, want 0", ErrFraming, kind)
	}
	h, err := ams.ParseHeader(b[tcpHeaderLen:])
	if err != nil {
		return ams.Header{}, err
	}
	if n := binary.LittleEndian.Uint32(b[2:]); uint64(n) != ams.HeaderLen+uint64(h.Length) {
		return ams.Header{}, fmt.Errorf("%w: AMS/TCP length %d, AMS length %d", ErrFraming, n, h.Length)
	}
	if h.Length > t.max {
		return ams.Header{}, fmt.Errorf("%w: %d bytes of data, the limit is %d", ErrFraming, h.Length, t.max)
	}
	t.left = h.Length
	return h, nil
}

// Body implements [Conn].
func (t *TCP) Body() ([]byte, error) {
	b := make([]byte, t.left)
	if _, err := io.ReadFull(t.r, b); err != nil {
		return nil, truncated(err)
	}
	t.left = 0
	return b, nil
}

// Read implements [Conn].
func (t *TCP) Read(p []byte) (int, error) {
	if t.left == 0 {
		return 0, io.EOF
	}
	n, err := t.r.Read(p[:min(uint64(len(p)), uint64(t.left))])
	t.left -= uint32(n)
	return n, truncated(err)
}

// truncated turns the end of the stream inside a frame into an error.
func truncated(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

// Write implements [Conn]. The six bytes of the AMS/TCP header count.
func (t *TCP) Write(frame []byte) (int, error) {
	if uint64(len(frame)) > ams.HeaderLen+uint64(t.max) {
		return 0, fmt.Errorf("%w: frame of %d bytes is over the limit", ErrFraming, len(frame))
	}
	if err := t.conn.SetWriteDeadline(time.Now().Add(t.timeout)); err != nil {
		return 0, err
	}
	var head [tcpHeaderLen]byte
	binary.LittleEndian.PutUint32(head[2:], uint32(len(frame)))
	buffers := net.Buffers{head[:], frame} // one system call on TCP, and no copy
	n, err := buffers.WriteTo(t.conn)
	return int(n), err
}

// Close implements [Conn].
func (t *TCP) Close() error { return t.conn.Close() }
