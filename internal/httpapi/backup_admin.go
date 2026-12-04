package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/aaaicu/withalbum/internal/audit"
	"github.com/aaaicu/withalbum/internal/backup"
	"github.com/aaaicu/withalbum/internal/storage"
)

// Backup from the dashboard (M89). The same backup as "withalbum-server
// backup -to DIR" (internal/backup: VACUUM INTO snapshot, incremental
// originals, SHA-256 manifest), started by an administrator or on a daily
// or weekly schedule while the server runs, and a full check of a snapshot
// ("restore -from SNAPSHOT -check"). Restoring stays a console command: it
// replaces the database the running server uses, so the server must stop.
//
// Rules
//   - Choosing the target folder (and registering it as a backup target)
//     needs an administrator on this Mac: the main listener, from a
//     loopback address. The dashboard on the LAN can run a backup to the
//     folder chosen here and see its results, but never names a path, and
//     never sees one (paths and snapshot paths are shown only on this Mac).
//   - A target folder is never created: it must exist (a mounted backup
//     disk). It must not overlap the storage root.
//   - One job at a time (backup or check). A failed backup changes nothing
//     in the target (backup.Backup finalizes atomically).
//   - Settings and the last results live in .system/backup.json (0600).

// backupSettingsFile is the dashboard backup state inside .system.
const backupSettingsFile = "backup.json"

// Schedules.
const (
	backupOff    = "off"
	backupDaily  = "daily"
	backupWeekly = "weekly"
)

// maxBackupKeep bounds "keep the newest N snapshots".
const maxBackupKeep = 365

// backupSettings is the stored state.
type backupSettings struct {
	Target   string    `json:"target,omitempty"`
	Schedule string    `json:"schedule"`
	Hour     int       `json:"hour"`    // local hour of a scheduled backup
	Weekday  int       `json:"weekday"` // 0 Sunday … 6 Saturday (weekly)
	Keep     int       `json:"keep"`    // 0: keep every snapshot
	SavedAt  time.Time `json:"saved_at,omitzero"`
	// LastStart is when the last backup (any trigger) started; the
	// scheduler runs a slot only when no backup started since it.
	LastStart time.Time  `json:"last_start,omitzero"`
	Last      *backupRun `json:"last,omitempty"`
	LastCheck *backupRun `json:"last_check,omitempty"`
}

// backupRun is the result of a backup or a snapshot check.
type backupRun struct {
	Kind       string    `json:"kind"`    // backup, check
	Trigger    string    `json:"trigger"` // manual, schedule
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at,omitzero"`
	OK         bool      `json:"ok"`
	// Error is a code (backupErrorCode); details go to the server log.
	Error       string `json:"error,omitempty"`
	Snapshot    string `json:"snapshot,omitempty"` // snapshot id
	Originals   int    `json:"originals"`
	Bytes       int64  `json:"bytes"`
	Copied      int    `json:"copied"`
	CopiedBytes int64  `json:"copied_bytes"`
	// Warnings: originals missing or damaged in the library (backup), or
	// previews that did not verify (check).
	Warnings   int  `json:"warnings"`
	SameDevice bool `json:"same_device"`
	Pruned     int  `json:"pruned"`
}

// backupJobs runs the dashboard's backups (one at a time).
type backupJobs struct {
	file string
	now  func() time.Time

	// run and check are backup.Backup and backup.Restore(CheckOnly);
	// replaced in tests.
	run   func(ctx context.Context, target string, keep int, progress io.Writer) (*backup.Report, error)
	check func(ctx context.Context, snapshot string, progress io.Writer) (*backup.RestoreReport, error)

	mu       sync.Mutex
	loaded   bool
	settings backupSettings
	running  *backupRun
	progress string
	base     context.Context // RunBackups' context; Background before it
	done     chan struct{}   // closed when the running job ends (tests)
}

