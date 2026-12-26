// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"encoding/binary"
	"errors"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
)

// sumItem is one item of a sum command: a Read, Write or ReadWrite request.
type sumItem struct {
	adscodec.ReadWriteRequest
	fn Handler // of the application, for its index groups
}

// readsOnly reports whether a sum command has nothing but Read requests.
func readsOnly(group uint32) bool {
	return group == adscodec.GroupSumRead || group == adscodec.GroupSumReadEx || group == adscodec.GroupSumReadEx2
}

// errSumItems reports a sum command with more items than the limit.
var errSumItems = errors.New("ads: too many items")

// sumItems decodes a sum command. It returns the command each item stands for,
// and the length of the longest answer.
func (c *conn) sumItems(r adscodec.ReadWriteRequest) (cmd uint16, items []sumItem, length uint64, err error) {
	if uint64(r.Offset) > uint64(c.h.cfg.limits.SumItems) {
		return 0, nil, 0, errSumItems
	}
	add := func(i adscodec.ReadWriteRequest) {
		g, fn := c.s.group(i.Group), Handler(nil)
		if fn = g.change; cmd == adscodec.CmdRead {
			fn = g.read
		}
		items = append(items, sumItem{i, fn})
	}
	switch r.Group {
	case adscodec.GroupSumRead, adscodec.GroupSumReadEx, adscodec.GroupSumReadEx2:
		cmd = adscodec.CmdRead
		reads, err := adscodec.ParseSumReadRequest(r.Data, r.Offset)
		if err != nil {
			return 0, nil, 0, err
		}
		for _, i := range reads {
			add(adscodec.ReadWriteRequest{Group: i.Group, Offset: i.Offset, ReadLength: i.Length})
		}
		if r.Group == adscodec.GroupSumRead {
			return cmd, items, adscodec.SumReadAnswerLen(reads), nil
		}
		return cmd, items, adscodec.SumReadExAnswerLen(reads), nil
	case adscodec.GroupSumWrite:
		cmd = adscodec.CmdWrite
		writes, err := adscodec.ParseSumWriteRequest(r.Data, r.Offset)
		if err != nil {
			return 0, nil, 0, err
		}
		for _, i := range writes {
			add(adscodec.ReadWriteRequest{Group: i.Group, Offset: i.Offset, Data: i.Data})
		}
		return cmd, items, 4 * uint64(len(writes)), nil
	default:
		cmd = adscodec.CmdReadWrite
		both, err := adscodec.ParseSumReadWriteRequest(r.Data, r.Offset)
		if err != nil {
			return 0, nil, 0, err
		}
		for _, i := range both {
			add(i)
		}
		return cmd, items, adscodec.SumReadWriteAnswerLen(both), nil
	}
}

// sumRequest carries out a sum command, item by item and in order. It refuses
// the command as a whole, before the first item, when the answer could be
// longer than the client or a frame allows. With an item for the application
// the whole command runs in one handler slot, under one time limit. It returns
// true when that took over the body.
func (c *conn) sumRequest(h ams.Header, r adscodec.ReadWriteRequest) bool {
	// Of the command as a whole, when it fails; the items have their own.
	event := func(code adscodec.ReturnCode, reason string) {
		if code != adscodec.CodeOK && reason == "" && !readsOnly(r.Group) {
			c.changeEvent(h, r.Group, r.Offset, code, "")
		}
	}
	refuse := func(code adscodec.ReturnCode) bool {
		event(code, "")
		c.answer(h, code, nil)
		return false
	}
	cmd, items, length, err := c.sumItems(r)
	if err != nil {
		if errors.Is(err, adscodec.ErrMalformed) {
			c.h.stats.malformed.Add(1)
		}
		return refuse(adscodec.CodeInvalidSize)
	}
	if length > uint64(r.ReadLength) || length+8 > uint64(c.h.cfg.limits.FrameData) {
		return refuse(adscodec.CodeInvalidSize)
	}
	reserved := int64(length)
	if !c.h.reserve(reserved) {
		return refuse(adscodec.CodeNoMemory)
	}
	external := false
	for _, i := range items {
		external = external || i.fn != nil
	}
	item := h
	item.Command = cmd
	if external && c.run(h, int(length), int64(h.Length)+reserved, event, func(ctx context.Context) (adscodec.ReturnCode, []byte) {
		return c.sum(ctx, r.Group, item, items, int(length))
	}) {
		return true
	}
	if !external {
		_, data := c.sum(c.ctx, r.Group, item, items, int(length))
		c.counted(h, data, r.ReadLength)
	}
	c.h.memory.Add(-reserved)
	return false
}

