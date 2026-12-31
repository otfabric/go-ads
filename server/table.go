// SPDX-License-Identifier: MIT

package server

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/otfabric/go-ads/adscodec"
)

// SymbolGroup is the index group of the symbols. They follow each other from
// offset 0, in the order they were added. A single bit has its address in the group
// [adscodec.GroupMemoryBit].
const SymbolGroup = adscodec.GroupMemory

// Symbol is a variable of the device.
type Symbol struct {
	Name    string // such as "Main.counter"; not case-sensitive for clients
	Type    string // such as "INT" or "STRING(80)", or one of [Server.AddTypes]
	Comment string
	// Size in bytes. It may be 0 for the types [adscodec.SizeOf] knows and
	// those of [Server.AddTypes].
	Size int
	// Writable lets clients write the symbol, by name and by address.
	Writable bool
	// Refusal is the return code for a write to a symbol that is not writable, such as
	// [adscodec.CodeAccessDenied] for a variable that the program protects. It is
	// [adscodec.CodeInvalidAccess] when 0. Only an error of a device (0x701 to 0x73F)
	// that [adscodec.ReturnCode.Documented] knows is taken, and none with Writable.
	Refusal adscodec.ReturnCode
	// Persistent tells clients that the value outlives a restart. The server only says so.
	Persistent bool
	// Flags are what else clients are told: the task context of [adscodec.SymbolFlagsContext],
	// [adscodec.SymbolFlagStatic] and [adscodec.SymbolFlagInitOnReset]. Others are refused,
	// because they follow from the type and the fields above. A client can subscribe "in the
	// context" of that number.
	Flags uint32
	// Attributes of the declaration, such as TcEncoding. Clients read them with the
	// symbol; the server does nothing with them.
	Attributes []adscodec.Attribute
	// Data is the first value; zeros when nil.
	Data []byte
}

// supplied is a symbol whose value the application gives.
type supplied struct {
	entry        entry
	read, change Handler
}

// application returns the symbol of the application with a name in lower case, or nil.
func (t *table) application(lower string) *supplied {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.supplied[lower]
}

// applicationNamed is application for a name as a request has it. One that is longer than
// those of all these symbols is not decoded.
func (t *table) applicationNamed(raw []byte) *supplied {
	w, ok := t.wireName(raw)
	if !ok || w.characters > t.longestNames().supplied {
		return nil
	}
	return t.application(strings.ToLower(w.decode()))
}

// maxMemory is how many bytes the symbols can have: each bit of them has an offset.
const maxMemory = math.MaxUint32 / 8

// table holds the symbols and their memory.
type table struct {
	// together is held by a sum and by the samples of one moment, and exclusively by
	// SetValues: they see all of its values or none. It is locked before mu, once in a
	// goroutine, and never while a handler or other code of the application runs.
	together sync.RWMutex
	mu       sync.RWMutex
	probe    func(where string)   // see host.at; nil in a table without a server
	frame    int                  // the limit of the server or its router
	areas    [len(areaKinds)]area // the first is that of the symbols, and not used
	noMemory atomic.Bool          // clients see no %M, because an NC has its index groups
	utf8     bool                 // every STRING is
	page     adscodec.CodePage
	version  uint8
	// questions are the writes of clients that the application is asked about.
	questions map[*question]struct{}
	*plc      // what [Server.Restart] and [Server.OnlineChange] replace
}

// plc is the program of a PLC: the symbols, the types and the values of a table. A region, and with it a
// handle and a subscription, belongs to one program. When that was replaced it is never
// written again, so a request that began before reads what was there then.
type plc struct {
	symbols
	byName   map[string]int  // lower case
	names    names           // the keys of byName, for the symbol that a name begins with
	begins   map[string]bool // what the names of symbols begin with; see beginsLocked
	parts    map[int][]int   // the symbols with their bytes in another one, by its index
	mem      []byte
	streams  map[string]*stream   // of each VARIANT; by its name in lower case
	supplied map[string]*supplied // symbols of the application; by name in lower case
	// unreadable is what SetUnreadable said, in the order of the memory and without overlap.
	unreadable []unreadable
	longest    lengths

	types      *adscodec.Types
	shapes     shapes // of types: see setTypes
	typeUpload []byte // the entries of the application
	// implied are entries for the elementary types that symbols and types name and the
	// application has not described, and typeServed is typeUpload with these behind it.
	implied    []adscodec.DataType
	typeServed []byte
	methods    map[methodKey]method // with a handler
	points     bool                 // SetPointer was called
	targets    map[string]string    // what it set, by the name in lower case
}

