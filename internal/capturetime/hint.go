package capturetime

import (
	"strings"
	"time"
)

// earliestHint is the earliest capture time a hint may name.
var earliestHint = time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC)

// ParseHint reads a capture time an app sends from the phone's photo
// library (2026-12-15): RFC 3339 with a zone ("2019-08-22T23:26:22+09:00"
// or "...Z"), fractions of a second dropped. A time without a zone, before
// 1900 or more than two days after now is refused (ok false). A "Z" time
// is a UTC instant (Kind UTC), any other an Offset time.
func ParseHint(s string, now time.Time) (Time, bool) {
	s = strings.TrimSpace(s)
	if len(s) < len("2006-01-02T15:04:05Z") || len(s) > 40 {
		return Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return Time{}, false
	}
	t = t.Truncate(time.Second)
	if t.Before(earliestHint) || t.After(now.Add(48*time.Hour)) {
		return Time{}, false
	}
	if strings.HasSuffix(s, "Z") || strings.HasSuffix(s, "z") {
		return Time{Kind: UTC, Wall: t.UTC()}, true
	}
	_, off := t.Zone()
	return Time{Kind: Offset, Wall: t.In(time.FixedZone("", off))}, true
}
