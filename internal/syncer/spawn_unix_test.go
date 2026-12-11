//go:build unix

package syncer

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestSpawnDetachedReapsChild verifies that a long-lived parent reaps detached
// children instead of leaving `<defunct>` zombies behind.
func TestSpawnDetachedReapsChild(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "child.pid")
	if err := spawnDetached("/bin/sh", []string{"-c", "echo $$ > " + pidFile}, os.Environ(), dir); err != nil {
		t.Fatalf("spawnDetached: %v", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	var pid int
	for time.Now().Before(deadline) {
		raw, err := os.ReadFile(pidFile)
		if err == nil {
			if parsed, convErr := strconv.Atoi(strings.TrimSpace(string(raw))); convErr == nil && parsed > 0 {
				pid = parsed
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if pid == 0 {
		t.Fatalf("child did not write pid file %s within timeout", pidFile)
	}

	for time.Now().Before(deadline) {
		err := syscall.Kill(pid, 0)
		if err == syscall.ESRCH {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("child pid %d was still in process table (possible zombie) after timeout", pid)
}
