package meta

import (
	"context"
	"errors"
	"time"

	"github.com/aaaicu/withalbum/internal/authz"
)

// Album management (migration 0017): deleted albums, the album trash and
// hidden assets.
//
// A deleted album is hidden from everyone (every route answers it like an
// unknown folder) and can be restored by its owner for TrashRetention;
// then PurgeDeletedFolder removes its rows and the originals no other
// asset holds. An asset removed from an album goes to the album's trash:
// it leaves the album for everyone (asset_removed) but keeps its likes
// and comments and can be restored by the album's OWNER or a CONTRIBUTOR
// for TrashRetention; then PurgeTrash deletes its likes and comments and
// the removal is final (the original stays on disk, as before).
//
// A hidden asset is seen only by those who may see hidden assets
// (authz.SeeHiddenAssets: OWNER, CONTRIBUTOR). Everyone else who reads the
// album (VIEWER) gets every read as if it were not in the album: snapshot,
// feed, downloads, likes, comments and activity.

// TrashRetention is how long a deleted album or a removed asset can be
// restored before it is purged.
const TrashRetention = 30 * 24 * time.Hour

// View is what one reader of a folder may see of its assets. The zero
// value is the narrower one.
type View uint8

const (
	// ViewVisible: hidden assets are left out (VIEWER).
	ViewVisible View = iota
	// ViewAll: hidden assets are included, marked Asset.Hidden (OWNER,
	// CONTRIBUTOR).
	ViewAll
)

// ViewOf is the view of principal p of a folder with access, decided with
// authz.Allowed (SeeHiddenAssets).
func ViewOf(p authz.Principal, access authz.AlbumAccess) View {
	if authz.Allowed(p, authz.SeeHiddenAssets, &access) {
		return ViewAll
	}
	return ViewVisible
}

// AssetQuery selects the assets of a snapshot page (ListFolderAssets).
type AssetQuery struct {
	View View
	// LikedBy, if set, keeps only the assets this account likes in the
	// folder.
	LikedBy string
}

// Album management errors.
var (
	// ErrAssetConflict: the folder holds the same original again (another
	// asset added since the removal), so the removed one is not restored.
	ErrAssetConflict = errors.New("the folder holds this original again")
	// ErrFolderNotDeleted: RestoreFolder on a folder that is not deleted.
	ErrFolderNotDeleted = errors.New("folder is not deleted")
)

// TrashedAsset is an asset in a folder's trash.
type TrashedAsset struct {
	Asset
	RemovedAt string
	// RemovedByName is the display name of who removed it while that
	// account can log in, "" otherwise.
	RemovedByName string
	// PurgeAfter is when it is purged (RemovedAt + TrashRetention).
	PurgeAfter string
}

// TrashPage is one page of a folder's trash, most recently removed first.
type TrashPage struct {
	Assets  []TrashedAsset // never nil
	HasMore bool
	Next    SocialCursor // position of the last asset (At: RemovedAt, ID: asset ID)
}

// DeletedFolder is a deleted folder as its owner sees it.
type DeletedFolder struct {
	ID         string
	Name       string
	CreatedAt  string
	DeletedAt  string
	PurgeAfter string // DeletedAt + TrashRetention
}

// PurgedFolder is what PurgeDeletedFolder removed. Blobs are the originals
// whose rows it deleted: their pool files were handed to Detach before the
// commit; the caller deletes them afterwards with their derived files.
// Uploads are the upload sessions of the folder, whose partial files the
// caller deletes.
type PurgedFolder struct {
	FolderID string
	Assets   int
	Blobs    []string
	Uploads  []string
}

// DetachFunc moves the pool files of originals whose rows a purge is about
// to delete out of the pool, inside the purge's transaction, right before
// COMMIT. If it fails nothing is committed. If the commit then fails, the
// purge calls undo, which must put them back.
type DetachFunc func(shas []string) (undo func(), err error)

// Reclaimed is what one ReclaimOriginals call did (M99): the originals
// whose files were detached (the caller deletes them, RemoveDetached) and
// their size.
type Reclaimed struct {
	Blobs []string
	Bytes int64
}

