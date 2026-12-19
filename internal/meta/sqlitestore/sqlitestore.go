// Package sqlitestore is the meta.MetadataStore backed by the SQLite database
// .system/withalbum.db (schema: internal/db/migrations).
//
// Writes are serialized by SQLite itself: every write method runs in one
// BEGIN IMMEDIATE transaction (internal/db opens all transactions that way),
// so there is no process-wide mutex. Reads never open a transaction, because
// a BEGIN IMMEDIATE would take the write lock; they run as plain queries,
// concurrently with writers under WAL.
//
// meta.Asset.ID and meta.Event.AssetID are the random assets.asset_id; the
// SHA-256 of the original (meta.Asset.SHA256) never leaves the server.
//
// Open makes sure a bootstrap administrator exists: folders imported from
// the PoC (and created by earlier versions) are owned by it. It is created
// locked (its password_hash is not a valid password hash, so it cannot log
// in) and is identified by account_bootstrap.user_id, not by its login name:
// `withalbum-server admin init` (internal/users) takes it over, may rename
// it, and keeps the user_id, so those folders keep their owner.
package sqlitestore

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aaaicu/withalbum/internal/auth/password"
	"github.com/aaaicu/withalbum/internal/authz"
	"github.com/aaaicu/withalbum/internal/blobstore"
	"github.com/aaaicu/withalbum/internal/db"
	"github.com/aaaicu/withalbum/internal/meta"
	"github.com/aaaicu/withalbum/internal/storage"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// DBPath returns the database location inside a storage root.
func DBPath(root string) string { return filepath.Join(root, ".system", "withalbum.db") }

const (
	// BootstrapLoginName is the login name the locked bootstrap administrator
	// is created with. After `admin init` the account may have another name;
	// find it through account_bootstrap.user_id.
	BootstrapLoginName = "admin"
	// lockedPasswordHash is deliberately not a PHC string, so no password
	// verifier can ever accept it.
	lockedPasswordHash = "!locked"
)

// Store implements meta.MetadataStore.
type Store struct {
	db      *sql.DB
	ownerID string // users.user_id of the bootstrap administrator
	epoch   string // sync_state.epoch, read at Open (a restore happens offline)
}

// DB returns the underlying database so that other stores of the same
// database (accounts, internal/users) share its connection pool.
func (s *Store) DB() *sql.DB { return s.db }

var (
	_ meta.MetadataStore  = (*Store)(nil)
	_ blobstore.BlobIndex = (*Store)(nil)
)

// Open opens (creating if missing) the database of a verified volume,
// migrates it to the latest schema and ensures the bootstrap administrator.
// It creates only .system inside the volume root.
func Open(ctx context.Context, vol *storage.Volume) (*Store, error) {
	if err := vol.Check(); err != nil {
		return nil, err
	}
	if err := storage.MkdirIn(filepath.Join(vol.Root(), ".system")); err != nil {
		return nil, err
	}
	path := DBPath(vol.Root())
	// SQLite would create the file with the default 0644 mode; metadata
	// (folder and file names) must not be world-readable. An empty file is a
	// valid empty database, and SQLite gives its -wal/-shm files the same mode.
	if f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600); err == nil {
		f.Close()
	} else if !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	sqlDB, err := db.Open(path)
	if err != nil {
		return nil, err
	}
	if err := db.Migrate(ctx, sqlDB); err != nil {
		sqlDB.Close()
		return nil, err
	}
	s := &Store{db: sqlDB}
	if s.ownerID, err = ensureBootstrapOwner(ctx, sqlDB); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("bootstrap owner: %w", err)
	}
	if err := sqlDB.QueryRowContext(ctx, "SELECT epoch FROM sync_state WHERE singleton = 1").Scan(&s.epoch); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("sync epoch: %w", err)
	}
	return s, nil
}

// Close implements meta.MetadataStore.
func (s *Store) Close() error { return s.db.Close() }

func newID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("%w: %w", meta.ErrIDGeneration, err)
	}
	return hex.EncodeToString(b), nil
}

// now is fixed width (RFC 3339 with nanoseconds), so that text order is time
// order. Rows imported from the PoC keep their variable-width RFC3339Nano.
func now() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000000000Z") }

// ensureBootstrapOwner returns the bootstrap administrator's user_id,
// inserting the account on first use.
func ensureBootstrapOwner(ctx context.Context, sqlDB *sql.DB) (string, error) {
	var id string
	err := sqlDB.QueryRowContext(ctx, bootstrapQuery).Scan(&id)
	if err == nil || !errors.Is(err, sql.ErrNoRows) {
		return id, err
	}
	tx, err := sqlDB.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	// Re-check under the write lock: another process may have inserted it.
	if id, err = EnsureBootstrapOwnerTx(ctx, tx); err != nil {
		return "", err
	}
	return id, tx.Commit()
}

const bootstrapQuery = "SELECT user_id FROM account_bootstrap WHERE singleton = 1"

