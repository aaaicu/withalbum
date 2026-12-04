// Package totp is two-step sign-in with an authenticator app (RFC 6238:
// HMAC-SHA1, 6 digits, 30 seconds; Google Authenticator and the like), with
// one-time recovery codes (M80).
//
// The secret is stored as is: the server must compute the codes. Recovery
// codes are stored as SHA-256 only. A code is never accepted twice: the
// last accepted time step is kept per account.
package totp

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" // #nosec G505 -- RFC 6238 with the authenticator apps' default; HMAC-SHA1 is not affected by SHA-1 collisions
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/aaaicu/withalbum/internal/audit"
)

const (
	Period        = 30 * time.Second
	Digits        = 6
	SetupTTL      = 10 * time.Minute
	SetupFailures = 5
	RecoveryCodes = 10
	// Issuer is the name the authenticator app shows.
	Issuer = "WithAlbum"
)

var (
	ErrRequired = errors.New("totp: code required")
	ErrInvalid  = errors.New("totp: invalid code")
	ErrNoSetup  = errors.New("totp: no setup in progress")
	ErrEnabled  = errors.New("totp: already enabled")
	ErrDisabled = errors.New("totp: not enabled")
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewSecret returns a random 160-bit secret in base32.
func NewSecret() (string, error) {
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return b32.EncodeToString(b), nil
}

// Code is the code of secret at time step n.
func Code(secret string, n int64) (string, error) {
	key, err := b32.DecodeString(secret)
	if err != nil {
		return "", err
	}
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(n)) // #nosec G115 -- time steps are positive
	m := hmac.New(sha1.New, key)
	m.Write(msg[:])
	sum := m.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	v := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", v%1_000_000), nil
}

// Step is the time step of t.
func Step(t time.Time) int64 { return t.Unix() / int64(Period/time.Second) }

// match returns the step (now -1, 0 or +1, newer than after) whose code is
// code.
func match(secret, code string, now time.Time, after int64) (int64, bool) {
	if len(code) != Digits {
		return 0, false
	}
	cur := Step(now)
	found, step := 0, int64(0)
	for _, n := range []int64{cur - 1, cur, cur + 1} {
		want, err := Code(secret, n)
		if err != nil {
			return 0, false
		}
		if subtle.ConstantTimeCompare([]byte(want), []byte(code)) == 1 && n > after {
			found, step = 1, n
		}
	}
	return step, found == 1
}

// URI is the otpauth:// address the QR code carries.
func URI(secret, account string) string {
	label := url.PathEscape(Issuer + ":" + account)
	q := url.Values{"secret": {secret}, "issuer": {Issuer}, "algorithm": {"SHA1"}, "digits": {"6"}, "period": {"30"}}
	return "otpauth://totp/" + label + "?" + q.Encode()
}

// normalize removes spaces and dashes and upper-cases a typed code.
func normalize(code string) string {
	return strings.ToUpper(strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(code)))
}

func hashCode(userID, code string) string {
	h := sha256.Sum256([]byte(userID + "\x00" + normalize(code)))
	return hex.EncodeToString(h[:])
}

// Store keeps the secrets.
type Store struct {
	db  *sql.DB
	now func() time.Time
}

// New returns a Store; now may be nil.
func New(db *sql.DB, now func() time.Time) *Store {
	if now == nil {
		now = time.Now
	}
	return &Store{db: db, now: now}
}

