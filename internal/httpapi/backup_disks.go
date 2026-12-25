package httpapi

import (
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/aaaicu/withalbum/internal/storage"
)

// BackupFolderName is the folder the dashboard creates on a chosen backup
// disk (2026-12-07, M104), directly under the disk's mount point and only
// when the administrator picks that disk.
const BackupFolderName = "WithAlbum Backup"

// backupDisk is one candidate backup disk (this Mac only: it has paths).
type backupDisk struct {
	Name       string  `json:"name"`
	Path       string  `json:"path"`   // the mount point (or the home folder for the system disk)
	Folder     string  `json:"folder"` // the backup folder the dashboard would use
	System     bool    `json:"system"`
	SameDisk   bool    `json:"same_disk"` // the photo library is on this disk
	FreeBytes  *uint64 `json:"free_bytes"`
	TotalBytes *uint64 `json:"total_bytes"`
	HasFolder  bool    `json:"has_folder"`
	Registered bool    `json:"registered"`
}

// mountsDirs are the directories whose entries are disks.
func mountsDirs() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{"/Volumes"}
	case "linux":
		dirs := []string{"/mnt", "/media"}
		if u := os.Getenv("USER"); u != "" {
			dirs = append(dirs, filepath.Join("/media", u), filepath.Join("/run/media", u))
		}
		return dirs
	}
	return nil
}

// systemVolume names macOS mounts under /Volumes that are part of the
// system, never a backup disk.
var systemVolume = map[string]bool{"Recovery": true, "Preboot": true, "VM": true, "Update": true,
	"xarts": true, "iSCPreboot": true, "Hardware": true, "Data": true}

// nearlyEqual: within 1% (free space moves while the two are read).
func nearlyEqual(a, b uint64) bool {
	d := a - b
	if b > a {
		d = b - a
	}
	return d <= max(a, b)/100
}

// diskChoice reports whether the caller may list backup disks and choose
// one (M113): on this computer (localAdmin), or, for a server in a
// container whose host disks are mounted, an administrator on the home
// network (the route policy already required SERVER_ADMIN). In a
// container no request is ever local — it always comes through the
// forwarding container — so without this the choice was impossible. Only
// disk names under the mount are shown and only a listed disk can be
// chosen; typing a path stays local only.
func (s *Server) diskChoice(r *http.Request) bool {
	return localAdmin(r) || s.mountedDisks() && RouteFrom(r.Context()) == RouteDirect
}

// MountedDisk (M129) is the one disk of the host mounted in the container
// for backups: Name is what the dashboard shows, Path where it is mounted.
type MountedDisk struct{ Name, Path string }

// mountedDisks: a server in a container with a place for the host's disks.
func (s *Server) mountedDisks() bool { return s.hostDisks != "" || s.backupDisk.Path != "" }

// mountedDiskName names the host disk that holds path, "" when none does.
func (s *Server) mountedDiskName(path string) string {
	within := func(base string) (string, bool) {
		if base == "" {
			return "", false
		}
		if b, err := filepath.EvalSymlinks(base); err == nil {
			base = b // the target is stored resolved
		}
		rel, err := filepath.Rel(base, path)
		return filepath.ToSlash(rel), err == nil && rel != ".." && !strings.HasPrefix(rel, "../")
	}
	if _, ok := within(s.backupDisk.Path); ok {
		return s.backupDisk.Name
	}
	if rel, ok := within(s.hostDisks); ok && rel != "." {
		return strings.SplitN(rel, "/", 2)[0]
	}
	return ""
}

// listHostDisks (M113) lists the host's disks mounted in the container: the
// one backup disk (M129, s.backupDisk) and the directories of s.hostDisks,
// never a symlink (macOS keeps the system disk there as a link to /, which
// in the container is the container itself) or a read-only disk. The photo
// library's disk is marked by size (device numbers are not reliable
// through the container's file sharing).
func (s *Server) listHostDisks() []backupDisk {
	disks, _ := s.listHostDisksWhy()
	return disks
}

