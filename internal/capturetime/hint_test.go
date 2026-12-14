package capturetime

import (
	"testing"
	"time"
)

func TestParseHint(t *testing.T) {
	now := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	for _, c := range []struct{ in, want, utc string }{
		{"2019-08-22T23:26:22+09:00", "2019-08-22T23:26:22+09:00", "2019-08-22T14:26:22Z"},
		{"2019-08-22T14:26:22Z", "2019-08-22T14:26:22Z", "2019-08-22T14:26:22Z"},
		{"2019-08-22T23:26:22.734+09:00", "2019-08-22T23:26:22+09:00", "2019-08-22T14:26:22Z"},
		{"2001-01-01T00:00:00-05:30", "2001-01-01T00:00:00-05:30", "2001-01-01T05:30:00Z"},
		{"2019-08-22T14:26:22+00:00", "2019-08-22T14:26:22+00:00", "2019-08-22T14:26:22Z"},
	} {
		got, ok := ParseHint(c.in, now)
		if !ok || got.String() != c.want {
			t.Errorf("ParseHint(%q) = %q %v, want %q", c.in, got.String(), ok, c.want)
			continue
		}
		if in, ok := got.Instant(); !ok || in.UTC().Format(time.RFC3339) != c.utc {
			t.Errorf("ParseHint(%q) instant = %v %v, want %s", c.in, in, ok, c.utc)
		}
	}
	for _, bad := range []string{"", "2019-08-22", "2019-08-22T23:26:22", "1899-12-31T23:59:59Z",
		"2026-12-17T00:00:01Z", "yesterday", "2019-08-22T23:26:22+09:00 extra text that goes on"} {
		if got, ok := ParseHint(bad, now); ok {
			t.Errorf("ParseHint(%q) = %q, want refused", bad, got.String())
		}
	}
}