// EnsureBootstrapOwnerTx returns the bootstrap administrator's user_id inside
// tx, inserting the locked account (login BootstrapLoginName) and its
// account_bootstrap row if they do not exist yet. The caller commits. The
// legacy import uses it so that imported folders get the same owner the
// server would create. If the login name is already used by another account
// the insert fails (UNIQUE) and nothing is created.
func EnsureBootstrapOwnerTx(ctx context.Context, tx *sql.Tx) (string, error) {
	var id string
	err := tx.QueryRowContext(ctx, bootstrapQuery).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if id, err = newID(); err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO users
		(user_id, login_name, display_name, password_hash, server_role, can_create_albums, status, created_at)
		VALUES (?, ?, 'Administrator', ?, 'SERVER_ADMIN', 1, 'active', ?)`,
		id, BootstrapLoginName, lockedPasswordHash, now()); err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO account_bootstrap (singleton, user_id) VALUES (1, ?)", id); err != nil {
		return "", err
	}
	return id, nil
}

// classify wraps SQLite errors that callers must tell apart: lock
// contention beyond busy_timeout (meta.ErrBusy), a full disk
// (storage.ErrNoSpace) and I/O errors (storage.ErrIO). Other errors are
// returned unchanged.
func classify(err error) error {
	var se *sqlite.Error
	if err == nil || !errors.As(err, &se) {
		return err
	}
	switch se.Code() & 0xff { // primary result code
	case sqlite3.SQLITE_BUSY, sqlite3.SQLITE_LOCKED:
		return fmt.Errorf("%w: %w", meta.ErrBusy, err)
	case sqlite3.SQLITE_FULL:
		return fmt.Errorf("%w: %w", storage.ErrNoSpace, err)
	case sqlite3.SQLITE_IOERR:
		return fmt.Errorf("%w: %w", storage.ErrIO, err)
	}
	return err
}

// CreateFolder implements meta.MetadataStore.
func (s *Store) CreateFolder(ctx context.Context, req meta.NewFolder) (meta.Folder, error) {
	f, _, err := s.createFolder(ctx, req, nil)
	return f, classify(err)
}

// CreateFolderOnce implements meta.MetadataStore. Transactions start with
// BEGIN IMMEDIATE, so a concurrent request with the same key waits for
// this one and then finds its receipt.
func (s *Store) CreateFolderOnce(ctx context.Context, req meta.NewFolder, id meta.Idempotency) (meta.Folder, bool, error) {
	if id.DeviceID == "" || id.Key == "" {
		return meta.Folder{}, false, errors.New("sqlitestore: an idempotency key needs a device and a key")
	}
	f, replayed, err := s.createFolder(ctx, req, &id)
	return f, replayed, classify(err)
}

func (s *Store) createFolder(ctx context.Context, req meta.NewFolder, idem *meta.Idempotency) (meta.Folder, bool, error) {
	id, err := newID()
	if err != nil {
		return meta.Folder{}, false, err
	}
	folder := meta.Folder{ID: id, Name: req.Name, CreatedAt: now()}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return meta.Folder{}, false, err
	}
	defer tx.Rollback()
	if req.Authorize != nil {
		p, err := principalTx(ctx, tx, req.OwnerID, req.SessionID)
		if err != nil {
			return meta.Folder{}, false, err
		}
		if err := req.Authorize(p, authz.AlbumAccess{}); err != nil {
			return meta.Folder{}, false, fmt.Errorf("authorize: %w", err)
		}
	}
	if idem != nil {
		var name string
		var f meta.Folder
		err := tx.QueryRowContext(ctx, `SELECT r.folder_name, f.folder_id, f.folder_name, f.created_at FROM folder_create_receipts r
			JOIN folders f ON f.folder_id = r.folder_id WHERE r.user_id = ? AND r.device_id = ? AND r.idempotency_key = ?`,
			req.OwnerID, idem.DeviceID, idem.Key).Scan(&name, &f.ID, &f.Name, &f.CreatedAt)
		switch {
		case err == nil && name != req.Name:
			return meta.Folder{}, false, meta.ErrIdempotencyMismatch
		case err == nil:
			return f, true, nil // nothing written; the rollback ends the transaction
		case !errors.Is(err, sql.ErrNoRows):
			return meta.Folder{}, false, err
		}
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO folders (folder_id, folder_name, owner_user_id, created_at) VALUES (?, ?, ?, ?)",
		folder.ID, folder.Name, req.OwnerID, folder.CreatedAt); err != nil {
		return meta.Folder{}, false, err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO folder_sequences (folder_id, last_seq) VALUES (?, 0)", folder.ID); err != nil {
		return meta.Folder{}, false, err
	}
	if idem != nil {
		if _, err := tx.ExecContext(ctx, `INSERT INTO folder_create_receipts (user_id, device_id, idempotency_key, folder_name, folder_id, created_at)
			VALUES (?, ?, ?, ?, ?, ?)`, req.OwnerID, idem.DeviceID, idem.Key, req.Name, folder.ID, folder.CreatedAt); err != nil {
			return meta.Folder{}, false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return meta.Folder{}, false, err
	}
	return folder, false, nil
}

// BootstrapOwnerID returns the user_id of the bootstrap administrator, the
// owner of every folder created before accounts existed.
func (s *Store) BootstrapOwnerID() string { return s.ownerID }

// queryer is satisfied by *sql.DB and *sql.Tx.
type queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// principalTx reads the account (and, if sessionID is set, whether that
// session and its device are still live) as stored now. An unknown account
// gives the zero Principal.
func principalTx(ctx context.Context, q queryer, userID, sessionID string) (authz.Principal, error) {
	var p authz.Principal
	var role, status, hashPrefix string
	err := q.QueryRowContext(ctx, "SELECT user_id, server_role, can_create_albums, status, substr(password_hash, 1, 1) FROM users WHERE user_id = ?", userID).
		Scan(&p.UserID, &role, &p.CanCreateAlbums, &status, &hashPrefix)
	if errors.Is(err, sql.ErrNoRows) {
		return authz.Principal{}, nil
	}
	if err != nil {
		return authz.Principal{}, err
	}
	p.ServerRole = authz.ServerRole(role)
	p.Active = status == "active" && hashPrefix != password.LockedPrefix
	if p.Active && sessionID != "" {
		if err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM auth_sessions s JOIN devices d ON d.device_id = s.device_id
			WHERE s.session_id = ? AND d.user_id = ? AND s.revoked_at IS NULL AND d.revoked_at IS NULL)`, sessionID, userID).Scan(&p.Active); err != nil {
			return authz.Principal{}, err
		}
	}
	return p, nil
}

