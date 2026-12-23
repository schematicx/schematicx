package run_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/workitem"
)

// Recreates the approval cases of MergeStationTest, MergeOriginTest and RepoPolicyOriginTest of the old engine at
// 723c29a5.

// mergesAfterApproval is a repo.yaml that lets the factory merge once a person approved.
const mergesAfterApproval = "merge: factory\nreview: person_approval\n"

// approvalHold is merge_pr's answer when PR #5 still needs a person's approval.
const approvalHold = "Not merged yet: Pull request #5 needs a person's approval at its head commit. It merges once a " +
	"person approves it on GitHub. The run is over and the work item waits for the approval: end your turn without " +
	"another tool call."

func ghReview(login, state, commit string) map[string]any {
	return map[string]any{"user": map[string]any{"login": login}, "state": state, "commit_id": commit}
}

// mergeApprovalFixture is G-1, filed by origin (none when nil), at implement, which lists merge_pr, with a run queued
// there after a review approved its open PR #5 at its head abc, in a repo the factory may merge whose default branch
// has repoYAML. The gizmo factory has a station triage whose create_issue has originApproval as its approval setting.
// alice is trusted and factory-bot is the factory's own login.
func mergeApprovalFixture(t *testing.T, repoYAML string, origin *workitem.Origin, originApproval string) (fixture,
	*mergeGitHub,
) {
	t.Helper()
	gh := &mergeGitHub{pull: mergePull(branch, "open", false), files: map[string]string{"main": repoYAML}}
	f := withMergePR(t, newFixtureForItem(t, "", workitem.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets", Issue: 7, Title: "Label the button",
		Body: "The save button has no label.", Author: "octocat", IssueCreatedAt: now.Add(-time.Hour),
		Station: "implement", CreatedAt: now.Add(-time.Minute), Origin: origin,
	}, nil), gh, "acme/widgets")
	f.runner.Trust = github.NewTrust("factory-bot", []string{"alice"})
	stations := &f.runner.Definition.Current().Factories[0].Stations
	*stations = append(*stations, definition.Station{
		Name: "triage", Prompt: "Triage.", Next: to("implement"),
		Tools: []definition.Tool{{Name: "create_issue", Settings: definition.ToolSettings{Approval: originApproval}}},
	})
	reviewedThenQueued(t, f, "abc")
	return f, gh
}

// reviewedThenQueued stores a finished review of G-1 that approved head and sent it on to implement, with the run
// of implement's first agent queued there.
func reviewedThenQueued(t *testing.T, f fixture, head string) {
	t.Helper()
	stations := &f.runner.Definition.Current().Factories[0].Stations
	*stations = append(*stations, definition.Station{
		Name: "review", Prompt: "Review the PR.", Tools: []definition.Tool{{Name: "read_pr"}}, Next: to("implement"),
	})
	setStation(t, f, "review")
	at := now.Add(-time.Hour)
	start, err := run.NewEntry(run.KindIssue, run.IssueData{Title: "Label the button"}, at)
	if err != nil {
		t.Fatal(err)
	}
	runID, _, err := f.store.StartRun(t.Context(), "G", 1, at, start)
	if err != nil {
		t.Fatalf("start review: %v", err)
	}
	done, err := run.NewEntry(run.KindDone, map[string]string{}, at.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	finish := run.Finish{Summary: "Reviewed.", Short: "reviewed", Next: "implement", ReviewedHead: head}
	if _, _, _, err := f.store.FinishRunAndMove(t.Context(), runID, done, finish, run.WaitStation{},
		at.Add(time.Minute)); err != nil {
		t.Fatalf("finish review: %v", err)
	}
}

func TestMergePR_MergesOnlyWithATrustedApprovalOfTheCurrentHead(t *testing.T) {
	tests := []struct {
		name    string
		reviews []map[string]any
		merged  bool
	}{
		{name: "no review"},
		{name: "trusted approval of the head", reviews: []map[string]any{ghReview("alice", "APPROVED", "abc")}, merged: true},
		{name: "trusted approval of an older head", reviews: []map[string]any{ghReview("alice", "APPROVED", "old1")}},
		{name: "untrusted approval of the head", reviews: []map[string]any{ghReview("mallory", "APPROVED", "abc")}},
		{name: "the factory's own approval", reviews: []map[string]any{ghReview("factory-bot", "APPROVED", "abc")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a repo whose repo.yaml says review: person_approval, G-1 with no origin, and the case's reviews
			f, gh := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
			gh.setReviews(tt.reviews...)

			// When the agent calls merge_pr
			answer := mergeRunOnce(t, f)

			// Then an approved PR merges pinned to its head; any other is held for a person's approval, unmerged
			if tt.merged {
				want := []map[string]string{{"merge_method": "squash", "sha": "abc"}}
				if diff := cmp.Diff(want, gh.mergesAsked()); diff != "" {
					t.Errorf("merges asked (-want +got):\n%s", diff)
				}
				return
			}
			if answer.IsError || answer.Content[0].Text != approvalHold {
				t.Errorf("answer = %+v, want %q", answer, approvalHold)
			}
			if d := detail(t, f.store); d.WaitFor != run.WaitPersonApproval || d.Item.Station != "implement" {
				t.Errorf("G-1 at %s waits for %q, want held at implement for person_approval", d.Item.Station, d.WaitFor)
			}
			if asked := gh.mergesAsked(); len(asked) != 0 {
				t.Errorf("merges asked = %v, want none", asked)
			}
		})
	}
}

func TestMergePR_RefusesAPRATrustedPersonRequestedChangesOn(t *testing.T) {
	// Given a repo that needs a person's approval, and alice's change request after her approval of abc
	f, gh := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
	gh.setReviews(ghReview("alice", "APPROVED", "abc"), ghReview("alice", "CHANGES_REQUESTED", "abc"))

	// When the agent calls merge_pr
	answer := mergeRunOnce(t, f)

	// Then it is refused because a person requested changes, and nothing merged
	want := "a person requested changes on pull request #5, so it is not approved. Do not work around this."
	if !answer.IsError || answer.Content[0].Text != want {
		t.Errorf("answer = %+v, want the error %q", answer, want)
	}
	if asked := gh.mergesAsked(); len(asked) != 0 {
		t.Errorf("merges asked = %v, want none", asked)
	}
}

func TestMergePR_LetsTheOriginStationsApprovalSettingDecideOverTheRepos(t *testing.T) {
	triage := &workitem.Origin{Factory: "gizmo", Station: "triage"}
	tests := []struct {
		name     string
		repoYAML string
		origin   *workitem.Origin
		approval string
		held     bool
	}{
		{name: "origin says none, repo person_approval", repoYAML: mergesAfterApproval, origin: triage, approval: "none"},
		{
			name: "origin says person_approval, repo none", repoYAML: mergesWithoutReview, origin: triage,
			approval: "person_approval", held: true,
		},
		{name: "origin without a setting, repo person_approval", repoYAML: mergesAfterApproval, origin: triage, held: true},
		{name: "no origin, repo none", repoYAML: mergesWithoutReview},
		{name: "no origin, repo person_approval", repoYAML: mergesAfterApproval, held: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given G-1 with the case's origin and repo.yaml, reviewed at its head, and no person's approval
			f, gh := mergeApprovalFixture(t, tt.repoYAML, tt.origin, tt.approval)

			// When the agent calls merge_pr
			mergeRunOnce(t, f)

			// Then G-1 is held for person_approval with nothing merged when approval is required, else it merged
			d := detail(t, f.store)
			if held := d.WaitFor == run.WaitPersonApproval; held != tt.held {
				t.Errorf("G-1 waits for %q, want held %t", d.WaitFor, tt.held)
			}
			if merged := len(gh.mergesAsked()) == 1; merged == tt.held {
				t.Errorf("merges asked = %v, want merged %t", gh.mergesAsked(), !tt.held)
			}
		})
	}
}

