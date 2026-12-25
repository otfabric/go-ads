// SPDX-License-Identifier: MIT

package client

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/otfabric/go-ads/adscodec"
)

// The variables of TwinCAT 3 that tell about the program of a PLC. Their
// structure is PlcAppSystemInfo.
const (
	onlineChanges = "TwinCAT_SystemInfoVarList._AppInfo.OnlineChangeCnt"
	appTimestamp  = "TwinCAT_SystemInfoVarList._AppInfo.AppTimestamp"
)

// Revision tells one state of the program of a device from another. Compare two
// with ==: when they differ, the program changed, and with it maybe the types
// and the addresses of its symbols.
//
// Two that are equal say less, see [Revision.HasOnlineChanges]. A device can
// also change right after it was asked.
type Revision struct {
	// SymbolVersion is one byte that changes with a download. An online change
	// does not change it.
	SymbolVersion uint8
	// OnlineChanges counts the online changes since the last download.
	OnlineChanges uint32
	// Timestamp is when the program was compiled, as the number that the device
	// keeps: seconds since 1970.
	Timestamp uint32

	// HasOnlineChanges and HasTimestamp tell whether the device has these
	// variables. Without HasOnlineChanges, an online change is not noticed.
	HasOnlineChanges, HasTimestamp bool
}

func (r Revision) String() string {
	s := fmt.Sprintf("symbol version %d", r.SymbolVersion)
	if r.HasOnlineChanges {
		s += fmt.Sprintf(", %d online changes", r.OnlineChanges)
	}
	if r.HasTimestamp {
		s += fmt.Sprintf(", compiled at %d", r.Timestamp)
	}
	return s
}

// Revision asks the device for its symbol version (0xF008) and for the two
// variables of TwinCAT 3 that tell about its program,
// TwinCAT_SystemInfoVarList._AppInfo.OnlineChangeCnt and .AppTimestamp. It gets
// a handle for each and releases it: up to seven requests, one after the other.
//
// A device without a variable is no error: see [Revision.HasOnlineChanges]. It
// counts as such only when it refuses the handle with
// [adscodec.CodeSymbolNotFound], [adscodec.CodeServiceNotSupported] or
// [adscodec.CodeInvalidIndexGroup]. After any other answer, and after none, the
// revision is not known and Revision fails. It also fails for a device without
// a symbol version.
func (d *Device) Revision(ctx context.Context) (r Revision, err error) {
	b, err := d.Read(ctx, adscodec.GroupSymbolVersion, 0, 1)
	if err != nil {
		return Revision{}, err
	}
	if len(b) != 1 {
		return Revision{}, d.invalid("read symbol version", fmt.Errorf("%w: %d bytes, want 1", adscodec.ErrMalformed, len(b)))
	}
	r.SymbolVersion = b[0]
	if r.Timestamp, r.HasTimestamp, err = d.appInfo(ctx, appTimestamp); err != nil {
		return Revision{}, err
	}
	// The counter comes last, so that a write after it has the least time for a
	// change in between.
	if r.OnlineChanges, r.HasOnlineChanges, err = d.appInfo(ctx, onlineChanges); err != nil {
		return Revision{}, err
	}
	return r, nil
}

// appInfo reads a variable of four bytes; ok is false when the device does not
// have it.
func (d *Device) appInfo(ctx context.Context, name string) (v uint32, ok bool, err error) {
	h, err := d.getHandle(ctx, name)
	if err != nil {
		code, _ := errors.AsType[adscodec.ReturnCode](err)
		switch code {
		case adscodec.CodeSymbolNotFound, adscodec.CodeServiceNotSupported, adscodec.CodeInvalidIndexGroup:
			return 0, false, nil
		}
		return 0, false, err
	}
	defer h.release(ctx)
	b, err := d.Read(ctx, adscodec.GroupValueByHandle, h.handle, 4)
	if err != nil {
		return 0, false, fmt.Errorf("symbol %q: %w", name, err)
	}
	if len(b) != 4 {
		return 0, false, d.invalid("read "+name, fmt.Errorf("%w: %d bytes, want 4", adscodec.ErrMalformed, len(b)))
	}
	return binary.LittleEndian.Uint32(b), true, nil
}
