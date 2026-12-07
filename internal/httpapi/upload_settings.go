package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"github.com/aaaicu/withalbum/internal/audit"
	"github.com/aaaicu/withalbum/internal/storage"
)

// Upload parallelism (2026-12-07): how many photos a phone sends at the same
// time. The server administrator picks it on the dashboard; the apps read it
// from GET /me ("upload_parallel") and use it for their upload queue. More
// lanes fill a fast home network better; fewer keep a slow disk or a relay
// connection responsive. It is advice to the apps, not a server limit: the
// server already bounds what it does with each upload.

const (
	uploadSettingsFile    = "uploads.json"
	defaultUploadParallel = 2
	minUploadParallel     = 1
	maxUploadParallel     = 6
)

type uploadSettings struct {
	mu       sync.Mutex
	file     string // "" = memory only (tests without a volume)
	loaded   bool
	parallel int
}

func newUploadSettings(vol *storage.Volume) *uploadSettings {
	u := &uploadSettings{parallel: defaultUploadParallel}
	if vol != nil {
		u.file = filepath.Join(vol.Root(), ".system", uploadSettingsFile)
	}
	return u
}

type uploadSettingsJSON struct {
	Parallel int `json:"parallel"`
}

// Parallel is the current setting (the default when nothing was saved or
// the file is unreadable).
func (u *uploadSettings) Parallel() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.loadLocked()
	return u.parallel
}

func (u *uploadSettings) loadLocked() {
	if u.loaded || u.file == "" {
		return
	}
	u.loaded = true
	b, err := os.ReadFile(u.file)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Printf("upload settings: ignoring unreadable %s: %v", uploadSettingsFile, err)
		}
		return
	}
	var v uploadSettingsJSON
	if json.Unmarshal(b, &v) != nil || v.Parallel < minUploadParallel || v.Parallel > maxUploadParallel {
		log.Printf("upload settings: ignoring invalid %s", uploadSettingsFile)
		return
	}
	u.parallel = v.Parallel
}

// set saves n (temp file 0600, fsync, rename, directory fsync).
func (u *uploadSettings) set(n int) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.loadLocked()
	if u.file != "" {
		b, err := json.Marshal(uploadSettingsJSON{Parallel: n})
		if err != nil {
			return err
		}
		tmp, err := os.CreateTemp(filepath.Dir(u.file), ".uploads-*.tmp")
		if err != nil {
			return err
		}
		name := tmp.Name()
		_, err = tmp.Write(append(b, '\n'))
		if err == nil {
			err = tmp.Sync()
		}
		if cerr := tmp.Close(); err == nil {
			err = cerr
		}
		if err == nil {
			err = os.Rename(name, u.file)
		}
		if err != nil {
			os.Remove(name)
			return err
		}
		if err := storage.SyncDir(filepath.Dir(u.file)); err != nil {
			return err
		}
	}
	u.parallel = n
	return nil
}

func (s *Server) uploadSettingsRoutes(rt *router) {
	rt.handle("GET /api/v1/admin/server/uploads", s.adminUploadSettings)
	rt.handle("PUT /api/v1/admin/server/uploads", s.adminSetUploadSettings)
}

func (s *Server) uploadSettingsBody() map[string]any {
	return map[string]any{"parallel": s.uploadPrefs.Parallel(), "default": defaultUploadParallel,
		"min": minUploadParallel, "max": maxUploadParallel}
}

// adminUploadSettings answers GET /api/v1/admin/server/uploads (SERVER_ADMIN).
func (s *Server) adminUploadSettings(w http.ResponseWriter, r *http.Request) {
	jsonReply(w, 200, s.uploadSettingsBody())
}

// adminSetUploadSettings answers PUT /api/v1/admin/server/uploads
// (SERVER_ADMIN): {"parallel": 1..6}. Audited (server.upload_settings).
func (s *Server) adminSetUploadSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Parallel *int `json:"parallel"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Parallel == nil || *req.Parallel < minUploadParallel || *req.Parallel > maxUploadParallel {
		errorReply(w, 400, "invalid_request")
		return
	}
	if err := s.uploadPrefs.set(*req.Parallel); err != nil {
		internalError(w, "upload settings", err)
		return
	}
	id, _ := IdentityFrom(r.Context())
	if err := s.auditUploadSettings(r.Context(), id.UserID, *req.Parallel); err != nil {
		log.Printf("upload settings: audit: %v", err)
	}
	jsonReply(w, 200, s.uploadSettingsBody())
}

func (s *Server) auditUploadSettings(ctx context.Context, actor string, parallel int) error {
	if s.auth == nil {
		return nil
	}
	tx, err := s.auth.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := audit.Record(ctx, tx, audit.Entry{ActorUserID: actor, Action: "server.upload_settings", TargetType: "server",
		TargetID: "uploads", Result: audit.Allowed, Details: map[string]any{"parallel": parallel}}); err != nil {
		return err
	}
	return tx.Commit()
}
