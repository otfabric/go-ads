// SPDX-License-Identifier: MIT

package adscodec

import "bytes"

// Symbol flags; a device may set others.
const (
	SymbolFlagPersistent       uint32 = 1 << 0
	SymbolFlagBitValue         uint32 = 1 << 1
	SymbolFlagReference        uint32 = 1 << 2
	SymbolFlagTypeGUID         uint32 = 1 << 3
	SymbolFlagInterfacePointer uint32 = 1 << 4 // the address of a TcCOM interface
	SymbolFlagReadOnly         uint32 = 1 << 5
)

// Symbol is an entry of the symbol table of a device.
type Symbol struct {
	Name     string // such as "Main.counter"
	Type     string // such as "INT" or "STRING(80)"
	Comment  string
	Group    uint32 // index group
	Offset   uint32 // index offset
	Size     uint32 // in bytes
	DataType uint32 // ADS data type ID; see [DataTypeID]
	Flags    uint32 // SymbolFlag bits
}

const symbolFixed = 30

// Append appends the encoded entry to b.
func (s Symbol) Append(b []byte) ([]byte, error) {
	var texts [3][]byte
	total := symbolFixed
	for i, t := range []string{s.Name, s.Type, s.Comment} {
		enc, err := latin1(t)
		if err != nil {
			return nil, err
		}
		if len(enc) > 0xFFFF {
			return nil, malformed("symbol text of %d bytes, want 65535 or less", len(enc))
		}
		texts[i] = enc
		total += len(enc) + 1
	}
	for _, v := range []uint32{uint32(total), s.Group, s.Offset, s.Size, s.DataType, s.Flags} {
		b = le.AppendUint32(b, v)
	}
	for _, t := range texts {
		b = le.AppendUint16(b, uint16(len(t)))
	}
	for _, t := range texts {
		b = append(append(b, t...), 0)
	}
	return b, nil
}

// ParseSymbol decodes the entry at the start of b and returns the bytes after
// it. Fields a device adds at the end of an entry are skipped.
func ParseSymbol(b []byte) (Symbol, []byte, error) {
	if len(b) < symbolFixed {
		return Symbol{}, nil, malformed("symbol entry of %d bytes, want %d or more", len(b), symbolFixed)
	}
	n := le.Uint32(b)
	if n < symbolFixed || uint64(n) > uint64(len(b)) {
		return Symbol{}, nil, malformed("symbol entry announces %d bytes, %d are left", n, len(b))
	}
	entry, rest := b[:n], b[n:]
	s := Symbol{Group: le.Uint32(entry[4:]), Offset: le.Uint32(entry[8:]), Size: le.Uint32(entry[12:]),
		DataType: le.Uint32(entry[16:]), Flags: le.Uint32(entry[20:])}
	texts := entry[symbolFixed:]
	for i, dst := range []*string{&s.Name, &s.Type, &s.Comment} {
		l := int(le.Uint16(entry[24+2*i:]))
		if len(texts) < l+1 || texts[l] != 0 {
			return Symbol{}, nil, malformed("symbol text %d of %d bytes does not end in the entry", i+1, l)
		}
		*dst = fromLatin1(texts[:l])
		texts = texts[l+1:]
	}
	return s, rest, nil
}

// ParseSymbols decodes a whole symbol table, which must hold exactly count
// entries.
func ParseSymbols(b []byte, count uint32) ([]Symbol, error) {
	if uint64(count)*symbolFixed > uint64(len(b)) {
		return nil, malformed("%d symbols do not fit %d bytes", count, len(b))
	}
	out := make([]Symbol, 0, count)
	for ; count > 0; count-- {
		s, rest, err := ParseSymbol(b)
		if err != nil {
			return nil, err
		}
		out, b = append(out, s), rest
	}
	if len(b) > 0 {
		return nil, malformed("%d bytes after the last symbol", len(b))
	}
	return out, nil
}

// UploadInfo is the size of the symbol and type tables of a device.
type UploadInfo struct {
	Symbols, SymbolBytes uint32
	Types, TypeBytes     uint32
	MaxDynamicSymbols    uint32
	UsedDynamicSymbols   uint32
}

// UploadInfoLen is the length of the longest upload information known. The
// server of Beckhoff's .NET packages refuses a Read of [GroupUploadInfo2] that
// asks for less (observed). What follows the first 24 bytes is not decoded.
const UploadInfoLen = 64

// Append appends the encoded information to b, 24 bytes.
func (u UploadInfo) Append(b []byte) []byte {
	for _, v := range []uint32{u.Symbols, u.SymbolBytes, u.Types, u.TypeBytes, u.MaxDynamicSymbols, u.UsedDynamicSymbols} {
		b = le.AppendUint32(b, v)
	}
	return b
}

// ParseUploadInfo decodes the answer of [GroupUploadInfo] (8 bytes) or
// [GroupUploadInfo2] (24 bytes, or more of which the rest is ignored).
func ParseUploadInfo(b []byte) (UploadInfo, error) {
	if len(b) != 8 && len(b) < 24 {
		return UploadInfo{}, malformed("upload information of %d bytes, want 8, 24 or more", len(b))
	}
	full := append(bytes.Clone(b), make([]byte, 16)...)
	return UploadInfo{le.Uint32(full), le.Uint32(full[4:]), le.Uint32(full[8:]), le.Uint32(full[12:]), le.Uint32(full[16:]), le.Uint32(full[20:])}, nil
}
