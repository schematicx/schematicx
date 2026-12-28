package engine_test

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
)

// originOf is the path of the clone's origin.
func originOf(t *testing.T, clone string) string {
	t.Helper()
	return strings.TrimSpace(gitIn(t, clone, "remote", "get-url", "origin"))
}

// noteHead is a claude script line that appends its HEAD's commit and branch to the file seen.
func noteHead(seen string) string {
	return "echo \"$(git rev-parse HEAD) $(git symbolic-ref --short HEAD)\" >> '" + seen + "'"
}

// claudeNotingHead puts a claude on PATH that notes its HEAD with noteHead and finishes, and returns a reader of the
// lines noted.
func claudeNotingHead(t *testing.T, runner *engine.Runner) func() []string {
	t.Helper()
	seen := filepath.Join(t.TempDir(), "seen")
	fakeClaude(t, runner, noteHead(seen))
	return readLines(t, seen)
}

func readLines(t *testing.T, seen string) func() []string {
	t.Helper()
	return func() []string {
		t.Helper()
		data, err := os.ReadFile(seen)
		if err != nil {
			t.Fatalf("claude did not run: %v", err)
		}
		return strings.Split(strings.TrimSpace(string(data)), "\n")
	}
}

func TestRunOnce_BranchesTheFirstVisitFromOriginsDefaultBranchNotTheClonesHead(t *testing.T) {
	t.Parallel()

	// Given origin's main has a commit pushed from elsewhere that the clone has not fetched, the clone's HEAD is on a
	// local commit of its own, and a claude that notes the commit it starts on
	f := newFixture(t, "")
	other := t.TempDir()
	gitIn(t, other, "clone", "--quiet", originOf(t, f.clone), ".")
	gitIn(t, other, "-c", "user.name=test", "-c", "user.email=test", "commit", "--quiet", "--allow-empty", "-m", "pushed")
	gitIn(t, other, "push", "--quiet", "origin", "main")
	pushed := strings.TrimSpace(gitIn(t, other, "rev-parse", "HEAD"))
	gitIn(t, f.clone, "-c", "user.name=test", "-c", "user.email=test", "commit", "--quiet", "--allow-empty", "-m", "local")
	seen := claudeNotingHead(t, f.runner)

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then claude started on origin's main tip, on G-1's branch
	want := []string{pushed + " " + branch}
	if diff := cmp.Diff(want, seen()); diff != "" {
		t.Errorf("claude's HEAD (-want +got):\n%s", diff)
	}
}

func TestRetry_KeepsTheFirstBranchNameAfterTheTitleIsEdited(t *testing.T) {
	t.Parallel()

	// Given G-1 whose first run made its branch and failed, then whose title was edited, and a claude that notes its
	// branch
	f := newFixture(t, "")
	seenPath := filepath.Join(t.TempDir(), "seen")
	fakeClaudeScript(t, f.runner, noteHead(seenPath)+"\nexit 1")
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("first RunOnce: %v", err)
	}
	db, err := sql.Open("sqlite", f.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(t.Context(), "UPDATE work_items SET title = 'Rename the menu' WHERE number = 1"); err != nil {
		t.Fatalf("edit the title of G-1: %v", err)
	}
	fakeClaude(t, f.runner, noteHead(seenPath))
	seen := readLines(t, seenPath)

	// When G-1 is retried and the runner runs once more
	if err := f.runner.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("second RunOnce: %v", err)
	}

	// Then both runs worked on the first branch name
	var branches []string
	for _, line := range seen() {
		_, b, _ := strings.Cut(line, " ")
		branches = append(branches, b)
	}
	if diff := cmp.Diff([]string{branch, branch}, branches); diff != "" {
		t.Errorf("branches of the two runs (-want +got):\n%s", diff)
	}
}

func TestRunOnce_FailsTheFirstVisitWithGitsReasonAndLeavesNoBranchWhenOriginIsGone(t *testing.T) {
	t.Parallel()

	// Given a clone whose origin is no longer there
	f := newFixture(t, "")
	if err := os.RemoveAll(originOf(t, f.clone)); err != nil {
		t.Fatal(err)
	}
	fakeClaude(t, f.runner, "")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run failed adding the worktree with git's reason and the clone has no branch for G-1
	d := detail(t, f.store)
	const prefix = "Could not add a git worktree for G-1: "
	if d.Run == nil || d.Run.Status != factory.RunFailed || !strings.HasPrefix(d.Run.FailureReason, prefix) ||
		!strings.Contains(d.Run.FailureReason, "repository") {
		t.Errorf("run = %+v, want failed with %q and git's reason", d.Run, prefix)
	}
	if out := gitIn(t, f.clone, "for-each-ref", "refs/heads/schematicx/"); out != "" {
		t.Errorf("branches left = %q, want none", out)
	}
}
