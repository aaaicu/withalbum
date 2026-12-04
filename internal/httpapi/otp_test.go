package httpapi_test

import (
	"bytes"
	"encoding/base64"
	"image/png"
	"strings"
	"testing"
	"time"

	"github.com/aaaicu/withalbum/internal/auth/ratelimit"
	"github.com/aaaicu/withalbum/internal/auth/totp"
	"github.com/aaaicu/withalbum/internal/httpapi"
)

// TestTwoStepSignIn (M80): set up with a QR code, then a password alone is
// not enough; a code is used once; recovery codes work once; a temporary
// password sent by mail needs the code too, and a wrong code keeps the
// password.
func TestTwoStepSignIn(t *testing.T) {
	m := &fakeMail{}
	e := newAuthEnvOpts(t, httpapi.AuthOptions{Mail: m, RateLimit: ratelimit.Config{IPBurst: 100, PairFailures: 50, AccountFailures: 50}})
	tok := verifyAdmin(t, e, m)
	login := func(pw, otp, platform string) resp {
		return e.call(t, "POST", "/api/v1/auth/login", map[string]string{"login_name": adminMail, "password": pw,
			"device_name": "Test device", "platform": platform, "otp": otp}, nil)
	}
	st := e.call(t, "GET", "/api/v1/me/otp", nil, bearer(tok))
	if st.status != 200 || st.body["enabled"] != false {
		t.Fatalf("%d %s", st.status, st.raw)
	}
	wantStatus(t, "setup wrong password", e.call(t, "POST", "/api/v1/me/otp/start", map[string]string{"current_password": "nope nope"}, bearer(tok)), 403, "invalid_credentials")
	setup := e.call(t, "POST", "/api/v1/me/otp/start", map[string]string{"current_password": adminPassword}, bearer(tok))
	wantStatus(t, "setup", setup, 200, "")
	secret := setup.body["secret"].(string)
	if !strings.HasPrefix(setup.body["otpauth_uri"].(string), "otpauth://totp/WithAlbum:"+adminMail+"?") {
		t.Fatal(setup.raw)
	}
	b, _ := base64.StdEncoding.DecodeString(setup.body["qr_png"].(string))
	if img, err := png.Decode(bytes.NewReader(b)); err != nil || img.Bounds().Dx() < 200 {
		t.Fatalf("qr: %v", err)
	}
	code := func(d int64) string { c, _ := totp.Code(secret, totp.Step(time.Now())+d); return c }
	wantStatus(t, "confirm wrong", e.call(t, "POST", "/api/v1/me/otp/confirm", map[string]string{"code": "12345"}, bearer(tok)), 400, "otp_invalid")
	conf := e.call(t, "POST", "/api/v1/me/otp/confirm", map[string]string{"code": code(0)}, bearer(tok))
	wantStatus(t, "confirm", conf, 200, "")
	rec := conf.body["recovery_codes"].([]any)
	if len(rec) != totp.RecoveryCodes {
		t.Fatal(conf.raw)
	}
	// Password alone, wrong password, wrong code.
	wantStatus(t, "no code", login(adminPassword, "", "ios"), 401, "otp_required")
	wantStatus(t, "wrong password with code", login("nope nope", code(1), "ios"), 401, "invalid_credentials")
	wantStatus(t, "wrong code", login(adminPassword, "000000x", "ios"), 401, "otp_invalid")
	wantStatus(t, "code", login(adminPassword, code(1), "ios"), 200, "")
	wantStatus(t, "same code again", login(adminPassword, code(1), "ios"), 401, "otp_invalid")
	wantStatus(t, "recovery code", login(adminPassword, rec[0].(string), "web"), 200, "")
	wantStatus(t, "recovery code again", login(adminPassword, rec[0].(string), "web"), 401, "otp_invalid")
	// A temporary password needs the code; without it the old password stays.
	wantStatus(t, "reset", e.call(t, "POST", "/api/v1/admin/password-reset", map[string]string{"email": adminMail}, nil), 202, "")
	temp := m.last(t, 2).Secret
	wantStatus(t, "temporary without code", login(temp, "", "web"), 401, "otp_required")
	wantStatus(t, "temporary wrong code", login(temp, "123", "web"), 401, "otp_invalid")
	wantStatus(t, "old password still works", login(adminPassword, rec[1].(string), "ios"), 200, "")
	r := login(temp, rec[2].(string), "web")
	wantStatus(t, "temporary with code", r, 200, "")
	wantStatus(t, "old password ended", login(adminPassword, rec[3].(string), "ios"), 401, "invalid_credentials")
}

func enableOTP(t *testing.T, e *authEnv, tok string) (secret string, rec []any) {
	t.Helper()
	setup := e.call(t, "POST", "/api/v1/me/otp/start", map[string]string{"current_password": adminPassword}, bearer(tok))
	wantStatus(t, "setup", setup, 200, "")
	secret = setup.body["secret"].(string)
	c, _ := totp.Code(secret, totp.Step(time.Now()))
	conf := e.call(t, "POST", "/api/v1/me/otp/confirm", map[string]string{"code": c}, bearer(tok))
	wantStatus(t, "confirm", conf, 200, "")
	return secret, conf.body["recovery_codes"].([]any)
}

func TestTwoStepSignInOff(t *testing.T) {
	e, _ := newMailEnv(t)
	tok, _ := e.mustLogin(t, "root", adminPassword)
	_, rec := enableOTP(t, e, tok)
	wantStatus(t, "setup again", e.call(t, "POST", "/api/v1/me/otp/start", map[string]string{"current_password": adminPassword}, bearer(tok)), 409, "otp_enabled")
	off := func(pw, code string) resp {
		return e.call(t, "POST", "/api/v1/me/otp/delete", map[string]string{"current_password": pw, "code": code}, bearer(tok))
	}
	wantStatus(t, "no code", off(adminPassword, ""), 400, "otp_invalid")
	wantStatus(t, "wrong password", off("nope nope", rec[0].(string)), 403, "invalid_credentials")
	if r := off(adminPassword, rec[0].(string)); r.status != 204 {
		t.Fatalf("%d %s", r.status, r.raw)
	}
	e.mustLogin(t, "root", adminPassword)
	wantStatus(t, "off again", off(adminPassword, ""), 409, "otp_disabled")
}

func TestDashboardOTP(t *testing.T) {
	e := newACLEnv(t)
	page := string(do(t, e.Raw, "GET", "/", nil, nil).Body)
	for _, want := range []string{`id="otpRow"`, `id="loginOtp"`, `otp_required`, `id="otpCard"`, `/api/v1/me/otp/start`, `/api/v1/me/otp/confirm`, `/api/v1/me/otp/delete`, `admin disable-otp`} {
		if !strings.Contains(page, want) {
			t.Errorf("dashboard lacks %q", want)
		}
	}
}

// TestDashboardPhoneWidth: the rules that keep the page within a phone's
// width (checked in Chrome at 390px on every tab).
func TestDashboardPhoneWidth(t *testing.T) {
	e := newACLEnv(t)
	page := string(do(t, e.Raw, "GET", "/", nil, nil).Body)
	for _, want := range []string{
		".scroll { overflow-x: auto; position: relative; }", // hidden table labels stay inside
		".card.flush > .rows { margin: 0; }",                // album list in a flush card
		"#tlsInfo { overflow-wrap: anywhere; }",             // fingerprint
	} {
		if !strings.Contains(page, want) {
			t.Errorf("dashboard lacks %q", want)
		}
	}
}
