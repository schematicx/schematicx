package run_test

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/run"
)

// startRunningRun stores a running run of G-1 started an hour before now, as a process stopped mid-run leaves it.
func startRunningRun(t *testing.T, f fixture) {
	t.Helper()
	issue, err := run.NewEntry(run.KindIssue, run.IssueData{Title: "Label the button"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.store.StartRun(t.Context(), "G", 1, now.Add(-time.Hour), issue); err != nil {
		t.Fatalf("start run: %v", err)
	}
}

func TestRecover_FailsARunningRunWithTheRestartReasonAndAFailedEntry(t *testing.T) {
	// Given G-1 with a run left running
	f := newFixture(t, "")
	startRunningRun(t, f)
	before := detail(t, f.store)

	// When the runner recovers
	if err := f.runner.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	// Then the run is failed with reason "stopped by a restart", ended now, with a failed entry saying it at a higher seq
	d := detail(t, f.store)
	if d.Run.ID != before.Run.ID || d.Run.Status != run.Failed || d.Run.FailureReason != "stopped by a restart" ||
		!d.Run.EndedAt.Equal(now) {
		t.Fatalf("run = %+v, want run %d failed with the restart reason, ended at %v", d.Run, before.Run.ID, now)
	}
	last := d.Entries[len(d.Entries)-1]
	var data map[string]string
	if err := json.Unmarshal(last.Data, &data); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"at": "2026-12-16T09:00:00Z", "text": "stopped by a restart"}
	if last.Kind != run.KindFailed || !cmp.Equal(want, data) || d.Seq <= before.Seq {
		t.Errorf("last entry %s %v at seq %d, want failed %v above seq %d", last.Kind, data, d.Seq, want, before.Seq)
	}
}

func TestRecover_RemovesTheRunsWorktreeFromTheClone(t *testing.T) {
	// Given G-1 with a run left running and its worktree still in the clone
	f := newFixture(t, "")
	startRunningRun(t, f)
	worktree := filepath.Join(f.home, "worktrees", "G-1")
	gitIn(t, f.clone, "worktree", "add", "--quiet", "-B", "schematicx/G-1", worktree)

	// When the runner recovers
	if err := f.runner.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	// Then the worktree folder is gone and the clone's worktree list no longer names it
	if _, err := os.Stat(worktree); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat worktree = %v, want it gone", err)
	}
	if list := gitIn(t, f.clone, "worktree", "list"); strings.Contains(list, worktree) {
		t.Errorf("worktree list = %q, want no %s", list, worktree)
	}
}

func TestRecover_FailsARunWhoseWorktreeIsAlreadyGone(t *testing.T) {
	// Given G-1 with a run left running and no worktree
	f := newFixture(t, "")
	startRunningRun(t, f)

	// When the runner recovers
	if err := f.runner.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	// Then the run is failed
	if d := detail(t, f.store); d.Run.Status != run.Failed {
		t.Errorf("run = %+v, want failed", d.Run)
	}
}

func TestRecover_LeavesADoneRunUnchanged(t *testing.T) {
	// Given G-1 whose run ended done
	f := newFixture(t, "")
	fakeClaude(t, "")
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	before := detail(t, f.store)

	// When the runner recovers
	if err := f.runner.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	// Then G-1 reads exactly as before
	if diff := cmp.Diff(before, detail(t, f.store)); diff != "" {
		t.Errorf("G-1 (-before +after):\n%s", diff)
	}
}

func TestRecover_LetsTheFailedRunBeRetried(t *testing.T) {
	// Given G-1 whose run a restart failed, and a claude that succeeds
	f := newFixture(t, "")
	startRunningRun(t, f)
	if err := f.runner.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	fakeClaude(t, "")

	// When retrying G-1 and running once
	if err := f.runner.Retry(t.Context(), "G", 1); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then G-1's latest run is done
	if d := detail(t, f.store); d.Run.Status != run.Done {
		t.Errorf("run = %+v, want done", d.Run)
	}
}

