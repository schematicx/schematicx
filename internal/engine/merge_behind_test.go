package engine_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/schematicx/schematicx/internal/factory"
)

// updateHold is merge_pr's answer once it had GitHub update PR #5's behind branch.
const updateHold = "pull request #5 was behind its base, so merge_pr had GitHub update its branch; the checks on the " +
	"new head have to finish first. The run is over and the work item waits until GitHub has finished, then merge " +
	"runs again: end your turn without another tool call. Do not work around this."

// outOfDateHold is merge_pr's answer once GitHub refused to merge PR #5 as not up to date with its base.
const outOfDateHold = "GitHub refused to merge pull request #5 as its branch is not up to date with its base; " +
	"merge_pr reads it afresh once GitHub has worked out whether it can merge. The run is over and the work item " +
	"waits until GitHub has finished, then merge runs again: end your turn without another tool call. Do not work " +
	"around this."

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
	if d.Item.Station != "implement" || d.WaitFor != factory.WaitPRSettled || d.Run == nil || d.Run.Status != factory.RunDone {
		t.Errorf("G-1 at %s waits for %q with run %+v, want a done run held at implement for pr_settled",
			d.Item.Station, d.WaitFor, d.Run)
	}
	for _, v := range visitsOf(t, f, 1) {
		if v.Status == factory.RunQueued || v.Status == factory.RunRunning {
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
			name: "the head is still the old commit, whose checks passed",
			given: func(gh *mergeGitHub) {
				gh.setPullField("head", map[string]any{"sha": "abc", "ref": branch})
				gh.setCheckRuns([]map[string]any{checkRun("build", "completed", "success")})
			},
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

			// When the engine checks the waits
			checkWaits(t, f.engine)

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

	// When the engine checks the waits
	checkWaits(t, f.engine)

	// Then G-1 waits for nothing more and a new agent is queued at implement
	d := detail(t, f.store)
	if d.WaitFor != "" || d.Run == nil || d.Run.Station != "implement" || d.Run.Status != factory.RunQueued {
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

	// When the engine checks the waits and runs G-1's next agent, which calls merge_pr
	checkWaits(t, f.engine)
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

	// When the engine checks the waits and runs G-1's next agent, which calls merge_pr
	checkWaits(t, f.engine)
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
	checkWaits(t, f.engine)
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

func TestMergePR_HoldsForTheMergeStateWithoutAnUpdateWhenGitHubRefusesTheMergeAsNotUpToDate(t *testing.T) {
	t.Parallel()

	// Given PR #5 at head abc that reads clean, and GitHub refusing its merge as the head branch is not up to date
	gh := &mergeGitHub{merges: []mergeReply{{http.StatusMethodNotAllowed, "Head branch is not up to date with the base branch"}}}
	f := queuedChecksFixture(t, gh)

	// When the agent calls merge_pr and ends its turn
	answer := mergeRunOnce(t, f)

	// Then no update was asked, and G-1 is held at implement for the merge state
	if !answer.IsError || answer.Content[0].Text != outOfDateHold {
		t.Errorf("answer = %+v, want the error %q", answer, outOfDateHold)
	}
	if len(gh.updatesAsked()) != 0 {
		t.Errorf("updates asked = %v, want none", gh.updatesAsked())
	}
	assertHeldForSettled(t, f)
}

func TestMergePR_HoldsAfterANotUpToDateRefusalThatFollowsAnUnreportedMergeStateHold(t *testing.T) {
	t.Parallel()

	// Given G-1 held for PR #5's merge state until the hold settled unreported, then PR #5 reading clean, and GitHub
	// refusing its merge as the head branch is not up to date
	gh := &mergeGitHub{merges: []mergeReply{{http.StatusMethodNotAllowed, "Head branch is not up to date with the base branch"}}}
	f := unknownMergeStateFixture(t, gh)
	mergeRunOnce(t, f)
	advanceClock(f, 11*time.Minute)
	checkWaits(t, f.engine)
	gh.setPull(mergePull(branch, "open", false))

	// When G-1's next agent calls merge_pr
	answer := mergeRunOnce(t, f)

	// Then G-1 is held at implement for the merge state rather than failed
	if !answer.IsError || answer.Content[0].Text != outOfDateHold {
		t.Errorf("answer = %+v, want the error %q", answer, outOfDateHold)
	}
	assertHeldForSettled(t, f)
}

func TestMergePR_FailsTheRunAfterGitHubRefusedTheMergeAsNotUpToDateThreeTimesInARow(t *testing.T) {
	t.Parallel()

	// Given PR #5 reading clean, whose merge GitHub refused as not up to date three times in a row, each hold settling
	// at once on the clean read
	gh := &mergeGitHub{merges: []mergeReply{{http.StatusMethodNotAllowed, "Head branch is not up to date with the base branch"}}}
	f := queuedChecksFixture(t, gh)
	for range 3 {
		mergeRunOnce(t, f)
		checkWaits(t, f.engine)
	}

	// When G-1's next agent calls merge_pr and GitHub refuses the merge again
	answer := mergeRunOnce(t, f)

	// Then the run failed naming the refusals, after four merges asked
	want := "GitHub refused to merge pull request #5 as not up to date with its base 4 times in a row, though it " +
		"then reported it could merge"
	if d := detail(t, f.store); d.Run == nil || d.Run.Status != factory.RunFailed || d.Run.FailureReason != want {
		t.Errorf("G-1's run = %+v, want failed with %q", d.Run, want)
	}
	if !answer.IsError {
		t.Errorf("answer = %+v, want an error", answer)
	}
	if n := len(gh.mergesAsked()); n != 4 {
		t.Errorf("merges asked = %v, want four", gh.mergesAsked())
	}
}

func TestMergePR_UpdatesTheBranchOnTheNextCallAfterGitHubRefusedTheMergeAsNotUpToDate(t *testing.T) {
	t.Parallel()

	// Given PR #5 at abc whose merge GitHub refused as not up to date, and whose merge-state hold settled once GitHub
	// read it as behind
	gh := &mergeGitHub{merges: []mergeReply{{http.StatusMethodNotAllowed, "Head branch is not up to date with the base branch"}}}
	f := queuedChecksFixture(t, gh)
	mergeRunOnce(t, f)
	gh.setPull(behindPull())
	checkWaits(t, f.engine)

	// When G-1's next agent calls merge_pr
	answer := mergeRunOnce(t, f)

	// Then it read the PR afresh and updated it pinned to abc, and G-1 is held for the checks on the new head
	if !answer.IsError || answer.Content[0].Text != updateHold {
		t.Errorf("answer = %+v, want the error %q", answer, updateHold)
	}
	if diff := cmp.Diff([]map[string]string{{"expected_head_sha": "abc"}}, gh.updatesAsked()); diff != "" {
		t.Errorf("updates asked (-want +got):\n%s", diff)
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

	// When the engine checks the waits and runs G-1's next agent, which calls merge_pr
	checkWaits(t, f.engine)
	answer := mergeRunOnce(t, f)

	// Then the run failed as timed out waiting for GitHub after the update, and nothing was merged
	want := "timed out after 10 minutes waiting for GitHub after requesting an update of pull request #5"
	d := detail(t, f.store)
	if d.Run == nil || d.Run.Status != factory.RunFailed || d.Run.FailureReason != want {
		t.Errorf("G-1's run = %+v, want failed with %q", d.Run, want)
	}
	if !answer.IsError {
		t.Errorf("answer = %+v, want an error", answer)
	}
	if len(gh.mergesAsked()) != 0 {
		t.Errorf("merges asked = %v, want none", gh.mergesAsked())
	}
}

func TestMergePR_FailsTheRunWhenTheUpdatedHeadGetsNoChecksInTimeEvenWhileTheMergeStateIsUnknown(t *testing.T) {
	t.Parallel()

	// Given G-1 held after merge_pr updated PR #5's behind branch, eleven minutes without checks on the new head, and
	// GitHub not knowing the PR's mergeability
	gh := &mergeGitHub{}
	f := behindFixture(t, gh)
	mergeRunOnce(t, f)
	advanceClock(f, 11*time.Minute)
	checkWaits(t, f.engine)
	gh.setPullField("mergeable", nil)
	gh.setPullField("mergeable_state", "unknown")

	// When G-1's next agent calls merge_pr
	mergeRunOnce(t, f)

	// Then the run failed as timed out waiting for GitHub after the update, rather than holding again
	want := "timed out after 10 minutes waiting for GitHub after requesting an update of pull request #5"
	if d := detail(t, f.store); d.Run == nil || d.Run.Status != factory.RunFailed || d.Run.FailureReason != want {
		t.Errorf("G-1's run = %+v, want failed with %q", d.Run, want)
	}
}

func TestCheckWaits_KeepsAnUpdateHoldWhileTheNewHeadsCheckRunsPastTenMinutesWithAnUnknownMergeState(t *testing.T) {
	t.Parallel()

	// Given G-1 held after merge_pr updated PR #5's behind branch, a check on the new head running eleven minutes
	// later, and GitHub not knowing the PR's mergeability
	gh := &mergeGitHub{}
	f := behindFixture(t, gh)
	mergeRunOnce(t, f)
	held := detail(t, f.store).Run.ID
	gh.setCheckRuns([]map[string]any{checkRun("build", "in_progress", "")})
	gh.setPullField("mergeable", nil)
	gh.setPullField("mergeable_state", "unknown")
	advanceClock(f, 11*time.Minute)

	// When the engine checks the waits, and again once the check completed
	checkWaits(t, f.engine)
	assertHeldForSettled(t, f)
	gh.setCheckRuns([]map[string]any{checkRun("build", "completed", "success")})
	checkWaits(t, f.engine)

	// Then G-1 stayed held while the check ran, and the hold then settled as reported
	if d := detail(t, f.store); d.WaitFor != "" {
		t.Errorf("G-1 waits for %q after the check completed, want no wait", d.WaitFor)
	}
	if event := lastEvent(t, f, held); event.Event != factory.EventSettled || event.Unreported {
		t.Errorf("held run's last event = %+v, want settled without unreported", event)
	}
}

func TestMergePR_HoldsForTheMergeStateAfterTheUpdatedHeadsChecksPassedWhileItStaysUnknown(t *testing.T) {
	t.Parallel()

	// Given G-1 held after merge_pr updated PR #5's behind branch, the new head's checks passed, and GitHub not knowing
	// the PR's mergeability for eleven minutes
	gh := &mergeGitHub{}
	f := behindFixture(t, gh)
	mergeRunOnce(t, f)
	gh.setCheckRuns([]map[string]any{checkRun("build", "completed", "success")})
	gh.setPullField("mergeable", nil)
	gh.setPullField("mergeable_state", "unknown")
	advanceClock(f, 11*time.Minute)
	checkWaits(t, f.engine)

	// When G-1's next agent calls merge_pr
	answer := mergeRunOnce(t, f)

	// Then the run did not fail: G-1 is held for the merge state, and nothing was merged
	if !answer.IsError || answer.Content[0].Text != mergeStateHold {
		t.Errorf("answer = %+v, want the error %q", answer, mergeStateHold)
	}
	if d := detail(t, f.store); d.Run == nil || d.Run.Status != factory.RunDone || d.Run.Finish.Short != "waits for merge state" {
		t.Errorf("G-1's run = %+v, want done, held for the merge state", d.Run)
	}
	assertHeldForSettled(t, f)
	if len(gh.mergesAsked()) != 0 {
		t.Errorf("merges asked = %v, want none", gh.mergesAsked())
	}
}

func TestMergePR_RefusesForAConflictThatGitHubReportsOnlyAfterTheUpdateHoldTimedOut(t *testing.T) {
	t.Parallel()

	// Given G-1 held after merge_pr updated PR #5's behind branch, the hold timed out while GitHub did not know the
	// PR's mergeability, and GitHub then reporting the PR as conflicting
	gh := &mergeGitHub{}
	f := behindFixture(t, gh)
	mergeRunOnce(t, f)
	gh.setPullField("mergeable", nil)
	gh.setPullField("mergeable_state", "unknown")
	advanceClock(f, 11*time.Minute)
	checkWaits(t, f.engine)
	gh.setPullField("mergeable", false)
	gh.setPullField("mergeable_state", "dirty")

	// When G-1's next agent calls merge_pr
	answer := mergeRunOnce(t, f)

	// Then it is refused for the conflict rather than failed for the timeout, so its agent picks the exit
	want := "pull request #5 cannot be merged now: it has conflicts with its base. Do not work around this."
	if !answer.IsError || answer.Content[0].Text != want {
		t.Errorf("answer = %+v, want the error %q", answer, want)
	}
}

// raceReply is GitHub's refusal of an update pinned to a head that a push to the branch moved to push1 meanwhile.
var raceReply = updateReply{
	status: http.StatusUnprocessableEntity, message: "expected head sha didn't match current head ref.", pushed: "push1",
}

func TestMergePR_DoesNotOverwriteAPushThatCameInBeforeTheUpdate(t *testing.T) {
	t.Parallel()

	// Given PR #5 at head abc, behind its base, and a push moving it to push1, up to date, before merge_pr's update
	gh := &mergeGitHub{updateReplies: []updateReply{raceReply}}
	f := behindFixture(t, gh)

	// When the agent calls merge_pr, the checks on push1 run and then pass, and G-1's next agent calls merge_pr
	held := mergeRunOnce(t, f)
	gh.setPullField("mergeable_state", "clean")
	gh.setCheckRuns([]map[string]any{checkRun("build", "in_progress", "")})
	checkWaits(t, f.engine)
	whileRunning := detail(t, f.store)
	gh.setCheckRuns([]map[string]any{checkRun("build", "completed", "success")})
	checkWaits(t, f.engine)
	answer := mergeRunOnce(t, f)

	// Then the first merge_pr held G-1 without merging, it stayed held while push1's checks ran, and the next merge_pr
	// merged push1 pinned to it after the one refused update
	wantHold := "a push moved pull request #5's head to push1 before merge_pr could update its branch, so GitHub did " +
		"not update it; the checks on that head have to finish first. The run is over and the work item waits until " +
		"GitHub has finished, then merge runs again: end your turn without another tool call. Do not work around this."
	if !held.IsError || held.Content[0].Text != wantHold {
		t.Errorf("first answer = %+v, want the error %q", held, wantHold)
	}
	if whileRunning.WaitFor != factory.WaitPRSettled {
		t.Errorf("G-1 waits for %q while push1's checks run, want pr_settled", whileRunning.WaitFor)
	}
	if answer.IsError || answer.Content[0].Text != mergedAnswer {
		t.Errorf("answer = %+v, want %q", answer, mergedAnswer)
	}
	if diff := cmp.Diff([]map[string]string{{"merge_method": "squash", "sha": "push1"}}, gh.mergesAsked()); diff != "" {
		t.Errorf("merges asked (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]map[string]string{{"expected_head_sha": "abc"}}, gh.updatesAsked()); diff != "" {
		t.Errorf("updates asked (-want +got):\n%s", diff)
	}
}

func TestCheckWaits_KeepsARaceHoldUntilThePushedHeadHasChecks(t *testing.T) {
	t.Parallel()

	// Given G-1 held at implement after a push moved PR #5 to push1 before merge_pr's update, five minutes ago, and
	// GitHub has not registered any check on push1 yet
	gh := &mergeGitHub{updateReplies: []updateReply{raceReply}}
	f := behindFixture(t, gh)
	mergeRunOnce(t, f)
	gh.setPullField("mergeable_state", "clean")
	advanceClock(f, 5*time.Minute)

	// When the engine checks the waits
	checkWaits(t, f.engine)

	// Then G-1 is still held, and no merge was asked
	assertHeldForSettled(t, f)
	if len(gh.mergesAsked()) != 0 {
		t.Errorf("merges asked = %v, want none", gh.mergesAsked())
	}
}

func TestCheckWaits_KeepsARaceHoldWhileThePushedHeadsCheckRunsPastTenMinutesWithAnUnknownMergeState(t *testing.T) {
	t.Parallel()

	// Given G-1 held after a push moved PR #5 to push1 before merge_pr's update, a check on push1 running eleven
	// minutes later, and GitHub not knowing the PR's mergeability
	gh := &mergeGitHub{updateReplies: []updateReply{raceReply}}
	f := behindFixture(t, gh)
	mergeRunOnce(t, f)
	gh.setCheckRuns([]map[string]any{checkRun("build", "in_progress", "")})
	gh.setPullField("mergeable", nil)
	gh.setPullField("mergeable_state", "unknown")
	advanceClock(f, 11*time.Minute)

	// When the engine checks the waits
	checkWaits(t, f.engine)

	// Then G-1 is still held, and no merge was asked
	assertHeldForSettled(t, f)
	if len(gh.mergesAsked()) != 0 {
		t.Errorf("merges asked = %v, want none", gh.mergesAsked())
	}
}

func TestMergePR_FailsTheRunWhenThePushedHeadGetsNoChecksInTime(t *testing.T) {
	t.Parallel()

	// Given G-1 held after a push moved PR #5 to push1 before merge_pr's update, and no check on push1 for 10 minutes
	gh := &mergeGitHub{updateReplies: []updateReply{raceReply}}
	f := behindFixture(t, gh)
	mergeRunOnce(t, f)
	gh.setPullField("mergeable_state", "clean")
	advanceClock(f, 10*time.Minute)
	checkWaits(t, f.engine)

	// When G-1's next agent calls merge_pr
	mergeRunOnce(t, f)

	// Then the run failed as timed out waiting for GitHub on the pushed head, and nothing merged
	want := "timed out after 10 minutes waiting for GitHub on the head pushed to pull request #5"
	if d := detail(t, f.store); d.Run == nil || d.Run.Status != factory.RunFailed || d.Run.FailureReason != want {
		t.Errorf("G-1's run = %+v, want failed with %q", d.Run, want)
	}
	if len(gh.mergesAsked()) != 0 {
		t.Errorf("merges asked = %v, want none", gh.mergesAsked())
	}
}

func TestMergePR_FailsTheRunWhenThePushedHeadGetsNoChecksInTimeEvenWhileTheMergeStateIsUnknown(t *testing.T) {
	t.Parallel()

	// Given G-1 held after a push moved PR #5 to push1 before merge_pr's update, no check on push1 for 10 minutes, and
	// GitHub not knowing the PR's mergeability
	gh := &mergeGitHub{updateReplies: []updateReply{raceReply}}
	f := behindFixture(t, gh)
	mergeRunOnce(t, f)
	gh.setPullField("mergeable_state", "clean")
	advanceClock(f, 10*time.Minute)
	checkWaits(t, f.engine)
	gh.setPullField("mergeable", nil)
	gh.setPullField("mergeable_state", "unknown")

	// When G-1's next agent calls merge_pr
	mergeRunOnce(t, f)

	// Then the run failed as timed out waiting for GitHub on the pushed head, rather than holding again
	want := "timed out after 10 minutes waiting for GitHub on the head pushed to pull request #5"
	if d := detail(t, f.store); d.Run == nil || d.Run.Status != factory.RunFailed || d.Run.FailureReason != want {
		t.Errorf("G-1's run = %+v, want failed with %q", d.Run, want)
	}
}

func TestMergePR_SendsAConflictWithTheBaseWhereAConflictGoesToday(t *testing.T) {
	t.Parallel()

	tests := map[string]updateReply{
		"the update refused for a merge conflict": {
			status: http.StatusUnprocessableEntity, message: "merge conflict between base and head",
		},
		"a pushed head that conflicts": {
			status: raceReply.status, message: raceReply.message, pushed: "push1", conflicts: true,
		},
	}
	for name, reply := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Given PR #5 at head abc, behind its base, and GitHub answering its update as the case says
			gh := &mergeGitHub{updateReplies: []updateReply{reply}}
			f := behindFixture(t, gh)

			// When the agent calls merge_pr
			answer := mergeRunOnce(t, f)

			// Then it is refused for the conflict, nothing merged, and G-1 is not held, so its agent picks the exit
			want := "pull request #5 cannot be merged now: it has conflicts with its base. Do not work around this."
			if !answer.IsError || answer.Content[0].Text != want {
				t.Errorf("answer = %+v, want the error %q", answer, want)
			}
			if len(gh.mergesAsked()) != 0 {
				t.Errorf("merges asked = %v, want none", gh.mergesAsked())
			}
			if d := detail(t, f.store); d.WaitFor != "" {
				t.Errorf("G-1 waits for %q, want no wait", d.WaitFor)
			}
		})
	}
}

func TestCheckWaits_SendsAnUpdatedPullRequestThatConflictsWithItsBaseWhereAConflictGoesToday(t *testing.T) {
	t.Parallel()

	// Given G-1 held after merge_pr updated PR #5's behind branch, and GitHub then reporting the PR as conflicting
	gh := &mergeGitHub{}
	f := behindFixture(t, gh)
	mergeRunOnce(t, f)
	gh.setPullField("mergeable", false)
	gh.setPullField("mergeable_state", "dirty")

	// When the engine checks the waits and runs G-1's next agent, which calls merge_pr
	checkWaits(t, f.engine)
	data := heldEvent(t, f)
	answer := mergeRunOnce(t, f)

	// Then the hold ended with the conflict event of PR #5 and led back to implement under a second agent, whose
	// merge_pr is refused for the conflict and merges nothing
	want := map[string]any{"event": "conflict", "pr": 5.0, "at": now.UTC().Format(time.RFC3339)}
	if diff := cmp.Diff(want, data); diff != "" {
		t.Errorf("event data (-want +got):\n%s", diff)
	}
	if implement := implementVisits(t, f); len(implement) != 2 || implement[0].Next != "implement" ||
		implement[1].Number != 2 {
		t.Errorf("implement visits = %+v, want the held one leading back to implement and a second agent", implement)
	}
	wantAnswer := "pull request #5 cannot be merged now: it has conflicts with its base. Do not work around this."
	if !answer.IsError || answer.Content[0].Text != wantAnswer {
		t.Errorf("answer = %+v, want the error %q", answer, wantAnswer)
	}
	if len(gh.mergesAsked()) != 0 {
		t.Errorf("merges asked = %v, want none", gh.mergesAsked())
	}
}

func TestMergePR_SaysWhyGitHubRefusedTheUpdate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		reply updateReply
		want  string
	}{
		{
			reply: updateReply{status: http.StatusForbidden, message: "Resource not accessible by integration"},
			want:  "403 Resource not accessible by integration",
		},
		{reply: updateReply{status: http.StatusNotFound, message: "Not Found"}, want: "404 Not Found"},
		{
			reply: updateReply{status: http.StatusUnprocessableEntity, message: "Validation Failed"},
			want:  "422 Validation Failed",
		},
		{reply: updateReply{status: http.StatusBadGateway, message: "Server Error"}, want: "502 Server Error"},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			t.Parallel()

			// Given PR #5 at head abc, behind its base, and GitHub refusing its update as the case says
			gh := &mergeGitHub{updateReplies: []updateReply{tt.reply}}
			f := behindFixture(t, gh)

			// When the agent calls merge_pr
			answer := mergeRunOnce(t, f)

			// Then it is refused with GitHub's status and message, nothing merged, and G-1 is not held
			want := "pull request #5 was not updated: GitHub refused the update: " + tt.want + "; nothing was merged. " +
				"Do not work around this."
			if !answer.IsError || answer.Content[0].Text != want {
				t.Errorf("answer = %+v, want the error %q", answer, want)
			}
			if len(gh.mergesAsked()) != 0 {
				t.Errorf("merges asked = %v, want none", gh.mergesAsked())
			}
			if d := detail(t, f.store); d.WaitFor != "" {
				t.Errorf("G-1 waits for %q, want no wait", d.WaitFor)
			}
		})
	}
}

