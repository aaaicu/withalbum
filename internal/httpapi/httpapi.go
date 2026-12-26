// Package httpapi serves the HTTP API and the local dashboard.
//
// Every route needs a session except the dashboard page, health, login and
// refresh, and every folder and asset route is authorized per request
// against the owner and memberships stored in the database
// (middleware_authz.go). The server speaks plain HTTP on loopback only;
// on a LAN address it requires TLS (server/main.go, internal/tlsid). Never
// publish its port to the internet.
package httpapi

import (
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/aaaicu/withalbum/internal/auth/ratelimit"
	"github.com/aaaicu/withalbum/internal/authz"
	"github.com/aaaicu/withalbum/internal/blobstore"
	"github.com/aaaicu/withalbum/internal/meta"
	"github.com/aaaicu/withalbum/internal/storage"
)

// MaxUploadSize is the largest accepted single-request upload.
const MaxUploadSize int64 = 512 << 20

//go:embed web/index.html
var dashboardHTML []byte

// DefaultMinFreeBytes is the free space an upload must leave on the volume
// (WITHALBUM_MIN_FREE_BYTES), so that the database, previews and the
// operating system never run out of room.
const DefaultMinFreeBytes int64 = 1 << 30

// Fault injection points, in the order an upload passes them. See
// FaultInjector.
const (
	FaultAfterStage   = "after_stage"   // temp file written and fsynced
	FaultAfterPromote = "after_promote" // renamed into the pool, directory fsynced
	FaultPreview      = "preview"       // replaces preview generation
	FaultAfterPreview = "after_preview" // preview done, metadata not yet committed
	FaultBeforeCommit = "before_commit" // inside the metadata transaction, before COMMIT
	FaultAfterCommit  = "after_commit"  // committed, response not yet sent
	// FaultMembershipBeforeCommit: inside the transaction of an invitation,
	// membership, ownership or archive change, everything prepared, before
	// COMMIT; an error rolls the change back.
	FaultMembershipBeforeCommit = "membership_before_commit"
)

// FaultInjector is for tests only and must be nil in production. Fault is
// called at each point an upload passes; a non-nil error is handled exactly
// like an error of the step just before that point (FaultPreview: like a
// failed preview), so tests can simulate a full disk (syscall.ENOSPC), a
// dying disk (syscall.EIO) or a busy database (meta.ErrBusy). A test may
// also block in Fault and kill the process to simulate a crash there.
type FaultInjector interface {
	Fault(point string) error
}

// Config wires the server to its storage. Volume, Meta and Blobs are required.
type Config struct {
	// Restart stops and starts the server again (M100); nil when the
	// process cannot (tests).
	Restart func() error
	// Container: the server runs in a container (WITHALBUM_CONTAINER=1).
	// HostDisks (M113): where the host's disks are mounted in it; the
	// dashboard offers them as backup disks to an administrator on the
	// home network ("" = none). BackupDisk (M129): one disk mounted on its
	// own, instead of or next to HostDisks.
	Container  bool
	HostDisks  string
	BackupDisk MountedDisk
	// ClassifierURL (M122): the optional photo classifier container
	// (WITHALBUM_CLASSIFIER_URL, e.g. http://classifier:8790); "" = no
	// automatic classification by tags.
	ClassifierURL string
	Volume        *storage.Volume
	Meta          meta.MetadataStore
	Blobs         *blobstore.Store
	Version       string
	// MinFreeBytes is the free space an upload must leave on the volume.
	// Uploads that would go below it are refused with 507 before anything
	// is written. Zero only requires that the upload itself fits.
	MinFreeBytes int64
	// FreeBytes reports the free space of the volume (nil: Volume.FreeBytes).
	FreeBytes func() (uint64, error)
	// IntegrityWarning makes /api/v1/health report "integrity": "warning",
	// e.g. when startup reconciliation found missing or damaged originals.
	IntegrityWarning bool
	// Faults is for tests only (see FaultInjector); nil in production.
	Faults FaultInjector
	// Auth holds the login, session and account services (NewAuth).
	// Required: Handler panics without it.
	Auth *Auth
	// Members serves invitations, memberships and ownership changes. nil:
	// Meta, which must then implement meta.Memberships (Handler panics
	// otherwise).
	Members meta.Memberships
	// Social serves likes and comments. nil: Meta, which must then
	// implement meta.Social (Handler panics otherwise).
	Social meta.Social
	// Albums serves deleted albums, the album trash and hidden assets.
	// nil: Meta, which must then implement meta.AlbumManagement (Handler
	// panics otherwise).
	Albums meta.AlbumManagement
	// Invites serves album invite links. nil: Meta, which must then
	// implement meta.InviteLinks (Handler panics otherwise).
	Invites meta.InviteLinks
	// TLS is the server's TLS identity shown to administrators (nil: no
	// TLS). It can also be set later with SetTLSInfo.
	TLS *TLSInfo
	// StartupCheck is the startup reconciliation result shown to
	// administrators (nil: not reported).
	StartupCheck *StartupCheck
}

