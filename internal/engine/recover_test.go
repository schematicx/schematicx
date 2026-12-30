package engine_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/gateway"
	"github.com/schematicx/schematicx/internal/github"
)

// startRunningRun stores a running run of G-1 started an hour before now, as a process stopped mid-run leaves it.
func startRunningRun(t *testing.T, f fixture) {
	t.Helper()
	issue, err := factory.NewEntry(factory.KindIssue, factory.IssueData{Title: "Label the button"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.store.StartRun(t.Context(), "G", 1, now.Add(-time.Hour), issue); err != nil {
		t.Fatalf("start run: %v", err)
	}
}

func TestRecover_FailsARunningRunWithTheRestartReasonAndAFailedEntry(t *testing.T) {
	t.Parallel()

	// Given G-1 with a run left running
	f := newFixture(t, "")
	startRunningRun(t, f)
	before := detail(t, f.store)

	// When the engine recovers
	if err := f.engine.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	// Then the run is failed with reason "stopped by a restart", ended now, with a failed entry saying it at a higher seq
	d := detail(t, f.store)
	if d.Run.ID != before.Run.ID || d.Run.Status != factory.RunFailed || d.Run.FailureReason != "stopped by a restart" ||
		!d.Run.EndedAt.Equal(now) {
		t.Fatalf("run = %+v, want run %d failed with the restart reason, ended at %v", d.Run, before.Run.ID, now)
	}
	last := d.Entries[len(d.Entries)-1]
	var data map[string]string
	if err := json.Unmarshal(last.Data, &data); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"at": "2026-12-16T09:00:00Z", "text": "stopped by a restart"}
	if last.Kind != factory.KindFailed || !cmp.Equal(want, data) || d.Seq <= before.Seq {
		t.Errorf("last entry %s %v at seq %d, want failed %v above seq %d", last.Kind, data, d.Seq, want, before.Seq)
	}
}

func TestRecover_RemovesTheRunsWorktreeFromTheClone(t *testing.T) {
	t.Parallel()

	// Given G-1 with a run left running and its worktree still in the clone
	f := newFixture(t, "")
	startRunningRun(t, f)
	worktree := filepath.Join(f.home, "checkouts", "G-1")
	gitIn(t, f.clone, "worktree", "add", "--quiet", "-B", branch, worktree)

	// When the engine recovers and its clean-ups have been tried
	if err := f.engine.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	f.engine.WaitForCleanups()

	// Then the worktree folder is gone and the clone's worktree list no longer names it
	if _, err := os.Stat(worktree); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat worktree = %v, want it gone", err)
	}
	if list := gitIn(t, f.clone, "worktree", "list"); strings.Contains(list, worktree) {
		t.Errorf("worktree list = %q, want no %s", list, worktree)
	}
}

func TestRecover_FailsARunWhoseWorktreeIsAlreadyGone(t *testing.T) {
	t.Parallel()

	// Given G-1 with a run left running and no worktree
	f := newFixture(t, "")
	startRunningRun(t, f)

	// When the engine recovers
	if err := f.engine.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	// Then the run is failed
	if d := detail(t, f.store); d.Run.Status != factory.RunFailed {
		t.Errorf("run = %+v, want failed", d.Run)
	}
}

func TestRecover_LeavesADoneRunUnchanged(t *testing.T) {
	t.Parallel()

	// Given G-1 whose run ended done
	f := newFixture(t, "")
	fakeClaude(t, f.engine, "")
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	before := detail(t, f.store)

	// When the engine recovers
	if err := f.engine.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	// Then G-1 reads exactly as before
	if diff := cmp.Diff(before, detail(t, f.store)); diff != "" {
		t.Errorf("G-1 (-before +after):\n%s", diff)
	}
}

func TestRecover_LetsTheFailedRunBeRetried(t *testing.T) {
	t.Parallel()

	// Given G-1 whose run a restart failed, and a claude that succeeds
	f := newFixture(t, "")
	startRunningRun(t, f)
	if err := f.engine.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	fakeClaude(t, f.engine, "")

	// When retrying G-1 and running once
	if err := f.engine.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then G-1's latest run is done
	if d := detail(t, f.store); d.Run.Status != factory.RunDone {
		t.Errorf("run = %+v, want done", d.Run)
	}
}