func TestMergePR_SaysGitHubGaveNoAnswerToTheUpdate(t *testing.T) {
	t.Parallel()

	// Given PR #5 at head abc, behind its base, and GitHub never answering its update within the 50ms request limit,
	// which only the update reaches
	gh := &mergeGitHub{hangs: map[string]bool{"/repos/acme/widgets/pulls/5/update-branch": true}}
	f := behindFixture(t, gh)
	f.engine.GitHubRequestTimeout = 50 * time.Millisecond
	f.engine.LostAnswerDelay = time.Millisecond
	gh.onHang(f.engine.GitHubRequestsTimeOutOnCall())

	// When the agent calls merge_pr
	answer := mergeRunOnce(t, f)

	// Then it is refused saying GitHub gave no answer to the update, and nothing merged
	want := "pull request #5 may not be updated: GitHub gave no answer to the update of its branch within 50ms, and " +
		"its branch was still not updated when read after it; nothing was merged. Call merge_pr again, which reads " +
		"the PR first. Do not work around this."
	if !answer.IsError || answer.Content[0].Text != want {
		t.Errorf("answer = %+v, want the error %q", answer, want)
	}
	if len(gh.mergesAsked()) != 0 {
		t.Errorf("merges asked = %v, want none", gh.mergesAsked())
	}
}

