package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/aaaicu/withalbum/internal/auth/session"
	"github.com/aaaicu/withalbum/internal/authz"
	"github.com/aaaicu/withalbum/internal/meta"
)

// Access is how a route is protected. Every route of the API is declared in
// routePolicies with one of these; registering a route that is not declared
// there (or declaring one that is never registered) panics when the handler
// is built, so no route can be added without a deliberate access decision.
type Access string

const (
	// AccessPublic: no session. Only the dashboard page (static, no data), health,
	// the login, refresh and sign-in (nonce, Google/Apple) endpoints, and the
	// invite link preview and landing page (what the holder of a link's token
	// may know: the album's name, the inviter's name, the role and the
	// expiry; rate limited).
	AccessPublic Access = "public"
	// AccessSession: any valid session; the handler only touches the caller's
	// own data (own account, own devices, own folder list).
	AccessSession Access = "session"
	// AccessServer: a valid session and authz.Allowed(principal, Action, nil),
	// e.g. account administration or creating an album.
	AccessServer Access = "server"
	// AccessAlbum: a valid session, the folder named by {folderID}, and
	// authz.Allowed(principal, Action, access) on the owner and membership
	// read from the database for this request. A folder the caller cannot
	// see at all (unknown, archived, or neither owner nor member; a server
	// administrator is no exception) is 404 folder_not_found; a folder the
	// caller can see but where the role lacks Action is 403 forbidden.
	AccessAlbum Access = "album"
)

// RoutePolicy is the declared protection of one route.
type RoutePolicy struct {
	Pattern string // http.ServeMux pattern
	Access  Access
	Action  authz.Action // AccessServer and AccessAlbum only
}