func TestCheckWaits_BringsAPRHeldForApprovalBackToTheMergeStationWhichThenMergesIt(t *testing.T) {
	// Given G-1 held at implement for a person's approval, and alice then approving its head abc
	f, gh := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
	mergeRunOnce(t, f)
	gh.setReviews(ghReview("alice", "APPROVED", "abc"))

	// When the runner checks the waits and runs G-1's next agent, which calls merge_pr
	checkWaits(t, f.runner)
	answer := mergeRunOnce(t, f)

	// Then G-1 went back to implement under a new agent, and PR #5 merged pinned to abc
	var implement []visit
	for _, v := range visitsOf(t, f, 1) {
		if v.Station == "implement" {
			implement = append(implement, v)
		}
	}
	if len(implement) != 2 || implement[0].Next != "implement" || implement[1].Number != 2 {
		t.Errorf("implement visits = %+v, want the held one leading back to implement and a second agent", implement)
	}
	if diff := cmp.Diff([]map[string]string{{"merge_method": "squash", "sha": "abc"}}, gh.mergesAsked()); diff != "" {
		t.Errorf("merges asked (-want +got):\n%s", diff)
	}
	if !strings.HasPrefix(answer.Content[0].Text, "Merged pull request #5") {
		t.Errorf("answer = %+v, want the merge", answer)
	}
}

func TestCheckWaits_BringsAPRHeldForApprovalBackToTheMergeStationWhenATrustedPersonRequestsChanges(t *testing.T) {
	// Given G-1 held at implement for a person's approval, and alice then requesting changes at its head abc
	f, gh := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
	mergeRunOnce(t, f)
	gh.setReviews(ghReview("alice", "CHANGES_REQUESTED", "abc"))

	// When the runner checks the waits and runs G-1's next agent, which calls merge_pr
	checkWaits(t, f.runner)
	held, err := f.store.AgentRun(t.Context(), "G", 1, "implement", 1)
	if err != nil {
		t.Fatalf("read the held run: %v", err)
	}
	answer := mergeRunOnce(t, f)

	// Then the held run ended with the changes_requested event of PR #5 and led back to implement under a second
	// agent, whose merge_pr is refused for the requested changes
	if len(held.Entries) == 0 || held.Entries[len(held.Entries)-1].Kind != run.KindEvent {
		t.Fatalf("held run entries = %+v, want an event entry last", held.Entries)
	}
	var data map[string]any
	if err := json.Unmarshal(held.Entries[len(held.Entries)-1].Data, &data); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"event": "changes_requested", "pr": 5.0, "at": now.UTC().Format(time.RFC3339)}
	if diff := cmp.Diff(want, data); diff != "" {
		t.Errorf("event data (-want +got):\n%s", diff)
	}
	var implement []visit
	for _, v := range visitsOf(t, f, 1) {
		if v.Station == "implement" {
			implement = append(implement, v)
		}
	}
	if len(implement) != 2 || implement[0].Next != "implement" || implement[1].Number != 2 {
		t.Errorf("implement visits = %+v, want the held one leading back to implement and a second agent", implement)
	}
	refusal := "a person requested changes on pull request #5, so it is not approved. Do not work around this."
	if !answer.IsError || answer.Content[0].Text != refusal {
		t.Errorf("answer = %+v, want the error %q", answer, refusal)
	}
	if asked := gh.mergesAsked(); len(asked) != 0 {
		t.Errorf("merges asked = %v, want none", asked)
	}
}

func TestCheckWaits_KeepsAPRHeldForApprovalWhenChangesAreRequestedByAnUntrustedLoginOrItsOwn(t *testing.T) {
	tests := map[string]string{
		"an untrusted login":    "mallory",
		"the token's own login": "factory-bot",
	}
	for name, login := range tests {
		t.Run(name, func(t *testing.T) {
			// Given G-1 held at implement for a person's approval, and the case's login requesting changes at abc
			f, gh := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
			mergeRunOnce(t, f)
			before := visitsOf(t, f, 1)
			gh.setReviews(ghReview(login, "CHANGES_REQUESTED", "abc"))

			// When the runner checks the waits
			checkWaits(t, f.runner)

			// Then G-1 is still held at implement for the approval, with no new visit
			d := detail(t, f.store)
			if d.Item.Station != "implement" || d.WaitFor != "person_approval" {
				t.Errorf("G-1 at %q waiting for %q, want implement waiting for person_approval", d.Item.Station, d.WaitFor)
			}
			if diff := cmp.Diff(before, visitsOf(t, f, 1)); diff != "" {
				t.Errorf("visits (-before +after):\n%s", diff)
			}
		})
	}
}