// Server holds the HTTP handlers.
type Server struct {
	vol              *storage.Volume
	meta             meta.MetadataStore
	blobs            *blobstore.Store
	version          string
	minFree          int64
	freeBytes        func() (uint64, error)
	integrityWarning bool
	faults           FaultInjector
	auth             *Auth
	members          meta.Memberships
	social           meta.Social
	albums           meta.AlbumManagement
	invites          meta.InviteLinks
	accounts         meta.Accounts
	reports          meta.Reports
	favorites        meta.Favorites
	aiTags           meta.AITags
	activityReads    meta.ActivityReads
	subfolders       meta.Subfolders
	transfers        meta.Transfers
	linkLimit        *ratelimit.Limiter // invite link token lookups
	socialLimit      *socialLimiter
	tls              *TLSInfo
	outside          outsideSeen // M106: tailnet vs internet requests on the public route
	relay            *RelayInfo
	public           *PublicRoute
	startup          *StartupCheck
	denials          *denialLog
	uploads          uploadLocks
	previewKick      chan struct{} // wakes the preview worker (capacity 1)
	captureKick      chan struct{} // wakes the capture-time worker (capacity 1)
	visualKick       chan struct{} // wakes the visual-hash worker (capacity 1, M119)
	thumbKick        chan struct{} // wakes the thumbnail worker (capacity 1, M123)
	pairKick         chan string   // an album whose photos are to be compared now (capacity 1, M138)
	groupSlot        chan struct{} // one album is grouped at a time (M138)
	classifyKick     chan struct{} // wakes the classification worker (capacity 1, M122)
	classifierURL    string
	classifierClient *http.Client
	classifierModel  string        // the model in use; only the classification worker touches it
	classifierState  atomic.Int32  // what the worker found last (classify.go)
	playbackKick     chan struct{} // wakes the playback worker (capacity 1)
	playback         meta.PlaybackStore
	playbackNow      func() time.Time
	playbackLimit    func(durMS int64) time.Duration
	playbackGap      time.Duration   // pause between two conversions
	backups          *backupJobs     // dashboard backups (M89)
	uploadPrefs      *uploadSettings // upload parallelism advice for the apps
	container        bool            // running in a container (M113)
	hostDisks        string          // host disks mounted in the container (M113)
	backupDisk       MountedDisk     // the one backup disk mounted in the container (M129)
}

// New returns a Server for cfg.
func New(cfg Config) *Server {
	s := &Server{vol: cfg.Volume, meta: cfg.Meta, blobs: cfg.Blobs, version: cfg.Version,
		minFree: max(cfg.MinFreeBytes, 0), freeBytes: cfg.FreeBytes, integrityWarning: cfg.IntegrityWarning, faults: cfg.Faults, auth: cfg.Auth,
		members: cfg.Members, tls: cfg.TLS, startup: cfg.StartupCheck, previewKick: make(chan struct{}, 1),
		captureKick: make(chan struct{}, 1), visualKick: make(chan struct{}, 1), thumbKick: make(chan struct{}, 1), pairKick: make(chan string, 1), groupSlot: make(chan struct{}, 1), classifyKick: make(chan struct{}, 1), playbackKick: make(chan struct{}, 1), social: cfg.Social, albums: cfg.Albums, socialLimit: newSocialLimiter(),
		invites: cfg.Invites, linkLimit: newLinkLimiter()}
	s.playbackDefaults()
	var authDB *sql.DB
	if cfg.Auth != nil {
		authDB = cfg.Auth.db
	}
	s.backups = newBackupJobs(cfg.Volume, authDB, cfg.Version)
	s.uploadPrefs = newUploadSettings(cfg.Volume)
	s.container, s.hostDisks, s.backupDisk = cfg.Container, cfg.HostDisks, cfg.BackupDisk
	if d := s.backupDisk; d.Path != "" && s.hostDisks != "" {
		s.backups.rehome(filepath.Join(s.hostDisks, d.Name), d.Path)
	}
	s.classifierURL = strings.TrimRight(cfg.ClassifierURL, "/")
	s.classifierClient = &http.Client{Timeout: classifyTimeout}
	s.backups.restart = cfg.Restart
	if s.members == nil {
		s.members, _ = cfg.Meta.(meta.Memberships)
	}
	if s.social == nil {
		s.social, _ = cfg.Meta.(meta.Social)
	}
	if s.albums == nil {
		s.albums, _ = cfg.Meta.(meta.AlbumManagement)
	}
	if s.invites == nil {
		s.invites, _ = cfg.Meta.(meta.InviteLinks)
	}
	s.accounts, _ = cfg.Meta.(meta.Accounts)
	s.reports, _ = cfg.Meta.(meta.Reports)
	s.favorites, _ = cfg.Meta.(meta.Favorites)
	s.aiTags, _ = cfg.Meta.(meta.AITags)
	s.activityReads, _ = cfg.Meta.(meta.ActivityReads)
	s.subfolders, _ = cfg.Meta.(meta.Subfolders)
	s.transfers, _ = cfg.Meta.(meta.Transfers)
	if s.freeBytes == nil {
		s.freeBytes = cfg.Volume.FreeBytes
	}
	if cfg.Auth != nil {
		s.denials = newDenialLog(cfg.Auth.db)
	}
	return s
}

func (s *Server) fault(point string) error {
	if s.faults == nil {
		return nil
	}
	return s.faults.Fault(point)
}

func jsonReply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
func errorReply(w http.ResponseWriter, status int, code string) {
	jsonReply(w, status, map[string]string{"error": code})
}

