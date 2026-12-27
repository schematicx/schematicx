package run_test

import (
	"context"
	"database/sql"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/ticket"
	"github.com/schematicx/schematicx/internal/ticket/trackertest"
)

func buildFixture(t *testing.T, gh *subIssuesGitHub, doneLabel string) fixture {
	t.Helper()
	f := newFixture(t, "")
	f.runner.Definition.Current().Factories[0].SubissueDoneLabel = doneLabel
	f.runner.Definition.Current().Factories[0].Stations[0].Tools = []definition.Tool{
		{Name: "Edit"}, {Name: "Bash"}, {Name: "list_subissues"},
	}
	server := httptest.NewServer(gh)
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t")}
	f.runner.SubIssues, f.runner.Tickets = client, newSubTaskTracker(client)
	return f
}

// listSubissuesRun runs G-1 with a claude that runs script in its worktree, then calls list_subissues with args,
// answering list_subissues.
func listSubissuesRun(t *testing.T, f fixture, script, args string) toolAnswer {
	t.Helper()
	out := filepath.Join(t.TempDir(), "list")
	fakeClaude(t, f.runner, script+"\ntool list_subissues '"+args+"' '"+out+"'")
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	return readToolAnswer(t, out)
}

// subtaskCommit is a script line committing to the worktree's branch with the trailer Subtask: #n.
func subtaskCommit(n int) string {
	return fmt.Sprintf("git -c user.name=t -c user.email=t commit -q --allow-empty -m 'Build it' -m 'Subtask: #%d'", n)
}

func labelled(sub map[string]any, labels ...string) {
	var wire []map[string]any
	for _, l := range labels {
		wire = append(wire, map[string]any{"name": l})
	}
	sub["labels"] = wire
}

func TestListSubissues_AnswersEachSubIssuesProgressInGitHubsOrder(t *testing.T) {
	t.Parallel()

	// Given issue #7 with #8 labelled factory:subissue-done, #9 closed without it and #10 open
	gh := newSubIssuesGitHub("Add the label", "Style the button", "Test <the> button")
	labelled(gh.subs[0], "factory:subissue-done")
	gh.subs[1]["state"] = "closed"
	f := buildFixture(t, gh, "")

	// When the agent calls list_subissues
	answer := listSubissuesRun(t, f, "", "{}")

	// Then it answers one line per sub-issue: merged, skipped and todo, the title escaped
	want := "#8 [merged] Add the label\n#9 [skipped] Style the button\n#10 [todo] Test &lt;the&gt; button"
	if answer.IsError || answer.Content[0].Text != want {
		t.Errorf("answer = %+v, want %q", answer, want)
	}
}

func TestListSubissues_CountsASubtaskTrailerOnTheBranchAsMerged(t *testing.T) {
	t.Parallel()

	// Given issue #7 with open sub-issues #8 and #9, none labelled
	gh := newSubIssuesGitHub("Add the label", "Style the button")
	f := buildFixture(t, gh, "")

	// When the branch gets a commit with Subtask: #9 and the agent calls list_subissues
	answer := listSubissuesRun(t, f, subtaskCommit(9), "{}")

	// Then #9 is merged and #8, which no commit names, is still todo
	want := "#8 [todo] Add the label\n#9 [merged] Style the button"
	if answer.IsError || answer.Content[0].Text != want {
		t.Errorf("answer = %+v, want %q", answer, want)
	}
}

func TestListSubissues_CountsTheFactorysOwnDoneLabelInsteadOfTheDefault(t *testing.T) {
	t.Parallel()

	// Given a factory whose subissue_done_label is done-x, and #8 labelled done-x, #9 labelled factory:subissue-done
	gh := newSubIssuesGitHub("Add the label", "Style the button")
	labelled(gh.subs[0], "done-x")
	labelled(gh.subs[1], "factory:subissue-done")
	f := buildFixture(t, gh, "done-x")

	// When the agent calls list_subissues
	answer := listSubissuesRun(t, f, "", "{}")

	// Then only #8 is merged
	want := "#8 [merged] Add the label\n#9 [todo] Style the button"
	if answer.IsError || answer.Content[0].Text != want {
		t.Errorf("answer = %+v, want %q", answer, want)
	}
}