// symbols is what grows with each symbol, at the end only.
type symbols struct {
	entries []entry
	owners  []int // the entries with bytes of their own, in the order of their offsets
	upload  []byte
}

type entry struct {
	adscodec.Symbol
	writable  bool
	refusal   adscodec.ReturnCode // for a write when it is not writable
	whole     int                 // the entry that it is a part of, or less than 0
	inherited uint32              // flags for being a part
	of        *plc                // of an entry that was looked up
}

// region returns where the bytes of the symbol are.
func (e *entry) region() region {
	if e.Group == adscodec.GroupMemoryBit {
		return region{offset: e.Offset / 8, size: 1, mask: 1 << (e.Offset % 8), of: e.of}
	}
	return region{offset: e.Offset, size: e.Size, of: e.of}
}

// reserved are the characters that no name may have: one ends a name on the
// wire, the other separates a method from its instance.
const reserved = "#\x00"

// AddSymbol adds a symbol. It may be called while the server runs. A name with
// "#" is refused: that is for methods.
//
// A symbol whose name is a part of another one, such as "Main.motor.speed" next to
// "Main.motor", has its bytes there, as in a PLC: a write to one of them changes both. Its
// type and size have to be those of the member or element, and Data replaces these bytes. It
// is refused when the type of the other one has no such part or is not described. A static
// member, a property, and what is behind a pointer have bytes of their own. The whole has to
// come first, or both at once with [Server.AddSymbols].
//
// The innermost symbol says whether clients can write a byte: a read-only member stops a
// write to its structure as a whole.
func (s *Server) AddSymbol(sym Symbol) error {
	t := &s.table
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := t.addLocked([]Symbol{sym}); err != nil {
		return err
	}
	t.version++
	return nil
}

// AddSymbols adds the symbols of a description, such as those of a module of
// package tmc or of the symbol table of another device, after their types with
// [Server.AddTypes]. All are added, or none. It takes the name, type, size, comment
// and attributes, and from the flags whether a symbol is persistent. The addresses are
// those of this server, and the values are zeros: File.StartValues of package tmc has those
// of a project, for [Server.SetValues]. A symbol without a size is refused. A
// .tmc file can have one, for a variable of a structure without members: leave it out.
//
// A symbol that is a part of another one has its bytes there, in any order of the list: see
// [Server.AddSymbol]. The names and types say so, and not the addresses in the description:
// two variables that share an address for another reason, such as AT, do not share it here.
//
// writable lets clients write the symbols that are not read-only in the description. A
// .tmc file does not say which are.
func (s *Server) AddSymbols(list []adscodec.Symbol, writable bool) error {
	t := &s.table
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := t.addListLocked(list, writable); err != nil {
		return err
	}
	if len(list) != 0 {
		t.version++
	}
	return nil
}

func (t *table) addListLocked(list []adscodec.Symbol, writable bool) error {
	all := make([]Symbol, len(list))
	for i, v := range list {
		all[i] = Symbol{Name: v.Name, Type: v.Type, Comment: v.Comment, Size: int(v.Size), Attributes: v.Attributes,
			Writable: writable && v.Flags&adscodec.SymbolFlagReadOnly == 0, Persistent: v.Flags&adscodec.SymbolFlagPersistent != 0, Flags: v.Flags & toldFlags}
	}
	return t.addLocked(all)
}

