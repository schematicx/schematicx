package gitremote_test

import (
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/schematicx/schematicx/internal/gitremote"
)

func TestDefaultBranch_NamesTheBranchOriginsHeadPointsAt(t *testing.T) {
	t.Parallel()

	// Given a clone whose origin has main and trunk, with its HEAD on trunk
	clone, origin := cloneWithOrigin(t)
	gitIn(t, clone, "push", "--quiet", "origin", "main:trunk")
	gitIn(t, origin, "symbolic-ref", "HEAD", "refs/heads/trunk")

	// When the clone reads origin's default branch
	branch, err := gitremote.Git{}.DefaultBranch(t.Context(), clone, "")
	// Then it is trunk
	if err != nil || branch != "trunk" {
		t.Errorf("DefaultBranch = %q, %v; want trunk", branch, err)
	}
}

func TestDefaultBranch_FailsWithGitsMessageWhenOriginCannotBeReached(t *testing.T) {
	t.Parallel()

	// Given a clone whose origin points at a folder that is not there
	clone, _ := cloneWithOrigin(t)
	gitIn(t, clone, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone"))

	// When the clone reads origin's default branch
	branch, err := gitremote.Git{}.DefaultBranch(t.Context(), clone, "")

	// Then it fails, with git's message naming the missing origin
	if err == nil || !strings.Contains(err.Error(), "gone") {
		t.Errorf("DefaultBranch = %q, %v; want git's error naming the missing origin", branch, err)
	}
}

func TestHeads_ListsEveryBranchOfOriginWithItsCommit(t *testing.T) {
	t.Parallel()

	// Given a clone whose origin has main and a factory edit branch
	clone, _ := cloneWithOrigin(t)
	edit := branchWithCommit(t, clone, "factory-edit/a-1")
	gitIn(t, clone, "push", "--quiet", "origin", "factory-edit/a-1")
	main := strings.TrimSpace(gitIn(t, clone, "rev-parse", "main"))

	// When the clone lists origin's heads
	out, err := gitremote.Git{}.Heads(t.Context(), clone)
	// Then both branches are listed, each with its commit
	if err != nil {
		t.Fatalf("Heads: %v\n%s", err, out)
	}
	for _, want := range []string{main + "\trefs/heads/main", edit + "\trefs/heads/factory-edit/a-1"} {
		if !strings.Contains(out, want) {
			t.Errorf("Heads = %q, want a line %q", out, want)
		}
	}
}

func TestPushNewBranch_PutsTheBranchOnOriginAndTracksIt(t *testing.T) {
	t.Parallel()

	// Given a clone with a factory edit branch origin lacks
	clone, origin := cloneWithOrigin(t)
	head := branchWithCommit(t, clone, "factory-edit/a-1")

	// When the branch is pushed
	out, err := gitremote.Git{}.PushNewBranch(t.Context(), clone, "factory-edit/a-1")
	// Then origin's branch is at the commit and the clone's branch tracks it
	if err != nil {
		t.Fatalf("PushNewBranch: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(gitIn(t, origin, "rev-parse", "refs/heads/factory-edit/a-1")); got != head {
		t.Errorf("origin's branch = %s, want %s", got, head)
	}
	if got := strings.TrimSpace(gitIn(t, clone, "rev-parse", "--symbolic-full-name", "factory-edit/a-1@{upstream}")); got !=
		"refs/remotes/origin/factory-edit/a-1" {
		t.Errorf("upstream = %s, want refs/remotes/origin/factory-edit/a-1", got)
	}
}

func TestPushNewBranch_FailsWithGitsMessageWhenOriginRejectsIt(t *testing.T) {
	t.Parallel()

	// Given origin has a branch of the name at a commit the clone's branch does not build on
	clone, _ := cloneWithOrigin(t)
	branchWithCommit(t, clone, "factory-edit/a-1")
	gitIn(t, clone, "push", "--quiet", "origin", "factory-edit/a-1")
	gitIn(t, clone, "reset", "--quiet", "--hard", "main")
	commit(t, clone, "a different commit")

	// When the branch is pushed
	out, err := gitremote.Git{}.PushNewBranch(t.Context(), clone, "factory-edit/a-1")

	// Then git exits with an error and its [rejected] message
	var exit *exec.ExitError
	if !errors.As(err, &exit) || !strings.Contains(out, "[rejected]") {
		t.Errorf("PushNewBranch = %v, %q; want git's exit error and its [rejected] message", err, out)
	}
}
