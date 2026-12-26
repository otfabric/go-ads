// SPDX-License-Identifier: MIT

// Package contract has the wire form of version 0 of the transactions of ADR
// 0007: the methods of the function block and their structures, for the client
// and the reference server.
//
// Names, types and layout are provisional. No TwinCAT device was tried, and
// nothing is kept compatible with version 0.
package contract

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/internal/transaction"
)

// Methods of the function block.
const (
	Describe = "Describe"
	Submit   = "Submit"
	Status   = "Status"
	Cancel   = "Cancel"
)

// Inputs of the methods.
const (
	Identity = "identity" // of all but Describe
	Values   = "values"   // of Submit
)

const (
	identityType    = "ST_TransactionIdentity"
	replyType       = "ST_TransactionReply"
	descriptionType = "ST_TransactionDescription"

	// IdentitySize is the number of bytes of the identity, which is the first
	// input. The values follow it without padding.
	IdentitySize    = 92
	replySize       = 100
	descriptionSize = 52

	structure = 65 // ADS data type ID
)

// ErrInvalid means that data is not of this contract.
var ErrInvalid = errors.New("transaction contract: invalid data")

// Types returns the structures of the methods. They have no padding.
func Types() []adscodec.DataType {
	return []adscodec.DataType{
		{Name: identityType, DataType: structure, Size: IdentitySize, Members: members(
			udint("version"), bytes("schema", 16), bytes("generation", 16), bytes("id", 16),
			udint("onlineChanges"), udint("timestamp"), bytes("digest", 32))},
		{Name: replyType, DataType: structure, Size: replySize, Members: members(
			bytes("answer", 1), bytes("state", 1), bytes("reason", 1), bytes("flags", 1), udint("reserved"),
			adscodec.DataType{Name: "identity", Type: identityType, DataType: structure, Size: IdentitySize})},
		{Name: descriptionType, DataType: structure, Size: descriptionSize, Members: members(
			udint("version"), bytes("schema", 16), bytes("generation", 16), udint("flags"),
			udint("records"), udint("freeForSubmit"), udint("freeForCancel"))},
	}
}

func members(list ...adscodec.DataType) []adscodec.DataType {
	offset := uint32(0)
	for i := range list {
		list[i].Offset = offset
		offset += list[i].Size
	}
	return list
}

func udint(name string) adscodec.DataType {
	return adscodec.DataType{Name: name, Type: "UDINT", DataType: 19, Size: 4}
}

func bytes(name string, n uint32) adscodec.DataType {
	return adscodec.DataType{Name: name, Type: "BYTE", DataType: 17, Size: n, Dimensions: []adscodec.Dimension{{Length: n}}}
}

// BlockType returns the type of a function block whose transactions have values
// of the given structure and size.
func BlockType(name, values string, size uint32) adscodec.DataType {
	in := func(name, typ string, size uint32) adscodec.Parameter {
		return adscodec.Parameter{Name: name, Type: typ, DataType: structure, Size: size, Flags: adscodec.ParameterFlagIn}
	}
	method := func(name, returns string, size uint32, inputs ...adscodec.Parameter) adscodec.Method {
		return adscodec.Method{Name: name, ReturnType: returns, ReturnDataType: structure, ReturnSize: size, Parameters: inputs}
	}
	identity := in(Identity, identityType, IdentitySize)
	// The size stands for what a function block has besides its variables. No
	// member explains it, and typed access to the block is refused.
	return adscodec.DataType{Name: name, DataType: structure, Size: 8, Flags: adscodec.TypeFlagMethods, Methods: []adscodec.Method{
		method(Describe, descriptionType, descriptionSize),
		method(Submit, replyType, replySize, identity, in(Values, values, size)),
		method(Status, replyType, replySize, identity),
		method(Cancel, replyType, replySize, identity),
	}}
}

// Table is the type table of a device.
type Table interface {
	Lookup(name string) (adscodec.DataType, bool)
	// Method describes a method of a type. It fails for one that is not there or
	// is ambiguous, and for one whose values [adscodec.Types.MethodCodec] refuses.
	Method(typ, name string) (adscodec.Method, error)
}

