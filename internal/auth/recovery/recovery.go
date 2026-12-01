// Package recovery verifies an administrator's e-mail address and issues
// temporary passwords (M77). Codes and temporary passwords are stored as
// SHA-256 only and exist in plain text only in the mail.
package recovery

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/aaaicu/withalbum/internal/audit"
)

const (
	CodeTTL      = 10 * time.Minute
	CodeFailures = 5
	TempTTL      = 30 * time.Minute
	// Cooldown is the shortest time between two mails to one account.
	Cooldown = time.Minute

	tempAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789" // 32: 5 bits each
	tempLen      = 16
)

var (
	ErrCooldown    = errors.New("a mail was sent a moment ago")
	ErrCodeInvalid = errors.New("wrong code")
	ErrCodeExpired = errors.New("code expired or used up")
	ErrEmailTaken  = errors.New("e-mail address is already in use")
)

// Store keeps codes and temporary passwords in the account database.
type Store struct {
	db  *sql.DB
	now func() time.Time
}

// New returns a Store. now may be nil.
func New(db *sql.DB, now func() time.Time) *Store {
	if now == nil {
		now = time.Now
	}
	return &Store{db: db, now: now}
}

func fmtTime(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func hash(parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(h[:])
}

func equal(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

func recent(ctx context.Context, tx *sql.Tx, query, userID string, now time.Time) (bool, error) {
	var created string
	err := tx.QueryRowContext(ctx, query, userID).Scan(&created)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	t, err := time.Parse(time.RFC3339Nano, created)
	return err == nil && now.Sub(t) < Cooldown, nil
}

// StartEmail makes a code that verifies email for userID. It replaces an
// earlier code.
func (s *Store) StartEmail(ctx context.Context, userID, email string) (code string, expires time.Time, err error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", time.Time{}, err
	}
	code = fmt.Sprintf("%06d", n)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", time.Time{}, err
	}
	defer tx.Rollback()
	now := s.now()
	if r, err := recent(ctx, tx, "SELECT created_at FROM email_codes WHERE user_id = ?", userID, now); err != nil {
		return "", time.Time{}, err
	} else if r {
		return "", time.Time{}, ErrCooldown
	}
	if taken, err := emailTaken(ctx, tx, email, userID); err != nil {
		return "", time.Time{}, err
	} else if taken {
		return "", time.Time{}, ErrEmailTaken
	}
	expires = now.Add(CodeTTL)
	if _, err := tx.ExecContext(ctx, `INSERT INTO email_codes (user_id, email, code_sha256, created_at, expires_at, failures) VALUES (?, ?, ?, ?, ?, 0)
		ON CONFLICT(user_id) DO UPDATE SET email = excluded.email, code_sha256 = excluded.code_sha256, created_at = excluded.created_at,
		expires_at = excluded.expires_at, failures = 0`, userID, email, hash(userID, email, code), fmtTime(now), fmtTime(expires)); err != nil {
		return "", time.Time{}, err
	}
	if err := audit.Record(ctx, tx, audit.Entry{ActorUserID: userID, Action: "account.email_code", TargetType: "user", TargetID: userID,
		Result: audit.Allowed}); err != nil {
		return "", time.Time{}, err
	}
	return code, expires, tx.Commit()
}

// CancelEmail forgets the code (the mail could not be sent).
func (s *Store) CancelEmail(ctx context.Context, userID string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM email_codes WHERE user_id = ?", userID)
	return err
}

func emailTaken(ctx context.Context, tx *sql.Tx, email, exceptID string) (bool, error) {
	var n int
	err := tx.QueryRowContext(ctx, "SELECT count(*) FROM users WHERE login_name = ? AND user_id != ?", email, exceptID).Scan(&n)
	return n > 0, err
}

