// SPDX-License-Identifier: MIT

// Package interop tests this module against the independent implementations of
// otfabric/ads-interop, in containers. The tests have the build tag interop.
package interop

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
)

// Fixture is the device that every server of a test plays: what the
// reference images print with print-fixture.
type Fixture struct {
	NetID         string `json:"netId"`
	Port          uint16 `json:"adsPort"`
	DeviceName    string `json:"deviceName"`
	DeviceVersion struct {
		Major uint8  `json:"major"`
		Minor uint8  `json:"minor"`
		Build uint16 `json:"build"`
	} `json:"deviceVersion"`
	ADSState    uint16   `json:"adsState"`
	DeviceState uint16   `json:"deviceState"`
	Symbols     []Symbol `json:"symbols"`
	Types       []Type   `json:"types"`

	// DataTypes describes the types of the symbols, and Table converts them.
	DataTypes []adscodec.DataType `json:"-"`
	Table     *adscodec.Types     `json:"-"`
	values    *adscodec.Types     // the same without methods, which encodes function blocks too
}

// Symbol is a symbol of a [Fixture]. The value is what
// [adscodec.Types.Decode] gives for it.
type Symbol struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Value any    `json:"value"`
	JSON  string `json:"-"`
}

// Type is a type that the fixture declares.
type Type struct {
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	Base    string `json:"base"`
	Members []struct {
		Name string `json:"name"`
		Type string `json:"type"`
	} `json:"members"`
	Values  map[string]json.Number `json:"values"`
	Methods []Method               `json:"methods"`
}

// Method is a method of a function block of the fixture.
type Method struct {
	Name       string `json:"name"`
	Returns    string `json:"returns"`
	Parameters []struct {
		Name      string `json:"name"`
		Type      string `json:"type"`
		Direction string `json:"direction"`
	} `json:"parameters"`
	Calls []Call `json:"calls"`
}

// Call is a call of a [Method] with the answer to it. The values are what
// [adscodec.MethodCodec] gives for them.
type Call struct {
	Arguments   map[string]any `json:"arguments"`
	ReturnValue any            `json:"returnValue"`
	Outputs     map[string]any `json:"outputs"`

	ArgumentsJSON, ResultJSON string `json:"-"`
	Input                     []byte `json:"-"` // the encoded arguments
}

// ParseFixture reads a fixture.
func ParseFixture(b []byte) (Fixture, error) {
	var f Fixture
	d := json.NewDecoder(strings.NewReader(string(b)))
	d.UseNumber()
	if err := d.Decode(&f); err != nil {
		return f, err
	}
	if err := f.describe(); err != nil {
		return f, err
	}
	for i := range f.Symbols {
		s := &f.Symbols[i]
		text, err := json.Marshal(s.Value)
		if err != nil {
			return f, err
		}
		s.JSON = string(text)
		data, err := f.values.Encode(s.Type, plain(s.Value))
		if err != nil {
			return f, fmt.Errorf("%s: %w", s.Name, err)
		}
		if s.Value, err = f.Table.Decode(s.Type, data); err != nil {
			return f, fmt.Errorf("%s: %w", s.Name, err)
		}
	}
	for _, t := range f.Types {
		for _, m := range t.Methods {
			codec, err := f.Codec(t.Name, m.Name)
			if err != nil {
				return f, err
			}
			for i := range m.Calls {
				if err := m.Calls[i].convert(codec); err != nil {
					return f, fmt.Errorf("%s: %w", m.Name, err)
				}
			}
		}
	}
	return f, nil
}

// Codec returns the conversion of a method of the fixture.
func (f Fixture) Codec(typ, method string) (*adscodec.MethodCodec, error) {
	m, err := f.Table.Method(typ, method)
	if err != nil {
		return nil, err
	}
	return f.Table.MethodCodec(m)
}

func (c *Call) convert(codec *adscodec.MethodCodec) error {
	arguments, err1 := json.Marshal(c.Arguments)
	result, err2 := json.Marshal(map[string]any{"returnValue": c.ReturnValue, "outputs": c.Outputs})
	if err := errors.Join(err1, err2); err != nil {
		return err
	}
	c.ArgumentsJSON, c.ResultJSON = string(arguments), string(result)
	plain(c.Arguments)
	plain(c.Outputs)
	var err error
	if c.Input, err = codec.EncodeInputs(c.Arguments); err != nil {
		return err
	}
	b, err := codec.EncodeResult(plain(c.ReturnValue), c.Outputs)
	if err != nil {
		return err
	}
	c.ReturnValue, c.Outputs, err = codec.DecodeResult(b)
	return err
}

var arrayName = regexp.MustCompile(`^ARRAY \[(-?\d+)\.\.(-?\d+)\] OF (.+)$`)

