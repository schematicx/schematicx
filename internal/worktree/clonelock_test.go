package worktree

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

var errTestLimit = errors.New("the test's time limit passed")

// cloneWithCommit makes a git clone in a temporary folder holding one empty commit.
func cloneWithCommit(t *testing.T) string {
	t.Helper()
	clone := t.TempDir()
	for _, args := range [][]string{
		{"init", "--quiet"},
		{"-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "--quiet", "--allow-empty", "-m", "init"},
	} {
		if out, err := Git(t.Context(), clone, args...); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return clone
}

// holdClone takes clone's lock as another run would and returns its release; the test's cleanup releases it too.
func holdClone(t *testing.T, clone string) func() {
	t.Helper()
	unlock, err := LockClone(t.Context(), clone)
	if err != nil {
		t.Fatalf("lock clone: %v", err)
	}
	released := false
	release := func() {
		if !released {
			released = true
			unlock()
		}
	}
	t.Cleanup(release)
	return release
}

func TestAdd_GivesUpAtItsTimeLimitWhileAnotherRunHoldsTheClone(t *testing.T) {
	t.Parallel()

	// Given a clone whose git calls another run holds, and a run whose time limit has passed
	clone := cloneWithCommit(t)
	holdClone(t, clone)
	ctx, cancel := context.WithTimeoutCause(t.Context(), 0, errTestLimit)
	defer cancel()

	// When the run adds its worktree
	noOrigin := func(context.Context, string) (string, error) { return "", nil }
	_, err := Add(ctx, clone, "schematicx/G-2-another", filepath.Join(t.TempDir(), "G-2"), false, noOrigin, noOrigin)

	// Then it gives up waiting, saying the clone was busy and the time limit passed
	if !errors.Is(err, ErrCloneBusy) || !errors.Is(err, errTestLimit) {
		t.Errorf("Add error = %v, want ErrCloneBusy and the time limit", err)
	}
}