// OriginalReclaimer reclaims the files of originals no album can reach
// any more (M99): every asset holding one (original, preview, paired
// video) has only final removals (purged_at) or no album link at all.
// The rows stay (events refer to them), marked reclaimed_at; the same
// bytes uploaded again clear the mark. detach runs like for
// PurgeDeletedFolder, under the write lock before COMMIT, so an upload of
// the same bytes either committed before (and holds the original) or
// finds no pool file before its commit and fails.
// AlbumCovers sets and reads album covers (M102). Every change is
// authorized again in its transaction (c.Authorize) and audited.
type AlbumCovers interface {
	// SetCoverAsset makes a photo of the album its cover; it must be in
	// the album (not in the trash): else ErrAssetNotFound.
	SetCoverAsset(ctx context.Context, c AlbumChange, assetID string) (FolderAccess, error)
	// SetCoverImage makes an image of its own the cover (the caller checked
	// its type and size; sha is its SHA-256 hex).
	SetCoverImage(ctx context.Context, c AlbumChange, image []byte, mimeType, sha string) (FolderAccess, error)
	// ClearCover goes back to the default cover.
	ClearCover(ctx context.Context, c AlbumChange) (FolderAccess, error)
	// CoverImage returns the album's own cover image (ErrCoverNotFound
	// when it has none).
	CoverImage(ctx context.Context, folderID string) (image []byte, mimeType, sha string, err error)
}

// InviteeFinder finds the account an invitation by e-mail is for
// (2026-12-07): an active account whose login name, or whose linked Google
// or Apple sign-in e-mail, is the address (case-insensitive, exact).
// ErrInviteeNotFound when none, ErrInviteeAmbiguous when two accounts match.
type InviteeFinder interface {
	InviteeByEmail(ctx context.Context, email string) (userID string, err error)
}

// ErrInviteeAmbiguous: two accounts answer to the e-mail address.
var ErrInviteeAmbiguous = errors.New("meta: more than one account has this e-mail address")

// ErrCoverNotFound: the album has no cover image of its own.
var ErrCoverNotFound = errors.New("meta: no cover image")

type OriginalReclaimer interface {
	ReclaimOriginals(ctx context.Context, detach DetachFunc) (Reclaimed, error)
}

