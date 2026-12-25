package httpapi_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/aaaicu/withalbum/internal/auth/ratelimit"
	"github.com/aaaicu/withalbum/internal/httpapi"
)

// M109: a browser asks, the app approves with the code, the browser gets a
// cookie session of the approving account.
func TestWebSignInApprovedInApp(t *testing.T) {
	e := newAuthEnv(t, ratelimit.Config{})
	app, _ := e.mustLogin(t, "member", userPassword)
	chrome := map[string]string{"User-Agent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36"}
	start := func() (string, string) {
		r := e.call(t, "POST", "/api/v1/auth/web-sign-in", map[string]string{"device_name": "Dashboard", "platform": "web"}, chrome)
		wantStatus(t, "start", r, 201, "")
		code := r.body["code"].(string)
		if len(code) != 6 || strings.Trim(code, "0123456789") != "" {
			t.Fatalf("code %q", code)
		}
		return r.body["request_id"].(string), code
	}
	poll := func(id string) resp {
		return e.call(t, "POST", "/api/v1/auth/web-sign-in/poll", map[string]string{"request_id": id}, nil)
	}
	wantStatus(t, "app platform refused", e.call(t, "POST", "/api/v1/auth/web-sign-in", map[string]string{"device_name": "x", "platform": "ios"}, nil), 400, "invalid_device")

	id, code := start()
	if r := poll(id); r.body["status"] != "pending" || r.header.Get("Set-Cookie") != "" {
		t.Fatalf("pending: %s", r.raw)
	}
	wantStatus(t, "wrong code", e.call(t, "POST", "/api/v1/me/web-sign-ins/lookup", map[string]string{"code": "000000x"}, bearer(app)), 404, "code_not_found")
	wantStatus(t, "no session", e.call(t, "POST", "/api/v1/me/web-sign-ins/lookup", map[string]string{"code": code}, nil), 401, "")
	look := e.call(t, "POST", "/api/v1/me/web-sign-ins/lookup", map[string]string{"code": code[:3] + " " + code[3:]}, bearer(app))
	wantStatus(t, "lookup", look, 200, "")
	if look.body["browser"] != "Chrome · Windows" || look.body["ip"] == "" {
		t.Fatalf("lookup %s", look.raw)
	}
	// A browser session cannot approve.
	web := e.login(t, "member", userPassword, "web")
	jar := cookieHeader((&http.Response{Header: web.header}).Cookies())
	wantStatus(t, "browser approves", e.call(t, "POST", "/api/v1/me/web-sign-ins/approve", map[string]string{"code": code},
		map[string]string{"Cookie": jar, "X-CSRF-Token": web.body["csrf_token"].(string)}), 403, "app_session_required")

	wantStatus(t, "approve", e.call(t, "POST", "/api/v1/me/web-sign-ins/approve", map[string]string{"code": code}, bearer(app)), 204, "")
	wantStatus(t, "code used up", e.call(t, "POST", "/api/v1/me/web-sign-ins/approve", map[string]string{"code": code}, bearer(app)), 404, "code_not_found")
	r := poll(id)
	if r.status != 200 || r.body["status"] != "approved" || r.body["token_type"] != "cookie" || r.body["access_token"] != nil {
		t.Fatalf("approved: %s", r.raw)
	}
	if u := r.body["user"].(map[string]any); u["user_id"] != e.member.ID {
		t.Fatalf("user %v", u)
	}
	cookies := cookieHeader((&http.Response{Header: r.header}).Cookies())
	wantStatus(t, "dashboard session", e.call(t, "GET", "/api/v1/me", nil, map[string]string{"Cookie": cookies}), 200, "")
	if r := poll(id); r.body["status"] != "expired" || r.header.Get("Set-Cookie") != "" {
		t.Fatalf("second poll made a session: %s", r.raw)
	}
	var n int
	if err := e.db.QueryRow(`SELECT count(*) FROM audit_log WHERE action = 'auth.login' AND actor_user_id = ?
		AND details_json LIKE '%app_approval%' AND details_json LIKE '%approved_by_device%'`, e.member.ID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("audit %d %v", n, err)
	}

	// Denied, and expired after five minutes.
	id2, code2 := start()
	wantStatus(t, "deny", e.call(t, "POST", "/api/v1/me/web-sign-ins/deny", map[string]string{"code": code2}, bearer(app)), 204, "")
	if r := poll(id2); r.body["status"] != "denied" || r.header.Get("Set-Cookie") != "" {
		t.Fatalf("denied: %s", r.raw)
	}
	id3, code3 := start()
	e.clock.Add(6 * time.Minute)
	wantStatus(t, "expired code", e.call(t, "POST", "/api/v1/me/web-sign-ins/approve", map[string]string{"code": code3}, bearer(app)), 404, "code_not_found")
	if r := poll(id3); r.body["status"] != "expired" {
		t.Fatalf("expired: %s", r.raw)
	}
	if r := poll("not-a-request"); r.body["status"] != "expired" {
		t.Fatalf("unknown: %s", r.raw)
	}
}

// Wrong codes are rate limited per account.
func TestWebSignInGuessLimited(t *testing.T) {
	e := newAuthEnv(t, ratelimit.Config{PairFailures: 3, Window: time.Minute})
	app, _ := e.mustLogin(t, "member", userPassword)
	for range 3 {
		wantStatus(t, "guess", e.call(t, "POST", "/api/v1/me/web-sign-ins/lookup", map[string]string{"code": "123456"}, bearer(app)), 404, "code_not_found")
	}
	wantStatus(t, "limited", e.call(t, "POST", "/api/v1/me/web-sign-ins/lookup", map[string]string{"code": "123456"}, bearer(app)), 429, "rate_limited")
}

// TestWebSignInAddressInContainer (M129): in Docker every connection from
// home has the forwarding container's address; the person approving is not
// shown it as if it were the browser's.
func TestWebSignInAddressInContainer(t *testing.T) {
	for _, c := range []struct {
		container bool
		want      string
	}{{false, "192.168.0.20"}, {true, ""}} {
		e := newACLEnvWith(t, func(cfg *httpapi.Config) { cfg.Container = c.container })
		start := wantJSON(t, "start", e.adminFrom(t, "root", lanPC, "POST", "/api/v1/auth/web-sign-in",
			`{"device_name":"Dashboard","platform":"web"}`), 201)
		look := wantJSON(t, "lookup", e.adminFrom(t, "root", lanPC, "POST", "/api/v1/me/web-sign-ins/lookup",
			`{"code":"`+start["code"].(string)+`"}`), 200)
		if ip, ok := look["ip"].(string); !ok || ip != c.want {
			t.Errorf("container %v: address %v, want %q", c.container, look["ip"], c.want)
		}
	}
}
