package engine_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
)

const mergedAnswer = "Merged pull request #5 by squash; its branch is kept. Now call finish."

func checkRun(name, status, conclusion string) map[string]any {
	run := map[string]any{"name": name, "status": status, "conclusion": nil}
	if conclusion != "" {
		run["conclusion"] = conclusion
	}
	return run
}

// checksFixture is a fixture whose work item's open PR #5 was reviewed at its head abc in a repo the factory may merge
// without approval, with gh's checks on that head.
func checksFixture(t *testing.T, gh *mergeGitHub) fixture {
	t.Helper()
	gh.pull = mergePull(branch, "open", false)
	gh.files = map[string]string{"main": mergesWithoutReview}
	f := mergePRFixture(t, gh, "acme/widgets")
	reviewedAt(t, f, "abc")
	return f
}

// queuedChecksFixture is checksFixture with G-1's agent at implement queued rather than started, so mergeRunOnce runs it.
func queuedChecksFixture(t *testing.T, gh *mergeGitHub) fixture {
	t.Helper()
	gh.pull = mergePull(branch, "open", false)
	gh.files = map[string]string{"main": mergesWithoutReview}
	f := mergePRFixture(t, gh, "acme/widgets")
	reviewedThenQueued(t, f, "abc")
	return f
}

func implementVisits(t *testing.T, f fixture) []visit {
	t.Helper()
	var implement []visit
	for _, v := range visitsOf(t, f, 1) {
		if v.Station == "implement" {
			implement = append(implement, v)
		}
	}
	return implement
}

// checksHold is merge_pr's answer when the build check on PR #5 still runs.
const checksHold = "the checks on pull request #5 are still running (build). The run is over and the work item waits " +
	"until GitHub has finished, then merge runs again: end your turn without another tool call. Do not work around " +
	"this."

func TestMergePR_MergesAHeadWhoseChecksAllPassed(t *testing.T) {
	t.Parallel()

	// Given a head whose check run and commit status both succeeded
	gh := &mergeGitHub{
		checkRuns: [][]map[string]any{{checkRun("build", "completed", "success")}},
		statuses:  []map[string]any{{"context": "ci/lint", "state": "success"}},
	}
	f := checksFixture(t, gh)

	// When the agent calls merge_pr
	answer := callMergePR(t, f, 5, "{}")

	// Then the PR merged pinned to abc
	if diff := cmp.Diff([]map[string]string{{"merge_method": "squash", "sha": "abc"}}, gh.mergesAsked()); diff != "" {
		t.Errorf("merges asked (-want +got):\n%s", diff)
	}
	if answer.IsError || answer.Text != mergedAnswer {
		t.Errorf("answer = %+v, want %q", answer, mergedAnswer)
	}
}

func TestMergePR_RefusesAHeadWithAFailedCheck(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		gh   *mergeGitHub
		want string
	}{
		{
			name: "check run",
			gh: &mergeGitHub{checkRuns: [][]map[string]any{{
				checkRun("build", "completed", "success"), checkRun("test", "completed", "failure"),
			}}},
			want: "the check test failed on pull request #5's head abc; it cannot merge. Do not work around this.",
		},
		{
			name: "commit status",
			gh: &mergeGitHub{statuses: []map[string]any{
				{"context": "ci/lint", "state": "success"}, {"context": "ci/deploy", "state": "error"},
			}},
			want: "the check ci/deploy failed on pull request #5's head abc; it cannot merge. Do not work around this.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given the PR's head with the case's failed check
			f := checksFixture(t, tt.gh)

			// When the agent calls merge_pr
			answer := callMergePR(t, f, 5, "{}")

			// Then it is refused naming the check, and no merge was asked of GitHub
			if !answer.IsError || answer.Text != tt.want {
				t.Errorf("answer = %+v, want the error %q", answer, tt.want)
			}
			if len(tt.gh.mergesAsked()) != 0 {
				t.Errorf("merges asked = %v, want none", tt.gh.mergesAsked())
			}
		})
	}
}

