// Package mail sends the two messages the server ever sends: the code that
// verifies an administrator's e-mail address and a temporary password (M77).
//
// A server that can reach the internet uses SMTP directly. A server with no
// route out (Docker) writes a Message into an Outbox directory; the "mailer"
// container, which alone knows the SMTP account, renders and sends it. A
// Message has no free text, so the outbox is not a channel to send arbitrary
// content out of the isolated server.
package mail

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"mime"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Kind is what a message is for.
type Kind string

const (
	KindVerify Kind = "verify" // Secret is the code
	KindReset  Kind = "reset"  // Secret is the temporary password
)

// Message is one mail to send.
type Message struct {
	Kind    Kind      `json:"kind"`
	To      string    `json:"to"`
	Secret  string    `json:"secret"`
	Expires time.Time `json:"expires"`
}

var (
	// ErrInvalidAddress: not a plain e-mail address.
	ErrInvalidAddress = errors.New("not an e-mail address")
	errInvalidMessage = errors.New("invalid mail message")

	addressRE = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9._%+-]{0,62}[a-z0-9_+-])?@(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)
	secretRE  = regexp.MustCompile(`^[0-9A-Za-z-]{6,24}$`)
)

// Address returns the normalized (trimmed, lower-case) form of a plain e-mail
// address. Nothing in it can break out of a mail header.
func Address(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if len(s) > 254 || strings.Contains(s, "..") || !addressRE.MatchString(s) {
		return "", ErrInvalidAddress
	}
	return s, nil
}

// Validate checks a message read from an outbox.
func (m Message) Validate() error {
	a, err := Address(m.To)
	if err != nil || a != m.To || !secretRE.MatchString(m.Secret) || (m.Kind != KindVerify && m.Kind != KindReset) {
		return errInvalidMessage
	}
	return nil
}

// render returns the message as sent by SMTP.
func (m Message) render(from string, now time.Time) []byte {
	minutes := max(1, int(m.Expires.Sub(now).Round(time.Minute)/time.Minute))
	subject, body := "", ""
	switch m.Kind {
	case KindVerify:
		subject = "위드앨범 이메일 확인 번호"
		body = fmt.Sprintf("위드앨범 서버 관리자 이메일 확인 번호예요.\n\n    %s\n\n관리 화면에 %d분 안에 입력해 주세요.\n직접 요청하지 않았다면 이 메일을 무시해 주세요.\n", m.Secret, minutes)
	case KindReset:
		subject = "위드앨범 임시 비밀번호"
		body = fmt.Sprintf("위드앨범 서버 관리자의 임시 비밀번호예요.\n\n    %s\n\n%d분 안에 관리 화면에서 이 비밀번호로 로그인하면, 새 비밀번호를 정해야 계속 쓸 수 있어요.\n로그인하기 전까지는 원래 비밀번호도 그대로예요. 직접 요청하지 않았다면 이 메일을 무시해 주세요.\n", m.Secret, minutes)
	}
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	_, domain, _ := strings.Cut(from, "@")
	var b strings.Builder
	for _, h := range [][2]string{
		{"From", mime.BEncoding.Encode("utf-8", "위드앨범") + " <" + from + ">"},
		{"To", "<" + m.To + ">"},
		{"Subject", mime.BEncoding.Encode("utf-8", subject)},
		{"Date", now.Format(time.RFC1123Z)},
		{"Message-ID", "<" + hex.EncodeToString(id) + "@" + domain + ">"},
		{"MIME-Version", "1.0"},
		{"Content-Type", "text/plain; charset=utf-8"},
		{"Content-Transfer-Encoding", "base64"},
		{"Auto-Submitted", "auto-generated"},
	} {
		b.WriteString(h[0] + ": " + h[1] + "\r\n")
	}
	b.WriteString("\r\n")
	enc := base64.StdEncoding.EncodeToString([]byte(body))
	for len(enc) > 76 {
		b.WriteString(enc[:76] + "\r\n")
		enc = enc[76:]
	}
	b.WriteString(enc + "\r\n")
	return []byte(b.String())
}

