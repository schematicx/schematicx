package engine_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/engine/fakeclaude"
	"github.com/schematicx/schematicx/internal/gateway"
	"github.com/schematicx/schematicx/internal/runner"
	"github.com/schematicx/schematicx/internal/sqlite"
)

func TestPushBranch_RefusesABranchThatIsNotTheWorkItemsOwnAndSendsNothingToOrigin(t *testing.T) {
	t.Parallel()

	// Given an open PR, and a branch named G-1's bare prefix, which is no work item's own but sorts first among G-1's
	const notOwn = "schematicx/G-1-"
	f := pushFixture(t, &pullsGitHub{pulls: []map[string]any{ghPull(5, "open", false)}})
	before := gitIn(t, f.origin, "for-each-ref", "--format=%(refname) %(objectname)")

	// When the agent checks that branch out, commits on it and calls push_branch
	answer := pushBranchRun(t, f, "git checkout -q -b "+notOwn+" && "+commitScript("/dev/null"), "{}")

	// Then the answer refuses the branch as not the work item's own, and origin's refs are unchanged
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, notOwn+" is not the work item's own branch") {
		t.Errorf("answer = %+v, want a refusal naming %s as not the work item's own branch", answer, notOwn)
	}
	if after := gitIn(t, f.origin, "for-each-ref", "--format=%(refname) %(objectname)"); after != before {
		t.Errorf("origin's refs = %q, want them unchanged at %q", after, before)
	}
}

func TestPushBranch_AnswersTheCommitItSentWhenTheBranchMovesDuringThePush(t *testing.T) {
	t.Parallel()

	// Given PR #5 open, and a pre-push hook that commits on the branch once, while the first push runs
	f := pushFixture(t, &pullsGitHub{pulls: []map[string]any{ghPull(5, "open", false)}})
	dir := t.TempDir()
	hooks, moved := filepath.Join(f.clone, ".git", "hooks"), filepath.Join(dir, "moved")
	fakeclaude.WriteExecutable(t, filepath.Join(hooks, "pre-push"), "#!/bin/sh\n[ -e '"+moved+"' ] || "+
		"{ touch '"+moved+"' && git -c user.name=t -c user.email=t commit -q --allow-empty -m moved; }\n")
	// A core.hooksPath in the user's global git config would otherwise bypass the clone's hooks.
	gitIn(t, f.clone, "config", "core.hooksPath", hooks)
	head, out := filepath.Join(dir, "head"), filepath.Join(dir, "answer")

	// When the agent commits and calls push_branch, in its first turn only, as the hook's commit makes it go on
	fakeClaudeStream(t, f.engine, "success.jsonl", "if [ ! -e '"+out+"' ]; then "+commitScript(head)+
		" && tool push_branch '{}' '"+out+"'; fi")
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the answer names the agent's commit, not the one the hook made after the push had begun
	commit := readFileTrimmed(t, head)
	if answer := readToolAnswer(t, out); answer.IsError || !strings.Contains(answer.Content[0].Text, "Pushed "+commit+" ") {
		t.Errorf("answer = %+v, want it to name the pushed commit %s", answer, commit)
	}
}

func TestPushBranch_AnEngineWithNoRemoteRefusesItAndSendsNothingToOrigin(t *testing.T) {
	t.Parallel()

	// Given G-1 with an open PR, whose first run made its branch and failed, an engine on the same database with no
	// Remote, and a claude that commits and calls push_branch in the next run
	f := pushFixture(t, &pullsGitHub{pulls: []map[string]any{ghPull(5, "open", false)}})
	out := filepath.Join(t.TempDir(), "answer")
	scriptedClaude(t, f.engine, "exit 1", commitScript("/dev/null")+" && tool push_branch '{}' '"+out+"'", "exit 1")
	runOnce(t, f.engine)
	s, err := sqlite.Open(t.Context(), f.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	bare := &engine.Engine{
		Store: s, Definition: f.engine.Definition, Repos: f.engine.Repos,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: f.engine.Now,
		Pulls: f.engine.Pulls,
	}
	serveMCP(t, s, bare)
	restartJobs(t, f, bare, config.DefaultMaxWorking)
	before := gitIn(t, f.origin, "for-each-ref", "--format=%(refname) %(objectname)")

	// When the engine with no Remote retries G-1 and runs once
	if err := bare.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	runOnce(t, bare)

	// Then push_branch is refused naming the missing remote, and origin's refs are unchanged
	answer := readToolAnswer(t, out)
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "no remote is set up") {
		t.Errorf("answer = %+v, want a refusal saying no remote is set up", answer)
	}
	if after := gitIn(t, f.origin, "for-each-ref", "--format=%(refname) %(objectname)"); after != before {
		t.Errorf("origin's refs = %q, want them unchanged at %q", after, before)
	}
}

func TestOpenPR_AnEngineWithNoRemoteRefusesItAndSendsNothingToOrigin(t *testing.T) {
	t.Parallel()

	// Given G-1, whose first run made its branch and failed, an engine on the same database with no Remote, and a
	// claude that commits and calls open_pr in the next run
	gh := &pullsGitHub{}
	f := prFixture(t, gh)
	out := filepath.Join(t.TempDir(), "answer")
	scriptedClaude(t, f.engine, "exit 1", commitScript("/dev/null")+" && tool open_pr '{}' '"+out+"'", "exit 1")
	runOnce(t, f.engine)
	s, err := sqlite.Open(t.Context(), f.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	bare := &engine.Engine{
		Store: s, Definition: f.engine.Definition, Repos: f.engine.Repos,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: f.engine.Now,
		Pulls: f.engine.Pulls,
	}
	serveMCP(t, s, bare)
	restartJobs(t, f, bare, config.DefaultMaxWorking)
	before := gitIn(t, f.origin, "for-each-ref", "--format=%(refname) %(objectname)")

	// When the engine with no Remote retries G-1 and runs once
	if err := bare.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	runOnce(t, bare)

	// Then open_pr is refused naming the missing remote, origin's refs are unchanged and no pull request is created
	answer := readToolAnswer(t, out)
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "no remote is set up") {
		t.Errorf("answer = %+v, want a refusal saying no remote is set up", answer)
	}
	if after := gitIn(t, f.origin, "for-each-ref", "--format=%(refname) %(objectname)"); after != before {
		t.Errorf("origin's refs = %q, want them unchanged at %q", after, before)
	}
	gh.mu.Lock()
	defer gh.mu.Unlock()
	for _, req := range gh.requests {
		if req.Method == http.MethodPost {
			t.Errorf("GitHub got %s %s, want no pull request created", req.Method, req.Path)
		}
	}
}

