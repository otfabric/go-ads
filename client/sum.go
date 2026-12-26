// SPDX-License-Identifier: MIT

package client

import (
	"context"
	"encoding/binary"
	"fmt"

	"github.com/otfabric/go-ads/adscodec"
)

// A sum command is one request with several items. Each item has a result of
// its own: the error of the methods below is for the command as a whole, and
// the caller has to look at [adscodec.SumResult.Err] of every item as well.
//
// The command is never divided or sent again, except by [Device.SumReadAll]: more
// items than [Limits].SumItems give [ErrLimit], and a device without sum commands answers
// with an error, usually [adscodec.CodeServiceNotSupported].

// SumRead reads several index groups and offsets with one command (0xF080).
// The results are in the order of the items. No items give no results, and
// nothing is sent.
//
// The answer does not say how many bytes the device had for an item: Data
// always has the length asked for, also when [Device.Read] would give fewer.
// [Device.SumReadEx] tells it.
func (d *Device) SumRead(ctx context.Context, items []adscodec.ReadRequest) ([]adscodec.SumResult, error) {
	return d.sum(ctx, "sum read", adscodec.GroupSumRead, len(items), 12*uint64(len(items)), func(b []byte) ([]byte, error) {
		return adscodec.AppendSumReadRequest(b, items), nil
	}, adscodec.SumReadAnswerLen(items), func(b []byte) ([]adscodec.SumResult, error) {
		return adscodec.ParseSumReadAnswer(b, items)
	})
}

// SumReadAll is [Device.SumRead] for any number of items: it sends as many commands
// as [Limits] ask for, one after the other. The values of different commands are
// from different moments, so they need not belong together.
//
// When a command fails, there are no results. An item too long for any command
// gives [ErrLimit] before the first one is sent. There is no such method for
// writes: when one of several commands fails, the others were carried out.
func (d *Device) SumReadAll(ctx context.Context, items []adscodec.ReadRequest) ([]adscodec.SumResult, error) {
	limit := d.c.cfg.limits
	var parts []int // how many items each command has
	var size, answer uint64
	for i, r := range items {
		// 16 and 8 bytes go in front of the items and of their answers.
		if 16+12 > uint64(limit.FrameData) || 8+4+uint64(r.Length) > uint64(limit.FrameData) {
			return nil, fmt.Errorf("sum read %s: %w: %w: item %d of %d bytes, a frame has %d", d.addr, ErrNotSent, ErrLimit, i, r.Length, limit.FrameData)
		}
		size, answer = size+12, answer+4+uint64(r.Length)
		if len(parts) == 0 || parts[len(parts)-1] == limit.SumItems || 16+size > uint64(limit.FrameData) || 8+answer > uint64(limit.FrameData) {
			parts = append(parts, 0)
			size, answer = 12, 4+uint64(r.Length)
		}
		parts[len(parts)-1]++
	}
	results := make([]adscodec.SumResult, 0, len(items))
	for _, n := range parts {
		part, err := d.SumRead(ctx, items[:n])
		if err != nil {
			return nil, err
		}
		results, items = append(results, part...), items[n:]
	}
	return results, nil
}

// SumReadEx is [Device.SumRead] with a command that tells how many bytes the
// device had for each item (0xF083): Data has that length. An item can ask for
// more than there is, which suits values whose length varies.
//
// The answer on the wire has the length asked for, whatever was read. Not every
// device with sum commands has this one. The client does not fall back to another.
func (d *Device) SumReadEx(ctx context.Context, items []adscodec.ReadRequest) ([]adscodec.SumResult, error) {
	return d.sumReadEx(ctx, "sum read with lengths", adscodec.GroupSumReadEx, items, adscodec.ParseSumReadExAnswer)
}

// SumReadEx2 is [Device.SumReadEx] with the command 0xF084, whose answer has only
// the bytes that were read. That is less to send when items ask for much more
// than there is.
func (d *Device) SumReadEx2(ctx context.Context, items []adscodec.ReadRequest) ([]adscodec.SumResult, error) {
	return d.sumReadEx(ctx, "sum read of what is there", adscodec.GroupSumReadEx2, items, adscodec.ParseSumReadEx2Answer)
}

