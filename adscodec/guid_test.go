// SPDX-License-Identifier: MIT

package adscodec

import (
	"os"
	"reflect"
	"testing"
)

// The types of TwinCAT have GUIDs that are easy to tell.
func TestRecordedGUIDs(t *testing.T) {
	b, err := os.ReadFile(twincat)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"BYTE": "18071995-0000-0000-0000-000000000001", "INT": "18071995-0000-0000-0000-000000000006", "DT": "18071995-0000-0000-0000-00000000004C"}
	for len(b) > 0 {
		var d DataType
		if d, b, err = ParseDataType(b); err != nil {
			t.Fatal(err)
		}
		if guid, ok := want[d.Name]; ok {
			if d.GUID.String() != guid {
				t.Errorf("%s has %s", d.Name, d.GUID)
			}
			delete(want, d.Name)
		}
	}
	if len(want) > 0 {
		t.Errorf("not there: %v", want)
	}
}

func TestGUIDs(t *testing.T) {
	guid := GUID{0x33, 0x22, 0x11, 0x00, 0x55, 0x44, 0x77, 0x66, 0x88, 0x99, 0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff}
	if s := guid.String(); s != "00112233-4455-6677-8899-AABBCCDDEEFF" {
		t.Error(s)
	}
	member := item("n", "INT", 2, 0, 2)
	member.Flags, member.GUID = TypeFlagDataItem|TypeFlagGUID, guid
	d := with(structure("S", 2, member), utf8Text...)
	d.Flags, d.GUID = TypeFlagDataType|TypeFlagGUID|TypeFlagAttributes, guid
	b, err := d.Append(nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, rest, err := ParseDataType(b); err != nil || len(rest) > 0 || !reflect.DeepEqual(got, d) {
		t.Errorf("%+v, %v", got, err)
	}
	s := Symbol{Name: "x", Type: "S", Size: 2, DataType: 65, Flags: SymbolFlagTypeGUID | SymbolFlagAttributes, TypeGUID: guid, Attributes: utf8Text}
	if b, err = s.Append(nil); err != nil {
		t.Fatal(err)
	}
	if got, rest, err := ParseSymbol(b); err != nil || len(rest) > 0 || !reflect.DeepEqual(got, s) {
		t.Errorf("%+v, %v", got, err)
	}
	// Cut off, the entry is used without it.
	short := append([]byte{}, b[:symbolFixed+6]...)
	short[0] = byte(len(short))
	if got, _, err := ParseSymbol(short); err != nil || got.TypeGUID != (GUID{}) || got.Attributes != nil {
		t.Errorf("%+v, %v", got, err)
	}
}
