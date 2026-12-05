package httpapi_test

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/aaaicu/withalbum/internal/backup"
	"github.com/aaaicu/withalbum/internal/integrity"
	"github.com/aaaicu/withalbum/internal/meta"
	"github.com/aaaicu/withalbum/internal/storage"
)

// TestReclaimOriginals (M99): 30 days after a photo was removed, once
// the removal is final everywhere, its original's file is deleted (the
// rows stay for the album events). An original another album still holds,
// or one still in a trash, stays. The same bytes uploaded again bring it
// back. verify and backup treat a reclaimed original as having no file.
func TestReclaimOriginals(t *testing.T) {
	e := newACLEnv(t)
	shared := wantJSON(t, "shared", e.as(t, "owner", "POST", "/api/v1/folders", []byte(`{"name":"shared"}`), nil), 201)["id"].(string)
	gone := jpegBytes(t, 61, 3)
	held := jpegBytes(t, 62, 3)
	recent := jpegBytes(t, 63, 3)
	goneID := wantJSON(t, "gone", e.upload(t, "owner", e.family, gone, "g"), 201)["asset_id"].(string)
	heldID := wantJSON(t, "held", e.upload(t, "owner", e.family, held, "h"), 201)["asset_id"].(string)
	wantJSON(t, "held elsewhere", e.upload(t, "owner", shared, held, "h2"), 201)
	wantStatusReply(t, "trash gone", e.as(t, "owner", "DELETE", e.assetPath(goneID), nil, nil), 204)
	wantStatusReply(t, "trash held", e.as(t, "owner", "DELETE", e.assetPath(heldID), nil, nil), 204)
	month := time.Now().Add(meta.TrashRetention + time.Minute)
	// Removed later: still in the trash when the others are purged.
	recentID := wantJSON(t, "recent", e.upload(t, "owner", e.family, recent, "r"), 201)["asset_id"].(string)
	wantStatusReply(t, "trash recent", e.as(t, "owner", "DELETE", e.assetPath(recentID), nil, nil), 204)
	if _, err := e.Meta.DB().Exec("UPDATE folder_assets SET removed_at = ? WHERE asset_id = ?", time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano), recentID); err != nil {
		t.Fatal(err)
	}
	goneSHA, heldSHA, recentSHA := shaHex(gone), shaHex(held), shaHex(recent)
	if _, err := os.Stat(e.Blobs.PreviewPath(goneSHA)); err != nil {
		t.Fatalf("no preview to reclaim: %v", err)
	}
	before := wantJSON(t, "storage", e.as(t, "root", "GET", "/api/v1/admin/server/storage", nil, nil), 200)

	p, err := e.API.PurgeExpired(t.Context(), month)
	if err != nil || p.OriginalsReclaimed != 1 || p.ReclaimedBytes != int64(len(gone)) {
		t.Fatalf("purge %+v %v", p, err)
	}
	for _, path := range []string{e.Blobs.PoolPath(goneSHA), e.Blobs.PreviewPath(goneSHA)} {
		if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s left: %v", path, err)
		}
	}
	for _, sha := range []string{heldSHA, recentSHA} {
		if _, err := os.Stat(e.Blobs.PoolPath(sha)); err != nil {
			t.Fatalf("held original removed: %v", err)
		}
	}
	reclaimed := func(sha string) bool {
		t.Helper()
		var at sql.NullString
		if err := e.Meta.DB().QueryRow("SELECT reclaimed_at FROM blobs WHERE sha256 = ?", sha).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at.Valid
	}
	if !reclaimed(goneSHA) || reclaimed(heldSHA) || reclaimed(recentSHA) {
		t.Fatal("reclaim marks")
	}
	// Startup recovery deletes a detached file whose reclaim committed.
	if has, err := e.Meta.HasBlob(t.Context(), goneSHA); err != nil || has {
		t.Fatalf("HasBlob of a reclaimed original %v %v", has, err)
	}
	if e.audits(t, "trash.reclaim_originals") != 1 {
		t.Fatal("reclaim not audited")
	}
	after := wantJSON(t, "storage", e.as(t, "root", "GET", "/api/v1/admin/server/storage", nil, nil), 200)
	stored := func(m map[string]any) float64 { return m["usage"].(map[string]any)["stored_bytes"].(float64) }
	if stored(after) != stored(before)-float64(len(gone)) {
		t.Fatalf("stored bytes %v -> %v", stored(before), stored(after))
	}
	// The album events still read (the rows stayed).
	e.apply(t, "owner", e.family, "", local{})
	rep, err := integrity.Run(t.Context(), e.Volume, e.Meta.DB(), integrity.Options{Hash: true})
	if err != nil || !rep.Healthy() || rep.Unreferenced != 0 {
		t.Fatalf("integrity after reclaim: %+v %v", rep, err)
	}
	// A backup of the reclaimed library, and its full check.
	target := t.TempDir()
	if _, err := storage.InitBackupTarget(target); err != nil {
		t.Fatal(err)
	}
	br, err := backup.Backup(t.Context(), e.Volume, e.Meta.DB(), target, backup.Options{})
	if err != nil {
		t.Fatalf("backup: %v", err)
	}
	if _, err := backup.Restore(t.Context(), br.Path, "", backup.RestoreOptions{CheckOnly: true}); err != nil {
		t.Fatalf("restore check: %v", err)
	}
	// Nothing more to reclaim.
	if p, err := e.API.PurgeExpired(t.Context(), month); err != nil || p.OriginalsReclaimed != 0 {
		t.Fatalf("second purge %+v %v", p, err)
	}

	// The same bytes again: the file comes back, the mark goes.
	againID := wantJSON(t, "again", e.upload(t, "contributor", e.family, gone, "g2"), 201)["asset_id"].(string)
	if reclaimed(goneSHA) {
		t.Fatal("still reclaimed after the upload")
	}
	r := e.as(t, "viewer", "GET", e.assetPath(againID)+"/original", nil, nil)
	if r.Status != 200 || shaHex(r.Body) != goneSHA {
		t.Fatalf("original after upload: %d", r.Status)
	}
	rep, err = integrity.Run(t.Context(), e.Volume, e.Meta.DB(), integrity.Options{Hash: true})
	if err != nil || !rep.Healthy() {
		t.Fatalf("integrity after upload: %+v %v", rep, err)
	}
	if p, err := e.API.PurgeExpired(t.Context(), month); err != nil || p.OriginalsReclaimed != 0 {
		t.Fatalf("purge reclaimed a used original %+v %v", p, err)
	}
}