// AlbumManagement is a MetadataStore that keeps deleted albums, the album
// trash and hidden assets. Every write is one transaction that re-checks
// the caller (AlbumChange.Authorize) and writes an audit row, like
// Memberships.
type AlbumManagement interface {
	// DeleteFolder marks the folder deleted (hidden from everyone,
	// restorable by its owner) and revokes its pending invitations.
	DeleteFolder(ctx context.Context, c AlbumChange) error
	// RestoreFolder brings back c.FolderID if it is deleted, was deleted
	// less than TrashRetention ago and c.ActorID owns it; Authorize gets
	// the folder's access as if it were not deleted. It returns the folder
	// with the caller's relation. ErrFolderNotFound (unknown, not the
	// caller's, purged or too old), ErrFolderNotDeleted.
	RestoreFolder(ctx context.Context, c AlbumChange) (FolderAccess, error)
	// GetDeletedFolderAccess is GetFolderAccess for a folder that is
	// deleted and still restorable at now (deleted after now -
	// TrashRetention, not archived); any other folder is ErrFolderNotFound.
	GetDeletedFolderAccess(ctx context.Context, folderID, userID string, now time.Time) (FolderAccess, error)
	// ListDeletedFolders returns the folders ownerID owns that are deleted
	// and not yet due for purging, most recently deleted first.
	ListDeletedFolders(ctx context.Context, ownerID string, now time.Time) ([]DeletedFolder, error)
	// DeletedFoldersDue returns up to limit folders deleted before t.
	DeletedFoldersDue(ctx context.Context, before time.Time, limit int) ([]string, error)
	// PurgeDeletedFolder deletes folderID if it was deleted before t: its
	// rows (members, invitations, feed, links, likes, comments, receipts,
	// upload sessions), the assets no other folder links or references,
	// and the rows of the originals no remaining asset holds, whose pool
	// files detach moves away before COMMIT. Not deleted, or deleted
	// later: ErrFolderNotFound, nothing written.
	PurgeDeletedFolder(ctx context.Context, folderID string, before time.Time, detach DetachFunc) (PurgedFolder, error)
	// DeletedFolderCount is how many folders are deleted and not purged
	// (for administrators: a number only).
	DeletedFolderCount(ctx context.Context) (int, error)

	// SetAssetHidden hides or shows asset c.TargetID of c.FolderID and
	// returns it (ViewAll). When the state changes it appends the feed
	// event in the same transaction; the same state changes nothing.
	// ErrAssetNotFound.
	SetAssetHidden(ctx context.Context, c AlbumChange, hidden bool) (a Asset, changed bool, err error)
	// SetAssetBlurred marks or unmarks a photo of the album blurred (M112):
	// an EventAssetUpdated and an audit row when it changes.
	SetAssetBlurred(ctx context.Context, c AlbumChange, blurred bool) (a Asset, changed bool, err error)
	// ListTrash returns up to limit assets of the folder's trash (removed,
	// not purged, removed after now - TrashRetention) before the cursor,
	// most recently removed first, hidden ones included.
	ListTrash(ctx context.Context, folderID string, now time.Time, before SocialCursor, limit int) (TrashPage, error)
	// GetTrashedAsset returns an asset of the folder's trash, or
	// ErrAssetNotFound.
	GetTrashedAsset(ctx context.Context, folderID, assetID string, now time.Time) (TrashedAsset, error)
	// RestoreAsset brings asset c.TargetID back from c.FolderID's trash
	// (with its likes, comments and hidden state) and appends
	// EventAssetAdded. ErrAssetNotFound (not in the trash), ErrAssetConflict.
	RestoreAsset(ctx context.Context, c AlbumChange) (Asset, error)
	// RemoveAssets is MetadataStore.RemoveAsset for many assets of
	// c.FolderID in one transaction (M138). Assets not there (any more)
	// are skipped; it returns how many it moved to the trash.
	RemoveAssets(ctx context.Context, c AlbumChange, assetIDs []string) (int, error)
	// RestoreAssets is RestoreAsset for many assets in one transaction
	// (M138). Assets not in the trash, and those whose original the album
	// holds again, are skipped; it returns how many it restored.
	RestoreAssets(ctx context.Context, c AlbumChange, assetIDs []string) (int, error)
	// PurgeTrash makes the removals made before t final: it deletes the
	// likes and comments of those assets in their folders and marks them
	// purged, in batches. It returns how many it purged.
	PurgeTrash(ctx context.Context, before time.Time) (int, error)
	// EmptyTrash makes every removal in c.FolderID's trash final now
	// (2026-12-07): like PurgeTrash for one album, with the actor in the
	// audit log. It returns how many photos it removed for good.
	EmptyTrash(ctx context.Context, c AlbumChange) (int, error)
}

// Subfolder is a folder inside an album (M95). ParentID "" is the top.
type Subfolder struct {
	ID        string
	ParentID  string
	Name      string
	CreatedAt string
}

// Subfolder limits.
const (
	MaxSubfolders     = 1000 // live subfolders per album
	MaxSubfolderDepth = 8    // levels below the top
	MaxMoveItems      = 500  // assets plus subfolders in one move (and assets in one removal or restore)
)

// Subfolder errors.
var (
	ErrSubfolderNotFound = errors.New("subfolder not found")
	ErrSubfolderExists   = errors.New("a sibling subfolder has this name")
	// ErrSubfolderCycle: a subfolder cannot go into itself or below.
	ErrSubfolderCycle    = errors.New("subfolder would go inside itself")
	ErrTooDeep           = errors.New("subfolders nested too deep")
	ErrTooManySubfolders = errors.New("too many subfolders")
)

