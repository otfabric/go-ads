// SPDX-License-Identifier: MIT

package adscodec

import (
	"errors"
	"math"
	"testing"
	"time"
)

func TestTimes(t *testing.T) {
	date := func(year, month, day, hour, minute, second, ns int) time.Time {
		return time.Date(year, time.Month(month), day, hour, minute, second, ns, time.UTC)
	}
	const day = 24 * time.Hour
	for _, c := range []struct {
		types []string
		n     uint64
		want  any
	}{
		{[]string{"TIME", "time"}, 5400000, 90 * time.Minute},
		{[]string{"TIME"}, math.MaxUint32, 49*day + 17*time.Hour + 2*time.Minute + 47295*time.Millisecond},
		{[]string{"LTIME"}, math.MaxInt64, time.Duration(math.MaxInt64)},
		{[]string{"LTIME", "LTOD"}, math.MaxUint64, uint64(math.MaxUint64)},
		{[]string{"LTIME"}, math.MaxInt64 + 1, uint64(math.MaxInt64 + 1)},
		{[]string{"TOD", "TIME_OF_DAY"}, 86399999, day - time.Millisecond},
		{[]string{"LTOD", "LTIME_OF_DAY"}, 86399999999999, day - 1},
		// No time of day, and no date: a device can have them all the same.
		{[]string{"TOD"}, 86400000, uint64(86400000)},
		{[]string{"LTOD"}, 86400e9, uint64(86400e9)},
		{[]string{"DATE"}, 1798243201, uint64(1798243201)},
		{[]string{"LDATE"}, 1798243200000000001, uint64(1798243200000000001)},
		{[]string{"DATE", "DT", "DATE_AND_TIME"}, 0, date(1970, 1, 1, 0, 0, 0, 0)},
		{[]string{"DATE"}, 1798243200, date(2026, 12, 26, 0, 0, 0, 0)},
		{[]string{"DT", "DATE_AND_TIME"}, math.MaxUint32, date(2106, 2, 7, 6, 28, 15, 0)},
		{[]string{"LDATE"}, 1798243200e9, date(2026, 12, 26, 0, 0, 0, 0)},
		{[]string{"LDT", "LDATE_AND_TIME"}, 1798243200000000001, date(2026, 12, 26, 0, 0, 0, 1)},
		{[]string{"LDT"}, math.MaxInt64, date(2262, 4, 11, 23, 47, 16, 854775807)},
		{[]string{"LDT", "LDATE"}, math.MaxInt64 + 1, uint64(math.MaxInt64 + 1)}, // 2262 or 1677
		{[]string{"LDT"}, math.MaxUint64, uint64(math.MaxUint64)},
	} {
		for _, typ := range c.types {
			b, err := EncodeValue(typ, c.n)
			if err != nil {
				t.Fatal(typ, err)
			}
			if got, err := DecodeValue(typ, b); err != nil || got != c.want {
				t.Errorf("%s of %d: %v, %v; want %v", typ, c.n, got, err, c.want)
			}
			if again, err := EncodeValue(typ, c.want); err != nil || string(again) != string(b) {
				t.Errorf("%s of %v: %x, %v; want %x", typ, c.want, again, err, b)
			}
		}
	}

	// Not what it holds exactly.
	for typ, values := range map[string][]any{
		"TIME":  {time.Microsecond, -time.Millisecond, 50 * day, date(2026, 1, 1, 0, 0, 0, 0), 1.5, "1s", uint64(1 << 32)},
		"LTIME": {-time.Nanosecond, -1},
		"TOD":   {day},
		"LTOD":  {day},
		"DATE":  {date(2026, 12, 26, 1, 0, 0, 0), date(2026, 12, 26, 0, 0, 0, 1), time.Hour, date(2107, 1, 1, 0, 0, 0, 0)},
		"DT":    {date(2026, 12, 26, 1, 0, 0, 1000), date(1969, 12, 31, 23, 59, 59, 0)},
		"LDATE": {date(2026, 12, 26, 1, 0, 0, 0)},
		"LDT":   {date(2262, 4, 11, 23, 47, 16, 854775808), date(2554, 7, 21, 23, 34, 34, 0), date(9999, 1, 1, 0, 0, 0, 0), date(1969, 12, 31, 0, 0, 0, 0)},
		"DINT":  {time.Second},
		"UDINT": {time.Second, date(2026, 1, 1, 0, 0, 0, 0)},
	} {
		for _, v := range values {
			if b, err := EncodeValue(typ, v); !errors.Is(err, ErrValue) {
				t.Errorf("%s of %v: %x, %v", typ, v, b, err)
			}
		}
	}
}

// What a clock shows is written, whatever its time zone.
func TestTimeZone(t *testing.T) {
	zone := time.FixedZone("somewhere", 5*3600+1800)
	b, err := EncodeValue("DT", time.Date(2026, 12, 26, 1, 2, 3, 0, zone))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := DecodeValue("DT", b); err != nil || got != time.Date(2026, 12, 26, 1, 2, 3, 0, time.UTC) {
		t.Error(got, err)
	}
}

// They work where they are used: in a structure, in an array, and as an alias, with
// or without an entry of their own.
func TestTimesInTypes(t *testing.T) {
	list := []DataType{structure("S", 16, item("at", "DT", 19, 0, 4), item("after", "T_Delay", 19, 4, 4), item("long", "LTIME", 21, 8, 8)),
		{Name: "T_Delay", Type: "TIME", DataType: 19, Size: 4}}
	for name, types := range map[string]*Types{"without": table(t, list...), "with": table(t, append(list, DataType{Name: "DT", DataType: 19, Size: 4}, DataType{Name: "TIME", DataType: 19, Size: 4})...)} {
		want := map[string]any{"at": time.Unix(1798243200, 0).UTC(), "after": 90 * time.Second, "long": time.Nanosecond}
		b, err := types.Encode("S", want)
		if err != nil {
			t.Fatal(name, err)
		}
		got, err := types.Decode("S", b)
		if m, ok := got.(map[string]any); err != nil || !ok || m["at"] != want["at"] || m["after"] != want["after"] || m["long"] != want["long"] {
			t.Errorf("%s: %v, %v", name, got, err)
		}
	}
}
