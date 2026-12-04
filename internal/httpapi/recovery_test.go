package httpapi_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aaaicu/withalbum/internal/auth/ratelimit"
	"github.com/aaaicu/withalbum/internal/httpapi"
	"github.com/aaaicu/withalbum/internal/mail"
)

type fakeMail struct {
	mu   sync.Mutex
	off  bool
	err  error
	sent []mail.Message
}

func (f *fakeMail) Send(_ context.Context, m mail.Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err == nil {
		f.sent = append(f.sent, m)
	}
	return f.err
}
func (f *fakeMail) Status() mail.Status { return mail.Status{Configured: !f.off} }

// last waits for the n-th message.
func (f *fakeMail) last(t *testing.T, n int) mail.Message {
	t.Helper()
	for range 200 {
		f.mu.Lock()
		if len(f.sent) >= n {
			defer f.mu.Unlock()
			return f.sent[n-1]
		}
		f.mu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("mail %d was not sent", n)
	return mail.Message{}
}

func (f *fakeMail) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sent)
}

const adminMail = "boss@example.com"

func newMailEnv(t *testing.T) (*authEnv, *fakeMail) {
	m := &fakeMail{}
	return newAuthEnvOpts(t, httpapi.AuthOptions{Mail: m, RateLimit: ratelimit.Config{IPBurst: 100}}), m
}

func verifyAdmin(t *testing.T, e *authEnv, m *fakeMail) string {
	t.Helper()
	tok, _ := e.mustLogin(t, "root", adminPassword)
	wantStatus(t, "start", e.call(t, "POST", "/api/v1/admin/me/email", map[string]string{"email": "Boss@Example.com", "current_password": adminPassword}, bearer(tok)), 202, "")
	wantStatus(t, "confirm", e.call(t, "POST", "/api/v1/admin/me/email/confirm", map[string]string{"code": m.last(t, 1).Secret}, bearer(tok)), 200, "")
	return tok
}

func TestAdminEmailVerification(t *testing.T) {
	e, m := newMailEnv(t)
	tok, _ := e.mustLogin(t, "root", adminPassword)
	start := func(email, pw string) resp {
		return e.call(t, "POST", "/api/v1/admin/me/email", map[string]string{"email": email, "current_password": pw}, bearer(tok))
	}
	confirm := func(code string) resp {
		return e.call(t, "POST", "/api/v1/admin/me/email/confirm", map[string]string{"code": code}, bearer(tok))
	}
	wantStatus(t, "no code yet", confirm("123456"), 410, "code_expired")
	wantStatus(t, "bad address", start("boss", adminPassword), 400, "invalid_email")
	wantStatus(t, "wrong-password", start(adminMail, "nope nope"), 403, "invalid_credentials")
	m.off = true
	wantStatus(t, "mail off", start(adminMail, adminPassword), 503, "mail_unavailable")
	m.off = false
	wantStatus(t, "start", start(adminMail, adminPassword), 202, "")
	wantStatus(t, "cooldown", start(adminMail, adminPassword), 429, "rate_limited")
	code := m.last(t, 1)
	if code.Kind != mail.KindVerify || code.To != adminMail || len(code.Secret) != 6 {
		t.Fatalf("%+v", code)
	}
	wrong := "000000"
	if code.Secret == wrong {
		wrong = "000001"
	}
	for range 4 {
		wantStatus(t, "wrong code", confirm(wrong), 400, "code_invalid")
	}
	wantStatus(t, "fifth wrong code", confirm(wrong), 410, "code_expired")
	wantStatus(t, "used up", confirm(code.Secret), 410, "code_expired")
	// Until confirmed the old login name works and the address does not.
	wantStatus(t, "address unconfirmed", e.login(t, adminMail, adminPassword, "ios"), 401, "invalid_credentials")
	e.clock.Add(2 * time.Minute)
	wantStatus(t, "again", start(adminMail, adminPassword), 202, "")
	e.clock.Add(11 * time.Minute)
	wantStatus(t, "expired", confirm(m.last(t, 2).Secret), 410, "code_expired")
	wantStatus(t, "third", start(adminMail, adminPassword), 202, "")
	wantStatus(t, "confirm", confirm(m.last(t, 3).Secret), 200, "")
	wantStatus(t, "once", confirm(m.last(t, 3).Secret), 410, "code_expired")
	wantStatus(t, "old name", e.login(t, "root", adminPassword, "ios"), 401, "invalid_credentials")
	wantStatus(t, "e-mail", e.login(t, "BOSS@example.com", adminPassword, "ios"), 200, "")
	me := e.call(t, "GET", "/api/v1/me", nil, bearer(tok))
	if me.body["email_verified"] != true || me.body["mail_configured"] != true {
		t.Fatal(me.raw)
	}
	// A member has none of it.
	mtok, _ := e.mustLogin(t, "member", userPassword)
	wantStatus(t, "member", e.call(t, "POST", "/api/v1/admin/me/email", map[string]string{"email": "x@example.com", "current_password": userPassword}, bearer(mtok)), 403, "forbidden")
}