// entry checks a symbol, and returns it without its address.
func (t *table) entry(sym Symbol) (entry, error) {
	size, id, flags, err := describe(t.types, sym.Type)
	switch {
	case sym.Name == "" || strings.ContainsAny(sym.Name, reserved):
		return entry{}, errors.New("invalid name")
	case len(sym.Name) > MaxNameLength || len(sym.Type) > MaxNameLength:
		return entry{}, fmt.Errorf("a name of more than %d bytes", MaxNameLength)
	case strings.ContainsRune(sym.Type, 0):
		return entry{}, errors.New("invalid type name") // a name ends with a zero on the wire
	case err == nil && sym.Size != 0 && sym.Size != size:
		return entry{}, fmt.Errorf("size %d, but %s has %d", sym.Size, sym.Type, size)
	case err != nil:
		size = sym.Size
	}
	if size <= 0 || size > t.frame/2 {
		return entry{}, fmt.Errorf("size %d", size)
	}
	if sym.Data != nil && len(sym.Data) != size {
		return entry{}, fmt.Errorf("%d bytes of data, want %d", len(sym.Data), size)
	}
	if sym.Flags&^toldFlags != 0 {
		return entry{}, fmt.Errorf("the flags %#x are not for the application", sym.Flags&^toldFlags)
	}
	refusal := adscodec.CodeInvalidAccess
	if sym.Refusal != 0 {
		if sym.Writable || !deviceError(sym.Refusal) {
			return entry{}, fmt.Errorf("the refusal %#x: want a documented error of a device, for a symbol that is not writable", uint32(sym.Refusal))
		}
		refusal = sym.Refusal
	}
	flags |= sym.Flags
	if !sym.Writable {
		flags |= adscodec.SymbolFlagReadOnly
	}
	if sym.Persistent {
		flags |= adscodec.SymbolFlagPersistent
	}
	return entry{Symbol: adscodec.Symbol{Name: sym.Name, Type: sym.Type, Comment: sym.Comment, Group: SymbolGroup, Size: count32(size), DataType: id, Flags: flags, Attributes: slices.Clone(sym.Attributes)}, writable: sym.Writable, refusal: refusal, whole: -1}, nil
}

const (
	// toldFlags are those of [Symbol].Flags.
	toldFlags = adscodec.SymbolFlagsContext | adscodec.SymbolFlagStatic | adscodec.SymbolFlagInitOnReset
	// declaredFlags do not come from the type.
	declaredFlags = toldFlags | adscodec.SymbolFlagReadOnly | adscodec.SymbolFlagPersistent
)

// contextOf returns the task context of the symbol with the bytes at r, or 0.
func (t *table) contextOf(r region) int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	i, found := slices.BinarySearchFunc(t.owners, r.offset, func(i int, at uint32) int { return cmp.Compare(t.entries[i].Offset, at) })
	if !found {
		i--
	}
	if r.area != 0 || i < 0 {
		return 0
	}
	return t.entries[t.owners[i]].Context()
}

// describe returns what a symbol says about its type. Clients that do not read
// the type table have nothing else to go by.
func describe(types *adscodec.Types, typ string) (size int, id, flags uint32, err error) {
	size, err = types.SizeOf(typ)
	if err != nil && strings.EqualFold(typ, "BIT") {
		// A variable at an address such as %MX1.0. No type table has the type, and
		// adscodec.Types.TypeOf takes it for a BOOL because of the ID.
		return 1, 33, adscodec.SymbolFlagBitValue, nil
	}
	return size, typeID(types, typ), types.AddressFlags(adscodec.DataType{Type: typ}), err
}

// idOther is the data type ID of a type without one of its own (ADST_BIGTYPE).
const idOther = 65

// typeID returns the data type ID of a symbol with a type. An array has that of
// its elements, as in the symbol tables of TwinCAT: see docs/STANDARDS.md.
func typeID(types *adscodec.Types, typ string) uint32 {
	for range maxArrayDepth {
		if id, err := adscodec.DataTypeID(typ); err == nil {
			return id
		}
		e, ok := types.Lookup(typ)
		if !ok {
			break
		}
		if len(e.Dimensions) == 0 {
			if e.DataType != 0 {
				return e.DataType
			}
			break
		}
		typ = e.Type
	}
	return idOther
}

// maxArrayDepth is how many arrays of arrays typeID follows. A type table has
// no type that contains itself, and none as deep as this.
const maxArrayDepth = 64