// Status is what is known about sending.
type Status struct {
	Configured bool       `json:"configured"`
	LastSentAt *time.Time `json:"last_sent_at,omitempty"`
	// LastError is a short code ("smtp_auth", "smtp_connect", "smtp_refused"),
	// empty when the last message was sent.
	LastError string `json:"last_error,omitempty"`
	// Account is the sending address (never the password) and Source where
	// it was set: SourceWeb (dashboard) or SourceEnv (WITHALBUM_SMTP_*).
	Account string `json:"account,omitempty"`
	Source  string `json:"source,omitempty"`
	// Configurable: the account can be set from the dashboard (M79).
	Configurable bool `json:"configurable,omitempty"`
	// Request is how the last dashboard request went.
	Request *RequestResult `json:"request,omitempty"`
}

// Sender sends messages.
type Sender interface {
	Send(ctx context.Context, m Message) error
	Status() Status
}

// Off is the Sender of a server without mail.
type Off struct{}

// ErrOff: mail is not configured.
var ErrOff = errors.New("mail is not configured")

func (Off) Send(context.Context, Message) error { return ErrOff }
func (Off) Status() Status                      { return Status{} }

const (
	statusFile = "status.json"
	// statusFresh is how long the mailer's status counts as "running".
	statusFresh = 2 * time.Minute
	maxAge      = 15 * time.Minute
	maxPending  = 50
)

type outboxStatus struct {
	Status
	At time.Time `json:"at"`
}

// Outbox hands messages to a mailer through a directory.
type Outbox struct{ Dir string }

// Send queues m. It fails when no mailer is running.
func (o Outbox) Send(_ context.Context, m Message) error {
	if err := m.Validate(); err != nil {
		return err
	}
	if !o.Status().Configured {
		return ErrOff
	}
	pending, err := filepath.Glob(filepath.Join(o.Dir, "m-*.json"))
	if err != nil {
		return err
	}
	if len(pending) >= maxPending {
		return errors.New("mail outbox is full")
	}
	b, err := json.Marshal(m) // #nosec G117 -- the mailer needs it; 0600 file, deleted once sent
	if err != nil {
		return err
	}
	return writeFile(o.Dir, "m-"+randomName()+".json", b)
}

// Status is what the mailer last wrote; not configured when it is not running.
func (o Outbox) Status() Status {
	s, _ := o.read()
	return s
}

func (o Outbox) read() (Status, bool) {
	b, err := os.ReadFile(filepath.Join(o.Dir, statusFile)) // #nosec G304 -- operator-configured directory
	if err != nil {
		return Status{}, false
	}
	var s outboxStatus
	if json.Unmarshal(b, &s) != nil || time.Since(s.At) > statusFresh {
		return Status{}, false
	}
	return s.Status, true
}

func randomName() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// writeFile writes name in dir so that a reader never sees a partial file.
func writeFile(dir, name string, b []byte) error {
	tmp := filepath.Join(dir, ".tmp-"+randomName())
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(dir, name)); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// Mailer sends what an Outbox queues.
type Mailer struct {
	Dir string
	// SMTP is the account of WITHALBUM_SMTP_* (Off without one).
	SMTP Sender
	// ConfigDir keeps the account set from the dashboard, which replaces
	// SMTP while it is set (M79). It must not be shared with the server.
	// Empty: the account cannot be set from the dashboard.
	ConfigDir string
	// PerHour bounds the messages sent in one hour; 0: 30.
	PerHour int
	// check signs in to an account before it is kept (tests replace it).
	check func(context.Context, *SMTP) error

	sent   []time.Time
	status Status
	retry  map[string]time.Time
	loaded bool
	web    *SMTP
}

func (m *Mailer) active() Sender {
	if m.web != nil {
		return m.web
	}
	return m.SMTP
}

// load reads the dashboard account once.
func (m *Mailer) load() {
	if m.loaded {
		return
	}
	m.loaded = true
	a, err := loadAccount(m.ConfigDir)
	if err != nil {
		log.Printf("mailer: dashboard account: %v; using WITHALBUM_SMTP_*", err)
		return
	}
	if a != nil {
		m.web = a.SMTP()
	}
}

