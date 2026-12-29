package gitremote_test

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/gitremote"
)

func TestFetch_BringsOriginsNewCommitIntoTheRemoteTrackingBranch(t *testing.T) {
	t.Parallel()

	// Given a clone, and a commit pushed to origin's main from another clone
	clone, origin := cloneWithOrigin(t)
	other := t.TempDir()
	gitIn(t, other, "clone", "--quiet", origin, ".")
	pushed := commit(t, other, "pushed elsewhere")
	gitIn(t, other, "push", "--quiet", "origin", "main")

	// When the clone fetches main
	out, err := gitremote.Git{}.Fetch(t.Context(), clone, "", time.Minute, "+refs/heads/main:refs/remotes/origin/main")
	// Then refs/remotes/origin/main is at the pushed commit
	if err != nil {
		t.Fatalf("fetch: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(gitIn(t, clone, "rev-parse", "refs/remotes/origin/main")); got != pushed {
		t.Errorf("origin/main = %s, want %s", got, pushed)
	}
}

func TestFetch_FailsWithGitsOutputWhenOriginIsMissing(t *testing.T) {
	t.Parallel()

	// Given a clone whose origin points at a folder that is not there
	clone, _ := cloneWithOrigin(t)
	gitIn(t, clone, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone"))

	// When the clone fetches
	out, err := gitremote.Git{}.Fetch(t.Context(), clone, "", 0)

	// Then it fails, with git's message about the missing repository
	if err == nil {
		t.Fatal("fetch succeeded, want an error")
	}
	if !strings.Contains(out, "gone") {
		t.Errorf("output = %q, want git's message naming the missing origin", out)
	}
}