// impliedTypes returns an entry for each elementary type that a symbol, or an entry
// of the type table, names and that the table does not describe, in the order of
// their names, and the type table with them. A TwinCAT device lists these types, and
// so does Beckhoff's .NET server: see docs/STANDARDS.md. upload has the entries of
// types, and more are types of symbols that are not in entries.
func (t *table) impliedTypes(types *adscodec.Types, upload []byte, entries []entry, more ...string) ([]adscodec.DataType, []byte, error) {
	found := map[string]adscodec.DataType{}
	add := func(typ string) {
		name := strings.ToUpper(strings.TrimSpace(typ))
		if _, ok := found[name]; ok || name == "" {
			return
		}
		id, err := adscodec.DataTypeID(name)
		if _, described := types.Lookup(name); err != nil || described {
			return
		}
		size, _ := adscodec.SizeOf(name) // it has an ID, so it has a size
		found[name] = adscodec.DataType{Name: name, DataType: id, Size: count32(size), Flags: adscodec.TypeFlagDataType}
	}
	for _, e := range entries {
		add(e.Type)
	}
	for _, v := range t.supplied {
		add(v.entry.Type)
	}
	for _, typ := range more {
		add(typ)
	}
	for _, e := range types.List() {
		add(e.Type)
		for _, m := range e.Members {
			add(m.Type)
		}
		for _, m := range e.Methods {
			add(m.ReturnType)
			for _, p := range m.Parameters {
				add(p.Type)
			}
		}
	}
	list := make([]adscodec.DataType, 0, len(found))
	for _, name := range slices.Sorted(maps.Keys(found)) {
		list = append(list, found[name])
	}
	served := slices.Clip(upload)
	for _, e := range list {
		served, _ = t.page.AppendDataType(served, e) // a name of capitals and digits, and no more
	}
	if len(served) > t.frame/2 {
		return nil, nil, errors.New("the type table is too large for a frame")
	}
	return list, served, nil
}

// symbolsHoldLocked reports a symbol that says something else about its type than
// the type table does.
func (t *table) symbolsHoldLocked() error {
	all := slices.Clone(t.entries)
	for _, v := range t.supplied {
		all = append(all, v.entry)
	}
	for _, e := range all {
		size, id, flags, err := describe(t.types, e.Type)
		if err != nil {
			size = int(e.Size) // the table does not describe the type
		}
		if int64(size) != int64(e.Size) || id != e.DataType || flags|e.inherited != e.Flags&^declaredFlags|e.inherited {
			return fmt.Errorf("it changes the type %s of the symbol %s: add types before their symbols", e.Type, e.Name)
		}
	}
	return nil
}

// AddTypes adds entries to the type table, for symbols with structures, arrays
// and enumerations. Offsets and sizes are the caller's: the server checks only
// that members are in their type, that no type contains itself, that an elementary
// type is not described as another one, and that no two methods of a type have the
// same name. It may be called while the server runs; a type cannot be changed.
//
// Clients see an entry for each elementary type and string that a symbol or a type
// names too, as a TwinCAT 3 device lists them: the server makes these, with the
// name, the data type ID and the size. An entry here with such a name takes the
// place of that one.
//
// Add the types before their symbols. A type is refused when a symbol that exists
// already would get another size, data type or flag with it: clients may have read
// that symbol. The same holds for a type that would change or contradict the
// values of a method with a handler.
func (s *Server) AddTypes(types ...adscodec.DataType) error {
	t := &s.table
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := t.addTypesLocked(types); err != nil {
		return err
	}
	t.version++
	return nil
}

func (t *table) addTypesLocked(types []adscodec.DataType) error {
	upload := t.typeUpload
	for _, e := range types {
		fail := func(format string, args ...any) error {
			return fmt.Errorf("%w %q: %s", ErrType, e.Name, fmt.Sprintf(format, args...))
		}
		if e.Name == "" || strings.ContainsRune(e.Name, 0) || strings.ContainsRune(e.Type, 0) {
			return fail("invalid name")
		}
		if len(e.Name) > MaxNameLength || len(e.Type) > MaxNameLength || slices.ContainsFunc(e.Members, func(m adscodec.DataType) bool { return len(m.Name) > MaxNameLength || len(m.Type) > MaxNameLength }) {
			return fmt.Errorf("%w: a name of more than %d bytes", ErrType, MaxNameLength)
		}
		methods := map[string]bool{}
		for _, m := range e.Methods {
			if _, err := adscodec.MethodAddress("instance", m.Name); err != nil {
				return fail("%v", err)
			}
			if key := strings.ToUpper(m.Name); methods[key] {
				return fail("two methods %s", m.Name)
			} else {
				methods[key] = true
			}
		}
		for _, m := range e.Members {
			if strings.ContainsAny(m.Name, reserved) || strings.ContainsRune(m.Type, 0) {
				return fail("the member %q has an invalid name or type", m.Name)
			}
			size := uint64(e.Size)
			if m.Flags&adscodec.TypeFlagBitValues != 0 {
				size *= 8
			}
			if m.Offset != adscodec.OffsetNone && uint64(m.Offset)+uint64(m.Size) > size {
				return fail("%s ends after its %d bytes", m.Name, e.Size)
			}
		}
		var err error
		if upload, err = t.page.AppendDataType(upload, e); err != nil {
			return fmt.Errorf("%w %q: %w", ErrType, e.Name, err)
		}
	}
	if len(upload) > t.frame/2 {
		return fmt.Errorf("%w: the type table is too large for a frame", ErrType)
	}
	list, err := t.page.ParseDataTypes(upload, count32(len(t.types.List())+len(types)))
	if err != nil {
		return fmt.Errorf("%w: %w", ErrType, err)
	}
	names := map[string]bool{}
	for _, e := range list {
		key := strings.ToLower(e.Name)
		if names[key] {
			return fmt.Errorf("%w %q: exists", ErrType, e.Name)
		}
		names[key] = true
	}
	all, err := adscodec.NewTypes(list, adscodec.TypeLimits{})
	if err != nil {
		return fmt.Errorf("%w: %w", ErrType, err)
	}
	if err := all.CheckElementary(); err != nil {
		return fmt.Errorf("%w: %w", ErrType, err)
	}
	if t.utf8 {
		all = all.WithUTF8Strings()
	}
	implied, served, err := t.impliedTypes(all, upload, t.entries)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrType, err)
	}
	before := t.types
	t.setTypes(all)
	err = t.symbolsHoldLocked()
	if err == nil {
		err = t.methodsHoldLocked()
	}
	if err != nil {
		t.setTypes(before)
		return fmt.Errorf("%w: %w", ErrType, err)
	}
	t.typeUpload, t.implied, t.typeServed = upload, implied, served
	return nil
}

