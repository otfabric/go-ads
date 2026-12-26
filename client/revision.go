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
// also change right after it was asked. So a check of the revision before a write
// is best effort: it does not make the two one transaction.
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
// a handle for each and releases it, and then asks for the symbol version
// again: up to eight requests, one after the other. When goroutines get different
// revisions at the same time, each asks up to three times.
//
// So a revision is a series of observations and not a snapshot. When the symbol
// version is another one at the end, Revision fails with [ErrProgramChanged].
// Any other change during the requests can go unnoticed, if it comes after the
// request that would have shown it.
//
// A device without a variable is no error: see [Revision.HasOnlineChanges]. It
// counts as such only when it refuses the handle with
// [adscodec.CodeSymbolNotFound], [adscodec.CodeServiceNotSupported] or
// [adscodec.CodeInvalidIndexGroup]. After any other error, also when a handle is
// released, the revision is not known and Revision fails. It also fails for a
// device without a symbol version.
//
// The client remembers what it saw: when a revision is not the one before, every
// [Types] of the device that was read earlier is stale.
func (d *Device) Revision(ctx context.Context) (Revision, error) {
	r, _, err := d.observe(ctx)
	return r, err
}

func (d *Device) revision(ctx context.Context) (r Revision, err error) {
	if r.SymbolVersion, err = d.symbolVersion(ctx); err != nil {
		return Revision{}, err
	}
	if r.Timestamp, r.HasTimestamp, err = d.appInfo(ctx, appTimestamp); err != nil {
		return Revision{}, err
	}
	// The counter comes late, so that a write after it has less time for an
	// online change in between.
	if r.OnlineChanges, r.HasOnlineChanges, err = d.appInfo(ctx, onlineChanges); err != nil {
		return Revision{}, err
	}
	last, err := d.symbolVersion(ctx)
	if err != nil {
		return Revision{}, err
	}
	if last != r.SymbolVersion {
		return Revision{}, fmt.Errorf("revision of %s: %w: symbol version %d, then %d", d.addr, ErrProgramChanged, r.SymbolVersion, last)
	}
	return r, nil
}

func (d *Device) symbolVersion(ctx context.Context) (uint8, error) {
	b, err := d.Read(ctx, adscodec.GroupSymbolVersion, 0, 1)
	if err != nil {
		return 0, err
	}
	if len(b) != 1 {
		return 0, d.invalid("read symbol version", fmt.Errorf("%w: %d bytes, want 1", adscodec.ErrMalformed, len(b)))
	}
	return b[0], nil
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
	b, err := d.Read(ctx, adscodec.GroupValueByHandle, h.handle, 4)
	if err == nil && len(b) != 4 {
		err = d.invalid("read", fmt.Errorf("%w: %d bytes, want 4", adscodec.ErrMalformed, len(b)))
	}
	if err != nil {
		if released := h.Close(context.WithoutCancel(ctx)); errors.Is(released, adscodec.CodeSymbolVersionInvalid) {
			err = fmt.Errorf("%w; release the handle: %w", err, released) // the program changed
		} else if released != nil {
			d.c.logRelease(released)
		}
		return 0, false, fmt.Errorf("symbol %q: %w", name, err)
	}
	// An error here counts: the device can refuse the handle because the program
	// has changed since the read.
	if err := h.Close(context.WithoutCancel(ctx)); err != nil {
		return 0, false, fmt.Errorf("symbol %q: release the handle: %w", name, err)
	}
	return binary.LittleEndian.Uint32(b), true, nil
}
