// SPDX-License-Identifier: MIT

package server

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/otfabric/go-ads/adscodec"
)

// maxMemberName bounds the work for a name with many dots.
const maxMemberName = 4096

// member finds a part of a symbol by its name: "Main.motors[1].speed", or
// "Main.grid[0,2]" with two dimensions. Clients ask for parts by name; those of
// Beckhoff's .NET packages read a structure that way.
//
// A member that is a bit, or has no bytes in its structure, is not found.
func (t *table) member(name string) (entry, bool) {
	if len(name) > maxMemberName {
		return entry{}, false
	}
	// The name of a symbol has dots too: the longest one that exists wins.
	for end := len(name) - 1; end > 0; end-- {
		if name[end] != '.' && name[end] != '[' {
			continue
		}
		if i, ok := t.byName[strings.ToLower(name[:end])]; ok {
			return t.walk(t.entries[i], name[end:])
		}
	}
	return entry{}, false
}

func (t *table) walk(e entry, path string) (entry, bool) {
	item := adscodec.DataType{Type: e.Type}
	e.Flags |= t.types.AddressFlags(item)
	for path != "" {
		typ, ok := t.types.Composed(item)
		if !ok {
			return entry{}, false
		}
		var part adscodec.DataType
		var name string
		switch path[0] {
		case '[':
			var indices string
			if indices, path, ok = strings.Cut(path[1:], "]"); !ok {
				return entry{}, false
			}
			part, name, ok = element(typ, indices)
		case '.':
			path = path[1:]
			n := strings.IndexAny(path, ".[")
			if n < 0 {
				n = len(path)
			}
			part, ok = memberOf(typ, path[:n])
			name, path = "."+part.Name, path[n:]
		default:
			return entry{}, false
		}
		if !ok || len(e.Name)+len(name) > math.MaxUint16 || uint64(part.Offset)+uint64(part.Size) > uint64(e.Size) {
			return entry{}, false
		}
		item = part
		e.Flags |= t.types.AddressFlags(item) // also for what is inside
		if name[0] == '.' {                   // an element has the attributes of its array
			e.Attributes = nil
		}
		e.Attributes = slices.Concat(e.Attributes, part.Attributes)
		e.Name += name
		e.Type, e.Comment, e.DataType = part.Type, part.Comment, part.DataType
		e.Offset, e.Size = e.Offset+part.Offset, part.Size
	}
	return e, true
}

func memberOf(typ adscodec.DataType, name string) (adscodec.DataType, bool) {
	if len(typ.Dimensions) > 0 {
		return typ, false
	}
	for _, m := range typ.Members {
		if strings.EqualFold(m.Name, name) {
			return m, m.Offset != adscodec.OffsetNone && m.Size > 0 && m.Flags&(adscodec.TypeFlagBitValues|adscodec.TypeFlagStatic|adscodec.TypeFlagProperty) == 0
		}
	}
	return typ, false
}

func element(typ adscodec.DataType, indices string) (adscodec.DataType, string, bool) {
	list := strings.Split(indices, ",")
	if len(list) != len(typ.Dimensions) {
		return typ, "", false
	}
	at, count := uint64(0), uint64(1)
	for i, d := range typ.Dimensions {
		n, err := strconv.ParseInt(list[i], 10, 32)
		if strconv.FormatInt(n, 10) != list[i] {
			return typ, "", false // such as 007 or +7
		}
		if n -= int64(d.Lower); err != nil || n < 0 || n >= int64(d.Length) {
			return typ, "", false
		}
		at, count = at*uint64(d.Length)+uint64(n), count*uint64(d.Length)
		if count > uint64(typ.Size) {
			return typ, "", false
		}
	}
	size := uint64(typ.Size) / count
	return adscodec.DataType{Type: typ.Type, DataType: typ.DataType, Attributes: typ.Attributes, Offset: uint32(at * size), Size: uint32(size)}, "[" + indices + "]", true
}