func TestMergePR_FailsTheRunAfterTheBaseMovedThreeTimesInARow(t *testing.T) {
	t.Parallel()

	// Given PR #5 behind its base, updated by three merge_prs in a row, the base moving again after the checks passed
	// on each updated head
	gh := &mergeGitHub{}
	f := behindFixture(t, gh)
	for range 3 {
		mergeRunOnce(t, f)
		gh.setCheckRuns([]map[string]any{checkRun("build", "completed", "success")})
		checkWaits(t, f.engine)
		gh.setPullField("mergeable_state", "behind")
	}

	// When G-1's next agent calls merge_pr
	answer := mergeRunOnce(t, f)

	// Then the run failed naming the moving base, no fourth update was asked, and nothing merged
	want := "the base of pull request #5 moved 3 times in a row while the checks ran on its updated branch, so " +
		"merge_pr does not update it again"
	d := detail(t, f.store)
	if d.Run == nil || d.Run.Status != factory.RunFailed || d.Run.FailureReason != want {
		t.Errorf("G-1's run = %+v, want failed with %q", d.Run, want)
	}
	if !answer.IsError {
		t.Errorf("answer = %+v, want an error", answer)
	}
	if n := len(gh.updatesAsked()); n != 3 {
		t.Errorf("updates asked = %v, want three", gh.updatesAsked())
	}
	if len(gh.mergesAsked()) != 0 {
		t.Errorf("merges asked = %v, want none", gh.mergesAsked())
	}
}

