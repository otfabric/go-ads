// SPDX-License-Identifier: MIT

package transaction

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/client"
	model "github.com/otfabric/go-ads/internal/transaction"
	"github.com/otfabric/go-ads/internal/transaction/contract"
)

// Receipt identifies one transaction: the device and the function block, and
// the complete identity that the program compares. [Block.Prepare] makes it.
// Store it before you submit, as JSON: without it, nobody can find out what
// happened after a crash.
//
// Copies in one process share what is known about the transaction. One that was
// read back knows nothing of it. Any number of goroutines may use a Receipt. The
// zero value is no receipt.
//
// It has no secrets, and not the values. The checksum of the stored form finds
// accidental damage. It does not protect against somebody who changes a receipt
// on purpose: keep it where only those can write who may use the transaction.
type Receipt struct{ s *state }

// state is a receipt with what its holders learned.
type state struct {
	device   ams.Addr
	instance string
	id       model.Identity

	mu      sync.Mutex
	tracker *model.Tracker
	reason  Reason
}

func newReceipt(device ams.Addr, instance string, t *model.Tracker) Receipt {
	return Receipt{&state{device: device, instance: instance, id: t.Identity(), tracker: t}}
}

// Device returns the address of the device.
func (r Receipt) Device() ams.Addr {
	if r.s == nil {
		return ams.Addr{}
	}
	return r.s.device
}

// Instance returns the name of the function block instance.
func (r Receipt) Instance() string {
	if r.s == nil {
		return ""
	}
	return r.s.instance
}

// String names the transaction in a log. It is not a form to store.
func (r Receipt) String() string {
	if r.s == nil {
		return "no transaction"
	}
	return fmt.Sprintf("transaction %x of %q on %v", r.s.id.ID, r.s.instance, r.s.device)
}

// stored is the JSON form of a receipt.
type stored struct {
	Contract      uint32 `json:"contract"` // version
	Device        string `json:"device"`
	Instance      string `json:"instance"`
	Schema        string `json:"schema"`
	Generation    string `json:"generation"`
	ID            string `json:"id"`
	OnlineChanges uint32 `json:"onlineChanges"`
	Timestamp     uint32 `json:"timestamp"`
	Digest        string `json:"digest"`
	Check         string `json:"check"`
}

// check is over all other fields. A digit that changed on the disk would give
// another transaction, and to cancel that one says nothing about the real one.
func (f stored) check() string {
	f.Check = ""
	b, _ := json.Marshal(f) // strings and numbers always work
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

// MarshalJSON returns the form to store. It fails for the zero value.
func (r Receipt) MarshalJSON() ([]byte, error) {
	if r.s == nil {
		return nil, fmt.Errorf("%w: it is empty", ErrReceipt)
	}
	id := r.s.id
	f := stored{Contract: id.Version, Device: r.s.device.String(), Instance: r.s.instance,
		Schema: hex.EncodeToString(id.Schema[:]), Generation: hex.EncodeToString(id.Generation[:]), ID: hex.EncodeToString(id.ID[:]),
		OnlineChanges: id.Revision.OnlineChanges, Timestamp: id.Revision.Timestamp, Digest: hex.EncodeToString(id.Digest[:])}
	f.Check = f.check()
	return json.Marshal(f)
}

// maxStored bounds a stored receipt. The name of an instance has at most 65535
// bytes on the wire, and JSON needs up to six for each.
const maxStored = 1 << 19

// UnmarshalJSON reads a stored receipt. What happened to the transaction before
// is not known, so its outcome is [Unknown] until the program tells. It fails
// with [ErrReceipt] when anything was changed, and with [ErrIncompatible] for a
// receipt of another version of the contract.
func (r *Receipt) UnmarshalJSON(b []byte) error {
	if len(b) > maxStored {
		return fmt.Errorf("%w: %d bytes", ErrReceipt, len(b))
	}
	var f stored
	if err := json.Unmarshal(b, &f); err != nil {
		return fmt.Errorf("%w: %w", ErrReceipt, err)
	}
	if f.Check == "" || f.Check != f.check() {
		return fmt.Errorf("%w: it was changed or is not complete", ErrReceipt)
	}
	if f.Contract != model.Version {
		return fmt.Errorf("%w: a receipt of version %d", ErrIncompatible, f.Contract)
	}
	id := model.Identity{Version: f.Contract, Revision: model.Revision{OnlineChanges: f.OnlineChanges, Timestamp: f.Timestamp}}
	device, err := ams.ParseAddr(f.Device)
	for _, p := range []struct {
		to   []byte
		from string
	}{{id.Schema[:], f.Schema}, {id.Generation[:], f.Generation}, {id.ID[:], f.ID}, {id.Digest[:], f.Digest}} {
		if n := hex.DecodedLen(len(p.from)); n != len(p.to) {
			err = errors.Join(err, fmt.Errorf("%d bytes, want %d", n, len(p.to)))
			continue
		}
		_, bad := hex.Decode(p.to, []byte(p.from))
		err = errors.Join(err, bad)
	}
	if err != nil {
		return fmt.Errorf("%w: %w", ErrReceipt, err)
	}
	*r = newReceipt(device, f.Instance, model.Restore(id))
	return nil
}

func (s *state) is(device ams.Addr, instance string) bool {
	return s.device == device && strings.EqualFold(s.instance, instance)
}

// submitting comes right before a Submit.
func (s *state) submitting(values []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tracker.Submitting(values)
}

// notSent takes back submitting.
func (s *state) notSent() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tracker.NotSent()
}

func (s *state) outcome() Outcome {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Outcome(s.tracker.Outcome())
}

// learn takes what a method returned, or why nothing came back. answered is
// false when the program gave no valid answer.
func (s *state) learn(q model.Request, v any, err error) (answered bool, _ error) {
	var reply model.Reply
	if err == nil {
		if reply, err = contract.ToReply(v); err != nil {
			err = fmt.Errorf("%w: %w", client.ErrInvalidAnswer, err)
		} else if !reply.Answers(q, s.id) {
			err = fmt.Errorf("%w: %v, which does not fit the request", client.ErrInvalidAnswer, reply.Answer)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.tracker.Lost()
		return false, err
	}
	s.tracker.Answered(reply)
	if reply.Answer != model.AnswerRecord {
		return true, refusal(reply.Answer)
	}
	if reply.Record.State == model.StateRejected {
		s.reason = Reason(reply.Record.Reason)
	}
	return true, nil
}

// result returns what is known after the program was asked. err is why it did
// not settle the transaction.
func (s *state) result(action string, err error) (Result, error) {
	r := s.known()
	if r.Outcome.Final() {
		return r, nil
	}
	if err == nil {
		err = fmt.Errorf("%w: the program changed a final state", client.ErrInvalidAnswer)
	}
	return r, &failure{action + " " + Receipt{s}.String(), r.Outcome, err}
}

// refused returns the error of a call that asked nothing.
func (s *state) refused(action string, err error) (Result, error) {
	r := s.known()
	return r, &failure{action + " " + Receipt{s}.String(), r.Outcome, err}
}

func (s *state) known() Result {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := Result{Outcome: Outcome(s.tracker.Outcome())}
	if r.Outcome == Rejected {
		r.Reason = s.reason
	}
	return r
}
