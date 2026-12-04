package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/aaaicu/withalbum/internal/audit"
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

// mailStatus: GET /api/v1/admin/server/mail. The account is the sending
// address only; the password never comes back.
func (s *Server) mailStatus(w http.ResponseWriter, _ *http.Request) {
	st := s.auth.Mail.Status()
	_, canSet := s.auth.Mail.(mail.Configurer)
	body := map[string]any{"configured": st.Configured, "last_sent_at": nil, "last_error": st.LastError,
		"account": nil, "source": nil, "configurable": canSet && st.Configurable, "request": nil,
		"providers": mailProviders()}
	if st.LastSentAt != nil {
		body["last_sent_at"] = ts(*st.LastSentAt)
	}
	if st.Account != "" {
		body["account"], body["source"] = st.Account, st.Source
	}
	if r := st.Request; r != nil {
		body["request"] = map[string]any{"id": r.ID, "result": r.Result, "at": ts(r.At)}
	}
	jsonReply(w, 200, body)
}

func mailProviders() []string {
	out := make([]string, 0, len(mail.Providers))
	for k := range mail.Providers {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// setMailAccount: PUT /api/v1/admin/server/mail/account
// {"provider","user","password","current_password"} hands an SMTP account
// to the mailer (M79). The server keeps nothing: the mailer signs in once,
// keeps the account where the server cannot read it, and reports the result
// in GET /admin/server/mail (request.id). Only at home (admin routes are
// never remote).
func (s *Server) setMailAccount(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	var req struct {
		Provider        string `json:"provider"`
		User            string `json:"user"`
		Password        string `json:"password"`
		CurrentPassword string `json:"current_password"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	a, err := mail.Account{Provider: req.Provider, User: req.User, Password: req.Password}.Normalize()
	if err != nil {
		errorReply(w, 400, err.Error())
		return
	}
	s.mailRequest(w, r, req.CurrentPassword, mail.Request{Account: &a}, "mail.account_set", map[string]any{"provider": a.Provider, "account": a.User})
}

// clearMailAccount: POST /api/v1/admin/server/mail/account/delete
// {"current_password"} removes the account set in the dashboard; the
// WITHALBUM_SMTP_* account, if any, is used again.
func (s *Server) clearMailAccount(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	var req struct {
		CurrentPassword string `json:"current_password"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	s.mailRequest(w, r, req.CurrentPassword, mail.Request{Clear: true}, "mail.account_cleared", nil)
}

func (s *Server) mailRequest(w http.ResponseWriter, r *http.Request, current string, req mail.Request, action string, details map[string]any) {
	id, _ := IdentityFrom(r.Context())
	cf, ok := s.auth.Mail.(mail.Configurer)
	if !ok || !s.auth.Mail.Status().Configurable {
		errorReply(w, 409, "mail_not_configurable")
		return
	}
	c, sc := client(r), rateScope(r)
	if ok, wait := s.auth.Limiter.AllowIn(sc, rateKey(c.IP), id.LoginName); !ok {
		rateLimited(w, wait)
		return
	}
	switch err := s.auth.Sessions.VerifyPassword(r.Context(), id.UserID, current); {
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
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	req.ID = hex.EncodeToString(b)
	if err := cf.Configure(req); err != nil {
		if errors.Is(err, mail.ErrOff) {
			errorReply(w, 409, "mail_not_configurable")
			return
		}
		internalError(w, "mail request", err)
		return
	}
	if details == nil {
		details = map[string]any{}
	}
	details["ip"] = clientIP(r)
	s.auditAdmin(r, id.UserID, action, details)
	jsonReply(w, 202, map[string]string{"request_id": req.ID})
}

// auditAdmin records a server setting change; a failure is logged only (the
// change is already handed over).
func (s *Server) auditAdmin(r *http.Request, userID, action string, details map[string]any) {
	if s.auth == nil || s.auth.db == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
	defer cancel()
	tx, err := s.auth.db.BeginTx(ctx, nil)
	if err == nil {
		err = audit.Record(ctx, tx, audit.Entry{ActorUserID: userID, Action: action, TargetType: "server", TargetID: "mail", Result: audit.Allowed, Details: details})
		if err == nil {
			err = tx.Commit()
		} else {
			tx.Rollback()
		}
	}
	if err != nil {
		log.Printf("audit %s failed: %v", action, err)
	}
}