func newBackupJobs(vol *storage.Volume, db *sql.DB, version string) *backupJobs {
	j := &backupJobs{now: time.Now, base: context.Background()}
	if vol != nil {
		j.file = filepath.Join(vol.Root(), ".system", backupSettingsFile)
	}
	j.run = func(ctx context.Context, target string, keep int, progress io.Writer) (*backup.Report, error) {
		if db == nil {
			return nil, errors.New("no database")
		}
		return backup.Backup(ctx, vol, db, target, backup.Options{ServerVersion: version, Progress: progress, Keep: keep})
	}
	j.check = func(ctx context.Context, snapshot string, progress io.Writer) (*backup.RestoreReport, error) {
		return backup.Restore(ctx, snapshot, "", backup.RestoreOptions{CheckOnly: true, Progress: progress})
	}
	return j
}

// load reads the settings once (mu held). A missing or unreadable file is
// "nothing configured"; an unreadable one is logged.
func (j *backupJobs) load() {
	if j.loaded {
		return
	}
	j.loaded = true
	j.settings = backupSettings{Schedule: backupOff}
	if j.file == "" {
		return
	}
	b, err := os.ReadFile(j.file) // #nosec G304 -- fixed name inside the storage .system directory
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("backup settings: cannot read: %v", err)
		}
		return
	}
	var st backupSettings
	if err := json.Unmarshal(b, &st); err != nil {
		log.Printf("backup settings: ignoring unreadable %s: %v", backupSettingsFile, err)
		return
	}
	if st.Schedule == "" {
		st.Schedule = backupOff
	}
	j.settings = st
}

// save writes the settings atomically (mu held).
func (j *backupJobs) save() error {
	if j.file == "" {
		return nil
	}
	b, err := json.MarshalIndent(j.settings, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(j.file), ".backup-*.tmp") // 0600
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	return os.Rename(name, j.file)
}

// state returns a copy of the settings and the running job.
func (j *backupJobs) state() (backupSettings, *backupRun, string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.load()
	st := j.settings
	var run *backupRun
	if j.running != nil {
		r := *j.running
		run = &r
	}
	return st, run, j.progress
}

var errBackupRunning = errors.New("a backup or check is running")
var errBackupUnset = errors.New("no backup folder")

// start begins a job in the background. snapshot is the snapshot directory
// for a check.
func (j *backupJobs) start(kind, trigger, snapshot string) (*backupRun, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.load()
	if j.running != nil {
		return nil, errBackupRunning
	}
	target, keep := j.settings.Target, j.settings.Keep
	if target == "" {
		return nil, errBackupUnset
	}
	run := &backupRun{Kind: kind, Trigger: trigger, StartedAt: j.now().UTC()}
	j.running, j.progress = run, ""
	if kind == "backup" {
		j.settings.LastStart = run.StartedAt
		if err := j.save(); err != nil {
			log.Printf("backup settings: cannot save: %v", err)
		}
	}
	done := make(chan struct{})
	j.done = done
	ctx := j.base
	go func() {
		defer close(done)
		res := *run
		w := progressLine{j: j}
		var err error
		if kind == "backup" {
			var rep *backup.Report
			rep, err = j.run(ctx, target, keep, w)
			if rep != nil {
				res.Snapshot, res.Originals, res.Bytes = rep.ID, rep.Blobs, rep.BlobBytes
				res.Copied, res.CopiedBytes, res.SameDevice = rep.Copied, rep.CopiedBytes, rep.SameDevice
				res.Warnings, res.Pruned = len(rep.SourceWarnings)+len(rep.SourceDamaged), len(rep.Pruned)
				if err == nil && rep.PruneError != "" {
					log.Printf("backup: snapshot %s complete, removing old snapshots failed: %s", rep.ID, rep.PruneError)
				}
			}
		} else {
			var rep *backup.RestoreReport
			rep, err = j.check(ctx, snapshot, w)
			res.Snapshot = filepath.Base(snapshot)
			if rep != nil {
				res.Originals, res.Bytes, res.Warnings = rep.Blobs, rep.BlobBytes, len(rep.PreviewsSkipped)
			}
		}
		res.FinishedAt = j.now().UTC()
		res.OK = err == nil
		if err != nil {
			res.Error = backupErrorCode(err)
			log.Printf("backup: %s (%s) failed: %v", kind, trigger, err)
		} else {
			log.Printf("backup: %s (%s) complete: snapshot %s, %d originals", kind, trigger, res.Snapshot, res.Originals)
		}
		j.mu.Lock()
		defer j.mu.Unlock()
		if kind == "backup" {
			j.settings.Last = &res
		} else {
			j.settings.LastCheck = &res
		}
		j.running, j.progress = nil, ""
		if err := j.save(); err != nil {
			log.Printf("backup settings: cannot save: %v", err)
		}
	}()
	r := *run
	return &r, nil
}