func TestMergePR_RefusesAnApprovalRequiredMergeWhenTheTokensLoginIsUnknown(t *testing.T) {
	// Given a repo that needs a person's approval, a trust whose token's login is unknown and that lists alice, and
	// alice's approval of the head abc
	f, gh := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
	f.runner.Trust = github.NewTrust("", []string{"alice"})
	gh.setReviews(ghReview("alice", "APPROVED", "abc"))

	// When the agent calls merge_pr
	answer := mergeRunOnce(t, f)

	// Then it is refused saying the token's login is unknown, and no merge was asked of GitHub
	want := "the token's own login could not be read, so an approval of pull request #5 cannot be told apart from " +
		"the factory's own; nothing was merged. Call merge_pr again. Do not work around this."
	if !answer.IsError || answer.Content[0].Text != want {
		t.Errorf("answer = %+v, want the error %q", answer, want)
	}
	if asked := gh.mergesAsked(); len(asked) != 0 {
		t.Errorf("merges asked = %v, want none", asked)
	}
}

func TestMergePR_TellsASpawnedRunThatNothingHoldsItForAnApproval(t *testing.T) {
	// Given a repo whose repo.yaml says review: person_approval, and G-1's PR #5 with no review
	f, _ := mergeApprovalFixture(t, mergesAfterApproval, nil, "")

	// When a spawned run at implement, which lists merge_pr, calls merge_pr
	answer := spawnedMergePR(t, f)

	// Then it is refused, saying that nothing merged and nothing holds the work item for the approval
	want := "Pull request #5 needs a person's approval at its head commit; nothing was merged. A spawned run is not " +
		"held for the approval: call merge_pr again once a person has approved it. Do not work around this."
	if !answer.IsError || answer.Text != want {
		t.Errorf("answer = %+v, want the error %q", answer, want)
	}
}

func TestMergePR_RefusesAnUnapprovedPRWithAThreadATrustedReviewerLeftOpen(t *testing.T) {
	// Given a repo that needs a person's approval, no approval, and an open thread on made.txt:1 last commented by alice
	f, gh := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
	gh.setThreads(threadsAnswer(false, ghComment("alice", "Why this name?")))

	// When the agent calls merge_pr
	answer := mergeRunOnce(t, f)

	// Then it is refused naming the thread and its author, nothing merged, and G-1 is not held for an approval
	want := "a trusted reviewer left review threads to answer on pull request #5: made.txt:1 by alice. " +
		"Do not work around this."
	if !answer.IsError || answer.Content[0].Text != want {
		t.Errorf("answer = %+v, want the error %q", answer, want)
	}
	if asked := gh.mergesAsked(); len(asked) != 0 {
		t.Errorf("merges asked = %v, want none", asked)
	}
	if d := detail(t, f.store); d.WaitFor == run.WaitPersonApproval {
		t.Errorf("G-1 waits for %q, want it not held for person_approval", d.WaitFor)
	}
}

func TestMergePR_RefusesAnApprovedPRWithAThreadATrustedReviewerLeftOpen(t *testing.T) {
	// Given a repo that needs a person's approval, alice's approval of the head abc, and her open thread on made.txt:1
	f, gh := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
	gh.setReviews(ghReview("alice", "APPROVED", "abc"))
	gh.setThreads(threadsAnswer(false, ghComment("alice", "Why this name?")))

	// When the agent calls merge_pr
	answer := mergeRunOnce(t, f)

	// Then it is refused naming the thread, and nothing merged
	want := "a trusted reviewer left review threads to answer on pull request #5: made.txt:1 by alice. " +
		"Do not work around this."
	if !answer.IsError || answer.Content[0].Text != want {
		t.Errorf("answer = %+v, want the error %q", answer, want)
	}
	if asked := gh.mergesAsked(); len(asked) != 0 {
		t.Errorf("merges asked = %v, want none", asked)
	}
}

func TestMergePR_HoldsForApprovalWhenNoThreadIsLeftToAnswer(t *testing.T) {
	marker, err := github.CommentMarker("reply", "G-1")
	if err != nil {
		t.Fatal(err)
	}
	tests := map[string]string{
		"a resolved thread": threadsAnswer(true, ghComment("alice", "Why this name?")),
		"a thread last commented by an untrusted login": threadsAnswer(false,
			ghComment("alice", "Why this name?"), ghComment("mallory", "Agreed.")),
		"a thread last commented by the token's login": threadsAnswer(false,
			ghComment("alice", "Why this name?"), ghComment("factory-bot", "It says what it holds.")),
		"a thread last commented with the factory's own marker": threadsAnswer(false,
			ghComment("alice", "Why this name?"), ghComment("factory-bot", "It says what it holds.\n"+marker)),
	}
	for name, threads := range tests {
		t.Run(name, func(t *testing.T) {
			// Given a repo that needs a person's approval, no approval, and the case's thread
			f, gh := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
			gh.setThreads(threads)

			// When the agent calls merge_pr
			answer := mergeRunOnce(t, f)

			// Then it is held for a person's approval, not refused for the thread
			if answer.IsError || answer.Content[0].Text != approvalHold {
				t.Errorf("answer = %+v, want %q", answer, approvalHold)
			}
		})
	}
}

func TestMergePR_MergesAnApprovedPRWithoutReviewThreads(t *testing.T) {
	// Given a repo that needs a person's approval, alice's approval of the head abc, and no review threads
	f, gh := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
	gh.setReviews(ghReview("alice", "APPROVED", "abc"))

	// When the agent calls merge_pr
	answer := mergeRunOnce(t, f)

	// Then PR #5 merged pinned to abc
	if diff := cmp.Diff([]map[string]string{{"merge_method": "squash", "sha": "abc"}}, gh.mergesAsked()); diff != "" {
		t.Errorf("merges asked (-want +got):\n%s", diff)
	}
	if !strings.HasPrefix(answer.Content[0].Text, "Merged pull request #5") {
		t.Errorf("answer = %+v, want the merge", answer)
	}
}

