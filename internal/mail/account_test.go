package mail

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAccountNormalize(t *testing.T) {
	a, err := Account{Provider: "gmail", User: " Me@Gmail.com ", Password: "abcd efgh ijkl mnop"}.Normalize()
	if err != nil || a.User != "me@gmail.com" || a.Password != "abcdefghijklmnop" {
		t.Fatalf("%+v %v", a, err)
	}
	if s := a.SMTP(); s.Host != "smtp.gmail.com" || s.Port != 465 || s.From != "me@gmail.com" {
		t.Fatalf("%+v", s)
	}
	for _, c := range []struct {
		a    Account
		want error
	}{
		{Account{Provider: "evil.example.com", User: "a@b.co", Password: "12345678"}, ErrUnknownProvider},
		{Account{Provider: "naver", User: "a", Password: "12345678"}, ErrAccountAddress},
		{Account{Provider: "naver", User: "a@b.co", Password: "short"}, ErrAccountPassword},
		{Account{Provider: "naver", User: "a@b.co", Password: "pass\r\nword"}, ErrAccountPassword},
		{Account{Provider: "naver", User: "a@b.co", Password: "비밀번호비밀번호"}, ErrAccountPassword},
	} {
		if _, err := c.a.Normalize(); !errors.Is(err, c.want) {
			t.Errorf("%+v: %v", c.a, err)
		}
	}
}

// Check signs in without sending; a wrong password is smtp_auth without the
// password in the error.
func TestSMTPCheck(t *testing.T) {
	s, got := smtpServer(t, true)
	if err := s.Check(t.Context()); err != nil {
		t.Fatal(err)
	}
	select {
	case m := <-got:
		t.Fatalf("a check sent %q", m)
	default:
	}
	s.Password = "wrong-secret"
	if err := s.Check(t.Context()); ErrorCode(err) != "smtp_auth" || strings.Contains(err.Error(), "wrong-secret") {
		t.Fatalf("%v", err)
	}
}

func TestDashboardAccount(t *testing.T) {
	dir, private := t.TempDir(), t.TempDir()
	o := Outbox{Dir: dir}
	acct := &Account{Provider: "gmail", User: "me@gmail.com", Password: "abcd efgh ijkl mnop"}
	if err := o.Configure(Request{ID: "req000001", Account: acct}); !errors.Is(err, ErrOff) {
		t.Fatalf("no mailer yet: %v", err)
	}
	env := &fake{}
	var checked *SMTP
	checkErr := error(nil)
	m := &Mailer{Dir: dir, SMTP: env, ConfigDir: private, check: func(_ context.Context, s *SMTP) error { checked = s; return checkErr }}
	once := func() {
		t.Helper()
		if err := m.Once(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	once()
	if st := o.Status(); !st.Configurable || st.Source != "" {
		t.Fatalf("%+v", st)
	}
	// A refused sign-in keeps nothing.
	checkErr = codedError{"smtp_auth", errors.New("x")}
	if err := o.Configure(Request{ID: "req000001", Account: acct}); err != nil {
		t.Fatal(err)
	}
	once()
	if st := o.Status(); st.Request == nil || st.Request.ID != "req000001" || st.Request.Result != "smtp_auth" || st.Source != "" {
		t.Fatalf("%+v", st)
	}
	if _, err := os.Stat(filepath.Join(private, accountFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a refused account was kept")
	}
	// Accepted: kept in the private directory only, used for mail.
	checkErr = nil
	if err := o.Configure(Request{ID: "req000002", Account: acct}); err != nil {
		t.Fatal(err)
	}
	once()
	st := o.Status()
	if st.Request.Result != "ok" || st.Source != SourceWeb || st.Account != "me@gmail.com" || checked.Host != "smtp.gmail.com" || checked.Password != "abcdefghijklmnop" {
		t.Fatalf("%+v %+v", st, checked)
	}
	if l, _ := filepath.Glob(filepath.Join(dir, "c-*")); len(l) != 0 {
		t.Fatal("request left in the shared outbox")
	}
	b, _ := os.ReadFile(filepath.Join(dir, statusFile))
	if strings.Contains(string(b), "abcdefghijklmnop") {
		t.Fatal("password in the status")
	}
	fi, err := os.Stat(filepath.Join(private, accountFile))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", fi, err)
	}
	// A restarted mailer reads it again.
	m2 := &Mailer{Dir: dir, SMTP: env, ConfigDir: private}
	if err := m2.Once(t.Context()); err != nil || o.Status().Source != SourceWeb {
		t.Fatalf("%v %+v", err, o.Status())
	}
	// Clearing goes back to WITHALBUM_SMTP_* (here a fake, so no address).
	if err := o.Configure(Request{ID: "req000003", Clear: true}); err != nil {
		t.Fatal(err)
	}
	once()
	if st := o.Status(); st.Request.Result != "ok" || st.Source != "" {
		t.Fatalf("%+v", st)
	}
	// A mailer without a private directory cannot keep one.
	m3 := &Mailer{Dir: dir, SMTP: env}
	if err := o.Configure(Request{ID: "req000004", Account: acct}); err != nil {
		t.Fatal(err)
	}
	if err := m3.Once(t.Context()); err != nil {
		t.Fatal(err)
	}
	if st := o.Status(); st.Configurable || st.Request.Result != "not_configurable" {
		t.Fatalf("%+v", st)
	}
	// Junk in the outbox is deleted without effect.
	_ = os.WriteFile(filepath.Join(dir, "c-junk.json"), []byte(`{"id":"../x","account":{}}`), 0o600)
	b, _ = json.Marshal(Request{ID: "ok", Clear: true})
	_ = os.WriteFile(filepath.Join(dir, "c-short.json"), b, 0o600)
	once()
	if l, _ := filepath.Glob(filepath.Join(dir, "c-*")); len(l) != 0 {
		t.Fatal("junk left")
	}
}
