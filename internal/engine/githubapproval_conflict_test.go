package engine_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
)

// conflictMention is what the prompt of the agent after a hold ended by a conflict says of PR #5.
const conflictMention = "pull request #5 had conflicts with its base"

// heldAtCheckEvent is the data of the event entry that ends the run of G-1's agent held at check.
func heldAtCheckEvent(t *testing.T, f fixture) map[string]any {
	t.Helper()
	held, err := f.store.AgentRun(t.Context(), "G", 1, "check", 1)
	if err != nil {
		t.Fatalf("read the held run: %v", err)
	}
	if len(held.Entries) == 0 || held.Entries[len(held.Entries)-1].Kind != factory.KindEvent {
		t.Fatalf("held run entries = %+v, want an event entry last", held.Entries)
	}
	var data map[string]any
	if err := json.Unmarshal(held.Entries[len(held.Entries)-1].Data, &data); err != nil {
		t.Fatal(err)
	}
	return data
}

// finishToBuildsNext is the finish of build's agent, whose station has the one next end.
const finishToBuildsNext = `finish '{"summary":"Built it.","short":"built it"}'`

var conflictAt = map[string]any{"event": "conflict", "pr": 5.0, "at": now.UTC().Format(time.RFC3339)}

func TestCheckWaits_EndsAHoldForAnOutsideReviewersApprovalAsConflictAndRunsTheStationsAgentAgain(t *testing.T) {
	t.Parallel()

	tests := map[string]map[string]any{
		"not mergeable":           conflictingPull(false, "dirty"),
		"a dirty mergeable state": conflictingPull(nil, "dirty"),
	}
	for name, pull := range tests {
		t.Run(name, func(t *testing.T) {
			// Given G-1 held at check for coderabbit's approval its done requires, and its PR #5 then conflicting
			f := newFixture(t, "")
			gh := &mergeGitHub{}
			approvalsRequiring(t, f, gh, "coderabbit")
			promptedClaude(t, f.engine, finishWith("done"), finishWith("other"), finishToBuildsNext)
			if err := f.engine.RunOnce(t.Context()); err != nil {
				t.Fatalf("RunOnce: %v", err)
			}
			assertHeldForApprovals(t, f)
			gh.setPull(pull)

			// When the engine checks the waits and runs G-1's next agent
			checkWaits(t, f.engine)
			data := heldAtCheckEvent(t, f)
			if err := f.engine.RunOnce(t.Context()); err != nil {
				t.Fatalf("RunOnce: %v", err)
			}

			// Then the held run ended with the conflict event of PR #5, and a second agent ran at check
			if diff := cmp.Diff(conflictAt, data); diff != "" {
				t.Errorf("event data (-want +got):\n%s", diff)
			}
			want := []visit{
				heldForApprovals,
				{Station: "check", Number: 2, Status: factory.RunDone, Outcome: "other", Next: "build"},
				{Station: "build", Number: 1, Status: factory.RunDone, Next: factory.End},
			}
			if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
				t.Errorf("runs (-want +got):\n%s", diff)
			}
		})
	}
}

func TestCheckWaits_EndsAHoldForAnOutsideReviewersApprovalAsConflictWhateverItsReviewsSay(t *testing.T) {
	t.Parallel()

	tests := map[string]func(gh *mergeGitHub){
		"coderabbit approved the head": func(gh *mergeGitHub) {
			gh.setReviews(ghReview(coderabbitLogin, "APPROVED", "abc"))
		},
		"the reviews read failing": func(gh *mergeGitHub) {
			gh.mu.Lock()
			gh.reviewsDown = true
			gh.mu.Unlock()
		},
	}
	for name, arrange := range tests {
		t.Run(name, func(t *testing.T) {
			// Given G-1 held at check for coderabbit's approval, its PR #5 then not mergeable, and the case's state
			f := newFixture(t, "")
			gh := &mergeGitHub{}
			approvalsRequiring(t, f, gh, "coderabbit")
			finishDoneOnce(t, f)
			gh.setPull(conflictingPull(false, "dirty"))
			arrange(gh)

			// When the engine checks the waits
			checkWaits(t, f.engine)

			// Then the held run ended with the conflict event of PR #5
			if diff := cmp.Diff(conflictAt, heldAtCheckEvent(t, f)); diff != "" {
				t.Errorf("event data (-want +got):\n%s", diff)
			}
		})
	}
}

