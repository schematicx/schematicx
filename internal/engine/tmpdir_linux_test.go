//go:build linux

package engine_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestRecover_StopsAProcessLeftWorkingInALeftoverTmpFolder(t *testing.T) {
	// Given a sleep left working in a folder under <home>/tmp, as after a crash
	f := newFixture(t, "")
	dir := filepath.Join(f.home, "tmp", "7")
	mustWrite(t, filepath.Join(dir, "big"), "data")
	sleep := exec.CommandContext(t.Context(), "sleep", "300")
	sleep.Dir = dir
	if err := sleep.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = sleep.Process.Kill()
		_ = sleep.Wait()
	})
	// Nothing reaps the sleep before Recover returns, so a killed sleep shows as a zombie at the hook.
	stateAtRemoval := ""
	beforeTmpRemovalOf(t, f.engine, "7", func() {
		stateAtRemoval = processState(t, sleep.Process.Pid)
	})

	// When the engine recovers and its clean-ups have been tried
	if err := f.engine.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	f.engine.WaitForCleanups()

	// Then the sleep had exited when the folder was removed, and the folder is gone
	if stateAtRemoval != "Z" {
		t.Errorf("sleep's state when its folder is removed = %q, want Z (exited)", stateAtRemoval)
	}
	assertGone(t, dir)
}

// processState is the state letter of pid in /proc/<pid>/stat: R or S while it runs, Z once it has exited.
func processState(t *testing.T, pid int) string {
	t.Helper()
	stat, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		t.Fatalf("read the state of %d: %v", pid, err)
	}
	fields := strings.Fields(string(stat[strings.LastIndexByte(string(stat), ')')+1:]))
	if len(fields) == 0 {
		t.Fatalf("the state of %d is missing from %q", pid, stat)
	}
	return fields[0]
}

func TestRecover_LeavesAProcessOutsideHomeWhenHomesTmpIsSwappedForALinkBetweenEntries(t *testing.T) {
	// Given folders 1 and 2 left under <home>/tmp, a sleep working in an outside folder 2, and <home>/tmp swapped for
	// a link to the outside folder just before 1 is removed
	f := newFixture(t, "")
	tmp := filepath.Join(f.home, "tmp")
	mustWrite(t, filepath.Join(tmp, "1", "file"), "one")
	mustWrite(t, filepath.Join(tmp, "2", "file"), "two")
	outside := t.TempDir()
	mustWrite(t, filepath.Join(outside, "2", "keep"), "keep")
	sleep := exec.CommandContext(t.Context(), "sleep", "300")
	sleep.Dir = filepath.Join(outside, "2")
	if err := sleep.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() {
		_ = sleep.Wait()
		close(exited)
	}()
	t.Cleanup(func() {
		_ = sleep.Process.Kill()
		<-exited
	})
	beforeTmpRemovalOf(t, f.engine, "1", func() {
		if err := os.Rename(tmp, tmp+".old"); err != nil {
			t.Error(err)
		}
		if err := os.Symlink(outside, tmp); err != nil {
			t.Error(err)
		}
	})

	// When the engine recovers
	if err := f.engine.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	// Then the outside sleep still runs and the outside folder keeps its file
	select {
	case <-exited:
		t.Error("the sleep in the outside folder exited, want it left running")
	case <-time.After(time.Second):
	}
	assertContent(t, filepath.Join(outside, "2", "keep"), "keep")
}