func TestMergePR_CountsUpdatesInARowAcrossHoldsForTheMergeState(t *testing.T) {
	t.Parallel()

	// Given PR #5 behind its base, updated by three merge_prs, each time followed by a hold while GitHub worked out the
	// mergeability of the moved base, and the PR behind again after it
	gh := &mergeGitHub{}
	f := behindFixture(t, gh)
	for range 3 {
		mergeRunOnce(t, f)
		gh.setCheckRuns([]map[string]any{checkRun("build", "completed", "success")})
		checkWaits(t, f.engine)
		gh.setPullField("mergeable", nil)
		gh.setPullField("mergeable_state", "unknown")
		mergeRunOnce(t, f)
		gh.setPullField("mergeable", true)
		gh.setPullField("mergeable_state", "behind")
		checkWaits(t, f.engine)
	}

	// When G-1's next agent calls merge_pr
	mergeRunOnce(t, f)

	// Then the run failed naming the moving base, and no fourth update was asked
	want := "the base of pull request #5 moved 3 times in a row while the checks ran on its updated branch, so " +
		"merge_pr does not update it again"
	if d := detail(t, f.store); d.Run == nil || d.Run.Status != factory.RunFailed || d.Run.FailureReason != want {
		t.Errorf("G-1's run = %+v, want failed with %q", d.Run, want)
	}
	if n := len(gh.updatesAsked()); n != 3 {
		t.Errorf("updates asked = %v, want three", gh.updatesAsked())
	}
}

