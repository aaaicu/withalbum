package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/aaaicu/withalbum/internal/mail"
)

// mailSender is how the server sends mail (M77): through a mailer's outbox
// (WITHALBUM_MAIL_OUTBOX, a server with no route out), directly by SMTP
// (WITHALBUM_SMTP_*), or not at all.
func mailSender(getenv func(string) string) (mail.Sender, error) {
	dir := strings.TrimSpace(getenv("WITHALBUM_MAIL_OUTBOX"))
	s, err := mail.FromEnv(getenv)
	switch {
	case err != nil:
		return nil, err
	case dir != "" && s != nil:
		return nil, errors.New("set WITHALBUM_MAIL_OUTBOX or WITHALBUM_SMTP_HOST, not both")
	case dir != "":
		return mail.Outbox{Dir: dir}, nil
	case s != nil:
		return s, nil
	}
	return mail.Off{}, nil
}

// runMailer is `withalbum-server mailer -outbox DIR`: it sends what the server
// queued in DIR through the SMTP account in WITHALBUM_SMTP_*. In compose.yaml
// it is the "mailer" container: it shares that directory, not a network, with
// the server, and alone knows the SMTP password. It listens on nothing.
// Without an SMTP account it waits and tells the server mail is off.
func runMailer(args []string, getenv func(string) string, stderr io.Writer) int {
	fs := flag.NewFlagSet("mailer", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("outbox", "", "Directory shared with the server (required)")
	if err := fs.Parse(args); err != nil || *dir == "" || fs.NArg() > 0 {
		return exitUsage
	}
	var sender mail.Sender = mail.Off{}
	if s, err := mail.FromEnv(getenv); err != nil {
		log.Printf("mailer: %v; mail is off", err)
	} else if s == nil {
		log.Print("mailer: WITHALBUM_SMTP_HOST is not set; mail is off")
	} else {
		log.Printf("mailer: sending through %s:%d", s.Host, s.Port)
		sender = s
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	m := &mail.Mailer{Dir: *dir, SMTP: sender}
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
