//go:build linux

package process

import (
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestKillProcessesIn_LeavesTheProcessesOfTheFolderASymlinkAtDirPointsTo(t *testing.T) {
	t.Parallel()

	// Given a sleep working in G-2, and G-1 a symbolic link to G-2
	root := t.TempDir()
	target := filepath.Join(root, "G-2")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "G-1")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	sleep := exec.CommandContext(t.Context(), "sleep", "300")
	sleep.Dir = target
	if err := sleep.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = sleep.Process.Kill()
		_ = sleep.Wait()
	})

	// When killing the processes in G-1
	KillProcessesIn(link, slog.New(slog.NewTextHandler(io.Discard, nil)))

	// Then the sleep in G-2 is still running
	stat, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(sleep.Process.Pid), "stat"))
	if err != nil {
		t.Fatalf("read stat of the sleep: %v", err)
	}
	if state := strings.Fields(string(stat[strings.LastIndexByte(string(stat), ')')+1:])); state[0] == "Z" {
		t.Errorf("the sleep in G-2 was killed, want it running")
	}
}
