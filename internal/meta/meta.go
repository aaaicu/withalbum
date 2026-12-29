// Package meta defines the metadata store used by the HTTP API: folders and
// their owner and members, assets, folder links and per-folder change events.
//
// Implementations only store metadata. Blob files live in internal/blobstore,
// and callers must verify the storage volume before calling a write method.
// The store reports how a user is related to a folder (FolderAccess) and
// re-reads it inside write transactions (Authorizer); the decision itself is
// always made by the caller with internal/authz.Allowed.
package meta

import (
	"context"
	"errors"
	"time"

	"github.com/aaaicu/withalbum/internal/authz"
)

// Folder is an album.
type Folder struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	CreatedAt string `json:"created_at"`
	// HideLocation is the owner's album setting: members do not see where
	// the folder's photos were taken (Asset.Location). Not part of the PoC
	// format.
	HideLocation bool `json:"-"`
	// AnalyzeOthers is the owner's album setting (M120): accounts that use
	// automatic classification may see the tags of the photos other
	// members put in this album, not only of their own.
	AnalyzeOthers bool `json:"-"`
	// SubfoldersRev changes with every change of the album's subfolder
	// tree (M95); clients fetch the tree again when it differs.
	SubfoldersRev int64 `json:"-"`
	// Cover (M102): the photo of the album chosen as its cover, while it is
	// in the album (not in the trash) — CoverHidden when it is hidden from
	// viewers — or the SHA-256 of an image of its own. Neither: the default
	// cover (the most recent photo, chosen by clients).
	CoverAssetID  string `json:"-"`
	CoverHidden   bool   `json:"-"`
	CoverImageSHA string `json:"-"`
	// MyNickname (M108) is the caller's own nickname in the album, "" when
	// it goes by its account name there (FolderAccess of the caller only).
	MyNickname string `json:"-"`
}

// Location is where an original was taken, as read from its metadata by
// the server (capturetime.ExtractLocation): WGS 84 degrees and the
// recorded horizontal accuracy in metres (0: not recorded).
type Location struct {
	Lat, Lon  float64
	AccuracyM float64
}

// Camera is the device an original was taken with (EXIF Make, Model,
// LensModel, FocalLengthIn35mmFilm; QuickTime make/model). Empty fields
// were not recorded.
type Camera struct {
	Make, Model, Lens string
	Focal35mm         int
}

// MediaInfo is what the capture-time worker read about the camera and the
// pixel size of an original (0×0: unknown).
type MediaInfo struct {
	Camera        *Camera
	Width, Height int
}

// Asset is one original in a folder. ID is a random, opaque identifier;
// SHA256 identifies the bytes (the blob) and is internal to the server. Two
// folders holding the same bytes share the blob but not the asset (assets
// imported from the PoC state.json may be linked to several folders).
//
// The JSON tags are the PoC state.json format (internal/meta/jsonstore, which
// only produces legacy data for tests and uses the SHA-256 as ID). The HTTP
// API builds its own response bodies.
type Asset struct {
	ID           string `json:"id"`
	SHA256       string `json:"-"`
	Filename     string `json:"filename"`
	MimeType     string `json:"mime_type"`
	Bytes        int64  `json:"bytes"`
	PreviewReady bool   `json:"preview_ready"`
	// PreviewStatus is one of the PreviewStatus* constants; PreviewReady
	// is PreviewStatus == PreviewStatusReady. Not part of the PoC format.
	PreviewStatus string `json:"-"`
	UploadedAt    string `json:"uploaded_at"`
	// CapturedAt is when the photo or video was taken, as read from the
	// original by the server (capturetime.Time.String), or "" when it is
	// unknown or not read yet. Never the upload time.
	CapturedAt string `json:"-"`
	// DurationMS is the playing time of the original in milliseconds, as
	// read from its movie header (capturetime.Duration), or 0 when it is
	// not a movie, unknown or not read yet.
	DurationMS int64 `json:"-"`
	// Location is where the asset's original was taken, nil when it is
	// unknown or not read yet. For a Live Photo it is the still's, or its
	// paired video's when the still records none (PairedVideo.Location).
	// Personal data: the HTTP API shows it only to readers of the folder
	// (and not to members when the folder hides it).
	Location *Location `json:"-"`
	// Camera is the device the original was taken with, as its metadata
	// records it (capturetime.ExtractMediaInfo), nil when unknown or not
	// read yet. For a Live Photo the still's.
	Camera *Camera `json:"-"`
	// Width and Height are the original's pixel size as displayed, 0 when
	// unknown or not read yet.
	Width  int `json:"-"`
	Height int `json:"-"`
	// VisualHash is the 16-hex-digit difference hash of the original's
	// preview (M119), "" when not made yet or the preview is unreadable.
	VisualHash string `json:"-"`
	// LocationHiddenBy is the user_id of the uploader when that account
	// chose to hide the location of its photos from others
	// (users.hide_my_location); "" otherwise. Readers other than that
	// account must not be shown Location.
	LocationHiddenBy string `json:"-"`
	// UploaderName is the display name of the account that uploaded the
	// asset, or "" when there is none or the account is disabled or cannot
	// log in. Read only; never the login name, user_id or e-mail.
	UploaderName string `json:"-"`
	// MediaKind is assets.media_kind (MediaImage, MediaVideo,
	// MediaLivePhoto, ...); "" for legacy data that has none.
	MediaKind string `json:"-"`
	// Pairing is how a Live Photo's still and video were matched
	// (PairingVerified, PairingUnverified); "" for other assets.
	Pairing string `json:"-"`
	// PairedVideo is the paired video of a Live Photo (Role
	// RolePairedVideo); the zero Component when the asset has none. The
	// asset's own SHA256, MimeType and Bytes are always the still.
	PairedVideo Component `json:"-"`
	// Playback is the state of the playback copy of a video asset's
	// original (PlaybackStore), nil when the original has none (not a
	// video asset, or a store without playback copies).
	Playback *Playback `json:"-"`
	// Hidden: the asset is hidden in the folder it was read from
	// (AlbumManagement); only a ViewAll read returns hidden assets.
	Hidden bool `json:"-"`
	// Subfolder is the subfolder of the folder it was read from that holds
	// the asset, "" at the top (M95).
	Subfolder string `json:"-"`
	// Blurred: members see it blurred in the folder it was read from until
	// they open it (M112, display only).
	Blurred bool `json:"-"`
}

// Playback is the state of the playback copy of one original: a smaller
// MP4 (H.264 + AAC, at most 1080p) made by the playback worker. Bytes,
// Width and Height are set when Status is PlaybackReady.
type Playback struct {
	Status        string // PlaybackPending, PlaybackReady, PlaybackFailed, PlaybackUnsupported
	Bytes         int64
	Width, Height int
}

// Playback states (Playback.Status, blob_playback.status). PlaybackIdle is
// internal: no video asset in use holds the bytes and the copy was
// deleted; it is never shown.
const (
	PlaybackPending     = "pending"
	PlaybackReady       = "ready"
	PlaybackFailed      = "failed"
	PlaybackUnsupported = "unsupported"
	PlaybackIdle        = "idle"
)

// Playback reasons (blob_playback.reason): short codes, never paths.
const (
	PlaybackNoConverter   = "no_converter"   // unsupported: no tool on this server
	PlaybackOriginalSmall = "original_small" // unsupported: the copy would not be meaningfully smaller
	PlaybackTooLong       = "too_long"       // unsupported: longer than the worker converts
	PlaybackConvertError  = "convert_error"  // the tool failed
	PlaybackTimeout       = "timeout"        // the tool ran out of time
	PlaybackBadOutput     = "invalid_output" // the tool's output was refused
	PlaybackFileMissing   = "file_missing"   // pending again: a ready copy was missing
)

