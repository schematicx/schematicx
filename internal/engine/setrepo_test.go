package engine_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/factory"
)

// planDefinition is factory gizmo with one station plan, which lists tools besides Read.
func planDefinition(tools ...string) *definition.Holder {
	listed := []factory.Tool{{Name: "Read"}}
	for _, name := range tools {
		listed = append(listed, factory.Tool{Name: name})
	}
	return definition.Fixed(factory.Definition{Factories: []factory.Factory{{
		Key: "gizmo", Letter: "G", Model: "claude-opus-5-5",
		Stations: []factory.Station{{
			Name: "plan", StartsOn: factory.StartsOn{Label: "ready"}, Tools: listed,
			Next: factory.Next{Station: factory.End}, Prompt: "Choose the repo.",
		}},
	}}})
}

// ticketlessItem is a work item without a ticket, as a hand start makes, already on acme/widgets.
func ticketlessItem() factory.WorkItem {
	item := noRepoItem()
	item.Repo = "acme/widgets"
	return item
}

// setRepoFixture is G-1 as item at station plan listing set_repo, with acme/other served besides Acme/Widgets, and no
// runner; the tools of its started run are answered.
func setRepoFixture(t *testing.T, item factory.WorkItem) (fixture, int64) {
	t.Helper()
	item.Station = "plan"
	f := newFixtureWithoutRunner(t, "", item, nil)
	f.engine.Definition = planDefinition("set_repo")
	f.engine.Repos = append(f.engine.Repos, "acme/other")
	issue, err := factory.NewEntry(factory.KindIssue, factory.IssueData{Title: item.Title}, now)
	if err != nil {
		t.Fatal(err)
	}
	runID, _, err := f.store.StartRun(t.Context(), "G", 1, now.Add(-time.Minute), issue)
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	return f, runID
}

func TestSetRepo_StoresTheServedSpellingOfARepoNamedInOtherCapitals(t *testing.T) {
	t.Parallel()

	// Given G-1 with no repo at a station plan listing set_repo, with Acme/Widgets and acme/other served
	f := newFixtureForItem(t, "", noRepoItem(), nil)
	otherOrigin := t.TempDir()
	gitIn(t, otherOrigin, "init", "--quiet", "--bare", "--initial-branch=main")
	gitIn(t, f.clone, "push", "--quiet", otherOrigin, "main")
	work := workOf(t, f.engine)
	work.Clones = append(work.Clones, f.gateway.clone("acme/other", otherOrigin, ""))
	f.engine.Repos = work.Repos()
	f.engine.Definition = planDefinition("set_repo")
	answer := filepath.Join(t.TempDir(), "answer")

	// When its agent calls set_repo with ACME/OTHER over MCP
	fakeClaude(t, f.engine, `tool set_repo '{"repo":"ACME/OTHER"}' '`+answer+`'`)
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the answer accepts it and the work item's repo is acme/other, as served
	if got := readToolAnswer(t, answer); got.IsError {
		t.Errorf("set_repo = %+v, want it accepted", got)
	}
	if d := detail(t, f.store); d.Item.Repo != "acme/other" {
		t.Errorf("work item repo = %q, want acme/other", d.Item.Repo)
	}
}

func TestSetRepo_RefusesARepoThatIsNotServedNamingTheServedOnes(t *testing.T) {
	t.Parallel()

	// Given a run of G-1, which has no repo, at a station listing set_repo, with Acme/Widgets and acme/other served
	f, runID := setRepoFixture(t, noRepoItem())

	// When its agent calls set_repo with acme/gadgets
	answer := call(t, runTools(t, f, runID), "set_repo", `{"repo":"acme/gadgets"}`)

	// Then it is refused naming both served repos, and the work item still has no repo
	if !answer.IsError || !strings.Contains(answer.Text, "Acme/Widgets, acme/other") {
		t.Errorf("set_repo = %+v, want a refusal naming Acme/Widgets, acme/other", answer)
	}
	if d := detail(t, f.store); d.Item.Repo != "" {
		t.Errorf("work item repo = %q, want none", d.Item.Repo)
	}
}

func TestSetRepo_RefusesToChangeTheRepoOnceTheBranchIsMade(t *testing.T) {
	t.Parallel()

	// Given a run of G-1, without a ticket, on acme/widgets whose branch is made, at a station listing set_repo
	f, runID := setRepoFixture(t, ticketlessItem())
	if err := f.store.MarkBranchMade(t.Context(), runID); err != nil {
		t.Fatal(err)
	}

	// When its agent calls set_repo with acme/other
	answer := call(t, runTools(t, f, runID), "set_repo", `{"repo":"acme/other"}`)

	// Then it is refused and the repo stays acme/widgets
	if !answer.IsError {
		t.Errorf("set_repo = %+v, want a refusal", answer)
	}
	if d := detail(t, f.store); d.Item.Repo != "acme/widgets" {
		t.Errorf("work item repo = %q, want acme/widgets", d.Item.Repo)
	}
}