// folderAccessQuery selects one folder in use (not archived or deleted) and
// the relation of the user given as the first argument. It is completed by
// a WHERE clause.
var folderAccessQuery = `SELECT f.folder_id, f.folder_name, f.created_at, f.hide_location, f.analyze_others, f.subfolders_rev, f.owner_user_id, CASE WHEN m.manager = 1 THEN 'MANAGER' ELSE m.role END,
		(SELECT count(*) FROM users u WHERE u.user_id = f.owner_user_id AND ` + activeUser + `) +
		(SELECT count(*) FROM folder_members mm JOIN users u ON u.user_id = mm.user_id WHERE mm.folder_id = f.folder_id AND ` + activeUser + `),
		COALESCE((SELECT fc.asset_id FROM folder_covers fc JOIN folder_assets ca ON ca.folder_id = fc.folder_id AND ca.asset_id = fc.asset_id
			AND ca.removed_at IS NULL WHERE fc.folder_id = f.folder_id), ''),
		COALESCE((SELECT ca.hidden_at IS NOT NULL FROM folder_covers fc JOIN folder_assets ca ON ca.folder_id = fc.folder_id AND ca.asset_id = fc.asset_id
			WHERE fc.folder_id = f.folder_id), 0),
		COALESCE((SELECT fc.image_sha256 FROM folder_covers fc WHERE fc.folder_id = f.folder_id), ''),
		COALESCE(` + nicknameOf("f.folder_id", "COALESCE(m.user_id, f.owner_user_id)") + `, '')
	FROM folders f LEFT JOIN folder_members m ON m.folder_id = f.folder_id AND m.user_id = ?
	WHERE f.archived_at IS NULL AND f.deleted_at IS NULL AND `

// activeUser is the condition on users u for an account that is active and
// can log in (the password is not a locked marker).
const activeUser = "u.status = 'active' AND substr(u.password_hash, 1, 1) <> '" + password.LockedPrefix + "'"

type scanner interface{ Scan(dest ...any) error }

func scanFolderAccess(row scanner) (meta.FolderAccess, error) {
	var fa meta.FolderAccess
	var role sql.NullString
	if err := row.Scan(&fa.Folder.ID, &fa.Folder.Name, &fa.Folder.CreatedAt, &fa.Folder.HideLocation, &fa.Folder.AnalyzeOthers, &fa.Folder.SubfoldersRev, &fa.Access.OwnerID, &role, &fa.MemberCount,
		&fa.Folder.CoverAssetID, &fa.Folder.CoverHidden, &fa.Folder.CoverImageSHA, &fa.Folder.MyNickname); err != nil {
		return meta.FolderAccess{}, err
	}
	fa.Access.HasMembership = role.Valid
	fa.Access.MemberRole = authz.AlbumRole(role.String)
	return fa, nil
}

// GetFolderAccess implements meta.MetadataStore.
func (s *Store) GetFolderAccess(ctx context.Context, folderID, userID string) (meta.FolderAccess, error) {
	return getFolderAccess(ctx, s.db, folderID, userID)
}

func getFolderAccess(ctx context.Context, q queryer, folderID, userID string) (meta.FolderAccess, error) {
	fa, err := scanFolderAccess(q.QueryRowContext(ctx, folderAccessQuery+"f.folder_id = ?", userID, folderID))
	if errors.Is(err, sql.ErrNoRows) {
		return meta.FolderAccess{}, meta.ErrFolderNotFound
	}
	return fa, err
}

// deletedFolderAccessQuery is folderAccessQuery for a deleted folder that
// can still be restored: its arguments are the user, the folder and
// cutoff(now).
var deletedFolderAccessQuery = strings.Replace(folderAccessQuery, "f.deleted_at IS NULL AND ", "", 1) +
	"f.folder_id = ? AND f.deleted_at IS NOT NULL AND f.deleted_at > ?"

func getDeletedFolderAccess(ctx context.Context, q queryer, folderID, userID string, t time.Time) (meta.FolderAccess, error) {
	fa, err := scanFolderAccess(q.QueryRowContext(ctx, deletedFolderAccessQuery, userID, folderID, cutoff(t)))
	if errors.Is(err, sql.ErrNoRows) {
		return meta.FolderAccess{}, meta.ErrFolderNotFound
	}
	return fa, err
}

// GetDeletedFolderAccess implements meta.AlbumManagement.
func (s *Store) GetDeletedFolderAccess(ctx context.Context, folderID, userID string, t time.Time) (meta.FolderAccess, error) {
	return getDeletedFolderAccess(ctx, s.db, folderID, userID, t)
}

