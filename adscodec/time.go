// SPDX-License-Identifier: MIT

package adscodec

import (
	"math"
	"math/bits"
	"time"
)

// The dates and times of TwinCAT are unsigned numbers of a unit. A date counts from
// 1970, and has no time zone: it is what the clock of the device shows.

// decodeTime converts the number of a date or a time. A number stays one when it
// does not fit a time.Duration, or is no date or no time of day.
func (t valueType) decodeTime(n uint64) any {
	if t.kind == kindDuration {
		if n > math.MaxInt64/uint64(t.unit) || t.day && n >= uint64(24*time.Hour/t.unit) {
			return n
		}
		return time.Duration(n) * t.unit
	}
	if t.day && n%uint64(24*time.Hour/t.unit) != 0 {
		return n
	}
	second := uint64(time.Second / t.unit)
	return time.Unix(int64(n/second), int64(n%second)*int64(t.unit)).UTC()
}

// timeNumber returns the number for a time.Duration or a time.Time. It returns
// false when the type cannot hold it exactly.
func (t valueType) timeNumber(v any) (uint64, bool) {
	switch v := v.(type) {
	case time.Duration:
		if t.kind != kindDuration || v < 0 || v%t.unit != 0 || t.day && v >= 24*time.Hour {
			return 0, false
		}
		return uint64(v / t.unit), true
	case time.Time:
		if t.kind != kindTime {
			return 0, false
		}
		year, month, day := v.Date()
		hour, minute, second := v.Clock()
		if t.day && (hour|minute|second|v.Nanosecond()) != 0 {
			return 0, false
		}
		seconds := time.Date(year, month, day, hour, minute, second, 0, time.UTC).Unix()
		if seconds < 0 || v.Nanosecond()%int(t.unit) != 0 {
			return 0, false
		}
		high, low := bits.Mul64(uint64(seconds), uint64(time.Second/t.unit))
		n, carry := bits.Add64(low, uint64(v.Nanosecond())/uint64(t.unit), 0)
		return n, high|carry == 0
	}
	return 0, false
}
