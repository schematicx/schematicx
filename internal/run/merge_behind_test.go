package run_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/run"
)

// updateHold is merge_pr's answer once it had GitHub update PR #5's behind branch.
const updateHold = "pull request #5 was behind its base, so merge_pr had GitHub update its branch; the checks on the " +
	"new head have to finish first. The run is over and the work item waits until GitHub has finished, then merge " +
	"runs again: end your turn without another tool call. Do not work around this."

// behindPull is PR #5 open at head abc, mergeable but behind its base.
func behindPull() map[string]any {
	pr := mergePull(branch, "open", false)
	pr["mergeable_state"] = "behind"
	return pr
}

// behindFixture is queuedChecksFixture with PR #5 behind its base.
func behindFixture(t *testing.T, gh *mergeGitHub) fixture {
	t.Helper()
	f := queuedChecksFixture(t, gh)
	gh.setPull(behindPull())
	return f
}

// assertHeldForSettled fails unless G-1 is held at implement for pr_settled with no run queued or running anywhere.
func assertHeldForSettled(t *testing.T, f fixture) {
	t.Helper()
	d := detail(t, f.store)
	if d.Item.Station != "implement" || d.WaitFor != run.WaitPRSettled || d.Run == nil || d.Run.Status != run.Done {
		t.Errorf("G-1 at %s waits for %q with run %+v, want a done run held at implement for pr_settled",
			d.Item.Station, d.WaitFor, d.Run)
	}
	for _, v := range visitsOf(t, f, 1) {
		if v.Status == run.Queued || v.Status == run.Running {
			t.Errorf("visit %+v is %s, want no run queued or running while G-1 is held", v, v.Status)
		}
	}
}

func TestMergePR_UpdatesABehindPullRequestAndHoldsItUntilTheChecksOnTheNewHeadAreDone(t *testing.T) {
	t.Parallel()

	// Given PR #5 at head abc, behind its base
	gh := &mergeGitHub{}
	f := behindFixture(t, gh)

	// When the agent calls merge_pr and ends its turn
	answer := mergeRunOnce(t, f)

	// Then one update pinned to abc was asked, no merge, and G-1 is held at implement for pr_settled
	if !answer.IsError || answer.Content[0].Text != updateHold {
		t.Errorf("answer = %+v, want the error %q", answer, updateHold)
	}
	if diff := cmp.Diff([]map[string]string{{"expected_head_sha": "abc"}}, gh.updatesAsked()); diff != "" {
		t.Errorf("updates asked (-want +got):\n%s", diff)
	}
	if len(gh.mergesAsked()) != 0 {
		t.Errorf("merges asked = %v, want none", gh.mergesAsked())
	}
	assertHeldForSettled(t, f)
}

func TestCheckWaits_DoesNotSettleAnUpdateHoldBeforeTheNewHeadsChecksAreDone(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		given func(gh *mergeGitHub)
	}{
		{
			name:  "the head is still the old commit",
			given: func(gh *mergeGitHub) { gh.setPullField("head", map[string]any{"sha": "abc", "ref": branch}) },
		},
		{name: "the new head has no checks yet", given: func(*mergeGitHub) {}},
		{
			name:  "a check on the new head is running",
			given: func(gh *mergeGitHub) { gh.setCheckRuns([]map[string]any{checkRun("build", "in_progress", "")}) },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given G-1 held at implement after merge_pr updated PR #5's behind branch, five minutes ago, and the case
			gh := &mergeGitHub{}
			f := behindFixture(t, gh)
			mergeRunOnce(t, f)
			tt.given(gh)
			advanceClock(f, 5*time.Minute)

			// When the runner checks the waits
			checkWaits(t, f.runner)

			// Then G-1 is still held, and no merge was asked
			assertHeldForSettled(t, f)
			if len(gh.mergesAsked()) != 0 {
				t.Errorf("merges asked = %v, want none", gh.mergesAsked())
			}
		})
	}
}

