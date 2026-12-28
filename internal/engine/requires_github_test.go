package engine_test

import (
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/gitremote"
	"github.com/schematicx/schematicx/internal/sqlite"
)

// aliceThread is a review threads answer with alice's unanswered thread on made.txt line 1.
var aliceThread = reviewThreadsAnswer(`{"author":{"login":"alice"},"body":"Rename this."}`)

// githubRequiring makes f's factory check → end on done, which requires requires, or → build on other, with G-1 at
// check and its PR #5 open at head abc on gh, trusting alice, with the token's login factory-bot.
func githubRequiring(t *testing.T, f fixture, requires factory.Requires, gh *mergeGitHub) {
	t.Helper()
	withStations(t, f,
		station("check", factory.Next{
			Outcomes: map[string]string{"done": factory.End, "other": "build"},
			Requires: map[string]*factory.Requires{"done": &requires},
		}),
		station("build", to(factory.End)),
	)
	setPR(t, f, 5)
	gh.pull = mergePull(branch, "open", false)
	f.runner.Pulls = githubClient(t, gh)
	f.runner.Trust = github.NewTrust("factory-bot", []string{"alice"})
}

// finishDoneOnce runs G-1's agent, which finishes with done and stops, and answers what finish answered.
func finishDoneOnce(t *testing.T, f fixture) toolAnswer {
	t.Helper()
	out := filepath.Join(t.TempDir(), "answer")
	scriptedClaude(t, f.runner, `finish '{"outcome":"done","summary":"Did it.","short":"did it"}' '`+out+"'", finishWith("done"))
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	return readToolAnswer(t, out)
}

func TestFinish_RefusesAnExitRequiringAnsweredThreadsWhileATrustedReviewersThreadIsOpen(t *testing.T) {
	t.Parallel()

	// Given G-1 at check, whose done requires answered threads, and alice's open thread on made.txt:1
	f := newFixture(t, "")
	githubRequiring(t, f, factory.Requires{ThreadsAnswered: true}, &mergeGitHub{threads: aliceThread})

	// When G-1's agent finishes with done
	answer := finishDoneOnce(t, f)

	// Then finish is refused naming the thread by path:line and author, and G-1 stays at check, not held
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "made.txt:1 by alice") {
		t.Errorf("answer = %+v, want isError naming made.txt:1 by alice", answer)
	}
	if d := detail(t, f.store); d.Item.Station != "check" || d.WaitFor != "" {
		t.Errorf("G-1 at %q waiting for %q, want at check, not waiting", d.Item.Station, d.WaitFor)
	}
}

func TestFinish_LeavesThroughAnExitRequiringAnsweredThreadsWhenNoneIsOpen(t *testing.T) {
	t.Parallel()

	// Given G-1 at check, whose done requires answered threads, and a PR without threads
	f := newFixture(t, "")
	githubRequiring(t, f, factory.Requires{ThreadsAnswered: true}, &mergeGitHub{})

	// When G-1's agent finishes with done
	answer := finishDoneOnce(t, f)

	// Then finish is accepted and the run leads to end
	if answer.IsError {
		t.Errorf("answer = %+v, want accepted", answer)
	}
	want := []visit{{Station: "check", Number: 1, Status: factory.RunDone, Outcome: "done", Next: factory.End}}
	if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
}

func TestFinish_RefusesAnExitRequiringAnsweredThreadsWhileTheTokensLoginIsUnknown(t *testing.T) {
	t.Parallel()

	// Given G-1 at check, whose done requires answered threads, a PR without threads, and the token's login unknown
	f := newFixture(t, "")
	githubRequiring(t, f, factory.Requires{ThreadsAnswered: true}, &mergeGitHub{})
	f.runner.Trust = github.NewTrust("", []string{"alice"})

	// When G-1's agent finishes with done
	answer := finishDoneOnce(t, f)

	// Then finish is refused saying the login could not be read, and G-1 stays at check
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "the token's own login could not be read") {
		t.Errorf("answer = %+v, want isError saying the token's login could not be read", answer)
	}
	if d := detail(t, f.store); d.Item.Station != "check" {
		t.Errorf("G-1 at %q, want check", d.Item.Station)
	}
}

func TestFinish_RefusesAnExitRequiringPassedChecksNamingTheFailedCheck(t *testing.T) {
	t.Parallel()

	// Given G-1 at check, whose done requires passed checks, with test failed on the head
	f := newFixture(t, "")
	githubRequiring(t, f, factory.Requires{ChecksPassed: true}, &mergeGitHub{checkRuns: [][]map[string]any{{
		checkRun("build", "completed", "success"), checkRun("test", "completed", "failure"),
	}}})

	// When G-1's agent finishes with done
	answer := finishDoneOnce(t, f)

	// Then finish is refused naming test, and G-1 stays at check, not held
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "the check test failed") {
		t.Errorf("answer = %+v, want isError naming the failed check test", answer)
	}
	if d := detail(t, f.store); d.Item.Station != "check" || d.WaitFor != "" {
		t.Errorf("G-1 at %q waiting for %q, want at check, not waiting", d.Item.Station, d.WaitFor)
	}
}