// Handler returns the routing table. Every route is registered through its
// declared access policy (middleware_authz.go). It panics if Config.Auth was
// nil: no folder or asset route exists without login and access control.
func (s *Server) Handler() http.Handler {
	if s.auth == nil {
		panic("httpapi: Config.Auth is required")
	}
	if s.members == nil {
		panic("httpapi: Config.Members is required")
	}
	if s.social == nil {
		panic("httpapi: Config.Social is required")
	}
	if s.albums == nil {
		panic("httpapi: Config.Albums is required")
	}
	if s.invites == nil {
		panic("httpapi: Config.Invites is required")
	}
	rt := newRouter(s)
	rt.handle("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		// A static page without data; everything it shows comes from API
		// calls made after logging in.
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", dashboardCSP)
		_, _ = w.Write(dashboardHTML)
	})
	rt.handle("GET /api/v1/health", func(w http.ResponseWriter, r *http.Request) {
		// Report only ok/unavailable; never expose paths or volume ids here.
		storageState := "ok"
		if err := s.vol.Check(); err != nil {
			storageState = "unavailable"
		}
		integrity := "ok"
		if s.integrityWarning {
			integrity = "warning"
		}
		jsonReply(w, 200, map[string]string{"status": "ok", "version": s.version, "storage": storageState, "integrity": integrity})
	})
	rt.handle("/api/v1/", func(w http.ResponseWriter, r *http.Request) { errorReply(w, 404, "not_found") })
	s.authRoutes(rt)
	s.signInRoutes(rt)
	s.webSignInRoutes(rt)
	s.signUpRoutes(rt)
	rt.handle("GET /api/v1/folders", s.getFolders)
	rt.handle("POST /api/v1/folders", s.createFolder)
	rt.handleAlbum("GET /api/v1/folders/{folderID}", s.getFolder)
	rt.handleAlbum("PATCH /api/v1/folders/{folderID}", s.updateFolder)
	rt.handleAlbum(uploadRoute, s.upload)
	s.uploadSessionRoutes(rt)
	s.bundleRoutes(rt)
	rt.handleAlbum("GET /api/v1/folders/{folderID}/assets/{assetID}/original", s.download(false))
	rt.handleAlbum("GET /api/v1/folders/{folderID}/assets/{assetID}/preview", s.download(true))
	rt.handleAlbum("GET /api/v1/folders/{folderID}/assets/{assetID}/playback", s.getPlayback)
	s.syncRoutes(rt)
	s.syncStateRoutes(rt)
	s.socialRoutes(rt)
	s.reportRoutes(rt)
	s.favoriteRoutes(rt)
	s.aiTagRoutes(rt)
	if s.activityReads != nil {
		s.activityReadRoutes(rt)
	}
	s.subfolderRoutes(rt)
	s.coverRoutes(rt)
	s.memberRoutes(rt)
	s.albumRoutes(rt)
	s.adminRoutes(rt)
	return securityHeaders(s.noteOutside(rt.finish()))
}

// metaReadFailed replies to an unexpected metadata read error.
func metaReadFailed(w http.ResponseWriter, err error) {
	log.Printf("metadata read failed: %v", err)
	errorReply(w, 500, "metadata_read_failed")
}

// folderJSON is a folder as its owner or a member sees it: name, own role
// and what the role allows. It never names other members or files.
type folderJSON struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	CreatedAt string `json:"created_at"`
	Role      string `json:"role"`
	CanRead   bool   `json:"can_read"`
	CanUpload bool   `json:"can_upload"`
	// MemberCount (owner and members whose accounts are active; no
	// pending invitations) only for callers who may read the folder: an
	// upload-only member learns nothing about the album beyond its name.
	MemberCount *int `json:"member_count,omitempty"`
	// HideLocation (readers only, like MemberCount): the owner hides the
	// location of the folder's assets from members (PATCH /folders/{id}).
	HideLocation *bool `json:"hide_location,omitempty"`
	// AnalyzeOthers (readers only, "ai_tags", M120): the owner allows
	// accounts using automatic classification to see the tags of photos
	// other members put in this album (PATCH /folders/{id}).
	AnalyzeOthers *bool `json:"analyze_others,omitempty"`
	// CanManageAssets (readers only): the caller may remove and restore
	// any asset, see the trash and hide assets (OWNER, CONTRIBUTOR).
	CanManageAssets *bool `json:"can_manage_assets,omitempty"`
	// IsManager (M94): the caller is a manager of the album (role is then
	// CONTRIBUTOR, which older clients understand). Absent otherwise.
	IsManager bool `json:"is_manager,omitempty"`
	// SubfoldersRev (readers only, "album_folders"): changes with every
	// change of the album's subfolder tree; fetch GET .../subfolders again
	// when it differs from the last one seen.
	SubfoldersRev *int64 `json:"subfolders_rev,omitempty"`
	// Cover (readers only, "album_covers", M102): the cover the owner or a
	// manager chose; absent = the default cover (the most recent photo).
	Cover *coverJSON `json:"cover,omitempty"`
	// CanSetCover (readers only, "album_covers"): the caller may choose,
	// replace or clear the cover (OWNER, MANAGER).
	CanSetCover *bool `json:"can_set_cover,omitempty"`
	// MyNickname ("album_nicknames", M108): the name the caller goes by in
	// this album; absent = its account name.
	MyNickname string `json:"my_nickname,omitempty"`
}

func folderView(p authz.Principal, fa meta.FolderAccess) folderJSON {
	v := folderJSON{ID: fa.Folder.ID, Name: fa.Folder.Name, CreatedAt: fa.Folder.CreatedAt, Role: role(p.UserID, fa.Access),
		CanRead:   authz.Allowed(p, authz.ListAlbumAssets, &fa.Access),
		CanUpload: authz.Allowed(p, authz.UploadAsset, &fa.Access),
		IsManager: fa.Access.OwnerID != p.UserID && fa.Access.HasMembership && fa.Access.MemberRole == authz.Manager}
	if fa.Access.OwnerID == p.UserID || fa.Access.HasMembership {
		v.MyNickname = fa.Folder.MyNickname
	}
	if v.CanRead {
		n, hide, manage := fa.MemberCount, fa.Folder.HideLocation, authz.Allowed(p, authz.DeleteAsset, &fa.Access)
		v.MemberCount, v.HideLocation, v.CanManageAssets = &n, &hide, &manage
		others := fa.Folder.AnalyzeOthers
		v.AnalyzeOthers = &others
		rev := fa.Folder.SubfoldersRev
		v.SubfoldersRev = &rev
		v.Cover = coverView(p, fa)
		set := authz.Allowed(p, authz.SetAlbumCover, &fa.Access)
		v.CanSetCover = &set
	}
	return v
}