// PlaybackJob is an original whose playback copy is pending.
type PlaybackJob struct {
	SHA256     string
	MimeType   string
	Bytes      int64
	DurationMS int64 // 0: unknown (not read yet, or none)
	Attempts   int   // failed runs so far
}

// PlaybackResult settles one PlaybackJob (SetPlayback). Status is the new
// state: PlaybackReady (with Bytes, Width, Height), PlaybackFailed,
// PlaybackUnsupported, or PlaybackPending for a failed run that is retried
// at RetryAt (Attempts counts it).
type PlaybackResult struct {
	SHA256        string
	Status        string
	Reason        string
	Bytes         int64
	Width, Height int
	Attempts      int
	RetryAt       time.Time
}

// PlaybackStats are the totals of the playback copies (no album, no name).
type PlaybackStats struct {
	Pending, Ready, Failed, Unsupported int64
	ReadyBytes                          int64 // bytes of the ready copies
}

// PlaybackStore is a MetadataStore that keeps the state of playback
// copies. A video asset linked to a folder queues its original in the same
// transaction (pending); the worker takes pending originals, records each
// result, and releases the copies of originals no video asset in use
// holds any more.
type PlaybackStore interface {
	// PendingPlayback returns up to limit pending originals that a video
	// asset in use holds and whose retry time is not after now, newest
	// first.
	PendingPlayback(ctx context.Context, now time.Time, limit int) ([]PlaybackJob, error)
	// SetPlayback records r for an original whose copy is pending (any
	// other state is left as it is, and nothing is appended). When the
	// shown status changes it appends one EventAssetUpdated to every
	// folder holding a video asset of the original, in the same
	// transaction. It returns the number of events.
	SetPlayback(ctx context.Context, r PlaybackResult) (int, error)
	// RequeuePlayback makes the copy of sha pending again (a ready copy
	// whose file is missing, an unsupported one whose tool is now there),
	// if its status is from, with reason, and appends events like
	// SetPlayback. It reports whether the row changed.
	RequeuePlayback(ctx context.Context, sha, from, reason string) (bool, error)
	// RequeueUnsupported requeues every copy that is unsupported for
	// reason (a tool that is now available) and returns how many.
	RequeueUnsupported(ctx context.Context, reason string) (int, error)
	// UnreferencedPlayback returns up to limit originals whose copy is not
	// idle although no video asset in use holds them any more.
	UnreferencedPlayback(ctx context.Context, limit int) ([]string, error)
	// ReleasePlayback marks the copy of sha idle if, checked again in the
	// transaction, no video asset in use holds it; the caller then deletes
	// the file. It reports whether it did.
	ReleasePlayback(ctx context.Context, sha string) (bool, error)
	// ReadyPlayback returns up to limit ready copies (original hash and the
	// recorded size of the copy) with a hash greater than after, in hash
	// order (checking that the files exist).
	ReadyPlayback(ctx context.Context, after string, limit int) ([]PlaybackJob, error)
	// PlaybackStatus returns the status of the copy of sha, "" when there
	// is no row.
	PlaybackStatus(ctx context.Context, sha string) (string, error)
	// PlaybackStats returns the totals.
	PlaybackStats(ctx context.Context) (PlaybackStats, error)
}

// Component is an extra original of an asset (asset_components), stored
// as its own blob. The asset's primary original (the still of a Live
// Photo) is Asset.SHA256, not a Component.
type Component struct {
	Role     string // RolePairedVideo
	SHA256   string
	Filename string
	MimeType string
	Bytes    int64
	// DurationMS: as Asset.DurationMS, for this original.
	DurationMS int64
	// Location: where this original was taken, nil when unknown.
	Location *Location
}

// Media kinds (assets.media_kind).
const (
	MediaImage     = "image"
	MediaVideo     = "video"
	MediaLivePhoto = "live_photo" // a still (the asset's original) and its paired video
	MediaOther     = "other"
)

// Component roles. RoleStill names the primary original of a bundle (the
// asset's own original); RolePairedVideo is stored as a Component.
const (
	RoleStill       = "still"
	RolePairedVideo = "paired_video"
)

// Pairing states of a Live Photo (assets.pairing_state).
const (
	// PairingVerified: both originals carry the same Apple content
	// identifier.
	PairingVerified = "verified"
	// PairingUnverified: at least one carries none the server could read.
	PairingUnverified = "unverified"
)

// CaptureResult is what the capture-time worker read from one original
// (SetCaptureTimes). CapturedAt "" records that the original has no
// readable capture time, DurationMS 0 that it has no readable duration.
type CaptureResult struct {
	SHA256      string
	CapturedAt  string // capturetime.Time.String
	CapturedUTC string // the UTC instant (RFC 3339, "Z"), or "" without one
	DurationMS  int64  // capturetime.Duration
	// Location (capturetime.ExtractLocation), nil when the original
	// records none.
	Location *Location
	// Media (capturetime.ExtractMediaInfo): camera and pixel size, the
	// zero value when the original records neither.
	Media MediaInfo
}

// CaptureHint is the capture time an app's photo library knows for an
// original (SetCaptureHints).
type CaptureHint struct {
	SHA256      string
	CapturedAt  string // capturetime.Time.String (Offset or UTC kind)
	CapturedUTC string // the UTC instant (RFC 3339, "Z")
}

// Preview states of an asset (Asset.PreviewStatus).
const (
	PreviewStatusReady       = "ready"       // the JPEG preview exists
	PreviewStatusPending     = "pending"     // waiting for the preview worker
	PreviewStatusFailed      = "failed"      // the converter could not make one
	PreviewStatusUnsupported = "unsupported" // no converter for this type on this server
)

// Link records that an asset belongs to a folder.
type Link struct {
	AssetID          string `json:"asset_id"`
	UploaderDeviceID string `json:"uploader_device_id"`
	AddedAt          string `json:"added_at"`
}

// Event is one entry of a folder's change feed. Seq starts at 1 per folder
// and increases by one with every event.
type Event struct {
	Seq              int64  `json:"seq"`
	Kind             string `json:"kind"`
	AssetID          string `json:"asset_id"`
	FolderID         string `json:"folder_id"`
	UploaderDeviceID string `json:"uploader_device_id"`
	OccurredAt       string `json:"occurred_at"`
	// CommentID is the comment of a comment_* event, "" otherwise.
	CommentID string `json:"comment_id,omitempty"`
}

// Event kinds. EventAssetRemoved is a tombstone: the asset is no longer in
// the folder (its original stays on disk; other folders are not affected).
// Hiding and showing an asset (AlbumManagement) is EventAssetUpdated in a
// ViewAll feed; in a ViewVisible feed hiding is EventAssetRemoved, showing
// EventAssetAdded, and every event of an asset that is hidden now is
// EventAssetRemoved, so the feed never names a hidden asset's data and its
// sequence numbers stay the same in both views.
const (
	EventAssetAdded   = "asset_added"   // written by CommitUpload
	EventAssetRemoved = "asset_removed" // written by RemoveAsset
	// EventAssetUpdated: the asset's metadata changed (its preview status,
	// written by SetPreviewStatus, or its capture time or duration,
	// written by SetCaptureTimes); read it again. Its
	// UploaderDeviceID is that of the asset's asset_added event in the same
	// folder (the server made the change, no device did).
	EventAssetUpdated = "asset_updated"
	// Social events (meta.Social). They carry no uploader device ("").
	// EventLikesUpdated: the like set of the asset in this folder changed.
	EventLikesUpdated = "likes_updated"
	// EventCommentAdded, EventCommentUpdated (edited) and
	// EventCommentRemoved (deleted) name the comment in Event.CommentID.
	EventCommentAdded   = "comment_added"
	EventCommentUpdated = "comment_updated"
	EventCommentRemoved = "comment_removed"
)