// wait blocks until the running job (if any) ends. Tests only.
func (j *backupJobs) wait() {
	j.mu.Lock()
	d := j.done
	j.mu.Unlock()
	if d != nil {
		<-d
	}
}

// progressLine keeps the last progress line of the running job.
type progressLine struct{ j *backupJobs }

func (p progressLine) Write(b []byte) (int, error) {
	line := strings.TrimSpace(string(b))
	if i := strings.LastIndexByte(line, '\n'); i >= 0 {
		line = line[i+1:]
	}
	p.j.mu.Lock()
	p.j.progress = line
	p.j.mu.Unlock()
	return len(b), nil
}

// backupErrorCode names a failure for the dashboard.
func backupErrorCode(err error) string {
	switch {
	case errors.Is(err, storage.ErrRootMissing):
		return "target_missing"
	case errors.Is(err, storage.ErrNotInitialized):
		return "target_not_registered"
	case errors.Is(err, storage.ErrLocked):
		return "target_busy"
	case errors.Is(err, backup.ErrTargetInsideSource):
		return "target_overlaps_storage"
	case errors.Is(err, backup.ErrSourceDamaged):
		return "source_damaged"
	case errors.Is(err, backup.ErrBackupDamaged):
		return "backup_damaged"
	case errors.Is(err, context.Canceled):
		return "stopped"
	case errors.Is(err, storage.ErrNotWritable):
		return "target_not_writable"
	}
	return "failed"
}

// due reports whether a scheduled backup should start at now.
func (st backupSettings) due(now time.Time) bool {
	slot, ok := st.lastSlot(now)
	return ok && slot.After(st.SavedAt) && !st.LastStart.After(slot) && st.Target != ""
}

// lastSlot is the latest scheduled time not after now (local time).
func (st backupSettings) lastSlot(now time.Time) (time.Time, bool) {
	now = now.Local()
	switch st.Schedule {
	case backupDaily:
		s := time.Date(now.Year(), now.Month(), now.Day(), st.Hour, 0, 0, 0, time.Local)
		if s.After(now) {
			s = s.AddDate(0, 0, -1)
		}
		return s, true
	case backupWeekly:
		s := time.Date(now.Year(), now.Month(), now.Day(), st.Hour, 0, 0, 0, time.Local)
		back := (int(now.Weekday()) - st.Weekday + 7) % 7
		s = s.AddDate(0, 0, -back)
		if s.After(now) {
			s = s.AddDate(0, 0, -7)
		}
		return s, true
	}
	return time.Time{}, false
}

// nextSlot is the next scheduled time after now.
func (st backupSettings) nextSlot(now time.Time) (time.Time, bool) {
	s, ok := st.lastSlot(now)
	if !ok {
		return time.Time{}, false
	}
	if st.Schedule == backupDaily {
		return s.AddDate(0, 0, 1), true
	}
	return s.AddDate(0, 0, 7), true
}