func TestMergePR_RefusesAnApprovalRequiredMergeWhenTheReviewThreadsCannotBeRead(t *testing.T) {
	// Given a repo that needs a person's approval, alice's approval of the head abc, and GitHub failing the threads read
	f, gh := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
	gh.setReviews(ghReview("alice", "APPROVED", "abc"))
	gh.mu.Lock()
	gh.threadsDown = true
	gh.mu.Unlock()

	// When the agent calls merge_pr
	answer := mergeRunOnce(t, f)

	// Then it is refused saying the review threads could not be read, and nothing merged
	prefix := "merge_pr could not read the pull request's review threads: "
	if !answer.IsError || !strings.HasPrefix(answer.Content[0].Text, prefix) {
		t.Errorf("answer = %+v, want an error starting %q", answer, prefix)
	}
	if asked := gh.mergesAsked(); len(asked) != 0 {
		t.Errorf("merges asked = %v, want none", asked)
	}
}

// heldEvent is the data of the last entry of G-1's held run at implement, which must be an event entry.
func heldEvent(t *testing.T, f fixture) map[string]any {
	t.Helper()
	held, err := f.store.AgentRun(t.Context(), "G", 1, "implement", 1)
	if err != nil {
		t.Fatalf("read the held run: %v", err)
	}
	if len(held.Entries) == 0 || held.Entries[len(held.Entries)-1].Kind != run.KindEvent {
		t.Fatalf("held run entries = %+v, want an event entry last", held.Entries)
	}
	var data map[string]any
	if err := json.Unmarshal(held.Entries[len(held.Entries)-1].Data, &data); err != nil {
		t.Fatal(err)
	}
	return data
}

func TestCheckWaits_BringsAPRHeldForApprovalBackToTheMergeStationWhenATrustedReviewerOpensAThread(t *testing.T) {
	// Given G-1 held at implement for a person's approval, and alice then posting a COMMENTED review with an open thread
	f, gh := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
	mergeRunOnce(t, f)
	gh.setReviews(ghReview("alice", "COMMENTED", "abc"))
	gh.setThreads(threadsAnswer(false, ghComment("alice", "Why this name?")))

	// When the runner checks the waits and runs G-1's next agent, which calls merge_pr
	checkWaits(t, f.runner)
	data := heldEvent(t, f)
	answer := mergeRunOnce(t, f)

	// Then the held run ended with the threads_open event of PR #5 and led back to implement under a second agent,
	// whose merge_pr is refused naming the thread
	want := map[string]any{"event": "threads_open", "pr": 5.0, "at": now.UTC().Format(time.RFC3339)}
	if diff := cmp.Diff(want, data); diff != "" {
		t.Errorf("event data (-want +got):\n%s", diff)
	}
	if implement := implementVisits(t, f); len(implement) != 2 || implement[0].Next != "implement" ||
		implement[1].Number != 2 {
		t.Errorf("implement visits = %+v, want the held one leading back to implement and a second agent", implement)
	}
	refusal := "a trusted reviewer left review threads to answer on pull request #5: made.txt:1 by alice. " +
		"Do not work around this."
	if !answer.IsError || answer.Content[0].Text != refusal {
		t.Errorf("answer = %+v, want the error %q", answer, refusal)
	}
	if asked := gh.mergesAsked(); len(asked) != 0 {
		t.Errorf("merges asked = %v, want none", asked)
	}
}

func TestCheckWaits_KeepsAPRHeldForApprovalWithoutAThreadLeftToAnswer(t *testing.T) {
	marker, err := github.CommentMarker("reply", "G-1")
	if err != nil {
		t.Fatal(err)
	}
	tests := map[string]string{
		"a resolved thread": threadsAnswer(true, ghComment("alice", "Why this name?")),
		"a thread last commented by an untrusted login": threadsAnswer(false,
			ghComment("alice", "Why this name?"), ghComment("mallory", "Agreed.")),
		"a thread last commented by the token's login": threadsAnswer(false,
			ghComment("alice", "Why this name?"), ghComment("factory-bot", "It says what it holds.")),
		"a thread last commented with the factory's own marker": threadsAnswer(false,
			ghComment("alice", "Why this name?"), ghComment("factory-bot", "It says what it holds.\n"+marker)),
		"a COMMENTED review without any thread": noThreads,
	}
	for name, threads := range tests {
		t.Run(name, func(t *testing.T) {
			// Given G-1 held at implement for a person's approval, then alice's COMMENTED review and the case's threads
			f, gh := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
			mergeRunOnce(t, f)
			before := visitsOf(t, f, 1)
			gh.setReviews(ghReview("alice", "COMMENTED", "abc"))
			gh.setThreads(threads)

			// When the runner checks the waits
			checkWaits(t, f.runner)

			// Then G-1 is still held at implement for the approval, with no new visit
			d := detail(t, f.store)
			if d.Item.Station != "implement" || d.WaitFor != run.WaitPersonApproval {
				t.Errorf("G-1 at %q waiting for %q, want implement waiting for person_approval", d.Item.Station, d.WaitFor)
			}
			if diff := cmp.Diff(before, visitsOf(t, f, 1)); diff != "" {
				t.Errorf("visits (-before +after):\n%s", diff)
			}
		})
	}
}

