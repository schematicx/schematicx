//go:build linux

package worktree

import (
	"context"
	"log/slog"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/process"
)

// heldCloneWithSleep makes a clone with a worktree whose lock the test holds and a sleep working inside the worktree.
// It returns the worktree, the lock's release and a channel closed when the sleep has exited, after which status holds
// how it ended.
func heldCloneWithSleep(t *testing.T) (clone, worktreeDir string, release func(), exited <-chan struct{}, status *syscall.WaitStatus) {
	t.Helper()
	ctx := t.Context()
	clone = cloneWithCommit(t)
	worktreeDir = filepath.Join(t.TempDir(), "G-4")
	if out, err := Git(ctx, clone, "worktree", "add", "--quiet", "-b", "schematicx/G-4-work", worktreeDir); err != nil {
		t.Fatalf("git worktree add: %v\n%s", err, out)
	}
	release = holdClone(t, clone)
	sleep := exec.CommandContext(context.WithoutCancel(ctx), "sleep", "300")
	sleep.Dir = worktreeDir
	if err := sleep.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	status = new(syscall.WaitStatus)
	go func() {
		_ = sleep.Wait()
		if ws, ok := sleep.ProcessState.Sys().(syscall.WaitStatus); ok {
			*status = ws
		}
		close(done)
	}()
	t.Cleanup(func() {
		_ = sleep.Process.Kill()
		<-done
	})
	return clone, worktreeDir, release, done, status
}

// assertKilledOnlyAfterRelease fails when cleanup ends or the sleep exits while the clone's lock is held, then releases
// the lock and expects cleanup to end and the sleep to be killed by SIGKILL within a few seconds.
func assertKilledOnlyAfterRelease(
	t *testing.T, cleanupDone, exited <-chan struct{}, status *syscall.WaitStatus, release func(),
) {
	t.Helper()
	select {
	case <-cleanupDone:
		t.Fatal("cleanup ended while another run held the clone's lock, want it to wait")
	case <-exited:
		t.Fatal("the sleep in the worktree was killed while another run held the clone's lock")
	case <-time.After(300 * time.Millisecond):
	}
	release()
	afterRelease := time.After(10 * time.Second)
	select {
	case <-cleanupDone:
	case <-afterRelease:
		t.Fatal("cleanup did not end after the clone's lock was released")
	}
	select {
	case <-exited:
	case <-afterRelease:
		t.Fatal("the sleep in the worktree still runs after cleanup")
	}
	if !status.Signaled() || status.Signal() != syscall.SIGKILL {
		t.Errorf("the sleep ended with %v, want it killed by SIGKILL", *status)
	}
}

func TestUnderCloneLock_WaitsForTheClonesLockBeforeKilling(t *testing.T) {
	t.Parallel()

	// Given a sleep in a run's kept worktree, in a clone whose git calls a spawn holds
	clone, worktreeDir, release, exited, status := heldCloneWithSleep(t)
	log := slog.New(slog.DiscardHandler)

	// When the run's processes are killed under the clone's lock
	done := make(chan struct{})
	go func() {
		_ = UnderCloneLock(t.Context(), clone, time.Minute, func() { process.KillProcessesIn(worktreeDir, log) })
		close(done)
	}()

	// Then the sleep is killed only once the spawn releases the clone's lock
	assertKilledOnlyAfterRelease(t, done, exited, status, release)
}

func TestRemove_UnderCloneLockWaitsForTheClonesLockBeforeKilling(t *testing.T) {
	t.Parallel()

	// Given a sleep in a run's worktree, in a clone whose git calls a spawn holds
	clone, worktreeDir, release, exited, status := heldCloneWithSleep(t)
	limit := time.Minute
	log := slog.New(slog.DiscardHandler)

	// When the run's worktree is removed under the clone's lock
	done := make(chan struct{})
	go func() {
		_ = UnderCloneLock(t.Context(), clone, limit, func() { _ = Remove(t.Context(), clone, worktreeDir, limit, log) })
		close(done)
	}()

	// Then the sleep is killed only once the spawn releases the clone's lock
	assertKilledOnlyAfterRelease(t, done, exited, status, release)
}
