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

var arrayName = regexp.MustCompile(`^ARRAY \[(-?\d+\.\.-?\d+(?:,-?\d+\.\.-?\d+)*)\] OF (.+)$`)

// times are the numbers that TwinCAT keeps. Its type table has entries for them.
var times = map[string]string{
	"TIME": "UDINT", "TIME_OF_DAY": "UDINT", "DATE": "UDINT", "DATE_AND_TIME": "UDINT",
	"LTIME": "ULINT", "LTIME_OF_DAY": "ULINT", "LDATE": "ULINT", "LDATE_AND_TIME": "ULINT",
}

// describe makes the type table: a structure aligns its members to their size,
// as TwinCAT 3 does.
func (f *Fixture) describe() error {
	// layout returns the size, the alignment and the ID of a type. It describes
	// arrays and times when they are first used.
	aligns := map[string]uint32{}
	var layout func(name string) (n, align, id uint32, err error)
	layout = func(name string) (n, align, id uint32, err error) {
		_, isTime := times[name]
		if v, err := adscodec.SizeOf(name); err == nil && !isTime {
			align = uint32(v)
			switch {
			case strings.HasPrefix(name, "STRING"):
				align = 1
			case strings.HasPrefix(name, "WSTRING"):
				align = 2
			}
			id, err = adscodec.DataTypeID(name)
			return uint32(v), align, id, err
		}
		for _, t := range f.DataTypes {
			if t.Name == name {
				return t.Size, aligns[name], t.DataType, nil
			}
		}
		d := adscodec.DataType{Name: name}
		if number, ok := times[name]; ok {
			d.Size, align, d.DataType, err = layout(number)
		} else if m := arrayName.FindStringSubmatch(name); m != nil {
			d.Type = m[2]
			d.Size, align, d.DataType, err = layout(d.Type)
			for _, bounds := range strings.Split(m[1], ",") {
				low, high, _ := strings.Cut(bounds, "..")
				l, err1 := strconv.Atoi(low)
				h, err2 := strconv.Atoi(high)
				err = errors.Join(err, err1, err2)
				length := uint32(h - l + 1)
				d.Dimensions = append(d.Dimensions, adscodec.Dimension{Lower: int32(l), Length: length})
				d.Size *= length
			}
		} else {
			err = fmt.Errorf("unknown type %s", name)
		}
		if err != nil {
			return 0, 0, 0, err
		}
		f.DataTypes, aligns[name] = append(f.DataTypes, d), align
		return d.Size, align, d.DataType, nil
	}
	size := func(name string) (n, id uint32, err error) {
		n, _, id, err = layout(name)
		return n, id, err
	}
	for _, t := range f.Types {
		d := adscodec.DataType{Name: t.Name, Type: t.Base, DataType: 65}
		var err error
		if t.Kind != "struct" && t.Kind != "function-block" {
			if d.Size, aligns[t.Name], d.DataType, err = layout(t.Base); err != nil {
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
			n, a, id, err := layout(m.Type)
			if err != nil {
				return err
			}
			d.Size = (d.Size + a - 1) / a * a
			d.Members = append(d.Members, adscodec.DataType{Name: m.Name, Type: m.Type, DataType: id, Offset: d.Size, Size: n})
			d.Size += n
			align = max(align, a)
		}
		if len(t.Members) > 0 {
			d.Size, aligns[t.Name] = (d.Size+align-1)/align*align, align
		}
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
		if _, _, err := size(s.Type); err != nil {
			return err
		}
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
		if u, err := strconv.ParseUint(v.String(), 10, 64); err == nil {
			return u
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

// Convert returns the value of a JSON document for a type, and its bytes.
func (f Fixture) Convert(typ, text string) (any, []byte, error) {
	var v any
	d := json.NewDecoder(strings.NewReader(text))
	d.UseNumber()
	if err := d.Decode(&v); err != nil {
		return nil, nil, err
	}
	b, err := f.values.Encode(typ, plain(v))
	if err != nil {
		return nil, nil, err
	}
	v, err = f.Table.Decode(typ, b)
	return v, b, err
}