func TestMergePR_HoldsTheWorkItemAtOnceWhileChecksStillRun(t *testing.T) {
	t.Parallel()

	// Given a check run and a commit status that still run, and one check run that succeeded
	gh := &mergeGitHub{
		checkRuns: [][]map[string]any{{checkRun("build", "queued", ""), checkRun("lint", "completed", "success")}},
		statuses:  []map[string]any{{"context": "ci/deploy", "state": "pending"}},
	}
	f := queuedChecksFixture(t, gh)

	// When the agent calls merge_pr and ends its turn
	answer := mergeRunOnce(t, f)

	// Then it is refused naming the running checks after one read of them, G-1 is held at implement for pr_settled
	// with no agent running, and no merge was asked of GitHub
	want := "the checks on pull request #5 are still running (build, ci/deploy). The run is over and the work item " +
		"waits until GitHub has finished, then merge runs again: end your turn without another tool call. Do not " +
		"work around this."
	if !answer.IsError || answer.Content[0].Text != want {
		t.Errorf("answer = %+v, want the error %q", answer, want)
	}
	if reads := gh.checkRunReads(); reads != 1 {
		t.Errorf("check run reads = %d, want 1", reads)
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

func TestCheckWaits_MergesAWorkItemHeldForRunningChecksOnceTheyPass(t *testing.T) {
	t.Parallel()

	// Given G-1 held at implement while its build check ran, and the check then succeeding
	gh := &mergeGitHub{checkRuns: [][]map[string]any{
		{checkRun("build", "in_progress", "")},
		{checkRun("build", "completed", "success")},
	}}
	f := queuedChecksFixture(t, gh)
	if held := mergeRunOnce(t, f); held.Content[0].Text != checksHold {
		t.Fatalf("first answer = %+v, want %q", held, checksHold)
	}

	// When the runner checks the waits and runs G-1's next agent, which calls merge_pr
	checkWaits(t, f.runner)
	answer := mergeRunOnce(t, f)

	// Then G-1 went back to implement under a second agent, and PR #5 merged pinned to abc
	if got := implementVisits(t, f); len(got) != 2 || got[0].Next != "implement" || got[1].Number != 2 {
		t.Errorf("implement visits = %+v, want the held one leading back to implement and a second agent", got)
	}
	if diff := cmp.Diff([]map[string]string{{"merge_method": "squash", "sha": "abc"}}, gh.mergesAsked()); diff != "" {
		t.Errorf("merges asked (-want +got):\n%s", diff)
	}
	if answer.IsError || answer.Content[0].Text != mergedAnswer {
		t.Errorf("answer = %+v, want %q", answer, mergedAnswer)
	}
}

func TestCheckWaits_BringsAWorkItemHeldForRunningChecksBackToItsStationAtMaxVisitsOnceTheyPass(t *testing.T) {
	t.Parallel()

	// Given G-1 held at implement, whose max_visits is 1, while its build check ran, and the check then succeeding
	gh := &mergeGitHub{checkRuns: [][]map[string]any{
		{checkRun("build", "in_progress", "")},
		{checkRun("build", "completed", "success")},
	}}
	f := queuedChecksFixture(t, gh)
	stations := f.runner.Definition.Current().Factories[0].Stations
	for i := range stations {
		if stations[i].Name == "implement" {
			stations[i].MaxVisits = 1
		}
	}
	if held := mergeRunOnce(t, f); held.Content[0].Text != checksHold {
		t.Fatalf("first answer = %+v, want %q", held, checksHold)
	}

	// When the runner checks the waits and runs G-1's next agent, which calls merge_pr
	checkWaits(t, f.runner)
	answer := mergeRunOnce(t, f)

	// Then the hold returned G-1 to implement, as the visit it held, and its next agent merged PR #5
	if got := implementVisits(t, f); len(got) != 2 || got[0].Next != "implement" || got[1].Number != 2 {
		t.Errorf("implement visits = %+v, want the held one leading back to implement and a second agent", got)
	}
	if answer.IsError || answer.Content[0].Text != mergedAnswer {
		t.Errorf("answer = %+v, want %q", answer, mergedAnswer)
	}
}

func TestCheckWaits_KeepsAWorkItemHeldWhileItsChecksStillRun(t *testing.T) {
	t.Parallel()

	// Given G-1 held at implement while its build check runs, and the check still running
	gh := &mergeGitHub{checkRuns: [][]map[string]any{{checkRun("build", "in_progress", "")}}}
	f := queuedChecksFixture(t, gh)
	mergeRunOnce(t, f)
	before := visitsOf(t, f, 1)

	// When the runner checks the waits
	checkWaits(t, f.runner)

	// Then G-1 is still held at implement for pr_settled, with no new visit
	if d := detail(t, f.store); d.Item.Station != "implement" || d.WaitFor != factory.WaitPRSettled {
		t.Errorf("G-1 at %s waits for %q, want held at implement for pr_settled", d.Item.Station, d.WaitFor)
	}
	if diff := cmp.Diff(before, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("visits (-before +after):\n%s", diff)
	}
}

func TestCheckWaits_BringsAWorkItemWhoseCheckFailedWhileHeldBackToMergeWhichRefusesIt(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		check string
		want  string
	}{
		{
			name: "a named check", check: "test",
			want: "the check test failed on pull request #5's head abc; it cannot merge. Do not work around this.",
		},
		{
			name: "a check without a name", check: "",
			want: "the check (unnamed) failed on pull request #5's head abc; it cannot merge. Do not work around this.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given G-1 held at implement while the case's check ran, and the check then failing
			gh := &mergeGitHub{checkRuns: [][]map[string]any{
				{checkRun(tt.check, "in_progress", "")},
				{checkRun(tt.check, "completed", "failure")},
			}}
			f := queuedChecksFixture(t, gh)
			mergeRunOnce(t, f)

			// When the runner checks the waits and runs G-1's next agent, which calls merge_pr
			checkWaits(t, f.runner)
			answer := mergeRunOnce(t, f)

			// Then G-1 went back to implement under a second agent, whose merge_pr is refused for the failed check as
			// any failed check is, and no merge was asked of GitHub
			if got := implementVisits(t, f); len(got) != 2 || got[0].Next != "implement" || got[1].Number != 2 {
				t.Errorf("implement visits = %+v, want the held one leading back to implement and a second agent", got)
			}
			if !answer.IsError || answer.Content[0].Text != tt.want {
				t.Errorf("answer = %+v, want the error %q", answer, tt.want)
			}
			if len(gh.mergesAsked()) != 0 {
				t.Errorf("merges asked = %v, want none", gh.mergesAsked())
			}
		})
	}
}

