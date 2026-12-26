// SPDX-License-Identifier: MIT

package client

import (
	"errors"
	"testing"

	"github.com/otfabric/go-ads/adscodec"
)

func typeEntry(name, typ string, id, size uint32, members ...adscodec.DataType) adscodec.DataType {
	return adscodec.DataType{Name: name, Type: typ, DataType: id, Size: size, Members: members}
}

// typed is a device that has types and nothing else.
type typed struct {
	types    []adscodec.DataType
	version  func(n int) byte    // of the nth question, from 0; nil: always 1
	noSingle adscodec.ReturnCode // the answer to a question for one type, if not 0
	noTable  bool
	raw      []byte // in place of the entry of a type
}

// serve answers until the connection ends.
func (p typed) serve(d *device) {
	versions := 0
	for {
		h, err := d.Next()
		if err != nil {
			return
		}
		b, _ := d.Body()
		reply := number(uint32(adscodec.CodeSymbolNotFound))
		if r, err := adscodec.ParseReadRequest(b); h.Command == adscodec.CmdRead && err == nil {
			switch r.Group {
			case adscodec.GroupSymbolVersion:
				v := byte(1)
				if p.version != nil {
					v = p.version(versions)
				}
				versions++
				if reply = counted(v); v == 0 {
					reply = codeOnly(adscodec.CodeBusy)
				}
			case adscodec.GroupUploadInfo2, adscodec.GroupTypeUpload:
				var table []byte
				for _, e := range p.types {
					table, _ = e.Append(table)
				}
				if reply = counted(table...); r.Group == adscodec.GroupUploadInfo2 {
					info := adscodec.UploadInfo{Types: uint32(len(p.types)), TypeBytes: uint32(len(table))}
					reply = counted(append(info.Append(nil), make([]byte, 40)...)...)
				}
				if p.noTable {
					reply = codeOnly(adscodec.CodeServiceNotSupported)
				}
			}
		}
		if r, err := adscodec.ParseReadWriteRequest(b); h.Command == adscodec.CmdReadWrite && err == nil && r.Group == adscodec.GroupTypeByName {
			reply = codeOnly(adscodec.CodeSymbolNotFound)
			for _, e := range p.types {
				if e.Name+"\x00" == string(r.Data) {
					one, _ := e.Append(nil)
					reply = counted(one...)
				}
			}
			if p.noSingle != 0 {
				reply = codeOnly(p.noSingle)
			}
			if p.raw != nil {
				reply = counted(p.raw...)
			}
		}
		d.send(answerTo(h), reply)
	}
}

// defined asks a program for the definition of a symbol of type ST_X.
func defined(t *testing.T, p typed, s adscodec.Symbol, opts ...Option) (def definition, err error) {
	t.Helper()
	run(t, opts, func(t *testing.T, c *Client, d *device) {
		done := make(chan struct{})
		go func() { defer close(done); p.serve(d) }()
		def, err = c.Device(plcAddr).define(t.Context(), s)
		_ = c.Close()
		<-done
	})
	return def, err
}

const bigType = 65 // the data type ID of a structure (ADST_BIGTYPE)

var structured = adscodec.Symbol{Name: "Main.x", Type: "ST_X", DataType: bigType, Size: 4}

func outer(members ...adscodec.DataType) []adscodec.DataType {
	return []adscodec.DataType{typeEntry("ST_X", "", bigType, 4, members...)}
}