func TestMergePR_CountsUpdatesInARowAcrossHoldsForChecksThatRegisteredLate(t *testing.T) {
	t.Parallel()

	// Given PR #5 behind its base, updated by three merge_prs, each time followed by a hold for a check that
	// registered on the new head after the update hold settled, and the PR behind again after it
	gh := &mergeGitHub{}
	f := behindFixture(t, gh)
	for range 3 {
		mergeRunOnce(t, f)
		gh.setCheckRuns([]map[string]any{checkRun("build", "completed", "success")})
		checkWaits(t, f.engine)
		gh.setCheckRuns([]map[string]any{checkRun("build", "completed", "success"), checkRun("late", "queued", "")})
		gh.setPullField("mergeable_state", "clean")
		mergeRunOnce(t, f)
		gh.setCheckRuns([]map[string]any{checkRun("build", "completed", "success"), checkRun("late", "completed", "success")})
		gh.setPullField("mergeable_state", "behind")
		checkWaits(t, f.engine)
	}

	// When G-1's next agent calls merge_pr
	mergeRunOnce(t, f)

	// Then the run failed naming the moving base, and no fourth update was asked
	want := "the base of pull request #5 moved 3 times in a row while the checks ran on its updated branch, so " +
		"merge_pr does not update it again"
	if d := detail(t, f.store); d.Run == nil || d.Run.Status != factory.RunFailed || d.Run.FailureReason != want {
		t.Errorf("G-1's run = %+v, want failed with %q", d.Run, want)
	}
	if n := len(gh.updatesAsked()); n != 3 {
		t.Errorf("updates asked = %v, want three", gh.updatesAsked())
	}
}

