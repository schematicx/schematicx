package gitremote_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/gitremote"
)

const (
	ref    = "G-1"
	branch = "schematicx/G-1-label-the-button"
)

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func commit(t *testing.T, dir, message string) string {
	t.Helper()
	gitIn(t, dir, "-c", "user.name=test", "-c", "user.email=test", "commit", "--quiet", "--allow-empty", "-m", message)
	return strings.TrimSpace(gitIn(t, dir, "rev-parse", "HEAD"))
}

// cloneWithOrigin makes a clone with one commit on main, which a bare origin also has, and returns both paths.
func cloneWithOrigin(t *testing.T) (clone, origin string) {
	t.Helper()
	origin = t.TempDir()
	gitIn(t, origin, "init", "--quiet", "--bare", "--initial-branch=main")
	clone = t.TempDir()
	gitIn(t, clone, "init", "--quiet", "--initial-branch=main")
	commit(t, clone, "init")
	gitIn(t, clone, "remote", "add", "origin", origin)
	gitIn(t, clone, "push", "--quiet", "-u", "origin", "main")
	return clone, origin
}

// branchWithCommit makes name in clone one commit beyond main, checked out, and returns the commit.
func branchWithCommit(t *testing.T, clone, name string) string {
	t.Helper()
	gitIn(t, clone, "checkout", "--quiet", "-b", name, "main")
	return commit(t, clone, "work on "+name)
}

func refsOf(t *testing.T, origin string) string {
	t.Helper()
	return gitIn(t, origin, "for-each-ref", "--format=%(refname) %(objectname)")
}

func TestPush_RefusesABranchThatIsNotTheWorkItemsOwnAndSendsNothing(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		branch string
	}{
		{name: "another work item's branch", branch: "schematicx/G-2-other-work"},
		{name: "a work item whose ref starts with this one's", branch: "schematicx/G-12-other-work"},
		{name: "a spawn's branch", branch: "schematicx/G-1-spawn-implement-1"},
		{name: "the bare prefix", branch: "schematicx/G-1-"},
		{name: "main", branch: "main"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given a clone whose branch has a commit origin lacks
			clone, origin := cloneWithOrigin(t)
			head := commit(t, clone, "unpushed")
			if tt.branch != "main" {
				head = branchWithCommit(t, clone, tt.branch)
			}
			before := refsOf(t, origin)

			// When the branch is pushed as G-1's
			err := gitremote.Git{}.Push(t.Context(), clone, ref, tt.branch, head)

			// Then the push is refused naming the branch and origin's refs are unchanged
			var refused *factory.NotWorkItemBranchError
			if !errors.As(err, &refused) || refused.Branch != tt.branch {
				t.Errorf("Push = %v, want a NotWorkItemBranchError naming %s", err, tt.branch)
			}
			if after := refsOf(t, origin); after != before {
				t.Errorf("origin's refs = %q, want them unchanged at %q", after, before)
			}
		})
	}
}

func TestPush_RejectsANonFastForwardWithGitsMessageAndKeepsOriginsCommit(t *testing.T) {
	t.Parallel()

	// Given origin's branch has a commit the clone's branch does not build on
	clone, origin := cloneWithOrigin(t)
	theirs := branchWithCommit(t, clone, branch)
	gitIn(t, clone, "push", "--quiet", "origin", branch)
	gitIn(t, clone, "reset", "--quiet", "--hard", "main")
	ours := commit(t, clone, "a different commit")

	// When the branch is pushed
	err := gitremote.Git{}.Push(t.Context(), clone, ref, branch, ours)

	// Then the push is rejected with git's message and origin's branch keeps its commit
	var rejected *factory.PushError
	if !errors.As(err, &rejected) || !strings.Contains(rejected.Output, "[rejected]") {
		t.Errorf("Push = %v, want a PushError with git's [rejected] message", err)
	}
	if got := strings.TrimSpace(gitIn(t, origin, "rev-parse", "refs/heads/"+branch)); got != theirs {
		t.Errorf("origin's %s = %s, want it still at %s", branch, got, theirs)
	}
}

