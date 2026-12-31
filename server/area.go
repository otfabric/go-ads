// SPDX-License-Identifier: MIT

package server

import (
	"fmt"
	"math"
	"math/bits"

	"github.com/otfabric/go-ads/adscodec"
)

// areaGroups are the index groups of a part of the memory, and where it starts in them.
type areaGroups struct {
	bytes, bits, size uint32 // bits is 0 for an area without them
	eight             uint32 // the first of eight groups, one for each bit of a byte, or 0
	base              uint32
}

// bit returns the byte and the bit that an address stands for, when the group is one of bits.
func (a areaGroups) bit(group, offset uint32) (at uint32, mask byte, ok bool) {
	switch {
	case a.bits != 0 && group == a.bits:
		return offset / 8, 1 << (offset % 8), true
	case a.eight != 0 && group-a.eight < 8:
		return offset, 1 << (group - a.eight), true
	}
	return 0, 0, false
}

func (a areaGroups) has(group uint32) bool {
	_, _, bit := a.bit(group, 0)
	return bit || group == a.bytes || group == a.size
}

var areaKinds = [...]areaGroups{
	{bytes: adscodec.GroupMemory, bits: adscodec.GroupMemoryBit, size: adscodec.GroupMemorySize}, // of the symbols
	{bytes: adscodec.GroupRetain, size: adscodec.GroupRetainSize},
	{bytes: adscodec.GroupData, size: adscodec.GroupDataSize, eight: adscodec.GroupDataBit0},
	{bytes: adscodec.GroupInput, bits: adscodec.GroupInputBit, size: adscodec.GroupInputSize, base: 0x1F400},
	{bytes: adscodec.GroupOutput, bits: adscodec.GroupOutputBit, size: adscodec.GroupOutputSize, base: 0x3E800},
}

// area is a part of the memory next to the symbols. The mutex of the table guards it.
type area struct {
	mem      []byte
	writable bool
}

// region is a range of bytes that one name or address stands for, or one bit.
type region struct {
	offset, size uint32
	mask         byte // of a bit, which is read and written as a byte with 0 or 1
	area         int  // in areaKinds
	// of is the program whose symbols these bytes are. It is nil for another area, and in
	// a region that is used at once, under the lock.
	of *plc
}

// span returns where the region begins and ends.
func (r region) span() (from, to uint64) {
	if r.mask != 0 {
		from = 8*uint64(r.offset) + uint64(bits.TrailingZeros8(r.mask))
		return from, from + 1
	}
	return 8 * uint64(r.offset), 8 * (uint64(r.offset) + uint64(r.size))
}

func areaOf(group uint32) (kind int, ok bool) {
	for i, a := range areaKinds {
		if a.has(group) {
			return i, true
		}
	}
	return 0, false
}

// AddArea gives the device a part of the memory of a PLC that clients read by address, with
// zeros in it: [adscodec.GroupRetain], [adscodec.GroupData], and the process image with
// [adscodec.GroupInput] and [adscodec.GroupOutput]. The groups for their bits and sizes
// come with them, as far as Beckhoff documents them for the area. Clients can write to it
// when writable is set. The area of %M is always there: it is that of the symbols.
//
// It fails when the server has the area already, or a handler for one of its groups.
func (s *Server) AddArea(group uint32, size int, writable bool) error {
	kind, _ := areaOf(group)
	if kind == 0 || group != areaKinds[kind].bytes {
		return fmt.Errorf("ads: index group %#x is no area that can be added", group)
	}
	if size <= 0 || uint64(size) > maxMemory/2 {
		return fmt.Errorf("ads: an area of %d bytes", size)
	}
	s.deviceMu.Lock()
	defer s.deviceMu.Unlock()
	for id := range s.groups {
		if areaKinds[kind].has(id) {
			return fmt.Errorf("ads: index group %#x has a handler", id)
		}
	}
	t := &s.table
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.areas[kind].mem != nil {
		return fmt.Errorf("ads: the area with the index group %#x exists", group)
	}
	t.areas[kind] = area{make([]byte, size), writable}
	return nil
}