func TestSetRepo_RefusesToChangeTheRepoOfAGitHubIssueBeforeItsBranchIsMade(t *testing.T) {
	t.Parallel()

	// Given a run of G-1, from issue acme/widgets#7, with no branch made yet, at a station listing set_repo
	f, runID := setRepoFixture(t, issueItem(7, "The save button has no label."))

	// When its agent calls set_repo with acme/other
	answer := call(t, runTools(t, f, runID), "set_repo", `{"repo":"acme/other"}`)

	// Then it is refused and the repo stays acme/widgets
	if !answer.IsError {
		t.Errorf("set_repo = %+v, want a refusal", answer)
	}
	if d := detail(t, f.store); d.Item.Repo != "acme/widgets" {
		t.Errorf("work item repo = %q, want acme/widgets", d.Item.Repo)
	}
}

func TestSetRepo_RefusesToChangeTheRepoOfAJiraTicketBeforeItsBranchIsMade(t *testing.T) {
	t.Parallel()

	// Given a run of G-1, from Jira ticket ABC-7 whose project's repo is acme/widgets, with no branch made yet, at a
	// station listing set_repo
	item := ticketlessItem()
	item.Ticket = &factory.Ticket{Tracker: "jira", Key: "ABC-7", TrackerID: "10007", State: factory.InProgress}
	f, runID := setRepoFixture(t, item)

	// When its agent calls set_repo with acme/other
	answer := call(t, runTools(t, f, runID), "set_repo", `{"repo":"acme/other"}`)

	// Then it is refused and the repo stays acme/widgets
	if !answer.IsError {
		t.Errorf("set_repo = %+v, want a refusal", answer)
	}
	if d := detail(t, f.store); d.Item.Repo != "acme/widgets" {
		t.Errorf("work item repo = %q, want acme/widgets", d.Item.Repo)
	}
}

