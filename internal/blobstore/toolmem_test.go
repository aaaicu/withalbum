package blobstore

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// TestToolMemoryLimit (M129): a tool that keeps taking memory is killed; an
// ordinary one is not.
func TestToolMemoryLimit(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("memory of another process is not known here")
	}
	run := func(mode string, limit uint64) (time.Duration, error) {
		out := filepath.Join(t.TempDir(), "out.jpg")
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestFakeConverter$", "--", mode, "src", out)
		isolateProcess(cmd)
		var pid int
		start := time.Now()
		err := runGuarded(cmd, limit, func(p int) { pid = p })
		if pid == 0 {
			t.Error("started was not called")
		}
		return time.Since(start), err
	}
	took, err := run("hog", 256<<20)
	if !errors.Is(err, errToolMemory) {
		t.Fatalf("hog: %v", err)
	}
	if took > 8*time.Second {
		t.Fatalf("hog ran for %s", took)
	}
	if _, err := run("jpeg", 1<<30); err != nil {
		t.Fatalf("ordinary tool: %v", err)
	}
	var exit *exec.ExitError
	if _, err := run("fail", 1<<30); !errors.As(err, &exit) || exit.ExitCode() != 3 {
		t.Fatalf("the tool's own failure is lost: %v", err)
	}
}

func TestProcessMemory(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("memory of another process is not known here")
	}
	keep := make([]byte, 64<<20)
	for i := range keep {
		keep[i] = byte(i)
	}
	n, ok := processMemory(os.Getpid())
	runtime.KeepAlive(keep)
	if !ok || n < 64<<20 || n > 64<<30 {
		t.Fatalf("this process: %d bytes, %v", n, ok)
	}
	if _, ok := processMemory(1 << 30); ok {
		t.Fatal("a process that does not exist has memory")
	}
	if l := toolMemoryLimit(); l < minToolMemory || l > maxToolMemory {
		t.Fatalf("limit %d", l)
	}
}
