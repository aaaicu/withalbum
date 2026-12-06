package session

import (
	"context"
	"database/sql"
	"errors"
)

// MethodAppApproval is the audit method of a browser session that a
// signed-in app approved (M109).
const MethodAppApproval = "app_approval"

// SignInApproved creates a device and session for userID after one of the
// account's own app sessions approved the sign-in (M109): the dashboard
// of an account without a password (signed up with Google or Apple) has
// no other way in. A disabled or deleted account is ErrInvalidCredentials,
// recorded in the audit log like a refused password login.
func (s *Service) SignInApproved(ctx context.Context, userID, approverDeviceID string, req LoginRequest) (Tokens, Identity, error) {
	if err := ValidateDevice(req.DeviceName, req.Platform); err != nil {
		return Tokens{}, Identity{}, err
	}
	req.Method = MethodAppApproval
	var status string
	var deleted sql.NullString
	err := s.db.QueryRowContext(ctx, "SELECT status, deleted_at FROM users WHERE user_id = ?", userID).Scan(&status, &deleted)
	if errors.Is(err, sql.ErrNoRows) {
		return Tokens{}, Identity{}, ErrInvalidCredentials
	}
	if err != nil {
		return Tokens{}, Identity{}, err
	}
	if status != "active" || deleted.Valid {
		if err := s.auditSignInFailure(ctx, userID, req, string(FailDisabled)); err != nil {
			return Tokens{}, Identity{}, err
		}
		return Tokens{}, Identity{}, ErrInvalidCredentials
	}
	// The approving device is kept in the audit entry of the new session.
	req.ApprovedBy = approverDeviceID
	tok, err := s.create(ctx, userID, req)
	if err != nil {
		return Tokens{}, Identity{}, err
	}
	id, err := s.Authenticate(ctx, tok.AccessToken)
	if err != nil {
		return Tokens{}, Identity{}, err
	}
	return tok, id, nil
}
