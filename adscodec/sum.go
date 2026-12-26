// SPDX-License-Identifier: MIT

package adscodec

// Index groups of the sum commands: a ReadWrite request with the number of
// items as its index offset.
const (
	GroupSumRead      uint32 = 0xF080 // ReadWrite: several Read requests
	GroupSumWrite     uint32 = 0xF081 // ReadWrite: several Write requests
	GroupSumReadWrite uint32 = 0xF082 // ReadWrite: several ReadWrite requests
	GroupSumReadEx    uint32 = 0xF083 // ReadWrite: several Read requests, answered with lengths
	GroupSumReadEx2   uint32 = 0xF084 // ReadWrite: the same, with only the bytes that were read
)

// SumResult is the result of one item of a sum command.
type SumResult struct {
	Code ReturnCode
	Data []byte // what the item read; nil when it failed
}

// Err returns the code as an error, or nil for [CodeOK].
func (r SumResult) Err() error {
	if r.Code == CodeOK {
		return nil
	}
	return r.Code
}

// AppendSumReadRequest appends the data of a sum read to b.
func AppendSumReadRequest(b []byte, items []ReadRequest) []byte {
	for _, r := range items {
		b = r.Append(b)
	}
	return b
}

// ParseSumReadRequest decodes the data of a sum read of n items.
func ParseSumReadRequest(b []byte, n uint32) ([]ReadRequest, error) {
	if n == 0 || uint64(len(b)) != uint64(n)*12 {
		return nil, malformed("sum read of %d items in %d bytes", n, len(b))
	}
	items := make([]ReadRequest, n)
	for i := range items {
		f := b[i*12:]
		items[i] = ReadRequest{le.Uint32(f), le.Uint32(f[4:]), le.Uint32(f[8:])}
	}
	return items, nil
}

// AppendSumWriteRequest appends the data of a sum write to b.
func AppendSumWriteRequest(b []byte, items []WriteRequest) ([]byte, error) {
	for _, r := range items {
		n, err := size32(r.Data)
		if err != nil {
			return nil, err
		}
		b = ReadRequest{r.Group, r.Offset, n}.Append(b)
	}
	for _, r := range items {
		b = append(b, r.Data...)
	}
	return b, nil
}

// ParseSumWriteRequest decodes the data of a sum write of n items. The Data of
// the items refers to b, without room to append.
func ParseSumWriteRequest(b []byte, n uint32) ([]WriteRequest, error) {
	if n == 0 || uint64(len(b)) < uint64(n)*12 {
		return nil, malformed("sum write of %d items in %d bytes", n, len(b))
	}
	items := make([]WriteRequest, n)
	rest := b[int(n)*12:]
	for i := range items {
		f := b[i*12:]
		data, tail, ok := cut(rest, le.Uint32(f[8:]))
		if !ok {
			return nil, malformed("item %d of a sum write has less data than it announces", i)
		}
		items[i], rest = WriteRequest{le.Uint32(f), le.Uint32(f[4:]), data}, tail
	}
	if len(rest) > 0 {
		return nil, malformed("%d bytes after the items of a sum write", len(rest))
	}
	return items, nil
}

// AppendSumReadWriteRequest appends the data of a sum read-write to b.
func AppendSumReadWriteRequest(b []byte, items []ReadWriteRequest) ([]byte, error) {
	for _, r := range items {
		n, err := size32(r.Data)
		if err != nil {
			return nil, err
		}
		b = le.AppendUint32(ReadRequest{r.Group, r.Offset, r.ReadLength}.Append(b), n)
	}
	for _, r := range items {
		b = append(b, r.Data...)
	}
	return b, nil
}

// ParseSumReadWriteRequest decodes the data of a sum read-write of n items. The
// Data of the items refers to b, without room to append.
func ParseSumReadWriteRequest(b []byte, n uint32) ([]ReadWriteRequest, error) {
	if n == 0 || uint64(len(b)) < uint64(n)*16 {
		return nil, malformed("sum read-write of %d items in %d bytes", n, len(b))
	}
	items := make([]ReadWriteRequest, n)
	rest := b[int(n)*16:]
	for i := range items {
		f := b[i*16:]
		data, tail, ok := cut(rest, le.Uint32(f[12:]))
		if !ok {
			return nil, malformed("item %d of a sum read-write has less data than it announces", i)
		}
		items[i], rest = ReadWriteRequest{le.Uint32(f), le.Uint32(f[4:]), le.Uint32(f[8:]), data}, tail
	}
	if len(rest) > 0 {
		return nil, malformed("%d bytes after the items of a sum read-write", len(rest))
	}
	return items, nil
}

// cut splits the first n bytes off b.
func cut(b []byte, n uint32) (first, rest []byte, ok bool) {
	if uint64(n) > uint64(len(b)) {
		return nil, nil, false
	}
	return b[:n:n], b[n:], true
}

