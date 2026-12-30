package engine_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/schematicx/schematicx/internal/factory"
)

// mergeStateHold is merge_pr's answer while GitHub has not worked out whether PR #5 can merge.
const mergeStateHold = "GitHub has not yet worked out whether pull request #5 can merge. The run is over and the work " +
	"item waits until GitHub has finished, then merge runs again: end your turn without another tool call. Do not " +
	"work around this."

// neverReported is the failure reason of a merge whose PR's mergeability stayed unknown past the limit.
const neverReported = "GitHub never reported whether pull request #5 can merge, though merge asked it again for 10 " +
	"minutes"

// unknownMergeStateFixture is checksFixture with PR #5's mergeability not worked out by GitHub yet.
func unknownMergeStateFixture(t *testing.T, gh *mergeGitHub) fixture {
	t.Helper()
	f := queuedChecksFixture(t, gh)
	gh.setPull(unknownMergeState())
	return f
}

func unknownMergeState() map[string]any {
	pr := mergePull(branch, "open", false)
	pr["mergeable"] = nil
	pr["mergeable_state"] = "unknown"
	return pr
}

// advanceClock moves f's engine clock d past where it is now.
func advanceClock(f fixture, d time.Duration) {
	later := f.engine.Now().Add(d)
	f.engine.Now = func() time.Time { return later }
}

func TestMergePR_HoldsTheWorkItemAtOnceWhileGitHubHasNotWorkedOutWhetherThePRCanMerge(t *testing.T) {
	t.Parallel()

	// Given PR #5 whose mergeability GitHub has not worked out yet
	gh := &mergeGitHub{}
	f := unknownMergeStateFixture(t, gh)

	// When the agent calls merge_pr and ends its turn
	answer := mergeRunOnce(t, f)

	// Then it is refused saying GitHub has not decided, G-1 is held at implement for pr_settled with no agent running,
	// and no merge was asked of GitHub
	if !answer.IsError || answer.Content[0].Text != mergeStateHold {
		t.Errorf("answer = %+v, want the error %q", answer, mergeStateHold)
	}
	d := detail(t, f.store)
	if d.Item.Station != "implement" || d.WaitFor != factory.WaitPRSettled || d.Run == nil || d.Run.Status != factory.RunDone {
		t.Errorf("G-1 at %s waits for %q with run %+v, want a done run held at implement for pr_settled",
			d.Item.Station, d.WaitFor, d.Run)
	}
	if len(gh.mergesAsked()) != 0 {
		t.Errorf("merges asked = %v, want none", gh.mergesAsked())
	}
}

func TestCheckWaits_KeepsAWorkItemHeldWhileGitHubStillHasNotWorkedOutWhetherThePRCanMerge(t *testing.T) {
	t.Parallel()

	// Given G-1 held at implement because GitHub had not worked out whether PR #5 can merge, and it still has not
	// five minutes later
	gh := &mergeGitHub{}
	f := unknownMergeStateFixture(t, gh)
	mergeRunOnce(t, f)
	before := visitsOf(t, f, 1)
	advanceClock(f, 5*time.Minute)

	// When the engine checks the waits
	checkWaits(t, f.engine)

	// Then G-1 is still held at implement for pr_settled, with no new visit
	if d := detail(t, f.store); d.Item.Station != "implement" || d.WaitFor != factory.WaitPRSettled {
		t.Errorf("G-1 at %s waits for %q, want held at implement for pr_settled", d.Item.Station, d.WaitFor)
	}
	if diff := cmp.Diff(before, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("visits (-before +after):\n%s", diff)
	}
}

func TestCheckWaits_MergesAWorkItemHeldForAnUnknownMergeStateOnceGitHubReportsThePRCanMerge(t *testing.T) {
	t.Parallel()

	// Given G-1 held at implement because GitHub had not worked out whether PR #5 can merge, and GitHub then reporting
	// it mergeable
	gh := &mergeGitHub{}
	f := unknownMergeStateFixture(t, gh)
	if held := mergeRunOnce(t, f); held.Content[0].Text != mergeStateHold {
		t.Fatalf("first answer = %+v, want %q", held, mergeStateHold)
	}
	gh.setPull(mergePull(branch, "open", false))

	// When the engine checks the waits and runs G-1's next agent, which calls merge_pr
	checkWaits(t, f.engine)
	answer := mergeRunOnce(t, f)

	// Then PR #5 merged pinned to abc, with no person retrying
	if answer.IsError || answer.Content[0].Text != mergedAnswer {
		t.Errorf("answer = %+v, want %q", answer, mergedAnswer)
	}
	if diff := cmp.Diff([]map[string]string{{"merge_method": "squash", "sha": "abc"}}, gh.mergesAsked()); diff != "" {
		t.Errorf("merges asked (-want +got):\n%s", diff)
	}
}

