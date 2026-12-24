// SPDX-License-Identifier: MIT

package client

import (
	"context"
	"fmt"
	"math"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
)

// Device is one AMS address behind the router of a [Client].
type Device struct {
	c    *Client
	addr ams.Addr
}

// Device returns the device at addr. It sends nothing.
func (c *Client) Device(addr ams.Addr) *Device { return &Device{c, addr} }

// Addr returns the AMS address of the device.
func (d *Device) Addr() ams.Addr { return d.addr }

func (d *Device) do(ctx context.Context, op string, cmd uint16, data []byte, maxAnswer uint32) ([]byte, error) {
	b, err := d.c.request(ctx, d.addr, cmd, data, maxAnswer, nil)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", op, d.addr, err)
	}
	return b, nil
}

// invalid is the error for an answer that arrived and cannot be decoded.
func (d *Device) invalid(op string, err error) error {
	d.c.count(&d.c.stats.malformed, "malformed", err)
	return fmt.Errorf("%s %s: %w: %w: %w", op, d.addr, ErrOutcomeUnknown, ErrInvalidAnswer, err)
}

// Info reads the name and version of the device.
func (d *Device) Info(ctx context.Context) (adscodec.DeviceInfo, error) {
	b, err := d.do(ctx, "read device info", adscodec.CmdReadDeviceInfo, nil, 20)
	if err != nil {
		return adscodec.DeviceInfo{}, err
	}
	info, err := adscodec.ParseDeviceInfo(b)
	if err != nil {
		return info, d.invalid("read device info", err)
	}
	return info, nil
}

// State reads the ADS state and the device state.
func (d *Device) State(ctx context.Context) (adscodec.DeviceState, error) {
	b, err := d.do(ctx, "read state", adscodec.CmdReadState, nil, 4)
	if err != nil {
		return adscodec.DeviceState{}, err
	}
	s, err := adscodec.ParseDeviceState(b)
	if err != nil {
		return s, d.invalid("read state", err)
	}
	return s, nil
}

// WriteControl asks the device to change its ADS state, for example to stop a
// PLC. It can stop a machine.
func (d *Device) WriteControl(ctx context.Context, state adscodec.State, deviceState uint16, data []byte) error {
	b, err := adscodec.WriteControlRequest{ADSState: state, DeviceState: deviceState, Data: data}.Append(nil)
	if err != nil {
		return err
	}
	return d.empty(ctx, "write control", adscodec.CmdWriteControl, b)
}

// empty is for commands whose answer has a return code only.
func (d *Device) empty(ctx context.Context, op string, cmd uint16, data []byte) error {
	_, err := d.do(ctx, op, cmd, data, 0)
	return err
}

// Read reads length bytes at an index group and offset. The device may send
// fewer.
func (d *Device) Read(ctx context.Context, group, offset uint32, length int) ([]byte, error) {
	n, err := answerLength(length)
	if err != nil {
		return nil, err
	}
	b, err := d.do(ctx, "read", adscodec.CmdRead, adscodec.ReadRequest{Group: group, Offset: offset, Length: n}.Append(nil), n+4)
	if err != nil {
		return nil, err
	}
	return d.counted("read", b)
}

// Write writes data at an index group and offset.
func (d *Device) Write(ctx context.Context, group, offset uint32, data []byte) error {
	b, err := adscodec.WriteRequest{Group: group, Offset: offset, Data: data}.Append(nil)
	if err != nil {
		return err
	}
	return d.empty(ctx, "write", adscodec.CmdWrite, b)
}

// ReadWrite writes data and reads at most length bytes in one command. Whether
// that changes the device depends on the index group.
func (d *Device) ReadWrite(ctx context.Context, group, offset uint32, length int, data []byte) ([]byte, error) {
	n, err := answerLength(length)
	if err != nil {
		return nil, err
	}
	b, err := adscodec.ReadWriteRequest{Group: group, Offset: offset, ReadLength: n, Data: data}.Append(nil)
	if err != nil {
		return nil, err
	}
	b, err = d.do(ctx, "read-write", adscodec.CmdReadWrite, b, n+4)
	if err != nil {
		return nil, err
	}
	return d.counted("read-write", b)
}

func (d *Device) counted(op string, b []byte) ([]byte, error) {
	data, err := adscodec.ParseCounted(b)
	if err != nil {
		return nil, d.invalid(op, err)
	}
	return data, nil
}

func answerLength(n int) (uint32, error) {
	if n < 0 || uint64(n) > math.MaxUint32/2 {
		return 0, fmt.Errorf("%w: %w: %d bytes to read", ErrNotSent, ErrLimit, n)
	}
	return uint32(n), nil
}