// routePolicies lists every route of normal mode. The setup screen (M24)
// has its own table (setupRoutePolicies in setup.go), served only by the
// setup handler on the plain loopback listener before an administrator
// exists; none of its routes is ever registered here, so in normal mode and
// on every TLS or LAN listener they are 404.
//
// Patterns without a method match any
// method; "/api/v1/" catches every other API path, so an unknown API path is
// 401 without a session and 404 with one.
var routePolicies = []RoutePolicy{
	{"GET /{$}", AccessPublic, ""},
	{"GET /api/v1/health", AccessPublic, ""},
	{"POST /api/v1/auth/login", AccessPublic, ""},
	{"POST /api/v1/auth/refresh", AccessPublic, ""},
	// Sign in with Google or Apple (signin.go, M54): a one-attempt nonce,
	// then an ID token the server verifies itself.
	{"POST /api/v1/auth/sign-in/nonce", AccessPublic, ""},
	{"POST /api/v1/auth/sign-in", AccessPublic, ""},
	// Sign up with Google or Apple (signup.go, M65): an invite link's
	// token joins at once, without one the account waits for approval.
	{"POST /api/v1/auth/sign-up", AccessPublic, ""},
	// Dashboard sign-in approved in the app (websignin.go, M109): the
	// browser asks and polls with its own secret; the app approves.
	{"POST /api/v1/auth/web-sign-in", AccessPublic, ""},
	{"POST /api/v1/auth/web-sign-in/poll", AccessPublic, ""},
	{"POST /api/v1/me/web-sign-ins/lookup", AccessSession, ""},
	{"POST /api/v1/me/web-sign-ins/approve", AccessSession, ""},
	{"POST /api/v1/me/web-sign-ins/deny", AccessSession, ""},
	{"/api/v1/", AccessSession, ""},
	{"POST /api/v1/auth/logout", AccessSession, ""},
	{"GET /api/v1/me", AccessSession, ""},
	{"PATCH /api/v1/me/settings", AccessSession, ""},
	{"POST /api/v1/me/password", AccessSession, ""},
	{"GET /api/v1/me/delete", AccessSession, ""},
	{"POST /api/v1/me/delete", AccessSession, ""},
	{"GET /api/v1/me/devices", AccessSession, ""},
	{"DELETE /api/v1/me/devices/{deviceID}", AccessSession, ""},
	{"POST /api/v1/me/devices/revoke-others", AccessSession, ""},
	{"GET /api/v1/me/sign-ins", AccessSession, ""},
	{"POST /api/v1/me/sign-ins", AccessSession, ""},
	{"DELETE /api/v1/me/sign-ins/{provider}", AccessSession, ""},
	// Local network only (under /api/v1/admin/, so never remote): mails a
	// temporary password to a verified administrator address (recovery.go).
	{"POST /api/v1/admin/password-reset", AccessPublic, ""},
	{"POST /api/v1/admin/me/email", AccessServer, authz.ManageServer},
	{"POST /api/v1/admin/me/email/confirm", AccessServer, authz.ManageServer},
	{"GET /api/v1/me/otp", AccessSession, ""},
	{"POST /api/v1/me/otp/start", AccessSession, ""},
	{"POST /api/v1/me/otp/confirm", AccessSession, ""},
	{"POST /api/v1/me/otp/delete", AccessSession, ""},
	{"GET /api/v1/admin/server/mail", AccessServer, authz.ManageServer},
	{"PUT /api/v1/admin/server/mail/account", AccessServer, authz.ManageServer},
	{"POST /api/v1/admin/server/mail/account/delete", AccessServer, authz.ManageServer},
	{"GET /api/v1/admin/users", AccessServer, authz.ManageAccounts},
	{"POST /api/v1/admin/users", AccessServer, authz.ManageAccounts},
	{"GET /api/v1/admin/users/{userID}", AccessServer, authz.ManageAccounts},
	{"PATCH /api/v1/admin/users/{userID}", AccessServer, authz.ManageAccounts},
	{"PATCH /api/v1/admin/users/{userID}/permissions", AccessServer, authz.ManageAccounts},
	{"GET /api/v1/admin/users/{userID}/devices", AccessServer, authz.ManageAccounts},
	{"DELETE /api/v1/admin/users/{userID}/devices/{deviceID}", AccessServer, authz.ManageAccounts},
	{"GET /api/v1/admin/users/{userID}/folders", AccessServer, authz.ManageAccounts},
	{"GET /api/v1/admin/users/{userID}/delete", AccessServer, authz.ManageAccounts},
	{"POST /api/v1/admin/users/{userID}/delete", AccessServer, authz.ManageAccounts},
	{"GET /api/v1/admin/users/{userID}/sign-ins", AccessServer, authz.ManageAccounts},
	{"DELETE /api/v1/admin/users/{userID}/sign-ins/{provider}", AccessServer, authz.ManageAccounts},
	{"GET /api/v1/admin/sign-up-requests", AccessServer, authz.ManageAccounts},
	{"POST /api/v1/admin/sign-up-requests/{userID}/approve", AccessServer, authz.ManageAccounts},
	{"POST /api/v1/admin/sign-up-requests/{userID}/reject", AccessServer, authz.ManageAccounts},
	// Archived folders only; the handler and the transaction refuse others
	// as unknown (admin.go). No access to the folder follows from it.
	{"POST /api/v1/admin/folders/{folderID}/owner", AccessServer, authz.ManageAccounts},
	{"GET /api/v1/admin/server/tls", AccessServer, authz.ManageServer},
	{"GET /api/v1/admin/server/storage", AccessServer, authz.ManageServer},
	{"GET /api/v1/admin/server/uploads", AccessServer, authz.ManageServer},
	{"PUT /api/v1/admin/server/uploads", AccessServer, authz.ManageServer},
	// Backup from the dashboard (backup_admin.go, M89): choosing the folder
	// is for an administrator on this Mac only (checked in the handler).
	{"GET /api/v1/admin/backup", AccessServer, authz.ManageServer},
	{"PUT /api/v1/admin/backup/settings", AccessServer, authz.ManageServer},
	{"GET /api/v1/admin/backup/disks", AccessServer, authz.ManageServer},
	{"POST /api/v1/admin/backup/run", AccessServer, authz.ManageServer},
	{"POST /api/v1/admin/backup/check", AccessServer, authz.ManageServer},
	{"POST /api/v1/admin/backup/verify", AccessServer, authz.ManageServer},
	{"POST /api/v1/admin/backup/restore", AccessServer, authz.ManageServer},
	// One state for all the caller's folders (sync_state.go): each one
	// listed only as authz allows (GetAlbumMetadata, ListAlbumAssets).
	{"GET /api/v1/sync/state", AccessSession, ""},
	{"GET /api/v1/folders", AccessSession, ""},
	{"POST /api/v1/folders", AccessServer, authz.CreateAlbum},
	{"GET /api/v1/folders/{folderID}", AccessAlbum, authz.GetAlbumMetadata},
	// M108: the caller's own album nickname; every member and the owner.
	{"PUT /api/v1/folders/{folderID}/nickname", AccessAlbum, authz.GetAlbumMetadata},
	// Name (OWNER, MANAGER: RenameAlbum) and hide_location (OWNER:
	// UpdateAlbumSettings), each decided in the handler (M94).
	{"PATCH /api/v1/folders/{folderID}", AccessAlbum, authz.GetAlbumMetadata},
	{"POST /api/v1/folders/{folderID}/assets", AccessAlbum, authz.UploadAsset},
	// Resumable upload sessions (uploads.go): only the account, device and
	// folder that created a session can see it; any other ID is 404.
	{"POST /api/v1/folders/{folderID}/uploads", AccessAlbum, authz.UploadAsset},
	{"GET /api/v1/folders/{folderID}/uploads/{uploadID}", AccessAlbum, authz.UploadAsset},
	{"PATCH /api/v1/folders/{folderID}/uploads/{uploadID}", AccessAlbum, authz.UploadAsset},
	{"DELETE /api/v1/folders/{folderID}/uploads/{uploadID}", AccessAlbum, authz.UploadAsset},
	{"POST /api/v1/folders/{folderID}/uploads/{uploadID}/complete", AccessAlbum, authz.UploadAsset},
	// Live Photo upload bundles (bundles.go): visible only to the account,
	// device and folder that created them, like upload sessions.
	{"POST /api/v1/folders/{folderID}/bundles", AccessAlbum, authz.UploadAsset},
	{"GET /api/v1/folders/{folderID}/bundles/{bundleID}", AccessAlbum, authz.UploadAsset},
	{"DELETE /api/v1/folders/{folderID}/bundles/{bundleID}", AccessAlbum, authz.UploadAsset},
	{"POST /api/v1/folders/{folderID}/bundles/{bundleID}/complete", AccessAlbum, authz.UploadAsset},
	{"GET /api/v1/folders/{folderID}/assets", AccessAlbum, authz.ListAlbumAssets},
	{"POST /api/v1/folders/{folderID}/assets/check", AccessAlbum, authz.ListAlbumAssets},
	// Readers who also upload (the handler checks ListAlbumAssets too).
	{"POST /api/v1/folders/{folderID}/assets/capture-hints", AccessAlbum, authz.UploadAsset},
	// Removal goes to the album's trash (albums.go): OWNER and CONTRIBUTOR
	// remove, list, preview and restore; hiding likewise.
	{"DELETE /api/v1/folders/{folderID}/assets/{assetID}", AccessAlbum, authz.DeleteAsset},
	{"PATCH /api/v1/folders/{folderID}/assets/{assetID}", AccessAlbum, authz.HideAsset},
	{"GET /api/v1/folders/{folderID}/trash", AccessAlbum, authz.DeleteAsset},
	{"GET /api/v1/folders/{folderID}/trash/{assetID}/preview", AccessAlbum, authz.DeleteAsset},
	{"GET /api/v1/folders/{folderID}/photo-groups", AccessAlbum, authz.ListAlbumAssets},
	{"POST /api/v1/folders/{folderID}/trash", AccessAlbum, authz.DeleteAsset},
	{"POST /api/v1/folders/{folderID}/trash/restore", AccessAlbum, authz.DeleteAsset},
	{"POST /api/v1/folders/{folderID}/trash/{assetID}/restore", AccessAlbum, authz.DeleteAsset},
	{"POST /api/v1/folders/{folderID}/trash/empty", AccessAlbum, authz.EmptyTrash},
	{"GET /api/v1/folders/{folderID}/sync", AccessAlbum, authz.ListAlbumAssets},
	{"PUT /api/v1/folders/{folderID}/sync/cursor", AccessAlbum, authz.ListAlbumAssets},
	{"GET /api/v1/folders/{folderID}/assets/{assetID}/original", AccessAlbum, authz.DownloadAsset},
	{"GET /api/v1/folders/{folderID}/assets/{assetID}/preview", AccessAlbum, authz.DownloadAsset},
	{"GET /api/v1/folders/{folderID}/assets/{assetID}/components/{role}", AccessAlbum, authz.DownloadAsset},
	// The playback copy of a video (playback.go): derived from the
	// original, so the same access as the original.
	{"GET /api/v1/folders/{folderID}/assets/{assetID}/playback", AccessAlbum, authz.DownloadAsset},
	// Likes, comments and mentions (social.go): readers only; edits and
	// deletes of comments are checked against the author (and the owner
	// for deletes) inside the transaction.
	{"GET /api/v1/folders/{folderID}/assets/{assetID}/likes", AccessAlbum, authz.ListAlbumAssets},
	{"PUT /api/v1/folders/{folderID}/assets/{assetID}/likes/me", AccessAlbum, authz.ReactToAsset},
	{"DELETE /api/v1/folders/{folderID}/assets/{assetID}/likes/me", AccessAlbum, authz.ReactToAsset},
	{"GET /api/v1/folders/{folderID}/assets/{assetID}/comments", AccessAlbum, authz.ListAlbumAssets},
	{"POST /api/v1/folders/{folderID}/assets/{assetID}/comments", AccessAlbum, authz.ReactToAsset},
	{"PATCH /api/v1/folders/{folderID}/assets/{assetID}/comments/{commentID}", AccessAlbum, authz.ReactToAsset},
	{"DELETE /api/v1/folders/{folderID}/assets/{assetID}/comments/{commentID}", AccessAlbum, authz.ReactToAsset},
	{"POST /api/v1/folders/{folderID}/reports", AccessAlbum, authz.ReportContent},
	{"GET /api/v1/folders/{folderID}/reports", AccessAlbum, authz.ReviewReports},
	{"POST /api/v1/folders/{folderID}/reports/{reportID}/resolve", AccessAlbum, authz.ReviewReports},
	{"POST /api/v1/folders/{folderID}/leave", AccessAlbum, authz.LeaveAlbum},
	{"GET /api/v1/folders/{folderID}/assets/{assetID}/comments/{commentID}/likes", AccessAlbum, authz.ListAlbumAssets},
	{"PUT /api/v1/folders/{folderID}/assets/{assetID}/comments/{commentID}/likes/me", AccessAlbum, authz.ReactToAsset},
	{"DELETE /api/v1/folders/{folderID}/assets/{assetID}/comments/{commentID}/likes/me", AccessAlbum, authz.ReactToAsset},
	// The caller's own favorites: reading the album is enough.
	{"PUT /api/v1/folders/{folderID}/assets/{assetID}/favorite", AccessAlbum, authz.ListAlbumAssets},
	{"DELETE /api/v1/folders/{folderID}/assets/{assetID}/favorite", AccessAlbum, authz.ListAlbumAssets},
	{"GET /api/v1/me/favorites", AccessSession, ""},
	{"GET /api/v1/me/tags", AccessSession, ""},
	{"POST /api/v1/me/tags/delete", AccessSession, ""},
	{"PUT /api/v1/folders/{folderID}/assets/{assetID}/tags", AccessAlbum, authz.ListAlbumAssets},
	{"GET /api/v1/folders/{folderID}/mentionable", AccessAlbum, authz.ListAlbumAssets},
	// Only the caller's own activity, in folders it can read now.
	{"GET /api/v1/me/activity", AccessSession, ""},
	// The caller's own read marks of it (activity_reads.go).
	{"GET /api/v1/me/activity/read", AccessSession, ""},
	{"POST /api/v1/me/activity/read", AccessSession, ""},
	// Deleting (restorable for 30 days) and archiving (albums.go): OWNER.
	{"DELETE /api/v1/folders/{folderID}", AccessAlbum, authz.DeleteAlbum},
	{"POST /api/v1/folders/{folderID}/archive", AccessAlbum, authz.DeleteAlbum},
	// A deleted folder is unknown to every other album route; its owner
	// lists (only the caller's own) and restores it here. The restore route
	// reads the deleted folder (handleDeletedAlbum): anyone but its owner
	// gets 404 folder_not_found, and the transaction decides again.
	{"GET /api/v1/folders/deleted", AccessSession, ""},
	{"POST /api/v1/folders/{folderID}/restore", AccessAlbum, authz.DeleteAlbum},
	// Members: every reader; pending invitations: OWNER.
	{"GET /api/v1/folders/{folderID}/members", AccessAlbum, authz.ListMembers},
	{"PATCH /api/v1/folders/{folderID}/members/{userID}", AccessAlbum, authz.ChangeMemberRole},
	{"DELETE /api/v1/folders/{folderID}/members/{userID}", AccessAlbum, authz.RevokeMember},
	{"POST /api/v1/folders/{folderID}/owner", AccessAlbum, authz.TransferOwner},
	{"GET /api/v1/folders/{folderID}/invitations", AccessAlbum, authz.ListInvitations},
	{"POST /api/v1/folders/{folderID}/invitations", AccessAlbum, authz.InviteMember},
	{"DELETE /api/v1/folders/{folderID}/invitations/{invitationID}", AccessAlbum, authz.InviteMember},
	// Folders inside an album (M95): readers see the tree; organizing is
	// for those who manage the album's photos.
	{"GET /api/v1/folders/{folderID}/subfolders", AccessAlbum, authz.ListAlbumAssets},
	{"POST /api/v1/folders/{folderID}/subfolders", AccessAlbum, authz.OrganizeAlbum},
	{"PATCH /api/v1/folders/{folderID}/subfolders/{subfolderID}", AccessAlbum, authz.OrganizeAlbum},
	{"DELETE /api/v1/folders/{folderID}/subfolders/{subfolderID}", AccessAlbum, authz.OrganizeAlbum},
	{"POST /api/v1/folders/{folderID}/move", AccessAlbum, authz.OrganizeAlbum},
	// Copy (readers) or move (organizers) into another album where the
	// caller may upload (M96); decided again for both albums in the store.
	{"POST /api/v1/folders/{folderID}/transfer", AccessAlbum, authz.ListAlbumAssets},
	{"PUT /api/v1/folders/{folderID}/cover", AccessAlbum, authz.SetAlbumCover},
	{"DELETE /api/v1/folders/{folderID}/cover", AccessAlbum, authz.SetAlbumCover},
	{"PUT /api/v1/folders/{folderID}/cover/image", AccessAlbum, authz.SetAlbumCover},
	{"GET /api/v1/folders/{folderID}/cover/image", AccessAlbum, authz.ListAlbumAssets},
	// Invitation proposals (M94): every member proposes; the OWNER or a
	// MANAGER lists and decides them.
	{"POST /api/v1/folders/{folderID}/invite-proposals", AccessAlbum, authz.ProposeInvite},
	{"GET /api/v1/folders/{folderID}/invite-proposals", AccessAlbum, authz.ListInvitations},
	{"POST /api/v1/folders/{folderID}/invite-proposals/{proposalID}/approve", AccessAlbum, authz.InviteMember},
	{"POST /api/v1/folders/{folderID}/invite-proposals/{proposalID}/reject", AccessAlbum, authz.InviteMember},
	// Only the invited account's own invitations; acceptance and refusal
	// are checked against the invitation and the folder inside the
	// transaction.
	{"GET /api/v1/invitations", AccessSession, ""},
	{"POST /api/v1/invitations/{invitationID}/accept", AccessSession, ""},
	{"POST /api/v1/invitations/{invitationID}/decline", AccessSession, ""},
	// Invite links (invite_links.go): the owner manages them; anyone
	// holding a token may preview it (public, rate limited, never spends
	// a use) and any signed-in account may redeem it (the store decides
	// the link, the folder and the caller in one transaction).
	{"GET /api/v1/folders/{folderID}/invite-links", AccessAlbum, authz.ManageInviteLinks},
	{"POST /api/v1/folders/{folderID}/invite-links", AccessAlbum, authz.ManageInviteLinks},
	{"DELETE /api/v1/folders/{folderID}/invite-links/{linkID}", AccessAlbum, authz.ManageInviteLinks},
	{"POST /api/v1/invitations/link-preview", AccessPublic, ""},
	{"POST /api/v1/invitations/link-redeem", AccessSession, ""},
	{"GET /i/{token}", AccessPublic, ""},
}