func TestCheckWaits_SettlesAnUpdateHoldOnceEveryCheckOnTheNewHeadHasFinished(t *testing.T) {
	t.Parallel()

	// Given G-1 held at implement after merge_pr updated PR #5's behind branch, and the checks on the new head finished
	gh := &mergeGitHub{}
	f := behindFixture(t, gh)
	mergeRunOnce(t, f)
	gh.setCheckRuns([]map[string]any{checkRun("build", "completed", "success"), checkRun("test", "completed", "failure")})

	// When the runner checks the waits
	checkWaits(t, f.runner)

	// Then G-1 waits for nothing more and a new agent is queued at implement
	d := detail(t, f.store)
	if d.WaitFor != "" || d.Run == nil || d.Run.Station != "implement" || d.Run.Status != run.Queued {
		t.Errorf("G-1 waits for %q with run %+v, want no wait and a queued run at implement", d.WaitFor, d.Run)
	}
}

func TestMergePR_MergesTheUpdatedHeadOnceItsChecksPassed(t *testing.T) {
	t.Parallel()

	// Given G-1 held after merge_pr updated PR #5's behind branch to upd1, and the checks on upd1 passed
	gh := &mergeGitHub{}
	f := behindFixture(t, gh)
	mergeRunOnce(t, f)
	gh.setCheckRuns([]map[string]any{checkRun("build", "completed", "success")})

	// When the runner checks the waits and runs G-1's next agent, which calls merge_pr
	checkWaits(t, f.runner)
	answer := mergeRunOnce(t, f)

	// Then PR #5 merged by squash pinned to upd1, after the one update
	if answer.IsError || answer.Content[0].Text != mergedAnswer {
		t.Errorf("answer = %+v, want %q", answer, mergedAnswer)
	}
	if diff := cmp.Diff([]map[string]string{{"merge_method": "squash", "sha": "upd1"}}, gh.mergesAsked()); diff != "" {
		t.Errorf("merges asked (-want +got):\n%s", diff)
	}
	if len(gh.updatesAsked()) != 1 {
		t.Errorf("updates asked = %v, want one", gh.updatesAsked())
	}
}

func TestMergePR_RefusesTheUpdatedHeadWhenACheckOnItFailed(t *testing.T) {
	t.Parallel()

	// Given G-1 held after merge_pr updated PR #5's behind branch to upd1, and the test check on upd1 failed
	gh := &mergeGitHub{}
	f := behindFixture(t, gh)
	mergeRunOnce(t, f)
	gh.setCheckRuns([]map[string]any{checkRun("test", "completed", "failure")})

	// When the runner checks the waits and runs G-1's next agent, which calls merge_pr
	checkWaits(t, f.runner)
	answer := mergeRunOnce(t, f)

	// Then merge_pr refuses for the failed check on upd1 and no merge was asked
	want := "the check test failed on pull request #5's head upd1; it cannot merge. Do not work around this."
	if !answer.IsError || answer.Content[0].Text != want {
		t.Errorf("answer = %+v, want the error %q", answer, want)
	}
	if len(gh.mergesAsked()) != 0 {
		t.Errorf("merges asked = %v, want none", gh.mergesAsked())
	}
}

func TestMergePR_UpdatesAgainWhenTheBaseMovedDuringTheHold(t *testing.T) {
	t.Parallel()

	// Given G-1 held after merge_pr updated PR #5's behind branch to upd1, the checks on upd1 passed, and the base
	// moving again so the PR is behind once more
	gh := &mergeGitHub{}
	f := behindFixture(t, gh)
	mergeRunOnce(t, f)
	gh.setCheckRuns([]map[string]any{checkRun("build", "completed", "success")})
	checkWaits(t, f.runner)
	gh.setPullField("mergeable_state", "behind")

	// When G-1's next agent calls merge_pr
	answer := mergeRunOnce(t, f)

	// Then a second update pinned to upd1 was asked, no merge, and G-1 is held again
	if !answer.IsError || answer.Content[0].Text != updateHold {
		t.Errorf("answer = %+v, want the error %q", answer, updateHold)
	}
	want := []map[string]string{{"expected_head_sha": "abc"}, {"expected_head_sha": "upd1"}}
	if diff := cmp.Diff(want, gh.updatesAsked()); diff != "" {
		t.Errorf("updates asked (-want +got):\n%s", diff)
	}
	if len(gh.mergesAsked()) != 0 {
		t.Errorf("merges asked = %v, want none", gh.mergesAsked())
	}
	assertHeldForSettled(t, f)
}

