package httpapi_test

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestActivityReadMarks (2026-12-14): read marks of /me/activity are kept
// per account on the server: seen_at only moves forward, items at or
// before it go, items older than two weeks go, a later time is taken as
// now, and another account sees none of them.
func TestActivityReadMarks(t *testing.T) {
	e := newACLEnv(t)
	const path = "/api/v1/me/activity/read"
	get := func(login string) map[string]any {
		t.Helper()
		return wantJSON(t, "get "+login, e.as(t, login, "GET", path, nil, nil), 200)
	}
	post := func(login, body string) map[string]any {
		t.Helper()
		return wantJSON(t, "post "+login, e.asJSON(t, login, "POST", path, body), 200)
	}
	ids := func(m map[string]any) string {
		var out []string
		for _, it := range m["items"].([]any) {
			out = append(out, it.(map[string]any)["id"].(string))
		}
		return strings.Join(out, ",")
	}
	if m := get("viewer"); m["seen_at"] != nil || ids(m) != "" {
		t.Fatalf("empty %v", m)
	}
	now := time.Now().UTC()
	at := func(d time.Duration) string { return now.Add(d).Format(time.RFC3339Nano) }
	m := post("viewer", fmt.Sprintf(`{"items":[{"id":"a","created_at":%q},{"id":"b","created_at":%q},{"id":"old","created_at":%q}]}`,
		at(-2*time.Hour), at(-time.Hour), at(-15*24*time.Hour)))
	if m["seen_at"] != nil || ids(m) != "a,b" {
		t.Fatalf("items %v", m)
	}
	// Read up to between a and b: a goes, b stays.
	m = post("viewer", fmt.Sprintf(`{"seen_at":%q}`, at(-90*time.Minute)))
	if ids(m) != "b" || m["seen_at"] == nil {
		t.Fatalf("seen %v", m)
	}
	first := m["seen_at"].(string)
	// It does not move back.
	if m = post("viewer", fmt.Sprintf(`{"seen_at":%q}`, at(-3*time.Hour))); m["seen_at"] != first {
		t.Fatalf("moved back %v (was %s)", m, first)
	}
	// A time in the future is now.
	m = post("viewer", fmt.Sprintf(`{"seen_at":%q}`, at(48*time.Hour)))
	if s := m["seen_at"].(string); s <= first || s > at(time.Minute) || ids(m) != "" {
		t.Fatalf("future %v", m)
	}
	// Another phone of the same account sees it; another account does not.
	if m := get("viewer"); m["seen_at"] == nil {
		t.Fatalf("again %v", m)
	}
	if m := get("owner"); m["seen_at"] != nil || ids(m) != "" {
		t.Fatalf("other account %v", m)
	}
	// Bad input.
	for _, c := range []struct{ body, code string }{
		{`{"seen_at":"yesterday"}`, "invalid_time"},
		{`{"items":[{"id":"","created_at":"` + at(0) + `"}]}`, "invalid_item"},
		{`{"items":[` + strings.TrimSuffix(strings.Repeat(`{"id":"x","created_at":"`+at(0)+`"},`, 201), ",") + `]}`, "too_many_items"},
		{`[`, "invalid_json"},
	} {
		r := e.asJSON(t, "viewer", "POST", path, c.body)
		if r.Status != 400 || !strings.Contains(string(r.Body), c.code) {
			t.Errorf("%s: %d %s", c.code, r.Status, r.Body)
		}
	}
	if r := e.as(t, "viewer", "POST", path, []byte(`{}`), nil); r.Status != 415 {
		t.Errorf("no content type: %d", r.Status)
	}
}

// TestActivityReadKeepsNewest: at most 500 items per account, the newest.
func TestActivityReadKeepsNewest(t *testing.T) {
	e := newACLEnv(t)
	now := time.Now().UTC()
	for batch := 0; batch < 3; batch++ {
		var b strings.Builder
		b.WriteString(`{"items":[`)
		for i := 0; i < 200; i++ {
			if i > 0 {
				b.WriteByte(',')
			}
			n := batch*200 + i
			fmt.Fprintf(&b, `{"id":"i%03d","created_at":%q}`, n, now.Add(time.Duration(n-600)*time.Minute).Format(time.RFC3339Nano))
		}
		b.WriteString(`]}`)
		wantJSON(t, "post", e.asJSON(t, "viewer", "POST", "/api/v1/me/activity/read", b.String()), 200)
	}
	m := wantJSON(t, "get", e.as(t, "viewer", "GET", "/api/v1/me/activity/read", nil, nil), 200)
	items := m["items"].([]any)
	if len(items) != 500 || items[0].(map[string]any)["id"] != "i100" || items[499].(map[string]any)["id"] != "i599" {
		t.Fatalf("%d first %v last %v", len(items), items[0], items[len(items)-1])
	}
}