func fmtTime(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

// State is an account's two-step sign-in.
type State struct {
	Enabled      bool
	EnabledAt    time.Time
	RecoveryLeft int
}

// State reads userID's state.
func (s *Store) State(ctx context.Context, userID string) (State, error) {
	var secret, at sql.NullString
	if err := s.db.QueryRowContext(ctx, "SELECT totp_secret, totp_enabled_at FROM users WHERE user_id = ?", userID).Scan(&secret, &at); err != nil {
		return State{}, err
	}
	st := State{Enabled: secret.Valid}
	if !st.Enabled {
		return st, nil
	}
	st.EnabledAt, _ = time.Parse(time.RFC3339Nano, at.String)
	err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM totp_recovery_codes WHERE user_id = ? AND used_at IS NULL", userID).Scan(&st.RecoveryLeft)
	return st, err
}

// Start makes a new secret to confirm with a code within SetupTTL.
func (s *Store) Start(ctx context.Context, userID string) (secret string, expires time.Time, err error) {
	st, err := s.State(ctx, userID)
	if err != nil {
		return "", time.Time{}, err
	}
	if st.Enabled {
		return "", time.Time{}, ErrEnabled
	}
	if secret, err = NewSecret(); err != nil {
		return "", time.Time{}, err
	}
	now := s.now()
	expires = now.Add(SetupTTL)
	_, err = s.db.ExecContext(ctx, `INSERT INTO totp_pending (user_id, secret, created_at, expires_at, failures) VALUES (?, ?, ?, ?, 0)
		ON CONFLICT(user_id) DO UPDATE SET secret = excluded.secret, created_at = excluded.created_at, expires_at = excluded.expires_at, failures = 0`,
		userID, secret, fmtTime(now), fmtTime(expires))
	return secret, expires, err
}

// Confirm turns two-step sign-in on when code matches the pending secret and
// returns the recovery codes (shown once).
func (s *Store) Confirm(ctx context.Context, userID, code string) ([]string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var secret, expires string
	var failures int
	err = tx.QueryRowContext(ctx, "SELECT secret, expires_at, failures FROM totp_pending WHERE user_id = ?", userID).Scan(&secret, &expires, &failures)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNoSetup
	}
	if err != nil {
		return nil, err
	}
	now := s.now()
	if exp, perr := time.Parse(time.RFC3339Nano, expires); perr != nil || !now.Before(exp) || failures >= SetupFailures {
		if _, err := tx.ExecContext(ctx, "DELETE FROM totp_pending WHERE user_id = ?", userID); err != nil {
			return nil, err
		}
		return nil, errors.Join(ErrNoSetup, tx.Commit())
	}
	step, ok := match(secret, normalize(code), now, 0)
	if !ok {
		if _, err := tx.ExecContext(ctx, "UPDATE totp_pending SET failures = failures + 1 WHERE user_id = ?", userID); err != nil {
			return nil, err
		}
		return nil, errors.Join(ErrInvalid, tx.Commit())
	}
	if _, err := tx.ExecContext(ctx, "UPDATE users SET totp_secret = ?, totp_enabled_at = ?, totp_last_step = ? WHERE user_id = ? AND totp_secret IS NULL",
		secret, fmtTime(now), step, userID); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM totp_pending WHERE user_id = ?", userID); err != nil {
		return nil, err
	}
	codes, err := newRecoveryCodes(ctx, tx, userID)
	if err != nil {
		return nil, err
	}
	if err := audit.Record(ctx, tx, audit.Entry{ActorUserID: userID, Action: "account.totp_enabled", TargetType: "user", TargetID: userID, Result: audit.Allowed}); err != nil {
		return nil, err
	}
	return codes, tx.Commit()
}

const recoveryAlphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"

func newRecoveryCodes(ctx context.Context, tx *sql.Tx, userID string) ([]string, error) {
	if _, err := tx.ExecContext(ctx, "DELETE FROM totp_recovery_codes WHERE user_id = ?", userID); err != nil {
		return nil, err
	}
	codes := make([]string, 0, RecoveryCodes)
	for range RecoveryCodes {
		b := make([]byte, 10)
		if _, err := rand.Read(b); err != nil {
			return nil, err
		}
		var sb strings.Builder
		for i, c := range b {
			if i == 5 {
				sb.WriteByte('-')
			}
			sb.WriteByte(recoveryAlphabet[int(c)%len(recoveryAlphabet)])
		}
		code := sb.String()
		if _, err := tx.ExecContext(ctx, "INSERT INTO totp_recovery_codes (user_id, code_sha256) VALUES (?, ?)", userID, hashCode(userID, code)); err != nil {
			return nil, err
		}
		codes = append(codes, code)
	}
	return codes, nil
}

// Check is the second step of a sign-in: nil when two-step sign-in is off,
// or code is a fresh code or an unused recovery code; ErrRequired when it
// is on and code is empty; ErrInvalid otherwise.
func (s *Store) Check(ctx context.Context, userID, code string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var secret sql.NullString
	var last int64
	if err := tx.QueryRowContext(ctx, "SELECT totp_secret, totp_last_step FROM users WHERE user_id = ?", userID).Scan(&secret, &last); err != nil {
		return err
	}
	if !secret.Valid {
		return nil
	}
	code = normalize(code)
	if code == "" {
		return ErrRequired
	}
	if step, ok := match(secret.String, code, s.now(), last); ok {
		res, err := tx.ExecContext(ctx, "UPDATE users SET totp_last_step = ? WHERE user_id = ? AND totp_last_step < ?", step, userID, step)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrInvalid
		}
		return tx.Commit()
	}
	if len(code) != 10 {
		return ErrInvalid
	}
	res, err := tx.ExecContext(ctx, "UPDATE totp_recovery_codes SET used_at = ? WHERE user_id = ? AND code_sha256 = ? AND used_at IS NULL",
		fmtTime(s.now()), userID, hashCode(userID, code))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrInvalid
	}
	if err := audit.Record(ctx, tx, audit.Entry{ActorUserID: userID, Action: "account.totp_recovery_used", TargetType: "user", TargetID: userID, Result: audit.Allowed}); err != nil {
		return err
	}
	return tx.Commit()
}

// Disable turns two-step sign-in off. actorID is "" for the console.
func (s *Store) Disable(ctx context.Context, actorID, userID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, "UPDATE users SET totp_secret = NULL, totp_enabled_at = NULL, totp_last_step = 0 WHERE user_id = ? AND totp_secret IS NOT NULL", userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrDisabled
	}
	for _, q := range []string{"DELETE FROM totp_recovery_codes WHERE user_id = ?", "DELETE FROM totp_pending WHERE user_id = ?"} {
		if _, err := tx.ExecContext(ctx, q, userID); err != nil {
			return err
		}
	}
	if err := audit.Record(ctx, tx, audit.Entry{ActorUserID: actorID, Action: "account.totp_disabled", TargetType: "user", TargetID: userID, Result: audit.Allowed}); err != nil {
		return err
	}
	return tx.Commit()
}