// updateFolder: PATCH /folders/{id} {"hide_location": bool}, the owner's
// album settings. The owner keeps seeing locations either way; members
// see "location": null while it is true. A change appends asset_updated
// for every asset with a location so that members' clients refresh them.
//
// M94: {"name": "..."} renames the album (OWNER, MANAGER), like POST
// /folders: trimmed, 1-80 characters, no control characters. Both fields
// may come together; a field the caller may not change is 403 and nothing
// is written.
func (s *Server) updateFolder(w http.ResponseWriter, r *http.Request, a albumRequest) {
	var req struct {
		HideLocation  *bool   `json:"hide_location"`
		Name          *string `json:"name"`
		AnalyzeOthers *bool   `json:"analyze_others"`
	}
	if !a.allowed(authz.RenameAlbum) && !a.allowed(authz.UpdateAlbumSettings) {
		errorReply(w, 403, "forbidden")
		return
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.HideLocation == nil && req.Name == nil && req.AnalyzeOthers == nil {
		errorReply(w, 400, "invalid_settings")
		return
	}
	var name string
	if req.Name != nil {
		name = strings.TrimSpace(*req.Name)
		if len(name) == 0 || len([]rune(name)) > 80 || !plainLabel(name) {
			errorReply(w, 400, "invalid_folder_name")
			return
		}
	}
	if (req.Name != nil && !a.allowed(authz.RenameAlbum)) || ((req.HideLocation != nil || req.AnalyzeOthers != nil) && !a.allowed(authz.UpdateAlbumSettings)) {
		errorReply(w, 403, "forbidden")
		return
	}
	if !s.storageReady(w) {
		return
	}
	fa := a.Folder
	var err error
	if req.Name != nil {
		if fa, err = s.members.RenameFolder(r.Context(), s.change(a, authz.RenameAlbum, ""), name); err != nil {
			membershipError(w, "rename folder", err)
			return
		}
	}
	if req.HideLocation != nil {
		if fa, err = s.members.SetHideLocation(r.Context(), s.change(a, authz.UpdateAlbumSettings, ""), *req.HideLocation); err != nil {
			membershipError(w, "update folder", err)
			return
		}
	}
	if req.AnalyzeOthers != nil {
		if fa, err = s.aiTags.SetAnalyzeOthers(r.Context(), s.change(a, authz.UpdateAlbumSettings, ""), *req.AnalyzeOthers); err != nil {
			membershipError(w, "update folder", err)
			return
		}
		s.kickClassify()
	}
	jsonReply(w, 200, folderView(a.P, fa))
}

// getFolders lists only the folders the caller owns or is a member of.
func (s *Server) getFolders(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	list, err := s.meta.ListFoldersFor(r.Context(), p.UserID)
	if err != nil {
		metaReadFailed(w, err)
		return
	}
	folders := []folderJSON{}
	for _, fa := range list {
		if authz.Allowed(p, authz.GetAlbumMetadata, &fa.Access) {
			folders = append(folders, folderView(p, fa))
		}
	}
	jsonReply(w, 200, map[string]any{"folders": folders})
}

func (s *Server) getFolder(w http.ResponseWriter, r *http.Request, a albumRequest) {
	jsonReply(w, 200, folderView(a.P, a.Folder))
}

// Denials found when an authorization is repeated inside a write
// transaction (meta.Authorizer).
var (
	errDenied = errors.New("permission denied")  // 403
	errHidden = errors.New("folder not visible") // 404
)

// recheck returns a meta.Authorizer that repeats the decision for action at
// commit time, and reports through canRead whether the caller could then
// read the folder.
func recheck(action authz.Action, canRead *bool) meta.Authorizer {
	return func(p authz.Principal, access authz.AlbumAccess) error {
		if canRead != nil {
			*canRead = authz.Allowed(p, authz.ListAlbumAssets, &access)
		}
		if authz.Allowed(p, action, &access) {
			return nil
		}
		if action != authz.CreateAlbum && !authz.Allowed(p, authz.GetAlbumMetadata, &access) {
			return errHidden
		}
		return errDenied
	}
}

// createFolder: SERVER_ADMIN or can_create_albums (checked by the route
// policy and again inside the transaction); the creator is the only owner.
// An optional Idempotency-Key (same form as for uploads, scoped to the
// account and the session's device) makes a retry safe: a key already
// used with the same name creates nothing and gets the folder it created
// (201, Idempotency-Replayed: true) as the caller sees it now; with
// another name it is 422 idempotency_key_reused.
func (s *Server) createFolder(w http.ResponseWriter, r *http.Request) {
	id, _ := IdentityFrom(r.Context())
	p := principal(id)
	key, hasKey := r.Header[http.CanonicalHeaderKey(headerIdempotencyKey)]
	if hasKey && (len(key) != 1 || !validIdempotencyKey(key[0])) {
		errorReply(w, 400, "invalid_idempotency_key")
		return
	}
	var request struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&request); err != nil {
		errorReply(w, 400, "invalid_json")
		return
	}
	request.Name = strings.TrimSpace(request.Name)
	if len(request.Name) == 0 || len([]rune(request.Name)) > 80 || !plainLabel(request.Name) {
		errorReply(w, 400, "invalid_folder_name")
		return
	}
	if !s.storageReady(w) {
		return
	}
	req := meta.NewFolder{Name: request.Name, OwnerID: p.UserID, SessionID: id.SessionID, Authorize: recheck(authz.CreateAlbum, nil)}
	var folder meta.Folder
	var replayed bool
	var err error
	if hasKey {
		folder, replayed, err = s.meta.CreateFolderOnce(r.Context(), req, meta.Idempotency{DeviceID: id.DeviceID, Key: key[0]})
	} else {
		folder, err = s.meta.CreateFolder(r.Context(), req)
	}
	switch {
	case errors.Is(err, errDenied):
		errorReply(w, 403, "forbidden")
		return
	case errors.Is(err, meta.ErrIdempotencyMismatch):
		errorReply(w, 422, "idempotency_key_reused")
		return
	case errors.Is(err, meta.ErrIDGeneration):
		errorReply(w, 500, "random_failure")
		return
	case err != nil:
		writeFailed(w, "create folder", err, "metadata_write_failed")
		return
	}
	if replayed {
		// The folder as the caller sees it now (role, member count): it
		// may have been shared, transferred or archived since.
		fa, err := s.meta.GetFolderAccess(r.Context(), folder.ID, p.UserID)
		if errors.Is(err, meta.ErrFolderNotFound) || err == nil && !authz.Allowed(p, authz.GetAlbumMetadata, &fa.Access) {
			errorReply(w, 404, "folder_not_found")
			return
		}
		if err != nil {
			metaReadFailed(w, err)
			return
		}
		w.Header().Set("Idempotency-Replayed", "true")
		jsonReply(w, 201, folderView(p, fa))
		return
	}
	// A new folder has its creator (active, just re-checked) and nobody else.
	jsonReply(w, 201, folderView(p, meta.FolderAccess{Folder: folder, Access: authz.AlbumAccess{OwnerID: p.UserID}, MemberCount: 1}))
}