func TestPush_MovesOriginsBranchAndTheClonesRemoteRefAndSetsTheUpstream(t *testing.T) {
	t.Parallel()

	// Given a clone whose work item branch has a commit origin lacks
	clone, origin := cloneWithOrigin(t)
	head := branchWithCommit(t, clone, branch)

	// When the branch is pushed
	err := gitremote.Git{}.Push(t.Context(), clone, ref, branch, head)
	// Then origin's branch and the clone's refs/remotes/origin/<branch> are at the commit, and it is the upstream
	if err != nil {
		t.Fatalf("Push: %v", err)
	}
	if got := strings.TrimSpace(gitIn(t, origin, "rev-parse", "refs/heads/"+branch)); got != head {
		t.Errorf("origin's %s = %s, want %s", branch, got, head)
	}
	if got := strings.TrimSpace(gitIn(t, clone, "rev-parse", "refs/remotes/origin/"+branch)); got != head {
		t.Errorf("refs/remotes/origin/%s = %s, want %s", branch, got, head)
	}
	if got := strings.TrimSpace(gitIn(t, clone, "rev-parse", "--symbolic-full-name", branch+"@{upstream}")); got !=
		"refs/remotes/origin/"+branch {
		t.Errorf("%s's upstream = %s, want refs/remotes/origin/%s", branch, got, branch)
	}
}

func TestPush_RefusesWhenTheBranchIsNotAtTheCommit(t *testing.T) {
	t.Parallel()

	// Given a clone whose work item branch moved on from a commit
	clone, origin := cloneWithOrigin(t)
	earlier := branchWithCommit(t, clone, branch)
	commit(t, clone, "later")
	before := refsOf(t, origin)

	// When the earlier commit is pushed as the branch
	err := gitremote.Git{}.Push(t.Context(), clone, ref, branch, earlier)

	// Then the push is refused and origin's refs are unchanged
	if err == nil {
		t.Error("Push = nil, want an error saying the branch is not at the commit")
	}
	if after := refsOf(t, origin); after != before {
		t.Errorf("origin's refs = %q, want them unchanged at %q", after, before)
	}
}

