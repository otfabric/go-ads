// SPDX-License-Identifier: MIT

package adscodec

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"time"
)

// ErrMalformed reports data that contradicts itself or is too short or too
// long for what it claims to be.
var ErrMalformed = errors.New("adscodec: malformed data")

var le = binary.LittleEndian

func malformed(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrMalformed, fmt.Sprintf(format, args...))
}

// size32 returns the length of b for a 32-bit field.
func size32(b []byte) (uint32, error) {
	if uint64(len(b)) > math.MaxUint32 {
		return 0, malformed("%d bytes do not fit a 32-bit length", len(b))
	}
	return uint32(len(b)), nil
}

// ReadRequest is the data of a Read request.
type ReadRequest struct {
	Group, Offset uint32
	Length        uint32 // bytes wanted
}

// Append appends the encoded request to b.
func (r ReadRequest) Append(b []byte) []byte {
	b = le.AppendUint32(b, r.Group)
	b = le.AppendUint32(b, r.Offset)
	return le.AppendUint32(b, r.Length)
}

// ParseReadRequest decodes a Read request.
func ParseReadRequest(b []byte) (ReadRequest, error) {
	if len(b) != 12 {
		return ReadRequest{}, malformed("read request of %d bytes, want 12", len(b))
	}
	return ReadRequest{le.Uint32(b), le.Uint32(b[4:]), le.Uint32(b[8:])}, nil
}

// WriteRequest is the data of a Write request.
type WriteRequest struct {
	Group, Offset uint32
	Data          []byte
}

// Append appends the encoded request to b.
func (r WriteRequest) Append(b []byte) ([]byte, error) {
	n, err := size32(r.Data)
	if err != nil {
		return nil, err
	}
	b = le.AppendUint32(b, r.Group)
	b = le.AppendUint32(b, r.Offset)
	b = le.AppendUint32(b, n)
	return append(b, r.Data...), nil
}

// ParseWriteRequest decodes a Write request. Data refers to b.
func ParseWriteRequest(b []byte) (WriteRequest, error) {
	if len(b) < 12 {
		return WriteRequest{}, malformed("write request of %d bytes, want 12 or more", len(b))
	}
	if n := le.Uint32(b[8:]); uint64(n) != uint64(len(b)-12) {
		return WriteRequest{}, malformed("write request announces %d bytes, has %d", n, len(b)-12)
	}
	return WriteRequest{le.Uint32(b), le.Uint32(b[4:]), b[12:]}, nil
}

// ReadWriteRequest is the data of a ReadWrite request.
type ReadWriteRequest struct {
	Group, Offset uint32
	ReadLength    uint32 // bytes wanted
	Data          []byte // bytes to write
}

// Append appends the encoded request to b.
func (r ReadWriteRequest) Append(b []byte) ([]byte, error) {
	n, err := size32(r.Data)
	if err != nil {
		return nil, err
	}
	b = le.AppendUint32(b, r.Group)
	b = le.AppendUint32(b, r.Offset)
	b = le.AppendUint32(b, r.ReadLength)
	b = le.AppendUint32(b, n)
	return append(b, r.Data...), nil
}

// ParseReadWriteRequest decodes a ReadWrite request. Data refers to b.
func ParseReadWriteRequest(b []byte) (ReadWriteRequest, error) {
	if len(b) < 16 {
		return ReadWriteRequest{}, malformed("read-write request of %d bytes, want 16 or more", len(b))
	}
	if n := le.Uint32(b[12:]); uint64(n) != uint64(len(b)-16) {
		return ReadWriteRequest{}, malformed("read-write request announces %d bytes, has %d", n, len(b)-16)
	}
	return ReadWriteRequest{le.Uint32(b), le.Uint32(b[4:]), le.Uint32(b[8:]), b[16:]}, nil
}

// WriteControlRequest is the data of a WriteControl request.
type WriteControlRequest struct {
	ADSState    State
	DeviceState uint16
	Data        []byte
}

// Append appends the encoded request to b.
func (r WriteControlRequest) Append(b []byte) ([]byte, error) {
	n, err := size32(r.Data)
	if err != nil {
		return nil, err
	}
	b = le.AppendUint16(b, uint16(r.ADSState))
	b = le.AppendUint16(b, r.DeviceState)
	b = le.AppendUint32(b, n)
	return append(b, r.Data...), nil
}

// ParseWriteControlRequest decodes a WriteControl request. Data refers to b.
func ParseWriteControlRequest(b []byte) (WriteControlRequest, error) {
	if len(b) < 8 {
		return WriteControlRequest{}, malformed("write control request of %d bytes, want 8 or more", len(b))
	}
	if n := le.Uint32(b[4:]); uint64(n) != uint64(len(b)-8) {
		return WriteControlRequest{}, malformed("write control request announces %d bytes, has %d", n, len(b)-8)
	}
	return WriteControlRequest{State(le.Uint16(b)), le.Uint16(b[2:]), b[8:]}, nil
}

// tick is the unit of notification times and FILETIME.
const tick = 100 * time.Nanosecond

// AddNotificationRequest is the data of an AddDeviceNotification request.
type AddNotificationRequest struct {
	Group, Offset uint32
	Length        uint32 // bytes of each sample
	Mode          TransMode
	MaxDelay      time.Duration // how long the device may collect samples
	Cycle         time.Duration // how often the device looks at the value
}

