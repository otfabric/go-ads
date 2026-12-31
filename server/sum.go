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
	fn   Handler             // of the application, for its index groups
	none adscodec.ReturnCode // without one
	asks bool                // fn asks the application about a write to the memory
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
	if int64(r.Offset) > int64(c.h.cfg.limits.SumItems) {
		return 0, nil, 0, errSumItems
	}
	add := func(i adscodec.ReadWriteRequest) {
		if cmd == adscodec.CmdWrite {
			if ask := c.asking(i.Group, i.Offset); ask != nil {
				items = append(items, sumItem{i, ask, 0, true})
				return
			}
		}
		fn, none := c.external(cmd, i.Group, i.Offset, i.Data)
		items = append(items, sumItem{i, fn, none, false})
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
func (c *conn) sumRequest(h ams.Header, r adscodec.ReadWriteRequest, verdicts []adscodec.ReturnCode) bool {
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
	// AdsDef.h has a form of 0xF080 with the offset 0: the length of the data tells the
	// number of items, and the answer has no return codes. An item that fails has zeros.
	bare := r.Group == adscodec.GroupSumRead && r.Offset == 0 && len(r.Data) > 0
	if bare {
		r.Offset = count32(len(r.Data) / 12)
	}
	cmd, items, length, err := c.sumItems(r)
	if err != nil {
		if errors.Is(err, adscodec.ErrMalformed) {
			c.h.stats.malformed.Add(1)
		}
		return refuse(adscodec.CodeInvalidSize)
	}
	for n := range items {
		// Without return codes the client cannot be told which item was refused: then
		// nothing of the sum is carried out.
		if code := c.verdict(verdicts, n, len(items)); bare && code != adscodec.CodeOK {
			c.answer(h, code, nil)
			return false
		}
	}
	head := 8 // of each item, before all data: a code and a length
	switch {
	case bare:
		head, length = 0, length-4*uint64(len(items))
	case r.Group == adscodec.GroupSumRead || r.Group == adscodec.GroupSumWrite:
		head = 4
	}
	if length > uint64(r.ReadLength) || length+8 > uint64(max(c.frame, 0)) {
		return refuse(adscodec.CodeInvalidSize)
	}
	answer, ok := c.h.held(int64(length))
	if !ok {
		return refuse(adscodec.CodeNoMemory)
	}
	defer answer.free()
	c.h.at("sum")
	external := false
	for _, i := range items {
		external = external || i.fn != nil
	}
	item := h
	item.Command = cmd
	held := int64(h.Length) + answer.n
	if external && c.run(h, int(length), &held, event, func(ctx context.Context) (adscodec.ReturnCode, []byte) {
		return c.sum(ctx, r.Group, head, item, items, int(length), verdicts)
	}) {
		answer.pass() // the handler gives it back
		return true
	}
	if !external {
		code, data := func() (adscodec.ReturnCode, []byte) {
			c.s.table.together.RLock()
			defer c.s.table.together.RUnlock()
			return c.sum(c.ctx, r.Group, head, item, items, int(length), verdicts)
		}()
		if code != adscodec.CodeOK {
			c.answer(h, code, nil)
			return false
		}
		c.counted(h, data, r.ReadLength)
	}
	return false
}

// sum carries out the items and returns the answer. h is the header of the
// request with the command of the items, group that of the sum command, and head the bytes in front of all data for each item. When ctx ends, the items that have not
// begun are left out: nobody waits for the answer. An item that the authorizer refused
// is not carried out, and has the code of the refusal. Without a head there is no place for
// the code of a value that cannot be read now: the sum has it then, and no value.
func (c *conn) sum(ctx context.Context, group uint32, head int, h ams.Header, items []sumItem, length int, verdicts []adscodec.ReturnCode) (adscodec.ReturnCode, []byte) {
	b := make([]byte, head*len(items), length)
	for n, i := range items {
		if ctx.Err() != nil {
			return adscodec.CodeDeviceTimeout, nil
		}
		start := len(b)
		code := c.verdict(verdicts, n, len(items))
		if code == adscodec.CodeOK {
			var unreadable bool
			if code, b, unreadable = c.sumItem(ctx, h, i, b); unreadable && head == 0 {
				return code, nil
			}
		}
		if head > 0 {
			binary.LittleEndian.PutUint32(b[n*head:], uint32(code))
		}
		if group == adscodec.GroupSumRead || group == adscodec.GroupSumReadEx {
			// As many bytes as asked for, zeros if need be.
			b = append(b, make([]byte, start+int(i.ReadLength)-len(b))...)
		}
		if head == 8 {
			// Of the bytes in the answer: for 0xF083 the length asked for, also when the
			// item failed, so the lengths lead to the same bytes as the request does.
			binary.LittleEndian.PutUint32(b[n*head+4:], count32(len(b)-start))
		}
	}
	return adscodec.CodeOK, b
}

// verdict returns what was decided about item n of a sum: CodeOK for one that is
// carried out. With an authorizer, a sum whose items were not all decided has none
// that is. Without one, there are verdicts of a [Fault] only.
func (c *conn) verdict(verdicts []adscodec.ReturnCode, n, items int) adscodec.ReturnCode {
	switch {
	case c.h.cfg.authorizer == nil && verdicts == nil:
		return adscodec.CodeOK
	case len(verdicts) != items:
		return adscodec.CodeAccessDenied
	}
	return verdicts[n]
}

// sumItem carries out one item and appends the bytes it read to b, at most
// ReadLength. unreadable says that code is that of [Server.SetUnreadable].
func (c *conn) sumItem(ctx context.Context, h ams.Header, i sumItem, b []byte) (code adscodec.ReturnCode, _ []byte, unreadable bool) {
	var o outcome
	var own bool
	switch h.Command {
	case adscodec.CmdRead:
		o, own = c.readOwn(adscodec.ReadRequest{Group: i.Group, Offset: i.Offset, Length: i.ReadLength})
	case adscodec.CmdWrite:
		if i.asks {
			break
		}
		o.code, own = c.writeOwn(h, adscodec.WriteRequest{Group: i.Group, Offset: i.Offset, Data: i.Data})
	default:
		o, own = c.readWriteOwn(i.ReadWriteRequest)
	}
	switch {
	case !own:
		code, data := c.sumHandler(ctx, h, i)
		return code, append(b, data...), false
	case o.code != adscodec.CodeOK || o.add == nil:
		return o.code, b, false
	case int64(o.size) > int64(i.ReadLength):
		return adscodec.CodeInvalidSize, b, false
	}
	b, code = o.add(b)
	return code, b, code != adscodec.CodeOK
}

// sumHandler runs the handler of one item. A panic fails the item only. A handler that ends
// the goroutine ends the sum with it, which run sees and counts.
func (c *conn) sumHandler(ctx context.Context, h ams.Header, i sumItem) (code adscodec.ReturnCode, data []byte) {
	code = adscodec.CodeDeviceError
	defer func() {
		c.h.gone("handler", recover(), true) // code is still CodeDeviceError then
		looks := h.Command == adscodec.CmdReadWrite && c.s.group(i.Group).onlyLooks(i.Offset, i.Data)
		if h.Command != adscodec.CmdRead && i.Group != adscodec.GroupValueByName && !looks {
			reason := ""
			if ctx.Err() != nil {
				reason = lateReason
			}
			c.changeEvent(h, i.Group, i.Offset, code, reason)
		}
	}()
	if i.fn == nil {
		return i.none, nil
	}
	r := c.requestOf(h, i.Group, i.Offset, i.ReadLength, i.Data)
	out, err := i.fn(ctx, r)
	if h.Command == adscodec.CmdWrite {
		out = nil
	}
	return result(out, err, r.ReadLength)
}