func TestPush_RunsTheHooksInTheGivenWorktreeNotInTheClone(t *testing.T) {
	t.Parallel()

	// Given a clone on main, a linked worktree whose branch adds required.txt, and a hook that needs that file
	clone, origin := cloneWithOrigin(t)
	hooks := filepath.Join(clone, ".git", "hooks")
	if err := os.WriteFile(filepath.Join(hooks, "pre-push"), []byte("#!/bin/sh\ntest -f required.txt\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A core.hooksPath in the user's global git config would otherwise bypass the clone's hooks.
	gitIn(t, clone, "config", "core.hooksPath", hooks)
	linked := filepath.Join(t.TempDir(), "G-1")
	gitIn(t, clone, "worktree", "add", "--quiet", "-b", branch, linked, "main")
	if err := os.WriteFile(filepath.Join(linked, "required.txt"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, linked, "add", "required.txt")
	head := commit(t, linked, "add required.txt")

	// When the branch is pushed from the linked worktree
	err := gitremote.Git{}.Push(t.Context(), linked, ref, branch, head)
	// Then the hook passed, and origin's branch is at the commit
	if err != nil {
		t.Fatalf("Push: %v", err)
	}
	if got := strings.TrimSpace(gitIn(t, origin, "rev-parse", "refs/heads/"+branch)); got != head {
		t.Errorf("origin's %s = %s, want %s", branch, got, head)
	}
}

func TestPush_SetsTheUpstreamWhenTheClonesFetchMappingCoversOnlyMain(t *testing.T) {
	t.Parallel()

	// Given a clone whose origin fetch mapping covers only main, and a work item branch with a commit origin lacks
	clone, origin := cloneWithOrigin(t)
	gitIn(t, clone, "config", "remote.origin.fetch", "+refs/heads/main:refs/remotes/origin/main")
	head := branchWithCommit(t, clone, branch)

	// When the branch is pushed
	err := gitremote.Git{}.Push(t.Context(), clone, ref, branch, head)
	// Then the push succeeds, origin's branch is at the commit, and the branch tracks origin's branch of its name
	if err != nil {
		t.Fatalf("Push: %v", err)
	}
	if got := strings.TrimSpace(gitIn(t, origin, "rev-parse", "refs/heads/"+branch)); got != head {
		t.Errorf("origin's %s = %s, want %s", branch, got, head)
	}
	tracking := strings.TrimSpace(gitIn(t, clone, "config", "branch."+branch+".remote")) + " " +
		strings.TrimSpace(gitIn(t, clone, "config", "branch."+branch+".merge"))
	if want := "origin refs/heads/" + branch; tracking != want {
		t.Errorf("tracking = %q, want %q", tracking, want)
	}
}

func TestPush_GivesAnUpstreamErrorWhenOriginTookTheCommitButTheUpstreamCannotBeSet(t *testing.T) {
	t.Parallel()

	// Given a work item branch with a commit origin lacks, and a pre-push hook that locks the clone's config
	clone, origin := cloneWithOrigin(t)
	hooks := filepath.Join(clone, ".git", "hooks")
	lock := filepath.Join(clone, ".git", "config.lock")
	if err := os.WriteFile(filepath.Join(hooks, "pre-push"), []byte("#!/bin/sh\ntouch '"+lock+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A core.hooksPath in the user's global git config would otherwise bypass the clone's hooks.
	gitIn(t, clone, "config", "core.hooksPath", hooks)
	head := branchWithCommit(t, clone, branch)

	// When the branch is pushed
	err := gitremote.Git{}.Push(t.Context(), clone, ref, branch, head)

	// Then the error is an UpstreamError, and origin's branch is at the commit
	var upstream *factory.UpstreamError
	if !errors.As(err, &upstream) {
		t.Fatalf("Push = %v, want an *UpstreamError", err)
	}
	if got := strings.TrimSpace(gitIn(t, origin, "rev-parse", "refs/heads/"+branch)); got != head {
		t.Errorf("origin's %s = %s, want %s", branch, got, head)
	}
}

// holdOutputOpen sets clone's pre-push hook to exit 0 while a background process keeps git's output open past the
// time git's output is drained after it exits.
func holdOutputOpen(t *testing.T, clone string) {
	t.Helper()
	hooks := filepath.Join(clone, ".git", "hooks")
	if err := os.WriteFile(filepath.Join(hooks, "pre-push"), []byte("#!/bin/sh\nsleep 3 &\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A core.hooksPath in the user's global git config would otherwise bypass the clone's hooks.
	gitIn(t, clone, "config", "core.hooksPath", hooks)
}

func TestPush_SucceedsWhenAHookKeepsTheOutputOpenAfterGitExits(t *testing.T) {
	t.Parallel()

	// Given a work item branch with a commit origin lacks, and a pre-push hook that leaves its output open
	clone, origin := cloneWithOrigin(t)
	head := branchWithCommit(t, clone, branch)
	holdOutputOpen(t, clone)

	// When the branch is pushed
	err := gitremote.Git{}.Push(t.Context(), clone, ref, branch, head)
	// Then the push succeeds and origin's branch is at the commit
	if err != nil {
		t.Fatalf("Push: %v", err)
	}
	if got := strings.TrimSpace(gitIn(t, origin, "rev-parse", "refs/heads/"+branch)); got != head {
		t.Errorf("origin's %s = %s, want %s", branch, got, head)
	}
}

func TestPushNewBranch_SucceedsWhenAHookKeepsTheOutputOpenAfterGitExits(t *testing.T) {
	t.Parallel()

	// Given a new branch with a commit origin lacks, and a pre-push hook that leaves its output open
	clone, origin := cloneWithOrigin(t)
	head := branchWithCommit(t, clone, "factory-edit/full-1")
	holdOutputOpen(t, clone)

	// When the branch is pushed as a new branch
	_, err := gitremote.Git{}.PushNewBranch(t.Context(), clone, "factory-edit/full-1")
	// Then the push succeeds and origin's branch is at the commit
	if err != nil {
		t.Fatalf("PushNewBranch: %v", err)
	}
	if got := strings.TrimSpace(gitIn(t, origin, "rev-parse", "refs/heads/factory-edit/full-1")); got != head {
		t.Errorf("origin's factory-edit/full-1 = %s, want %s", got, head)
	}
}

func TestPushNewBranch_FailsWithGitsExitWhenOriginRefusesThePush(t *testing.T) {
	t.Parallel()

	// Given a new branch and an origin whose pre-receive hook refuses every push
	clone, origin := cloneWithOrigin(t)
	branchWithCommit(t, clone, "factory-edit/full-1")
	hooks := filepath.Join(origin, "hooks")
	if err := os.WriteFile(filepath.Join(hooks, "pre-receive"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, origin, "config", "core.hooksPath", hooks)

	// When the branch is pushed as a new branch
	_, err := gitremote.Git{}.PushNewBranch(t.Context(), clone, "factory-edit/full-1")

	// Then the push fails with git's exit
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("PushNewBranch = %v, want git's exit error", err)
	}
}
