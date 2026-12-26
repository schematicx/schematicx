//go:build linux

package run_test

import (
	"os"
	"os/exec"
	"path/filepath"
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
	exited := make(chan struct{})
	go func() {
		_ = sleep.Wait()
		close(exited)
	}()
	t.Cleanup(func() {
		_ = sleep.Process.Kill()
		<-exited
	})
	f.runner.BeforeTmpRemovalOf("7", func() {
		select {
		case <-exited:
		case <-time.After(10 * time.Second):
			t.Error("the folder is removed while its sleep still runs, want the sleep stopped first")
		}
	})

	// When the runner recovers
	if err := f.runner.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	// Then the sleep exited before the folder was removed, and the folder is gone
	select {
	case <-exited:
	case <-time.After(10 * time.Second):
		t.Error("the sleep in the leftover folder still runs, want it stopped")
	}
	assertGone(t, dir)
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
	f.runner.BeforeTmpRemovalOf("1", func() {
		if err := os.Rename(tmp, tmp+".old"); err != nil {
			t.Error(err)
		}
		if err := os.Symlink(outside, tmp); err != nil {
			t.Error(err)
		}
	})

	// When the runner recovers
	if err := f.runner.Recover(t.Context()); err != nil {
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
