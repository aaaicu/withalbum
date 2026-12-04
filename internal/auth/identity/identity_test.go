package identity

import (
	"database/sql"
	"testing"
	"time"
)

// Links made while signing up store linked_at as RFC 3339 with any number of
// fraction digits; they must not read as the zero time (dashboard showed
// 0001-01-01 00:00).
func TestParseAcceptsBothLayouts(t *testing.T) {
	want := time.Date(2026, 12, 4, 7, 13, 5, 0, time.UTC)
	for _, s := range []string{
		"2026-12-04T07:13:05.000000Z", // timeLayout (Link)
		"2026-12-04T07:13:05Z",        // RFC 3339, no fraction
		"2026-12-04T07:13:05.000000000Z",
		"2026-12-04T16:13:05+09:00",
	} {
		got := parse(sql.NullString{String: s, Valid: true})
		if !got.Equal(want) {
			t.Errorf("parse(%q) = %v, want %v", s, got, want)
		}
		if got.Location() != time.UTC {
			t.Errorf("parse(%q) location %v, want UTC", s, got.Location())
		}
	}
	got := parse(sql.NullString{String: "2026-12-04T07:13:05.123456789Z", Valid: true})
	if got.Nanosecond() != 123456789 {
		t.Errorf("fraction lost: %v", got)
	}
	if !parse(sql.NullString{}).IsZero() || !parse(sql.NullString{String: "junk", Valid: true}).IsZero() {
		t.Error("NULL or junk must be the zero time")
	}
}
