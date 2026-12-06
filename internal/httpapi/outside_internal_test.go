package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestOutsideSeen (M106): requests on the public route are told apart by
// the client address from the PROXY header — Tailscale addresses are the
// tailnet (private), anything else the internet (Funnel); other routes and
// loopback (no PROXY header) are not counted.
func TestOutsideSeen(t *testing.T) {
	var o outsideSeen
	now := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	send := func(route Route, addr string) {
		h := WithRoute(route, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { o.note(r, now) }))
		r := httptest.NewRequest("GET", "/api/v1/health", nil)
		r.RemoteAddr = addr
		h.ServeHTTP(httptest.NewRecorder(), r)
	}
	send(RouteDirect, "8.8.8.8:1000")
	send(RouteFunnel, "127.0.0.1:1000")
	if j := o.json(); j["last_tailnet_at"] != nil || j["last_internet_at"] != nil {
		t.Fatalf("counted %v", j)
	}
	send(RouteFunnel, "100.101.2.3:1000")
	if j := o.json(); j["last_tailnet_at"] != "2026-12-07T09:00:00Z" || j["last_internet_at"] != nil {
		t.Fatalf("tailnet %v", j)
	}
	now = now.Add(time.Minute)
	send(RouteFunnel, "[fd7a:115c:a1e0::5]:1000")
	send(RouteFunnel, "203.0.113.9:1000")
	j := o.json()
	if j["last_tailnet_at"] != "2026-12-07T09:01:00Z" || j["last_internet_at"] != "2026-12-07T09:01:00Z" {
		t.Fatalf("both %v", j)
	}
}
