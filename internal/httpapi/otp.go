package httpapi

import (
	"encoding/base64"
	"errors"
	"net/http"

	"rsc.io/qr"

	"github.com/aaaicu/withalbum/internal/auth/password"
	"github.com/aaaicu/withalbum/internal/auth/session"
	"github.com/aaaicu/withalbum/internal/auth/totp"
)

// Two-step sign-in with an authenticator app (M80). It guards password
// sign-in (dashboard and app), including temporary passwords sent by mail;
// Google and Apple sign-in rely on those accounts' own protection.

// otpState: GET /api/v1/me/otp.
func (s *Server) otpState(w http.ResponseWriter, r *http.Request) {
	id, _ := IdentityFrom(r.Context())
	st, err := s.auth.TOTP.State(r.Context(), id.UserID)
	if err != nil {
		internalError(w, "otp state", err)
		return
	}
	body := map[string]any{"enabled": st.Enabled, "enabled_at": nil, "recovery_codes_left": st.RecoveryLeft}
	if st.Enabled {
		body["enabled_at"] = ts(st.EnabledAt)
	}
	jsonReply(w, 200, body)
}

// checkCurrentPassword answers and returns false when pw is not the
// caller's password (rate limited per account).
func (s *Server) checkCurrentPassword(w http.ResponseWriter, r *http.Request, pw string) bool {
	id, _ := IdentityFrom(r.Context())
	c, sc := client(r), rateScope(r)
	if ok, wait := s.auth.Limiter.AllowIn(sc, rateKey(c.IP), id.LoginName); !ok {
		rateLimited(w, wait)
		return false
	}
	switch err := s.auth.Sessions.VerifyPassword(r.Context(), id.UserID, pw); {
	case errors.Is(err, session.ErrInvalidCredentials):
		s.auth.Limiter.FailureIn(sc, rateKey(c.IP), id.LoginName)
		errorReply(w, 403, "invalid_credentials")
		return false
	case errors.Is(err, password.ErrBusy):
		busy(w)
		return false
	case err != nil:
		internalError(w, "verify password", err)
		return false
	}
	return true
}

// otpStart: POST /api/v1/me/otp/start {"current_password"} returns a new
// secret, as text and as a QR code, to confirm within 10 minutes.
func (s *Server) otpStart(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	id, _ := IdentityFrom(r.Context())
	var req struct {
		CurrentPassword string `json:"current_password"`
	}
	if !decodeJSON(w, r, &req) || !s.checkCurrentPassword(w, r, req.CurrentPassword) {
		return
	}
	secret, expires, err := s.auth.TOTP.Start(r.Context(), id.UserID)
	switch {
	case errors.Is(err, totp.ErrEnabled):
		errorReply(w, 409, "otp_enabled")
		return
	case err != nil:
		internalError(w, "otp setup", err)
		return
	}
	uri := totp.URI(secret, id.LoginName)
	code, err := qr.Encode(uri, qr.M)
	if err != nil {
		internalError(w, "otp qr", err)
		return
	}
	code.Scale = 6
	jsonReply(w, 200, map[string]any{"secret": secret, "otpauth_uri": uri, "qr_png": base64.StdEncoding.EncodeToString(code.PNG()), "expires_at": ts(expires)})
}

// otpConfirm: POST /api/v1/me/otp/confirm {"code"} turns two-step sign-in
// on and returns the recovery codes once.
func (s *Server) otpConfirm(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	id, _ := IdentityFrom(r.Context())
	var req struct {
		Code string `json:"code"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	c, sc := client(r), rateScope(r)
	if ok, wait := s.auth.Limiter.AllowIn(sc, rateKey(c.IP), id.LoginName); !ok {
		rateLimited(w, wait)
		return
	}
	codes, err := s.auth.TOTP.Confirm(r.Context(), id.UserID, req.Code)
	switch {
	case errors.Is(err, totp.ErrNoSetup):
		errorReply(w, 410, "otp_setup_expired")
	case errors.Is(err, totp.ErrInvalid):
		s.auth.Limiter.FailureIn(sc, rateKey(c.IP), id.LoginName)
		errorReply(w, 400, "otp_invalid")
	case err != nil:
		internalError(w, "otp confirm", err)
	default:
		jsonReply(w, 200, map[string]any{"recovery_codes": codes})
	}
}

// otpDisable: POST /api/v1/me/otp/delete {"current_password","code"}; the
// code is an authenticator code or a recovery code.
func (s *Server) otpDisable(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	id, _ := IdentityFrom(r.Context())
	var req struct {
		CurrentPassword string `json:"current_password"`
		Code            string `json:"code"`
	}
	if !decodeJSON(w, r, &req) || !s.checkCurrentPassword(w, r, req.CurrentPassword) {
		return
	}
	switch err := s.auth.TOTP.Check(r.Context(), id.UserID, req.Code); {
	case errors.Is(err, totp.ErrRequired), errors.Is(err, totp.ErrInvalid):
		c, sc := client(r), rateScope(r)
		s.auth.Limiter.FailureIn(sc, rateKey(c.IP), id.LoginName)
		errorReply(w, 400, "otp_invalid")
		return
	case err != nil:
		internalError(w, "otp check", err)
		return
	}
	switch err := s.auth.TOTP.Disable(r.Context(), id.UserID, id.UserID); {
	case errors.Is(err, totp.ErrDisabled):
		errorReply(w, 409, "otp_disabled")
	case err != nil:
		internalError(w, "otp disable", err)
	default:
		w.WriteHeader(204)
	}
}
