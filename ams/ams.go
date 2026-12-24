// SPDX-License-Identifier: MIT

// Package ams holds the addresses and the header of AMS, the routing layer
// that carries ADS commands. It does no I/O.
package ams

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// HeaderLen is the length of an encoded [Header] in bytes.
const HeaderLen = 32

// Errors of this package; test for them with errors.Is.
var (
	// ErrInvalidAddress reports text that is not an AMS NetID or address.
	ErrInvalidAddress = errors.New("ams: invalid address")
	// ErrShortHeader reports fewer than [HeaderLen] bytes.
	ErrShortHeader = errors.New("ams: short header")
)

// NetID is an AMS NetID, the six-byte address of an AMS router. It looks like
// an IPv4 address with two more bytes, but need not be derived from one.
type NetID [6]byte

// ParseNetID parses the dotted decimal form, such as "192.0.2.1.1.1".
func ParseNetID(s string) (NetID, error) {
	var id NetID
	rest := s
	for i := range id {
		part, tail, more := strings.Cut(rest, ".")
		if more != (i < len(id)-1) {
			return NetID{}, fmt.Errorf("%w: NetID %q does not have six parts", ErrInvalidAddress, s)
		}
		n, err := parseDecimal(part, 8)
		if err != nil {
			return NetID{}, fmt.Errorf("%w: NetID %q: part %d is not 0 to 255", ErrInvalidAddress, s, i+1)
		}
		id[i] = byte(n)
		rest = tail
	}
	return id, nil
}

// String returns the dotted decimal form.
func (id NetID) String() string {
	return fmt.Sprintf("%d.%d.%d.%d.%d.%d", id[0], id[1], id[2], id[3], id[4], id[5])
}

// Addr is the AMS address of one service: a router and an AMS port on it. An
// AMS port is not a TCP port.
type Addr struct {
	NetID NetID
	Port  uint16
}

// ParseAddr parses "<NetID>:<port>", such as "192.0.2.1.1.1:851".
func ParseAddr(s string) (Addr, error) {
	host, port, ok := strings.Cut(s, ":")
	if !ok {
		return Addr{}, fmt.Errorf("%w: %q has no port", ErrInvalidAddress, s)
	}
	id, err := ParseNetID(host)
	if err != nil {
		return Addr{}, err
	}
	n, err := parseDecimal(port, 16)
	if err != nil {
		return Addr{}, fmt.Errorf("%w: %q: the port is not 0 to 65535", ErrInvalidAddress, s)
	}
	return Addr{NetID: id, Port: uint16(n)}, nil
}

// String returns "<NetID>:<port>".
func (a Addr) String() string {
	return a.NetID.String() + ":" + strconv.Itoa(int(a.Port))
}

// parseDecimal accepts the canonical form only: no sign and no leading zero.
func parseDecimal(s string, bits int) (uint64, error) {
	if len(s) > 1 && s[0] == '0' {
		return 0, strconv.ErrSyntax
	}
	return strconv.ParseUint(s, 10, bits)
}

// Header is the AMS header in front of the data of every frame.
type Header struct {
	Target     Addr
	Source     Addr
	Command    uint16 // ADS command ID
	StateFlags uint16
	Length     uint32 // length of the data after the header, in bytes
	ErrorCode  uint32 // AMS error number
	InvokeID   uint32 // chosen by the requester, repeated in the response
}

// Append appends the encoded header, [HeaderLen] bytes, to b.
func (h Header) Append(b []byte) []byte {
	b = appendAddr(b, h.Target)
	b = appendAddr(b, h.Source)
	b = binary.LittleEndian.AppendUint16(b, h.Command)
	b = binary.LittleEndian.AppendUint16(b, h.StateFlags)
	b = binary.LittleEndian.AppendUint32(b, h.Length)
	b = binary.LittleEndian.AppendUint32(b, h.ErrorCode)
	return binary.LittleEndian.AppendUint32(b, h.InvokeID)
}

// ParseHeader decodes the header at the start of b. It does not check Length
// against b or any limit: the reader of the frame does, before it allocates.
func ParseHeader(b []byte) (Header, error) {
	if len(b) < HeaderLen {
		return Header{}, fmt.Errorf("%w: %d bytes, want %d", ErrShortHeader, len(b), HeaderLen)
	}
	return Header{
		Target:     parseAddr(b[0:8]),
		Source:     parseAddr(b[8:16]),
		Command:    binary.LittleEndian.Uint16(b[16:]),
		StateFlags: binary.LittleEndian.Uint16(b[18:]),
		Length:     binary.LittleEndian.Uint32(b[20:]),
		ErrorCode:  binary.LittleEndian.Uint32(b[24:]),
		InvokeID:   binary.LittleEndian.Uint32(b[28:]),
	}, nil
}

func appendAddr(b []byte, a Addr) []byte {
	b = append(b, a.NetID[:]...)
	return binary.LittleEndian.AppendUint16(b, a.Port)
}

func parseAddr(b []byte) Addr {
	return Addr{NetID: NetID(b[:6]), Port: binary.LittleEndian.Uint16(b[6:])}
}