// Append appends the encoded request to b. The durations are rounded down to
// 100 ns and must fit 32 bits of that unit, about 429 s.
func (r AddNotificationRequest) Append(b []byte) ([]byte, error) {
	var ticks [2]uint32
	for i, d := range []time.Duration{r.MaxDelay, r.Cycle} {
		if d < 0 || d/tick > math.MaxUint32 {
			return nil, malformed("notification time %v is not 0 to 429 s", d)
		}
		ticks[i] = uint32(d / tick)
	}
	b = le.AppendUint32(b, r.Group)
	b = le.AppendUint32(b, r.Offset)
	b = le.AppendUint32(b, r.Length)
	b = le.AppendUint32(b, uint32(r.Mode))
	b = le.AppendUint32(b, ticks[0])
	b = le.AppendUint32(b, ticks[1])
	return append(b, make([]byte, 16)...), nil
}

// AddNotificationLen is the length of an AddDeviceNotification request.
const AddNotificationLen = 40

// ParseAddNotificationRequest decodes an AddDeviceNotification request, which
// has 40 bytes. With acceptShort, it also takes 24 bytes: the client of
// Beckhoff's .NET packages leaves out the reserved ones at the end (observed).
func ParseAddNotificationRequest(b []byte, acceptShort bool) (AddNotificationRequest, error) {
	if len(b) != AddNotificationLen && (len(b) != 24 || !acceptShort) {
		return AddNotificationRequest{}, malformed("add notification request of %d bytes, want 40", len(b))
	}
	return AddNotificationRequest{
		Group: le.Uint32(b), Offset: le.Uint32(b[4:]), Length: le.Uint32(b[8:]), Mode: TransMode(le.Uint32(b[12:])),
		MaxDelay: time.Duration(le.Uint32(b[16:])) * tick, Cycle: time.Duration(le.Uint32(b[20:])) * tick,
	}, nil
}

// ParseHandle decodes the data of a DeleteDeviceNotification request, or of a
// write that releases a symbol handle.
func ParseHandle(b []byte) (uint32, error) {
	if len(b) != 4 {
		return 0, malformed("handle of %d bytes, want 4", len(b))
	}
	return le.Uint32(b), nil
}

// AppendHandle appends an encoded handle to b.
func AppendHandle(b []byte, handle uint32) []byte { return le.AppendUint32(b, handle) }

// DeviceInfo is what a device says about itself.
type DeviceInfo struct {
	Name         string // at most 16 bytes
	Major, Minor uint8
	Build        uint16
}

// Append appends the encoded information to b, without a return code.
func (d DeviceInfo) Append(b []byte) ([]byte, error) {
	name, err := latin1(d.Name)
	if err != nil {
		return nil, err
	}
	if len(name) > 16 {
		return nil, malformed("device name of %d bytes, want 16 or less", len(name))
	}
	b = append(b, d.Major, d.Minor)
	b = le.AppendUint16(b, d.Build)
	b = append(b, name...)
	return append(b, make([]byte, 16-len(name))...), nil
}

// ParseDeviceInfo decodes the data of a ReadDeviceInfo answer after its
// return code.
func ParseDeviceInfo(b []byte) (DeviceInfo, error) {
	if len(b) != 20 {
		return DeviceInfo{}, malformed("device information of %d bytes, want 20", len(b))
	}
	name, _, _ := bytes.Cut(b[4:], []byte{0})
	return DeviceInfo{Name: fromLatin1(name), Major: b[0], Minor: b[1], Build: le.Uint16(b[2:])}, nil
}

// DeviceState is the answer to a ReadState request.
type DeviceState struct {
	ADS    State
	Device uint16
}

// Append appends the encoded states to b, without a return code.
func (s DeviceState) Append(b []byte) []byte {
	return le.AppendUint16(le.AppendUint16(b, uint16(s.ADS)), s.Device)
}

// ParseDeviceState decodes the data of a ReadState answer after its return
// code.
func ParseDeviceState(b []byte) (DeviceState, error) {
	if len(b) != 4 {
		return DeviceState{}, malformed("device state of %d bytes, want 4", len(b))
	}
	return DeviceState{State(le.Uint16(b)), le.Uint16(b[2:])}, nil
}

// SplitResult splits the data of an answer into its return code and the rest,
// which refers to b.
func SplitResult(b []byte) (ReturnCode, []byte, error) {
	if len(b) < 4 {
		return 0, nil, malformed("answer of %d bytes has no return code", len(b))
	}
	return ReturnCode(le.Uint32(b)), b[4:], nil
}

// AppendResult appends a return code to b.
func AppendResult(b []byte, code ReturnCode) []byte { return le.AppendUint32(b, uint32(code)) }

// AppendCounted appends the length of data and data to b: the answer to a Read
// or ReadWrite request after its return code.
func AppendCounted(b, data []byte) ([]byte, error) {
	n, err := size32(data)
	if err != nil {
		return nil, err
	}
	return append(le.AppendUint32(b, n), data...), nil
}

// ParseCounted decodes what [AppendCounted] encodes. The result refers to b.
func ParseCounted(b []byte) ([]byte, error) {
	if len(b) < 4 {
		return nil, malformed("answer of %d bytes has no length", len(b))
	}
	if n := le.Uint32(b); uint64(n) != uint64(len(b)-4) {
		return nil, malformed("answer announces %d bytes, has %d", n, len(b)-4)
	}
	return b[4:], nil
}