// ValueAt returns a copy of the bytes at an address of the symbols or of an area of
// [Server.AddArea]. [adscodec.ParseAddress] makes one.
func (s *Server) ValueAt(a adscodec.Address) ([]byte, error) {
	r, err := s.table.address(a)
	if err != nil {
		return nil, err
	}
	return s.table.appendTo(nil, r), nil
}

// SetValueAt sets the bytes at an address, writable or not. Subscribed clients get the
// change with their next cycle.
func (s *Server) SetValueAt(a adscodec.Address, data []byte) error {
	if len(data) != a.Size {
		return fmt.Errorf("ads: %d bytes for an address of %d", len(data), a.Size)
	}
	for {
		r, err := s.table.address(a)
		if err != nil {
			return err
		}
		if s.table.setAt(r, data) {
			return nil
		}
	}
}

func (t *table) address(a adscodec.Address) (region, error) {
	if a.Size < 0 || uint64(a.Size) > math.MaxUint32 {
		return region{}, fmt.Errorf("ads: an address of %d bytes", a.Size)
	}
	r, code, ok := t.at(a.Group, a.Offset, uint32(a.Size))
	if !ok {
		code = adscodec.CodeInvalidIndexGroup
	}
	if code != adscodec.CodeOK {
		return region{}, fmt.Errorf("ads: %d bytes at %#x:%#x: %w", a.Size, a.Group, a.Offset, code)
	}
	return r, nil
}

// setAt sets the bytes of a region, unless its program was replaced.
func (t *table) setAt(r region, data []byte) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if r.of != nil && r.of != t.plc {
		return false
	}
	t.giveLocked(r, data)
	return true
}

func (t *table) memLocked(kind int) []byte {
	if kind == 0 {
		return t.mem
	}
	return t.areas[kind].mem
}

// at returns the region of n bytes, or the bit, at an address, when it is in the memory. It
// returns false for a group that has none.
func (t *table) at(group, offset, n uint32) (region, adscodec.ReturnCode, bool) {
	kind, ok := areaOf(group)
	if !ok || group == areaKinds[kind].size || kind == 0 && t.noMemory.Load() {
		return region{}, 0, false
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	mem := t.memLocked(kind)
	if kind != 0 && mem == nil {
		return region{}, 0, false
	}
	r := region{offset: offset, size: n, area: kind}
	if kind == 0 {
		r.of = t.plc
	}
	at, mask, bits := areaKinds[kind].bit(group, offset)
	if bits {
		r.offset, r.mask = at, mask
	}
	base := areaKinds[kind].base
	r.offset -= base // checked below
	switch end := uint64(r.offset) + uint64(n); {
	case r.offset > math.MaxUint32-base || uint64(r.offset) >= uint64(len(mem)):
		return region{}, adscodec.CodeInvalidIndexOffset, true
	case n == 0 || bits && n != 1 || end > uint64(len(mem)):
		return region{}, adscodec.CodeInvalidSize, true
	}
	return r, adscodec.CodeOK, true
}

func (t *table) hasArea(kind int) bool {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.memLocked(kind) != nil
}

// areaSize answers a request for the size of an area.
func (t *table) areaSize(group uint32) (uint32, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	for i, a := range areaKinds {
		if mem := t.memLocked(i); group == a.size && (i == 0 && !t.noMemory.Load() || i != 0 && mem != nil) {
			return count32(len(mem)), true
		}
	}
	return 0, false
}

// appendTo appends the bytes of a region, which exists, to b. A client can ask for none of
// them: a region with the size 0.
func (t *table) appendTo(b []byte, r region) []byte {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.appendLocked(b, r)
}

func (t *table) appendLocked(b []byte, r region) []byte {
	mem := t.memLocked(r.area)
	if r.of != nil {
		mem = r.of.mem // also of a program that was replaced since
	}
	if r.mask != 0 && r.size != 0 {
		if mem[r.offset]&r.mask != 0 {
			return append(b, 1)
		}
		return append(b, 0)
	}
	return append(b, mem[r.offset:][:r.size]...)
}

// setLocked writes data, which fits, to a region.
func (t *table) setLocked(r region, data []byte) {
	mem := t.memLocked(r.area)
	switch {
	case r.mask == 0:
		copy(mem[r.offset:], data)
	case data[0] != 0:
		mem[r.offset] |= r.mask
	default:
		mem[r.offset] &^= r.mask
	}
}
