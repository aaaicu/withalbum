package mail

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/smtp"
	"net/textproto"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// SMTP sends through an SMTP account, always over TLS: from the start on
// port 465, with STARTTLS (required) on any other port.
type SMTP struct {
	Host, User, Password, From string
	Port                       int

	tls *tls.Config // tests

	mu     sync.Mutex
	status Status
}

const smtpTimeout = 20 * time.Second

// FromEnv reads WITHALBUM_SMTP_HOST, _PORT (465), _USER, _PASSWORD (or
// _PASSWORD_FILE) and _FROM (the user). Without a host it returns nil, nil.
func FromEnv(getenv func(string) string) (*SMTP, error) {
	s := &SMTP{Host: strings.TrimSpace(getenv("WITHALBUM_SMTP_HOST")), User: strings.TrimSpace(getenv("WITHALBUM_SMTP_USER")),
		Password: getenv("WITHALBUM_SMTP_PASSWORD"), From: strings.TrimSpace(getenv("WITHALBUM_SMTP_FROM")), Port: 465}
	if s.Host == "" {
		return nil, nil
	}
	if p := strings.TrimSpace(getenv("WITHALBUM_SMTP_PORT")); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return nil, errors.New("WITHALBUM_SMTP_PORT must be a port number")
		}
		s.Port = n
	}
	if f := getenv("WITHALBUM_SMTP_PASSWORD_FILE"); s.Password == "" && f != "" {
		b, err := os.ReadFile(f) // #nosec G304 -- operator-configured path
		if err != nil {
			return nil, fmt.Errorf("WITHALBUM_SMTP_PASSWORD_FILE: %w", err)
		}
		s.Password = strings.TrimSpace(string(b))
	}
	if strings.EqualFold(s.Host, "smtp.gmail.com") {
		// Google shows app passwords in groups of four.
		s.Password = strings.ReplaceAll(s.Password, " ", "")
	}
	if s.From == "" {
		s.From = s.User
	}
	from, err := Address(s.From)
	if err != nil {
		return nil, errors.New("WITHALBUM_SMTP_FROM (or WITHALBUM_SMTP_USER) must be an e-mail address")
	}
	s.From = from
	if s.User == "" || s.Password == "" {
		return nil, errors.New("WITHALBUM_SMTP_USER and WITHALBUM_SMTP_PASSWORD are required with WITHALBUM_SMTP_HOST")
	}
	return s, nil
}

type codedError struct {
	code string
	err  error
}

func (e codedError) Error() string { return e.code + ": " + e.err.Error() }
func (e codedError) Unwrap() error { return e.err }

// ErrorCode is the short code of a failed Send.
func ErrorCode(err error) string {
	var c codedError
	if errors.As(err, &c) {
		return c.code
	}
	return "smtp_failed"
}

// Status implements Sender.
func (s *SMTP) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.status
	st.Configured = true
	return st
}

// Send implements Sender.
func (s *SMTP) Send(ctx context.Context, m Message) error {
	err := m.Validate()
	if err == nil {
		err = s.send(ctx, m)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.status.LastError = ErrorCode(err)
		return err
	}
	now := time.Now().UTC()
	s.status.LastSentAt, s.status.LastError = &now, ""
	return nil
}

func (s *SMTP) send(ctx context.Context, m Message) error {
	ctx, cancel := context.WithTimeout(ctx, smtpTimeout)
	defer cancel()
	conf := &tls.Config{ServerName: s.Host, MinVersion: tls.VersionTLS12}
	if s.tls != nil {
		conf = s.tls
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(s.Host, strconv.Itoa(s.Port)))
	if err != nil {
		return codedError{"smtp_connect", err}
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	implicit := s.Port == 465
	if implicit {
		conn = tls.Client(conn, conf)
	}
	c, err := smtp.NewClient(conn, s.Host)
	if err != nil {
		return codedError{"smtp_connect", err}
	}
	defer c.Close()
	if !implicit {
		if err := c.StartTLS(conf); err != nil {
			return codedError{"smtp_tls", err}
		}
	}
	if err := c.Auth(smtp.PlainAuth("", s.User, s.Password, s.Host)); err != nil {
		var te *textproto.Error
		if errors.As(err, &te) {
			// Never the server's text: some echo the credentials.
			return codedError{"smtp_auth", fmt.Errorf("sign-in refused (%d)", te.Code)}
		}
		return codedError{"smtp_auth", errors.New("sign-in failed")}
	}
	if err := c.Mail(s.From); err != nil {
		return codedError{"smtp_refused", err}
	}
	if err := c.Rcpt(m.To); err != nil {
		return codedError{"smtp_refused", err}
	}
	w, err := c.Data()
	if err != nil {
		return codedError{"smtp_refused", err}
	}
	if _, err := w.Write(m.render(s.From, time.Now())); err != nil {
		return codedError{"smtp_refused", err}
	}
	if err := w.Close(); err != nil {
		return codedError{"smtp_refused", err}
	}
	// The message is accepted; a failing QUIT changes nothing.
	_ = c.Quit()
	return nil
}