// SumReadAnswerLen returns the length of the answer to a sum read: a return
// code for each item, and then as many bytes for each as it asked for.
func SumReadAnswerLen(items []ReadRequest) uint64 {
	n := uint64(len(items)) * 4
	for _, r := range items {
		n += uint64(r.Length)
	}
	return n
}

// SumReadExAnswerLen returns the length of the answer to a sum read with
// lengths, and the longest one for [GroupSumReadEx2]: a return code and a length
// for each item, and then as many bytes for each as it asked for.
func SumReadExAnswerLen(items []ReadRequest) uint64 {
	return SumReadAnswerLen(items) + 4*uint64(len(items))
}

// SumReadWriteAnswerLen returns the longest answer to a sum read-write: a
// return code and a length for each item, and then the data.
func SumReadWriteAnswerLen(items []ReadWriteRequest) uint64 {
	n := uint64(len(items)) * 8
	for _, r := range items {
		n += uint64(r.ReadLength)
	}
	return n
}

// ParseSumReadAnswer decodes the answer to a sum read of items. An item that
// failed has its bytes in the answer all the same. The Data of the results
// refers to b, without room to append.
func ParseSumReadAnswer(b []byte, items []ReadRequest) ([]SumResult, error) {
	if want := SumReadAnswerLen(items); uint64(len(b)) != want {
		return nil, malformed("answer to a sum read of %d bytes, want %d", len(b), want)
	}
	results := make([]SumResult, len(items))
	rest := b[len(items)*4:]
	for i, r := range items {
		var data []byte
		data, rest, _ = cut(rest, r.Length) // the length was checked
		if results[i].Code = ReturnCode(le.Uint32(b[i*4:])); results[i].Code == CodeOK {
			results[i].Data = data
		}
	}
	return results, nil
}

// ParseSumReadExAnswer decodes the answer to a sum read with lengths of items
// ([GroupSumReadEx]). Each item has as many bytes in the answer as it asked for,
// and Data only those that the device announces. The Data of the results refers to
// b, without room to append.
func ParseSumReadExAnswer(b []byte, items []ReadRequest) ([]SumResult, error) {
	if want := SumReadExAnswerLen(items); uint64(len(b)) != want {
		return nil, malformed("answer to a sum read with lengths of %d bytes, want %d", len(b), want)
	}
	results := make([]SumResult, len(items))
	rest := b[len(items)*8:]
	for i, r := range items {
		var slot []byte
		slot, rest, _ = cut(rest, r.Length) // the length was checked
		n := le.Uint32(b[i*8+4:])
		data, _, ok := cut(slot, n)
		if !ok {
			return nil, malformed("item %d of a sum read announces %d bytes, of %d asked for", i, n, r.Length)
		}
		if results[i].Code = ReturnCode(le.Uint32(b[i*8:])); results[i].Code == CodeOK {
			results[i].Data = data
		}
	}
	return results, nil
}

// ParseSumReadEx2Answer decodes the answer to a sum read with lengths of items
// ([GroupSumReadEx2]). Each has the bytes it announces, at most those it asked
// for. The Data of the results refers to b, without room to append.
func ParseSumReadEx2Answer(b []byte, items []ReadRequest) ([]SumResult, error) {
	return announced(b, len(items), func(i int) uint32 { return items[i].Length })
}

// ParseSumWriteAnswer decodes the answer to a sum write of n items.
func ParseSumWriteAnswer(b []byte, n int) ([]SumResult, error) {
	if n < 0 || len(b)%4 != 0 || len(b)/4 != n {
		return nil, malformed("answer to a sum write of %d bytes for %d items", len(b), n)
	}
	results := make([]SumResult, n)
	for i := range results {
		results[i].Code = ReturnCode(le.Uint32(b[i*4:]))
	}
	return results, nil
}

// ParseSumReadWriteAnswer decodes the answer to a sum read-write of items. Each
// has the bytes it announces, at most those it asked for. The Data of the
// results refers to b, without room to append.
func ParseSumReadWriteAnswer(b []byte, items []ReadWriteRequest) ([]SumResult, error) {
	return announced(b, len(items), func(i int) uint32 { return items[i].ReadLength })
}

// announced decodes a return code and a length for each of count items, and then
// the bytes that they announce: at most limit of each.
func announced(b []byte, count int, limit func(i int) uint32) ([]SumResult, error) {
	if len(b)/8 < count {
		return nil, malformed("answer to a sum command of %d bytes for %d items", len(b), count)
	}
	results := make([]SumResult, count)
	rest := b[count*8:]
	for i := range results {
		n := le.Uint32(b[i*8+4:])
		data, tail, ok := cut(rest, n)
		if !ok || n > limit(i) {
			return nil, malformed("item %d of a sum command announces %d bytes, of %d asked for and %d left", i, n, limit(i), len(rest))
		}
		rest = tail
		if results[i].Code = ReturnCode(le.Uint32(b[i*8:])); results[i].Code == CodeOK {
			results[i].Data = data
		}
	}
	if len(rest) > 0 {
		return nil, malformed("%d bytes after the items of a sum command", len(rest))
	}
	return results, nil
}
