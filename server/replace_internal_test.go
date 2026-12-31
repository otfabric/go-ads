// SPDX-License-Identifier: MIT

package server

import (
	"testing"

	"github.com/otfabric/go-ads/adscodec"
)

// A write that found its bytes before the program was replaced does not change the bytes that
// are there now.
func TestWriteToReplacedProgram(t *testing.T) {
	s := newTest(t)
	p := Program{Writable: true, Symbols: []adscodec.Symbol{{Name: "M.x", Type: "INT", Size: 2}}}
	if _, err := s.OnlineChange(p); err != nil {
		t.Fatal(err)
	}
	e, _ := s.table.find("M.x")
	if _, err := s.OnlineChange(p); err != nil {
		t.Fatal(err)
	}
	if code := s.table.write(e.region(), []byte{1, 0}, nil); code != adscodec.CodeSymbolVersionInvalid {
		t.Error(code)
	}
	if s.table.setAt(e.region(), []byte{1, 0}) {
		t.Error("set")
	}
	if v, err := s.Value("M.x"); err != nil || v[0] != 0 {
		t.Error(v, err)
	}
	if err := s.SetValueAt(adscodec.Address{Group: 0x1234, Size: 1}, []byte{1}); err == nil {
		t.Error("an address that is not there")
	}
}