// storageReady re-verifies the volume right before a write. On failure it
// replies 503 storage_unavailable and the caller must not write anything.
func (s *Server) storageReady(w http.ResponseWriter) bool {
	if err := s.vol.Check(); err != nil {
		log.Printf("storage unavailable, refusing write: %v", err)
		errorReply(w, 503, "storage_unavailable")
		return false
	}
	return true
}

// writeFailed replies to a failed write. Errors that a client should handle
// differently from a plain server error get their own status:
//
//   - full volume (ENOSPC, EDQUOT, SQLITE_FULL): 507 insufficient_storage
//   - I/O error (EIO, SQLITE_IOERR): 503 storage_io_error
//   - database write lock not available in time: 503 busy, Retry-After: 1
//   - storage volume gone or replaced: 503 storage_unavailable
//
// Everything else is 500 with the given code.
func writeFailed(w http.ResponseWriter, what string, err error, code string) {
	log.Printf("%s failed: %v", what, err)
	switch {
	case storage.IsNoSpace(err):
		errorReply(w, 507, "insufficient_storage")
	case storage.IsIOError(err):
		errorReply(w, 503, "storage_io_error")
	case errors.Is(err, meta.ErrBusy):
		w.Header().Set("Retry-After", "1")
		errorReply(w, 503, "busy")
	case errors.Is(err, errVolumeLost):
		errorReply(w, 503, "storage_unavailable")
	default:
		errorReply(w, 500, code)
	}
}

// errVolumeLost marks a failed volume re-check inside the commit.
var errVolumeLost = errors.New("storage volume lost")

// uploadBudget returns how many bytes this upload may write: the free space
// minus the reserve and minus what open upload sessions other than
// exceptUpload still expect, capped at limit. ok is false (and a reply was
// sent) when the volume cannot take any upload or cannot be queried.
func (s *Server) uploadBudget(w http.ResponseWriter, r *http.Request, exceptUpload string, limit int64) (int64, bool) {
	free, err := s.freeBytes()
	if errors.Is(err, storage.ErrFreeSpaceUnsupported) {
		return limit, true // no statfs on this platform; ENOSPC still maps to 507
	}
	if err != nil {
		log.Printf("cannot query free space, refusing write: %v", err)
		errorReply(w, 503, "storage_unavailable")
		return 0, false
	}
	reserved, err := s.meta.ReservedUploadBytes(r.Context(), exceptUpload)
	if err != nil {
		metaReadFailed(w, err)
		return 0, false
	}
	need := uint64(s.minFree) + uint64(max(reserved, 0))
	if free <= need {
		log.Printf("refusing upload: %d bytes free, reserve %d, open upload sessions expect %d", free, s.minFree, reserved)
		errorReply(w, 507, "insufficient_storage")
		return 0, false
	}
	return int64(min(free-need, uint64(limit))), true
}

