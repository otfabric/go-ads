// SPDX-License-Identifier: MIT

package client

import (
	"context"
	"errors"
	"fmt"

	"github.com/otfabric/go-ads/adscodec"
)

// Types reads the type table of the device, which [Handle.ReadTyped] and
// [Handle.WriteTyped] need. It can be large: the answer has to fit one frame,
// see [Limits].
//
// The table describes the PLC program that runs now. After an online change or
// a download, read it again, and before anything is written: a structure may
// have the same name and size and other members. The byte at
// [adscodec.GroupSymbolVersion] changes with the program.
func (d *Device) Types(ctx context.Context) (*adscodec.Types, error) {
	info, err := d.uploadInfo(ctx)
	if err != nil {
		return nil, err
	}
	l := d.c.cfg.limits
	if uint64(info.Types) > uint64(l.Types) || uint64(info.TypeBytes) > uint64(l.FrameData) {
		return nil, fmt.Errorf("read types %s: %w: the device has %d types in %d bytes", d.addr, ErrLimit, info.Types, info.TypeBytes)
	}
	var list []adscodec.DataType
	if info.Types > 0 {
		b, err := d.Read(ctx, adscodec.GroupTypeUpload, 0, int(info.TypeBytes))
		if err != nil {
			return nil, err
		}
		if list, err = adscodec.ParseDataTypes(b, info.Types); err != nil {
			return nil, d.invalid("read types", err)
		}
	}
	types, err := adscodec.NewTypes(list, adscodec.TypeLimits{Depth: l.TypeDepth, Values: l.TypeValues})
	if errors.Is(err, adscodec.ErrTypeLimit) {
		return nil, fmt.Errorf("read types %s: %w: %w", d.addr, ErrLimit, err)
	}
	if err != nil {
		return nil, d.invalid("read types", err)
	}
	return types, nil
}

// ReadTyped reads the symbol and converts it with [adscodec.Types.Decode]:
// structures, arrays and enumerations too.
func (h *Handle) ReadTyped(ctx context.Context, types *adscodec.Types) (any, error) {
	if err := h.typed(types); err != nil {
		return nil, err
	}
	b, err := h.Read(ctx)
	if err != nil {
		return nil, err
	}
	v, err := types.Decode(h.symbol.Type, b)
	if err != nil {
		return nil, fmt.Errorf("symbol %q: %w", h.symbol.Name, err)
	}
	return v, nil
}

// WriteTyped converts v with [adscodec.Types.Encode] and writes the whole
// symbol with one request. An error of the conversion comes with [ErrNotSent].
//
// Reading a structure, changing a member and writing it back also writes the
// other members, with values the PLC may have changed in between. To change
// one member, open that: "Main.motor.speed".
func (h *Handle) WriteTyped(ctx context.Context, types *adscodec.Types, v any) error {
	if err := h.typed(types); err != nil {
		return err
	}
	b, err := types.Encode(h.symbol.Type, v)
	if err != nil {
		return fmt.Errorf("symbol %q: %w: %w", h.symbol.Name, ErrNotSent, err)
	}
	return h.Write(ctx, b)
}

// typed checks that types describes the symbol.
func (h *Handle) typed(types *adscodec.Types) error {
	n, err := types.SizeOf(h.symbol.Type)
	if err != nil {
		return fmt.Errorf("symbol %q: %w: %w", h.symbol.Name, ErrNotSent, err)
	}
	if uint64(n) != uint64(h.symbol.Size) {
		return fmt.Errorf("symbol %q: %w: %w: it has %d bytes, its type %s has %d", h.symbol.Name, ErrNotSent, adscodec.ErrUnsupportedType, h.symbol.Size, h.symbol.Type, n)
	}
	return nil
}

// ReadTyped reads a symbol once; see [Handle.ReadTyped].
func (d *Device) ReadTyped(ctx context.Context, types *adscodec.Types, name string) (any, error) {
	h, err := d.Open(ctx, name)
	if err != nil {
		return nil, err
	}
	defer h.release(ctx)
	return h.ReadTyped(ctx, types)
}

// WriteTyped writes a symbol once; see [Handle.WriteTyped].
func (d *Device) WriteTyped(ctx context.Context, types *adscodec.Types, name string, v any) error {
	h, err := d.Open(ctx, name)
	if err != nil {
		return err
	}
	defer h.release(ctx)
	return h.WriteTyped(ctx, types, v)
}