func TestMergePR_FailsTheRunWhenGitHubNeverReportsWhetherThePRCanMerge(t *testing.T) {
	t.Parallel()

	// Given G-1 held at implement because GitHub had not worked out whether PR #5 can merge, and it still has not
	// eleven minutes later
	gh := &mergeGitHub{}
	f := unknownMergeStateFixture(t, gh)
	mergeRunOnce(t, f)
	advanceClock(f, 11*time.Minute)

	// When the engine checks the waits and runs G-1's next agent, which calls merge_pr
	checkWaits(t, f.engine)
	answer := mergeRunOnce(t, f)

	// Then the run failed saying GitHub never reported whether the PR can merge, and nothing was merged
	d := detail(t, f.store)
	if d.Run == nil || d.Run.Status != factory.RunFailed || d.Run.FailureReason != neverReported {
		t.Errorf("G-1's run = %+v, want failed with %q", d.Run, neverReported)
	}
	if !answer.IsError {
		t.Errorf("answer = %+v, want an error", answer)
	}
	if len(gh.mergesAsked()) != 0 {
		t.Errorf("merges asked = %v, want none", gh.mergesAsked())
	}
}

func TestMergePR_HoldsAgainRatherThanFailingWhenGitHubAnsweredTheEarlierHoldAndTheStateIsUnknownAgain(t *testing.T) {
	t.Parallel()

	// Given G-1 held at implement for an unknown mergeability, GitHub reporting it mergeable at once, G-1's next agent
	// starting eleven minutes later, and the base branch having moved so the PR reads unknown again
	gh := &mergeGitHub{}
	f := unknownMergeStateFixture(t, gh)
	mergeRunOnce(t, f)
	gh.setPull(mergePull(branch, "open", false))
	checkWaits(t, f.engine)
	advanceClock(f, 11*time.Minute)
	gh.setPull(unknownMergeState())

	// When that agent calls merge_pr
	answer := mergeRunOnce(t, f)

	// Then it holds G-1 again instead of failing the run
	if !answer.IsError || answer.Content[0].Text != mergeStateHold {
		t.Errorf("answer = %+v, want the error %q", answer, mergeStateHold)
	}
	if d := detail(t, f.store); d.WaitFor != factory.WaitPRSettled || d.Run == nil || d.Run.Status != factory.RunDone {
		t.Errorf("G-1 waits for %q with run %+v, want a done run held for pr_settled", d.WaitFor, d.Run)
	}
}

func TestCheckWaits_MergesAfterASecondUnknownMergeStateHoldOnceGitHubReportsThePRCanMerge(t *testing.T) {
	t.Parallel()

	// Given G-1 held for an unknown mergeability that GitHub answered, then held again eleven minutes later as the PR
	// read unknown once more, and GitHub then reporting it mergeable
	gh := &mergeGitHub{}
	f := unknownMergeStateFixture(t, gh)
	mergeRunOnce(t, f)
	gh.setPull(mergePull(branch, "open", false))
	checkWaits(t, f.engine)
	advanceClock(f, 11*time.Minute)
	gh.setPull(unknownMergeState())
	mergeRunOnce(t, f)
	gh.setPull(mergePull(branch, "open", false))

	// When the engine checks the waits and runs G-1's next agent, which calls merge_pr
	checkWaits(t, f.engine)
	answer := mergeRunOnce(t, f)

	// Then PR #5 merged pinned to abc
	if answer.IsError || answer.Content[0].Text != mergedAnswer {
		t.Errorf("answer = %+v, want %q", answer, mergedAnswer)
	}
	if diff := cmp.Diff([]map[string]string{{"merge_method": "squash", "sha": "abc"}}, gh.mergesAsked()); diff != "" {
		t.Errorf("merges asked (-want +got):\n%s", diff)
	}
}

func TestMergePR_FailsTheRunWhenGitHubNeverReportsWhetherThePRCanMergeAfterRefusingItAsNotUpToDate(t *testing.T) {
	t.Parallel()

	// Given G-1 held after GitHub refused PR #5's merge as not up to date, and GitHub still not knowing whether the PR
	// can merge eleven minutes later
	gh := &mergeGitHub{merges: []mergeReply{{http.StatusMethodNotAllowed, "Head branch is not up to date with the base branch"}}}
	f := queuedChecksFixture(t, gh)
	mergeRunOnce(t, f)
	gh.setPull(unknownMergeState())
	advanceClock(f, 11*time.Minute)

	// When the engine checks the waits and runs G-1's next agent, which calls merge_pr
	checkWaits(t, f.engine)
	mergeRunOnce(t, f)

	// Then the run failed saying GitHub never reported whether the PR can merge
	if d := detail(t, f.store); d.Run == nil || d.Run.Status != factory.RunFailed || d.Run.FailureReason != neverReported {
		t.Errorf("G-1's run = %+v, want failed with %q", d.Run, neverReported)
	}
}