func TestCheckWaits_KeepsAHoldForApprovalsOnGitHubWhileMergeabilityIsUnknownAndEndsItAsConflictOnceItIsNot(t *testing.T) {
	t.Parallel()

	// Given G-1 held at check for coderabbit's approval, and its PR #5 then of unknown mergeability
	f := newFixture(t, "")
	gh := &mergeGitHub{}
	approvalsRequiring(t, f, gh, "coderabbit")
	finishDoneOnce(t, f)
	gh.setPull(conflictingPull(nil, "unknown"))

	// When the engine checks the waits, then again once GitHub reports the PR as not mergeable
	checkWaits(t, f.engine)
	held, err := f.store.AgentRun(t.Context(), "G", 1, "check", 1)
	if err != nil {
		t.Fatalf("read the held run: %v", err)
	}
	assertHeldForApprovals(t, f)
	gh.setPull(conflictingPull(false, "dirty"))
	checkWaits(t, f.engine)

	// Then the first pass left G-1 held with no event entry, and the second ended the hold as conflict
	if n := len(held.Entries); n > 0 && held.Entries[n-1].Kind == factory.KindEvent {
		t.Errorf("held run's last entry after the first pass = %+v, want no event entry", held.Entries[n-1])
	}
	if diff := cmp.Diff(conflictAt, heldAtCheckEvent(t, f)); diff != "" {
		t.Errorf("event data (-want +got):\n%s", diff)
	}
}

func TestRunOnce_TellsTheAgentAfterAnApprovalsHoldEndedByAConflictAboutTheConflict(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		end      func(gh *mergeGitHub)
		mentions bool
	}{
		"ended by a conflict": {
			end:      func(gh *mergeGitHub) { gh.setPull(conflictingPull(false, "dirty")) },
			mentions: true,
		},
		"ended by changes requested": {
			end:      func(gh *mergeGitHub) { gh.setReviews(ghReview(coderabbitLogin, "CHANGES_REQUESTED", "abc")) },
			mentions: false,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			// Given G-1 held at check for coderabbit's approval, and the hold then ended by the case's cause
			f := newFixture(t, "")
			gh := &mergeGitHub{}
			approvalsRequiring(t, f, gh, "coderabbit")
			prompts := promptedClaude(t, f.engine, finishWith("done"), finishWith("other"), finishToBuildsNext)
			if err := f.engine.RunOnce(t.Context()); err != nil {
				t.Fatalf("RunOnce: %v", err)
			}
			tt.end(gh)
			checkWaits(t, f.engine)

			// When the engine runs G-1's next agent at check
			if err := f.engine.RunOnce(t.Context()); err != nil {
				t.Fatalf("RunOnce: %v", err)
			}

			// Then its prompt says PR #5 has conflicts with its base only when a conflict ended the hold
			got := prompts()
			if len(got) != 3 {
				t.Fatalf("prompts = %d, want check's two and build's", len(got))
			}
			if mentions := strings.Contains(strings.ToLower(got[1]), conflictMention); mentions != tt.mentions {
				t.Errorf("second prompt mentions the conflict = %v, want %v; prompt:\n%s", mentions, tt.mentions, got[1])
			}
		})
	}
}