func TestRecover_LetsARetryGoOnFromTheBranchOfARunStoppedBeforeItWasRecorded(t *testing.T) {
	t.Parallel()

	// Given G-1 with a run left running whose worktree made the branch and committed on it, but was stopped
	// before the branch was recorded, and a claude that notes the commit it starts on
	f := newFixture(t, "")
	startRunningRun(t, f)
	worktree := filepath.Join(f.home, "checkouts", "G-1")
	gitIn(t, f.clone, "worktree", "add", "--quiet", "-b", branch, worktree)
	gitIn(t, worktree, "-c", "user.name=test", "-c", "user.email=test", "commit", "--quiet", "--allow-empty",
		"-m", "stopped run")
	stopped := strings.TrimSpace(gitIn(t, worktree, "rev-parse", "HEAD"))
	seen := filepath.Join(t.TempDir(), "seen")
	fakeClaudeScript(t, f.engine, "git rev-parse HEAD > '"+seen+"'\nfinish_ok\ncat '"+testdataPath(t, "success.jsonl")+"'")

	// When the engine recovers, G-1 is retried and the engine runs once
	if err := f.engine.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if err := f.engine.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	if err := f.engine.RunOnce(t.Context()); err != nil {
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
	if d := detail(t, f.store); d.Run.Status != factory.RunDone {
		t.Errorf("retry run = %+v, want done", d.Run)
	}
}

func TestRecover_LetsARetryGoOnFromTheBranchWhenATagSharesItsName(t *testing.T) {
	t.Parallel()

	// Given a clone with a tag named like G-1's branch, and G-1 with a run left running whose worktree committed on branch
	// the branch before the branch was recorded, and a claude that notes the commit it starts on
	f := newFixture(t, "")
	startRunningRun(t, f)
	gitIn(t, f.clone, "tag", branch)
	worktree := filepath.Join(f.home, "checkouts", "G-1")
	gitIn(t, f.clone, "worktree", "add", "--quiet", "-b", branch, worktree)
	gitIn(t, worktree, "-c", "user.name=test", "-c", "user.email=test", "commit", "--quiet", "--allow-empty",
		"-m", "stopped run")
	stopped := strings.TrimSpace(gitIn(t, worktree, "rev-parse", "HEAD"))
	seen := filepath.Join(t.TempDir(), "seen")
	fakeClaudeScript(t, f.engine, "git rev-parse HEAD > '"+seen+"'\nfinish_ok\ncat '"+testdataPath(t, "success.jsonl")+"'")

	// When the engine recovers, G-1 is retried and the engine runs once
	if err := f.engine.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if err := f.engine.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	if err := f.engine.RunOnce(t.Context()); err != nil {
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
	if d := detail(t, f.store); d.Run.Status != factory.RunDone {
		t.Errorf("retry run = %+v, want done", d.Run)
	}
}

func TestRecover_LetsARetryGoOnFromTheUnrecordedBranchOnceARunnerIsAnnouncedAfterIt(t *testing.T) {
	t.Parallel()

	// Given G-1 with a run left running whose worktree committed on the branch before the branch was recorded, no
	// runner announced, and a claude that notes the commit it starts on
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	startRunningRun(t, f)
	worktree := filepath.Join(f.home, "checkouts", "G-1")
	gitIn(t, f.clone, "worktree", "add", "--quiet", "-b", branch, worktree)
	gitIn(t, worktree, "-c", "user.name=test", "-c", "user.email=test", "commit", "--quiet", "--allow-empty",
		"-m", "stopped run")
	stopped := strings.TrimSpace(gitIn(t, worktree, "rev-parse", "HEAD"))
	seen := filepath.Join(t.TempDir(), "seen")
	fakeClaudeScript(t, f.engine, "git rev-parse HEAD > '"+seen+"'\nfinish_ok\ncat '"+testdataPath(t, "success.jsonl")+"'")

	// When the engine recovers, a runner is announced, G-1 is retried and the engine runs once
	if err := f.engine.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	runJobs(t, f.engine, config.DefaultMaxWorking)
	if err := f.engine.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	if err := f.engine.RunOnce(t.Context()); err != nil {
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
	if d := detail(t, f.store); d.Run.Status != factory.RunDone {
		t.Errorf("retry run = %+v, want done", d.Run)
	}
}

func TestRecover_KeepsTheWorktreeAndOwesItsRemovalWhenRecordingTheBranchFails(t *testing.T) {
	t.Parallel()

	// Given G-1 with a run left running whose worktree is on its branch, and a store that fails to record branches
	f := newFaultFixture(t, func(fs *faultStore) {
		fs.markBranchMade = func(context.Context, int64) error { return errors.New("disk full") }
	})
	startRunningRun(t, f)
	worktree := filepath.Join(f.home, "checkouts", "G-1")
	gitIn(t, f.clone, "worktree", "add", "--quiet", "-b", branch, worktree)

	// When the engine recovers and runs once
	if err := f.engine.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the worktree is still there, and its removal is owed with the failure
	if _, err := os.Stat(worktree); err != nil {
		t.Errorf("worktree: %v, want it kept", err)
	}
	var owed []string
	for _, c := range cleanupsLeft(t, f) {
		if c.Kind == factory.CleanupRemove {
			owed = append(owed, c.LastError)
		}
	}
	if len(owed) != 1 || !strings.Contains(owed[0], "disk full") {
		t.Errorf("owed removals' errors = %q, want one with %q", owed, "disk full")
	}
}

func TestRecover_DoesNotClaimTheBranchOfADetachedWorktree(t *testing.T) {
	t.Parallel()

	// Given G-1 with a run left running whose worktree has a detached HEAD
	f := newFixture(t, "")
	startRunningRun(t, f)
	worktree := filepath.Join(f.home, "checkouts", "G-1")
	gitIn(t, f.clone, "worktree", "add", "--quiet", "--detach", worktree)
	runID := detail(t, f.store).Run.ID

	// When the engine recovers
	if err := f.engine.Recover(t.Context()); err != nil {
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

// restartedEngine is a fresh Engine over f's store and clone, with f's definition and its own MCP server, as the
// process after a restart makes it.
func restartedEngine(t *testing.T, f fixture) *engine.Engine {
	t.Helper()
	return restartedEngineWithPlaces(t, f, config.DefaultMaxWorking)
}

// restartedEngineWithPlaces is restartedEngine whose runner announces places places.
func restartedEngineWithPlaces(t *testing.T, f fixture, places int) *engine.Engine {
	t.Helper()
	eng := &engine.Engine{
		Remote:     f.engine.Remote,
		Repos:      f.engine.Repos,
		Store:      f.store,
		Definition: f.engine.Definition,
		Logger:     f.engine.Logger,
		Now:        f.engine.Now,
	}
	serveMCP(t, f.store, eng)
	restartJobs(t, f, eng, places)
	return eng
}

func TestRecover_KeepsAWaitingRunWaitingWithItsWorktreeAndFailsTheRunningOne(t *testing.T) {
	t.Parallel()

	// Given G-1 whose agent asked the person and waits, and G-2 with a run left running
	f := newFixture(t, "")
	withAskPerson(f)
	resumableClaude(t, f.engine, "finish_ok")
	parkG1(t, f)
	worktree := filepath.Join(f.home, "checkouts", "G-1")
	if _, err := os.Stat(worktree); err != nil {
		t.Fatalf("G-1's worktree after parking: %v", err)
	}
	_, err := f.store.InsertWorkItem(t.Context(), factory.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: 8, Author: "octocat", CreatedAt: now.Add(-time.Hour),
		}, factory.InProgress),
		Title: "Another", Body: "More.",
		Station: "implement", CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("insert work item: %v", err)
	}
	issue, err := factory.NewEntry(factory.KindIssue, factory.IssueData{Title: "Another"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.store.StartRun(t.Context(), "G", 2, now.Add(-time.Hour), issue); err != nil {
		t.Fatalf("start run: %v", err)
	}

	// When a restarted engine recovers
	if err := restartedEngine(t, f).Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	// Then G-1 is still waiting with no failed entry and its worktree in place, and G-2 failed with the restart reason
	d := detail(t, f.store)
	if d.Run.Status != factory.RunWaiting {
		t.Errorf("G-1 run = %+v, want waiting", d.Run)
	}
	for _, e := range d.Entries {
		if e.Kind == factory.KindFailed {
			t.Errorf("G-1 entries hold a failed entry %+v, want none", e)
		}
	}
	if _, err := os.Stat(worktree); err != nil {
		t.Errorf("stat G-1's worktree = %v, want it there", err)
	}
	if list := gitIn(t, f.clone, "worktree", "list"); !strings.Contains(list, worktree) {
		t.Errorf("worktree list = %q, want it to name %s", list, worktree)
	}
	g2, err := f.store.WorkItemDetail(t.Context(), "G", 2)
	if err != nil {
		t.Fatalf("read G-2: %v", err)
	}
	if g2.Run.Status != factory.RunFailed || g2.Run.FailureReason != "stopped by a restart" {
		t.Errorf("G-2 run = %+v, want failed with %q", g2.Run, "stopped by a restart")
	}
}

func TestRecover_LetsAReplyToARestartedEngineResumeTheWaitingSession(t *testing.T) {
	t.Parallel()

	// Given G-1 at implement, which leads to review, whose agent asked the person in session S and waits, a
	// restarted engine that recovered, and a claude that records its --resume and calls finish when resumed
	f := newFixture(t, "")
	withAskPerson(f)
	stations := &f.engine.Definition.Current().Factories[0].Stations
	(*stations)[0].Next = factory.Next{Station: "review"}
	*stations = append(*stations, factory.Station{
		Name: "review", Tools: []factory.Tool{{Name: "ask_person"}}, Next: factory.Next{Station: factory.End},
		Prompt: "Review it.",
	})
	resumeFile := filepath.Join(t.TempDir(), "resume")
	resumableClaude(t, f.engine, `printf '%s' "$resume" > '`+resumeFile+`'
finish_ok`)
	parkG1(t, f)
	restarted := restartedEngine(t, f)
	if err := restarted.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	// When the person replies to agent implement 1 through the restarted engine and it runs once
	if err := restarted.Reply(t.Context(), "G", 1, "implement", 1, "Blue.", nil); err != nil {
		t.Fatalf("Reply: %v", err)
	}
	if err := restarted.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then claude resumed session S, and its finish ended implement 1 done and moved G-1 to review
	if got := readFile(t, resumeFile); got != sessionOfSuccess {
		t.Errorf("--resume = %q, want %s", got, sessionOfSuccess)
	}
	implement, err := f.store.AgentRun(t.Context(), "G", 1, "implement", 1)
	if err != nil {
		t.Fatalf("read implement 1: %v", err)
	}
	if implement.Run.Status != factory.RunDone || implement.Run.Finish.Next != "review" {
		t.Errorf("implement 1 = %+v, want done for review", implement.Run)
	}
	if d := detail(t, f.store); d.Item.Station != "review" {
		t.Errorf("G-1 at %s, want review", d.Item.Station)
	}
}

// spawnerWaitingOn stores G-1's build run in session sessionOfSuccess, with its worktree on G-1's branch, waiting on a
// review it spawned, started when running is set and queued otherwise, as a process stopped mid-spawn leaves it, and
// returns the review's run id.
func spawnerWaitingOn(t *testing.T, f fixture, running bool) int64 {
	t.Helper()
	ctx := t.Context()
	startRunningRun(t, f)
	gitIn(t, f.clone, "worktree", "add", "--quiet", "-b", branch, filepath.Join(f.home, "checkouts", "G-1"))
	build := detail(t, f.store).Run.ID
	if err := f.store.SetRunSession(ctx, build, sessionOfSuccess); err != nil {
		t.Fatalf("set session: %v", err)
	}
	review, _, err := f.store.SpawnRun(ctx, build, "review", "Review the label", "Check the label.", 0, now)
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	if running {
		if err := f.store.StartQueuedSpawn(ctx, review, now); err != nil {
			t.Fatalf("start spawn: %v", err)
		}
	}
	if _, err := f.store.ParkRunOnSpawns(ctx, build); err != nil {
		t.Fatalf("park on spawns: %v", err)
	}
	return review
}

func TestRecover_FailsARunningSpawnSoTheNextPassResumesItsSpawnerOnceWithTheReason(t *testing.T) {
	t.Parallel()

	// Given G-1 at build waiting on a review left running in its own worktree, and a claude that records each resume
	// of Build with its prompt and finishes
	f := newFixture(t, "")
	withSpawns(t, f)
	review := spawnerWaitingOn(t, f, true)
	worktree := filepath.Join(f.home, "checkouts", fmt.Sprintf("G-1-spawn-%d", review))
	gitIn(t, f.clone, "worktree", "add", "--quiet", "--detach", worktree)
	starts := waitingSpawner(t, f.engine, "finish_ok")

	// When a restarted engine recovers and runs once
	restarted := restartedEngine(t, f)
	if err := restarted.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if err := restarted.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the review failed with the restart reason, its worktree is gone, and Build was resumed once in its session
	// with the review as Outcome: failed
	runs := runsOfG1(t, f)
	if len(runs) != 2 || runs[1].Status != factory.RunFailed || runs[1].FailureReason != "stopped by a restart" {
		t.Errorf("runs = %+v, want build and a review failed with %q", runs, "stopped by a restart")
	}
	if _, err := os.Stat(worktree); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat the review's worktree = %v, want it gone", err)
	}
	if diff := cmp.Diff([]string{"resume"}, starts.starts(t)); diff != "" {
		t.Errorf("build starts (-want +got):\n%s", diff)
	}
	if resume := starts.read(t, "resume"); resume != sessionOfSuccess {
		t.Errorf("--resume = %q, want %s", resume, sessionOfSuccess)
	}
	want := resultsIntro + "Station: review\nTitle: Review the label\nOutcome: failed\nBranch: none\n" +
		"Reason: stopped by a restart\n</spawn_results>"
	if diff := cmp.Diff(want, starts.read(t, "prompt")); diff != "" {
		t.Errorf("resumed prompt (-want +got):\n%s", diff)
	}
}

func TestRecover_KeepsAQueuedSpawnQueuedAndStartsItBeforeAWorkItemAdmittedEarlier(t *testing.T) {
	t.Parallel()

	// Given max_working 1, G-1 at build waiting on a queued review, G-2 at build admitted before G-1 with no run, and a
	// claude that records the order of its starts
	f := newFixture(t, "")
	withSpawns(t, f)
	f.setPlaces(t, 1)
	spawnerWaitingOn(t, f, false)
	_, err := f.store.InsertWorkItem(t.Context(), factory.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: 8, Author: "octocat", CreatedAt: now.Add(-time.Hour),
		}, factory.InProgress),
		Title: "Another", Body: "More.",
		Station: "build", CreatedAt: now.Add(-2 * time.Minute),
	})
	if err != nil {
		t.Fatalf("insert work item: %v", err)
	}
	order := filepath.Join(t.TempDir(), "order")
	fakeClaudeStream(t, f.engine, "success.jsonl", `case "$prompt" in
*'<spawn_message>'*) echo spawn >> '`+order+`'; finish '`+approvedArgs+`' ;;
*'# Another'*) echo item >> '`+order+`'; finish_ok ;;
*) echo spawner >> '`+order+`'; finish_ok ;;
esac`)
	restarted := restartedEngineWithPlaces(t, f, 1)

	// When a restarted engine recovers and runs once
	if err := restarted.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if err := restarted.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the review ran first, then Build resumed with its result, and only then G-2 started
	if diff := cmp.Diff([]string{"spawn", "spawner", "item"}, strings.Fields(readFile(t, order))); diff != "" {
		t.Errorf("start order (-want +got):\n%s", diff)
	}
	if runs := runsOfG1(t, f); len(runs) != 2 || runs[1].Status != factory.RunDone {
		t.Errorf("runs = %+v, want build and a done review", runs)
	}
}

// leaveReadOnlyTmpFolder makes <home>/tmp/<name> as a killed turn leaves it: a file 0444 inside folders 0555.
func leaveReadOnlyTmpFolder(t *testing.T, f fixture, name string) string {
	t.Helper()
	writableOnCleanup(t, f.home)
	dir := filepath.Join(f.home, "tmp", name)
	leaf := filepath.Join(dir, "gomodcache", "mod@v1.0.0")
	mustWrite(t, filepath.Join(leaf, "go.mod"), "module example.com/mod\n")
	if err := os.Chmod(filepath.Join(leaf, "go.mod"), 0o444); err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{leaf, filepath.Dir(leaf), dir} {
		if err := os.Chmod(folder, 0o555); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// startG2Running stores work item G-2 with a run left running and gives the run's id.
func startG2Running(t *testing.T, f fixture) int64 {
	t.Helper()
	_, err := f.store.InsertWorkItem(t.Context(), factory.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: 8, Author: "octocat", CreatedAt: now.Add(-time.Hour),
		}, factory.InProgress),
		Title: "Another", Body: "More.", Station: "implement", CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("insert work item: %v", err)
	}
	issue, err := factory.NewEntry(factory.KindIssue, factory.IssueData{Title: "Another"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.store.StartRun(t.Context(), "G", 2, now.Add(-time.Hour), issue); err != nil {
		t.Fatalf("start run: %v", err)
	}
	g2, err := f.store.WorkItemDetail(t.Context(), "G", 2)
	if err != nil {
		t.Fatalf("read G-2: %v", err)
	}
	return g2.Run.ID
}

func TestRecover_RemovesTheTmpFoldersOfTheRunningAndTheWaitingRunAndKeepsTheWaitingOneWithItsWorktree(t *testing.T) {
	// Given G-1 whose agent asked the person and waits, G-2 with a run left running, and a read-only folder under
	// <home>/tmp for each run
	f := newFixture(t, "")
	withAskPerson(f)
	resumableClaude(t, f.engine, "finish_ok")
	parkG1(t, f)
	waitingDir := leaveReadOnlyTmpFolder(t, f, strconv.FormatInt(detail(t, f.store).Run.ID, 10))
	runningDir := leaveReadOnlyTmpFolder(t, f, strconv.FormatInt(startG2Running(t, f), 10))

	// When a restarted engine recovers and its clean-ups have been tried
	restarted := restartedEngine(t, f)
	if err := restarted.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	restarted.WaitForCleanups()

	// Then both folders are gone, and G-1 is still waiting with its worktree in place
	assertGone(t, waitingDir)
	assertGone(t, runningDir)
	if d := detail(t, f.store); d.Run.Status != factory.RunWaiting {
		t.Errorf("G-1 run = %+v, want waiting", d.Run)
	}
	if _, err := os.Stat(filepath.Join(f.home, "checkouts", "G-1")); err != nil {
		t.Errorf("stat G-1's worktree = %v, want it there", err)
	}
}

func TestRecover_LetsAReplyResumeTheWaitingRunInANewEmptyTmpdir(t *testing.T) {
	// Given G-1 whose agent asked the person and waits, a read-only folder left at its run's <home>/tmp path, a
	// restarted engine that recovered, and a claude that lists its TMPDIR and calls finish when resumed
	f := newFixture(t, "")
	withAskPerson(f)
	listing := filepath.Join(t.TempDir(), "listing")
	resumableClaude(t, f.engine, `ls -A "$TMPDIR" > '`+listing+`' || exit 1
finish_ok`)
	parkG1(t, f)
	leaveReadOnlyTmpFolder(t, f, strconv.FormatInt(detail(t, f.store).Run.ID, 10))
	restarted := restartedEngine(t, f)
	if err := restarted.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	// When the person replies to agent implement 1 and the engine runs once
	if err := restarted.Reply(t.Context(), "G", 1, "implement", 1, "Blue.", nil); err != nil {
		t.Fatalf("Reply: %v", err)
	}
	if err := restarted.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the resumed turn found its TMPDIR empty and ended done
	if got := readFile(t, listing); got != "" {
		t.Errorf("resumed TMPDIR holds %q, want it empty", got)
	}
	implement, err := f.store.AgentRun(t.Context(), "G", 1, "implement", 1)
	if err != nil {
		t.Fatalf("read implement 1: %v", err)
	}
	if implement.Run.Status != factory.RunDone {
		t.Errorf("implement 1 = %+v, want done", implement.Run)
	}
}

func TestRecover_RemovesALeftoverTmpFolderWhenNoRunWasRunning(t *testing.T) {
	// Given no run at all and a read-only folder left under <home>/tmp
	f := newFixture(t, "")
	dir := leaveReadOnlyTmpFolder(t, f, "7")

	// When the engine recovers and its clean-ups have been tried
	if err := f.engine.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	f.engine.WaitForCleanups()

	// Then the folder is gone
	assertGone(t, dir)
}

func TestRecover_LogsATmpFolderItCannotRemoveAndRemovesTheOthers(t *testing.T) {
	// Given folders 1, 2 and 3 left under <home>/tmp, a filesystem refusing to remove 2, and an engine and its work
	// logging to a buffer
	f := newFixture(t, "")
	dirs := []string{leaveReadOnlyTmpFolder(t, f, "1"), leaveReadOnlyTmpFolder(t, f, "2"), leaveReadOnlyTmpFolder(t, f, "3")}
	failTmpRemovalOf(t, f.engine, "2", errors.New("device busy"))
	var logs bytes.Buffer
	f.engine.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	workOf(t, f.engine).Logger = f.engine.Logger

	// When the engine recovers and its clean-ups have been tried
	err := f.engine.Recover(t.Context())
	f.engine.WaitForCleanups()
	// Then it returns nil, logs the failed removal of 2 and removes 1 and 3
	if err != nil {
		t.Fatalf("Recover: %v, want nil", err)
	}
	logged := logs.String()
	if !strings.Contains(logged, `level=ERROR msg="remove leftover temporary folder" path=`+dirs[1]+" ") {
		t.Errorf("logs = %s, want the failed removal of %s", logged, dirs[1])
	}
	assertGone(t, dirs[0])
	assertGone(t, dirs[2])
}

func TestRecover_LeavesTheTargetOfAHomeTmpThatIsALink(t *testing.T) {
	// Given <home>/tmp a link to an outside folder holding a read-only folder with a file
	f := newFixture(t, "")
	outside := t.TempDir()
	inner := filepath.Join(outside, "7")
	mustWrite(t, filepath.Join(inner, "file"), "keep")
	if err := os.Chmod(inner, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(inner, 0o700) })
	if err := os.Symlink(outside, filepath.Join(f.home, "tmp")); err != nil {
		t.Fatal(err)
	}

	// When the engine recovers
	if err := f.engine.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	// Then the outside folder's file and mode are unchanged
	assertContent(t, filepath.Join(inner, "file"), "keep")
	if info, err := os.Stat(inner); err != nil || info.Mode().Perm() != 0o555 {
		t.Errorf("stat %s: %v, %v, want mode 555 kept", inner, info, err)
	}
}

func TestRecover_EndsTheJobsLeftTakenAndUntaken(t *testing.T) {
	t.Parallel()

	// Given G-1 with a run left running and two jobs of it left by an earlier process, one taken and one untaken
	f := newFixture(t, "")
	startRunningRun(t, f)
	runID := detail(t, f.store).Run.ID
	var left []int64
	for range 2 {
		id, err := f.store.CreateJob(t.Context(), runID, []byte(`{}`), now.Add(-time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		left = append(left, id)
	}
	if _, ok, err := f.store.TakeJob(t.Context(), "local", []int64{runID}, now.Add(time.Hour)); err != nil || !ok {
		t.Fatalf("take = %t, %v", ok, err)
	}

	// When the engine recovers
	if err := f.engine.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	// Then both jobs have ended, whatever jobs the clean-ups Recover starts add to the run
	jobs, err := f.store.JobsOfRun(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	ended := map[int64]bool{}
	for _, j := range jobs {
		ended[j.ID] = j.Ended
	}
	want := map[int64]bool{left[0]: true, left[1]: true}
	got := map[int64]bool{left[0]: ended[left[0]], left[1]: ended[left[1]]}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("ended (-want +got):\n%s", diff)
	}
}

func TestRecover_LetsARetryGoOnFromTheUnrecordedBranchAfterASecondRestartBeforeAnyRunnerWasAnnounced(t *testing.T) {
	t.Parallel()

	// Given G-1 with a run left running whose worktree committed on the branch before the branch was recorded, an
	// engine that recovered it with no runner announced and then stopped, and a claude that notes the commit it starts
	// on
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	startRunningRun(t, f)
	worktree := filepath.Join(f.home, "checkouts", "G-1")
	gitIn(t, f.clone, "worktree", "add", "--quiet", "-b", branch, worktree)
	gitIn(t, worktree, "-c", "user.name=test", "-c", "user.email=test", "commit", "--quiet", "--allow-empty",
		"-m", "stopped run")
	stopped := strings.TrimSpace(gitIn(t, worktree, "rev-parse", "HEAD"))
	seen := filepath.Join(t.TempDir(), "seen")
	fakeClaudeScript(t, f.engine, "git rev-parse HEAD > '"+seen+"'\nfinish_ok\ncat '"+testdataPath(t, "success.jsonl")+"'")
	if err := f.engine.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	// When a restarted engine with a runner recovers, G-1 is retried and the engine runs once
	restarted := restartedEngine(t, f)
	if err := restarted.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if err := restarted.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	runOnce(t, restarted)

	// Then the retry started on the stopped run's commit and ended done
	data, err := os.ReadFile(seen)
	if err != nil {
		t.Fatalf("read the commit the retry saw: %v", err)
	}
	if got := strings.TrimSpace(string(data)); got != stopped {
		t.Errorf("retry started on %s, want the stopped run's commit %s", got, stopped)
	}
	if d := detail(t, f.store); d.Run.Status != factory.RunDone {
		t.Errorf("retry run = %+v, want done", d.Run)
	}
}

// grantAcrossRestart grants run runID PR #12 with comment_pr at f's gateway until an hour from now, and restarts the
// gateway over its grants.
func grantAcrossRestart(t *testing.T, f fixture, runID int64) {
	t.Helper()
	grant := factory.RunGrant{
		RunID: runID, Repo: "Acme/Widgets", PR: 12, Tools: []string{"comment_pr"}, Until: time.Now().Add(time.Hour),
	}
	if err := f.engine.Remote.GrantRun(t.Context(), grant); err != nil {
		t.Fatal(err)
	}
	f.gateway.restart(t)
}

func TestRecover_EndsTheGrantOfARunningRunThatTheGatewayKeptAcrossTheRestart(t *testing.T) {
	t.Parallel()

	// Given G-1 with a run left running whose grant the restarted gateway kept
	f := newFixture(t, "")
	startRunningRun(t, f)
	runID := detail(t, f.store).Run.ID
	grantAcrossRestart(t, f, runID)

	// When the engine recovers
	if err := f.engine.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	// Then the run's key is refused at the gateway
	err := f.gateway.engineClient().ForRun(runID, f.gateway.RunAPIAuthorization(runID)).
		CreateComment(t.Context(), "acme/widgets", 12, "late")
	var refused *gateway.NotGrantedError
	if !errors.As(err, &refused) {
		t.Errorf("err = %v, want a *gateway.NotGrantedError", err)
	}
}

func TestRecover_EndsTheGrantOfARunningSpawnThatTheGatewayKeptAcrossTheRestart(t *testing.T) {
	t.Parallel()

	// Given G-1 at build waiting on a review left running, whose grant the restarted gateway kept
	f := newFixture(t, "")
	withSpawns(t, f)
	review := spawnerWaitingOn(t, f, true)
	grantAcrossRestart(t, f, review)

	// When the engine recovers
	if err := f.engine.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	// Then the review's key is refused at the gateway
	err := f.gateway.engineClient().ForRun(review, f.gateway.RunAPIAuthorization(review)).
		CreateComment(t.Context(), "acme/widgets", 12, "late")
	var refused *gateway.NotGrantedError
	if !errors.As(err, &refused) {
		t.Errorf("err = %v, want a *gateway.NotGrantedError", err)
	}
}

func TestRecover_EndsAGrantTheGatewayKeptForARunThatIsNoLongerRunning(t *testing.T) {
	t.Parallel()

	// Given a run that is not running, whose grant the restarted gateway kept as its end could not be kept before
	f := newFixture(t, "")
	const ended = 99
	grantAcrossRestart(t, f, ended)

	// When the engine recovers
	if err := f.engine.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	// Then the run's key is refused at the gateway
	err := f.gateway.engineClient().ForRun(ended, f.gateway.RunAPIAuthorization(ended)).
		CreateComment(t.Context(), "acme/widgets", 12, "late")
	var refused *gateway.NotGrantedError
	if !errors.As(err, &refused) {
		t.Errorf("err = %v, want a *gateway.NotGrantedError", err)
	}
}

// failingEndAll is a Remote whose first fails calls of EndAllRuns fail without reaching the gateway; it counts every
// call.
type failingEndAll struct {
	engine.Remote
	fails int64
	calls *atomic.Int64
}

func (f failingEndAll) EndAllRuns(ctx context.Context) error {
	if f.calls.Add(1) <= f.fails {
		return errors.New("the gateway answered: the gateway is closing")
	}
	return f.Remote.EndAllRuns(ctx)
}

func TestRecover_EndsEveryGrantAgainOnTheNextPassWhenItFailedAndThenNoMore(t *testing.T) {
	t.Parallel()

	// Given G-1, a claude that finishes, and a gateway whose first end of every grant fails
	f := newFixture(t, "")
	fakeClaude(t, f.engine, "")
	calls := &atomic.Int64{}
	f.engine.Remote = failingEndAll{Remote: f.engine.Remote, fails: 1, calls: calls}

	// When the engine recovers and runs once, through several passes
	if err := f.engine.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then every grant was ended once more, which worked, and not again after it, so G-1's run kept its grant
	if got := calls.Load(); got != 2 {
		t.Errorf("EndAllRuns calls = %d, want 2", got)
	}
	if d := detail(t, f.store); d.Run == nil || d.Run.Status != factory.RunDone {
		t.Errorf("run = %+v, want done", d.Run)
	}
}

func TestRunOnce_LeavesAWorkItemWaitingWhileEndingEveryGrantAgainStillFails(t *testing.T) {
	t.Parallel()

	// Given G-1, a claude that finishes, and a gateway whose end of every grant fails ten times
	f := newFixture(t, "")
	fakeClaude(t, f.engine, "")
	f.engine.Remote = failingEndAll{Remote: f.engine.Remote, fails: 10, calls: &atomic.Int64{}}

	// When the engine recovers and runs once, while ending every grant fails again
	if err := f.engine.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then G-1 has no run yet, so it starts once ending every grant works
	if d := detail(t, f.store); d.Run != nil {
		t.Errorf("run = %+v, want none", d.Run)
	}
}

func TestRecover_RefusesAnEarlierRunsKeyOnceEndingEveryGrantAgainWorked(t *testing.T) {
	t.Parallel()

	// Given a run of an earlier process whose grant the restarted gateway kept, and a gateway whose first end of every
	// grant fails
	f := newFixture(t, "")
	fakeClaude(t, f.engine, "")
	const ended = 99
	grantAcrossRestart(t, f, ended)
	f.engine.Remote = failingEndAll{Remote: f.engine.Remote, fails: 1, calls: &atomic.Int64{}}

	// When the engine recovers and runs once
	if err := f.engine.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the earlier run's key is refused at the gateway
	err := f.gateway.engineClient().ForRun(ended, f.gateway.RunAPIAuthorization(ended)).
		CreateComment(t.Context(), "acme/widgets", 12, "late")
	var refused *gateway.NotGrantedError
	if !errors.As(err, &refused) {
		t.Errorf("err = %v, want a *gateway.NotGrantedError", err)
	}
}

func TestRecover_DoesNotEndEveryGrantAgainWhenItWorked(t *testing.T) {
	t.Parallel()

	// Given G-1, a claude that finishes, and a gateway that ends every grant
	f := newFixture(t, "")
	fakeClaude(t, f.engine, "")
	calls := &atomic.Int64{}
	f.engine.Remote = failingEndAll{Remote: f.engine.Remote, calls: calls}

	// When the engine recovers and runs once
	if err := f.engine.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then every grant was ended only at Recover
	if got := calls.Load(); got != 1 {
		t.Errorf("EndAllRuns calls = %d, want 1", got)
	}
}