func (d *Device) sumReadEx(ctx context.Context, op string, group uint32, items []adscodec.ReadRequest, parse func([]byte, []adscodec.ReadRequest) ([]adscodec.SumResult, error)) ([]adscodec.SumResult, error) {
	return d.sum(ctx, op, group, len(items), 12*uint64(len(items)), func(b []byte) ([]byte, error) {
		return adscodec.AppendSumReadRequest(b, items), nil
	}, adscodec.SumReadExAnswerLen(items), func(b []byte) ([]adscodec.SumResult, error) { return parse(b, items) })
}

// SumWrite writes to several index groups and offsets with one command
// (0xF081). The results are in the order of the items, without Data.
//
// It is not atomic: the device writes what it can, and an item that fails does
// not undo the others. An error with [ErrOutcomeUnknown] is for every item.
//
// The index group and offset of a symbol can belong to another one after the
// PLC program changed. [Device.SumWriteHandles] writes symbols by handle.
func (d *Device) SumWrite(ctx context.Context, items []adscodec.WriteRequest) ([]adscodec.SumResult, error) {
	size := 12 * uint64(len(items))
	for _, r := range items {
		size += uint64(len(r.Data))
	}
	return d.sum(ctx, "sum write", adscodec.GroupSumWrite, len(items), size, func(b []byte) ([]byte, error) {
		return adscodec.AppendSumWriteRequest(b, items)
	}, 4*uint64(len(items)), func(b []byte) ([]adscodec.SumResult, error) {
		return adscodec.ParseSumWriteAnswer(b, len(items))
	})
}

// SumReadWrite carries out several ReadWrite requests with one command
// (0xF082). The results are in the order of the items. Whether an item changes
// the device depends on its index group; see [Device.SumWrite] for what an
// error means then.
//
// It can get symbol handles, but those are not counted against [Limits].Handles
// and the caller has to release them. [Device.SumOpen] does both.
func (d *Device) SumReadWrite(ctx context.Context, items []adscodec.ReadWriteRequest) ([]adscodec.SumResult, error) {
	size := 16 * uint64(len(items))
	for _, r := range items {
		size += uint64(len(r.Data))
	}
	return d.sum(ctx, "sum read-write", adscodec.GroupSumReadWrite, len(items), size, func(b []byte) ([]byte, error) {
		return adscodec.AppendSumReadWriteRequest(b, items)
	}, adscodec.SumReadWriteAnswerLen(items), func(b []byte) ([]adscodec.SumResult, error) {
		return adscodec.ParseSumReadWriteAnswer(b, items)
	})
}

// sum sends a sum command of n items, which take size bytes, and decodes its
// answer of at most length bytes.
func (d *Device) sum(ctx context.Context, op string, group uint32, n int, size uint64, encode func([]byte) ([]byte, error), length uint64, parse func([]byte) ([]adscodec.SumResult, error)) ([]adscodec.SumResult, error) {
	if n == 0 {
		return nil, nil
	}
	refuse := func(format string, args ...any) ([]adscodec.SumResult, error) {
		return nil, fmt.Errorf("%s %s: %w: %w: %s", op, d.addr, ErrNotSent, ErrLimit, fmt.Sprintf(format, args...))
	}
	if limit := d.c.cfg.limits.SumItems; n > limit {
		return refuse("%d items, a sum command has %d", n, limit)
	}
	if limit := uint64(d.c.cfg.limits.FrameData); size+16 > limit || length+8 > limit {
		return refuse("%d bytes to send and %d to receive, a frame has %d", size+16, length+8, limit)
	}
	header := adscodec.ReadRequest{Group: group, Offset: uint32(n), Length: uint32(length)}
	b, err := d.do(ctx, op, adscodec.CmdReadWrite, payload{16 + int(size), func(b []byte) ([]byte, error) {
		return encode(binary.LittleEndian.AppendUint32(header.Append(b), uint32(size)))
	}}, uint32(length)+4)
	if err != nil {
		return nil, err
	}
	if b, err = d.counted(op, b); err != nil {
		return nil, err
	}
	results, err := parse(b)
	if err != nil {
		return nil, d.invalid(op, err)
	}
	return results, nil
}
