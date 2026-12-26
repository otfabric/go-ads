// SPDX-License-Identifier: MIT

package transaction

import (
	"encoding/json"
	"errors"
	"testing"
)

func sealed(t testing.TB, change func(*stored)) []byte {
	t.Helper()
	f := stored{Device: "192.0.2.10.1.1:851", Instance: "Main.recipe", Schema: "01020300000000000000000000000000",
		Generation: "05000000000000000000000000000000", ID: "00112233445566778899aabbccddeeff", OnlineChanges: 3, Timestamp: 1700000000,
		Digest: "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"}
	if change != nil {
		change(&f)
	}
	f.Check = f.check()
	b, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Sealed returns a stored receipt for a function block, for the other tests.
func Sealed(t testing.TB, device, instance, schema string) string {
	return string(sealed(t, func(f *stored) { f.Device, f.Instance, f.Schema = device, instance, schema }))
}

// Receipts whose check is right, and that are wrong nevertheless.
func TestSealedReceipts(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*stored)
		want   error
	}{
		"good":        {nil, nil},
		"version":     {func(f *stored) { f.Contract = 1 }, ErrIncompatible},
		"device":      {func(f *stored) { f.Device = "192.0.2.10:851" }, ErrReceipt},
		"schema":      {func(f *stored) { f.Schema += "00" }, ErrReceipt},
		"generation":  {func(f *stored) { f.Generation = "" }, ErrReceipt},
		"id":          {func(f *stored) { f.ID = "zz" + f.ID[2:] }, ErrReceipt},
		"half a byte": {func(f *stored) { f.Digest += "0" }, ErrReceipt},
	} {
		var r Receipt
		if err := json.Unmarshal(sealed(t, c.change), &r); !errors.Is(err, c.want) || (r.s == nil) != (c.want != nil) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Whatever is read can be stored again, and is the same receipt.
func FuzzReceipt(f *testing.F) {
	f.Add(sealed(f, nil))
	f.Add(sealed(f, func(s *stored) { s.Instance = "Main.\u00fc<\"" }))
	f.Add([]byte("null"))
	f.Fuzz(func(t *testing.T, b []byte) {
		var r, again Receipt
		if r.UnmarshalJSON(b) != nil {
			return
		}
		out, err := r.MarshalJSON()
		if err != nil {
			t.Fatal(err)
		}
		if err := again.UnmarshalJSON(out); err != nil || again.s.id != r.s.id || !again.s.is(r.Device(), r.Instance()) || again.s.instance != r.s.instance {
			t.Errorf("%s, then %s: %v", b, out, err)
		}
	})
}
