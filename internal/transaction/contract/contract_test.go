// SPDX-License-Identifier: MIT

package contract_test

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"testing"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/internal/transaction"
	"github.com/otfabric/go-ads/internal/transaction/contract"
)

func table(t testing.TB) *adscodec.Types {
	t.Helper()
	list := append(contract.Types(),
		adscodec.DataType{Name: "ST_Values", DataType: 65, Size: 4, Members: []adscodec.DataType{{Name: "n", Type: "DINT", DataType: 3, Size: 4}}},
		contract.BlockType("FB_Block", "ST_Values", 4))
	types, err := adscodec.NewTypes(list, adscodec.TypeLimits{})
	if err != nil {
		t.Fatal(err)
	}
	return types
}

var identity = transaction.Identity{Version: transaction.Version, Schema: transaction.Schema{2}, Generation: transaction.Generation{3}, ID: transaction.ID{4, 255},
	Revision: transaction.Revision{OnlineChanges: 5, Timestamp: 1<<32 - 1}, Digest: transaction.DigestOf(nil)}

// The layout is that of the sizes: no padding, and the values behind the identity.
func TestLayout(t *testing.T) {
	types := table(t)
	m, err := types.Method("FB_Block", contract.Submit)
	if err != nil {
		t.Fatal(err)
	}
	codec, err := types.MethodCodec(m)
	if err != nil {
		t.Fatal(err)
	}
	b, err := codec.EncodeInputs(map[string]any{contract.Identity: contract.FromIdentity(identity), contract.Values: map[string]any{"n": 7}})
	if err != nil {
		t.Fatal(err)
	}
	if len(b) != contract.IdentitySize+4 || b[0] != 0 || b[4] != 2 || b[20] != 3 || b[36] != 4 || b[37] != 255 || b[52] != 5 || b[56] != 255 ||
		[32]byte(b[60:92]) != identity.Digest || b[92] != 7 {
		t.Errorf("% x", b)
	}
	in, err := codec.DecodeInputs(b)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := contract.ToIdentity(in[contract.Identity]); err != nil || got != identity {
		t.Error(got, err)
	}
}

// arrayTypes describes each array of the identity as a type of its own, and
// moves so many bytes from the schema to the generation.
func arrayTypes(l map[string]*adscodec.DataType, moved uint32) {
	id := l["ST_TransactionIdentity"]
	id.Members[1].Size -= moved
	id.Members[2].Size += moved
	id.Members[2].Offset -= moved
	for i := range id.Members {
		m := &id.Members[i]
		if len(m.Dimensions) == 0 {
			continue
		}
		name := fmt.Sprintf("ARRAY [0..%d] OF BYTE", m.Size-1)
		l[name] = &adscodec.DataType{Name: name, Type: "BYTE", DataType: 17, Size: m.Size, Dimensions: []adscodec.Dimension{{Length: m.Size}}}
		m.Type, m.DataType, m.Dimensions = name, 0, nil
	}
}

// strict is a table as that of the client.
type strict struct{ *adscodec.Types }

func (s strict) Method(typ, name string) (adscodec.Method, error) {
	m, err := s.Types.Method(typ, name)
	if err == nil {
		_, err = s.MethodCodec(m)
	}
	return m, err
}