func TestSetRepo_RefusesToChangeTheRepoOnceASpawnedAgentEndedWithABranch(t *testing.T) {
	t.Parallel()

	// Given a run of G-1, without a ticket, on acme/widgets, whose spawned agent at implement ended with its own branch
	f, runID := setRepoFixture(t, ticketlessItem())
	spawnID, _, err := f.store.SpawnRun(t.Context(), runID, "implement", "Label it", "Label the button.", 0, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.SetSpawnBranch(t.Context(), spawnID, "schematicx/G-1-implement-1"); err != nil {
		t.Fatal(err)
	}
	if err := f.store.StartQueuedSpawn(t.Context(), spawnID, now); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.EndRun(t.Context(), spawnID, factory.RunDone, "", now); err != nil {
		t.Fatal(err)
	}

	// When its agent calls set_repo with acme/other
	answer := call(t, runTools(t, f, runID), "set_repo", `{"repo":"acme/other"}`)

	// Then it is refused and the repo stays acme/widgets
	if !answer.IsError {
		t.Errorf("set_repo = %+v, want a refusal", answer)
	}
	if d := detail(t, f.store); d.Item.Repo != "acme/widgets" {
		t.Errorf("work item repo = %q, want acme/widgets", d.Item.Repo)
	}
}

func TestSetRepo_RefusesToChangeTheRepoWhileASpawnedAgentIsQueued(t *testing.T) {
	t.Parallel()

	// Given a run of G-1, without a ticket, on acme/widgets, with a spawned agent queued at implement
	f, runID := setRepoFixture(t, ticketlessItem())
	if _, _, err := f.store.SpawnRun(t.Context(), runID, "implement", "Label it", "Label the button.", 0, now); err != nil {
		t.Fatal(err)
	}

	// When its agent calls set_repo with acme/other
	answer := call(t, runTools(t, f, runID), "set_repo", `{"repo":"acme/other"}`)

	// Then it is refused and the repo stays acme/widgets
	if !answer.IsError {
		t.Errorf("set_repo = %+v, want a refusal", answer)
	}
	if d := detail(t, f.store); d.Item.Repo != "acme/widgets" {
		t.Errorf("work item repo = %q, want acme/widgets", d.Item.Repo)
	}
}

func TestSetRepo_SetsTheRepoOfAWorkItemWithoutOneWhileASpawnedAgentIsQueued(t *testing.T) {
	t.Parallel()

	// Given a run of G-1, which has no repo, with a spawned agent queued at research
	f, runID := setRepoFixture(t, noRepoItem())
	if _, _, err := f.store.SpawnRun(t.Context(), runID, "research", "Look", "Look at the code.", 0, now); err != nil {
		t.Fatal(err)
	}

	// When its agent calls set_repo with acme/other
	answer := call(t, runTools(t, f, runID), "set_repo", `{"repo":"acme/other"}`)

	// Then it is accepted and the repo is acme/other
	if answer.IsError {
		t.Errorf("set_repo = %+v, want it accepted", answer)
	}
	if d := detail(t, f.store); d.Item.Repo != "acme/other" {
		t.Errorf("work item repo = %q, want acme/other", d.Item.Repo)
	}
}

func TestSetRepo_RefusesToChangeTheRepoOfAScheduledWorkItemBeforeItsBranchIsMade(t *testing.T) {
	t.Parallel()

	// Given a run of G-1, made by plan's schedule on acme/widgets, with no branch made yet, at a station listing set_repo
	item := ticketlessItem()
	item.ScheduledBy = "plan"
	f, runID := setRepoFixture(t, item)

	// When its agent calls set_repo with acme/other
	answer := call(t, runTools(t, f, runID), "set_repo", `{"repo":"acme/other"}`)

	// Then it is refused and the repo stays acme/widgets
	if !answer.IsError {
		t.Errorf("set_repo = %+v, want a refusal", answer)
	}
	if d := detail(t, f.store); d.Item.Repo != "acme/widgets" {
		t.Errorf("work item repo = %q, want acme/widgets", d.Item.Repo)
	}
}

func TestSetRepo_AnswersAsAlreadySetTheRepoAGitHubIssueHasInOtherCapitals(t *testing.T) {
	t.Parallel()

	// Given a run of G-1, from issue acme/widgets#7, at a station listing set_repo, with Acme/Widgets served
	f, runID := setRepoFixture(t, issueItem(7, "The save button has no label."))

	// When its agent calls set_repo with acme/widgets
	answer := call(t, runTools(t, f, runID), "set_repo", `{"repo":"acme/widgets"}`)

	// Then it is answered as already set, not refused
	if answer.IsError || !strings.Contains(answer.Text, "already") {
		t.Errorf("set_repo = %+v, want it answered as already set", answer)
	}
}

func TestSetRepo_RefusesToChangeTheRepoOnceAPullRequestIsStored(t *testing.T) {
	t.Parallel()

	// Given a run of G-1, without a ticket, on acme/widgets with PR #12 stored, at a station listing set_repo
	f, runID := setRepoFixture(t, ticketlessItem())
	if err := f.store.SetPullRequest(t.Context(), runID, 12, "https://github.com/acme/widgets/pull/12"); err != nil {
		t.Fatal(err)
	}

	// When its agent calls set_repo with acme/other
	answer := call(t, runTools(t, f, runID), "set_repo", `{"repo":"acme/other"}`)

	// Then it is refused and the repo stays acme/widgets
	if !answer.IsError {
		t.Errorf("set_repo = %+v, want a refusal", answer)
	}
	if d := detail(t, f.store); d.Item.Repo != "acme/widgets" {
		t.Errorf("work item repo = %q, want acme/widgets", d.Item.Repo)
	}
}

func TestSetRepo_RecordsTheChangeInTheWorkItemsHistory(t *testing.T) {
	t.Parallel()

	// Given a run of G-1, which has no repo, at the station plan listing set_repo
	f, runID := setRepoFixture(t, noRepoItem())

	// When its agent calls set_repo with acme/other
	if answer := call(t, runTools(t, f, runID), "set_repo", `{"repo":"acme/other"}`); answer.IsError {
		t.Fatalf("set_repo = %+v, want it accepted", answer)
	}

	// Then the work item's history says plan set the repo to acme/other
	history, err := f.store.WorkItemHistory(t.Context(), "G", 1)
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, h := range history {
		texts = append(texts, h.Text())
	}
	if diff := cmp.Diff([]string{"via plan: set repo — acme/other"}, texts); diff != "" {
		t.Errorf("history (-want +got):\n%s", diff)
	}
}

func TestSetRepo_IsNotOfferedAtAStationThatDoesNotListIt(t *testing.T) {
	t.Parallel()

	// Given a run of G-1 at a station plan that lists only Read
	f, runID := setRepoFixture(t, noRepoItem())
	f.engine.Definition = planDefinition()

	// When its agent lists its tools
	names := toolNames(runTools(t, f, runID))

	// Then set_repo is not among them
	if slices.Contains(names, "set_repo") {
		t.Errorf("tools = %q, want no set_repo", names)
	}
}

func TestRunOnce_GivesAWorkItemWithNoRepoTheOnlyServedRepoAndRunsItInAWorktreeOnItsBranch(t *testing.T) {
	t.Parallel()

	// Given G-1 stored with no repo at the station implement, Acme/Widgets the only served repo, and a claude that
	// records the branch it works on
	item := noRepoItem()
	item.Station = "implement"
	f := newFixtureForItem(t, "", item, nil)
	out := filepath.Join(t.TempDir(), "branch")
	fakeClaude(t, f.engine, `git symbolic-ref --short HEAD > '`+out+`'`)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the work item's repo is Acme/Widgets, its branch is made and the agent worked on it
	d := detail(t, f.store)
	if d.Item.Repo != "Acme/Widgets" {
		t.Errorf("work item repo = %q, want Acme/Widgets", d.Item.Repo)
	}
	if made, err := f.store.BranchMade(t.Context(), d.Run.ID); err != nil || !made {
		t.Errorf("branch made = %v, %v, want made", made, err)
	}
	branch, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("the agent recorded no branch: %v", err)
	}
	if want := factory.BranchFor("G-1", item.Title); strings.TrimSpace(string(branch)) != want {
		t.Errorf("branch = %q, want %q", branch, want)
	}
}