// FeedState locates a folder's change feed. Epoch identifies the feed of
// this folder in this database as seen with one View: it differs between
// folders and views and changes when the database is restored from a
// backup, so a sync cursor carrying another epoch does not belong to this
// feed (a reader whose view changed reloads the snapshot). Events with Seq <= PrunedSeq
// may no longer be kept (retention; nothing prunes events yet).
type FeedState struct {
	Epoch     string
	LastSeq   int64
	PrunedSeq int64
}

// Idempotency names one upload request of a client: the session's device
// and the client's Idempotency-Key. Together with CommitRequest.UserID and
// FolderID it identifies the request; keys of other accounts, devices or
// folders never match.
type Idempotency struct {
	DeviceID string // devices.device_id of the uploading session
	Key      string
}

// Receipt is the stored outcome of a committed upload request.
type Receipt struct {
	SHA256    string
	Bytes     int64
	Result    string // ResultCreated, ResultAlreadyPresent or (bundles) ResultUpgraded
	AssetID   string
	CreatedAt string
	// PairedSHA256 is the paired video of a bundle's receipt, "" for a
	// single original.
	PairedSHA256 string
}

// ReceiptTTL is how long a receipt is kept (PruneUploadReceipts). A retry
// after that is a new request; the content is still deduplicated
// (ResultAlreadyPresent), so nothing is stored twice.
const ReceiptTTL = 30 * 24 * time.Hour

// CommitResult values.
const (
	ResultCreated        = "created"         // new blob; a new asset linked to the folder
	ResultLinked         = "linked"          // known blob; a new asset linked to the folder
	ResultAlreadyPresent = "already_present" // the folder already holds these bytes; nothing changed
	// ResultUpgraded (bundles): the folder held the still as a still-only
	// asset; the paired video was attached to that asset.
	ResultUpgraded = "upgraded"
)

var (
	ErrFolderNotFound = errors.New("folder not found")
	ErrAssetNotFound  = errors.New("asset not found")
	// ErrUserNotFound: no account with this user_id.
	ErrUserNotFound = errors.New("user not found")
	// ErrIDGeneration means no random identifier could be generated.
	ErrIDGeneration = errors.New("id generation failed")
	ErrInvalidLimit = errors.New("limit must be positive")
	// ErrIdempotencyMismatch: the idempotency key was already used by this
	// account and device for this folder with other bytes.
	ErrIdempotencyMismatch = errors.New("idempotency key already used for other content")
	ErrReceiptNotFound     = errors.New("upload receipt not found")
	// ErrCursorInvalid: a sync position beyond the folder's last event.
	ErrCursorInvalid = errors.New("sync cursor is not a position of this feed")
	// ErrBusy means a write could not get the database write lock in time
	// (concurrent writers). Nothing was written; retrying later is safe.
	ErrBusy = errors.New("metadata store is busy")
	// ErrUploadNotFound: no upload session with this ID that belongs to this
	// account, device and folder and has not expired.
	ErrUploadNotFound = errors.New("upload session not found")
	// ErrUploadConflict: the session is not at the offset the write assumed
	// (another request moved it), or it is no longer open.
	ErrUploadConflict = errors.New("upload session changed")
	// ErrUploadCommitted: the idempotency key of a new session was already
	// committed with the same bytes (by a single request or a session that
	// has since been pruned). CreateUploadSession returns it as an
	// *UploadCommittedError carrying the stored outcome.
	ErrUploadCommitted = errors.New("upload already committed")
	// ErrTooManyUploads: the account has MaxOpenUploads open sessions.
	ErrTooManyUploads = errors.New("too many open upload sessions")
	// ErrBundleNotFound: no upload bundle with this ID that belongs to this
	// account, device and folder and has not expired (or, for a commit, it
	// is no longer open).
	ErrBundleNotFound = errors.New("upload bundle not found")
	// ErrComponentConflict: the folder already holds the bundle's still as
	// an asset with another paired video (or one that cannot take this
	// one). Existing originals are never replaced; nothing was written.
	ErrComponentConflict = errors.New("the folder holds this still with another paired video")
)

// UploadCommittedError is ErrUploadCommitted with the stored outcome of the
// committed request, as a replay of it: Result is what CommitUpload would
// answer for the same request again (Replayed set, Asset as it is now). It
// is read in the transaction that found the receipt, after Authorize.
type UploadCommittedError struct {
	Result CommitResult
}

func (e *UploadCommittedError) Error() string { return ErrUploadCommitted.Error() }
func (e *UploadCommittedError) Unwrap() error { return ErrUploadCommitted }

// Upload session states (UploadSession.Status).
const (
	UploadOpen      = "open"
	UploadCompleted = "completed"
)

// UploadSessionTTL is how long an upload session lives after its last
// change (creation, an appended chunk, completion).
const UploadSessionTTL = 24 * time.Hour

// MaxOpenUploads bounds the open upload sessions of one account.
const MaxOpenUploads = 16

// UploadSession is a resumable upload of one original in chunks. It is
// visible only to its account, its device and its folder.
type UploadSession struct {
	ID          string // random, 32 hex digits
	UserID      string
	DeviceID    string // devices.device_id of the creating session
	FolderID    string
	Key         string // Idempotency-Key
	SHA256      string // declared SHA-256 of the whole original
	TotalBytes  int64
	Received    int64 // bytes durably appended so far
	Filename    string
	DeviceLabel string // X-Device-ID label, recorded at commit
	Status      string // UploadOpen or UploadCompleted
	CreatedAt   string
	ExpiresAt   string
	// BundleID and Role are set for a component session of an upload
	// bundle (Role RoleStill or RolePairedVideo). Such a session only takes
	// chunks; it is completed and cancelled through its bundle.
	BundleID string
	Role     string
}

// Upload bundle kinds (Bundle.Kind).
const BundleLivePhoto = "live_photo"

// MaxPairedVideoSize bounds the paired video of a Live Photo.
const MaxPairedVideoSize int64 = 512 << 20

// Bundle is an upload of several originals that become one asset: for
// BundleLivePhoto a still and its paired video. Each component is an
// upload session (chunks, resume) of the bundle; completing the bundle
// commits all of them in one transaction. Like an upload session it is
// visible only to its account, device and folder, and it expires with its
// components (UploadSessionTTL after the last change of any of them).
type Bundle struct {
	ID          string // random, 32 hex digits
	UserID      string
	DeviceID    string
	FolderID    string
	Key         string // the client's Idempotency-Key
	Kind        string // BundleLivePhoto
	Status      string // UploadOpen or UploadCompleted
	DeviceLabel string
	CreatedAt   string
	ExpiresAt   string
	// Components: the still first, then the paired video.
	Components []UploadSession
}

// Component returns the bundle's session of role.
func (b Bundle) Component(role string) (UploadSession, bool) {
	for _, c := range b.Components {
		if c.Role == role {
			return c, true
		}
	}
	return UploadSession{}, false
}

// NewBundleComponent declares one original of a new bundle.
type NewBundleComponent struct {
	Role     string // RoleStill or RolePairedVideo
	SHA256   string
	Bytes    int64
	Filename string
}

// NewBundle is a CreateBundle request. Its fields are those of
// NewUploadSession; Components must hold exactly one still and one paired
// video.
type NewBundle struct {
	UserID      string
	SessionID   string
	DeviceID    string
	FolderID    string
	Key         string
	Kind        string
	DeviceLabel string
	Components  []NewBundleComponent
	// Authorize re-checks the caller inside the write transaction (required).
	Authorize Authorizer
	// Reserve: as NewUploadSession.Reserve, for the components together.
	Reserve func(reserved int64) error
}

// BundleRef names an upload bundle as seen by its owner.
type BundleRef struct {
	ID       string
	UserID   string
	DeviceID string
	FolderID string
}