// A device can declare more than the contract, and nothing else than it.
func TestCheck(t *testing.T) {
	const block = "FB_Block"
	in := func(m *adscodec.Method, i int) *adscodec.Parameter { return &m.Parameters[i] }
	submit := func(l map[string]*adscodec.DataType) *adscodec.Method { return &l[block].Methods[1] }
	for name, c := range map[string]struct {
		change func(l map[string]*adscodec.DataType)
		ok     bool
	}{
		"same": {func(map[string]*adscodec.DataType) {}, true},
		"more methods, attributes and other letters": {func(l map[string]*adscodec.DataType) {
			l[block].Methods = append([]adscodec.Method{{Name: "FB_init"}}, l[block].Methods...)
			l[block].Methods[2].Name = "SUBMIT"
			l[block].Methods[2].ReturnType = "ST_TRANSACTIONREPLY"
			in(&l[block].Methods[2], 0).Flags |= adscodec.ParameterFlagAttributes
		}, true},
		// Found in review: these were accepted, and only the call was refused, after
		// the receipt was made.
		"data type of input":           {func(l map[string]*adscodec.DataType) { in(submit(l), 0).DataType = 3 }, false},
		"data type of values":          {func(l map[string]*adscodec.DataType) { in(submit(l), 1).DataType = 3 }, false},
		"data type of result":          {func(l map[string]*adscodec.DataType) { l[block].Methods[0].ReturnDataType = 3 }, false},
		"data type of input of Cancel": {func(l map[string]*adscodec.DataType) { in(&l[block].Methods[3], 0).DataType = 3 }, false},
		"two methods": {func(l map[string]*adscodec.DataType) {
			l[block].Methods = append(l[block].Methods, adscodec.Method{Name: "STATUS"})
		}, false},
		"not callable":        {func(l map[string]*adscodec.DataType) { l[block].Methods[2].Flags = adscodec.MethodFlagNotCallable }, false},
		"flag of a structure": {func(l map[string]*adscodec.DataType) { l["ST_TransactionReply"].Flags |= 1 << 2 }, false},
		"flag of a member":    {func(l map[string]*adscodec.DataType) { l["ST_TransactionReply"].Members[5].Flags |= 1 << 10 }, false},
		"data type of member": {func(l map[string]*adscodec.DataType) { l["ST_TransactionReply"].Members[4].DataType = 4 }, false},
		"address in values":   {func(l map[string]*adscodec.DataType) { l["ST_Values"].Members[0].Flags |= 1 << 23 }, false},
		"bytes in values that nothing describes": {func(l map[string]*adscodec.DataType) {
			l["ST_Values"].Size, in(submit(l), 1).Size = 8, 8
		}, false},
		"values not described": {func(l map[string]*adscodec.DataType) { delete(l, "ST_Values") }, false},
		"values are a number": {func(l map[string]*adscodec.DataType) {
			in(submit(l), 1).Type, in(submit(l), 1).DataType = "DINT", 3
		}, false},
		// Seen with the server of Beckhoff's .NET package.
		"arrays as types":                 {func(l map[string]*adscodec.DataType) { arrayTypes(l, 0) }, true},
		"arrays as types, another length": {func(l map[string]*adscodec.DataType) { arrayTypes(l, 1) }, false},
		"no block":                        {func(l map[string]*adscodec.DataType) { delete(l, block) }, false},
		"no method":                       {func(l map[string]*adscodec.DataType) { l[block].Methods = l[block].Methods[:3] }, false},
		"return type":                     {func(l map[string]*adscodec.DataType) { submit(l).ReturnType = "ST_Other" }, false},
		"return size":                     {func(l map[string]*adscodec.DataType) { submit(l).ReturnSize++ }, false},
		"inputs":                          {func(l map[string]*adscodec.DataType) { submit(l).Parameters = submit(l).Parameters[:1] }, false},
		"name of input":                   {func(l map[string]*adscodec.DataType) { in(submit(l), 1).Name = "value" }, false},
		"type of input":                   {func(l map[string]*adscodec.DataType) { in(submit(l), 0).Type = "ST_Other" }, false},
		"size of input":                   {func(l map[string]*adscodec.DataType) { in(submit(l), 0).Size++ }, false},
		"output":                          {func(l map[string]*adscodec.DataType) { in(submit(l), 1).Flags = adscodec.ParameterFlagOut }, false},
		"no structure":                    {func(l map[string]*adscodec.DataType) { delete(l, "ST_TransactionReply") }, false},
		"size":                            {func(l map[string]*adscodec.DataType) { l["ST_TransactionReply"].Size++ }, false},
		"member":                          {func(l map[string]*adscodec.DataType) { l["ST_TransactionReply"].Members[2].Name = "why" }, false},
		"type of member":                  {func(l map[string]*adscodec.DataType) { l["ST_TransactionReply"].Members[4].Type = "DINT" }, false},
		"offset":                          {func(l map[string]*adscodec.DataType) { l["ST_TransactionReply"].Members[2].Offset++ }, false},
		"size of member":                  {func(l map[string]*adscodec.DataType) { l["ST_TransactionReply"].Members[2].Size++ }, false},
		"dimensions":                      {func(l map[string]*adscodec.DataType) { l["ST_TransactionReply"].Members[2].Dimensions = nil }, false},
		"length":                          {func(l map[string]*adscodec.DataType) { l["ST_TransactionReply"].Members[2].Dimensions[0].Length++ }, false},
	} {
		types := map[string]*adscodec.DataType{}
		for _, e := range append(contract.Types(), contract.BlockType(block, "ST_Values", 4), adscodec.DataType{Name: "ST_Values", DataType: 65, Size: 4,
			Members: []adscodec.DataType{{Name: "n", Type: "DINT", DataType: 3, Size: 4}}}) {
			types[e.Name] = &e
		}
		c.change(types)
		var list []adscodec.DataType
		for _, e := range types {
			list = append(list, *e)
		}
		all, err := adscodec.NewTypes(list, adscodec.TypeLimits{})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		values, err := contract.Check(strict{all}, block)
		if c.ok && (err != nil || values != "ST_Values") || !c.ok && (!errors.Is(err, transaction.ErrIncompatible) || values != "") {
			t.Errorf("%s: %q, %v", name, values, err)
		}
	}
}