// approvedBehindFixture is mergeApprovalFixture in a review: person_approval repo, with alice's approval of PR #5's
// head abc and the PR behind its base.
func approvedBehindFixture(t *testing.T) (fixture, *mergeGitHub) {
	t.Helper()
	f, gh := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
	gh.setReviews(ghReview("alice", "APPROVED", "abc"))
	gh.setPull(behindPull())
	return f, gh
}

// updateAndSettle has G-1's agent call merge_pr on the behind PR #5, which updates it to upd1, and settles the hold
// once the checks on upd1 passed.
func updateAndSettle(t *testing.T, f fixture, gh *mergeGitHub) {
	t.Helper()
	mergeRunOnce(t, f)
	gh.setCheckRuns([]map[string]any{checkRun("build", "completed", "success")})
	checkWaits(t, f.engine)
}

// assertHeldForApproval fails unless merge_pr answered approvalHold and G-1 is held at implement for person_approval
// with nothing merged.
func assertHeldForApproval(t *testing.T, f fixture, gh *mergeGitHub, answer toolAnswer) {
	t.Helper()
	if answer.IsError || answer.Content[0].Text != approvalHold {
		t.Errorf("answer = %+v, want %q", answer, approvalHold)
	}
	if d := detail(t, f.store); d.WaitFor != factory.WaitPersonApproval || d.Item.Station != "implement" {
		t.Errorf("G-1 at %s waits for %q, want held at implement for person_approval", d.Item.Station, d.WaitFor)
	}
	if asked := gh.mergesAsked(); len(asked) != 0 {
		t.Errorf("merges asked = %v, want none", asked)
	}
}