func TestMergePR_MergesAHeadWithNoChecksAtAll(t *testing.T) {
	t.Parallel()

	// Given a head with no check runs and no commit statuses
	gh := &mergeGitHub{}
	f := checksFixture(t, gh)

	// When the agent calls merge_pr
	answer := callMergePR(t, f, 5, "{}")

	// Then the PR merged pinned to abc
	if diff := cmp.Diff([]map[string]string{{"merge_method": "squash", "sha": "abc"}}, gh.mergesAsked()); diff != "" {
		t.Errorf("merges asked (-want +got):\n%s", diff)
	}
	if answer.IsError || answer.Text != mergedAnswer {
		t.Errorf("answer = %+v, want %q", answer, mergedAnswer)
	}
}

func TestCheckWaits_BringsAWorkItemHeldForRunningChecksBackToMergeOnceItsPRIsClosed(t *testing.T) {
	t.Parallel()

	// Given G-1 held at implement while its build check runs, and a person then closing PR #5 without merging
	gh := &mergeGitHub{checkRuns: [][]map[string]any{{checkRun("build", "in_progress", "")}}}
	f := queuedChecksFixture(t, gh)
	mergeRunOnce(t, f)
	gh.setPull(mergePull(branch, "closed", false))

	// When the runner checks the waits and runs G-1's next agent, which calls merge_pr
	checkWaits(t, f.runner)
	answer := mergeRunOnce(t, f)

	// Then G-1 went back to implement under a second agent, whose merge_pr says the PR was closed
	if got := implementVisits(t, f); len(got) != 2 || got[0].Next != "implement" || got[1].Number != 2 {
		t.Errorf("implement visits = %+v, want the held one leading back to implement and a second agent", got)
	}
	want := "pull request #5 was closed without merging, so a person has to decide what happens to the work item. " +
		"Do not work around this."
	if !answer.IsError || answer.Content[0].Text != want {
		t.Errorf("answer = %+v, want the error %q", answer, want)
	}
}

func TestCheckWaits_HandsTheMergeAgentAfterACheckHoldTheSummaryTheHeldAgentGot(t *testing.T) {
	t.Parallel()

	// Given G-1 reviewed with the summary "Reviewed.", then held at implement while its build check ran, and the check
	// then succeeding
	gh := &mergeGitHub{checkRuns: [][]map[string]any{
		{checkRun("build", "in_progress", "")},
		{checkRun("build", "completed", "success")},
	}}
	f := queuedChecksFixture(t, gh)
	mergeRunOnce(t, f)

	// When the runner checks the waits and runs G-1's next agent
	checkWaits(t, f.runner)
	mergeRunOnce(t, f)

	// Then that agent's handoff still holds the review's summary
	runs := entriesByRun(t, f)
	if len(runs) != 3 {
		t.Fatalf("runs = %d, want review, the held agent and the next agent", len(runs))
	}
	if text := handoffOf(t, runs[2]).Text; !strings.Contains(text, "Reviewed.") {
		t.Errorf("next agent's handoff text = %q, want it to hold the review's summary", text)
	}
}