func TestMergePR_MergesAPullRequestThatIsNotBehindWithoutUpdatingIt(t *testing.T) {
	t.Parallel()

	// Given PR #5 at head abc whose mergeable_state is clean
	gh := &mergeGitHub{}
	f := queuedChecksFixture(t, gh)

	// When the agent calls merge_pr
	answer := mergeRunOnce(t, f)

	// Then PR #5 merged pinned to abc and no update was asked
	if answer.IsError || answer.Content[0].Text != mergedAnswer {
		t.Errorf("answer = %+v, want %q", answer, mergedAnswer)
	}
	if diff := cmp.Diff([]map[string]string{{"merge_method": "squash", "sha": "abc"}}, gh.mergesAsked()); diff != "" {
		t.Errorf("merges asked (-want +got):\n%s", diff)
	}
	if len(gh.updatesAsked()) != 0 {
		t.Errorf("updates asked = %v, want none", gh.updatesAsked())
	}
}

func TestMergePR_UpdatesAndHoldsWhenGitHubRefusesTheMergeAsNotUpToDate(t *testing.T) {
	t.Parallel()

	// Given PR #5 at head abc that reads clean, and GitHub refusing its merge as the head branch is not up to date
	gh := &mergeGitHub{merges: []mergeReply{{http.StatusMethodNotAllowed, "Head branch is not up to date with the base branch"}}}
	f := queuedChecksFixture(t, gh)

	// When the agent calls merge_pr and ends its turn
	answer := mergeRunOnce(t, f)

	// Then after the refused merge one update pinned to abc was asked, and G-1 is held at implement for pr_settled
	if !answer.IsError || answer.Content[0].Text != updateHold {
		t.Errorf("answer = %+v, want the error %q", answer, updateHold)
	}
	if diff := cmp.Diff([]map[string]string{{"expected_head_sha": "abc"}}, gh.updatesAsked()); diff != "" {
		t.Errorf("updates asked (-want +got):\n%s", diff)
	}
	if len(gh.mergesAsked()) != 1 {
		t.Errorf("merges asked = %v, want only the refused one", gh.mergesAsked())
	}
	assertHeldForSettled(t, f)
}

func TestMergePR_FailsTheRunWhenTheUpdatedHeadGetsNoChecksInTime(t *testing.T) {
	t.Parallel()

	// Given G-1 held after merge_pr updated PR #5's behind branch, and the new head still without checks eleven minutes
	// later
	gh := &mergeGitHub{}
	f := behindFixture(t, gh)
	mergeRunOnce(t, f)
	advanceClock(f, 11*time.Minute)

	// When the runner checks the waits and runs G-1's next agent, which calls merge_pr
	checkWaits(t, f.runner)
	answer := mergeRunOnce(t, f)

	// Then the run failed saying GitHub never ran the checks on the updated branch, and nothing was merged
	want := "GitHub never ran the checks on the updated branch of pull request #5 within 10 minutes"
	d := detail(t, f.store)
	if d.Run == nil || d.Run.Status != run.Failed || d.Run.FailureReason != want {
		t.Errorf("G-1's run = %+v, want failed with %q", d.Run, want)
	}
	if !answer.IsError {
		t.Errorf("answer = %+v, want an error", answer)
	}
	if len(gh.mergesAsked()) != 0 {
		t.Errorf("merges asked = %v, want none", gh.mergesAsked())
	}
}