func TestFinish_RefusesToHoldForRunningChecksWhileThePushingWorktreeHasUncommittedChanges(t *testing.T) {
	t.Parallel()

	// Given G-1 at check, which lists push_branch and whose done requires passed checks, with build running on the
	// head, and an agent that leaves an uncommitted file before it finishes with done
	f := newFixture(t, "")
	githubRequiring(t, f, factory.Requires{ChecksPassed: true}, &mergeGitHub{
		checkRuns: [][]map[string]any{{checkRun("build", "in_progress", "")}},
	})
	check := &f.runner.Definition.Current().Factories[0].Stations[0]
	check.Tools = append(check.Tools, factory.Tool{Name: "push_branch"})
	out := filepath.Join(t.TempDir(), "answer")
	scriptedClaude(t, f.runner, "echo made > made.txt\n"+
		`finish '{"outcome":"done","summary":"Did it.","short":"did it"}' '`+out+"'")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then finish is refused naming the uncommitted changes, and G-1 is not held
	answer := readToolAnswer(t, out)
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "uncommitted changes") {
		t.Errorf("answer = %+v, want isError naming the uncommitted changes", answer)
	}
	if d := detail(t, f.store); d.WaitFor != "" {
		t.Errorf("G-1 waits for %q, want not held", d.WaitFor)
	}
}

func TestFinish_HoldsTheWorkItemWhileTheChecksAnExitRequiresStillRunThenRunsItsAgentAgain(t *testing.T) {
	t.Parallel()

	// Given G-1 at check, whose done requires passed checks, with build running on the head and later succeeding
	f := newFixture(t, "")
	gh := &mergeGitHub{checkRuns: [][]map[string]any{
		{checkRun("build", "in_progress", "")},
		{checkRun("build", "completed", "success")},
	}}
	githubRequiring(t, f, factory.Requires{ChecksPassed: true}, gh)
	answer := finishDoneOnce(t, f)
	if d := detail(t, f.store); d.Item.Station != "check" || d.WaitFor != factory.WaitPRSettled || d.Run == nil ||
		d.Run.Status != factory.RunDone {
		t.Fatalf("G-1 at %s waits for %q with run %+v, want a done run held at check for pr_settled",
			d.Item.Station, d.WaitFor, d.Run)
	}
	if !strings.Contains(answer.Content[0].Text, "still running (build)") {
		t.Errorf("answer = %+v, want it to name the running build", answer)
	}

	// When the runner checks the waits once the check finished, and runs G-1's next agent, which finishes with done
	checkWaits(t, f.runner)
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the held run led back to check, and a second agent there left through done
	want := []visit{
		{Station: "check", Number: 1, Status: factory.RunDone, Next: "check"},
		{Station: "check", Number: 2, Status: factory.RunDone, Outcome: "done", Next: factory.End},
	}
	if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
}

