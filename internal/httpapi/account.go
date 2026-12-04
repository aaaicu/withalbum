package httpapi

import (
	"errors"
	"log"
	"net/http"

	"github.com/aaaicu/withalbum/internal/auth/password"
	"github.com/aaaicu/withalbum/internal/auth/session"
	"github.com/aaaicu/withalbum/internal/meta"
)

// Deleting one's own account from the app (M67). A session alone is not
// enough: the account proves itself with its password, or with a fresh
// Google/Apple ID token of an identity it has linked.

// accountDeletionInfo tells the app what a deletion would affect, before
// it asks the person for anything.
func (s *Server) accountDeletionInfo(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	id, _ := IdentityFrom(r.Context())
	h, err := s.accounts.AccountHoldings(r.Context(), id.UserID)
	if err != nil && !errors.Is(err, meta.ErrLastAdmin) {
		internalError(w, "account holdings", err)
		return
	}
	jsonReply(w, 200, map[string]any{"owned_albums": h.Albums, "uploads_elsewhere": h.Uploads, "last_admin": err != nil})
}

func (s *Server) deleteAccount(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	id, _ := IdentityFrom(r.Context())
	var req struct {
		CurrentPassword string `json:"current_password"`
		Provider        string `json:"provider"`
		IDToken         string `json:"id_token"`
		Nonce           string `json:"nonce"`
		DeleteAlbums    bool   `json:"delete_albums"`
		DeleteUploads   bool   `json:"delete_uploads"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if (req.CurrentPassword == "") == (req.IDToken == "") {
		errorReply(w, 400, "invalid_request")
		return
	}
	if !s.storageReady(w) {
		return
	}
	// Refuse what cannot work before a one-time token is spent on it.
	h, err := s.accounts.AccountHoldings(r.Context(), id.UserID)
	switch {
	case errors.Is(err, meta.ErrLastAdmin):
		errorReply(w, 409, "last_admin")
		return
	case err != nil:
		internalError(w, "account holdings", err)
		return
	case h.Albums > 0 && !req.DeleteAlbums:
		errorReply(w, 409, "owns_albums")
		return
	}
	if !s.reauthenticate(w, r, id, req.CurrentPassword, req.Provider, req.IDToken, req.Nonce) {
		return
	}
	err = s.accounts.DeleteAccount(r.Context(), meta.AccountDeletion{UserID: id.UserID, SessionID: id.SessionID,
		DeleteAlbums: req.DeleteAlbums, DeleteUploads: req.DeleteUploads,
		BeforeCommit: func() error { return s.fault(FaultMembershipBeforeCommit) }})
	switch {
	case err == nil:
		log.Printf("account deleted by its holder")
		s.kickPlayback()
		w.WriteHeader(204)
	case errors.Is(err, meta.ErrLastAdmin):
		errorReply(w, 409, "last_admin")
	case errors.Is(err, meta.ErrOwnsAlbums):
		errorReply(w, 409, "owns_albums")
	case errors.Is(err, meta.ErrAccountGone):
		errorReply(w, 401, "unauthorized")
	default:
		writeFailed(w, "delete account", err, "metadata_write_failed")
	}
}

// reauthenticate verifies the caller's password, or an ID token of an
// identity linked to this very account, and writes the error reply.
func (s *Server) reauthenticate(w http.ResponseWriter, r *http.Request, id session.Identity, pw, provider, token, nonce string) bool {
	c, sc := client(r), rateScope(r)
	if ok, wait := s.auth.Limiter.AllowIn(sc, rateKey(c.IP), id.LoginName); !ok {
		rateLimited(w, wait)
		return false
	}
	if pw == "" {
		claims, ok := s.verifyIdentity(w, r, provider, token, nonce, 400)
		if !ok {
			s.auth.Limiter.FailureIn(sc, rateKey(c.IP), id.LoginName)
			return false
		}
		if s.linkedUser(r, claims) != id.UserID {
			s.auth.Limiter.FailureIn(sc, rateKey(c.IP), id.LoginName)
			errorReply(w, 403, "identity_not_linked")
			return false
		}
		return true
	}
	err := s.auth.Sessions.VerifyPassword(r.Context(), id.UserID, pw)
	switch {
	case err == nil:
		s.auth.Limiter.Success(rateKey(c.IP), id.LoginName)
		return true
	case errors.Is(err, session.ErrInvalidCredentials):
		s.auth.Limiter.FailureIn(sc, rateKey(c.IP), id.LoginName)
		errorReply(w, 403, "invalid_credentials")
	case errors.Is(err, password.ErrBusy):
		busy(w)
	default:
		internalError(w, "verify password", err)
	}
	return false
}

// Deleting another account from the dashboard (M83). The same deletion as
// an account's own (M67), started by a SERVER_ADMIN who confirms with its
// own password. The administrator never sees the account's albums: owned
// albums are deleted (30 days in the trash, then purged) only when asked,
// else the request is refused.

// adminDeletionInfo: GET /api/v1/admin/users/{userID}/delete.
func (s *Server) adminDeletionInfo(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	id, _ := IdentityFrom(r.Context())
	userID := r.PathValue("userID")
	if _, err := s.auth.Users.Get(r.Context(), userID); err != nil {
		s.usersError(w, "get user", err)
		return
	}
	h, err := s.accounts.AccountHoldings(r.Context(), userID)
	if err != nil && !errors.Is(err, meta.ErrLastAdmin) {
		internalError(w, "account holdings", err)
		return
	}
	jsonReply(w, 200, map[string]any{"owned_albums": h.Albums, "uploads_elsewhere": h.Uploads, "last_admin": err != nil, "self": userID == id.UserID})
}

// adminDeleteUser: POST /api/v1/admin/users/{userID}/delete
// {"current_password","delete_albums","delete_uploads"}.
func (s *Server) adminDeleteUser(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	id, _ := IdentityFrom(r.Context())
	userID := r.PathValue("userID")
	var req struct {
		CurrentPassword string `json:"current_password"`
		DeleteAlbums    bool   `json:"delete_albums"`
		DeleteUploads   bool   `json:"delete_uploads"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.CurrentPassword == "" {
		errorReply(w, 400, "invalid_request")
		return
	}
	if userID == id.UserID {
		// One's own account: the app's account deletion (M67).
		errorReply(w, 409, "cannot_delete_self")
		return
	}
	if !s.storageReady(w) {
		return
	}
	if _, err := s.auth.Users.Get(r.Context(), userID); err != nil {
		s.usersError(w, "get user", err)
		return
	}
	h, err := s.accounts.AccountHoldings(r.Context(), userID)
	switch {
	case errors.Is(err, meta.ErrLastAdmin):
		errorReply(w, 409, "last_admin")
		return
	case err != nil:
		internalError(w, "account holdings", err)
		return
	case h.Albums > 0 && !req.DeleteAlbums:
		errorReply(w, 409, "owns_albums")
		return
	}
	if !s.reauthenticate(w, r, id, req.CurrentPassword, "", "", "") {
		return
	}
	err = s.accounts.DeleteAccount(r.Context(), meta.AccountDeletion{UserID: userID, SessionID: id.SessionID, ActorUserID: id.UserID,
		DeleteAlbums: req.DeleteAlbums, DeleteUploads: req.DeleteUploads,
		BeforeCommit: func() error { return s.fault(FaultMembershipBeforeCommit) }})
	switch {
	case err == nil:
		log.Printf("account deleted by an administrator")
		s.kickPlayback()
		w.WriteHeader(204)
	case errors.Is(err, meta.ErrLastAdmin):
		errorReply(w, 409, "last_admin")
	case errors.Is(err, meta.ErrOwnsAlbums):
		errorReply(w, 409, "owns_albums")
	case errors.Is(err, meta.ErrNoAccount):
		errorReply(w, 404, "not_found")
	case errors.Is(err, meta.ErrAccountGone):
		errorReply(w, 401, "unauthorized")
	default:
		writeFailed(w, "delete account", err, "metadata_write_failed")
	}
}