// Routes returns the declared protection of every route (for tests and
// documentation).
func Routes() []RoutePolicy { return slices.Clone(routePolicies) }

// albumRequest is what an album route handler gets: the caller and the
// folder with the caller's relation to it, both read for this request.
type albumRequest struct {
	ID     session.Identity
	P      authz.Principal
	Folder meta.FolderAccess
}

// allowed evaluates action on this folder for this caller.
func (a albumRequest) allowed(action authz.Action) bool {
	return authz.Allowed(a.P, action, &a.Folder.Access)
}

type albumHandler func(w http.ResponseWriter, r *http.Request, a albumRequest)

// router registers routes only through their declared policy.
type router struct {
	s        *Server
	mux      *http.ServeMux
	policies map[string]RoutePolicy
	done     map[string]bool
}

func newRouter(s *Server) *router {
	rt := &router{s: s, mux: http.NewServeMux(), policies: map[string]RoutePolicy{}, done: map[string]bool{}}
	for _, p := range routePolicies {
		if _, dup := rt.policies[p.Pattern]; dup {
			panic("httpapi: route declared twice: " + p.Pattern)
		}
		if (p.Access == AccessServer || p.Access == AccessAlbum) != (p.Action != "") {
			panic("httpapi: route " + p.Pattern + ": an action is required for server and album routes only")
		}
		rt.policies[p.Pattern] = p
	}
	return rt
}