func TestListSubissues_TellsTheAgentToBuildItselfWhenThereAreNone(t *testing.T) {
	t.Parallel()

	// Given issue #7 with no sub-issues
	f := buildFixture(t, newSubIssuesGitHub(), "")

	// When the agent calls list_subissues
	answer := listSubissuesRun(t, f, "", "{}")

	// Then it answers that the ticket has none
	want := "This ticket has no sub-issues: build the work yourself."
	if answer.IsError || answer.Content[0].Text != want {
		t.Errorf("answer = %+v, want %q", answer, want)
	}
}

func TestListSubissues_IsAnErrorWhenTheIssueHasMoreThanOnePageOfSubIssues(t *testing.T) {
	t.Parallel()

	// Given issue #7 whose sub-issues go on to a next page
	gh := newSubIssuesGitHub("Add the label")
	gh.link = `<http://x/repos/acme/widgets/issues/7/sub_issues?page=2>; rel="next"`
	f := buildFixture(t, gh, "")

	// When the agent calls list_subissues
	answer := listSubissuesRun(t, f, "", "{}")

	// Then it is an error answer naming the limit
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "more than 100 sub-issues") {
		t.Errorf("answer = %+v, want an error naming more than 100 sub-issues", answer)
	}
}

func TestListSubissues_RefusesAnyArgument(t *testing.T) {
	t.Parallel()

	// Given issue #7 with one sub-issue
	f := buildFixture(t, newSubIssuesGitHub("Add the label"), "")

	// When the agent calls list_subissues with a state
	answer := listSubissuesRun(t, f, "", `{"state":"open"}`)

	// Then it is refused
	if !answer.IsError || answer.Content[0].Text != "list_subissues takes no arguments." {
		t.Errorf("answer = %+v, want list_subissues takes no arguments.", answer)
	}
}

func TestListSubissues_AnswersThatAWorkItemWithoutAnIssueHasNone(t *testing.T) {
	t.Parallel()

	// Given a work item without a ticket
	f := buildFixture(t, newSubIssuesGitHub("Add the label"), "")
	db, err := sql.Open("sqlite", f.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), `UPDATE work_items SET ticket_id = NULL`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	// When the agent calls list_subissues
	answer := listSubissuesRun(t, f, "", "{}")

	// Then it answers that the work item has no GitHub issue
	if !answer.IsError || answer.Content[0].Text != "This work item has no GitHub issue." {
		t.Errorf("answer = %+v, want This work item has no GitHub issue.", answer)
	}
}

// startFixture is a fixture whose station builds through sub-issues: it lists list_subissues and start_subissue.

// unlistedTracker is a memory tracker that cannot list sub-tasks.
type unlistedTracker struct{ *trackertest.Memory }

func (unlistedTracker) SubTasks(_ context.Context, parentKey string) ([]ticket.Ticket, error) {
	return nil, fmt.Errorf("list the sub-tasks of %s: %w", parentKey, ticket.ErrUnsupported)
}

func TestListSubissues_AnswersThatTheTrackerCannotListSubTasks(t *testing.T) {
	t.Parallel()

	// Given G-1's ticket acme/widgets#7 in a tracker that cannot list sub-tasks
	f := newFixture(t, "")
	f.runner.Definition.Current().Factories[0].Stations[0].Tools = []definition.Tool{{Name: "list_subissues"}}
	tracker := &trackertest.Memory{}
	if err := tracker.Put(ticket.Ticket{Key: "acme/widgets#7", Title: "Label the button", State: ticket.ToDo}, nil); err != nil {
		t.Fatal(err)
	}
	f.runner.Tickets = unlistedTracker{tracker}

	// When the agent calls list_subissues
	answer := listSubissuesRun(t, f, "", "{}")

	// Then it answers that the tracker cannot list sub-tasks
	want := "list_subissues: the tracker cannot list this work item's sub-tasks; build the work without them."
	if !answer.IsError || answer.Content[0].Text != want {
		t.Errorf("list_subissues = %+v, want the error %q", answer, want)
	}
}
