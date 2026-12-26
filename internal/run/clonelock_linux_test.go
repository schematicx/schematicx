//go:build linux

package run

import (
	"context"
	"log/slog"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// heldCloneWithSleep makes a clone with a worktree whose lock the test holds and a sleep working inside the worktree.
// It returns the worktree, the lock's release and a channel closed when the sleep has exited.
func heldCloneWithSleep(t *testing.T) (clone, worktree string, release func(), exited <-chan struct{}) {
	t.Helper()
	ctx := t.Context()
	clone = t.TempDir()
	worktree = filepath.Join(t.TempDir(), "G-4")
	for _, args := range [][]string{
		{"init", "--quiet"},
		{"-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "--quiet", "--allow-empty", "-m", "init"},
		{"worktree", "add", "--quiet", "-b", "schematicx/G-4-work", worktree},
	} {
		if out, err := git(ctx, clone, args...); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	held, _ := cloneLocks.LoadOrStore(clone, make(chan struct{}, 1))
	lock, ok := held.(chan struct{})
	if !ok {
		t.Fatalf("cloneLocks holds %T, want chan struct{}", held)
	}
	lock <- struct{}{}
	released := false
	release = func() {
		if !released {
			released = true
			<-lock
		}
	}
	t.Cleanup(release)
	sleep := exec.CommandContext(context.WithoutCancel(ctx), "sleep", "300")
	sleep.Dir = worktree
	if err := sleep.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		_ = sleep.Wait()
		close(done)
	}()
	t.Cleanup(func() {
		_ = sleep.Process.Kill()
		<-done
	})
	return clone, worktree, release, done
}

// assertKilledOnlyAfterRelease fails when cleanup ends or the sleep exits while the clone's lock is held, then releases
// the lock and expects both.
func assertKilledOnlyAfterRelease(t *testing.T, cleanupDone, exited <-chan struct{}, release func()) {
	t.Helper()
	select {
	case <-cleanupDone:
		t.Fatal("cleanup ended while another run held the clone's lock, want it to wait")
	case <-exited:
		t.Fatal("the sleep in the worktree was killed while another run held the clone's lock")
	case <-time.After(300 * time.Millisecond):
	}
	release()
	<-cleanupDone
	select {
	case <-exited:
	case <-t.Context().Done():
		t.Fatal("the sleep in the worktree still runs after cleanup")
	}
}

func TestKillRunProcesses_WaitsForTheClonesLockBeforeKilling(t *testing.T) {
	t.Parallel()

	// Given a sleep in a run's kept worktree, in a clone whose git calls a spawn holds
	clone, worktree, release, exited := heldCloneWithSleep(t)
	r := &Runner{WorktreeRemoveLimit: time.Minute}

	// When the run's processes are killed
	done := make(chan struct{})
	go func() {
		r.killRunProcesses(t.Context(), clone, worktree, slog.New(slog.DiscardHandler))
		close(done)
	}()

	// Then the sleep is killed only once the spawn releases the clone's lock
	assertKilledOnlyAfterRelease(t, done, exited, release)
}

func TestRemoveRunWorktree_WaitsForTheClonesLockBeforeKilling(t *testing.T) {
	t.Parallel()

	// Given a sleep in a run's worktree, in a clone whose git calls a spawn holds
	clone, worktree, release, exited := heldCloneWithSleep(t)
	r := &Runner{WorktreeRemoveLimit: time.Minute}

	// When the run's worktree is removed
	done := make(chan struct{})
	go func() {
		r.removeRunWorktree(t.Context(), clone, worktree, slog.New(slog.DiscardHandler))
		close(done)
	}()

	// Then the sleep is killed only once the spawn releases the clone's lock
	assertKilledOnlyAfterRelease(t, done, exited, release)
}
