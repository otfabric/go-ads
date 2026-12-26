// SPDX-License-Identifier: MIT

package client

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/otfabric/go-ads/adscodec"
)

// bigType is the data type ID of everything that has no ID of its own, such as a
// structure (ADST_BIGTYPE).
const bigType = 65

// definition is what the bytes of a symbol mean: its entry, and every type in it.
// Two that are equal describe the same bytes, whatever the revisions of the
// programs say.
type definition struct {
	symbol adscodec.Symbol // without what does not describe the bytes
	types  map[string]adscodec.DataType
	gap    string // what the device does not describe; then nothing can be compared
}

// sameBytes says why a subscription to a symbol cannot go on with another
// definition. What is not known counts as a change.
func (d definition) sameBytes(now definition) error {
	was := d.symbol
	switch {
	case was.Type == now.symbol.Type && was.Size == now.symbol.Size && !reflect.DeepEqual(was, now.symbol):
		return fmt.Errorf("%w: the symbol of type %s has another declaration", ErrStaleTypes, was.Type)
	case !reflect.DeepEqual(was, now.symbol):
		return fmt.Errorf("%w: the symbol was %s with %d bytes, and is %s with %d", ErrStaleTypes, was.Type, was.Size, now.symbol.Type, now.symbol.Size)
	case d.gap != "" || now.gap != "":
		return fmt.Errorf("%w: whether type %s is the same is not known: the device does not describe %s", ErrStaleTypes, was.Type, max(d.gap, now.gap))
	case !reflect.DeepEqual(d.types, now.types):
		return fmt.Errorf("%w: type %s has another definition", ErrStaleTypes, was.Type)
	}
	return nil
}

// define reads the definition of a symbol. An elementary type needs no request.
func (d *Device) define(ctx context.Context, s adscodec.Symbol) (definition, error) {
	s.Comment, s.Group, s.Offset = "", 0, 0
	s.Flags &^= adscodec.SymbolFlagPersistent | adscodec.SymbolFlagReadOnly
	def := definition{symbol: s}
	if elementary(s.Type) {
		if s.Flags&adscodec.SymbolFlagAttributes != 0 && s.Attributes == nil && strings.HasPrefix(strings.ToUpper(s.Type), "STRING") {
			def.gap = "its attributes, which can say how the text is encoded"
		}
		return def, nil
	}
	before, err := d.Revision(ctx)
	if err != nil {
		return def, fmt.Errorf("type %s: %w", s.Type, err)
	}
	def.types = map[string]adscodec.DataType{}
	lookup := d.Type
	for todo := []adscodec.DataType{{Type: s.Type, DataType: s.DataType}}; len(todo) > 0 && def.gap == ""; {
		use := todo[0]
		todo = todo[1:]
		key := strings.ToUpper(use.Type)
		if _, known := def.types[key]; known || elementary(use.Type) {
			continue
		}
		if len(def.types) >= d.c.cfg.limits.Types {
			return def, fmt.Errorf("type %s: %w: more than %d types", s.Type, ErrLimit, len(def.types))
		}
		e, err := lookup(ctx, use.Type)
		if code, ok := errors.AsType[adscodec.ReturnCode](err); ok {
			switch code {
			case adscodec.CodeServiceNotSupported, adscodec.CodeInvalidIndexGroup: // no single types: read them all
				table, err := d.typeTable(ctx)
				if err != nil {
					return def, err
				}
				lookup = func(_ context.Context, name string) (adscodec.DataType, error) {
					if e, ok := table.Lookup(name); ok {
						return e, nil
					}
					return adscodec.DataType{}, adscodec.CodeSymbolNotFound
				}
				todo = append(todo, use)
				continue
			case adscodec.CodeSymbolNotFound:
				// A number under a name of its own is described by its ID.
				if use.DataType == bigType || use.DataType == 0 {
					def.gap = "type " + use.Type
				}
				def.types[key] = adscodec.DataType{Name: use.Type, DataType: use.DataType}
				continue
			}
		}
		if err != nil {
			return def, err
		}
		def.gap = undescribed(e)
		def.types[key] = meaning(e)
		todo = append(todo, e)
		todo = append(todo, e.Members...)
	}
	after, err := d.Revision(ctx)
	if err != nil {
		return def, fmt.Errorf("type %s: %w", s.Type, err)
	}
	if before != after {
		return def, fmt.Errorf("type %s: %w: it had %v, and has %v", s.Type, ErrProgramChanged, before, after)
	}
	return def, nil
}

// elementary reports whether the name alone says what the bytes are. No type at all
// is the end of a chain, and what a pointer points to is not in the bytes.
func elementary(typ string) bool {
	upper := strings.ToUpper(typ)
	_, err := adscodec.SizeOf(typ)
	return err == nil || typ == "" || strings.HasPrefix(upper, "POINTER TO ") || strings.HasPrefix(upper, "REFERENCE TO ")
}

// undescribed says what is missing in the entry of a type.
func undescribed(e adscodec.DataType) string {
	unread := func(e *adscodec.DataType) bool {
		return e.Flags&adscodec.TypeFlagAttributes != 0 && e.Attributes == nil || e.Flags&adscodec.TypeFlagEnum != 0 && e.Enum == nil
	}
	opaque := e.DataType == bigType && e.Size > 0 && e.Type == "" && len(e.Members) == 0
	missing := opaque || unread(&e)
	for i := range e.Members {
		missing = missing || unread(&e.Members[i])
	}
	if missing {
		return "all of type " + e.Name
	}
	return ""
}

// meaning leaves out of an entry what says nothing about the bytes.
func meaning(e adscodec.DataType) adscodec.DataType {
	e.Comment, e.Methods = "", nil
	members := make([]adscodec.DataType, len(e.Members))
	for i, m := range e.Members {
		members[i] = meaning(m)
	}
	e.Members = members
	return e
}