// BundleCommit commits a bundle whose components are complete, verified
// and in the pool.
type BundleCommit struct {
	Ref BundleRef
	// SubfolderID: see CommitRequest.SubfolderID.
	SubfolderID string
	SessionID   string // the caller's auth session, see NewFolder.SessionID
	DeviceLabel string // X-Device-ID label, recorded as uploader device
	// Still is the asset's original (SHA256, Filename, MimeType, Bytes,
	// PreviewReady, PreviewStatus); Video the paired video (SHA256,
	// Filename, MimeType, Bytes).
	Still Asset
	Video Component
	// Pairing (PairingVerified or PairingUnverified) and PairingID (the
	// content identifier, "" when unknown) are recorded on a new or
	// upgraded asset.
	Pairing   string
	PairingID string
	// Authorize re-checks the caller inside the write transaction
	// (required); it is called for every outcome, a replay included.
	Authorize Authorizer
	// AddOnConflict, if set, is called after Authorize. When it returns
	// true, a still the folder already holds with another paired video (or
	// in an asset that other folders share) is stored as a new asset
	// instead of failing with ErrComponentConflict: an upload-only caller
	// must not learn what the folder holds, and its bytes are kept.
	AddOnConflict func() bool
	// BeforeCommit: as CommitRequest.BeforeCommit (not called for a
	// replay).
	BeforeCommit func() error
}

// NewUploadSession is a CreateUploadSession request.
type NewUploadSession struct {
	UserID      string
	SessionID   string // the caller's auth session, see NewFolder.SessionID
	DeviceID    string
	FolderID    string
	Key         string
	SHA256      string
	TotalBytes  int64
	Filename    string
	DeviceLabel string
	// Authorize re-checks the caller inside the write transaction (required).
	Authorize Authorizer
	// Reserve is called inside the write transaction with the bytes that
	// other open sessions still expect; an error refuses the new session
	// (the HTTP API answers 507 when the volume cannot hold them and this
	// one). Required.
	Reserve func(reserved int64) error
}

// UploadRef names an upload session as seen by its owner.
type UploadRef struct {
	ID       string
	UserID   string
	DeviceID string
	FolderID string
}

// PreviewJob is an original whose assets wait for a preview.
type PreviewJob struct {
	SHA256   string
	MimeType string
}

// Authorizer re-checks a write inside the store's write transaction, with
// the principal and the folder access exactly as stored at that moment. The
// principal is inactive (Active false) when the account is disabled or
// cannot log in, or when the request's session or its device is revoked; an
// unknown account gives the zero Principal. A non-nil error aborts the write.
type Authorizer func(p authz.Principal, access authz.AlbumAccess) error

// NewFolder is a CreateFolder request.
type NewFolder struct {
	Name    string
	OwnerID string // users.user_id of the creator, who becomes the only owner
	// SessionID is the creator's session; empty for console tools and tests.
	SessionID string
	// Authorize, if set, runs inside the write transaction before anything
	// is written (access is the zero AlbumAccess). If it returns an error
	// nothing is written and CreateFolder returns an error wrapping it.
	Authorize Authorizer
}

// FolderAccess is a folder together with one user's relation to it.
// Access.OwnerID is always set; HasMembership and MemberRole describe the user.
type FolderAccess struct {
	Folder Folder
	Access authz.AlbumAccess
	// MemberCount is the owner and the members (every role) whose accounts
	// are active and can log in. Pending invitations are not counted. The
	// HTTP API shows it only to callers who may read the folder.
	MemberCount int
}

// CommitRequest links an uploaded blob to a folder.
type CommitRequest struct {
	FolderID string
	// SubfolderID, if set, is the folder of the album the new photo goes
	// into (2026-12-07; X-Subfolder-ID). A folder no longer in the album
	// puts it at the top. A photo the album already holds stays where it is.
	SubfolderID string
	DeviceID    string // free-form device label of the uploader (X-Device-ID)
	// UserID is the uploading account, recorded as uploader (empty: none).
	UserID string
	// SessionID is the uploader's session, see NewFolder.SessionID.
	SessionID string
	// Asset describes the original by SHA256, Filename, MimeType, Bytes and
	// PreviewReady. The store assigns ID and UploadedAt. The blob file must
	// already be in place.
	Asset Asset
	// Authorize, if set, re-checks the uploader against account, session,
	// owner and membership as stored at that moment, under the write lock, so
	// a permission revoked during the upload is honored. It is called for
	// every outcome, ResultAlreadyPresent included. If it returns an error
	// nothing is written and CommitUpload returns an error wrapping it.
	Authorize Authorizer
	// BeforeCommit, if set, is called after all changes are prepared and
	// immediately before they are made durable, while the store holds its
	// write lock. If it returns an error nothing is written and CommitUpload
	// returns an error wrapping it. It is not called when nothing is
	// written: ResultAlreadyPresent without Idempotency, or a replay. The
	// HTTP API re-verifies the storage volume and the pool file here.
	BeforeCommit func() error
	// Idempotency, if set (UserID must be set too), records a receipt in the
	// same transaction, for every outcome including ResultAlreadyPresent.
	// If a receipt for the same request exists, nothing is written and its
	// result is returned with Replayed set (after Authorize); if that receipt
	// is for other bytes, CommitUpload returns ErrIdempotencyMismatch.
	Idempotency *Idempotency
	// UploadSessionID, if set, is the open upload session (of UserID and
	// Idempotency.DeviceID, for FolderID) these bytes came from: the same
	// transaction marks it completed, for every outcome including a replay.
	// If it is not open, CommitUpload returns ErrUploadNotFound and writes
	// nothing.
	UploadSessionID string
}

// CommitResult reports what CommitUpload did. Asset is the stored asset: the
// new one, or the folder's existing one for ResultAlreadyPresent.
type CommitResult struct {
	Result   string
	Asset    Asset
	Replayed bool // the stored result of an earlier request with the same idempotency key
}

// FolderMatch is an asset FindFolderAssets found.
type FolderMatch struct {
	AssetID string
	// PairedSHA256 is the asset's paired video ("" when it has none), so
	// that a client can tell a still-only asset it may complete with a
	// Live Photo bundle.
	PairedSHA256 string
}

// StorageUsage compares the originals the albums hold with what the pool
// stores. Every SHA-256 is stored once, however many albums (or accounts)
// hold it, so AlbumBytes can be larger than StoredBytes. Totals only:
// nothing about any one album.
type StorageUsage struct {
	StoredOriginals int64 // originals in the pool (blobs rows)
	StoredBytes     int64 // their bytes
	// AlbumCopies counts originals as the albums hold them: one per asset
	// currently in a folder, plus one for its paired video, archived
	// folders included (their data is kept).
	AlbumCopies int64
	AlbumBytes  int64 // the bytes of AlbumCopies, as if each were its own file
	// SavedBytes is AlbumBytes minus the bytes of the distinct originals
	// those copies use: what storing each SHA-256 once saves.
	SavedBytes int64
}

// StorageUsageReporter is a MetadataStore that can report StorageUsage.
type StorageUsageReporter interface {
	StorageUsage(ctx context.Context) (StorageUsage, error)
}

// EventPage is one page of a folder's change feed.
type EventPage struct {
	Events []Event // never nil
	// Assets holds the assets of the events in Events other than
	// asset_removed (asset_added, asset_updated and the social events) that
	// are still linked to the folder, by Asset.ID, as they are now; never
	// nil. An asset that was removed since is left out (its
	// asset_removed event follows).
	Assets     map[string]Asset
	NextCursor int64     // last Seq in Events, or the input cursor if empty
	HasMore    bool      // events after NextCursor exist
	State      FeedState // read before the events
}