func TestCheckWaits_ARestartedRunnerEndsAHoldForTheChecksAnExitRequires(t *testing.T) {
	t.Parallel()

	// Given G-1 held at check by one runner while the checks its done requires ran, which then succeeded
	f := newFixture(t, "")
	gh := &mergeGitHub{checkRuns: [][]map[string]any{
		{checkRun("build", "in_progress", "")},
		{checkRun("build", "completed", "success")},
	}}
	githubRequiring(t, f, factory.Requires{ChecksPassed: true}, gh)
	finishDoneOnce(t, f)

	// When a new runner on a newly opened store of the same database recovers and checks the waits once
	s, err := sqlite.Open(t.Context(), f.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	restarted := &engine.Engine{
		Store: s, Definition: f.runner.Definition, Repos: f.runner.Repos, Home: f.runner.Home,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: f.runner.Now, ClaudeCommand: f.runner.ClaudeCommand, Pulls: f.runner.Pulls,
		Remote: gitremote.Git{},
	}
	if err := restarted.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	checkWaits(t, restarted)

	// Then G-1 is back at check with a queued run of its agent
	want := []visit{
		{Station: "check", Number: 1, Status: factory.RunDone, Next: "check"},
		{Station: "check", Number: 2, Status: factory.RunQueued},
	}
	if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
}

func TestFinish_RefusesWithoutHoldingWhenAnExitHasAnOpenThreadAndRunningChecks(t *testing.T) {
	t.Parallel()

	// Given G-1 at check, whose done requires answered threads and passed checks, with alice's open thread and build
	// still running
	f := newFixture(t, "")
	githubRequiring(t, f, factory.Requires{ThreadsAnswered: true, ChecksPassed: true}, &mergeGitHub{
		threads: aliceThread, checkRuns: [][]map[string]any{{checkRun("build", "in_progress", "")}},
	})

	// When G-1's agent finishes with done
	answer := finishDoneOnce(t, f)

	// Then finish is refused naming both the thread and the running build, and G-1 is not held
	text := answer.Content[0].Text
	if !answer.IsError || !strings.Contains(text, "made.txt:1 by alice") || !strings.Contains(text, "running (build)") {
		t.Errorf("answer = %+v, want isError naming the thread and the running build", answer)
	}
	if d := detail(t, f.store); d.Item.Station != "check" || d.WaitFor != "" {
		t.Errorf("G-1 at %q waiting for %q, want at check, not waiting", d.Item.Station, d.WaitFor)
	}
}

func TestFinish_RefusesAnExitWhoseGitHubReadFailsCountingNoConditionAsMet(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		requires factory.Requires
		gh       *mergeGitHub
	}{
		{"threads", factory.Requires{Approved: []string{"altair"}, ThreadsAnswered: true}, &mergeGitHub{threadsDown: true}},
		{"checks", factory.Requires{Approved: []string{"altair"}, ChecksPassed: true}, &mergeGitHub{checksDown: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given G-1 at check, whose done requires altair's approval, which is kept, and the case's condition,
			// whose read fails
			f := newFixture(t, "")
			githubRequiring(t, f, tt.requires, tt.gh)
			keepReviews(t, f, keptReview{"altair", "approve", "abc"})

			// When G-1's agent finishes with done
			answer := finishDoneOnce(t, f)

			// Then finish is refused saying the read failed and no condition counts as met, and G-1 stays at check
			text := answer.Content[0].Text
			if !answer.IsError || !strings.Contains(text, "could not be read from GitHub") ||
				!strings.Contains(text, "no condition counts as met") {
				t.Errorf("answer = %+v, want isError saying the read failed and nothing counts as met", answer)
			}
			if d := detail(t, f.store); d.Item.Station != "check" || d.WaitFor != "" {
				t.Errorf("G-1 at %q waiting for %q, want at check, not waiting", d.Item.Station, d.WaitFor)
			}
		})
	}
}

func TestFinish_RefusesAnExitRequiringPassedChecksWithoutAGitHubClient(t *testing.T) {
	t.Parallel()

	// Given G-1 at check, whose done requires passed checks, and no GitHub client
	f := newFixture(t, "")
	githubRequiring(t, f, factory.Requires{ChecksPassed: true}, &mergeGitHub{})
	f.runner.Pulls = nil

	// When G-1's agent finishes with done
	answer := finishDoneOnce(t, f)

	// Then finish is refused saying no GitHub client is set up
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "no GitHub client is set up") {
		t.Errorf("answer = %+v, want isError saying no GitHub client is set up", answer)
	}
}

func TestFinish_RefusesAnExitRequiringAnsweredThreadsWhileTheOpenThreadIsOnTheSecondPage(t *testing.T) {
	t.Parallel()

	// Given G-1 at check, whose done requires answered threads, a first page of 100 threads all resolved or answered,
	// and alice's open thread on later.txt:7 on the second page
	f := newFixture(t, "")
	pages := openThreadOnSecondPage()
	githubRequiring(t, f, factory.Requires{ThreadsAnswered: true}, &mergeGitHub{threadPages: &pages})

	// When G-1's agent finishes with done
	answer := finishDoneOnce(t, f)

	// Then finish is refused naming the thread on the second page, and G-1 stays at check, not held
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "later.txt:7 by alice") {
		t.Errorf("answer = %+v, want isError naming later.txt:7 by alice", answer)
	}
	if d := detail(t, f.store); d.Item.Station != "check" || d.WaitFor != "" {
		t.Errorf("G-1 at %q waiting for %q, want at check, not waiting", d.Item.Station, d.WaitFor)
	}
}

func TestFinish_RefusesAnExitRequiringAnsweredThreadsWhenTheSecondPageFails(t *testing.T) {
	t.Parallel()

	// Given G-1 at check, whose done requires answered threads, a first page of 100 threads all resolved or answered,
	// and GitHub failing the second page
	f := newFixture(t, "")
	pages := openThreadOnSecondPage()
	pages.down = 2
	githubRequiring(t, f, factory.Requires{ThreadsAnswered: true}, &mergeGitHub{threadPages: &pages})

	// When G-1's agent finishes with done
	answer := finishDoneOnce(t, f)

	// Then finish is refused saying the read failed, and G-1 stays at check
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "could not be read from GitHub") {
		t.Errorf("answer = %+v, want isError saying the read failed", answer)
	}
	if d := detail(t, f.store); d.Item.Station != "check" || d.WaitFor != "" {
		t.Errorf("G-1 at %q waiting for %q, want at check, not waiting", d.Item.Station, d.WaitFor)
	}
}