// upload stores one original. Commit order (each step durable before the
// next): temp file in incoming/ fsynced -> renamed into the pool and the pool
// directory fsynced -> preview (optional) -> one metadata transaction, inside
// which the caller's permission, the volume and the pool file are re-checked
// right before COMMIT -> response. A success status is therefore only sent
// once file and metadata are both on disk. A crash or error before COMMIT
// leaves at most a temp file or an unreferenced pool file, which startup
// reconciliation removes or quarantines (blobstore.Reconcile); retrying the
// upload is always safe.
//
// Whether the bytes are new to the server, already stored for another
// folder, or already in this folder does not change the steps taken before
// the commit: the pool file is promoted (or the existing one re-verified)
// and the preview generated in every case, and every outcome commits a
// receipt row (Idempotency-Key), so the database write and its sync happen
// for known bytes too. The latency can still differ slightly (a new pool
// file needs new directory entries synced); that is a known, documented
// limit. Callers who can read the folder get
// "created" (201) or "already_present" (200) and the asset; a caller who may
// only upload (UPLOADER) always gets the same 202 receipt.
func (s *Server) upload(w http.ResponseWriter, r *http.Request, a albumRequest) {
	ctx := r.Context()
	folderID := a.Folder.Folder.ID
	deviceID := strings.TrimSpace(r.Header.Get("X-Device-ID"))
	if len(deviceID) > 100 || !plainLabel(deviceID) {
		errorReply(w, 400, "invalid_device_id")
		return
	}
	key := r.Header.Get(headerIdempotencyKey)
	if key == "" {
		errorReply(w, 400, "idempotency_key_required")
		return
	}
	if !validIdempotencyKey(key) {
		errorReply(w, 400, "invalid_idempotency_key")
		return
	}
	// Scoped to this account, its session's device and this folder.
	idem := meta.Idempotency{DeviceID: a.ID.DeviceID, Key: key}
	// Fail fast before spooling the body to a volume that is already gone.
	if !s.storageReady(w) {
		return
	}
	// Refuse before writing anything if the upload cannot fit. A body of
	// unknown length is limited to the budget while it is staged.
	budget, ok := s.uploadBudget(w, r, "", MaxUploadSize)
	if !ok {
		return
	}
	if r.ContentLength > budget && r.ContentLength <= MaxUploadSize {
		errorReply(w, 507, "insufficient_storage")
		return
	}

	body := newUploadBody(w, r)
	staged, err := s.blobs.Stage(body, budget)
	body.finish()
	if err == nil {
		if err = s.fault(FaultAfterStage); err != nil {
			staged.Remove()
		}
	}
	switch {
	case err == nil:
	case errors.Is(err, blobstore.ErrTooLarge):
		if budget < MaxUploadSize && r.ContentLength <= MaxUploadSize {
			errorReply(w, 507, "insufficient_storage")
		} else {
			errorReply(w, 413, "file_too_large")
		}
		return
	case errors.Is(err, blobstore.ErrEmpty):
		errorReply(w, 400, "empty_file")
		return
	case errors.Is(err, blobstore.ErrCopy):
		errorReply(w, 400, "upload_failed")
		return
	case errors.Is(err, blobstore.ErrTempCreate):
		writeFailed(w, "stage upload", err, "temp_failed")
		return
	case errors.Is(err, blobstore.ErrClose):
		writeFailed(w, "stage upload", err, "temp_close_failed")
		return
	case errors.Is(err, blobstore.ErrWrite):
		writeFailed(w, "stage upload", err, "temp_write_failed")
		return
	default: // ErrSync, injected faults
		writeFailed(w, "stage upload", err, "file_sync_failed")
		return
	}
	defer staged.Remove()
	sha := staged.SHA256
	if declared := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Content-SHA256"))); declared != "" && declared != sha {
		errorReply(w, 422, "hash_mismatch")
		return
	}
	name := uploadFilename(r.Header.Get("X-Filename"), sha)
	// The same key with other bytes is a client error; refuse it before the
	// bytes reach the pool. A retry with the same bytes goes through every
	// step again (same work as a first attempt) and the commit then answers
	// what was stored the first time.
	if rc, err := s.meta.LookupReceipt(ctx, a.P.UserID, folderID, idem); err == nil && rc.SHA256 != sha {
		errorReply(w, 422, "idempotency_key_reused")
		return
	} else if err != nil && !errors.Is(err, meta.ErrReceiptNotFound) {
		metaReadFailed(w, err)
		return
	}
	s.commitOriginal(w, r, a, original{staged: staged, name: name, deviceLabel: deviceID, idem: idem, route: uploadRoute, subfolder: placeHeader(r, a)})
}

// uploadFilename is the stored name of an upload from the X-Filename
// header (percent-encoding allowed), see storedFilename.
func uploadFilename(filename, sha string) string {
	// The local dashboard percent-encodes non-ASCII filenames for headers.
	if decoded, err := url.QueryUnescape(filename); err == nil {
		filename = decoded
	}
	return storedFilename(filename, sha)
}

// storedFilename is the last path element of the client's name, or the
// hash when there is no usable name. ".." is not a usable name: apps and
// browsers save a download under it, and joined to a directory it names
// the parent.
func storedFilename(filename, sha string) string {
	name := filepath.Base(strings.ReplaceAll(filename, "\\", "/"))
	if name == "" || name == "." || name == ".." || name == "/" || len(name) > 240 {
		name = sha
	}
	return name
}

// original is a complete, verified original on its way into a folder.
type original struct {
	staged      *blobstore.StagedFile
	name        string
	deviceLabel string
	idem        meta.Idempotency
	uploadID    string // the upload session it came from, if any
	subfolder   string // the album folder to put a new photo in (X-Subfolder-ID)
	route       string // the route pattern, for the denial log
}

// placeHeader is the album folder a new photo goes into (X-Subfolder-ID,
// 2026-12-07), for callers who may organize the album's folders (OWNER,
// MANAGER, CONTRIBUTOR). Anyone else's header is ignored: an upload-only
// member learns nothing about the album's folders. An unknown or removed
// folder puts the photo at the top (the store checks it in the commit).
func placeHeader(r *http.Request, a albumRequest) string {
	id := r.Header.Get("X-Subfolder-ID")
	if id == "" || len(id) > 64 || !a.allowed(authz.OrganizeAlbum) {
		return ""
	}
	return id
}