func TestFinish_RefusesAnExitRequiringAnOutsideReviewersApprovalWhileThePRConflictsWithItsBase(t *testing.T) {
	t.Parallel()

	tests := map[string]map[string]any{
		"not mergeable":           conflictingPull(false, "dirty"),
		"a dirty mergeable state": conflictingPull(nil, "dirty"),
	}
	for name, pull := range tests {
		t.Run(name, func(t *testing.T) {
			// Given G-1 at check, whose done requires coderabbit's approval, which is missing, and its PR #5 conflicting
			f := newFixture(t, "")
			gh := &mergeGitHub{}
			approvalsRequiring(t, f, gh, "coderabbit")
			gh.setPull(pull)

			// When G-1's agent finishes with done
			answer := finishDoneOnce(t, f)

			// Then finish is refused saying PR #5 conflicts with its base, and G-1 stays at check, not held
			if !answer.IsError || !strings.Contains(answer.Content[0].Text, "pull request #5 has conflicts with its base") {
				t.Errorf("answer = %+v, want isError saying pull request #5 has conflicts with its base", answer)
			}
			if d := detail(t, f.store); d.Item.Station != "check" || d.WaitFor != "" {
				t.Errorf("G-1 at %q waiting for %q, want at check, not waiting", d.Item.Station, d.WaitFor)
			}
		})
	}
}

func TestFinish_HoldsAnExitRequiringAnOutsideReviewersApprovalWhileThePRsMergeabilityIsUnknown(t *testing.T) {
	t.Parallel()

	// Given G-1 at check, whose done requires coderabbit's approval, which is missing, and PR #5 of unknown mergeability
	f := newFixture(t, "")
	gh := &mergeGitHub{}
	approvalsRequiring(t, f, gh, "coderabbit")
	gh.setPull(conflictingPull(nil, "unknown"))

	// When G-1's agent finishes with done
	finishDoneOnce(t, f)

	// Then G-1 is held at check for the approvals on GitHub
	assertHeldForApprovals(t, f)
}

func TestFinish_RefusesTheSameExitAfterAConflictEndedAnApprovalsHoldSoNoSecondHoldStarts(t *testing.T) {
	t.Parallel()

	// Given G-1 held at check for coderabbit's approval its done requires, and the hold ended by PR #5 conflicting
	f := newFixture(t, "")
	gh := &mergeGitHub{}
	approvalsRequiring(t, f, gh, "coderabbit")
	out := filepath.Join(t.TempDir(), "answer")
	promptedClaude(t, f.engine, finishWith("done"), finishWith("done")+" '"+out+"'\n"+finishWith("other"), finishToBuildsNext)
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	gh.setPull(conflictingPull(false, "dirty"))
	checkWaits(t, f.engine)

	// When the engine runs G-1's next agent at check, which finishes with done, then with other
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then its finish with done is refused for the conflict, and it left through other with no second hold
	answer := readToolAnswer(t, out)
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "pull request #5 has conflicts with its base") {
		t.Errorf("answer = %+v, want isError saying pull request #5 has conflicts with its base", answer)
	}
	want := []visit{
		heldForApprovals,
		{Station: "check", Number: 2, Status: factory.RunDone, Outcome: "other", Next: "build"},
		{Station: "build", Number: 1, Status: factory.RunDone, Next: factory.End},
	}
	if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
}

func TestRetry_TellsTheRetriedAgentAfterAnApprovalsHoldEndedByAConflictAboutTheConflict(t *testing.T) {
	t.Parallel()

	// Given G-1 held at check for coderabbit's approval, the hold ended by PR #5 conflicting, and the next agent failed
	f := newFixture(t, "")
	gh := &mergeGitHub{}
	approvalsRequiring(t, f, gh, "coderabbit")
	prompts := promptedClaude(t, f.engine, finishWith("done"), "exit 1", finishWith("other"), finishToBuildsNext)
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	gh.setPull(conflictingPull(false, "dirty"))
	checkWaits(t, f.engine)
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if err := f.engine.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}

	// When the engine runs the retry
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the retried agent's prompt says PR #5 has conflicts with its base
	got := prompts()
	if len(got) < 3 {
		t.Fatalf("prompts = %d, want at least check's three", len(got))
	}
	if !strings.Contains(strings.ToLower(got[2]), conflictMention) {
		t.Errorf("retried prompt does not mention the conflict; prompt:\n%s", got[2])
	}
}

