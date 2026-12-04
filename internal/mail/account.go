package mail

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net"
	"net/smtp"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Provider is a mail service an administrator can choose in the dashboard
// (M79). The host is fixed here, never taken from a request: a compromised
// server could otherwise make the mailer connect anywhere and carry data
// out in the user name. Other hosts are set in WITHALBUM_SMTP_* only.
type Provider struct {
	Host string
	Port int
}

// Providers are the services the dashboard offers.
var Providers = map[string]Provider{
	"gmail":  {"smtp.gmail.com", 465},
	"naver":  {"smtp.naver.com", 465},
	"daum":   {"smtp.daum.net", 465},
	"icloud": {"smtp.mail.me.com", 587},
}

// Account is an SMTP account set from the dashboard.
type Account struct {
	Provider string `json:"provider"`
	User     string `json:"user"`
	Password string `json:"password"`
}

// Account errors, with the code the API answers.
var (
	ErrUnknownProvider = errors.New("unknown_provider")
	ErrAccountAddress  = errors.New("invalid_email")
	ErrAccountPassword = errors.New("invalid_app_password")
)

// Normalize checks a and returns it with the address lower-cased and the
// spaces of an app password removed (Google shows them in groups of four).
func (a Account) Normalize() (Account, error) {
	if _, ok := Providers[a.Provider]; !ok {
		return a, ErrUnknownProvider
	}
	u, err := Address(a.User)
	if err != nil {
		return a, ErrAccountAddress
	}
	a.User = u
	a.Password = strings.ReplaceAll(strings.TrimSpace(a.Password), " ", "")
	if len(a.Password) < 8 || len(a.Password) > 128 {
		return a, ErrAccountPassword
	}
	for _, r := range a.Password {
		if r <= ' ' || r > '~' {
			return a, ErrAccountPassword
		}
	}
	return a, nil
}

// SMTP is the sender of a.
func (a Account) SMTP() *SMTP {
	p := Providers[a.Provider]
	return &SMTP{Host: p.Host, Port: p.Port, User: a.User, Password: a.Password, From: a.User}
}

// Check signs in to the SMTP server without sending anything.
func (s *SMTP) Check(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, smtpTimeout)
	defer cancel()
	c, closeFn, err := s.signIn(ctx)
	if err != nil {
		return err
	}
	defer closeFn()
	_ = c.Quit()
	return nil
}

// signIn connects, secures and authenticates.
func (s *SMTP) signIn(ctx context.Context) (*smtp.Client, func(), error) {
	conf := &tls.Config{ServerName: s.Host, MinVersion: tls.VersionTLS12}
	if s.tls != nil {
		conf = s.tls
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(s.Host, strconv.Itoa(s.Port)))
	if err != nil {
		return nil, nil, codedError{"smtp_connect", err}
	}
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	implicit := s.Port == 465
	if implicit {
		conn = tls.Client(conn, conf)
	}
	c, err := smtp.NewClient(conn, s.Host)
	if err != nil {
		conn.Close()
		return nil, nil, codedError{"smtp_connect", err}
	}
	closeFn := func() { c.Close(); conn.Close() }
	if !implicit {
		if err := c.StartTLS(conf); err != nil {
			closeFn()
			return nil, nil, codedError{"smtp_tls", err}
		}
	}
	if err := c.Auth(smtp.PlainAuth("", s.User, s.Password, s.Host)); err != nil {
		closeFn()
		return nil, nil, authError(err)
	}
	return c, closeFn, nil
}

// Request asks the mailer to set or clear the dashboard account. The server
// writes it into the outbox; the mailer checks the account, keeps it where
// the server cannot read it, and deletes the request.
type Request struct {
	ID      string   `json:"id"`
	Clear   bool     `json:"clear,omitempty"`
	Account *Account `json:"account,omitempty"`
}

// Account sources in Status.
const (
	SourceWeb = "web"
	SourceEnv = "env"
)

// Configurer is a Sender whose account can be set from the dashboard.
type Configurer interface {
	// Configure hands r to the mailer and returns at once; the result shows
	// in Status().Request once the mailer handled it.
	Configure(r Request) error
}

// RequestResult is how the mailer handled the last Request.
type RequestResult struct {
	ID string `json:"id"`
	// Result: "ok", or the code of the failed sign-in ("smtp_auth", ...).
	Result string    `json:"result"`
	At     time.Time `json:"at"`
}

const requestPrefix = "c-"

// Configure implements Configurer. Only the newest request is kept.
func (o Outbox) Configure(r Request) error {
	if !o.running() {
		return ErrOff
	}
	if r.Account != nil {
		a, err := r.Account.Normalize()
		if err != nil {
			return err
		}
		r.Account = &a
	} else if !r.Clear {
		return errors.New("empty mail request")
	}
	old, _ := filepath.Glob(filepath.Join(o.Dir, requestPrefix+"*.json"))
	for _, f := range old {
		_ = os.Remove(f)
	}
	b, err := json.Marshal(r) // #nosec G117 -- handed to the mailer once; 0600 file it deletes at once
	if err != nil {
		return err
	}
	return writeFile(o.Dir, requestPrefix+randomName()+".json", b)
}

// running: a mailer wrote its status lately (with or without an account).
func (o Outbox) running() bool {
	_, ok := o.read()
	return ok
}

// accountFile is where the mailer keeps the dashboard account, in a
// directory the server does not share.
const accountFile = "account.json"

func loadAccount(dir string) (*Account, error) {
	if dir == "" {
		return nil, nil
	}
	b, err := os.ReadFile(filepath.Join(dir, accountFile)) // #nosec G304 -- operator-configured directory
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var a Account
	if err := json.Unmarshal(b, &a); err != nil {
		return nil, err
	}
	a, err = a.Normalize()
	if err != nil {
		return nil, err
	}
	return &a, nil
}

func saveAccount(dir string, a *Account) error {
	if a == nil {
		err := os.Remove(filepath.Join(dir, accountFile))
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	b, err := json.Marshal(a) // #nosec G117 -- the mailer's own 0600 file
	if err != nil {
		return err
	}
	return writeFile(dir, accountFile, b)
}