// Everything that changes what the bytes mean ends a subscription, also deep in the
// type, and also when the device does not tell enough.
func TestDefinition(t *testing.T) {
	number := typeEntry("a", "T_Number", 3, 4)
	base := typed{types: append(outer(number), typeEntry("T_Number", "DINT", 3, 4))}
	enum := func(values ...adscodec.EnumValue) typed {
		e := typeEntry("T_Number", "DINT", 3, 4)
		e.Enum = values
		return typed{types: append(outer(number), e)}
	}
	baseless := typeEntry("T_Number", "", 3, 4)
	baseless.Enum = []adscodec.EnumValue{{Name: "on", Value: int64(1)}}
	named := typed{types: append(outer(number), baseless)}
	list := func(length uint32) typed {
		a := typeEntry("ARRAY", "INT", 2, 4)
		a.Dimensions = []adscodec.Dimension{{Length: length}}
		return typed{types: append(outer(typeEntry("a", "ARRAY", bigType, 4)), a)}
	}
	commented := typeEntry("T_Number", "DINT", 3, 4)
	commented.Comment = "only words"
	for name, c := range map[string]struct {
		was, now typed
		same     bool
	}{
		"the same":                                 {base, base, true},
		"another comment":                          {base, typed{types: append(outer(number), commented)}, true},
		"read as a whole table":                    {base, typed{types: base.types, noSingle: adscodec.CodeServiceNotSupported}, true},
		"another table":                            {base, typed{types: append(outer(number), typeEntry("T_Number", "REAL", 4, 4)), noSingle: adscodec.CodeInvalidIndexGroup}, false},
		"what an alias stands for":                 {base, typed{types: append(outer(number), typeEntry("T_Number", "UDINT", 19, 4))}, false},
		"the names of an enumeration":              {enum(adscodec.EnumValue{Name: "on", Value: int64(1)}), enum(adscodec.EnumValue{Name: "off", Value: int64(1)}), false},
		"the bounds of an array":                   {list(2), list(1), false},
		"a number or enumeration without an entry": {typed{types: outer(number)}, typed{types: outer(number)}, false},
		"an entry with an ID only":                 {typed{types: append(outer(number), typeEntry("T_Number", "", 3, 4))}, typed{types: append(outer(number), typeEntry("T_Number", "", 3, 4))}, false},
		"an entry of itself":                       {typed{types: append(outer(number), typeEntry("T_Number", "T_Number", 3, 4))}, typed{types: append(outer(number), typeEntry("T_Number", "T_Number", 3, 4))}, false},
		"an enumeration without a base type":       {named, named, true},
		"it has an entry now":                      {typed{types: outer(number)}, base, false},
		"a structure without an entry":             {typed{types: outer(typeEntry("a", "ST_Y", bigType, 4))}, typed{types: outer(typeEntry("a", "ST_Y", bigType, 4))}, false},
		"the same, from a whole table":             {typed{types: outer(typeEntry("a", "ST_Y", bigType, 4)), noSingle: adscodec.CodeServiceNotSupported}, base, false},
		"a structure without members":              {typed{types: outer()}, typed{types: outer()}, false},
		"what a pointer points to":                 {typed{types: outer(typeEntry("a", "POINTER TO ST_Y", bigType, 4))}, typed{types: outer(typeEntry("a", "POINTER TO ST_Y", bigType, 4))}, true},
		"a pointer to something else":              {typed{types: outer(typeEntry("a", "POINTER TO ST_Y", bigType, 4))}, typed{types: outer(typeEntry("a", "POINTER TO ST_Z", bigType, 4))}, false},
	} {
		t.Run(name, func(t *testing.T) {
			was, err := defined(t, c.was, structured)
			if err != nil {
				t.Fatal(err)
			}
			now, err := defined(t, c.now, structured)
			if err != nil {
				t.Fatal(err)
			}
			if err := was.sameBytes(now); c.same != (err == nil) || err != nil && !errors.Is(err, ErrStaleTypes) {
				t.Error(err)
			}
		})
	}
}

func TestDefinitionOfSymbol(t *testing.T) {
	text := adscodec.Symbol{Name: "Main.s", Type: "STRING(7)", DataType: 30, Size: 8, Flags: adscodec.SymbolFlagAttributes}
	utf8, latin := text, text
	utf8.Attributes = []adscodec.Attribute{{Name: "TcEncoding", Value: "UTF-8"}}
	latin.Attributes = []adscodec.Attribute{}
	moved := utf8
	moved.Offset, moved.Comment, moved.Flags = 100, "x", moved.Flags|adscodec.SymbolFlagPersistent
	for name, c := range map[string]struct {
		was, now adscodec.Symbol
		same     bool
	}{
		"moved":            {utf8, moved, true},
		"another encoding": {utf8, latin, false},
		"not known":        {text, text, false},
	} {
		was, err := defined(t, typed{}, c.was)
		now, err2 := defined(t, typed{}, c.now)
		if errors.Join(err, err2) != nil {
			t.Fatal(err, err2)
		}
		if err := was.sameBytes(now); c.same != (err == nil) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestDefinitionFails(t *testing.T) {
	deep := typed{types: append(outer(typeEntry("a", "ST_Y", bigType, 4)), typeEntry("ST_Y", "", bigType, 4, typeEntry("b", "DINT", 3, 4)))}
	at := func(n int, v byte) typed {
		return typed{types: deep.types, version: func(i int) byte {
			if i >= n {
				return v
			}
			return 1
		}}
	}
	for name, c := range map[string]struct {
		p    typed
		opts []Option
		want error
	}{
		"no revision":               {at(0, 0), nil, adscodec.CodeBusy},
		"no revision at the end":    {at(2, 0), nil, adscodec.CodeBusy},
		"another program meanwhile": {at(2, 2), nil, ErrProgramChanged},
		"too many types":            {deep, []Option{WithLimits(Limits{Types: 1})}, ErrLimit},
		"no table either":           {typed{types: deep.types, noSingle: adscodec.CodeServiceNotSupported, noTable: true}, nil, adscodec.CodeServiceNotSupported},
		"busy":                      {typed{types: deep.types, noSingle: adscodec.CodeBusy}, nil, adscodec.CodeBusy},
		"malformed":                 {typed{raw: []byte{1, 2, 3}}, nil, ErrInvalidAnswer},
	} {
		if _, err := defined(t, c.p, structured, c.opts...); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// To ask again would give the same, so a subscription that had one ends.
	run(t, nil, func(t *testing.T, c *Client, d *device) {
		done := make(chan struct{})
		go func() { defer close(done); typed{raw: []byte{1, 2, 3}}.serve(d) }()
		u := &SessionSubscription{first: &definition{}}
		if err := u.same(t.Context(), c.Device(plcAddr), structured); !errors.Is(err, ErrStaleTypes) || !errors.Is(err, ErrInvalidAnswer) {
			t.Error(err)
		}
		_ = c.Close()
		<-done
	})
}
