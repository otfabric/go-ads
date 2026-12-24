// SPDX-License-Identifier: MIT

// Package interop tests this module against the independent implementations of
// otfabric/ads-interop, in containers. The tests have the build tag interop.
package interop

import (
	"encoding/json"
	"errors"
	"fmt"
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
}

// Symbol is a symbol of a [Fixture]. The value is a bool, string or
// json.Number for the types this module converts.
type Symbol struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Value any    `json:"value"`
}

// ParseFixture reads a fixture and keeps the symbols of elementary types and
// strings.
func ParseFixture(b []byte) (Fixture, error) {
	var f Fixture
	d := json.NewDecoder(strings.NewReader(string(b)))
	d.UseNumber()
	if err := d.Decode(&f); err != nil {
		return f, err
	}
	kept := f.Symbols[:0]
	for _, s := range f.Symbols {
		if _, err := adscodec.SizeOf(s.Type); err == nil {
			kept = append(kept, s)
		}
	}
	f.Symbols = kept
	if len(kept) < 10 {
		return f, errors.New("the fixture has fewer than 10 usable symbols")
	}
	return f, nil
}

// Addr returns the AMS address of the device.
func (f Fixture) Addr() (ams.Addr, error) {
	return ams.ParseAddr(fmt.Sprintf("%s:%d", f.NetID, f.Port))
}

// Data returns the bytes of the initial value.
func (s Symbol) Data() ([]byte, error) {
	v := s.Value
	if n, ok := v.(json.Number); ok {
		if i, err := n.Int64(); err == nil {
			v = i
		} else if f, err := n.Float64(); err == nil {
			v = f
		}
	}
	return adscodec.EncodeValue(s.Type, v)
}