// Subfolders organizes an album's photos into a tree of subfolders. Every
// write is one transaction that re-checks the caller, bumps the folder's
// SubfoldersRev when the tree changes and writes an audit row.
type Subfolders interface {
	// ListSubfolders returns the album's live subfolders (parents before
	// children is not promised) and its SubfoldersRev.
	ListSubfolders(ctx context.Context, folderID string) ([]Subfolder, int64, error)
	// CreateSubfolder makes name (validated) under parentID ("" = top).
	// ErrSubfolderNotFound (parent), ErrSubfolderExists, ErrTooDeep,
	// ErrTooManySubfolders.
	CreateSubfolder(ctx context.Context, c AlbumChange, parentID, name string) (Subfolder, error)
	// UpdateSubfolder renames (name != nil) and/or moves (parentID != nil,
	// "" = top) subfolder c.TargetID. ErrSubfolderNotFound,
	// ErrSubfolderExists, ErrSubfolderCycle, ErrTooDeep.
	UpdateSubfolder(ctx context.Context, c AlbumChange, name, parentID *string) (Subfolder, error)
	// RemoveSubfolder removes subfolder c.TargetID and everything below it:
	// their photos go to the album's trash (asset_removed each, as
	// RemoveAsset; hidden ones too when the caller sees them). It returns
	// how many photos went to the trash. ErrSubfolderNotFound.
	RemoveSubfolder(ctx context.Context, c AlbumChange) (int, error)
	// MoveItems moves assets and subfolders of the album into subfolder to
	// ("" = top): one asset_updated per asset that moved. Unknown or
	// removed assets and subfolders: ErrAssetNotFound,
	// ErrSubfolderNotFound; a subfolder into itself or below:
	// ErrSubfolderCycle; a name taken in to: ErrSubfolderExists.
	MoveItems(ctx context.Context, c AlbumChange, assetIDs, subfolderIDs []string, to string) (assetsMoved int, err error)
}

// Transfer copies or moves photos and folders of one album into another
// (M96), or copies them into another folder of the same album (M144; the
// caller organizes it). Source decides the caller on the source album (ListAlbumAssets to
// copy, OrganizeAlbum to move); TargetAuthorize decides on the target
// (UploadAsset, and never an UPLOADER for a move); TargetOrganize tells
// whether the caller may recreate folders and place photos in a target
// folder there (else the photos go to the target's top, flattened).
type Transfer struct {
	Source          AlbumChange
	TargetFolderID  string
	TargetSubfolder string // "" = the top
	TargetAuthorize Authorizer
	TargetOrganize  func(p authz.Principal, access authz.AlbumAccess) bool
	AssetIDs        []string
	SubfolderIDs    []string
	Move            bool
}

// TransferResult counts what a Transfer did in the target.
type TransferResult struct {
	AssetsCopied     int // new photos in the target
	AssetsPresent    int // the target (within one album: that folder) already had the same original
	SubfoldersCopied int // folders made in the target
	AssetsMoved      int // photos sent to the source's trash (Move)
	// TargetUploadOnly: the caller is an UPLOADER of the target, who must
	// not learn what it holds (the reply then gives no counts).
	TargetUploadOnly bool
}

// MaxTransferAssets bounds the photos one Transfer copies (folders
// included).
const MaxTransferAssets = 5000

// Transfer errors.
var (
	// ErrTargetNotFound: the target album is unknown or the caller is not
	// in it; ErrTargetDenied: the caller may not put photos there.
	ErrTargetNotFound = errors.New("target album not found")
	ErrTargetDenied   = errors.New("target album does not take this")
	// ErrSameAlbum: a move within one album (MoveItems does that).
	ErrSameAlbum    = errors.New("source and target are the same album")
	ErrTooManyItems = errors.New("too many photos in one transfer")
)

// Transfers copies and moves between albums.
type Transfers interface {
	// TransferItems copies (and with Move, then sends to the source's
	// trash) the listed photos and folders into the target album, in one
	// transaction. Each copy is a new asset of the target with the same
	// originals (nothing is stored twice), uploaded by the caller, with
	// asset_added there; the target's existing same original is kept and
	// counted present. Folders are recreated (an existing folder of the
	// same name in the same place is reused) when TargetOrganize allows.
	// Within one album a copy keeps who added the photo and when, and stays
	// hidden or blurred; a folder into itself or below: ErrSubfolderCycle.
	TransferItems(ctx context.Context, t Transfer) (TransferResult, error)
}
