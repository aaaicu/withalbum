package mail

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func msg() Message {
	return Message{Kind: KindReset, To: "a@example.com", Secret: "ABCD-EFGH-JKLM-NPQR", Expires: time.Now().Add(30 * time.Minute)}
}

func TestAddress(t *testing.T) {
	if a, err := Address("  Mom@Example.COM "); err != nil || a != "mom@example.com" {
		t.Fatal(a, err)
	}
	for _, bad := range []string{"", "mom", "mom@", "@x.com", "a@b", "a b@x.com", "a@x.com\r\nBcc: z@x.com", "Mom <a@x.com>", "a..b@x.com", "a,b@x.com", "a@x..com", "a@-x.com", "한글@x.com"} {
		if _, err := Address(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestMessageValidate(t *testing.T) {
	if err := msg().Validate(); err != nil {
		t.Fatal(err)
	}
	for _, f := range []func(*Message){
		func(m *Message) { m.Kind = "other" }, func(m *Message) { m.Secret = "free text here" },
		func(m *Message) { m.Secret = strings.Repeat("A", 25) }, func(m *Message) { m.To = "A@example.com" },
	} {
		m := msg()
		f(&m)
		if m.Validate() == nil {
			t.Errorf("accepted %+v", m)
		}
	}
}

// smtpServer is a one-connection-at-a-time STARTTLS server that takes the
// password "right".
func smtpServer(t *testing.T, startTLS bool) (*SMTP, chan string) {
	t.Helper()
	hs := httptest.NewUnstartedServer(nil)
	hs.StartTLS()
	cert := hs.TLS.Certificates[0]
	pool := x509.NewCertPool()
	pool.AddCert(hs.Certificate())
	hs.Close()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	got := make(chan string, 4)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go serveSMTP(c, &tls.Config{Certificates: []tls.Certificate{cert}}, startTLS, got)
		}
	}()
	return &SMTP{Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port, User: "u", Password: "right", From: "me@example.com",
		tls: &tls.Config{RootCAs: pool, ServerName: "example.com"}}, got
}

func serveSMTP(c net.Conn, conf *tls.Config, startTLS bool, got chan string) {
	defer func() { c.Close() }()
	say := func(s string) { _, _ = c.Write([]byte(s + "\r\n")) }
	r := bufio.NewReader(c)
	say("220 test")
	secure := false
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		switch up := strings.ToUpper(strings.TrimSpace(line)); {
		case strings.HasPrefix(up, "EHLO"):
			say("250-test")
			if startTLS && !secure {
				say("250-STARTTLS")
			}
			say("250 AUTH PLAIN")
		case up == "STARTTLS" && startTLS:
			say("220 go")
			tc := tls.Server(c, conf)
			c, r, secure = tc, bufio.NewReader(tc), true
		case strings.HasPrefix(up, "AUTH PLAIN"):
			raw, _ := base64.StdEncoding.DecodeString(strings.Fields(line)[2])
			if !secure || string(raw) != "\x00u\x00right" {
				say("535 no " + string(raw))
				continue
			}
			say("235 ok")
		case strings.HasPrefix(up, "DATA"):
			say("354 go")
			var b strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil || l == ".\r\n" {
					break
				}
				b.WriteString(l)
			}
			got <- b.String()
			say("250 ok")
		case strings.HasPrefix(up, "QUIT"):
			say("221 bye")
			return
		default:
			say("250 ok")
		}
	}
}

func TestSMTPSend(t *testing.T) {
	s, got := smtpServer(t, true)
	if err := s.Send(t.Context(), msg()); err != nil {
		t.Fatal(err)
	}
	head, body, _ := strings.Cut(<-got, "\r\n\r\n")
	text, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(body, "\r\n", ""))
	if err != nil || !strings.Contains(string(text), "ABCD-EFGH-JKLM-NPQR") || !strings.Contains(string(text), "30분") {
		t.Fatalf("%v %s", err, text)
	}
	if !strings.Contains(head, "To: <a@example.com>") || !strings.Contains(head, "<me@example.com>") {
		t.Fatal(head)
	}
	if st := s.Status(); !st.Configured || st.LastSentAt == nil || st.LastError != "" {
		t.Fatalf("%+v", st)
	}
	s.Password = "wrong-secret"
	err = s.Send(t.Context(), msg())
	if ErrorCode(err) != "smtp_auth" || strings.Contains(err.Error(), "wrong-secret") {
		t.Fatalf("%v", err)
	}
}