func (rt *router) policy(pattern string, album bool) RoutePolicy {
	p, ok := rt.policies[pattern]
	if !ok {
		panic("httpapi: route without a declared access policy: " + pattern)
	}
	if rt.done[pattern] {
		panic("httpapi: route registered twice: " + pattern)
	}
	if (p.Access == AccessAlbum) != album {
		panic(fmt.Sprintf("httpapi: route %s is declared %s", pattern, p.Access))
	}
	rt.done[pattern] = true
	return p
}

// handle registers a public, session or server route, wrapped as declared.
func (rt *router) handle(pattern string, h http.HandlerFunc) {
	p := rt.policy(pattern, false)
	switch p.Access {
	case AccessPublic:
		rt.mux.Handle(pattern, h)
	case AccessSession:
		rt.mux.Handle(pattern, rt.s.RequireSession(compressible(pattern, h)))
	case AccessServer:
		rt.mux.Handle(pattern, rt.s.RequireSession(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			pr, _ := PrincipalFrom(r.Context())
			if !authz.Allowed(pr, p.Action, nil) {
				rt.s.denied(r, pr.UserID, pattern, 403, "")
				errorReply(w, 403, "forbidden")
				return
			}
			h(w, r)
		})))
	default:
		panic("httpapi: unknown access " + string(p.Access))
	}
}