// RunBackups runs the scheduled backups until ctx ends. Jobs started from
// the dashboard also stop when ctx ends.
func (s *Server) RunBackups(ctx context.Context) {
	j := s.backups
	j.mu.Lock()
	j.base = ctx
	j.mu.Unlock()
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		s.backupTick()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *Server) backupTick() {
	st, running, _ := s.backups.state()
	if running != nil || !st.due(s.backups.now()) {
		return
	}
	if err := s.vol.Check(); err != nil {
		return // the storage disk is gone: try again at the next slot
	}
	if _, err := s.backups.start("backup", "schedule", ""); err != nil {
		log.Printf("backup: scheduled backup not started: %v", err)
	}
}

// localAdmin reports whether the request comes from this computer: the
// main listener, from a loopback address (not the relay or Funnel, whose
// forwarders also connect from loopback but carry their route).
func localAdmin(r *http.Request) bool {
	if RouteFrom(r.Context()) != RouteDirect {
		return false
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

var snapshotIDPattern = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z-[0-9a-f]{6}$`)

type snapshotInfo struct {
	ID        string `json:"id"`
	CreatedAt string `json:"created_at"`
	Path      string `json:"path"`
}

// listSnapshots lists the finished snapshots of target, newest first.
func listSnapshots(target string, limit int) []snapshotInfo {
	dir := filepath.Join(target, backup.SnapshotsDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return []snapshotInfo{}
	}
	out := []snapshotInfo{}
	for _, e := range entries {
		if !e.IsDir() || !snapshotIDPattern.MatchString(e.Name()) {
			continue
		}
		if fi, err := os.Lstat(filepath.Join(dir, e.Name(), backup.ManifestName)); err != nil || !fi.Mode().IsRegular() {
			continue
		}
		created := ""
		if t, err := time.Parse("20060102T150405Z", e.Name()[:16]); err == nil {
			created = t.UTC().Format(time.RFC3339)
		}
		out = append(out, snapshotInfo{ID: e.Name(), CreatedAt: created, Path: filepath.Join(dir, e.Name())})
	}
	sort.Slice(out, func(a, b int) bool { return out[a].ID > out[b].ID })
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// targetState: unset, missing, not_registered, ok.
func targetState(target string) string {
	if target == "" {
		return "unset"
	}
	v, err := storage.OpenBackupTarget(target, false)
	switch {
	case err == nil:
		_ = v
		return "ok"
	case errors.Is(err, storage.ErrRootMissing):
		return "missing"
	case errors.Is(err, storage.ErrNotInitialized):
		return "not_registered"
	}
	return "unavailable"
}

func (s *Server) backupRoutes(rt *router) {
	rt.handle("GET /api/v1/admin/backup", s.adminBackup)
	rt.handle("PUT /api/v1/admin/backup/settings", s.adminBackupSettings)
	rt.handle("POST /api/v1/admin/backup/run", s.adminBackupRun)
	rt.handle("POST /api/v1/admin/backup/check", s.adminBackupCheck)
}

// adminBackup answers GET /api/v1/admin/backup (SERVER_ADMIN).
func (s *Server) adminBackup(w http.ResponseWriter, r *http.Request) {
	st, running, progress := s.backups.state()
	local := localAdmin(r)
	body := map[string]any{
		"local":      local,
		"configured": st.Target != "",
		"schedule":   st.Schedule,
		"hour":       st.Hour,
		"weekday":    st.Weekday,
		"keep":       st.Keep,
		"running":    nil,
		"last":       st.Last,
		"last_check": st.LastCheck,
		"next_run":   nil,
	}
	if running != nil {
		body["running"] = map[string]any{"kind": running.Kind, "trigger": running.Trigger, "started_at": running.StartedAt, "progress": progress}
	}
	if next, ok := st.nextSlot(s.backups.now()); ok && st.Target != "" {
		body["next_run"] = next.UTC()
	}
	if local {
		body["target"] = st.Target
		body["target_state"] = targetState(st.Target)
		body["snapshots"] = []snapshotInfo{}
		if st.Target != "" {
			body["snapshots"] = listSnapshots(st.Target, 30)
		}
	}
	jsonReply(w, 200, body)
}

// adminBackupSettings answers PUT /api/v1/admin/backup/settings
// (SERVER_ADMIN on this Mac).
func (s *Server) adminBackupSettings(w http.ResponseWriter, r *http.Request) {
	if !localAdmin(r) {
		errorReply(w, 403, "local_only")
		return
	}
	var req struct {
		Target   *string `json:"target"`
		Register bool    `json:"register"`
		Schedule string  `json:"schedule"`
		Hour     int     `json:"hour"`
		Weekday  int     `json:"weekday"`
		Keep     int     `json:"keep"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	switch req.Schedule {
	case backupOff, backupDaily, backupWeekly:
	default:
		errorReply(w, 400, "invalid_request")
		return
	}
	if req.Hour < 0 || req.Hour > 23 || req.Weekday < 0 || req.Weekday > 6 || req.Keep < 0 || req.Keep > maxBackupKeep {
		errorReply(w, 400, "invalid_request")
		return
	}
	j := s.backups
	j.mu.Lock()
	defer j.mu.Unlock()
	j.load()
	target := j.settings.Target
	registered := false
	if req.Target != nil && *req.Target != target {
		p := strings.TrimSpace(*req.Target)
		if p != "" {
			code, reg, err := s.checkBackupTarget(p, req.Register)
			if code != "" {
				if err != nil {
					log.Printf("backup settings: target refused: %v", err)
				}
				status := 400
				if code == "target_not_registered" {
					status = 409
				}
				errorReply(w, status, code)
				return
			}
			p = filepath.Clean(p)
			registered = reg
		}
		if j.running != nil {
			errorReply(w, 409, "backup_running")
			return
		}
		target = p
	}
	if req.Schedule != backupOff && target == "" {
		errorReply(w, 409, "target_unset")
		return
	}
	id, _ := IdentityFrom(r.Context())
	if err := s.auditBackup(r.Context(), id.UserID, "server.backup_settings", map[string]any{
		"schedule": req.Schedule, "keep": req.Keep, "target_changed": target != j.settings.Target, "registered": registered}); err != nil {
		log.Printf("backup settings: audit: %v", err)
		errorReply(w, 500, "internal_error")
		return
	}
	j.settings.Target, j.settings.Schedule, j.settings.Hour, j.settings.Weekday, j.settings.Keep = target, req.Schedule, req.Hour, req.Weekday, req.Keep
	j.settings.SavedAt = j.now().UTC()
	if err := j.save(); err != nil {
		log.Printf("backup settings: cannot save: %v", err)
		errorReply(w, 500, "internal_error")
		return
	}
	jsonReply(w, 200, map[string]any{"target": target, "target_state": targetState(target), "registered": registered})
}

// checkBackupTarget validates a new target folder and registers it when
// asked. code is "" when it can be used.
func (s *Server) checkBackupTarget(p string, register bool) (code string, registered bool, err error) {
	if !filepath.IsAbs(p) {
		return "target_not_absolute", false, nil
	}
	p = filepath.Clean(p)
	fi, err := os.Stat(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "target_missing", false, nil
		}
		return "target_unavailable", false, err
	}
	if !fi.IsDir() {
		return "target_not_directory", false, nil
	}
	if s.vol != nil {
		a, errA := filepath.EvalSymlinks(p)
		b, errB := filepath.EvalSymlinks(s.vol.Root())
		if errA != nil || errB != nil {
			return "target_unavailable", false, errors.Join(errA, errB)
		}
		if pathsOverlap(a, b) {
			return "target_overlaps_storage", false, nil
		}
	}
	switch st := targetState(p); st {
	case "ok":
		return "", false, nil
	case "not_registered":
		if !register {
			return "target_not_registered", false, nil
		}
		if _, err := storage.InitBackupTarget(p); err != nil {
			return "target_not_writable", false, err
		}
		// It will hold password hashes and every photo: owner only.
		if err := os.Chmod(p, 0o700); err != nil { // #nosec G302 -- a directory: owner rwx only
			log.Printf("backup settings: could not restrict the backup folder to its owner: %v", err)
		}
		return "", true, nil
	default:
		return "target_unavailable", false, fmt.Errorf("backup target state %s", st)
	}
}

