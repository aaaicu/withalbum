package blobstore

import (
	"errors"
	"fmt"
	"os/exec"
	"time"
)

// The memory of a preview or playback tool (M129). The tools decode files
// that people upload, so a small crafted file could make one of them take
// all of the computer's memory. Go cannot give a child a hard limit without
// cgo or a shell (and macOS does not enforce RLIMIT_AS), so the server
// looks at the tool's memory while it runs and kills it over the limit.
// Between two looks a tool can go somewhat past it; in Docker the
// container's own limit (mem_limit) stays the hard one.

const (
	// maxToolMemory is far above what a 48 MP photo or a 4K HDR video
	// needs, and leaves a small home server usable.
	maxToolMemory = 3 << 30
	// minToolMemory: below this ordinary photos would fail.
	minToolMemory  = 512 << 20
	toolMemoryPoll = 100 * time.Millisecond
)

// errToolMemory: the tool was killed for its memory.
var errToolMemory = errors.New("the tool used too much memory")

// toolMemoryLimit is the limit on this computer: half of its memory, or
// 60% of the container's limit so that the server itself survives, and at
// most maxToolMemory.
func toolMemoryLimit() uint64 {
	limit := uint64(maxToolMemory)
	if total := systemMemory(); total > 0 {
		limit = min(limit, total/2)
	}
	if c := containerMemory(); c > 0 {
		limit = min(limit, c/10*6)
	}
	return max(limit, minToolMemory)
}

// runGuarded starts cmd, calls started with its process ID and waits for
// it. A tool that holds more than limit bytes is killed (with its process
// group, cmd.Cancel) and the error is errToolMemory.
func runGuarded(cmd *exec.Cmd, limit uint64, started func(pid int)) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	pid := cmd.Process.Pid
	if started != nil {
		started(pid)
	}
	exited, over := make(chan struct{}), make(chan uint64, 1)
	go func() {
		defer close(over)
		t := time.NewTicker(toolMemoryPoll)
		defer t.Stop()
		for {
			select {
			case <-exited:
				return
			case <-t.C:
			}
			used, ok := processMemory(pid)
			if !ok || used <= limit {
				continue
			}
			select {
			case <-exited: // gone in the meantime: the ID may be another process's
				return
			default:
			}
			if cmd.Cancel == nil || cmd.Cancel() != nil {
				_ = cmd.Process.Kill()
			}
			over <- used
			return
		}
	}()
	err := cmd.Wait()
	close(exited)
	if used, killed := <-over; killed {
		return fmt.Errorf("%w (%d MiB, limit %d MiB)", errToolMemory, used>>20, limit>>20)
	}
	return err
}