// Lookup returns what clients are told about a symbol, or about a part of one such as
// "Main.motors[1].speed". It does not find a symbol of [Server.HandleSymbol].
func (s *Server) Lookup(name string) (adscodec.Symbol, bool) {
	e, ok := s.table.find(name)
	e.Attributes = slices.Clone(e.Attributes)
	return e.Symbol, ok
}

// Types returns the types of [Server.AddTypes] as they are now.
func (s *Server) Types() *adscodec.Types {
	s.table.mu.RLock()
	defer s.table.mu.RUnlock()
	return s.table.types
}

// Value returns a copy of the bytes of a symbol, or of a part of one, such as
// "Main.motors[1].speed". A bit is a byte with 0 or 1.
func (s *Server) Value(name string) ([]byte, error) {
	e, ok := s.table.find(name)
	if !ok {
		return nil, fmt.Errorf("%w %q: not found", ErrSymbol, name)
	}
	return s.table.appendTo(nil, e.region()), nil
}

// SetValue sets the bytes of a symbol or of a part of one, Writable or not.
// Subscribed clients get the change with their next cycle.
func (s *Server) SetValue(name string, data []byte) error {
	s.table.mu.Lock()
	defer s.table.mu.Unlock()
	return s.table.setValuesLocked([]Value{{name, data}})
}

// Value is the name of a symbol, or of a part of one, with its bytes.
type Value struct {
	Name string
	Data []byte
}

// SetValues sets several values as [Server.SetValue] does, all of them or none. No client
// sees a part of them: a read, a sum of reads and the samples of one moment have either the
// values before or those after. A sum with an index group, method or symbol of the
// application is no such moment, because handlers run in it. Where two values share bytes,
// the later one counts.
func (s *Server) SetValues(values ...Value) error {
	t := &s.table
	t.together.Lock()
	defer t.together.Unlock()
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.setValuesLocked(values)
}

func (t *table) setValuesLocked(values []Value) error {
	to := make([]region, len(values))
	for i, v := range values {
		e, ok := t.findLocked(v.Name)
		if !ok {
			return fmt.Errorf("%w %q: not found", ErrSymbol, v.Name)
		}
		if uint64(len(v.Data)) != uint64(e.Size) {
			return fmt.Errorf("%w %q: %d bytes, want %d", ErrSymbol, v.Name, len(v.Data), e.Size)
		}
		to[i] = e.region()
	}
	for i, v := range values {
		t.giveLocked(to[i], v.Data)
	}
	return nil
}

func (t *table) find(name string) (entry, bool) {
	return t.findNamed(named{name, strings.ToLower(name)})
}

func (t *table) findNamed(a named) (entry, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if t.probe != nil {
		t.probe("table")
	}
	return t.findNamedLocked(a)
}

func (t *table) findLocked(name string) (entry, bool) {
	return t.findNamedLocked(named{name, strings.ToLower(name)})
}

func (t *table) findNamedLocked(a named) (entry, bool) {
	e, ok := t.lookUp(a)
	if ok {
		e.of = t.plc
	}
	return e, ok
}