func TestReplies(t *testing.T) {
	record := func(s transaction.State, r transaction.Reason, c bool) transaction.Record {
		return transaction.Record{Identity: identity, State: s, Reason: r, CancelRequested: c}
	}
	good := []transaction.Reply{
		{Answer: transaction.AnswerRecord, Record: record(transaction.StatePending, 0, false)},
		{Answer: transaction.AnswerRecord, Record: record(transaction.StatePending, 0, true)},
		{Answer: transaction.AnswerRecord, Record: record(transaction.StateApplied, 0, false)},
		{Answer: transaction.AnswerRecord, Record: record(transaction.StateRejected, transaction.ReasonRestart, false)},
		{Answer: transaction.RefusedOther, Record: record(transaction.StateCancelled, 0, false)},
		{Answer: transaction.AnswerNoRecord}, {Answer: transaction.RefusedFull},
	}
	for _, r := range good {
		if got, err := contract.ToReply(contract.FromReply(r)); err != nil || got != r {
			t.Errorf("%+v: %+v, %v", r, got, err)
		}
	}
	// The program makes no record of another version, or without a generation.
	version, none := record(transaction.StateApplied, 0, false), record(transaction.StateApplied, 0, false)
	version.Version++
	none.Generation = transaction.Generation{}
	for _, r := range []transaction.Reply{
		{Answer: transaction.AnswerRecord, Record: version}, {Answer: transaction.RefusedOther, Record: version},
		{Answer: transaction.AnswerRecord, Record: none}, {Answer: transaction.RefusedOther, Record: none},
		{}, {Answer: transaction.RefusedFull + 1}, {Answer: transaction.AnswerRecord},
		{Answer: transaction.RefusedFull, Record: record(transaction.StateApplied, 0, false)},
		{Answer: transaction.AnswerRecord, Record: record(transaction.StateCancelled+1, 0, false)},
		{Answer: transaction.AnswerRecord, Record: record(transaction.StateApplied, transaction.ReasonValues, false)},
		{Answer: transaction.AnswerRecord, Record: record(transaction.StateApplied, 0, true)},
		{Answer: transaction.AnswerRecord, Record: record(transaction.StatePending, transaction.ReasonValues, false)},
		{Answer: transaction.AnswerRecord, Record: record(transaction.StateRejected, 0, false)},
		{Answer: transaction.AnswerRecord, Record: record(transaction.StateRejected, transaction.ReasonRestart+1, false)},
	} {
		if got, err := contract.ToReply(contract.FromReply(r)); !errors.Is(err, contract.ErrInvalid) || got != (transaction.Reply{}) {
			t.Errorf("%+v: %+v, %v", r, got, err)
		}
	}
	spoil(t, contract.FromReply(good[0]), func(v any) error { _, err := contract.ToReply(v); return err }, map[string]any{
		"reserved": uint64(1), "flags": []any{uint64(2)}, "identity": nil})
}