// Check tells whether a function block of a device has the methods of the
// contract, and returns the type of the values. The block can have more methods.
//
// Table.Method checks what holds for every call: data type IDs, addresses and
// flags on every level, bytes that nothing describes. The rest is here: that the
// methods and structures are those of the contract.
func Check(types Table, block string) (values string, err error) {
	fail := func(format string, args ...any) (string, error) {
		return "", fmt.Errorf("%w: the type %q: %w", transaction.ErrIncompatible, block, fmt.Errorf(format, args...))
	}
	for _, want := range BlockType(block, "", 0).Methods {
		m, err := types.Method(block, want.Name)
		if err != nil {
			return fail("%w", err)
		}
		if !strings.EqualFold(m.ReturnType, want.ReturnType) || m.ReturnSize != want.ReturnSize || len(m.Parameters) != len(want.Parameters) {
			return fail("another method %s", want.Name)
		}
		for i, p := range want.Parameters {
			got := m.Parameters[i]
			if p.Name == Values {
				values, p.Type, p.Size = got.Type, got.Type, got.Size
			}
			if got.Name != p.Name || !strings.EqualFold(got.Type, p.Type) || got.Size != p.Size || got.Flags&^adscodec.ParameterFlagAttributes != p.Flags {
				return fail("another input %s of %s", p.Name, want.Name)
			}
		}
	}
	if v, _ := types.Lookup(values); len(v.Members) == 0 {
		return fail("the values %s are no structure", values)
	}
	for _, want := range Types() {
		have, _ := types.Lookup(want.Name)
		same := have.Size == want.Size && slices.EqualFunc(have.Members, want.Members, func(a, b adscodec.DataType) bool {
			a = array(types, a)
			return a.Name == b.Name && strings.EqualFold(a.Type, b.Type) && a.Size == b.Size && a.Offset == b.Offset &&
				slices.EqualFunc(a.Dimensions, b.Dimensions, func(a, b adscodec.Dimension) bool { return a.Length == b.Length })
		})
		if !same {
			return fail("another structure %s", want.Name)
		}
	}
	return values, nil
}

// array returns a member that is an array as one with dimensions. A device can
// also describe it as a type of its own, such as "ARRAY [0..15] OF BYTE".
func array(types Table, m adscodec.DataType) adscodec.DataType {
	if e, ok := types.Lookup(m.Type); ok && len(m.Dimensions) == 0 && len(e.Dimensions) > 0 {
		m.Type, m.Dimensions = e.Type, e.Dimensions
	}
	return m
}

const (
	flagCancelRequested = 1 // of a reply
	flagClosing         = 1 // of a description
)

// FromIdentity returns the value of an identity for a method call.
func FromIdentity(id transaction.Identity) map[string]any {
	return map[string]any{
		"version": uint64(id.Version), "schema": list(id.Schema[:]), "generation": list(id.Generation[:]), "id": list(id.ID[:]),
		"onlineChanges": uint64(id.Revision.OnlineChanges), "timestamp": uint64(id.Revision.Timestamp), "digest": list(id.Digest[:]),
	}
}

// ToIdentity reads the value of an identity.
func ToIdentity(v any) (transaction.Identity, error) {
	r := reader{m: asMap(v)}
	id := r.identity()
	return id, r.err
}

// FromReply returns the value of a reply.
func FromReply(p transaction.Reply) map[string]any {
	flags := byte(0)
	if p.Record.CancelRequested {
		flags = flagCancelRequested
	}
	return map[string]any{
		"answer": list([]byte{byte(p.Answer)}), "state": list([]byte{byte(p.Record.State)}), "reason": list([]byte{byte(p.Record.Reason)}),
		"flags": list([]byte{flags}), "reserved": uint64(0), "identity": FromIdentity(p.Record.Identity),
	}
}