// AssetPage is one page of the assets currently linked to a folder, in
// Asset.ID order.
type AssetPage struct {
	Assets  []Asset   // never nil
	HasMore bool      // assets after the last one exist
	State   FeedState // read before the assets
}

// Invitation statuses (folder_invitations.status). A pending invitation
// whose ExpiresAt has passed is reported as InvitationExpired; the stored
// row may still say pending.
const (
	InvitationPending  = "pending"
	InvitationAccepted = "accepted"
	InvitationRevoked  = "revoked"
	InvitationExpired  = "expired"
	InvitationDeclined = "declined" // by the invitee
)

// InvitationTTL is how long an invitation can be accepted.
const InvitationTTL = 7 * 24 * time.Hour

// Invitation names one registered account (InviteeID) that the folder's
// owner invited with Role. Only that account can accept it, with its own
// session; the ID is random but is not a secret.
type Invitation struct {
	ID          string
	FolderID    string
	FolderName  string
	InviteeID   string
	InviteeName string // display name
	InviterID   string
	InviterName string // display name
	Role        authz.AlbumRole
	Status      string // effective status, see InvitationPending
	CreatedAt   string
	ExpiresAt   string
	AcceptedAt  string // "" unless accepted
	DeclinedAt  string // "" unless declined (and not before migration 0019)
	RevokedAt   string // "" unless revoked (and not before migration 0019)
	// Reason is why a revoked invitation was revoked (Reason* in
	// invites.go; "" if unknown).
	Reason string
	// AnsweredAt is when it stopped being pending: accepted, declined or
	// revoked at, or its expiry; "" for a pending one and when unknown.
	AnsweredAt string
	// MemberNow: the invitee is now the owner or a member of the folder
	// (which is in use). Set by InvitationHistory only.
	MemberNow bool
	// LinkID is the invite link it was created by ("" for an invitation
	// the owner addressed to the account).
	LinkID string
}

// Member is the owner (Role "OWNER") or a member of a folder.
type Member struct {
	UserID      string
	DisplayName string
	Role        string // "OWNER" or an authz.AlbumRole
	Active      bool   // the account can log in
	JoinedAt    string // created_at of the folder for the owner
}

// AlbumChange is a membership write made by an authenticated user.
type AlbumChange struct {
	FolderID  string // "" for Accept/DeclineInvitation (taken from the invitation)
	ActorID   string // users.user_id of the caller
	SessionID string // the caller's session, see NewFolder.SessionID
	// TargetID is the user (invitee, member, new owner) or the invitation
	// the change is about.
	TargetID string
	Role     authz.AlbumRole // CreateInvitation and SetMemberRole
	// ReplacePending (CreateInvitation): a pending invitation of the same
	// folder and account is revoked (ReasonReplaced) instead of refused.
	ReplacePending bool
	// Nickname (AcceptInvitation, M108): the name the invitee goes by in
	// the album from the start, already validated; "" = the account name.
	// ErrNicknameTaken refuses the whole acceptance.
	Nickname string
	// Authorize re-checks the caller inside the write transaction, with the
	// account, session, owner and membership as stored at that moment. It is
	// required; its error aborts the change and is returned wrapped.
	Authorize Authorizer
	// BeforeCommit, if set, runs after every change is prepared, right
	// before COMMIT. Its error rolls everything back (tests inject faults).
	BeforeCommit func() error
}

// Membership errors.
var (
	ErrInvalidRole = errors.New("invalid album role")
	// ErrInviteeNotFound: no account with this ID can be invited (unknown,
	// disabled or unable to log in). The three are not told apart.
	ErrInviteeNotFound    = errors.New("invitee not found")
	ErrAlreadyMember      = errors.New("already owner or member")
	ErrInvitationPending  = errors.New("a pending invitation exists")
	ErrInvitationNotFound = errors.New("invitation not found")
	// ErrInvitationGone: accepted, revoked, expired or declined; it cannot
	// be used. It comes wrapped in a GoneError naming the reason.
	ErrInvitationGone = errors.New("invitation no longer valid")
	// ErrNotInvitee: the invitation names another account.
	ErrNotInvitee     = errors.New("invitation is addressed to another account")
	ErrMemberNotFound = errors.New("member not found")
	// ErrNicknameTaken (M108): another member of the album goes by that
	// name there (nickname or account name).
	ErrNicknameTaken = errors.New("nickname taken")
	ErrTargetIsOwner = errors.New("target is the owner")
	// ErrNewOwnerInactive: the member chosen as new owner cannot log in.
	ErrNewOwnerInactive = errors.New("new owner account is not active")
	// ErrNewOwnerNotFound: no account has the ID chosen as new owner.
	ErrNewOwnerNotFound = errors.New("new owner account not found")
	// ErrFolderNotArchived: the folder exists but is not archived, so an
	// administrator may not reassign it (only its owner can transfer it).
	ErrFolderNotArchived = errors.New("folder is not archived")
	// ErrOwnerOnly: a manager tried to make or unmake a manager, or to
	// change a manager's role (M94); only the owner may.
	ErrOwnerOnly = errors.New("only the owner may do this")
	// ErrInvalidFolderName: empty, too long or not a plain label.
	ErrInvalidFolderName = errors.New("invalid folder name")
	// ErrProposalNotFound: no pending proposal with this ID in the folder.
	ErrProposalNotFound = errors.New("invite proposal not found")
	// ErrProposalPending: the account already has an open proposal here.
	ErrProposalPending = errors.New("a pending proposal exists")
	// ErrTooManyProposals: the folder has MaxPendingProposals open.
	ErrTooManyProposals = errors.New("too many pending proposals")
)

// MaxPendingProposals bounds a folder's open invitation proposals.
const MaxPendingProposals = 50

// Proposal is a member's request that the owner or a manager invite
// someone (M94). Approval creates an ordinary Invitation.
type Proposal struct {
	ID           string
	FolderID     string
	ProposerID   string
	ProposerName string
	InviteeID    string
	InviteeName  string
	Role         authz.AlbumRole
	Status       string // pending, approved, rejected
	CreatedAt    string
	InvitationID string // approved only
}

// OwnedFolders is what an administrator may know about the folders an
// account owns: how many are in use, how many are deleted (restorable by
// their owner, purged later), and the IDs of the archived ones. Never
// names, members or contents.
type OwnedFolders struct {
	Active   int
	Deleted  int
	Archived []ArchivedFolder
}

// ArchivedFolder is an archived folder as an administrator sees it.
type ArchivedFolder struct {
	ID         string
	CreatedAt  string
	ArchivedAt string
}

// Reassignment is the result of ReassignArchivedOwner.
type Reassignment struct {
	FolderID        string
	PreviousOwnerID string
	NewOwnerID      string
	ArchivedAt      string
}

