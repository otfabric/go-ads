// SPDX-License-Identifier: MIT

package server

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"

	"github.com/otfabric/go-ads/adscodec"
)

// SymbolGroup is the index group of the symbols. They follow each other from
// offset 0, in the order they were added.
const SymbolGroup uint32 = 0x4020

// Symbol is a variable of the device.
type Symbol struct {
	Name    string // such as "Main.counter"; not case-sensitive for clients
	Type    string // such as "INT" or "STRING(80)"
	Comment string
	// Size in bytes. It may be 0 for the types [adscodec.SizeOf] knows.
	Size int
	// Writable lets clients write the symbol, by name and by address.
	Writable bool
	// Data is the first value; zeros when nil.
	Data []byte
}

// table holds the symbols and their memory.
type table struct {
	mu      sync.RWMutex
	entries []entry
	byName  map[string]int // lower case
	mem     []byte
	upload  []byte
	version uint8
}

type entry struct {
	adscodec.Symbol
	writable bool
}

// region is a range of the memory that one name stands for.
type region struct{ offset, size uint32 }

// AddSymbol adds a symbol. It may be called while the server runs.
func (s *Server) AddSymbol(sym Symbol) error {
	fail := func(format string, args ...any) error {
		return fmt.Errorf("%w %q: %s", ErrSymbol, sym.Name, fmt.Sprintf(format, args...))
	}
	size, err := adscodec.SizeOf(sym.Type)
	switch {
	case sym.Name == "" || strings.ContainsRune(sym.Name, 0):
		return fail("invalid name")
	case err == nil && sym.Size != 0 && sym.Size != size:
		return fail("size %d, but %s has %d", sym.Size, sym.Type, size)
	case err != nil:
		size = sym.Size
	}
	if size <= 0 || size > s.cfg.limits.FrameData/2 {
		return fail("size %d", size)
	}
	if sym.Data != nil && len(sym.Data) != size {
		return fail("%d bytes of data, want %d", len(sym.Data), size)
	}
	id, _ := adscodec.DataTypeID(sym.Type)
	if id == 0 {
		id = 65 // a type without an ID of its own
	}

	t := &s.table
	t.mu.Lock()
	defer t.mu.Unlock()
	key := strings.ToLower(sym.Name)
	if _, ok := t.byName[key]; ok {
		return fail("exists")
	}
	if uint64(len(t.mem))+uint64(size) > math.MaxInt32 {
		return fail("the symbols are too large")
	}
	e := entry{adscodec.Symbol{Name: sym.Name, Type: sym.Type, Comment: sym.Comment, Group: SymbolGroup, Offset: uint32(len(t.mem)), Size: uint32(size), DataType: id}, sym.Writable}
	if !sym.Writable {
		e.Flags |= adscodec.SymbolFlagReadOnly
	}
	upload, err := e.Append(t.upload)
	if err != nil {
		return fail("%v", err)
	}
	if len(upload) > s.cfg.limits.FrameData/2 {
		return fail("the symbol table is too large for a frame")
	}
	if t.byName == nil {
		t.byName = map[string]int{}
	}
	t.upload = upload
	t.byName[key] = len(t.entries)
	t.entries = append(t.entries, e)
	if sym.Data != nil {
		t.mem = append(t.mem, sym.Data...)
	} else {
		t.mem = append(t.mem, make([]byte, size)...)
	}
	t.version++
	return nil
}

// Value returns a copy of the bytes of a symbol.
func (s *Server) Value(name string) ([]byte, error) {
	e, ok := s.table.find(name)
	if !ok {
		return nil, fmt.Errorf("%w %q: not found", ErrSymbol, name)
	}
	return s.table.appendTo(nil, region{e.Offset, e.Size}), nil
}

// SetValue sets the bytes of a symbol, Writable or not. Subscribed clients get
// the change with their next cycle.
func (s *Server) SetValue(name string, data []byte) error {
	e, ok := s.table.find(name)
	if !ok {
		return fmt.Errorf("%w %q: not found", ErrSymbol, name)
	}
	if uint64(len(data)) != uint64(e.Size) {
		return fmt.Errorf("%w %q: %d bytes, want %d", ErrSymbol, name, len(data), e.Size)
	}
	s.table.mu.Lock()
	defer s.table.mu.Unlock()
	copy(s.table.mem[e.Offset:], data)
	return nil
}

func (t *table) find(name string) (entry, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	i, ok := t.byName[strings.ToLower(name)]
	if !ok {
		return entry{}, false
	}
	return t.entries[i], true
}

// appendTo appends the bytes of a region, which exists, to b.
func (t *table) appendTo(b []byte, r region) []byte {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return append(b, t.mem[r.offset:][:r.size]...)
}

// at returns the region of n bytes at offset, when it is in the memory.
func (t *table) at(offset, n uint32) (region, adscodec.ReturnCode) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	switch end := uint64(offset) + uint64(n); {
	case uint64(offset) >= uint64(len(t.mem)):
		return region{}, adscodec.CodeInvalidIndexOffset
	case n == 0 || end > uint64(len(t.mem)):
		return region{}, adscodec.CodeInvalidSize
	}
	return region{offset, n}, adscodec.CodeOK
}

// write is the only way a client changes a symbol: every path ends here. All
// symbols the bytes touch must be writable, or nothing is written.
func (t *table) write(offset uint32, data []byte) adscodec.ReturnCode {
	t.mu.Lock()
	defer t.mu.Unlock()
	end := uint64(offset) + uint64(len(data))
	switch {
	case uint64(offset) >= uint64(len(t.mem)):
		return adscodec.CodeInvalidIndexOffset
	case len(data) == 0 || end > uint64(len(t.mem)):
		return adscodec.CodeInvalidSize
	}
	first := sort.Search(len(t.entries), func(i int) bool { return t.entries[i].Offset > offset }) - 1
	for _, e := range t.entries[first:] {
		if uint64(e.Offset) >= end {
			break
		}
		if !e.writable {
			return adscodec.CodeInvalidAccess
		}
	}
	copy(t.mem[offset:], data)
	return adscodec.CodeOK
}

func (t *table) uploadInfo() adscodec.UploadInfo {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return adscodec.UploadInfo{Symbols: uint32(len(t.entries)), SymbolBytes: uint32(len(t.upload))}
}

// uploadBytes returns the encoded symbols. They are only ever appended to, so
// the bytes of the result do not change.
func (t *table) uploadBytes() []byte {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.upload
}

func (t *table) currentVersion() uint8 {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.version
}
