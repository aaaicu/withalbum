//go:build !linux && !darwin

package blobstore

// processMemory is unknown here: the tools run without a memory limit.
func processMemory(pid int) (uint64, bool) { return 0, false }

func systemMemory() uint64 { return 0 }

func containerMemory() uint64 { return 0 }