// Memberships manages invitations, memberships, ownership transfer and
// archiving. Every write runs in one transaction that re-checks the caller
// (AlbumChange.Authorize) and records an audit_log row; either all of it is
// committed or none of it. Folders keep exactly one owner at all times.
type Memberships interface {
	// CreateInvitation invites TargetID with Role to FolderID, valid for
	// InvitationTTL. ErrInviteeNotFound, ErrAlreadyMember (the owner or a
	// member), ErrInvitationPending (one per folder and account, unless
	// ReplacePending).
	CreateInvitation(ctx context.Context, c AlbumChange) (Invitation, error)
	// ListFolderInvitations returns the folder's pending invitations.
	ListFolderInvitations(ctx context.Context, folderID string) ([]Invitation, error)
	// InvitationHistory returns a page of the invitations q selects.
	// ErrInvalidCursor.
	InvitationHistory(ctx context.Context, q InvitationQuery) (InvitationPage, error)
	// RevokeInvitation cancels invitation TargetID of FolderID.
	// ErrInvitationNotFound (unknown or of another folder), ErrInvitationGone.
	RevokeInvitation(ctx context.Context, c AlbumChange) error
	// ListInvitationsFor returns the pending invitations addressed to userID
	// for folders that are not archived.
	ListInvitationsFor(ctx context.Context, userID string) ([]Invitation, error)
	// AcceptInvitation makes the caller a member with the invited role and
	// returns the folder with the caller's new relation.
	// ErrInvitationNotFound, ErrNotInvitee, ErrInvitationGone (also when the
	// folder was archived or its owner changed), ErrAlreadyMember.
	AcceptInvitation(ctx context.Context, c AlbumChange) (FolderAccess, error)
	// DeclineInvitation marks invitation TargetID declined, as the caller.
	// It is decided like AcceptInvitation: ErrInvitationNotFound,
	// ErrNotInvitee, ErrInvitationGone (also when the folder was archived
	// or its owner changed). Nothing is written unless it is declined; a
	// declined invitation is no longer pending, so the owner may invite the
	// same account again.
	DeclineInvitation(ctx context.Context, c AlbumChange) error
	// ListMembers returns the owner first, then the members by join time.
	ListMembers(ctx context.Context, folderID string) ([]Member, error)
	// SetMemberRole changes member TargetID's role. ErrMemberNotFound,
	// ErrTargetIsOwner.
	SetMemberRole(ctx context.Context, c AlbumChange) (Member, error)
	// RemoveMember deletes member TargetID. ErrMemberNotFound, ErrTargetIsOwner.
	RemoveMember(ctx context.Context, c AlbumChange) error
	// TransferOwnership makes member TargetID the owner; the previous owner
	// becomes a CONTRIBUTOR and pending invitations are revoked.
	// ErrMemberNotFound, ErrTargetIsOwner (the caller), ErrNewOwnerInactive.
	TransferOwnership(ctx context.Context, c AlbumChange) error
	// ArchiveFolder hides the folder from everyone (data is kept) and revokes
	// its pending invitations.
	ArchiveFolder(ctx context.Context, c AlbumChange) error
	// SetHideLocation sets the folder's HideLocation and returns the folder
	// with the caller's relation as stored afterwards. When the value
	// changes it appends one EventAssetUpdated for every asset of the
	// folder that has a location, so that members' clients drop or get it
	// again; an unchanged value writes nothing.
	SetHideLocation(ctx context.Context, c AlbumChange, hide bool) (FolderAccess, error)
	// RenameFolder sets the folder's name (already validated) and returns
	// the folder as the caller sees it afterwards. An unchanged name writes
	// nothing. Audited folder.rename.
	RenameFolder(ctx context.Context, c AlbumChange, name string) (FolderAccess, error)
	// ProposeInvitation records the caller's proposal that TargetID join
	// with Role. ErrInvalidRole, ErrInviteeNotFound, ErrAlreadyMember,
	// ErrInvitationPending, ErrProposalPending, ErrTooManyProposals.
	ProposeInvitation(ctx context.Context, c AlbumChange) (Proposal, error)
	// ListProposals returns the folder's pending proposals, oldest first.
	ListProposals(ctx context.Context, folderID string) ([]Proposal, error)
	// DecideProposal approves (creating an invitation from the proposer
	// with Role, or the proposed role when Role is "") or rejects proposal
	// TargetID. ErrProposalNotFound, and on approval CreateInvitation's
	// errors (the proposal then stays pending).
	DecideProposal(ctx context.Context, c AlbumChange, approve bool) (Proposal, error)
	// HideMyLocation reports userID's users.hide_my_location.
	HideMyLocation(ctx context.Context, userID string) (bool, error)
	// SetHideMyLocation sets userID's own hide_my_location (audited
	// user.set_hide_my_location). When the value changes it appends one
	// EventAssetUpdated to every folder holding an asset that account
	// uploaded and that has a location; an unchanged value writes nothing.
	SetHideMyLocation(ctx context.Context, userID string, hide bool) error
	// SetNickname (M108) sets the caller's own nickname in folder
	// c.FolderID (already validated; "" = the account name again) and
	// returns it. The caller must be its owner or a member
	// (ErrMemberNotFound); ErrNicknameTaken when another member goes by
	// that name there. Every asset the caller put in the album gets an
	// asset_updated event (its uploader name changed).
	SetNickname(ctx context.Context, c AlbumChange, nickname string) (string, error)
	// OwnedFolders reports the folders userID owns (for account
	// administration: an account that owns folders cannot be disabled).
	OwnedFolders(ctx context.Context, userID string) (OwnedFolders, error)
	// ReassignArchivedOwner makes TargetID the owner of the archived folder
	// FolderID, so that its previous owner's account can be disabled. It is
	// an administrator's operation: Authorize decides on the caller alone
	// (the AlbumAccess passed is the zero value). The folder stays archived,
	// so the new owner gains no access to it; the previous owner does not
	// become a member, a membership of the new owner is dropped and pending
	// invitations are revoked. ErrFolderNotFound (unknown),
	// ErrFolderNotArchived, ErrTargetIsOwner, ErrNewOwnerNotFound,
	// ErrNewOwnerInactive.
	ReassignArchivedOwner(ctx context.Context, c AlbumChange) (Reassignment, error)
}