func TestCheckWaits_SettlesAPRHeldForApprovalAsApprovedWhenNoThreadIsOpen(t *testing.T) {
	// Given G-1 held at implement for a person's approval, and alice then approving its head abc with no open thread
	f, gh := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
	mergeRunOnce(t, f)
	gh.setReviews(ghReview("alice", "APPROVED", "abc"))

	// When the runner checks the waits and runs G-1's next agent, which calls merge_pr
	checkWaits(t, f.runner)
	data := heldEvent(t, f)
	mergeRunOnce(t, f)

	// Then the held run ended with the approved event of PR #5, and PR #5 merged pinned to abc
	want := map[string]any{"event": "approved", "pr": 5.0, "at": now.UTC().Format(time.RFC3339)}
	if diff := cmp.Diff(want, data); diff != "" {
		t.Errorf("event data (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]map[string]string{{"merge_method": "squash", "sha": "abc"}}, gh.mergesAsked()); diff != "" {
		t.Errorf("merges asked (-want +got):\n%s", diff)
	}
}

func TestCheckWaits_KeepsAnApprovedPRHeldWhenTheReviewThreadsCannotBeRead(t *testing.T) {
	// Given G-1 held at implement for a person's approval, then alice approving its head abc while GitHub fails the
	// threads read
	f, gh := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
	mergeRunOnce(t, f)
	before := visitsOf(t, f, 1)
	gh.setReviews(ghReview("alice", "APPROVED", "abc"))
	gh.mu.Lock()
	gh.threadsDown = true
	gh.mu.Unlock()

	// When the runner checks the waits
	checkWaits(t, f.runner)

	// Then G-1 is still held at implement for the approval, with no new visit
	d := detail(t, f.store)
	if d.Item.Station != "implement" || d.WaitFor != run.WaitPersonApproval {
		t.Errorf("G-1 at %q waiting for %q, want implement waiting for person_approval", d.Item.Station, d.WaitFor)
	}
	if diff := cmp.Diff(before, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("visits (-before +after):\n%s", diff)
	}
}

func TestCheckWaits_SettlesAsThreadsOpenOnceTheThreadsCanBeReadAgain(t *testing.T) {
	// Given G-1 held at implement for a person's approval, alice's approval of its head abc and her open thread, and a
	// pass of the waits that failed to read the threads
	f, gh := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
	mergeRunOnce(t, f)
	gh.setReviews(ghReview("alice", "APPROVED", "abc"))
	gh.setThreads(threadsAnswer(false, ghComment("alice", "Why this name?")))
	gh.mu.Lock()
	gh.threadsDown = true
	gh.mu.Unlock()
	checkWaits(t, f.runner)
	gh.mu.Lock()
	gh.threadsDown = false
	gh.mu.Unlock()

	// When the runner checks the waits again
	checkWaits(t, f.runner)

	// Then the held run ended with the threads_open event of PR #5, not the approved one
	want := map[string]any{"event": "threads_open", "pr": 5.0, "at": now.UTC().Format(time.RFC3339)}
	if diff := cmp.Diff(want, heldEvent(t, f)); diff != "" {
		t.Errorf("event data (-want +got):\n%s", diff)
	}
}

func TestMergePR_DoesNotCountAThreadTheFactoryAnsweredUntilTheReviewerRepliesAgain(t *testing.T) {
	answer := answerThreadBody(t, "Renamed it.")
	tests := []struct {
		name     string
		comments []string
		want     string
	}{
		{
			name:     "the factory's answer is last",
			comments: []string{ghComment("alice", "Why this name?"), ghComment("factory-bot", answer)},
			want:     approvalHold,
		},
		{
			name: "alice replied after the factory's answer",
			comments: []string{
				ghComment("alice", "Why this name?"), ghComment("factory-bot", answer), ghComment("alice", "Not yet."),
			},
			want: "a trusted reviewer left review threads to answer on pull request #5: made.txt:1 by alice. " +
				"Do not work around this.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a repo that needs a person's approval, no approval, and alice's open thread with the case's comments
			f, gh := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
			gh.setThreads(threadsAnswer(false, tt.comments...))

			// When the agent calls merge_pr
			got := mergeRunOnce(t, f)

			// Then it is held for approval while the answer is last, and refused for the thread once alice replied
			if got.Content[0].Text != tt.want {
				t.Errorf("answer = %+v, want %q", got, tt.want)
			}
		})
	}
}

func TestCheckWaits_DoesNotSettleAsThreadsOpenOnAThreadTheFactoryAnsweredUntilTheReviewerRepliesAgain(t *testing.T) {
	answer := answerThreadBody(t, "Renamed it.")
	tests := []struct {
		name     string
		comments []string
		open     bool
	}{
		{
			name:     "the factory's answer is last",
			comments: []string{ghComment("alice", "Why this name?"), ghComment("factory-bot", answer)},
		},
		{
			name: "alice replied after the factory's answer",
			comments: []string{
				ghComment("alice", "Why this name?"), ghComment("factory-bot", answer), ghComment("alice", "Not yet."),
			},
			open: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given G-1 held at implement for a person's approval, then alice's COMMENTED review and the case's thread
			f, gh := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
			mergeRunOnce(t, f)
			gh.setReviews(ghReview("alice", "COMMENTED", "abc"))
			gh.setThreads(threadsAnswer(false, tt.comments...))

			// When the runner checks the waits
			checkWaits(t, f.runner)

			// Then G-1 stays held while the answer is last, and the hold settles as threads_open once alice replied
			if !tt.open {
				if d := detail(t, f.store); d.WaitFor != run.WaitPersonApproval {
					t.Errorf("G-1 waits for %q, want person_approval", d.WaitFor)
				}
				return
			}
			if event := heldEvent(t, f)["event"]; event != "threads_open" {
				t.Errorf("held run's event = %v, want threads_open", event)
			}
		})
	}
}

// staleChangesHold is merge_pr's answer when PR #5's only requested changes are on an older commit than its head.
const staleChangesHold = "Not merged yet: Pull request #5 has changes requested on an older commit and needs a new " +
	"review of its head commit. It merges once a person approves it on GitHub. The run is over and the work item " +
	"waits for the approval: end your turn without another tool call."

// heldOnStaleChanges holds G-1, reviewed at its head abc, through merge_pr on alice's changes requested on old1.
func heldOnStaleChanges(t *testing.T) (fixture, *mergeGitHub) {
	t.Helper()
	f, gh := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
	gh.setReviews(ghReview("alice", "CHANGES_REQUESTED", "old1"))
	mergeRunOnce(t, f)
	return f, gh
}