// requests applies the newest dashboard request and deletes them all.
func (m *Mailer) requests(ctx context.Context) {
	files, _ := filepath.Glob(filepath.Join(m.Dir, requestPrefix+"*.json"))
	var newest string
	var at time.Time
	for _, f := range files {
		st, err := os.Lstat(f)
		if err == nil && st.Mode().IsRegular() && st.Size() <= 4096 && time.Since(st.ModTime()) < maxAge && (newest == "" || st.ModTime().After(at)) {
			newest, at = f, st.ModTime()
		}
	}
	var r Request
	ok := false
	if newest != "" {
		b, err := os.ReadFile(newest) // #nosec G304 -- listed above
		ok = err == nil && json.Unmarshal(b, &r) == nil && secretRE.MatchString(r.ID)
	}
	for _, f := range files {
		_ = os.Remove(f)
	}
	if !ok {
		return
	}
	result := m.apply(ctx, r)
	m.status.Request = &RequestResult{ID: r.ID, Result: result, At: time.Now().UTC()}
	log.Printf("mailer: dashboard request: %s", result)
}

func (m *Mailer) apply(ctx context.Context, r Request) string {
	if m.ConfigDir == "" {
		return "not_configurable"
	}
	if r.Clear {
		if err := saveAccount(m.ConfigDir, nil); err != nil {
			log.Printf("mailer: %v", err)
			return "save_failed"
		}
		m.web, m.status.LastError = nil, ""
		return "ok"
	}
	if r.Account == nil {
		return "invalid"
	}
	a, err := r.Account.Normalize()
	if err != nil {
		return err.Error()
	}
	s := a.SMTP()
	check := m.check
	if check == nil {
		check = func(ctx context.Context, s *SMTP) error { return s.Check(ctx) }
	}
	if err := check(ctx, s); err != nil {
		return ErrorCode(err)
	}
	if err := saveAccount(m.ConfigDir, &a); err != nil {
		log.Printf("mailer: %v", err)
		return "save_failed"
	}
	m.web, m.status.LastError = s, ""
	return "ok"
}

func (m *Mailer) describe() {
	m.status.Configurable = m.ConfigDir != ""
	m.status.Account, m.status.Source = "", ""
	switch {
	case m.web != nil:
		m.status.Account, m.status.Source = m.web.From, SourceWeb
	default:
		if s, ok := m.SMTP.(*SMTP); ok && s != nil {
			m.status.Account, m.status.Source = s.From, SourceEnv
		}
	}
}

// Once sends what is queued and writes the status. Messages older than
// 15 minutes and malformed ones are dropped.
func (m *Mailer) Once(ctx context.Context) error {
	if m.retry == nil {
		m.retry = map[string]time.Time{}
	}
	limit := m.PerHour
	if limit == 0 {
		limit = 30
	}
	m.load()
	m.requests(ctx)
	m.describe()
	sender := m.active()
	m.status.Configured = sender.Status().Configured
	now := time.Now()
	for len(m.sent) > 0 && now.Sub(m.sent[0]) > time.Hour {
		m.sent = m.sent[1:]
	}
	files, err := filepath.Glob(filepath.Join(m.Dir, "m-*.json"))
	if err != nil {
		return err
	}
	for _, f := range files {
		st, err := os.Lstat(f)
		if err != nil {
			continue
		}
		drop := func() { _ = os.Remove(f); delete(m.retry, f) }
		if !st.Mode().IsRegular() || st.Size() > 4096 || now.Sub(st.ModTime()) > maxAge {
			drop()
			continue
		}
		if now.Before(m.retry[f]) || !m.status.Configured || len(m.sent) >= limit {
			continue
		}
		b, err := os.ReadFile(f) // #nosec G304 -- listed above
		if err != nil {
			continue
		}
		var msg Message
		if json.Unmarshal(b, &msg) != nil || msg.Validate() != nil || now.After(msg.Expires) {
			drop()
			continue
		}
		if err := sender.Send(ctx, msg); err != nil {
			m.status.LastError = ErrorCode(err)
			m.retry[f] = now.Add(30 * time.Second)
			continue
		}
		m.sent = append(m.sent, now)
		m.status.LastSentAt, m.status.LastError = &now, ""
		drop()
	}
	b, err := json.Marshal(outboxStatus{Status: m.status, At: time.Now().UTC()})
	if err != nil {
		return err
	}
	return writeFile(m.Dir, statusFile, b)
}