// MetadataStore is safe for concurrent use. Write methods either apply all of
// their changes durably or none of them.
//
// Nothing here decides permissions. A caller serving a user decides with
// authz.Allowed on GetFolderAccess and passes an Authorizer to every write,
// so that the decision is repeated right before the commit.
type MetadataStore interface {
	// CreateFolder stores a new folder with a fresh random ID, owned by
	// req.OwnerID, which must be an active account.
	CreateFolder(ctx context.Context, req NewFolder) (Folder, error)
	// CreateFolderOnce is CreateFolder for a request named by an
	// idempotency key of req.OwnerID's device id.DeviceID. In the same
	// transaction it records the key (folder_create_receipts), or, if the
	// key is recorded already, creates nothing and returns that folder
	// with replayed true (after req.Authorize, like a new request). A key
	// recorded with another name is ErrIdempotencyMismatch. Concurrent
	// requests with one key create one folder.
	CreateFolderOnce(ctx context.Context, req NewFolder, id Idempotency) (f Folder, replayed bool, err error)
	// ListFolders returns all folders in unspecified order (never nil). It
	// is for maintenance and tests, never for answering a user.
	ListFolders(ctx context.Context) ([]Folder, error)
	// ListFoldersFor returns the folders userID owns or is a member of, with
	// the user's relation, oldest first (never nil).
	ListFoldersFor(ctx context.Context, userID string) ([]FolderAccess, error)
	// GetFolder returns ErrFolderNotFound for an unknown id.
	GetFolder(ctx context.Context, id string) (Folder, error)
	// GetFolderAccess returns the folder and userID's relation to it, which
	// may be none at all. It returns ErrFolderNotFound for an unknown,
	// archived or deleted folder.
	GetFolderAccess(ctx context.Context, folderID, userID string) (FolderAccess, error)
	// CommitUpload atomically registers the blob (if new) and a new asset,
	// links the asset to the folder and appends one EventAssetAdded event.
	// If the folder already holds an asset with the same bytes it changes
	// nothing and returns ResultAlreadyPresent with that asset. It returns
	// ErrFolderNotFound for an unknown folder.
	CommitUpload(ctx context.Context, req CommitRequest) (CommitResult, error)
	// ListEvents returns up to limit events with Seq > cursor, in Seq order,
	// as seen with view (see the event kinds). It returns ErrFolderNotFound
	// for an unknown folder and ErrInvalidLimit for limit <= 0.
	ListEvents(ctx context.Context, folderID string, cursor int64, limit int, view View) (EventPage, error)
	// FeedState returns the folder's feed position for view. ErrFolderNotFound.
	FeedState(ctx context.Context, folderID string, view View) (FeedState, error)
	// ListFolderAssets returns up to limit assets currently linked to the
	// folder that q selects, with Asset.ID > after, in Asset.ID order (a
	// snapshot page). ErrFolderNotFound, ErrInvalidLimit.
	ListFolderAssets(ctx context.Context, folderID, after string, limit int, q AssetQuery) (AssetPage, error)
	// FindFolderAssets returns, for each given SHA-256 that the folder
	// currently holds as an asset's original (visible with view), that
	// asset there (by its smallest ID). It never looks at other folders.
	FindFolderAssets(ctx context.Context, folderID string, shas []string, view View) (map[string]FolderMatch, error)
	// RemoveAsset moves asset c.TargetID of c.FolderID to the folder's trash
	// (AlbumManagement) and appends an EventAssetRemoved event, re-checking
	// the caller (c.Authorize) and writing an audit row in the same
	// transaction. The asset row, its likes and comments and the original
	// file are kept. ErrAssetNotFound (unknown, removed already, or of
	// another folder).
	RemoveAsset(ctx context.Context, c AlbumChange) error
	// AckSyncCursor records that deviceID has applied c.FolderID's feed up
	// to seq (device_sync_cursors), after re-checking the caller.
	// ErrCursorInvalid when seq is beyond the last event.
	AckSyncCursor(ctx context.Context, c AlbumChange, deviceID string, seq int64) error
	// LookupReceipt returns the receipt of an upload request, or
	// ErrReceiptNotFound. It is a read; CommitUpload decides again.
	LookupReceipt(ctx context.Context, userID, folderID string, id Idempotency) (Receipt, error)
	// PruneUploadReceipts deletes receipts created before t: upload
	// receipts and folder creation receipts (CreateFolderOnce).
	PruneUploadReceipts(ctx context.Context, before time.Time) (int64, error)
	// CreateUploadSession starts an upload session, or returns the existing
	// one of the same (account, device, folder, key) with created false when
	// it has the same SHA-256 and size (a retried creation; a completed
	// session included). An expired session of the key is replaced; its ID
	// is returned in replaced so the caller can delete its file.
	// ErrIdempotencyMismatch (the key names other bytes, in a session or a
	// receipt), *UploadCommittedError (ErrUploadCommitted: the key's receipt
	// says these bytes were committed), ErrTooManyUploads, ErrFolderNotFound,
	// and the errors of Authorize and Reserve, wrapped.
	CreateUploadSession(ctx context.Context, req NewUploadSession) (us UploadSession, created bool, replaced string, err error)
	// GetUploadSession returns the session if it belongs to ref's account,
	// device and folder and has not expired, ErrUploadNotFound otherwise.
	GetUploadSession(ctx context.Context, ref UploadRef) (UploadSession, error)
	// AdvanceUploadSession records that the open session ref has received
	// bytes up to to, if it is at from now, and extends its expiry.
	// ErrUploadNotFound, ErrUploadConflict.
	AdvanceUploadSession(ctx context.Context, ref UploadRef, from, to int64) error
	// DeleteUploadSession removes the session ref (open or completed).
	// ErrUploadNotFound.
	DeleteUploadSession(ctx context.Context, ref UploadRef) error
	// ReservedUploadBytes is what the open, unexpired sessions other than
	// exceptID still expect to receive.
	ReservedUploadBytes(ctx context.Context, exceptID string) (int64, error)
	// ListUploadSessions returns every session row, expired ones included
	// (startup reconciliation of the .part files).
	ListUploadSessions(ctx context.Context) ([]UploadSession, error)
	// PruneUploadSessions deletes the sessions and the upload bundles
	// (with their component sessions) that expired before t, and returns
	// the IDs of the deleted sessions (the caller deletes their files
	// afterwards).
	PruneUploadSessions(ctx context.Context, t time.Time) ([]string, error)
	// CreateBundle starts an upload bundle with one upload session per
	// component, or returns the existing one of the same (account, device,
	// folder, key) with created false when it declares the same originals
	// (a retried creation; a completed bundle included). An expired bundle
	// of the key is replaced; the IDs of its sessions are returned in
	// replaced so the caller can delete their files. ErrIdempotencyMismatch
	// (the key names other originals, a single upload or a session),
	// *UploadCommittedError (the key's receipt says these originals were
	// committed), ErrTooManyUploads (counting every component),
	// ErrFolderNotFound, and the errors of Authorize and Reserve, wrapped.
	CreateBundle(ctx context.Context, req NewBundle) (b Bundle, created bool, replaced []string, err error)
	// GetBundle returns the bundle and its component sessions if it
	// belongs to ref's account, device and folder and has not expired,
	// ErrBundleNotFound otherwise.
	GetBundle(ctx context.Context, ref BundleRef) (Bundle, error)
	// DeleteBundle removes the bundle ref (open or completed) and its
	// component sessions, and returns their IDs. ErrBundleNotFound.
	DeleteBundle(ctx context.Context, ref BundleRef) ([]string, error)
	// CommitBundle commits an open bundle in one transaction: it re-checks
	// the caller, then, by the folder's assets that are not removed:
	//   - no asset has the still: a new asset (media kind live photo, the
	//     video as its paired_video component), EventAssetAdded,
	//     ResultCreated;
	//   - an asset has the still and no paired video, and no other folder
	//     shares it: the video is attached, its media kind becomes live
	//     photo, EventAssetUpdated and an audit row, ResultUpgraded;
	//   - an asset has the still and the same video: ResultAlreadyPresent;
	//   - otherwise ErrComponentConflict (or a new asset, see
	//     BundleCommit.AddOnConflict).
	// Every outcome records the receipt (with the paired video) and marks
	// the bundle and its sessions completed. A receipt of the bundle's key
	// with the same originals is replayed (Replayed set, nothing written
	// but the bundle's completion); with other originals, or one of a
	// single upload, ErrIdempotencyMismatch. ErrBundleNotFound when the
	// bundle is not open.
	CommitBundle(ctx context.Context, req BundleCommit) (CommitResult, error)
	// PendingPreviews returns up to limit originals with assets whose
	// preview is pending, oldest first.
	PendingPreviews(ctx context.Context, limit int) ([]PreviewJob, error)
	// ReadyPreviews returns every original, by SHA-256, with an asset whose
	// preview is ready, latest taken first: the previews to make again after
	// a restore (M133).
	ReadyPreviews(ctx context.Context) ([]string, error)
	// SetPreviewStatus sets the preview status of every asset of the
	// original sha whose preview is pending to status (PreviewStatusReady,
	// PreviewStatusFailed or PreviewStatusUnsupported) and appends one
	// EventAssetUpdated to each folder that holds one of them, in one
	// transaction. It returns the number of assets changed.
	SetPreviewStatus(ctx context.Context, sha, status string) (int, error)
	// UnknownOriginals returns every original, by SHA-256, stored with the
	// media type application/octet-stream and shown in some asset (M134).
	UnknownOriginals(ctx context.Context) ([]string, error)
	// SetPictureType gives an original of UnknownOriginals its media type
	// (image/...): its assets become pictures, with their preview pending,
	// and its camera and size are read again. Each folder hears about it
	// when the preview is settled (SetPreviewStatus). It returns the number
	// of assets changed: 0 when the type was known already.
	SetPictureType(ctx context.Context, sha, mime string) (int, error)
	// PendingVisualHashes returns up to limit originals, by SHA-256, whose
	// visual hash (M119) has not been made yet and whose preview is ready.
	PendingVisualHashes(ctx context.Context, limit int) ([]string, error)
	// SetVisualHashes records the visual hashes the worker made (Hash ""
	// when the preview could not be read: the original is settled with no
	// hash) for originals still pending, in one transaction, and appends
	// one EventAssetUpdated to every folder holding an asset of each
	// original that got a hash. It returns the number of events appended.
	SetVisualHashes(ctx context.Context, results []VisualHashResult) (int, error)
	// PendingThumbs returns up to limit originals, by SHA-256, whose grid
	// thumbnail (M123) has not been made yet and whose preview is ready.
	PendingThumbs(ctx context.Context, limit int) ([]string, error)
	// SetThumbsDone settles the originals the thumbnail worker handled
	// (made, or none to make) in one transaction. No event: the grid asks
	// for a thumbnail by the same preview URL.
	SetThumbsDone(ctx context.Context, shas []string) error
	// AlbumPhotos returns the photos of an album (no videos) that have a
	// visual hash, by asset ID, as far as view sees them, and how many are
	// still waiting for theirs (M138).
	AlbumPhotos(ctx context.Context, folderID string, view View) (photos []AlbumPhoto, waiting int, err error)
	// PhotoPairs returns what was measured, by this method, for pairs of
	// originals of which the first is in the album (M138).
	PhotoPairs(ctx context.Context, folderID string, method int) (map[PairKey]PairDiff, error)
	// SetPhotoPairs records measured pairs in one transaction, instead of
	// what was there. It is no change of an album: no event.
	SetPhotoPairs(ctx context.Context, method int, pairs map[PairKey]PairDiff) error
	// PrunePhotoPairs removes the pairs of originals no longer kept.
	PrunePhotoPairs(ctx context.Context) (int64, error)
	// FolderSeqs returns the last feed sequence of every album in use, to
	// see which ones changed.
	FolderSeqs(ctx context.Context) (map[string]int64, error)
	// PendingCaptures returns up to limit originals whose capture time,
	// duration or location has not been read yet, by SHA-256.
	PendingCaptures(ctx context.Context, limit int) ([]string, error)
	// SetCaptureTimes records what the capture-time worker read, in one
	// transaction: the capture time of the originals whose capture time is
	// still pending and the duration of those whose duration is still
	// pending, and the location of those whose location is still pending
	// (other values are left as they are). For each original whose
	// newly recorded capture time, duration or location is known it appends one
	// EventAssetUpdated to every folder holding an asset of it as its
	// original, and for a newly known duration or location also to every folder holding
	// an asset with it as a component (a Live Photo's paired video); an
	// original with nothing known changes nothing a client sees, so it gets
	// no event. It returns the number of events appended.
	SetCaptureTimes(ctx context.Context, results []CaptureResult) (int, error)
	// SetCaptureHints records, for the originals of assets linked to
	// folderID (not removed), the capture time an app's photo library knows
	// (2026-12-15). A hint is kept only for bytes that have none yet; it is
	// used only when the original has no capture time of its own. An
	// original already read without one is read again (its capture state
	// goes back to pending), so the capture-time worker records the hint
	// and tells the folders (EventAssetUpdated). Hashes of other bytes are
	// ignored. It returns how many originals took a hint.
	SetCaptureHints(ctx context.Context, folderID string, hints []CaptureHint) (int, error)
	// GetFolderAsset returns the asset with this ID if it is currently linked
	// to the folder and visible with view, and ErrAssetNotFound otherwise
	// (unknown ID, removed, hidden from view, or an asset of another folder).
	GetFolderAsset(ctx context.Context, folderID, assetID string, view View) (Asset, error)
	// GetAssetBySHA returns the oldest asset whose original has this hash,
	// in any folder, or ErrAssetNotFound. It serves deduplication inside the
	// server; its result must never be shown to a user.
	GetAssetBySHA(ctx context.Context, sha string) (Asset, error)
	// Close releases resources. The store must not be used afterwards.
	Close() error
}

