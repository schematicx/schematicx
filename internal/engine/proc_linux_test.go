//go:build linux

package engine_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// startDetachedSleepScript is a fake claude script line that starts a sleep in its own session with its cwd in dir,
// writes the sleep's pid to pidFile and waits for that file before going on.
func startDetachedSleepScript(dir, pidFile string) string {
	return "(cd '" + dir + "' && setsid sh -c 'echo $$ > \"$0\"; exec sleep 300' '" + pidFile + "' >/dev/null 2>&1 &)\n" +
		"while [ ! -s '" + pidFile + "' ]; do sleep 0.01; done"
}

// readPid reads the pid in pidFile and kills it when the test ends.
func readPid(t *testing.T, pidFile string) int {
	t.Helper()
	data, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("read pid file: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatalf("parse pid %q: %v", data, err)
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	return pid
}

// running reports whether pid exists and is not a zombie.
func running(t *testing.T, pid int) bool {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if errors.Is(err, fs.ErrNotExist) {
		return false
	}
	if err != nil {
		t.Fatalf("read stat of %d: %v", pid, err)
	}
	fields := strings.Fields(string(data[strings.LastIndexByte(string(data), ')')+1:]))
	return len(fields) > 0 && fields[0] != "Z"
}

func waitUntilGone(t *testing.T, pid int) bool {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if !running(t, pid) {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

func TestRunOnce_StopsAProcessInTheWorktreeThatLeftTheAgentsGroup(t *testing.T) {
	t.Parallel()

	// Given a claude that starts a sleep in its own session working in G-1's worktree, then finishes
	f := newFixture(t, "")
	worktree := filepath.Join(f.home, "worktrees", "G-1")
	pidFile := filepath.Join(t.TempDir(), "pid")
	fakeClaude(t, f.engine, startDetachedSleepScript(worktree, pidFile))

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the sleep is gone and the worktree folder with it
	pid := readPid(t, pidFile)
	if !waitUntilGone(t, pid) {
		t.Errorf("process %d in the worktree is still running after the run", pid)
	}
	if _, err := os.Stat(worktree); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat worktree = %v, want it gone", err)
	}
}

func TestRunOnce_LeavesAProcessInAFolderThatOnlySharesTheWorktreesNamePrefix(t *testing.T) {
	t.Parallel()

	// Given a claude that starts a sleep in its own session working in worktrees/G-10, beside G-1's worktree
	f := newFixture(t, "")
	sibling := filepath.Join(f.home, "worktrees", "G-10")
	if err := os.MkdirAll(sibling, 0o755); err != nil {
		t.Fatal(err)
	}
	pidFile := filepath.Join(t.TempDir(), "pid")
	fakeClaude(t, f.engine, startDetachedSleepScript(sibling, pidFile))

	// When the engine runs once and removes G-1's worktree
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the sleep in G-10 is still running
	pid := readPid(t, pidFile)
	if !running(t, pid) {
		t.Errorf("process %d in %s was stopped, want it running", pid, sibling)
	}
}

func TestRunOnce_StopsAProcessInAWritingSpawnsCheckoutThatKeepsItsEdits(t *testing.T) {
	t.Parallel()

	// Given G-1 at build, which spawns an implement agent that leaves label.txt uncommitted and starts a sleep in its
	// own session working in its checkout
	f := newFixture(t, "")
	withWritingSpawns(t, f)
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "pid")
	writingSpawnClaude(t, f.engine, dir, "echo Save > label.txt\npwd > '"+dir+"/checkout'\n"+
		startDetachedSleepScript(".", pidFile)+"\nfinish_ok")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the sleep is gone and the checkout still holds label.txt
	pid := readPid(t, pidFile)
	if !waitUntilGone(t, pid) {
		t.Errorf("process %d in the spawn's checkout is still running after the run", pid)
	}
	if content, err := os.ReadFile(filepath.Join(readNote(t, dir, "checkout"), "label.txt")); err != nil ||
		string(content) != "Save\n" {
		t.Errorf("label.txt in the spawn's checkout = %q, %v; want Save kept", content, err)
	}
}