func TestMergePR_WaitsForANewApprovalOfTheHeadTheUpdateMade(t *testing.T) {
	t.Parallel()

	// Given alice approved PR #5 at abc, merge_pr updated its behind branch to upd1, the checks on upd1 passed, and
	// GitHub still reports the approval of abc as APPROVED
	f, gh := approvedBehindFixture(t)
	updateAndSettle(t, f, gh)

	// When G-1's next agent calls merge_pr
	answer := mergeRunOnce(t, f)

	// Then the approval of abc does not count for upd1: nothing merged and G-1 is held for person_approval
	assertHeldForApproval(t, f, gh, answer)
}

func TestMergePR_MergesTheUpdatedHeadOnceAPersonApprovedIt(t *testing.T) {
	t.Parallel()

	// Given alice approved PR #5 at abc, merge_pr updated its behind branch to upd1, the checks on upd1 passed, and
	// alice approved upd1
	f, gh := approvedBehindFixture(t)
	updateAndSettle(t, f, gh)
	gh.setReviews(ghReview("alice", "APPROVED", "abc"), ghReview("alice", "APPROVED", "upd1"))

	// When G-1's next agent calls merge_pr
	answer := mergeRunOnce(t, f)

	// Then PR #5 merged pinned to upd1
	if answer.IsError || answer.Content[0].Text != mergedAnswer {
		t.Errorf("answer = %+v, want %q", answer, mergedAnswer)
	}
	if diff := cmp.Diff([]map[string]string{{"merge_method": "squash", "sha": "upd1"}}, gh.mergesAsked()); diff != "" {
		t.Errorf("merges asked (-want +got):\n%s", diff)
	}
}