func TestDescription(t *testing.T) {
	describe := func(g byte, closing bool, records, submit, cancel int) transaction.Description {
		return transaction.Description{Version: transaction.Version, Schema: transaction.Schema{2}, Generation: transaction.Generation{g}, Closing: closing,
			Records: records, FreeForSubmit: submit, FreeForCancel: cancel}
	}
	good := []transaction.Description{
		describe(3, true, 9, 3, 5), describe(3, false, 9, 9, 9), describe(3, false, 9, 8, 9), describe(3, false, 9, 0, 8),
		describe(3, true, 1, 0, 0), describe(0, false, 9, 0, 0), describe(3, false, 1<<31-1, 1, 1<<31-1),
	}
	for _, d := range good {
		if got, err := contract.ToDescription(contract.FromDescription(d)); err != nil || got != d {
			t.Errorf("%+v: %+v, %v", d, got, err)
		}
	}
	// Of another version only that is known.
	other := contract.FromDescription(transaction.Description{Version: 1, Records: 0, FreeForCancel: 7})
	if got, err := contract.ToDescription(other); err != nil || got != (transaction.Description{Version: 1}) {
		t.Errorf("another version: %+v, %v", got, err)
	}
	for name, d := range map[string]transaction.Description{
		"no records":                     describe(3, false, 0, 0, 0),
		"no records, no generation":      describe(0, false, 0, 0, 0),
		"more free than records":         describe(3, false, 4, 3, 5),
		"more for submit than cancel":    describe(3, false, 9, 6, 5),
		"unused, and no room for submit": describe(3, false, 9, 0, 9),
		"no generation that ends":        describe(0, true, 9, 0, 0),
		"no generation with room":        describe(0, false, 9, 3, 5),
		"no generation, room for cancel": describe(0, false, 9, 0, 5),
	} {
		if got, err := contract.ToDescription(contract.FromDescription(d)); !errors.Is(err, contract.ErrInvalid) || got != (transaction.Description{}) {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
	}
	spoil(t, contract.FromDescription(good[0]), func(v any) error { _, err := contract.ToDescription(v); return err }, map[string]any{
		"flags": uint64(2), "generation": []any{uint64(1)}, "records": uint64(1 << 31)})
}

// spoil replaces members with values that must be refused, and leaves out each.
func spoil(t *testing.T, good map[string]any, parse func(any) error, bad map[string]any) {
	t.Helper()
	try := func(name string, v any) {
		if err := parse(v); !errors.Is(err, contract.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	try("no structure", 7)
	for name := range good {
		m := maps.Clone(good)
		delete(m, name)
		try("without "+name, m)
	}
	for name, v := range bad {
		m := maps.Clone(good)
		m[name] = v
		try(name, m)
	}
}

func TestIdentityRefused(t *testing.T) {
	wrong := make([]any, 16)
	for i := range wrong {
		wrong[i] = uint64(256)
	}
	spoil(t, contract.FromIdentity(identity), func(v any) error { _, err := contract.ToIdentity(v); return err }, map[string]any{
		"version": uint64(1 << 32), "schema": wrong, "id": make([]any, 16)})
}

// What a device sends goes through the codec and then through here. Whatever is
// accepted has to come back the same.
func FuzzReply(f *testing.F) {
	types := table(f)
	codec := func(name string) *adscodec.MethodCodec {
		m, err := types.Method("FB_Block", name)
		if err != nil {
			f.Fatal(err)
		}
		c, err := types.MethodCodec(m)
		if err != nil {
			f.Fatal(err)
		}
		return c
	}
	status, describe := codec(contract.Status), codec(contract.Describe)
	seed, err := status.EncodeResult(contract.FromReply(transaction.Reply{Answer: transaction.AnswerRecord,
		Record: transaction.Record{Identity: identity, State: transaction.StateApplied}}), nil)
	if err != nil {
		f.Fatal(err)
	}
	f.Add(seed)
	seed, err = describe.EncodeResult(contract.FromDescription(transaction.Description{Records: 1}), nil)
	if err != nil {
		f.Fatal(err)
	}
	f.Add(seed)
	f.Fuzz(func(t *testing.T, b []byte) {
		if v, _, err := status.DecodeResult(b); err == nil {
			if r, err := contract.ToReply(v); err == nil {
				if again, err := status.EncodeResult(contract.FromReply(r), nil); err != nil || !reflect.DeepEqual(again, b) {
					t.Errorf("% x, then % x, %v", b, again, err)
				}
			}
		}
		if v, _, err := describe.DecodeResult(b); err == nil {
			if d, err := contract.ToDescription(v); err == nil && d.Version == transaction.Version {
				if again, err := describe.EncodeResult(contract.FromDescription(d), nil); err != nil || !reflect.DeepEqual(again, b) {
					t.Errorf("% x, then % x, %v", b, again, err)
				}
			}
		}
	})
}