func reset(t *testing.T, e *authEnv, email string) resp {
	t.Helper()
	return e.call(t, "POST", "/api/v1/admin/password-reset", map[string]string{"email": email}, nil)
}

// cookies turns a web login into request headers.
func cookies(t *testing.T, r resp) map[string]string {
	t.Helper()
	wantStatus(t, "web login", r, 200, "")
	var cs []string
	csrf := ""
	for _, c := range r.header.Values("Set-Cookie") {
		kv, _, _ := strings.Cut(c, ";")
		cs = append(cs, kv)
		if k, v, _ := strings.Cut(kv, "="); k == "withalbum_csrf" {
			csrf = v
		}
	}
	return map[string]string{"Cookie": strings.Join(cs, "; "), "X-CSRF-Token": csrf}
}

func TestPasswordResetByMail(t *testing.T) {
	e, m := newMailEnv(t)
	tok := verifyAdmin(t, e, m)
	// Unknown addresses get the same answer and no mail.
	wantStatus(t, "unknown", reset(t, e, "nobody@example.com"), 202, "")
	wantStatus(t, "invalid", reset(t, e, "member"), 400, "invalid_email")
	wantStatus(t, "reset", reset(t, e, adminMail), 202, "")
	mm := m.last(t, 2)
	if mm.Kind != mail.KindReset || mm.To != adminMail {
		t.Fatalf("%+v", mm)
	}
	// Asking locks nobody out: the password and the sessions still work.
	wantStatus(t, "old session", e.call(t, "GET", "/api/v1/me", nil, bearer(tok)), 200, "")
	wantStatus(t, "old-password", e.login(t, adminMail, adminPassword, "ios"), 200, "")
	// The apps cannot use it.
	wantStatus(t, "app", e.login(t, adminMail, mm.Secret, "ios"), 401, "invalid_credentials")
	web := cookies(t, e.login(t, adminMail, strings.ToLower(mm.Secret), "web"))
	// Signing in with it ended the old password and every session.
	wantStatus(t, "old session ended", e.call(t, "GET", "/api/v1/me", nil, bearer(tok)), 401, "unauthorized")
	wantStatus(t, "old-password ended", e.login(t, adminMail, adminPassword, "ios"), 401, "invalid_credentials")
	me := e.call(t, "GET", "/api/v1/me", nil, web)
	if me.body["must_change_password"] != true {
		t.Fatal(me.raw)
	}
	for _, p := range []string{"GET /api/v1/folders", "GET /api/v1/admin/users", "POST /api/v1/folders", "GET /api/v1/me/devices", "PATCH /api/v1/me/settings", "POST /api/v1/admin/me/email", "GET /api/v1/nope"} {
		method, path, _ := strings.Cut(p, " ")
		wantStatus(t, p, e.call(t, method, path, map[string]string{}, web), 403, "password_change_required")
	}
	// Refreshing does not lift it.
	web = cookies(t, e.call(t, "POST", "/api/v1/auth/refresh", map[string]string{}, web))
	wantStatus(t, "after refresh", e.call(t, "GET", "/api/v1/folders", nil, web), 403, "password_change_required")
	set := func(pw string) resp {
		return e.call(t, "POST", "/api/v1/me/password", map[string]string{"new_password": pw}, web)
	}
	if r := set(mm.Secret); r.status != 400 || r.body["reason"] != "same_as_temporary" {
		t.Fatal(r.raw)
	}
	wantStatus(t, "short", set("short"), 400, "invalid_password")
	wantStatus(t, "set", set("fresh-pass 1"), 204, "")
	wantStatus(t, "free again", e.call(t, "GET", "/api/v1/folders", nil, web), 200, "")
	wantStatus(t, "temporary is void", e.login(t, adminMail, mm.Secret, "web"), 401, "invalid_credentials")
	wantStatus(t, "new-password", e.login(t, adminMail, "fresh-pass 1", "ios"), 200, "")
	// Afterwards the current password is asked for again.
	wantStatus(t, "no current", set("another-pass 1"), 403, "invalid_credentials")
}