func TestRecover_LetsARetryGoOnFromTheBranchOfARunStoppedBeforeItWasRecorded(t *testing.T) {
	// Given G-1 with a run left running whose worktree made schematicx/G-1 and committed on it, but was stopped
	// before the branch was recorded, and a claude that notes the commit it starts on
	f := newFixture(t, "")
	startRunningRun(t, f)
	worktree := filepath.Join(f.home, "worktrees", "G-1")
	gitIn(t, f.clone, "worktree", "add", "--quiet", "-b", "schematicx/G-1", worktree)
	gitIn(t, worktree, "-c", "user.name=test", "-c", "user.email=test", "commit", "--quiet", "--allow-empty",
		"-m", "stopped run")
	stopped := strings.TrimSpace(gitIn(t, worktree, "rev-parse", "HEAD"))
	seen := filepath.Join(t.TempDir(), "seen")
	fakeClaudeScript(t, "git rev-parse HEAD > '"+seen+"'\nfinish_ok\ncat '"+testdataPath(t, "success.jsonl")+"'")

	// When the runner recovers, G-1 is retried and the runner runs once
	if err := f.runner.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if err := f.runner.Retry(t.Context(), "G", 1); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the retry started on the stopped run's commit and ended done
	data, err := os.ReadFile(seen)
	if err != nil {
		t.Fatalf("read the commit the retry saw: %v", err)
	}
	if got := strings.TrimSpace(string(data)); got != stopped {
		t.Errorf("retry started on %s, want the stopped run's commit %s", got, stopped)
	}
	if d := detail(t, f.store); d.Run.Status != run.Done {
		t.Errorf("retry run = %+v, want done", d.Run)
	}
}

func TestRecover_LetsARetryGoOnFromTheBranchWhenATagSharesItsName(t *testing.T) {
	// Given a clone with a tag schematicx/G-1, and G-1 with a run left running whose worktree committed on branch
	// schematicx/G-1 before the branch was recorded, and a claude that notes the commit it starts on
	f := newFixture(t, "")
	startRunningRun(t, f)
	gitIn(t, f.clone, "tag", "schematicx/G-1")
	worktree := filepath.Join(f.home, "worktrees", "G-1")
	gitIn(t, f.clone, "worktree", "add", "--quiet", "-b", "schematicx/G-1", worktree)
	gitIn(t, worktree, "-c", "user.name=test", "-c", "user.email=test", "commit", "--quiet", "--allow-empty",
		"-m", "stopped run")
	stopped := strings.TrimSpace(gitIn(t, worktree, "rev-parse", "HEAD"))
	seen := filepath.Join(t.TempDir(), "seen")
	fakeClaudeScript(t, "git rev-parse HEAD > '"+seen+"'\nfinish_ok\ncat '"+testdataPath(t, "success.jsonl")+"'")

	// When the runner recovers, G-1 is retried and the runner runs once
	if err := f.runner.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if err := f.runner.Retry(t.Context(), "G", 1); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the retry started on the stopped run's commit and ended done
	data, err := os.ReadFile(seen)
	if err != nil {
		t.Fatalf("read the commit the retry saw: %v", err)
	}
	if got := strings.TrimSpace(string(data)); got != stopped {
		t.Errorf("retry started on %s, want the stopped run's commit %s", got, stopped)
	}
	if d := detail(t, f.store); d.Run.Status != run.Done {
		t.Errorf("retry run = %+v, want done", d.Run)
	}
}

func TestRecover_KeepsTheRunRunningWhenRecordingTheBranchFails(t *testing.T) {
	// Given G-1 with a run left running whose worktree is on schematicx/G-1, and a store that fails to record branches
	f := newFaultFixture(t, func(fs *faultStore) {
		fs.markBranchMade = func(context.Context, int64) error { return errors.New("disk full") }
	})
	startRunningRun(t, f)
	worktree := filepath.Join(f.home, "worktrees", "G-1")
	gitIn(t, f.clone, "worktree", "add", "--quiet", "-b", "schematicx/G-1", worktree)

	// When the runner recovers
	err := f.runner.Recover(t.Context())

	// Then Recover fails and the run is still running with no failed entry
	if err == nil {
		t.Fatal("Recover = nil, want an error")
	}
	d := detail(t, f.store)
	if d.Run.Status != run.Running {
		t.Errorf("run = %+v, want running", d.Run)
	}
	for _, e := range d.Entries {
		if e.Kind == run.KindFailed {
			t.Errorf("entries hold a failed entry %+v, want none", e)
		}
	}
}

func TestRecover_DoesNotClaimTheBranchOfADetachedWorktree(t *testing.T) {
	// Given G-1 with a run left running whose worktree has a detached HEAD
	f := newFixture(t, "")
	startRunningRun(t, f)
	worktree := filepath.Join(f.home, "worktrees", "G-1")
	gitIn(t, f.clone, "worktree", "add", "--quiet", "--detach", worktree)
	runID := detail(t, f.store).Run.ID

	// When the runner recovers
	if err := f.runner.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	// Then the run's branch is not recorded as made
	made, err := f.store.BranchMade(t.Context(), runID)
	if err != nil {
		t.Fatalf("BranchMade: %v", err)
	}
	if made {
		t.Error("BranchMade = true, want false")
	}
}