func (t *table) lookUp(a named) (entry, bool) {
	i, ok := t.byName[a.lower]
	// The small letters are looked up from here on, so that no piece is made of them again.
	// They name the same, but for one character: the small letter of the capital I with a
	// dot is an i for a symbol, and another name for a member.
	name := a.lower
	if strings.ContainsRune(a.name, '\u0130') {
		name = a.name
	}
	if t.points && (!ok || t.shapeOf(t.entries[i].Type).reference) {
		// Without a pointer on the way, it is the part that member finds, by the same
		// steps: the name is not gone over twice.
		if e, followed, found := t.follow(name); followed || !ok {
			return e, found
		}
	}
	if ok {
		return t.entries[i], true
	}
	return t.member(name)
}

// write is the only way a client changes the memory: every path ends here. All
// symbols the bytes touch must be writable, or nothing is written. r exists, and data has
// at most its size. q is the question that the application has answered, or nil: what it has
// set itself since then stays.
func (t *table) write(r region, data []byte, q *question) adscodec.ReturnCode {
	t.mu.Lock()
	defer t.mu.Unlock()
	r, code := t.takes(r, data)
	if code != adscodec.CodeOK {
		return code
	}
	var given [][]byte
	if q != nil {
		for _, g := range q.given {
			given = append(given, t.appendLocked(nil, g))
		}
	}
	t.setLocked(r, data)
	for i, value := range given {
		t.setLocked(q.given[i], value)
	}
	return adscodec.CodeOK
}

// takes returns CodeOK when a client may write data to a region, which then has its size.
func (t *table) takes(r region, data []byte) (region, adscodec.ReturnCode) {
	switch {
	case len(data) == 0:
		return r, adscodec.CodeInvalidSize
	case r.area != 0:
		if !t.areas[r.area].writable {
			return r, adscodec.CodeInvalidAccess
		}
		return r, adscodec.CodeOK
	case r.of != t.plc: // it was looked up before the program was replaced
		return r, adscodec.CodeSymbolVersionInvalid
	}
	r.size = count32(len(data))
	return r, t.mayWrite(r)
}

// ownersFrom returns the entries with bytes of their own from the first one that has a byte
// of the region. These entries follow each other without a gap.
func (t *table) ownersFrom(r region) []int {
	first := sort.Search(len(t.owners), func(i int) bool { return t.entries[t.owners[i]].Offset > r.offset }) - 1
	return t.owners[max(first, 0):] // an owner is at offset 0 whenever there is one
}

// mayWrite returns CodeOK when clients may write to a region of the symbols, and
// otherwise the code of the first symbol there that refuses it.
func (t *table) mayWrite(r region) adscodec.ReturnCode {
	from, to := r.span()
	for _, i := range t.ownersFrom(r) {
		a, b := t.entries[i].bits()
		if a >= to {
			break
		}
		if code := t.writable(i, max(a, from), min(b, to)); code != adscodec.CodeOK {
			return code
		}
	}
	return adscodec.CodeOK
}

func (t *table) uploadInfo() adscodec.UploadInfo {
	t.mu.RLock()
	defer t.mu.RUnlock()
	flags := uint32(0)
	if t.utf8 {
		flags = adscodec.UploadFlagUTF8Strings
	}
	return adscodec.UploadInfo{CodePage: t.page, Flags: flags, Symbols: count32(len(t.entries)), SymbolBytes: count32(len(t.upload)),
		Types: count32(len(t.types.List()) + len(t.implied)), TypeBytes: count32(len(t.typeServed))}
}

// uploadBytes returns the encoded symbols. They are only ever appended to, so
// the bytes of the result do not change.
func (t *table) uploadBytes() []byte {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.upload
}

// typeBytes returns the encoded types; they do not change.
func (t *table) typeBytes() []byte {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.typeServed
}

// typeByName returns the entry of a type: one of the application, or one of the
// elementary types that the table lists.
func (t *table) typeByName(name string) (adscodec.DataType, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if e, ok := t.types.Lookup(name); ok {
		return e, true
	}
	name = strings.ToUpper(strings.TrimSpace(name))
	i, ok := slices.BinarySearchFunc(t.implied, name, func(e adscodec.DataType, name string) int { return strings.Compare(e.Name, name) })
	if !ok {
		return adscodec.DataType{}, false
	}
	return t.implied[i], true
}

func (t *table) currentVersion() uint8 {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.version
}
