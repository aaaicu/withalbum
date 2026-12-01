package httpapi

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/aaaicu/withalbum/internal/auth/password"
	"github.com/aaaicu/withalbum/internal/auth/recovery"
	"github.com/aaaicu/withalbum/internal/auth/session"
	"github.com/aaaicu/withalbum/internal/mail"
)

// resetSlots bounds the password resets being mailed at once.
var resetSlots = make(chan struct{}, 4)

// passwordReset: POST /api/v1/admin/password-reset {"email"}. The answer is
// the same 202 whether or not the address belongs to an administrator, and is
// sent before anything is looked up.
func (s *Server) passwordReset(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	var req struct {
		Email string `json:"email"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	email, err := mail.Address(req.Email)
	if err != nil {
		errorReply(w, 400, "invalid_email")
		return
	}
	if !s.auth.Mail.Status().Configured {
		errorReply(w, 503, "mail_unavailable")
		return
	}
	// Every request counts as a failure of "reset:<address>", so the mails to
	// one address are bounded however many addresses ask.
	c, sc, key := client(r), rateScope(r), "reset:"+email
	if ok, wait := s.auth.Limiter.AllowIn(sc, rateKey(c.IP), key); !ok {
		rateLimited(w, wait)
		return
	}
	s.auth.Limiter.FailureIn(sc, rateKey(c.IP), key)
	select {
	case resetSlots <- struct{}{}:
	default:
		busy(w)
		return
	}
	go func() {
		defer func() { <-resetSlots }()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		userID, temp, expires, ok, err := s.auth.Recovery.StartReset(ctx, email)
		if err != nil {
			log.Printf("password reset: %v", err)
			return
		}
		if !ok {
			return
		}
		if err := s.auth.Mail.Send(ctx, mail.Message{Kind: mail.KindReset, To: email, Secret: temp, Expires: expires}); err != nil {
			log.Printf("password reset mail: %s", mail.ErrorCode(err))
			if err := s.auth.Recovery.CancelReset(ctx, userID); err != nil {
				log.Printf("password reset: %v", err)
			}
		}
	}()
	w.WriteHeader(202)
}

// startEmail: POST /api/v1/admin/me/email {"email","current_password"} mails
// a code to the address the administrator wants to sign in with.
func (s *Server) startEmail(w http.ResponseWriter, r *http.Request) {
	id, _ := IdentityFrom(r.Context())
	var req struct {
		Email           string `json:"email"`
		CurrentPassword string `json:"current_password"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	email, err := mail.Address(req.Email)
	if err != nil {
		errorReply(w, 400, "invalid_email")
		return
	}
	if !s.auth.Mail.Status().Configured {
		errorReply(w, 503, "mail_unavailable")
		return
	}
	c, sc := client(r), rateScope(r)
	if ok, wait := s.auth.Limiter.AllowIn(sc, rateKey(c.IP), id.LoginName); !ok {
		rateLimited(w, wait)
		return
	}
	switch err := s.auth.Sessions.VerifyPassword(r.Context(), id.UserID, req.CurrentPassword); {
	case errors.Is(err, session.ErrInvalidCredentials):
		s.auth.Limiter.FailureIn(sc, rateKey(c.IP), id.LoginName)
		errorReply(w, 403, "invalid_credentials")
		return
	case errors.Is(err, password.ErrBusy):
		busy(w)
		return
	case err != nil:
		internalError(w, "verify password", err)
		return
	}
	code, expires, err := s.auth.Recovery.StartEmail(r.Context(), id.UserID, email)
	switch {
	case errors.Is(err, recovery.ErrCooldown):
		rateLimited(w, recovery.Cooldown)
		return
	case errors.Is(err, recovery.ErrEmailTaken):
		errorReply(w, 409, "login_taken")
		return
	case err != nil:
		internalError(w, "start email verification", err)
		return
	}
	if err := s.auth.Mail.Send(r.Context(), mail.Message{Kind: mail.KindVerify, To: email, Secret: code, Expires: expires}); err != nil {
		log.Printf("verification mail: %s", mail.ErrorCode(err))
		if err := s.auth.Recovery.CancelEmail(context.WithoutCancel(r.Context()), id.UserID); err != nil {
			log.Printf("verification mail: %v", err)
		}
		jsonReply(w, 503, map[string]string{"error": "mail_failed", "reason": mail.ErrorCode(err)})
		return
	}
	jsonReply(w, 202, map[string]any{"email": email, "expires_at": ts(expires)})
}

// confirmEmail: POST /api/v1/admin/me/email/confirm {"code"}.
func (s *Server) confirmEmail(w http.ResponseWriter, r *http.Request) {
	id, _ := IdentityFrom(r.Context())
	var req struct {
		Code string `json:"code"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	email, err := s.auth.Recovery.ConfirmEmail(r.Context(), id.UserID, strings.TrimSpace(req.Code))
	switch {
	case errors.Is(err, recovery.ErrCodeInvalid):
		errorReply(w, 400, "code_invalid")
	case errors.Is(err, recovery.ErrCodeExpired):
		errorReply(w, 410, "code_expired")
	case errors.Is(err, recovery.ErrEmailTaken):
		errorReply(w, 409, "login_taken")
	case err != nil:
		internalError(w, "confirm email", err)
	default:
		jsonReply(w, 200, map[string]string{"login_name": email})
	}
}

// mailStatus: GET /api/v1/admin/server/mail.
func (s *Server) mailStatus(w http.ResponseWriter, _ *http.Request) {
	st := s.auth.Mail.Status()
	body := map[string]any{"configured": st.Configured, "last_sent_at": nil, "last_error": st.LastError}
	if st.LastSentAt != nil {
		body["last_sent_at"] = ts(*st.LastSentAt)
	}
	jsonReply(w, 200, body)
}