// ListFoldersFor implements meta.MetadataStore.
func (s *Store) ListFoldersFor(ctx context.Context, userID string) ([]meta.FolderAccess, error) {
	rows, err := s.db.QueryContext(ctx, folderAccessQuery+"(f.owner_user_id = ? OR m.user_id IS NOT NULL) ORDER BY f.created_at, f.folder_id", userID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []meta.FolderAccess{}
	for rows.Next() {
		fa, err := scanFolderAccess(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, fa)
	}
	return out, rows.Err()
}

// ListFolders implements meta.MetadataStore.
func (s *Store) ListFolders(ctx context.Context) ([]meta.Folder, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT folder_id, folder_name, created_at, hide_location FROM folders ORDER BY created_at, folder_id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	folders := []meta.Folder{}
	for rows.Next() {
		var f meta.Folder
		if err := rows.Scan(&f.ID, &f.Name, &f.CreatedAt, &f.HideLocation); err != nil {
			return nil, err
		}
		folders = append(folders, f)
	}
	return folders, rows.Err()
}

// GetFolder implements meta.MetadataStore.
func (s *Store) GetFolder(ctx context.Context, id string) (meta.Folder, error) {
	var f meta.Folder
	err := s.db.QueryRowContext(ctx, "SELECT folder_id, folder_name, created_at, hide_location FROM folders WHERE folder_id = ?", id).
		Scan(&f.ID, &f.Name, &f.CreatedAt, &f.HideLocation)
	if errors.Is(err, sql.ErrNoRows) {
		return meta.Folder{}, meta.ErrFolderNotFound
	}
	return f, err
}

// assetColumns selects a meta.Asset (scanAsset) from assets a JOIN blobs b.
const assetColumns = "a.asset_id, a.original_sha256, a.original_filename, b.mime_type, b.bytes, a.preview_ready, a.preview_state, a.created_at, b.captured_at, b.duration_ms, " +
	uploaderName + ", " + assetColumnsTail

// assetColumnsTail: the columns of assetColumns after the uploader name.
const assetColumnsTail = "a.media_kind, a.pairing_state, " + pairedVideo + ", " + blobLocation + ", " + locationHiddenBy + ", " + blobMedia + ", " + blobPlayback

// folderAssetColumns is assetColumns with the uploader named as in folder
// fa.folder_id (uploaderNameIn), for folder_assets fa JOIN assets a JOIN blobs b.
var folderAssetColumns = "a.asset_id, a.original_sha256, a.original_filename, b.mime_type, b.bytes, a.preview_ready, a.preview_state, a.created_at, b.captured_at, b.duration_ms, " +
	uploaderNameIn("fa.folder_id") + ", " + assetColumnsTail

// blobPlayback selects the playback copy state of the original b of a
// video asset a as a JSON object (s, b, w, h), NULL for other assets and
// originals without a row (setPlayback).
const blobPlayback = `(SELECT json_object('s', p.status, 'b', p.bytes, 'w', p.width, 'h', p.height) FROM blob_playback p
	WHERE p.sha256 = b.sha256 AND a.media_kind = 'video')`

// blobMedia selects the camera and pixel size of blobs b as a JSON object
// (make, model, lens, focal, w, h), NULL when none is known (setMedia).
const blobMedia = `CASE WHEN b.camera_make IS NULL AND b.camera_model IS NULL AND b.camera_lens IS NULL AND b.camera_focal_35mm IS NULL AND b.pixel_width IS NULL AND b.visual_hash IS NULL
	THEN NULL ELSE json_object('make', b.camera_make, 'model', b.camera_model, 'lens', b.camera_lens, 'focal', b.camera_focal_35mm, 'w', b.pixel_width, 'h', b.pixel_height, 'vh', b.visual_hash) END`

// locationHiddenBy selects the uploader of assets a when that account hides
// the location of its photos (users.hide_my_location), NULL otherwise.
const locationHiddenBy = "(SELECT u.user_id FROM users u WHERE u.user_id = a.uploaded_by_user_id AND u.hide_my_location = 1)"

// blobLocation selects the location of blobs b as a JSON object (lat,
// lon, acc), NULL when it has none (setLocation).
const blobLocation = locationOf + "b" + locationEnd

// locationOf + alias + locationEnd is the location of the blob with that
// alias as a JSON object, NULL when it has none.
const (
	locationOf  = "(SELECT CASE WHEN l.location_lat IS NULL THEN NULL ELSE json_object('lat', l.location_lat, 'lon', l.location_lon, 'acc', l.location_accuracy_m) END FROM blobs l WHERE l.sha256 = "
	locationEnd = ".sha256)"
)

// pairedVideo selects the paired video of assets a as a JSON object
// (sha256, filename, mime_type, bytes, duration_ms), NULL when it has none.
const pairedVideo = `(SELECT json_object('sha256', c.sha256, 'filename', c.filename, 'mime_type', cb.mime_type, 'bytes', cb.bytes, 'duration_ms', cb.duration_ms,
		'location', json(` + locationOf + "cb" + locationEnd + `))
	FROM asset_components c JOIN blobs cb ON cb.sha256 = c.sha256 WHERE c.asset_id = a.asset_id AND c.role = 'paired_video')`

// setLivePhoto fills the media kind, pairing and paired video of a from
// their columns (the last three of assetColumns).
func setLivePhoto(a *meta.Asset, kind, pairing, paired sql.NullString) error {
	a.MediaKind, a.Pairing = kind.String, pairing.String
	if !paired.Valid {
		return nil
	}
	var c struct {
		SHA256   string        `json:"sha256"`
		Filename string        `json:"filename"`
		MimeType string        `json:"mime_type"`
		Bytes    int64         `json:"bytes"`
		Duration *int64        `json:"duration_ms"`
		Location *locationJSON `json:"location"`
	}
	if err := json.Unmarshal([]byte(paired.String), &c); err != nil {
		return fmt.Errorf("asset %s: paired video: %w", a.ID, err)
	}
	a.PairedVideo = meta.Component{Role: meta.RolePairedVideo, SHA256: c.SHA256, Filename: c.Filename, MimeType: c.MimeType, Bytes: c.Bytes,
		Location: c.Location.meta()}
	if c.Duration != nil {
		a.PairedVideo.DurationMS = *c.Duration
	}
	return nil
}

// locationJSON is a stored location as blobLocation selects it.
type locationJSON struct {
	Lat float64  `json:"lat"`
	Lon float64  `json:"lon"`
	Acc *float64 `json:"acc"`
}

func (l *locationJSON) meta() *meta.Location {
	if l == nil {
		return nil
	}
	m := &meta.Location{Lat: l.Lat, Lon: l.Lon}
	if l.Acc != nil {
		m.AccuracyM = *l.Acc
	}
	return m
}

// setMedia fills a.Camera, a.Width and a.Height from the blobMedia column.
func setMedia(a *meta.Asset, media sql.NullString) error {
	if !media.Valid {
		return nil
	}
	var m struct {
		Make, Model, Lens, VH *string
		Focal, W, H           *int
	}
	if err := json.Unmarshal([]byte(media.String), &m); err != nil {
		return fmt.Errorf("asset %s: media info: %w", a.ID, err)
	}
	str := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	c := meta.Camera{Make: str(m.Make), Model: str(m.Model), Lens: str(m.Lens)}
	if m.Focal != nil {
		c.Focal35mm = *m.Focal
	}
	if c != (meta.Camera{}) {
		a.Camera = &c
	}
	if m.W != nil && m.H != nil {
		a.Width, a.Height = *m.W, *m.H
	}
	a.VisualHash = str(m.VH)
	return nil
}

// setLocation fills a.Location from the blobLocation column, after
// setLivePhoto: a Live Photo whose still records no location takes its
// paired video's.
func setLocation(a *meta.Asset, loc sql.NullString) error {
	if loc.Valid {
		var l locationJSON
		if err := json.Unmarshal([]byte(loc.String), &l); err != nil {
			return fmt.Errorf("asset %s: location: %w", a.ID, err)
		}
		a.Location = l.meta()
	}
	if a.Location == nil && a.PairedVideo.Location != nil {
		v := *a.PairedVideo.Location
		a.Location = &v
	}
	return nil
}

// uploaderName selects the display name of the uploader of assets a while
// the account is active and can log in; NULL otherwise (no uploader,
// disabled, locked).
const uploaderName = "(SELECT u.display_name FROM users u WHERE u.user_id = a.uploaded_by_user_id AND " + activeUser + ")"

// uploaderNameIn is uploaderName inside folder F (an SQL expression): the
// uploader's album nickname there, else its display name (M108).
func uploaderNameIn(f string) string {
	return "(SELECT " + albumName(f, "u.user_id", "u.display_name") + " FROM users u WHERE u.user_id = a.uploaded_by_user_id AND " + activeUser + ")"
}

func scanAsset(row scanner) (meta.Asset, error) { return scanAssetWith(row) }

// scanAssetWith scans assetColumns followed by the columns of extra.
func scanAssetWith(row scanner, extra ...any) (meta.Asset, error) {
	var a meta.Asset
	var state, captured, uploader, kind, pairing, paired, loc, hiddenBy, media sql.NullString
	var dur sql.NullInt64
	var playback sql.NullString
	err := row.Scan(append([]any{&a.ID, &a.SHA256, &a.Filename, &a.MimeType, &a.Bytes, &a.PreviewReady, &state, &a.UploadedAt, &captured, &dur, &uploader,
		&kind, &pairing, &paired, &loc, &hiddenBy, &media, &playback}, extra...)...)
	if errors.Is(err, sql.ErrNoRows) {
		return meta.Asset{}, meta.ErrAssetNotFound
	}
	if err != nil {
		return meta.Asset{}, err
	}
	a.PreviewStatus = previewStatus(a.PreviewReady, state)
	a.CapturedAt, a.DurationMS, a.UploaderName, a.LocationHiddenBy = captured.String, dur.Int64, uploader.String, hiddenBy.String
	if err := setLivePhoto(&a, kind, pairing, paired); err != nil {
		return meta.Asset{}, err
	}
	if err := setMedia(&a, media); err != nil {
		return meta.Asset{}, err
	}
	if err := setPlayback(&a, playback); err != nil {
		return meta.Asset{}, err
	}
	return a, setLocation(&a, loc)
}

// previewStatus derives meta.Asset.PreviewStatus from assets.preview_ready
// and assets.preview_state (migration 0008: NULL means as preview_ready
// says; rows without a preview from before it count as unsupported).
func previewStatus(ready bool, state sql.NullString) string {
	switch {
	case ready:
		return meta.PreviewStatusReady
	case state.Valid:
		return state.String
	}
	return meta.PreviewStatusUnsupported
}

// previewColumns returns the preview_ready and preview_state values that
// store a committed asset's preview status. An empty status follows
// PreviewReady.
func previewColumns(a meta.Asset) (bool, any, error) {
	switch a.PreviewStatus {
	case "":
		if a.PreviewReady {
			return true, nil, nil
		}
		return false, nil, nil
	case meta.PreviewStatusReady:
		return true, nil, nil
	case meta.PreviewStatusPending, meta.PreviewStatusFailed, meta.PreviewStatusUnsupported:
		return false, a.PreviewStatus, nil
	}
	return false, nil, fmt.Errorf("sqlitestore: unknown preview status %q", a.PreviewStatus)
}

// GetAssetBySHA implements meta.MetadataStore.
func (s *Store) GetAssetBySHA(ctx context.Context, sha string) (meta.Asset, error) {
	return scanAsset(s.db.QueryRowContext(ctx, "SELECT "+assetColumns+` FROM assets a JOIN blobs b ON b.sha256 = a.original_sha256
		WHERE a.original_sha256 = ? ORDER BY a.rowid LIMIT 1`, sha))
}

// GetFolderAsset implements meta.MetadataStore.
func (s *Store) GetFolderAsset(ctx context.Context, folderID, assetID string, view meta.View) (meta.Asset, error) {
	return getFolderAsset(ctx, s.db, folderID, assetID, view)
}

func getFolderAsset(ctx context.Context, q queryer, folderID, assetID string, view meta.View) (meta.Asset, error) {
	return scanLinkedAsset(q.QueryRowContext(ctx, "SELECT "+linkedAssetColumns+` FROM folder_assets fa
		JOIN assets a ON a.asset_id = fa.asset_id JOIN blobs b ON b.sha256 = a.original_sha256
		WHERE fa.folder_id = ? AND fa.asset_id = ? AND fa.removed_at IS NULL AND `+visibleIn(view), folderID, assetID))
}

// visibleIn is the condition on folder_assets fa for a link visible with
// view: hidden links only in ViewAll.
func visibleIn(view meta.View) string {
	if view == meta.ViewAll {
		return "1"
	}
	return "fa.hidden_at IS NULL"
}

// linkedAssetColumns selects a meta.Asset with its Hidden flag
// (scanLinkedAsset) from folder_assets fa JOIN assets a JOIN blobs b.
var linkedAssetColumns = folderAssetColumns + ", fa.hidden_at IS NOT NULL, COALESCE(fa.subfolder_id, ''), fa.blurred_at IS NOT NULL"

// scanLinkedAsset scans linkedAssetColumns.
func scanLinkedAsset(row scanner) (meta.Asset, error) {
	var hidden, blurred bool
	var sub string
	a, err := scanAssetWith(row, &hidden, &sub, &blurred)
	a.Hidden, a.Subfolder, a.Blurred = hidden, sub, blurred
	return a, err
}

// MediaKind maps a sniffed MIME type to assets.media_kind.
func MediaKind(mime string) string {
	switch {
	case strings.HasPrefix(mime, "image/"):
		return meta.MediaImage
	case strings.HasPrefix(mime, "video/"):
		return meta.MediaVideo
	}
	return meta.MediaOther
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// StorageUsage reports what the albums hold against what the pool stores
// (meta.StorageUsageReporter). One statement, so one consistent snapshot
// without taking the write lock (_txlock=immediate makes every explicit
// transaction a writer).
func (s *Store) StorageUsage(ctx context.Context) (meta.StorageUsage, error) {
	var u meta.StorageUsage
	var distinct int64
	err := s.db.QueryRowContext(ctx, `WITH linked(sha) AS (
		SELECT a.original_sha256 FROM folder_assets fa JOIN assets a ON a.asset_id = fa.asset_id WHERE fa.removed_at IS NULL
		UNION ALL
		SELECT c.sha256 FROM folder_assets fa JOIN asset_components c ON c.asset_id = fa.asset_id WHERE fa.removed_at IS NULL)
		SELECT (SELECT count(*) FROM blobs WHERE reclaimed_at IS NULL), (SELECT COALESCE(SUM(bytes), 0) FROM blobs WHERE reclaimed_at IS NULL),
			(SELECT count(*) FROM linked l JOIN blobs b ON b.sha256 = l.sha),
			(SELECT COALESCE(SUM(b.bytes), 0) FROM linked l JOIN blobs b ON b.sha256 = l.sha),
			(SELECT COALESCE(SUM(bytes), 0) FROM blobs WHERE sha256 IN (SELECT sha FROM linked))`).
		Scan(&u.StoredOriginals, &u.StoredBytes, &u.AlbumCopies, &u.AlbumBytes, &distinct)
	if err != nil {
		return meta.StorageUsage{}, classify(err)
	}
	u.SavedBytes = max(u.AlbumBytes-distinct, 0)
	return u, nil
}

// placeIn is the subfolder (?1 = id, ?2 = album) a new photo goes into, or
// NULL when there is none or it was removed (the photo goes to the top).
const placeIn = `(SELECT subfolder_id FROM album_subfolders WHERE subfolder_id = ? AND folder_id = ? AND removed_at IS NULL)`

// CommitUpload implements meta.MetadataStore. Everything happens in one
// BEGIN IMMEDIATE transaction: authorization re-check, blob row (upsert),
// asset row with a random asset_id, folder link, folder sequence bump and
// the change event. Either all of it is committed or none of it.
//
// Every upload that adds bytes to a folder gets its own asset, even when the
// blob is already stored for another folder: filename, uploader and asset_id
// of one folder never show up in another.
func (s *Store) CommitUpload(ctx context.Context, req meta.CommitRequest) (meta.CommitResult, error) {
	res, err := s.commitUpload(ctx, req)
	return res, classify(err)
}

func (s *Store) commitUpload(ctx context.Context, req meta.CommitRequest) (meta.CommitResult, error) {
	in := req.Asset
	sha := in.SHA256
	newAssetID, err := newID()
	if err != nil {
		return meta.CommitResult{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return meta.CommitResult{}, err
	}
	defer tx.Rollback()

	// The transaction holds the database write lock from its first
	// statement (BEGIN IMMEDIATE), and accounts, sessions and memberships
	// are written to this same database, so what is read here cannot change
	// until COMMIT: checking now is checking right before the commit.
	access, err := getFolderAccess(ctx, tx, req.FolderID, req.UserID)
	if err != nil {
		return meta.CommitResult{}, err
	}
	if req.Authorize != nil {
		p, err := principalTx(ctx, tx, req.UserID, req.SessionID)
		if err != nil {
			return meta.CommitResult{}, err
		}
		if err := req.Authorize(p, access.Access); err != nil {
			return meta.CommitResult{}, fmt.Errorf("authorize: %w", err)
		}
	}

	previewReady, previewState, err := previewColumns(in)
	if err != nil {
		return meta.CommitResult{}, err
	}
	idem := req.Idempotency
	if req.UploadSessionID != "" && idem == nil {
		return meta.CommitResult{}, errors.New("sqlitestore: an upload session commit needs its idempotency key")
	}
	// completeSession marks the upload session these bytes came from as
	// completed, in this transaction; every outcome below calls it before
	// COMMIT.
	completeSession := func(ts string) error {
		if req.UploadSessionID == "" {
			return nil
		}
		res, err := tx.ExecContext(ctx, `UPDATE upload_sessions SET status = 'completed', received_bytes = total_bytes, updated_at = ?, expires_at = ?
			WHERE upload_id = ? AND user_id = ? AND device_id = ? AND folder_id = ? AND status = 'open' AND expires_at > ?`,
			ts, expiry(ts), req.UploadSessionID, req.UserID, idem.DeviceID, req.FolderID, ts)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n != 1 {
			return meta.ErrUploadNotFound
		}
		return nil
	}
	if idem != nil {
		if req.UserID == "" || idem.DeviceID == "" || idem.Key == "" {
			return meta.CommitResult{}, errors.New("sqlitestore: idempotent commit needs user, device and key")
		}
		// The same request again (a retry after a lost response): answer
		// what was committed then, write nothing.
		rc, err := lookupReceipt(ctx, tx, req.UserID, req.FolderID, *idem)
		switch {
		case err == nil && (rc.SHA256 != sha || rc.PairedSHA256 != ""):
			// Other bytes, or the key of a Live Photo bundle.
			return meta.CommitResult{}, meta.ErrIdempotencyMismatch
		case err == nil:
			a, err := assetByID(ctx, tx, rc.AssetID)
			if err != nil {
				return meta.CommitResult{}, err
			}
			if req.UploadSessionID != "" {
				if err := completeSession(now()); err != nil {
					return meta.CommitResult{}, err
				}
				if err := tx.Commit(); err != nil {
					return meta.CommitResult{}, err
				}
			}
			return meta.CommitResult{Result: rc.Result, Asset: a, Replayed: true}, nil
		case !errors.Is(err, meta.ErrReceiptNotFound):
			return meta.CommitResult{}, err
		}
		// The key of an upload bundle names that bundle, not this original.
		var bundled bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM upload_bundles WHERE user_id = ? AND device_id = ? AND folder_id = ?
			AND idempotency_key = ?)`, req.UserID, idem.DeviceID, req.FolderID, idem.Key).Scan(&bundled); err != nil {
			return meta.CommitResult{}, err
		}
		if bundled {
			return meta.CommitResult{}, meta.ErrIdempotencyMismatch
		}
	}
	ts := now()

	existing, err := scanLinkedAsset(tx.QueryRowContext(ctx, "SELECT "+linkedAssetColumns+` FROM folder_assets fa
		JOIN assets a ON a.asset_id = fa.asset_id JOIN blobs b ON b.sha256 = a.original_sha256
		WHERE fa.folder_id = ? AND a.original_sha256 = ? AND fa.removed_at IS NULL ORDER BY fa.rowid LIMIT 1`, req.FolderID, sha))
	if err == nil {
		if idem == nil {
			return meta.CommitResult{Result: meta.ResultAlreadyPresent, Asset: existing}, nil
		}
		// Nothing changes in the folder, but the receipt is written (and
		// synced) like for a new asset.
		if err := insertReceipt(ctx, tx, req, meta.ResultAlreadyPresent, existing.ID, ts); err != nil {
			return meta.CommitResult{}, err
		}
		if err := completeSession(ts); err != nil {
			return meta.CommitResult{}, err
		}
		if req.BeforeCommit != nil {
			if err := req.BeforeCommit(); err != nil {
				return meta.CommitResult{}, fmt.Errorf("before commit: %w", err)
			}
		}
		if err := tx.Commit(); err != nil {
			return meta.CommitResult{}, err
		}
		return meta.CommitResult{Result: meta.ResultAlreadyPresent, Asset: existing}, nil
	}
	if !errors.Is(err, meta.ErrAssetNotFound) {
		return meta.CommitResult{}, err
	}

	result := meta.ResultLinked
	ins, err := tx.ExecContext(ctx, `INSERT INTO blobs (sha256, bytes, mime_type, relative_path, verified_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(sha256) DO UPDATE SET reclaimed_at = NULL WHERE blobs.reclaimed_at IS NOT NULL`,
		sha, in.Bytes, in.MimeType, blobstore.PoolRelPath(sha), ts, ts)
	if err != nil {
		return meta.CommitResult{}, fmt.Errorf("insert blob: %w", err)
	}
	if n, err := ins.RowsAffected(); err != nil {
		return meta.CommitResult{}, err
	} else if n == 1 {
		result = meta.ResultCreated
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO assets (asset_id, original_sha256, original_filename, media_kind, preview_ready, preview_state, uploaded_by_user_id, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		newAssetID, sha, in.Filename, MediaKind(in.MimeType), previewReady, previewState, nullable(req.UserID), ts); err != nil {
		return meta.CommitResult{}, fmt.Errorf("insert asset: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO folder_assets (folder_id, asset_id, added_by_user_id, added_at, uploader_device_label, subfolder_id)
		VALUES (?, ?, ?, ?, ?, `+placeIn+`)`,
		req.FolderID, newAssetID, nullable(req.UserID), ts, req.DeviceID, req.SubfolderID, req.FolderID); err != nil {
		return meta.CommitResult{}, fmt.Errorf("link asset: %w", err)
	}
	var seq int64
	if err := tx.QueryRowContext(ctx, `INSERT INTO folder_sequences (folder_id, last_seq) VALUES (?, 1)
		ON CONFLICT(folder_id) DO UPDATE SET last_seq = last_seq + 1 RETURNING last_seq`, req.FolderID).Scan(&seq); err != nil {
		return meta.CommitResult{}, fmt.Errorf("next seq: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO folder_changes (folder_id, seq, event_type, asset_id, occurred_at, uploader_device_label)
		VALUES (?, ?, ?, ?, ?, ?)`,
		req.FolderID, seq, meta.EventAssetAdded, newAssetID, ts, req.DeviceID); err != nil {
		return meta.CommitResult{}, fmt.Errorf("insert change: %w", err)
	}
	if idem != nil {
		// ResultLinked is stored as created: the API never tells the two apart.
		if err := insertReceipt(ctx, tx, req, meta.ResultCreated, newAssetID, ts); err != nil {
			return meta.CommitResult{}, err
		}
	}
	if err := completeSession(ts); err != nil {
		return meta.CommitResult{}, err
	}
	// Re-read so the result reflects the stored rows (an already present
	// blob row keeps its own size and type).
	asset, err := assetByID(ctx, tx, newAssetID)
	if err != nil {
		return meta.CommitResult{}, err
	}
	if req.BeforeCommit != nil {
		if err := req.BeforeCommit(); err != nil {
			return meta.CommitResult{}, fmt.Errorf("before commit: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return meta.CommitResult{}, err
	}
	return meta.CommitResult{Result: result, Asset: asset}, nil
}

// ListEvents implements meta.MetadataStore. It runs plain queries, not a
// transaction. The feed state is read first; events are append-only and
// each page is one statement, so a concurrent commit or removal can only add
// events after the page, which HasMore then reports.
//
// The stored kinds asset_hidden and asset_unhidden are shown as the view
// requires (feedKind); which assets are hidden is read with the page, so
// an asset hidden now is never named with its data in a ViewVisible page,
// whatever its earlier events were.
func (s *Store) ListEvents(ctx context.Context, folderID string, cursor int64, limit int, view meta.View) (meta.EventPage, error) {
	if limit <= 0 {
		return meta.EventPage{}, meta.ErrInvalidLimit
	}
	state, err := s.FeedState(ctx, folderID, view)
	if err != nil {
		return meta.EventPage{}, err
	}
	// #nosec G202 -- constant SQL over column names (albumName, uploaderNameIn); values are arguments
	rows, err := s.db.QueryContext(ctx, `SELECT c.seq, c.event_type, c.asset_id, COALESCE(c.uploader_device_label, ''), c.occurred_at, COALESCE(c.comment_id, ''),
			a.original_sha256, a.original_filename, b.mime_type, b.bytes, a.preview_ready, a.preview_state, a.created_at,
			b.captured_at, b.duration_ms, `+uploaderNameIn("c.folder_id")+`, fa.asset_id IS NOT NULL AND fa.removed_at IS NULL, a.media_kind, a.pairing_state, `+pairedVideo+`,
			`+blobLocation+`, `+locationHiddenBy+`, `+blobMedia+`, `+blobPlayback+`, fa.hidden_at IS NOT NULL, COALESCE(fa.subfolder_id, ''), fa.blurred_at IS NOT NULL
		FROM folder_changes c
		LEFT JOIN assets a ON a.asset_id = c.asset_id
		LEFT JOIN blobs b ON b.sha256 = a.original_sha256
		LEFT JOIN folder_assets fa ON fa.folder_id = c.folder_id AND fa.asset_id = c.asset_id
		WHERE c.folder_id = ? AND c.seq > ? ORDER BY c.seq LIMIT ?`, folderID, cursor, limit)
	if err != nil {
		return meta.EventPage{}, err
	}
	defer rows.Close()
	page := meta.EventPage{Events: []meta.Event{}, Assets: map[string]meta.Asset{}, NextCursor: cursor, State: state}
	for rows.Next() {
		e := meta.Event{FolderID: folderID}
		var sha, filename, mime, uploadedAt, state, captured, uploader, kind, pairing, paired, loc, hiddenBy, media, playback sql.NullString
		var size, dur sql.NullInt64
		var preview sql.NullBool
		var linked bool
		var hidden, blurred sql.NullBool
		var sub sql.NullString
		if err := rows.Scan(&e.Seq, &e.Kind, &e.AssetID, &e.UploaderDeviceID, &e.OccurredAt, &e.CommentID,
			&sha, &filename, &mime, &size, &preview, &state, &uploadedAt, &captured, &dur, &uploader, &linked, &kind, &pairing, &paired, &loc, &hiddenBy, &media, &playback, &hidden, &sub, &blurred); err != nil {
			return meta.EventPage{}, err
		}
		if !sha.Valid || !mime.Valid {
			// folder_changes.asset_id has no foreign key; never skip an
			// event silently, since clients would see a gap in seq.
			return meta.EventPage{}, fmt.Errorf("folder %s event %d references a missing asset or blob", folderID, e.Seq)
		}
		feedKind(&e, view, hidden.Bool)
		page.Events = append(page.Events, e)
		if e.Kind != meta.EventAssetRemoved && linked {
			a := meta.Asset{ID: e.AssetID, SHA256: sha.String, Filename: filename.String, MimeType: mime.String,
				Bytes: size.Int64, PreviewReady: preview.Bool, PreviewStatus: previewStatus(preview.Bool, state), UploadedAt: uploadedAt.String,
				CapturedAt: captured.String, DurationMS: dur.Int64, UploaderName: uploader.String, LocationHiddenBy: hiddenBy.String}
			if err := setLivePhoto(&a, kind, pairing, paired); err != nil {
				return meta.EventPage{}, err
			}
			if err := setLocation(&a, loc); err != nil {
				return meta.EventPage{}, err
			}
			if err := setMedia(&a, media); err != nil {
				return meta.EventPage{}, err
			}
			if err := setPlayback(&a, playback); err != nil {
				return meta.EventPage{}, err
			}
			a.Hidden, a.Subfolder, a.Blurred = hidden.Bool, sub.String, blurred.Bool
			page.Assets[e.AssetID] = a
		}
		page.NextCursor = e.Seq
	}
	if err := rows.Err(); err != nil {
		return meta.EventPage{}, err
	}
	rows.Close()
	if err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM folder_changes WHERE folder_id = ? AND seq > ?)",
		folderID, page.NextCursor).Scan(&page.HasMore); err != nil {
		return meta.EventPage{}, err
	}
	return page, nil
}

// Stored feed kinds that are never shown under their own name (feedKind).
const (
	eventAssetHidden   = "asset_hidden"
	eventAssetUnhidden = "asset_unhidden"
)

// feedKind rewrites a stored event for view. hiddenNow reports whether the
// event's asset is hidden in the folder now. In ViewAll hiding and showing
// are asset_updated. In ViewVisible every event of an asset hidden now is
// asset_removed (no comment, no device), hiding is asset_removed and
// showing asset_added, so a client applying the feed from any cursor ends
// with exactly the visible assets. Sequence numbers are never changed.
func feedKind(e *meta.Event, view meta.View, hiddenNow bool) {
	if view == meta.ViewAll {
		if e.Kind == eventAssetHidden || e.Kind == eventAssetUnhidden {
			e.Kind = meta.EventAssetUpdated
		}
		return
	}
	switch {
	case hiddenNow, e.Kind == eventAssetHidden:
		e.Kind, e.CommentID, e.UploaderDeviceID = meta.EventAssetRemoved, "", ""
	case e.Kind == eventAssetUnhidden:
		e.Kind = meta.EventAssetAdded
	}
}

// ForEachBlob implements blobstore.BlobIndex: it calls fn for every blobs
// row in ascending sha256 order. It is a plain query (no transaction).
func (s *Store) ForEachBlob(ctx context.Context, fn func(sha string, size int64) error) error {
	rows, err := s.db.QueryContext(ctx, "SELECT sha256, bytes FROM blobs WHERE reclaimed_at IS NULL ORDER BY sha256")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var sha string
		var size int64
		if err := rows.Scan(&sha, &size); err != nil {
			return err
		}
		if err := fn(sha, size); err != nil {
			return err
		}
	}
	return rows.Err()
}

// HasLegacyImport reports whether a state.json whose bytes hash to sourceSHA256
// was already imported into this database (a legacy_imports row exists).
func (s *Store) HasLegacyImport(ctx context.Context, sourceSHA256 string) (bool, error) {
	var ok bool
	err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM legacy_imports WHERE source_sha256 = ?)", sourceSHA256).Scan(&ok)
	return ok, err
}
