//go:build linux

package run_test

import (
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

	// When the runner recovers
	if err := f.runner.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	// Then the sleep has exited and the folder is gone
	select {
	case <-exited:
	case <-time.After(10 * time.Second):
		t.Error("the sleep in the leftover folder still runs, want it stopped")
	}
	assertGone(t, dir)
}