func TestPushBranch_AnswersAnUnknownOutcomeWhenTheHandOversAnswerIsLostAndPushesWhenCalledAgain(t *testing.T) {
	t.Parallel()

	// Given PR #5 open, a runner that loses the first hand-over's answer, actions answered within 5 s, and a claude
	// that, in its first turn, commits and calls push_branch twice, then finishes
	f := pushFixture(t, &pullsGitHub{pulls: []map[string]any{ghPull(5, "open", false)}})
	f.engine.ActionLimit = 5 * time.Second
	gate := newGatedActions(f.engine)
	gate.drop = func(req runner.ActionRequest, nth int) bool { return req.Kind == runner.ActionHandOver && nth == 1 }
	f.stopJobs()
	f.stopJobs = runJobsThrough(t, f.engine, config.DefaultMaxWorking, gate)
	dir := t.TempDir()
	head, first, second := filepath.Join(dir, "head"), filepath.Join(dir, "first"), filepath.Join(dir, "second")
	fakeClaude(t, f.engine, "if [ ! -e '"+first+"' ]; then "+commitScript(head)+"\ntool push_branch '{}' '"+first+
		"'\ntool push_branch '{}' '"+second+"'\nfi")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the first call answers that the push's outcome is unknown, each call handed over once, the gateway got the
	// commit at most once, and the second call pushed it to origin
	if answer := readToolAnswer(t, first); !answer.IsError || !strings.Contains(answer.Content[0].Text,
		"outcome is unknown") {
		t.Errorf("first answer = %+v, want that the push's outcome is unknown", answer)
	}
	if n := gate.takes(runner.ActionHandOver); n != 2 {
		t.Errorf("the runner handed over %d times, want once per call", n)
	}
	if n := f.gateway.received(); n > 1 {
		t.Errorf("the gateway got %d packs, want at most 1", n)
	}
	commit := readFileTrimmed(t, head)
	if answer := readToolAnswer(t, second); answer.IsError || !strings.Contains(answer.Content[0].Text,
		fmt.Sprintf("Pushed %s to %s", commit, branch)) {
		t.Errorf("second answer = %+v, want %s pushed", answer, commit)
	}
	if got := originBranch(t, f); got != commit {
		t.Errorf("origin's %s = %s, want %s", branch, got, commit)
	}
}

func TestPushBranch_GivesTheHandOverNoLongerThanTheRunsTimeLimit(t *testing.T) {
	t.Parallel()

	// Given PR #5 open, a station whose time limit is 2 minutes, no action limit set, and a claude that commits and
	// calls push_branch
	f := pushFixture(t, &pullsGitHub{pulls: []map[string]any{ghPull(5, "open", false)}})
	f.engine.Definition.Current().Factories[0].Stations[0].TimeLimit = 2 * time.Minute
	gate := newGatedActions(f.engine)
	f.stopJobs()
	f.stopJobs = runJobsThrough(t, f.engine, config.DefaultMaxWorking, gate)
	dir := t.TempDir()
	head, answer := filepath.Join(dir, "head"), filepath.Join(dir, "answer")
	fakeClaude(t, f.engine, "if [ ! -e '"+answer+"' ]; then "+commitScript(head)+"\ntool push_branch '{}' '"+answer+
		"'\nfi")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the runner got the hand-over with a time limit of at most the run's 2 minutes
	for {
		req := receive(t, gate.taken, "hand-over")
		if req.Kind != runner.ActionHandOver {
			continue
		}
		if req.TimeLimit > 2*time.Minute {
			t.Errorf("the hand-over's time limit = %v, want at most the run's %v", req.TimeLimit, 2*time.Minute)
		}
		return
	}
}

// losingPushAnswers is a Remote whose pushes reach the gateway and whose answers are lost on the way back.
type losingPushAnswers struct{ engine.Remote }

func (l losingPushAnswers) Push(ctx context.Context, repo string, runID int64, ref, branch, commit string) error {
	if err := l.Remote.Push(ctx, repo, runID, ref, branch, commit); err != nil {
		return err
	}
	return &gateway.OutcomeUnknownError{Method: http.MethodPost, Path: "push", Err: errors.New("answer lost")}
}

func TestPushBranch_AnswersAnUnknownOutcomeWhenThePushsAnswerIsLost(t *testing.T) {
	t.Parallel()

	// Given an open PR, and a gateway whose push reaches origin and whose answer is lost
	f := pushFixture(t, &pullsGitHub{pulls: []map[string]any{ghPull(5, "open", false)}})
	f.engine.Remote = losingPushAnswers{Remote: f.engine.Remote}

	// When the agent commits and calls push_branch
	answer := pushBranchRun(t, f, commitScript("/dev/null"), "{}")

	// Then it is answered that the push's outcome is unknown
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "outcome is unknown") {
		t.Errorf("answer = %+v, want that the push's outcome is unknown", answer)
	}
}