func TestMergePR_HoldsForApprovalWhenATrustedPersonRequestedChangesOnlyOnAnOlderCommit(t *testing.T) {
	// Given a factory review of the head abc, a needed approval, and alice's changes requested on the older old1
	f, gh := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
	gh.setReviews(ghReview("alice", "CHANGES_REQUESTED", "old1"))

	// When the agent calls merge_pr
	answer := mergeRunOnce(t, f)

	// Then G-1 is held at implement for person_approval with no further agent there, and nothing merged
	if answer.IsError || answer.Content[0].Text != staleChangesHold {
		t.Errorf("answer = %+v, want %q", answer, staleChangesHold)
	}
	if d := detail(t, f.store); d.WaitFor != run.WaitPersonApproval || d.Item.Station != "implement" {
		t.Errorf("G-1 at %s waits for %q, want held at implement for person_approval", d.Item.Station, d.WaitFor)
	}
	if implement := implementVisits(t, f); len(implement) != 1 {
		t.Errorf("implement visits = %+v, want only the held one", implement)
	}
	if asked := gh.mergesAsked(); len(asked) != 0 {
		t.Errorf("merges asked = %v, want none", asked)
	}
}

func TestCheckWaits_KeepsAPRHeldOnChangesRequestedOnAnOlderCommitWhileNoNewReviewCame(t *testing.T) {
	// Given G-1 held at implement on alice's changes requested on old1, with its head abc
	f, gh := heldOnStaleChanges(t)
	before := visitsOf(t, f, 1)

	// When the runner checks the waits with the reviews unchanged
	checkWaits(t, f.runner)

	// Then G-1 still waits for person_approval with no event entry, no new visit, and nothing merged
	if d := detail(t, f.store); d.WaitFor != run.WaitPersonApproval || d.Item.Station != "implement" {
		t.Errorf("G-1 at %s waits for %q, want held at implement for person_approval", d.Item.Station, d.WaitFor)
	}
	held, err := f.store.AgentRun(t.Context(), "G", 1, "implement", 1)
	if err != nil {
		t.Fatalf("read the held run: %v", err)
	}
	for _, e := range held.Entries {
		if e.Kind == run.KindEvent {
			t.Errorf("held run has the event entry %s, want none", e.Data)
		}
	}
	if diff := cmp.Diff(before, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("visits (-before +after):\n%s", diff)
	}
	if asked := gh.mergesAsked(); len(asked) != 0 {
		t.Errorf("merges asked = %v, want none", asked)
	}
}

func TestCheckWaits_SettlesAPRHeldOnChangesRequestedOnAnOlderCommitAsApprovedOnceThatPersonApprovesTheHead(
	t *testing.T,
) {
	// Given G-1 held at implement on alice's changes requested on old1, and alice then approving its head abc
	f, gh := heldOnStaleChanges(t)
	gh.setReviews(ghReview("alice", "CHANGES_REQUESTED", "old1"), ghReview("alice", "APPROVED", "abc"))

	// When the runner checks the waits and runs G-1's next agent, which calls merge_pr
	checkWaits(t, f.runner)
	data := heldEvent(t, f)
	mergeRunOnce(t, f)

	// Then the held run ended with the approved event of PR #5, and PR #5 merged pinned to abc
	want := map[string]any{"event": "approved", "pr": 5.0, "at": now.UTC().Format(time.RFC3339)}
	if diff := cmp.Diff(want, data); diff != "" {
		t.Errorf("event data (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]map[string]string{{"merge_method": "squash", "sha": "abc"}}, gh.mergesAsked()); diff != "" {
		t.Errorf("merges asked (-want +got):\n%s", diff)
	}
}

func TestCheckWaits_BringsAPRHeldOnChangesRequestedOnAnOlderCommitBackWhenThatPersonRequestsChangesOnTheHead(
	t *testing.T,
) {
	// Given G-1 held on alice's changes requested on old1, and alice then requesting changes on its head abc
	f, gh := heldOnStaleChanges(t)
	gh.setReviews(ghReview("alice", "CHANGES_REQUESTED", "old1"), ghReview("alice", "CHANGES_REQUESTED", "abc"))

	// When the runner checks the waits and runs G-1's next agent, which calls merge_pr
	checkWaits(t, f.runner)
	data := heldEvent(t, f)
	answer := mergeRunOnce(t, f)

	// Then the hold ends as changes_requested back to implement, where a second agent's merge_pr is refused
	want := map[string]any{"event": "changes_requested", "pr": 5.0, "at": now.UTC().Format(time.RFC3339)}
	if diff := cmp.Diff(want, data); diff != "" {
		t.Errorf("event data (-want +got):\n%s", diff)
	}
	if implement := implementVisits(t, f); len(implement) != 2 || implement[0].Next != "implement" ||
		implement[1].Number != 2 {
		t.Errorf("implement visits = %+v, want the held one leading back to implement and a second agent", implement)
	}
	refusal := "a person requested changes on pull request #5, so it is not approved. Do not work around this."
	if !answer.IsError || answer.Content[0].Text != refusal {
		t.Errorf("answer = %+v, want the error %q", answer, refusal)
	}
	if asked := gh.mergesAsked(); len(asked) != 0 {
		t.Errorf("merges asked = %v, want none", asked)
	}
}

// listedLoginTrust is a trust that lists alice and the token's login factory-bot, whose kept read of the token's login
// failed, and whose fresh read answers fresh.
type listedLoginTrust struct {
	fresh string
}

func (l listedLoginTrust) Trusted(login string) bool {
	return strings.EqualFold(login, "alice") || strings.EqualFold(login, "factory-bot")
}

func (l listedLoginTrust) TokenLogin() string { return "" }

func (l listedLoginTrust) IsOwnComment(_, _ string) bool { return false }

func (l listedLoginTrust) Resolved(context.Context) *github.Trust {
	return github.NewTrust(l.fresh, []string{"alice", "factory-bot"})
}

func (l listedLoginTrust) CurrentLogin(context.Context) string { return l.fresh }

func TestCheckWaits_KeepsAPRHeldOnTheFactorysAnswerWhenTheKeptLoginReadFailed(t *testing.T) {
	tests := []struct {
		name   string
		fresh  string
		review string
	}{
		{name: "a fresh read names the login", fresh: "factory-bot", review: "COMMENTED"},
		{name: "the login stays unknown", review: "COMMENTED"},
		{name: "the login stays unknown and alice approved the head", review: "APPROVED"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given G-1 held at implement for a person's approval, a thread ending with factory-bot's answer, and a
			// trust listing factory-bot whose kept read of the token's login failed
			f, gh := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
			mergeRunOnce(t, f)
			f.runner.Trust = listedLoginTrust{fresh: tt.fresh}
			gh.setReviews(ghReview("alice", tt.review, "abc"))
			gh.setThreads(threadsAnswer(false, ghComment("alice", "Why this name?"),
				ghComment("factory-bot", answerThreadBody(t, "Renamed it."))))

			// When the runner checks the waits
			checkWaits(t, f.runner)

			// Then G-1 stays held for the approval
			if d := detail(t, f.store); d.WaitFor != run.WaitPersonApproval {
				t.Errorf("G-1 waits for %q, want person_approval", d.WaitFor)
			}
		})
	}
}