// commitOriginal stores a staged original (single request or completed
// upload session) and replies. It never removes the staged file; the
// caller does (a single upload's temp file always, an upload session's
// partial file only after a successful commit). It reports whether the
// original was committed.
func (s *Server) commitOriginal(w http.ResponseWriter, r *http.Request, a albumRequest, o original) bool {
	ctx := r.Context()
	folderID := a.Folder.Folder.ID
	staged, sha := o.staged, o.staged.SHA256
	if staged.MimeType == blobstore.MIMEBinaryPlist {
		errorReply(w, 415, "not_media")
		return false
	}
	// Blob before metadata: the pool file must be durable before
	// CommitUpload makes the asset visible. For bytes the pool already holds
	// Promote re-hashes the existing file (and puts it back if it is missing
	// or damaged), which also keeps the work the same as for new bytes.
	if !s.storageReady(w) || !s.promote(w, staged) {
		return false
	}
	previewStatus := s.makePreview(staged)
	if err := s.fault(FaultAfterPreview); err != nil {
		writeFailed(w, "upload", err, "storage_failed")
		return false
	}
	// Re-check: the pool rename and preview above may have taken a while.
	if !s.storageReady(w) {
		return false
	}
	poolPath := s.blobs.PoolPath(sha)
	canRead := false
	idem := o.idem
	res, err := s.meta.CommitUpload(ctx, meta.CommitRequest{
		FolderID:    folderID,
		SubfolderID: o.subfolder,
		DeviceID:    o.deviceLabel,
		UserID:      a.P.UserID,
		SessionID:   a.ID.SessionID,
		Asset: meta.Asset{SHA256: sha, Filename: o.name, MimeType: staged.MimeType, Bytes: staged.Size,
			PreviewReady: previewStatus == meta.PreviewStatusReady, PreviewStatus: previewStatus},
		// Every outcome writes its receipt, so a new asset and bytes the
		// folder already holds take the same write path.
		Idempotency:     &idem,
		UploadSessionID: o.uploadID,
		// The permission checked when the request arrived may have been
		// revoked while the body was streaming: decide again on what is
		// stored now, under the database write lock.
		Authorize: recheck(authz.UploadAsset, &canRead),
		// Runs under the database write lock right before COMMIT, so the
		// window between this check and the commit is as small as possible.
		BeforeCommit: func() error {
			if err := s.fault(FaultBeforeCommit); err != nil {
				return err
			}
			if err := s.vol.Check(); err != nil {
				return fmt.Errorf("%w: %w", errVolumeLost, err)
			}
			fi, err := os.Stat(poolPath)
			if err != nil {
				return fmt.Errorf("pool file before commit: %w", err)
			}
			if fi.Size() != staged.Size {
				return fmt.Errorf("pool file has %d bytes before commit, want %d", fi.Size(), staged.Size)
			}
			return nil
		},
	})
	if err == nil {
		err = s.fault(FaultAfterCommit)
	}
	if !s.uploadCommitError(w, r, a, o.route, err) {
		return false
	}
	if previewStatus == meta.PreviewStatusPending {
		s.kickPreviews()
	}
	s.recordCaptureHeader(r, folderID, sha)
	// Every outcome wakes the capture-time worker (it finds nothing to do
	// for bytes it has already read) and the playback worker (a video's
	// original was queued in the commit).
	s.kickCaptures()
	s.kickVisualHashes()
	s.kickClassify()
	s.kickPlayback()
	uploadReply(w, folderID, sha, staged.Size, res, canRead)
	return true
}

// promote moves a verified original into the pool (or re-verifies the
// pool's copy of the same bytes). On failure it replies and returns false.
func (s *Server) promote(w http.ResponseWriter, staged *blobstore.StagedFile) bool {
	err := s.blobs.Promote(staged, staged.SHA256)
	if err == nil {
		err = s.fault(FaultAfterPromote)
	}
	if err != nil {
		writeFailed(w, "promote upload", err, "storage_failed")
		return false
	}
	return true
}

// makePreview makes the preview of a promoted original whose type has a
// built-in converter and returns the preview status to commit. The preview
// is derived data: its failure never fails the upload. It is (re)generated
// for known bytes too; the result is the same file. Types an external tool
// converts are left to the preview worker after the commit (pending), for
// new and known bytes alike.
func (s *Server) makePreview(staged *blobstore.StagedFile) string {
	switch s.blobs.PreviewMode(staged.MimeType) {
	case blobstore.PreviewBuiltin:
		if err := s.fault(FaultPreview); err == nil && s.blobs.MakePreview(staged.SHA256) == nil {
			return meta.PreviewStatusReady
		}
		return meta.PreviewStatusFailed
	case blobstore.PreviewExternal:
		return meta.PreviewStatusPending
	}
	return meta.PreviewStatusUnsupported
}

// uploadCommitError replies to a failed CommitUpload and returns false, or
// returns true when err is nil.
func (s *Server) uploadCommitError(w http.ResponseWriter, r *http.Request, a albumRequest, route string, err error) bool {
	folderID := a.Folder.Folder.ID
	switch {
	case err == nil:
		return true
	case errors.Is(err, errHidden), errors.Is(err, meta.ErrFolderNotFound):
		log.Printf("upload refused at commit: no longer a member of the folder")
		s.denied(r, a.P.UserID, route, 404, folderID)
		errorReply(w, 404, "folder_not_found")
	case errors.Is(err, errDenied):
		log.Printf("upload refused at commit: permission revoked during the upload")
		s.denied(r, a.P.UserID, route, 403, folderID)
		errorReply(w, 403, "forbidden")
	case errors.Is(err, meta.ErrIdempotencyMismatch):
		errorReply(w, 422, "idempotency_key_reused")
	case errors.Is(err, meta.ErrUploadNotFound):
		errorReply(w, 404, "upload_not_found")
	default:
		writeFailed(w, "commit upload", err, "metadata_write_failed")
	}
	return false
}