// ToReply reads the value of a reply. It refuses everything that version 0 does
// not know, and a record that contradicts itself.
func ToReply(v any) (transaction.Reply, error) {
	r := reader{m: asMap(v)}
	var answer, state, reason, flags [1]byte
	r.bytes("answer", answer[:])
	r.bytes("state", state[:])
	r.bytes("reason", reason[:])
	r.bytes("flags", flags[:])
	reserved := r.uint("reserved")
	inner := reader{m: asMap(r.m["identity"]), err: r.err}
	p := transaction.Reply{Answer: transaction.Answer(answer[0]), Record: transaction.Record{
		Identity: inner.identity(), State: transaction.State(state[0]), Reason: transaction.Reason(reason[0]),
		CancelRequested: flags[0]&flagCancelRequested != 0}}
	if inner.err != nil {
		return transaction.Reply{}, inner.err
	}
	if reserved != 0 || flags[0]&^flagCancelRequested != 0 || !p.Valid() {
		return transaction.Reply{}, fmt.Errorf("%w: a reply with answer %d, state %d, reason %d, flags %d, version %d, generation %x", ErrInvalid,
			answer[0], state[0], reason[0], flags[0], p.Record.Version, p.Record.Generation)
	}
	return p, nil
}

// FromDescription returns the value of a description.
func FromDescription(d transaction.Description) map[string]any {
	flags := uint64(0)
	if d.Closing {
		flags = flagClosing
	}
	return map[string]any{
		"version": uint64(d.Version), "schema": list(d.Schema[:]), "generation": list(d.Generation[:]), "flags": flags,
		"records": uint64(d.Records), "freeForSubmit": uint64(d.FreeForSubmit), "freeForCancel": uint64(d.FreeForCancel),
	}
}

// ToDescription reads the value of a description. It refuses one that
// contradicts itself. Of another version it returns only the version: what the
// rest means is not known.
func ToDescription(v any) (transaction.Description, error) {
	r := reader{m: asMap(v)}
	d := transaction.Description{Version: r.uint("version")}
	if r.err == nil && d.Version != transaction.Version {
		return d, nil
	}
	r.bytes("schema", d.Schema[:])
	r.bytes("generation", d.Generation[:])
	flags := r.uint("flags")
	records, submit, cancel := r.uint("records"), r.uint("freeForSubmit"), r.uint("freeForCancel")
	const most = 1<<31 - 1 // fits an int everywhere
	d.Closing = flags&flagClosing != 0
	d.Records, d.FreeForSubmit, d.FreeForCancel = int(min(records, most)), int(min(submit, most)), int(min(cancel, most))
	if r.err == nil && (flags&^flagClosing != 0 || max(records, submit, cancel) > most || !d.Valid()) {
		r.err = fmt.Errorf("%w: a description with generation %x, flags %#x, and %d records, of which %d and %d are free", ErrInvalid, d.Generation, flags, records, submit, cancel)
	}
	if r.err != nil {
		return transaction.Description{}, r.err
	}
	return d, nil
}

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func list(b []byte) []any {
	out := make([]any, len(b))
	for i, c := range b {
		out[i] = uint64(c)
	}
	return out
}

// reader reads members, and keeps the first error.
type reader struct {
	m   map[string]any
	err error
}

func (r *reader) fail(name string) {
	if r.err == nil {
		r.err = fmt.Errorf("%w: the member %s", ErrInvalid, name)
	}
}

func (r *reader) uint(name string) uint32 {
	n, ok := r.m[name].(uint64)
	if !ok || n > 1<<32-1 {
		r.fail(name)
	}
	return uint32(n)
}

func (r *reader) bytes(name string, to []byte) {
	from, _ := r.m[name].([]any)
	if len(from) != len(to) {
		r.fail(name)
		return
	}
	for i, v := range from {
		n, ok := v.(uint64)
		if !ok || n > 255 {
			r.fail(name)
		}
		to[i] = byte(n)
	}
}

func (r *reader) identity() (id transaction.Identity) {
	id.Version = r.uint("version")
	r.bytes("schema", id.Schema[:])
	r.bytes("generation", id.Generation[:])
	r.bytes("id", id.ID[:])
	id.Revision = transaction.Revision{OnlineChanges: r.uint("onlineChanges"), Timestamp: r.uint("timestamp")}
	r.bytes("digest", id.Digest[:])
	return id
}