// handleAlbum registers an album route.
func (rt *router) handleAlbum(pattern string, h albumHandler) {
	p := rt.policy(pattern, true)
	rt.mux.Handle(pattern, rt.s.RequireSession(compressible(pattern, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, _ := IdentityFrom(r.Context())
		a := albumRequest{ID: id, P: principal(id)}
		fa, err := rt.s.meta.GetFolderAccess(r.Context(), r.PathValue("folderID"), a.P.UserID)
		if errors.Is(err, meta.ErrFolderNotFound) {
			rt.s.denied(r, a.P.UserID, pattern, 404, r.PathValue("folderID"))
			errorReply(w, 404, "folder_not_found")
			return
		}
		if err != nil {
			metaReadFailed(w, err)
			return
		}
		a.Folder = fa
		// Owners and members (any role) may know the folder exists.
		if !a.allowed(authz.GetAlbumMetadata) {
			rt.s.denied(r, a.P.UserID, pattern, 404, r.PathValue("folderID"))
			errorReply(w, 404, "folder_not_found")
			return
		}
		if !a.allowed(p.Action) {
			rt.s.denied(r, a.P.UserID, pattern, 403, fa.Folder.ID)
			errorReply(w, 403, "forbidden")
			return
		}
		h(w, r, a)
	}))))
}