// listHostDisksWhy is listHostDisks with a note for each entry left out
// (2026-12-08: an empty list said nothing about why).
func (s *Server) listHostDisksWhy() ([]backupDisk, []string) {
	var notes []string
	var libFS storage.FSInfo
	if s.vol != nil {
		libFS, _ = storage.StatFS(s.vol.Root())
	}
	var out []backupDisk
	add := func(name, path string) {
		d := backupDisk{Name: name, Path: path, Folder: filepath.Join(path, BackupFolderName)}
		if fs, err := storage.StatFS(path); err == nil && fs.Known {
			if fs.ReadOnly {
				notes = append(notes, name+": 쓸 수 없는 디스크예요(읽기 전용 — 예: NTFS 형식). 디스크 유틸리티에서 APFS나 exFAT로 포맷한 디스크를 쓰세요.")
				return
			}
			d.FreeBytes, d.TotalBytes = optBytes(true, fs.FreeBytes), optBytes(true, fs.TotalBytes)
			if libFS.Known && fs.TotalBytes == libFS.TotalBytes && nearlyEqual(fs.FreeBytes, libFS.FreeBytes) {
				d.SameDisk = true
			}
		}
		if fi, err := os.Stat(d.Folder); err == nil && fi.IsDir() {
			d.HasFolder = true
			d.Registered = targetState(d.Folder) == "ok"
		}
		out = append(out, d)
	}
	if p := s.backupDisk.Path; p != "" {
		if fi, err := os.Stat(p); err == nil && fi.IsDir() {
			add(s.backupDisk.Name, p)
		} else {
			notes = append(notes, s.backupDisk.Name+": 연결돼 있지 않아요. 디스크를 꽂고 서버를 다시 시작하세요.")
		}
	}
	if s.hostDisks == "" {
		return out, notes
	}
	entries, err := os.ReadDir(s.hostDisks)
	if err != nil {
		log.Printf("backup disks: read %s: %v", s.hostDisks, err)
		return out, append(notes, "서버 컨테이너에서 외장 디스크 목록을 읽지 못했어요("+err.Error()+").")
	}
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "com.apple.") || systemVolume[name] {
			continue
		}
		path := filepath.Join(s.hostDisks, name)
		fi, err := os.Lstat(path)
		if err != nil || !fi.IsDir() {
			if err == nil && fi.Mode()&os.ModeSymlink != 0 {
				notes = append(notes, name+": 이 컴퓨터의 내장 디스크예요. Docker에서는 내장 디스크를 백업 디스크로 고를 수 없어요.")
			}
			continue // a symlink (the system disk), a file
		}
		add(name, path)
	}
	log.Printf("backup disks: %d usable (%d entries under %s)", len(out), len(entries), s.hostDisks)
	return out, notes
}

// listBackupDisks lists the system disk (home folder) and every mounted
// disk, each once (by device number). In a container: the host's disks
// (listHostDisks).
func (s *Server) listBackupDisks() []backupDisk {
	if s.mountedDisks() {
		return s.listHostDisks()
	}
	var libDev uint64
	libOK := false
	var libFS storage.FSInfo
	if s.vol != nil {
		libDev, libOK, _ = storage.DeviceOf(s.vol.Root())
		libFS, _ = storage.StatFS(s.vol.Root())
	}
	seen := map[uint64]bool{}
	var out []backupDisk
	add := func(name, path string, system bool) {
		dev, ok, err := storage.DeviceOf(path)
		if err != nil || !ok || seen[dev] {
			return
		}
		seen[dev] = true
		d := backupDisk{Name: name, Path: path, Folder: filepath.Join(path, BackupFolderName), System: system, SameDisk: libOK && dev == libDev}
		if fs, err := storage.StatFS(path); err == nil && fs.Known {
			if fs.ReadOnly && !system {
				return // cannot hold a backup (a disk image, a recovery volume)
			}
			d.FreeBytes, d.TotalBytes = optBytes(true, fs.FreeBytes), optBytes(true, fs.TotalBytes)
			// APFS volumes of one container (and btrfs subvolumes) have
			// their own device numbers but share the space: the same size
			// and nearly the same free space means the same physical disk.
			if libFS.Known && fs.TotalBytes == libFS.TotalBytes && nearlyEqual(fs.FreeBytes, libFS.FreeBytes) {
				d.SameDisk = true
			}
		}
		if fi, err := os.Stat(d.Folder); err == nil && fi.IsDir() {
			d.HasFolder = true
			d.Registered = targetState(d.Folder) == "ok"
		}
		out = append(out, d)
	}
	if home, err := os.UserHomeDir(); err == nil {
		add("이 컴퓨터 (시스템 디스크)", home, true)
	}
	for _, dir := range mountsDirs() {
		mounts, err := storage.ListMounts(dir)
		if err != nil {
			continue
		}
		for _, m := range mounts {
			if m.Mounted && !systemVolume[m.Name] {
				add(m.Name, m.Path, false)
			}
		}
	}
	return out
}

// adminBackupDisks answers GET /api/v1/admin/backup/disks (SERVER_ADMIN on
// this computer): where a backup could go, with free space and whether the
// photo library is on the same disk.
func (s *Server) adminBackupDisks(w http.ResponseWriter, r *http.Request) {
	if !s.diskChoice(r) {
		errorReply(w, 403, "local_only")
		return
	}
	body := map[string]any{"disks": s.listBackupDisks(), "folder_name": BackupFolderName}
	if s.mountedDisks() {
		disks, notes := s.listHostDisksWhy()
		body["disks"], body["notes"] = disks, notes
		if disks == nil {
			body["disks"] = []backupDisk{}
		}
	}
	jsonReply(w, 200, body)
}

// backupFolderOn creates (or reuses) the backup folder on disk, which must
// be one of listBackupDisks: a mount point re-checked right before
// creating, or the home folder on the system disk.
func (s *Server) backupFolderOn(disk string) (string, string) {
	for _, d := range s.listBackupDisks() {
		if d.Path != disk {
			continue
		}
		var p string
		var err error
		if d.System || s.mountedDisks() {
			// A host disk is a folder of the container's mount, not a
			// mount point here; it was just listed, so the disk is there.
			p, err = storage.MkdirOne(d.Path, BackupFolderName)
		} else {
			p, err = storage.MkdirOnMount(d.Path, BackupFolderName)
		}
		if err != nil {
			return "", "target_not_writable"
		}
		return p, ""
	}
	return "", "disk_not_found"
}