// describe makes the type table: a structure aligns its members to their size,
// as TwinCAT 3 does.
func (f *Fixture) describe() error {
	size := func(name string) (n, id uint32, err error) {
		if v, err := adscodec.SizeOf(name); err == nil {
			id, err = adscodec.DataTypeID(name)
			return uint32(v), id, err
		}
		for _, t := range f.DataTypes {
			if t.Name == name {
				return t.Size, t.DataType, nil
			}
		}
		return 0, 0, fmt.Errorf("unknown type %s", name)
	}
	for _, t := range f.Types {
		d := adscodec.DataType{Name: t.Name, Type: t.Base, DataType: 65}
		var err error
		if t.Kind != "struct" && t.Kind != "function-block" {
			if d.Size, d.DataType, err = size(t.Base); err != nil {
				return err
			}
		}
		for name, v := range t.Values {
			n, err := v.Int64()
			if err != nil {
				return err
			}
			d.Enum = append(d.Enum, adscodec.EnumValue{Name: name, Value: n})
		}
		slices.SortFunc(d.Enum, func(a, b adscodec.EnumValue) int { return cmp.Compare(a.Value.(int64), b.Value.(int64)) })
		align := uint32(1)
		for _, m := range t.Members {
			n, id, err := size(m.Type)
			if err != nil {
				return err
			}
			if n > 8 {
				return fmt.Errorf("%s.%s: only elementary members", t.Name, m.Name)
			}
			d.Size = (d.Size + n - 1) / n * n
			d.Members = append(d.Members, adscodec.DataType{Name: m.Name, Type: m.Type, DataType: id, Offset: d.Size, Size: n})
			d.Size += n
			align = max(align, n)
		}
		d.Size = (d.Size + align - 1) / align * align
		for i, m := range t.Methods {
			method := adscodec.Method{Name: m.Name, ReturnType: m.Returns, VTableIndex: uint32(i), Flags: adscodec.MethodFlagPLCCall}
			if m.Returns != "" {
				if method.ReturnSize, method.ReturnDataType, err = size(m.Returns); err != nil {
					return err
				}
				method.ReturnAlign = min(method.ReturnSize, 8)
			}
			for _, p := range m.Parameters {
				n, id, err := size(p.Type)
				if err != nil {
					return err
				}
				flags := adscodec.ParameterFlagIn
				if p.Direction == "out" {
					flags = adscodec.ParameterFlagOut
				}
				method.Parameters = append(method.Parameters, adscodec.Parameter{Name: p.Name, Type: p.Type, Size: n, Align: min(n, 8), DataType: id, Flags: flags})
			}
			d.Methods = append(d.Methods, method)
		}
		f.DataTypes = append(f.DataTypes, d)
	}
	for _, s := range f.Symbols {
		m := arrayName.FindStringSubmatch(s.Type)
		if m == nil {
			continue
		}
		low, err1 := strconv.Atoi(m[1])
		high, err2 := strconv.Atoi(m[2])
		n, id, err3 := size(m[3])
		if err := errors.Join(err1, err2, err3); err != nil {
			return err
		}
		length := uint32(high - low + 1)
		f.DataTypes = append(f.DataTypes, adscodec.DataType{Name: s.Type, Type: m[3], DataType: id, Size: n * length, Dimensions: []adscodec.Dimension{{Lower: int32(low), Length: length}}})
	}
	var err error
	for i := range f.DataTypes {
		if len(f.DataTypes[i].Methods) > 0 {
			f.DataTypes[i].Flags |= adscodec.TypeFlagMethods
		}
	}
	if f.Table, err = adscodec.NewTypes(f.DataTypes, adscodec.TypeLimits{}); err != nil {
		return err
	}
	values := slices.Clone(f.DataTypes)
	for i := range values {
		values[i].Methods, values[i].Flags = nil, values[i].Flags&^adscodec.TypeFlagMethods
	}
	f.values, err = adscodec.NewTypes(values, adscodec.TypeLimits{})
	return err
}

// plain turns the numbers of a JSON document into Go numbers.
func plain(v any) any {
	switch v := v.(type) {
	case json.Number:
		if i, err := v.Int64(); err == nil {
			return i
		}
		f, _ := v.Float64()
		return f
	case []any:
		for i := range v {
			v[i] = plain(v[i])
		}
	case map[string]any:
		for k := range v {
			v[k] = plain(v[k])
		}
	}
	return v
}

// Addr returns the AMS address of the device.
func (f Fixture) Addr() (ams.Addr, error) {
	return ams.ParseAddr(fmt.Sprintf("%s:%d", f.NetID, f.Port))
}

// Data returns the bytes of the initial value of a symbol.
func (f Fixture) Data(s Symbol) ([]byte, error) { return f.values.Encode(s.Type, s.Value) }