func pathsOverlap(a, b string) bool {
	within := func(p, dir string) bool {
		rel, err := filepath.Rel(dir, p)
		return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}
	return within(a, b) || within(b, a)
}

// adminBackupRun answers POST /api/v1/admin/backup/run (SERVER_ADMIN).
func (s *Server) adminBackupRun(w http.ResponseWriter, r *http.Request) {
	if !s.storageReady(w) {
		return
	}
	id, _ := IdentityFrom(r.Context())
	if st, running, _ := s.backups.state(); running != nil {
		errorReply(w, 409, "backup_running")
		return
	} else if st.Target == "" {
		errorReply(w, 409, "target_unset")
		return
	}
	if err := s.auditBackup(r.Context(), id.UserID, "server.backup_run", nil); err != nil {
		log.Printf("backup run: audit: %v", err)
		errorReply(w, 500, "internal_error")
		return
	}
	run, err := s.backups.start("backup", "manual", "")
	switch {
	case errors.Is(err, errBackupRunning):
		errorReply(w, 409, "backup_running")
	case errors.Is(err, errBackupUnset):
		errorReply(w, 409, "target_unset")
	case err != nil:
		errorReply(w, 500, "internal_error")
	default:
		jsonReply(w, 202, map[string]any{"kind": run.Kind, "started_at": run.StartedAt})
	}
}