// lastEvent is the last event entry of the run runID.
func lastEvent(t *testing.T, f fixture, runID int64) factory.EventData {
	t.Helper()
	entries, err := f.store.RunEntries(t.Context(), runID)
	if err != nil {
		t.Fatalf("entries of run %d: %v", runID, err)
	}
	for _, e := range slices.Backward(entries) {
		if e.Kind != factory.KindEvent {
			continue
		}
		var data factory.EventData
		if err := json.Unmarshal(e.Data, &data); err != nil {
			t.Fatalf("event entry %s: %v", e.Data, err)
		}
		return data
	}
	t.Fatalf("run %d has no event entry", runID)
	return factory.EventData{}
}

func TestMergePR_RefusesASpawnedRunABehindPullRequestWithoutUpdatingIt(t *testing.T) {
	t.Parallel()

	// Given G-1 whose PR #5 is behind its base
	gh := &mergeGitHub{}
	f := checksFixture(t, gh)
	gh.setPull(behindPull())

	// When a spawned run at implement, which lists merge_pr, calls merge_pr
	answer := spawnedMergePR(t, f)

	// Then it is refused without an update asked of GitHub, and nothing was merged
	want := "pull request #5 is behind its base, and the checks on an updated head would have to finish first; " +
		"nothing was merged. A spawned run is not held until they finish, so merge_pr does not update the branch " +
		"for it. Do not work around this."
	if !answer.IsError || answer.Text != want {
		t.Errorf("answer = %+v, want the error %q", answer, want)
	}
	if len(gh.updatesAsked()) != 0 {
		t.Errorf("updates asked = %v, want none", gh.updatesAsked())
	}
	if len(gh.mergesAsked()) != 0 {
		t.Errorf("merges asked = %v, want none", gh.mergesAsked())
	}
}