func TestFinish_LeavesThroughAnExitWhoseOutsideReviewerApprovedWhileThePRConflictsWithItsBase(t *testing.T) {
	t.Parallel()

	// Given G-1 at check, whose done requires coderabbit's approval, given on PR #5's head, and PR #5 conflicting
	f := newFixture(t, "")
	gh := &mergeGitHub{}
	approvalsRequiring(t, f, gh, "coderabbit")
	gh.setReviews(ghReview(coderabbitLogin, "APPROVED", "abc"))
	gh.setPull(conflictingPull(false, "dirty"))

	// When G-1's agent finishes with done
	finishDoneOnce(t, f)

	// Then G-1 left check through done
	want := []visit{{Station: "check", Number: 1, Status: factory.RunDone, Outcome: "done", Next: factory.End}}
	if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
}

func TestCheckWaits_MovesFromAPersonApprovalWaitStationWhosePersonApprovedWhileThePRConflictsWithItsBase(t *testing.T) {
	t.Parallel()

	// Given G-1 waiting at approve, whose exit requires a person's approval, alice's approval of the head, and PR #12
	// conflicting with its base
	gh := &approvalGitHub{}
	f := approvalFixture(t, gh)
	waitStationRequiring(f, factory.Requires{Approved: []string{factory.PersonApprover}})
	gh.review("alice", "APPROVED", "abc123")
	gh.mu.Lock()
	gh.conflicting = true
	gh.mu.Unlock()

	// When the engine checks the waits
	checkWaits(t, f.engine)

	// Then G-1 moved on to deploy
	if d := detail(t, f.store); d.Item.Station != "deploy" {
		t.Errorf("G-1 at %q, want deploy", d.Item.Station)
	}
}

func TestRetry_TellsTheRetriedAgentAboutTheConflictAfterItsRunHeldForAReplyAndItsResumeFailed(t *testing.T) {
	t.Parallel()

	// Given G-1 at check, which waits for person_reply, held for coderabbit's approval its done requires, the hold
	// ended by PR #5 conflicting, the next agent held for a reply after leaving through other, resumed by alice's
	// reply, and failed there
	f := newFixture(t, "")
	gh := &mergeGitHub{}
	approvalsRequiring(t, f, gh, "coderabbit")
	stations := f.engine.Definition.Current().Factories[0].Stations
	stations[0].WaitsFor = factory.WaitPersonReply
	prompts := promptedClaude(t, f.engine, finishWith("done"), finishWith("other"), "exit 1", finishWith("other"))
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	gh.setPull(conflictingPull(false, "dirty"))
	checkWaits(t, f.engine)
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	gh.mu.Lock()
	gh.threads = aliceThread
	gh.mu.Unlock()
	checkWaits(t, f.engine)
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if err := f.engine.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}

	// When the engine runs the retry
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the retried agent's prompt says PR #5 has conflicts with its base
	got := prompts()
	if len(got) != 4 {
		t.Fatalf("prompts = %d, want check's four", len(got))
	}
	if !strings.Contains(strings.ToLower(got[3]), conflictMention) {
		t.Errorf("retried prompt does not mention the conflict; prompt:\n%s", got[3])
	}
}

func TestFinish_HoldsForRunningChecksAnExitRequiringThemAndAnOutsideReviewersApprovalWhileThePRConflicts(t *testing.T) {
	t.Parallel()

	// Given G-1 at check, whose done requires passed checks and coderabbit's approval, which is missing, build running
	// on the head, and PR #5 conflicting
	f := newFixture(t, "")
	gh := &mergeGitHub{checkRuns: [][]map[string]any{{checkRun("build", "in_progress", "")}}}
	githubRequiring(t, f, factory.Requires{ChecksPassed: true, Approved: []string{"coderabbit"}}, gh)
	f.engine.OutsideReviewers = map[string]string{"coderabbit": coderabbitLogin}
	f.engine.Trust = github.NewTrust("factory-bot", []string{"alice", coderabbitLogin})
	gh.setPull(conflictingPull(false, "dirty"))

	// When G-1's agent finishes with done
	finishDoneOnce(t, f)

	// Then G-1 is held at check for its PR to settle
	if d := detail(t, f.store); d.Item.Station != "check" || d.WaitFor != factory.WaitPRSettled {
		t.Errorf("G-1 at %q waiting for %q, want held at check for %s", d.Item.Station, d.WaitFor, factory.WaitPRSettled)
	}
}