// TestReclaimRacesUpload (M99): an upload of the same bytes while the
// original is reclaimed either commits first (and keeps it) or finds the
// file gone and fails before committing; a retry stores it. No committed
// asset is ever left without its file.
func TestReclaimRacesUpload(t *testing.T) {
	e := newACLEnv(t)
	for i := range 8 {
		body := jpegBytes(t, 70+i, 5)
		id := wantJSON(t, "upload", e.upload(t, "owner", e.family, body, fmt.Sprint("o", i)), 201)["asset_id"].(string)
		wantStatusReply(t, "trash", e.as(t, "owner", "DELETE", e.assetPath(id), nil, nil), 204)
		var wg sync.WaitGroup
		var status int
		wg.Add(2)
		go func() {
			defer wg.Done()
			if _, err := e.API.PurgeExpired(t.Context(), time.Now().Add(meta.TrashRetention+time.Minute)); err != nil {
				t.Errorf("purge: %v", err)
			}
		}()
		go func() {
			defer wg.Done()
			status = e.upload(t, "contributor", e.family, body, fmt.Sprint("race", i)).Status
		}()
		wg.Wait()
		if status != 201 {
			wantJSON(t, "retry", e.upload(t, "contributor", e.family, body, fmt.Sprint("race", i)), 201)
		}
		if _, err := os.Stat(e.Blobs.PoolPath(shaHex(body))); err != nil {
			t.Fatalf("round %d (upload %d): committed asset without its pool file: %v", i, status, err)
		}
	}
	rep, err := integrity.Run(t.Context(), e.Volume, e.Meta.DB(), integrity.Options{Hash: true})
	if err != nil || !rep.Healthy() {
		t.Fatalf("integrity: %+v %v", rep, err)
	}
}