// The password is never sent without TLS.
func TestSMTPNeedsTLS(t *testing.T) {
	s, _ := smtpServer(t, false)
	if err := s.Send(t.Context(), msg()); ErrorCode(err) != "smtp_tls" {
		t.Fatalf("%v", err)
	}
}

func TestFromEnv(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if s, err := FromEnv(env(nil)); s != nil || err != nil {
		t.Fatal(s, err)
	}
	s, err := FromEnv(env(map[string]string{"WITHALBUM_SMTP_HOST": "smtp.gmail.com", "WITHALBUM_SMTP_USER": "Me@Example.com", "WITHALBUM_SMTP_PASSWORD": "abcd efgh"}))
	if err != nil || s.Port != 465 || s.From != "me@example.com" || s.Password != "abcdefgh" {
		t.Fatalf("%+v %v", s, err)
	}
	for _, m := range []map[string]string{
		{"WITHALBUM_SMTP_HOST": "h", "WITHALBUM_SMTP_USER": "a@b.com"},
		{"WITHALBUM_SMTP_HOST": "h", "WITHALBUM_SMTP_USER": "nobody", "WITHALBUM_SMTP_PASSWORD": "x"},
		{"WITHALBUM_SMTP_HOST": "h", "WITHALBUM_SMTP_USER": "a@b.com", "WITHALBUM_SMTP_PASSWORD": "x", "WITHALBUM_SMTP_PORT": "0"},
	} {
		if _, err := FromEnv(env(m)); err == nil {
			t.Errorf("accepted %v", m)
		}
	}
}

type fake struct {
	sent []Message
	err  error
}

func (f *fake) Send(_ context.Context, m Message) error {
	if f.err == nil {
		f.sent = append(f.sent, m)
	}
	return f.err
}
func (f *fake) Status() Status { return Status{Configured: true} }

func TestOutboxAndMailer(t *testing.T) {
	dir := t.TempDir()
	o := Outbox{Dir: dir}
	if err := o.Send(t.Context(), msg()); !errors.Is(err, ErrOff) {
		t.Fatalf("no mailer yet: %v", err)
	}
	f := &fake{}
	m := &Mailer{Dir: dir, SMTP: f, PerHour: 2}
	once := func() {
		t.Helper()
		if err := m.Once(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	once()
	if err := o.Send(t.Context(), msg()); err != nil {
		t.Fatal(err)
	}
	// Free text and expired messages are dropped, not sent.
	for i, x := range []Message{{Kind: KindReset, To: "a@example.com", Secret: "a photo in base64?"}, func() Message { m := msg(); m.Expires = time.Now().Add(-time.Minute); return m }()} {
		b, _ := json.Marshal(x)
		if err := os.WriteFile(filepath.Join(dir, "m-bad"+string(rune('a'+i))+".json"), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	once()
	left := func() int { l, _ := filepath.Glob(filepath.Join(dir, "m-*")); return len(l) }
	if len(f.sent) != 1 || left() != 0 || o.Status().LastSentAt == nil {
		t.Fatalf("sent %d left %d", len(f.sent), left())
	}
	// A failure keeps the message and is reported.
	f.err = codedError{"smtp_auth", errors.New("x")}
	if err := o.Send(t.Context(), msg()); err != nil {
		t.Fatal(err)
	}
	once()
	if o.Status().LastError != "smtp_auth" || left() != 1 {
		t.Fatalf("%+v %d", o.Status(), left())
	}
	// The hourly limit holds messages back.
	f.err, m.retry = nil, nil
	if err := o.Send(t.Context(), msg()); err != nil {
		t.Fatal(err)
	}
	once()
	if len(f.sent) != 2 || left() != 1 {
		t.Fatalf("sent %d left %d", len(f.sent), left())
	}
	// A mailer that stopped is not "configured".
	b, _ := json.Marshal(outboxStatus{Status: Status{Configured: true}, At: time.Now().Add(-3 * time.Minute)})
	if err := writeFile(dir, statusFile, b); err != nil {
		t.Fatal(err)
	}
	if o.Status().Configured {
		t.Fatal("stale status")
	}
}