// ConfirmEmail makes the verified address the account's login name.
func (s *Store) ConfirmEmail(ctx context.Context, userID, code string) (email string, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var want, expires string
	var failures int
	err = tx.QueryRowContext(ctx, "SELECT email, code_sha256, expires_at, failures FROM email_codes WHERE user_id = ?", userID).
		Scan(&email, &want, &expires, &failures)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrCodeExpired
	}
	if err != nil {
		return "", err
	}
	exp, perr := time.Parse(time.RFC3339Nano, expires)
	if perr != nil || !s.now().Before(exp) || failures >= CodeFailures {
		return "", ErrCodeExpired
	}
	if !equal(hash(userID, email, code), want) {
		if _, err := tx.ExecContext(ctx, "UPDATE email_codes SET failures = failures + 1 WHERE user_id = ?", userID); err != nil {
			return "", err
		}
		if err := tx.Commit(); err != nil {
			return "", err
		}
		if failures+1 >= CodeFailures {
			return "", ErrCodeExpired
		}
		return "", ErrCodeInvalid
	}
	if taken, err := emailTaken(ctx, tx, email, userID); err != nil {
		return "", err
	} else if taken {
		return "", ErrEmailTaken
	}
	if _, err := tx.ExecContext(ctx, "UPDATE users SET login_name = ?, email_verified_at = ? WHERE user_id = ?", email, fmtTime(s.now()), userID); err != nil {
		return "", err
	}
	for _, q := range []string{"DELETE FROM email_codes WHERE user_id = ?", "DELETE FROM password_resets WHERE user_id = ?"} {
		if _, err := tx.ExecContext(ctx, q, userID); err != nil {
			return "", err
		}
	}
	if err := audit.Record(ctx, tx, audit.Entry{ActorUserID: userID, Action: "account.email_verified", TargetType: "user", TargetID: userID,
		Result: audit.Allowed}); err != nil {
		return "", err
	}
	return email, tx.Commit()
}

// StartReset makes a temporary password for the active administrator whose
// verified address is email; ok is false when there is none (or a mail was
// sent a moment ago). The account's password is not changed.
func (s *Store) StartReset(ctx context.Context, email string) (userID, temp string, expires time.Time, ok bool, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", "", time.Time{}, false, err
	}
	defer tx.Rollback()
	err = tx.QueryRowContext(ctx, `SELECT user_id FROM users WHERE login_name = ? AND email_verified_at IS NOT NULL AND status = 'active'
		AND server_role = 'SERVER_ADMIN' AND deleted_at IS NULL AND substr(password_hash, 1, 1) != '!'`, email).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", time.Time{}, false, nil
	}
	if err != nil {
		return "", "", time.Time{}, false, err
	}
	now := s.now()
	if r, err := recent(ctx, tx, "SELECT created_at FROM password_resets WHERE user_id = ?", userID, now); err != nil || r {
		return "", "", time.Time{}, false, err
	}
	if temp, err = newTemp(); err != nil {
		return "", "", time.Time{}, false, err
	}
	expires = now.Add(TempTTL)
	if _, err := tx.ExecContext(ctx, `INSERT INTO password_resets (user_id, temp_sha256, created_at, expires_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(user_id) DO UPDATE SET temp_sha256 = excluded.temp_sha256, created_at = excluded.created_at, expires_at = excluded.expires_at`,
		userID, hash(userID, normalizeTemp(temp)), fmtTime(now), fmtTime(expires)); err != nil {
		return "", "", time.Time{}, false, err
	}
	if err := audit.Record(ctx, tx, audit.Entry{ActorUserID: userID, Action: "account.password_reset_mail", TargetType: "user", TargetID: userID,
		Result: audit.Allowed}); err != nil {
		return "", "", time.Time{}, false, err
	}
	return userID, temp, expires, true, tx.Commit()
}

// CancelReset forgets the temporary password (the mail could not be sent).
func (s *Store) CancelReset(ctx context.Context, userID string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM password_resets WHERE user_id = ?", userID)
	return err
}

func newTemp() (string, error) {
	b := make([]byte, tempLen)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	var out strings.Builder
	for i, x := range b {
		if i > 0 && i%4 == 0 {
			out.WriteByte('-')
		}
		out.WriteByte(tempAlphabet[x%32])
	}
	return out.String(), nil
}

func normalizeTemp(s string) string {
	return strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(s), "-", ""))
}

// CheckTemp reports whether pw is the account's unexpired temporary password.
func (s *Store) CheckTemp(ctx context.Context, userID, pw string) (bool, error) {
	if len(pw) > 64 {
		return false, nil
	}
	var want, expires string
	err := s.db.QueryRowContext(ctx, "SELECT temp_sha256, expires_at FROM password_resets WHERE user_id = ?", userID).Scan(&want, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	exp, perr := time.Parse(time.RFC3339Nano, expires)
	return perr == nil && s.now().Before(exp) && equal(hash(userID, normalizeTemp(pw)), want), nil
}
