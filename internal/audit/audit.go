// Package audit writes rows to the audit_log table.
//
// Record runs inside the caller's transaction, so an audited change and its
// audit row commit or roll back together. Entries must never carry secrets:
// Record refuses detail keys that look like passwords, hashes or tokens.
//
// Recorded so far: account changes (internal/users), logins (successful and
// failed, with the reason), login throttling (once per block), logout,
// device revocation and refresh-token reuse (internal/auth/session), and
// album sharing: invitations, role changes, removals, ownership transfers
// and archiving (internal/meta/sqlitestore).
package audit

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Result values of audit_log.result.
const (
	Allowed = "allowed"
	Denied  = "denied"
	Error   = "error"
)

// Entry is one audit_log row.
type Entry struct {
	ActorUserID string // "" when the actor is the server console (stored as NULL)
	Action      string // e.g. "account.create"
	TargetType  string // e.g. "user"
	TargetID    string
	Result      string // Allowed, Denied or Error
	Details     map[string]any
}

// ErrSecretDetail is returned for a detail key that may hold secret material.
var ErrSecretDetail = errors.New("audit: detail key may contain secret material")

var secretWords = []string{"password", "passwd", "hash", "token", "secret", "salt"}

// Record inserts e inside tx.
func Record(ctx context.Context, tx *sql.Tx, e Entry) error {
	if e.Action == "" || e.TargetType == "" {
		return errors.New("audit: action and target type are required")
	}
	switch e.Result {
	case Allowed, Denied, Error:
	default:
		return fmt.Errorf("audit: invalid result %q", e.Result)
	}
	var details sql.NullString
	if len(e.Details) > 0 {
		for k := range e.Details {
			lk := strings.ToLower(k)
			for _, w := range secretWords {
				if strings.Contains(lk, w) {
					return fmt.Errorf("%w: %q", ErrSecretDetail, k)
				}
			}
		}
		b, err := json.Marshal(e.Details)
		if err != nil {
			return fmt.Errorf("audit: details: %w", err)
		}
		details = sql.NullString{String: string(b), Valid: true}
	}
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return fmt.Errorf("audit: event id: %w", err)
	}
	actor := sql.NullString{String: e.ActorUserID, Valid: e.ActorUserID != ""}
	target := sql.NullString{String: e.TargetID, Valid: e.TargetID != ""}
	_, err := tx.ExecContext(ctx, `INSERT INTO audit_log
		(event_id, actor_user_id, action, target_type, target_id, result, occurred_at, details_json)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		hex.EncodeToString(id), actor, e.Action, e.TargetType, target, e.Result,
		time.Now().UTC().Format(time.RFC3339Nano), details)
	return err
}

const (
	// DeniedRetention is how long rows of refused requests are kept.
	DeniedRetention = 180 * 24 * time.Hour
	// MaxDenied bounds them whatever their age: failed logins can be
	// produced by anybody who reaches the server.
	MaxDenied = 100_000
)

// PruneDenied deletes the rows of refused requests older than
// DeniedRetention, and the oldest ones above limit. Rows of changes that
// were made ("allowed") are kept.
func PruneDenied(ctx context.Context, db *sql.DB, now time.Time, limit int) (int64, error) {
	var total int64
	for _, q := range []struct {
		sql string
		arg any
	}{
		{"DELETE FROM audit_log WHERE result = 'denied' AND occurred_at < ?", now.Add(-DeniedRetention).UTC().Format(time.RFC3339Nano)},
		{`DELETE FROM audit_log WHERE event_id IN (SELECT event_id FROM audit_log WHERE result = 'denied'
			ORDER BY occurred_at DESC LIMIT -1 OFFSET ?)`, limit},
	} {
		res, err := db.ExecContext(ctx, q.sql, q.arg)
		if err != nil {
			return total, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return total, err
		}
		total += n
	}
	return total, nil
}
