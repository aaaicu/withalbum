package blobstore

import (
	"encoding/binary"
	"syscall"
	"unsafe"
)

// proc_info(2), used by libproc's proc_pid_rusage.
const (
	procInfoCallPidRusage = 9 // PROC_INFO_CALL_PIDRUSAGE
	rusageInfoV0          = 0 // RUSAGE_INFO_V0
	// struct rusage_info_v0: a 16-byte UUID and ten uint64s; the eighth is
	// ri_phys_footprint, what Activity Monitor shows as "Memory" (it counts
	// compressed and swapped memory, which the resident size leaves out).
	rusageInfoV0Size = 16 + 10*8
	physFootprintAt  = 16 + 7*8
)

// processMemory is the physical footprint of pid in bytes.
func processMemory(pid int) (uint64, bool) {
	var buf [rusageInfoV0Size]byte
	// #nosec G103 -- proc_info(2) fills the buffer, alive for the call
	_, _, errno := syscall.Syscall6(syscall.SYS_PROC_INFO, procInfoCallPidRusage, uintptr(pid), rusageInfoV0, 0,
		uintptr(unsafe.Pointer(&buf[0])), 0)
	if errno != 0 {
		return 0, false
	}
	return binary.LittleEndian.Uint64(buf[physFootprintAt:]), true
}

// systemMemory: every Mac this server supports has at least 8 GB, so the
// fixed limit applies.
func systemMemory() uint64 { return 0 }

// containerMemory: the server runs directly on macOS.
func containerMemory() uint64 { return 0 }