// adminBackupCheck answers POST /api/v1/admin/backup/check (SERVER_ADMIN):
// verify one snapshot of the backup folder completely (every original
// hashed), changing nothing.
func (s *Server) adminBackupCheck(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Snapshot string `json:"snapshot"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if !snapshotIDPattern.MatchString(req.Snapshot) {
		errorReply(w, 400, "invalid_request")
		return
	}
	st, running, _ := s.backups.state()
	if running != nil {
		errorReply(w, 409, "backup_running")
		return
	}
	if st.Target == "" {
		errorReply(w, 409, "target_unset")
		return
	}
	dir := filepath.Join(st.Target, backup.SnapshotsDir, req.Snapshot)
	if fi, err := os.Lstat(filepath.Join(dir, backup.ManifestName)); err != nil || !fi.Mode().IsRegular() {
		errorReply(w, 404, "snapshot_not_found")
		return
	}
	id, _ := IdentityFrom(r.Context())
	if err := s.auditBackup(r.Context(), id.UserID, "server.backup_check", map[string]any{"snapshot": req.Snapshot}); err != nil {
		log.Printf("backup check: audit: %v", err)
		errorReply(w, 500, "internal_error")
		return
	}
	run, err := s.backups.start("check", "manual", dir)
	switch {
	case errors.Is(err, errBackupRunning):
		errorReply(w, 409, "backup_running")
	case err != nil:
		errorReply(w, 500, "internal_error")
	default:
		jsonReply(w, 202, map[string]any{"kind": run.Kind, "started_at": run.StartedAt})
	}
}

func (s *Server) auditBackup(ctx context.Context, actor, action string, details map[string]any) error {
	if s.auth == nil {
		return nil
	}
	tx, err := s.auth.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := audit.Record(ctx, tx, audit.Entry{ActorUserID: actor, Action: action, TargetType: "server", TargetID: "backup",
		Result: audit.Allowed, Details: details}); err != nil {
		return err
	}
	return tx.Commit()
}