// AlbumPhoto is a photo of an album with what tells copies and shots of
// one moment apart (M138).
type AlbumPhoto struct {
	AssetID, SHA256 string
	VisualHash      uint64
	CapturedAt      string // as in Asset, "" when unknown
	Camera          string // make and model, "" when the file names none
	Width, Height   int    // 0 when unknown
	Bytes           int64
	MimeType        string
	SubfolderID     string // "" = the album's top
}

// PairKey names two originals by SHA-256, A < B.
type PairKey struct{ A, B string }

// PairDiff is what internal/lookalike measured for two originals. Copy is
// negative when they were compared only as shots of one moment.
type PairDiff struct{ Copy, Layout, Detail, Colour float64 }

// VisualHashResult is the visual hash the worker made for one original
// (M119): Hash is 16 hex digits, or "" when the preview could not be read.
type VisualHashResult struct {
	SHA256 string
	Hash   string
}

// AITags (M120) serves automatic classification: each account's setting,
// the owner's album setting, the tags an account may see and its own
// corrections.
type AITags interface {
	// AIClassify reports whether the account uses automatic classification.
	AIClassify(ctx context.Context, userID string) (bool, error)
	// SetAIClassify turns it on or off for the account.
	SetAIClassify(ctx context.Context, userID string, on bool) error
	// SetAnalyzeOthers sets the folder's AnalyzeOthers (the owner's album
	// setting) and returns the folder as the actor sees it.
	SetAnalyzeOthers(ctx context.Context, c AlbumChange, on bool) (FolderAccess, error)
	// VisibleTags returns, for an account with AIClassify on, the tags of
	// every asset it can read now (not removed; hidden ones only where it
	// may see them) that it uploaded itself or that sits in a folder with
	// AnalyzeOthers: the analyzer's tags without the ones it removed, and
	// the ones it added. Assets with no tag are left out.
	VisibleTags(ctx context.Context, userID string) ([]AssetTags, error)
	// EditTags records the actor's corrections for the bytes of the asset
	// c.TargetID of c.FolderID (readable by it): tags to add and tags to
	// remove. Adding a removed tag or removing an added one replaces the
	// earlier correction.
	EditTags(ctx context.Context, c AlbumChange, add, remove []string) error
	// DeleteAIData deletes the account's corrections and, when no active
	// account uses automatic classification any more, every analyzer tag.
	// It returns how many corrections and tags were deleted.
	DeleteAIData(ctx context.Context, userID string) (edits, tags int, err error)
	// SetAITags replaces the analyzer tags of the original sha (the analyzer
	// worker, M122; tests).
	SetAITags(ctx context.Context, sha, model string, tags []AITag) error
	// PendingAnalysis returns up to limit originals (M122) the classifier
	// has not looked at yet, whose preview is ready, that are not waiting
	// for a retry, and whose tags some account may be shown: an asset of
	// them (not removed) was uploaded by an account with AIClassify, or sits
	// in a folder with AnalyzeOthers that an account with AIClassify can
	// read.
	PendingAnalysis(ctx context.Context, limit int) ([]string, error)
	// SetAnalysis records the classifier's result for sha: its tags
	// (replacing earlier ones) and ai_state done, or failed (an image it
	// could not read).
	SetAnalysis(ctx context.Context, sha, model string, tags []AITag, failed bool) error
	// UseModel makes every original another model analyzed (or none that is
	// known) pending again and removes the tags of other models (M139). It
	// returns how many are to be analyzed again.
	UseModel(ctx context.Context, model string) (int, error)
	// DelayAnalysis leaves sha pending but not offered again before until.
	DelayAnalysis(ctx context.Context, sha string, until time.Time) error
	// AnalysisPending counts the assets VisibleTags would consider for the
	// account whose preview is ready and whose bytes the classifier has not
	// looked at yet (photos without a preview are never sent).
	AnalysisPending(ctx context.Context, userID string) (int, error)
}

// AssetTags is the tags of one asset an account may see.
type AssetTags struct {
	FolderID, AssetID string
	Tags              []string
}

// AITag is one analyzer tag with its confidence (0..1).
type AITag struct {
	Tag        string
	Confidence float64
}