func TestCheckWaits_RecordsAPRClosedDuringACheckHoldAsClosedRatherThanAsFinishedChecks(t *testing.T) {
	t.Parallel()

	// Given G-1 held at implement while its build check runs, and a person then closing PR #5 without merging
	gh := &mergeGitHub{checkRuns: [][]map[string]any{{checkRun("build", "in_progress", "")}}}
	f := queuedChecksFixture(t, gh)
	mergeRunOnce(t, f)
	gh.setPull(mergePull(branch, "closed", false))

	// When the runner checks the waits
	checkWaits(t, f.runner)

	// Then G-1's history records the PR as closed
	var events []string
	for _, entries := range entriesByRun(t, f) {
		for _, e := range entries {
			if e.Kind != factory.KindEvent {
				continue
			}
			var data factory.EventData
			if err := json.Unmarshal(e.Data, &data); err != nil {
				t.Fatalf("event entry %s: %v", e.Data, err)
			}
			events = append(events, data.Event)
		}
	}
	if diff := cmp.Diff([]string{factory.EventClosed}, events); diff != "" {
		t.Errorf("events (-want +got):\n%s", diff)
	}
}

// spawnedMergePR starts a run of G-1 whose work item holds PR #5, spawns a run at implement from it, and answers what
// merge_pr answers through the spawned run's tools.
func spawnedMergePR(t *testing.T, f fixture) engine.ToolResult {
	t.Helper()
	issue, err := factory.NewEntry(factory.KindIssue, factory.IssueData{Title: "Label the button"}, now)
	if err != nil {
		t.Fatal(err)
	}
	parentID, _, err := f.store.StartRun(t.Context(), "G", 1, now.Add(-time.Minute), issue)
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	if err := f.store.SetPullRequest(t.Context(), parentID, 5, "https://github.com/acme/widgets/pull/5"); err != nil {
		t.Fatal(err)
	}
	spawnID, _, err := f.store.SpawnRun(t.Context(), parentID, "implement", "Merge it", "Merge the PR.", 0, now)
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	if err := f.store.StartQueuedSpawn(t.Context(), spawnID, now); err != nil {
		t.Fatalf("start spawn: %v", err)
	}
	const token = "spawn-token"
	sum := sha256.Sum256([]byte(token))
	if err := f.store.SetRunMCPTokenHash(t.Context(), spawnID, hex.EncodeToString(sum[:])); err != nil {
		t.Fatal(err)
	}
	tools, ok, err := f.runner.MCPTools(t.Context(), token)
	if err != nil || !ok {
		t.Fatalf("MCPTools = %t, %v; want the spawned run's tools", ok, err)
	}
	answer, err := tools.Call(t.Context(), "merge_pr", json.RawMessage("{}"))
	if err != nil {
		t.Fatalf("Call merge_pr: %v", err)
	}
	return answer
}

func TestMergePR_TellsASpawnedRunThatNothingHoldsItWhileChecksStillRun(t *testing.T) {
	t.Parallel()

	// Given G-1 whose PR #5's build check still runs
	gh := &mergeGitHub{checkRuns: [][]map[string]any{{checkRun("build", "in_progress", "")}}}
	f := checksFixture(t, gh)

	// When a spawned run at implement, which lists merge_pr, calls merge_pr
	answer := spawnedMergePR(t, f)

	// Then it is refused, saying that nothing merged and nothing holds the work item for the checks
	want := "the checks on pull request #5 are still running (build); nothing was merged. A spawned run is not held " +
		"until they finish: call merge_pr again once they have. Do not work around this."
	if !answer.IsError || answer.Text != want {
		t.Errorf("answer = %+v, want the error %q", answer, want)
	}
}

func TestCheckWaits_BringsAHeldWorkItemBackToItsStationWhenItsSkipLeadsToAStationAtMaxVisits(t *testing.T) {
	t.Parallel()

	// Given G-1 held at implement, whose max_visits is 1 and whose skip leads to review (max_visits 1, visited once)
	// once the checks passed, while its build check ran, and the check then succeeding
	gh := &mergeGitHub{checkRuns: [][]map[string]any{
		{checkRun("build", "in_progress", "")},
		{checkRun("build", "completed", "success")},
	}}
	f := queuedChecksFixture(t, gh)
	stations := f.runner.Definition.Current().Factories[0].Stations
	for i := range stations {
		stations[i].MaxVisits = 1
		if stations[i].Name == "implement" {
			stations[i].Skip = &factory.Skip{When: &factory.Requires{ChecksPassed: true}, To: "review"}
		}
	}
	if held := mergeRunOnce(t, f); held.Content[0].Text != checksHold {
		t.Fatalf("first answer = %+v, want %q", held, checksHold)
	}

	// When the runner checks the waits
	checkWaits(t, f.runner)

	// Then the hold returned G-1 to implement, as the visit it held, rather than keeping it waiting
	if d := detail(t, f.store); d.Item.Station != "implement" || d.WaitFor != "" {
		t.Errorf("G-1 at %s waits for %q, want back at implement with no wait", d.Item.Station, d.WaitFor)
	}
}