// uploadReply answers a committed (or replayed) upload. Callers who can
// read the folder get the asset; an upload-only caller (UPLOADER) gets the
// same 202 receipt whatever happened, which only repeats what it sent.
func uploadReply(w http.ResponseWriter, folderID, sha string, size int64, res meta.CommitResult, canRead bool) {
	if res.Replayed {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	if !canRead {
		// Upload-only: nothing about the folder's contents, the asset or
		// whether these bytes were already stored.
		jsonReply(w, 202, map[string]any{"result": "accepted", "folder_id": folderID, "sha256": sha, "bytes": size})
		return
	}
	status, result := 201, "created"
	if res.Result == meta.ResultAlreadyPresent {
		status, result = 200, "already_present"
	}
	jsonReply(w, status, map[string]any{"result": result, "asset_id": res.Asset.ID, "folder_id": folderID, "sha256": sha,
		"preview_ready": res.Asset.PreviewReady, "preview_status": res.Asset.PreviewStatus})
}

// download serves an original or preview of an asset that is linked to the
// folder in the path (the route policy has checked the caller may read it).
// An asset ID of another folder, even one the caller can read, and a hidden
// asset for a caller who may not see it, is 404.
func (s *Server) download(preview bool) albumHandler {
	return func(w http.ResponseWriter, r *http.Request, a albumRequest) {
		asset, err := s.meta.GetFolderAsset(r.Context(), a.Folder.Folder.ID, r.PathValue("assetID"), a.view())
		if errors.Is(err, meta.ErrAssetNotFound) {
			errorReply(w, 404, "asset_not_found")
			return
		}
		if err != nil {
			metaReadFailed(w, err)
			return
		}
		if !preview {
			serveOriginal(w, r, s.blobs.PoolPath(asset.SHA256), asset.MimeType, asset.Filename)
			return
		}
		if !asset.PreviewReady {
			errorReply(w, 404, "preview_not_ready")
			return
		}
		path, size := "", "standard"
		// 2026-12-07: the viewer asks for ?size=large (large_previews): a
		// sharper preview made from the original on first request. When
		// there is none (video, small original, no converter) or it cannot
		// be made now, the standard preview answers; X-Preview-Size says
		// which.
		// 2026-12-09: the gallery grid asks for ?size=small (small_previews):
		// a lighter preview made from the standard one (see blobstore
		// SmallPreview); the standard preview answers when it is already
		// small or the small one cannot be made now.
		// 2026-12-19 (M123): ?size=thumb (grid_thumbs) is lighter still and
		// made ahead of time by the thumbnail worker (see blobstore Thumb);
		// when there is none the small preview answers as for ?size=small.
		// M133: after a restore the standard preview may be missing until it
		// is made again. Whatever is made from it (a thumbnail that is not
		// there, the small preview) and the standard preview itself have it
		// made now; a thumbnail that is there and the large preview (made
		// from the original) do not wait for it.
		standard := func() bool {
			if path != "" {
				return true
			}
			err := s.blobs.EnsurePreview(r.Context(), asset.SHA256)
			if err == nil {
				path = s.blobs.PreviewPath(asset.SHA256)
				return true
			}
			if r.Context().Err() == nil {
				log.Printf("preview %s: missing and not made again: %v", asset.SHA256[:12], err)
				errorReply(w, 404, "preview_not_ready")
			}
			return false
		}
		q := r.URL.Query().Get("size")
		if q == "thumb" {
			if !s.blobs.HasThumb(asset.SHA256) && !standard() {
				return
			}
			switch p, err := s.blobs.Thumb(asset.SHA256); {
			case err == nil:
				path, size, q = p, "thumb", ""
			case errors.Is(err, blobstore.ErrNoThumb):
				q = ""
			default:
				log.Printf("thumbnail %s: %v", asset.SHA256[:12], err)
				q = "small"
			}
		}
		switch q {
		case "small":
			if !standard() {
				return
			}
			switch p, err := s.blobs.SmallPreview(asset.SHA256); {
			case err == nil:
				path, size = p, "small"
			case errors.Is(err, blobstore.ErrNoSmallPreview):
			default:
				log.Printf("small preview %s: %v", asset.SHA256[:12], err)
			}
		case "large":
			switch p, err := s.blobs.LargePreview(r.Context(), asset.SHA256, asset.MimeType); {
			case err == nil:
				path, size = p, "large"
			case errors.Is(err, blobstore.ErrNoLargePreview):
			case r.Context().Err() != nil:
				return
			default:
				log.Printf("large preview %s: %v", asset.SHA256[:12], err)
			}
		}
		if !standard() {
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("X-Preview-Size", size)
		http.ServeFile(w, r, path)
	}
}

// serveOriginal serves a stored original as it is, whatever its type, as
// an attachment and never as a document of this origin (stored HTML or SVG
// must not run script next to the dashboard's session). Range and If-Range
// requests are answered by http.ServeFile.
func serveOriginal(w http.ResponseWriter, r *http.Request, path, mimeType, filename string) {
	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("Content-Security-Policy", downloadCSP)
	disposition := ""
	// Names stored before ".." was refused (storedFilename) are not sent.
	if filename != "" && filename != "." && filename != ".." {
		disposition = mime.FormatMediaType("attachment", map[string]string{"filename": filename})
	}
	if disposition == "" {
		disposition = "attachment"
	}
	w.Header().Set("Content-Disposition", disposition)
	http.ServeFile(w, r, path)
}
