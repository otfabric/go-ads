// SPDX-License-Identifier: MIT

package contract_test

import (
	"errors"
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

var identity = transaction.Identity{Version: 1, Schema: transaction.Schema{2}, Generation: transaction.Generation{3}, ID: transaction.ID{4, 255},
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
	if len(b) != contract.IdentitySize+4 || b[0] != 1 || b[4] != 2 || b[20] != 3 || b[36] != 4 || b[37] != 255 || b[52] != 5 || b[56] != 255 ||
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
	for _, r := range []transaction.Reply{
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
	d := transaction.Description{Version: 1, Schema: transaction.Schema{2}, Generation: transaction.Generation{3}, Closing: true, Records: 9, FreeForSubmit: 3, FreeForCancel: 5}
	if got, err := contract.ToDescription(contract.FromDescription(d)); err != nil || got != d {
		t.Error(got, err)
	}
	spoil(t, contract.FromDescription(d), func(v any) error { _, err := contract.ToDescription(v); return err }, map[string]any{
		"flags": uint64(2), "records": uint64(4), "freeForSubmit": uint64(6), "generation": []any{uint64(1)}})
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
			if d, err := contract.ToDescription(v); err == nil {
				if again, err := describe.EncodeResult(contract.FromDescription(d), nil); err != nil || !reflect.DeepEqual(again, b) {
					t.Errorf("% x, then % x, %v", b, again, err)
				}
			}
		}
	})
}