func TestCheckWaits_KeepsAPRHeldForApprovalOnTheTokensOwnReviewWhenTheKeptLoginReadFailed(t *testing.T) {
	tests := []struct {
		name   string
		fresh  string
		review string
	}{
		{name: "a fresh read names the login and it approved", fresh: "factory-bot", review: "APPROVED"},
		{name: "the login stays unknown and it approved", review: "APPROVED"},
		{name: "the login stays unknown and it requested changes", review: "CHANGES_REQUESTED"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given G-1 held at implement for a person's approval, no thread, factory-bot's review of the head abc, and
			// a trust listing factory-bot whose kept read of the token's login failed
			f, gh := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
			mergeRunOnce(t, f)
			f.runner.Trust = listedLoginTrust{fresh: tt.fresh}
			gh.setReviews(ghReview("factory-bot", tt.review, "abc"))
			gh.setThreads(noThreads)

			// When the runner checks the waits
			checkWaits(t, f.runner)

			// Then G-1 stays held at implement for the approval
			if d := detail(t, f.store); d.Item.Station != "implement" || d.WaitFor != run.WaitPersonApproval {
				t.Errorf("G-1 at %q waiting for %q, want implement waiting for person_approval", d.Item.Station,
					d.WaitFor)
			}
		})
	}
}

func TestMergePR_RefusesOnAnUnknownLoginRatherThanCountingTheFactorysAnswerAsAReviewersThread(t *testing.T) {
	// Given a repo that needs a person's approval, alice's approval of the head abc, a thread ending with factory-bot's
	// answer, and a trust listing factory-bot whose token's login cannot be read
	f, gh := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
	f.runner.Trust = listedLoginTrust{}
	gh.setReviews(ghReview("alice", "APPROVED", "abc"))
	gh.setThreads(threadsAnswer(false, ghComment("alice", "Why this name?"),
		ghComment("factory-bot", answerThreadBody(t, "Renamed it."))))

	// When the agent calls merge_pr
	answer := mergeRunOnce(t, f)

	// Then it is refused saying the token's login is unknown, and no merge was asked of GitHub
	want := "the token's own login could not be read, so an approval of pull request #5 cannot be told apart from " +
		"the factory's own; nothing was merged. Call merge_pr again. Do not work around this."
	if !answer.IsError || answer.Content[0].Text != want {
		t.Errorf("answer = %+v, want the error %q", answer, want)
	}
	if asked := gh.mergesAsked(); len(asked) != 0 {
		t.Errorf("merges asked = %v, want none", asked)
	}
}

func TestCheckWaits_KeepsAHoldForApprovalOnAnIdentitysApprovalAndReleasesItOnAPersonsApproval(t *testing.T) {
	// Given G-1 held at implement for a person's approval, with reviewer-bot an identity's login also listed as trusted
	f, gh := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
	f.runner.Trust = github.NewTrust("factory-bot", []string{"alice", "reviewer-bot"}).WithIdentityLogins("reviewer-bot")
	mergeRunOnce(t, f)

	// When reviewer-bot approves the head and the waits are checked, then alice approves it too and they are checked
	gh.setReviews(ghReview("reviewer-bot", "APPROVED", "abc"))
	checkWaits(t, f.runner)
	waitAfterIdentity := detail(t, f.store).WaitFor
	gh.setReviews(ghReview("reviewer-bot", "APPROVED", "abc"), ghReview("alice", "APPROVED", "abc"))
	checkWaits(t, f.runner)

	// Then G-1 still waits for person_approval after the identity's approval, and the hold settles once alice approved
	if waitAfterIdentity != run.WaitPersonApproval {
		t.Errorf("G-1 waits for %q after the identity's approval, want person_approval", waitAfterIdentity)
	}
	if event := heldEvent(t, f)["event"]; event != "approved" {
		t.Errorf("held run's event = %v, want approved", event)
	}
}

func TestCheckWaits_SettlesAsThreadsOpenOnAnIdentitysUnmarkedReviewCommentButNotOnItsMarkedOne(t *testing.T) {
	tests := []struct {
		name string
		body string
		open bool
	}{
		{name: "an unmarked review comment", body: "Why this name?", open: true},
		{name: "a marked comment posted as the identity", body: answerThreadBody(t, "Renamed it.")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given G-1 held at implement for a person's approval, reviewer-bot an identity's login, and then
			// reviewer-bot's COMMENTED review with a thread ending in the case's comment by reviewer-bot
			f, gh := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
			f.runner.Trust = github.NewTrust("factory-bot", []string{"alice"}).WithIdentityLogins("reviewer-bot")
			mergeRunOnce(t, f)
			gh.setReviews(ghReview("reviewer-bot", "COMMENTED", "abc"))
			gh.setThreads(threadsAnswer(false, ghComment("alice", "Rename this."), ghComment("reviewer-bot", tt.body)))

			// When the runner checks the waits
			checkWaits(t, f.runner)

			// Then the hold settles as threads_open on the unmarked comment and stays on the marked one
			if !tt.open {
				if d := detail(t, f.store); d.WaitFor != run.WaitPersonApproval {
					t.Errorf("G-1 waits for %q, want person_approval", d.WaitFor)
				}
				return
			}
			if event := heldEvent(t, f)["event"]; event != "threads_open" {
				t.Errorf("held run's event = %v, want threads_open", event)
			}
		})
	}
}