// sum carries out the items and returns the answer. h is the header of the
// request with the command of the items, group that of the sum command. When ctx ends, the items that have not
// begun are left out: nobody waits for the answer.
func (c *conn) sum(ctx context.Context, group uint32, h ams.Header, items []sumItem, length int) (adscodec.ReturnCode, []byte) {
	head := 8 // of each item, before all data: a code and a length
	if group == adscodec.GroupSumRead || group == adscodec.GroupSumWrite {
		head = 4
	}
	b := make([]byte, head*len(items), length)
	for n, i := range items {
		if ctx.Err() != nil {
			return adscodec.CodeDeviceTimeout, nil
		}
		start := len(b)
		var code adscodec.ReturnCode
		code, b = c.sumItem(ctx, h, i, b)
		binary.LittleEndian.PutUint32(b[n*head:], uint32(code))
		if head == 8 {
			binary.LittleEndian.PutUint32(b[n*head+4:], uint32(len(b)-start))
		}
		if group == adscodec.GroupSumRead || group == adscodec.GroupSumReadEx {
			// As many bytes as asked for, zeros if need be.
			b = append(b, make([]byte, start+int(i.ReadLength)-len(b))...)
		}
	}
	return adscodec.CodeOK, b
}

// sumItem carries out one item and appends the bytes it read to b, at most
// ReadLength.
func (c *conn) sumItem(ctx context.Context, h ams.Header, i sumItem, b []byte) (adscodec.ReturnCode, []byte) {
	var o outcome
	var own bool
	switch h.Command {
	case adscodec.CmdRead:
		o, own = c.readOwn(adscodec.ReadRequest{Group: i.Group, Offset: i.Offset, Length: i.ReadLength})
	case adscodec.CmdWrite:
		o.code, own = c.writeOwn(h, adscodec.WriteRequest{Group: i.Group, Offset: i.Offset, Data: i.Data})
	default:
		o, own = c.readWriteOwn(i.ReadWriteRequest)
	}
	switch {
	case !own:
		code, data := c.sumHandler(ctx, h, i)
		return code, append(b, data...)
	case o.code != adscodec.CodeOK || o.add == nil:
		return o.code, b
	case uint64(o.size) > uint64(i.ReadLength):
		return adscodec.CodeInvalidSize, b
	}
	return adscodec.CodeOK, o.add(b)
}

// sumHandler runs the handler of one item. A panic fails the item only.
func (c *conn) sumHandler(ctx context.Context, h ams.Header, i sumItem) (code adscodec.ReturnCode, data []byte) {
	code = adscodec.CodeDeviceError
	defer func() {
		_ = recover() // code is still CodeDeviceError
		if h.Command != adscodec.CmdRead {
			reason := ""
			if ctx.Err() != nil {
				reason = lateReason
			}
			c.changeEvent(h, i.Group, i.Offset, code, reason)
		}
	}()
	if i.fn == nil {
		return c.noHandler(i.Group), nil
	}
	r := Request{ConnID: c.id, Remote: c.remote, Source: h.Source, Command: h.Command, Group: i.Group, Offset: i.Offset, ReadLength: int(i.ReadLength), Data: i.Data}
	out, err := i.fn(ctx, r)
	if h.Command == adscodec.CmdWrite {
		out = nil
	}
	return result(out, err, r.ReadLength)
}
