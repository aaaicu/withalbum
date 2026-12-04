package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/aaaicu/withalbum/internal/mail"
)

// mailSender is how the server sends mail (M77): through a mailer's outbox
// (WITHALBUM_MAIL_OUTBOX, a server with no route out, Docker), or, for a
// server that runs directly, through a mailer inside this process whose
// queue and dashboard account live next to the config file (M79). Either
// way the account can be set in the dashboard; WITHALBUM_SMTP_* is the
// account used until then.
func mailSender(ctx context.Context, getenv func(string) string) (mail.Sender, error) {
	dir := strings.TrimSpace(getenv("WITHALBUM_MAIL_OUTBOX"))
	s, err := mail.FromEnv(getenv)
	switch {
	case err != nil:
		return nil, err
	case dir != "" && s != nil:
		return nil, errors.New("set WITHALBUM_MAIL_OUTBOX or WITHALBUM_SMTP_HOST, not both")
	case dir != "":
		return mail.Outbox{Dir: dir}, nil
	}
	var base mail.Sender = mail.Off{}
	if s != nil {
		base = s
	}
	cfg, err := configPath()
	if err != nil {
		log.Printf("mail: %v; the account can only be set in WITHALBUM_SMTP_*", err)
		return base, nil
	}
	root := filepath.Join(filepath.Dir(cfg), "mail")
	queue, account := filepath.Join(root, "queue"), filepath.Join(root, "account")
	for _, d := range []string{root, queue, account} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, fmt.Errorf("mail directory: %w", err)
		}
		if err := os.Chmod(d, 0o700); err != nil { // #nosec G302 -- a directory: owner only, needs x
			return nil, fmt.Errorf("mail directory: %w", err)
		}
	}
	m := &mail.Mailer{Dir: queue, SMTP: base, ConfigDir: account}
	if err := m.Once(ctx); err != nil {
		return nil, fmt.Errorf("mail: %w", err)
	}
	go loopMailer(ctx, m)
	return mail.Outbox{Dir: queue}, nil
}

func loopMailer(ctx context.Context, m *mail.Mailer) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
		if err := m.Once(ctx); err != nil {
			log.Printf("mailer: %v", err)
		}
	}
}

// runMailer is `withalbum-server mailer -outbox DIR [-account DIR]`: it sends
// what the server queued in DIR through the SMTP account set in the
// dashboard (kept in the -account directory) or in WITHALBUM_SMTP_*. In
// compose.yaml it is the "mailer" container: it shares the outbox, not a
// network, with the server, and alone keeps the SMTP password. It listens
// on nothing. Without an account it waits and tells the server mail is off.
func runMailer(args []string, getenv func(string) string, stderr io.Writer) int {
	fs := flag.NewFlagSet("mailer", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("outbox", "", "Directory shared with the server (required)")
	account := fs.String("account", "", "Private directory for the account set in the dashboard (not shared with the server)")
	if err := fs.Parse(args); err != nil || *dir == "" || fs.NArg() > 0 {
		return exitUsage
	}
	var sender mail.Sender = mail.Off{}
	if s, err := mail.FromEnv(getenv); err != nil {
		log.Printf("mailer: %v; WITHALBUM_SMTP_* is ignored", err)
	} else if s != nil {
		log.Printf("mailer: WITHALBUM_SMTP_* account on %s:%d", s.Host, s.Port)
		sender = s
	}
	if *account == "" {
		log.Print("mailer: no -account directory; the account cannot be set in the dashboard")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	m := &mail.Mailer{Dir: *dir, SMTP: sender, ConfigDir: *account}
	for {
		if err := m.Once(ctx); err != nil {
			log.Printf("mailer: %v", err)
		}
		select {
		case <-ctx.Done():
			return 0
		case <-time.After(2 * time.Second):
		}
	}
}
