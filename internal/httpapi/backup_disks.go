package httpapi

import (
	"net/http"
	"os"
	"path/filepath"
	"runtime"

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

// listBackupDisks lists the system disk (home folder) and every mounted
// disk, each once (by device number).
func (s *Server) listBackupDisks() []backupDisk {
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
	if !localAdmin(r) {
		errorReply(w, 403, "local_only")
		return
	}
	jsonReply(w, 200, map[string]any{"disks": s.listBackupDisks(), "folder_name": BackupFolderName})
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
		if d.System {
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