// conflictingPull is PR #5 as mergePull has it, but with GitHub's mergeable and mergeable_state set to the given values.
func conflictingPull(mergeable any, state string) map[string]any {
	pr := mergePull(branch, "open", false)
	pr["mergeable"], pr["mergeable_state"] = mergeable, state
	return pr
}

func TestCheckWaits_BringsAPRHeldForApprovalBackToTheMergeStationWhenItConflictsWithItsBase(t *testing.T) {
	tests := map[string]map[string]any{
		"not mergeable":           conflictingPull(false, "dirty"),
		"a dirty mergeable state": conflictingPull(nil, "dirty"),
	}
	for name, pull := range tests {
		t.Run(name, func(t *testing.T) {
			// Given G-1 held at implement for a person's approval, and its PR #5 then conflicting with its base
			f, gh := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
			mergeRunOnce(t, f)
			gh.setPull(pull)

			// When the runner checks the waits and runs G-1's next agent, which calls merge_pr
			checkWaits(t, f.runner)
			data := heldEvent(t, f)
			answer := mergeRunOnce(t, f)

			// Then the held run ended with the conflict event of PR #5 and led back to implement under a second
			// agent, whose merge_pr is refused for the conflict and merges nothing
			want := map[string]any{"event": "conflict", "pr": 5.0, "at": now.UTC().Format(time.RFC3339)}
			if diff := cmp.Diff(want, data); diff != "" {
				t.Errorf("event data (-want +got):\n%s", diff)
			}
			if implement := implementVisits(t, f); len(implement) != 2 || implement[0].Next != "implement" ||
				implement[1].Number != 2 {
				t.Errorf("implement visits = %+v, want the held one leading back to implement and a second agent",
					implement)
			}
			if !answer.IsError || !strings.Contains(answer.Content[0].Text, "it has conflicts with its base") {
				t.Errorf("answer = %+v, want an error saying it has conflicts with its base", answer)
			}
			if asked := gh.mergesAsked(); len(asked) != 0 {
				t.Errorf("merges asked = %v, want none", asked)
			}
		})
	}
}

func TestCheckWaits_SettlesAConflictingPRHeldForApprovalAsConflictWhateverElseItsReviewsSay(t *testing.T) {
	tests := map[string]func(f fixture, gh *mergeGitHub){
		"its head approved by a trusted login": func(_ fixture, gh *mergeGitHub) {
			gh.setReviews(ghReview("alice", "APPROVED", "abc"))
		},
		"the reviews read failing": func(_ fixture, gh *mergeGitHub) {
			gh.mu.Lock()
			gh.reviewsDown = true
			gh.mu.Unlock()
		},
		"the review threads read failing": func(_ fixture, gh *mergeGitHub) {
			gh.setReviews(ghReview("alice", "APPROVED", "abc"))
			gh.mu.Lock()
			gh.threadsDown = true
			gh.mu.Unlock()
		},
		"the token's login unknown": func(f fixture, gh *mergeGitHub) {
			f.runner.Trust = github.NewTrust("", []string{"alice"})
			gh.setReviews(ghReview("alice", "APPROVED", "abc"))
		},
	}
	for name, arrange := range tests {
		t.Run(name, func(t *testing.T) {
			// Given G-1 held at implement for a person's approval, its PR #5 then not mergeable, and the case's state
			f, gh := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
			mergeRunOnce(t, f)
			gh.setPull(conflictingPull(false, "dirty"))
			arrange(f, gh)

			// When the runner checks the waits
			checkWaits(t, f.runner)

			// Then the held run ended with the conflict event of PR #5
			want := map[string]any{"event": "conflict", "pr": 5.0, "at": now.UTC().Format(time.RFC3339)}
			if diff := cmp.Diff(want, heldEvent(t, f)); diff != "" {
				t.Errorf("event data (-want +got):\n%s", diff)
			}
		})
	}
}

func TestCheckWaits_KeepsAPRHeldWhileItsMergeabilityIsUnknownAndSettlesAsConflictOnceItIsNot(t *testing.T) {
	// Given G-1 held at implement for a person's approval, and its PR #5 then of unknown mergeability
	f, gh := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
	mergeRunOnce(t, f)
	before := visitsOf(t, f, 1)
	gh.setPull(conflictingPull(nil, "unknown"))

	// When the runner checks the waits, then again once GitHub reports the PR as not mergeable
	checkWaits(t, f.runner)
	held, err := f.store.AgentRun(t.Context(), "G", 1, "implement", 1)
	if err != nil {
		t.Fatalf("read the held run: %v", err)
	}
	visitsWhileUnknown := visitsOf(t, f, 1)
	gh.setPull(conflictingPull(false, "dirty"))
	checkWaits(t, f.runner)

	// Then the first pass left G-1 held with no event entry and no new visit, and the second ended the hold as conflict
	if n := len(held.Entries); n > 0 && held.Entries[n-1].Kind == run.KindEvent {
		t.Errorf("held run's last entry after the first pass = %+v, want no event entry", held.Entries[n-1])
	}
	if diff := cmp.Diff(before, visitsWhileUnknown); diff != "" {
		t.Errorf("visits after the first pass (-before +after):\n%s", diff)
	}
	want := map[string]any{"event": "conflict", "pr": 5.0, "at": now.UTC().Format(time.RFC3339)}
	if diff := cmp.Diff(want, heldEvent(t, f)); diff != "" {
		t.Errorf("event data (-want +got):\n%s", diff)
	}
}