// handleDeletedAlbum registers an album route of a deleted folder (its
// restore): like handleAlbum, but the folder named by {folderID} must be
// deleted and still restorable, and every caller the action is not
// allowed for gets 404 folder_not_found, members included: a deleted
// folder is hidden from everyone but the one who may restore it.
func (rt *router) handleDeletedAlbum(pattern string, h albumHandler) {
	p := rt.policy(pattern, true)
	rt.mux.Handle(pattern, rt.s.RequireSession(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, _ := IdentityFrom(r.Context())
		a := albumRequest{ID: id, P: principal(id)}
		fa, err := rt.s.albums.GetDeletedFolderAccess(r.Context(), r.PathValue("folderID"), a.P.UserID, time.Now())
		if err != nil && !errors.Is(err, meta.ErrFolderNotFound) {
			metaReadFailed(w, err)
			return
		}
		a.Folder = fa
		if err != nil || !a.allowed(p.Action) {
			rt.s.denied(r, a.P.UserID, pattern, 404, r.PathValue("folderID"))
			errorReply(w, 404, "folder_not_found")
			return
		}
		h(w, r, a)
	})))
}

// finish returns the mux after checking that every declared route exists.
func (rt *router) finish() *http.ServeMux {
	for _, p := range routePolicies {
		if !rt.done[p.Pattern] {
			panic("httpapi: declared route has no handler: " + p.Pattern)
		}
	}
	for pattern := range compressedRoutes {
		if a := rt.policies[pattern].Access; a != AccessSession && a != AccessAlbum {
			panic("httpapi: compressed route is not a session or album route: " + pattern)
		}
	}
	return rt.mux
}

// role names the caller's relation to a folder. A manager is CONTRIBUTOR
// on the wire with is_manager (M94): clients that predate managers refuse
// a role they do not know, so they keep seeing a contributor.
func role(userID string, a authz.AlbumAccess) string {
	if a.OwnerID == userID {
		return "OWNER"
	}
	if a.HasMembership {
		return wireRole(string(a.MemberRole))
	}
	return ""
}

// wireRole is the role as clients see it: MANAGER is sent as CONTRIBUTOR
// (with is_manager true).
func wireRole(r string) string {
	if r == string(authz.Manager) {
		return string(authz.Contributor)
	}
	return r
}
