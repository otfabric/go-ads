// SPDX-License-Identifier: MIT

package adscodec

import "time"

// Sample is one value in a notification.
type Sample struct {
	Handle uint32 // notification handle
	Time   time.Time
	Data   []byte
}

// epochDelta is the number of 100 ns ticks between 1601 and 1970.
const epochDelta = 116444736000000000

func fromFiletime(ft uint64) time.Time {
	ticks := int64(ft) - epochDelta
	return time.Unix(ticks/1e7, ticks%1e7*100).UTC()
}

func toFiletime(t time.Time) uint64 {
	return uint64(t.Unix()*1e7 + int64(t.Nanosecond()/100) + epochDelta)
}

// AppendNotification appends the data of a notification frame to b. Following
// samples with an equal time share a stamp.
func AppendNotification(b []byte, samples []Sample) ([]byte, error) {
	start := len(b)
	b = append(b, 0, 0, 0, 0, 0, 0, 0, 0)
	var stamps, count uint32
	countAt := 0
	for i, s := range samples {
		if i == 0 || !s.Time.Equal(samples[i-1].Time) {
			stamps++
			b = le.AppendUint64(b, toFiletime(s.Time))
			countAt, count = len(b), 0
			b = append(b, 0, 0, 0, 0)
		}
		n, err := size32(s.Data)
		if err != nil {
			return nil, err
		}
		b = le.AppendUint32(b, s.Handle)
		b = le.AppendUint32(b, n)
		b = append(b, s.Data...)
		count++
		le.PutUint32(b[countAt:], count)
	}
	n, err := size32(b[start+4:])
	if err != nil {
		return nil, err
	}
	le.PutUint32(b[start:], n)
	le.PutUint32(b[start+4:], stamps)
	return b, nil
}

// NotificationLength is what the stream length of a notification says.
type NotificationLength int

// Stream lengths.
const (
	LengthExact NotificationLength = iota // the bytes that follow it, as published
	LengthShort                           // 4 less: the stamp count is left out
)

// ParseNotification decodes the data of a notification frame. Data of the
// samples refers to b.
//
// The stamps and samples must use up b exactly. The stream length must match
// too, or the error is a [*NotificationLengthError]. With acceptShort, a
// stream length that is exactly 4 too small is accepted and reported as
// [LengthShort]: the .NET server of Beckhoff sends that.
func ParseNotification(b []byte, acceptShort bool) ([]Sample, NotificationLength, error) {
	if len(b) < 8 {
		return nil, 0, malformed("notification of %d bytes, want 8 or more", len(b))
	}
	length := LengthExact
	switch got, want := uint64(le.Uint32(b)), uint64(len(b)-4); {
	case got == want:
	case got+4 == want && acceptShort:
		length = LengthShort
	default:
		return nil, 0, &NotificationLengthError{Announced: got, Present: want}
	}
	stamps, rest := le.Uint32(b[4:]), b[8:]
	var out []Sample
	for ; stamps > 0; stamps-- {
		if len(rest) < 12 {
			return nil, 0, malformed("notification ends in a stamp")
		}
		t, count := fromFiletime(le.Uint64(rest)), le.Uint32(rest[8:])
		rest = rest[12:]
		for ; count > 0; count-- {
			if len(rest) < 8 {
				return nil, 0, malformed("notification ends in a sample")
			}
			handle, n := le.Uint32(rest), le.Uint32(rest[4:])
			rest = rest[8:]
			if uint64(n) > uint64(len(rest)) {
				return nil, 0, malformed("notification sample announces %d bytes, %d are left", n, len(rest))
			}
			out = append(out, Sample{Handle: handle, Time: t, Data: rest[:n:n]})
			rest = rest[n:]
		}
	}
	if len(rest) > 0 {
		return nil, 0, malformed("notification has %d bytes after its last sample", len(rest))
	}
	return out, length, nil
}

// NotificationLengthError reports a notification whose stream length differs
// from the bytes that follow it. It matches [ErrMalformed].
type NotificationLengthError struct{ Announced, Present uint64 }

// Error describes both lengths.
func (e *NotificationLengthError) Error() string {
	return malformed("notification announces %d bytes, has %d", e.Announced, e.Present).Error()
}

// Is reports whether target is [ErrMalformed].
func (e *NotificationLengthError) Is(target error) bool { return target == ErrMalformed }

// Short reports whether the length is exactly 4 too small, which
// [ParseNotification] can accept.
func (e *NotificationLengthError) Short() bool { return e.Announced+4 == e.Present }