func TestPasswordResetLimits(t *testing.T) {
	e, m := newMailEnv(t)
	// Not confirmed yet: no mail.
	wantStatus(t, "unconfirmed", reset(t, e, adminMail), 202, "")
	verifyAdmin(t, e, m)
	wantStatus(t, "first", reset(t, e, adminMail), 202, "")
	first := m.last(t, 2)
	wantStatus(t, "cooldown", reset(t, e, adminMail), 202, "")
	time.Sleep(100 * time.Millisecond)
	if m.count() != 2 {
		t.Fatalf("%d mails", m.count())
	}
	e.clock.Add(31 * time.Minute)
	wantStatus(t, "expired", e.login(t, adminMail, first.Secret, "web"), 401, "invalid_credentials")
	// A mail that could not be sent leaves no temporary password, and the
	// mails to one address are bounded.
	m.mu.Lock()
	m.err = mail.ErrOff
	m.mu.Unlock()
	last := 0
	for range 8 {
		last = reset(t, e, adminMail).status
	}
	if last != 429 {
		t.Fatalf("not limited: %d", last)
	}
	m.off = true
	wantStatus(t, "mail off", reset(t, e, "other@example.com"), 503, "mail_unavailable")
}

// TestMailAccountFromDashboard (M79): the account goes to the mailer's
// outbox once, after the administrator's password; the status shows the
// address only.
func TestMailAccountFromDashboard(t *testing.T) {
	dir := t.TempDir()
	mailer := &mail.Mailer{Dir: dir, SMTP: mail.Off{}, ConfigDir: t.TempDir()}
	if err := mailer.Once(t.Context()); err != nil {
		t.Fatal(err)
	}
	e := newAuthEnvOpts(t, httpapi.AuthOptions{Mail: mail.Outbox{Dir: dir}, RateLimit: ratelimit.Config{IPBurst: 100}})
	tok, _ := e.mustLogin(t, "root", adminPassword)
	set := func(body map[string]string) resp {
		return e.call(t, "PUT", "/api/v1/admin/server/mail/account", body, bearer(tok))
	}
	acct := func(pw string) map[string]string {
		return map[string]string{"provider": "gmail", "user": "Boss@Gmail.com", "password": "abcd efgh ijkl mnop", "current_password": pw}
	}
	st := e.call(t, "GET", "/api/v1/admin/server/mail", nil, bearer(tok))
	wantStatus(t, "status", st, 200, "")
	if !strings.Contains(st.raw, `"configurable":true`) || !strings.Contains(st.raw, `"gmail"`) {
		t.Fatalf("%s", st.body)
	}
	bad := acct(adminPassword)
	bad["provider"] = "smtp.evil.example"
	wantStatus(t, "provider", set(bad), 400, "unknown_provider")
	bad = acct(adminPassword)
	bad["password"] = "x"
	wantStatus(t, "app password", set(bad), 400, "invalid_app_password")
	wantStatus(t, "wrong password", set(acct("nope nope")), 403, "invalid_credentials")
	if l, _ := filepath.Glob(filepath.Join(dir, "c-*")); len(l) != 0 {
		t.Fatal("handed over without the password")
	}
	r := set(acct(adminPassword))
	wantStatus(t, "set", r, 202, "")
	l, _ := filepath.Glob(filepath.Join(dir, "c-*"))
	if len(l) != 1 {
		t.Fatalf("%v", l)
	}
	b, _ := os.ReadFile(l[0])
	if !strings.Contains(string(b), `"user":"boss@gmail.com"`) || !strings.Contains(string(b), "abcdefghijklmnop") {
		t.Fatalf("%s", b)
	}
	wantStatus(t, "clear", e.call(t, "POST", "/api/v1/admin/server/mail/account/delete", map[string]string{"current_password": adminPassword}, bearer(tok)), 202, "")
	if l, _ := filepath.Glob(filepath.Join(dir, "c-*")); len(l) != 1 {
		t.Fatalf("only the newest request is kept: %v", l)
	}
	// The mailer handles it; the status never carries the password.
	if err := mailer.Once(t.Context()); err != nil {
		t.Fatal(err)
	}
	st = e.call(t, "GET", "/api/v1/admin/server/mail", nil, bearer(tok))
	if strings.Contains(st.raw, "abcdefghijklmnop") || !strings.Contains(st.raw, `"result":"ok"`) {
		t.Fatalf("%s", st.body)
	}
	// A sender that cannot keep an account.
	e2, _ := newMailEnv(t)
	tok2, _ := e2.mustLogin(t, "root", adminPassword)
	wantStatus(t, "not configurable", e2.call(t, "PUT", "/api/v1/admin/server/mail/account", acct(adminPassword), bearer(tok2)), 409, "mail_not_configurable")
}
