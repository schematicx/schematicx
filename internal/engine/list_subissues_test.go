package engine_test

import (
	"context"
	"database/sql"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/ticket"
	"github.com/schematicx/schematicx/internal/ticket/trackertest"
)

func buildFixture(t *testing.T, gh *subIssuesGitHub, doneLabel string) fixture {
	t.Helper()
	f := newFixture(t, "")
	f.engine.Definition.Current().Factories[0].SubissueDoneLabel = doneLabel
	f.engine.Definition.Current().Factories[0].Stations[0].Tools = []factory.Tool{
		{Name: "Edit"}, {Name: "Bash"}, {Name: "list_subissues"},
	}
	server := httptest.NewServer(gh)
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t")}
	f.engine.Tickets = newSubTaskTracker(client)
	return f
}

// listSubissuesRun runs G-1 with a claude that runs script in its worktree, then calls list_subissues with args,
// answering list_subissues.
func listSubissuesRun(t *testing.T, f fixture, script, args string) toolAnswer {
	t.Helper()
	out := filepath.Join(t.TempDir(), "list")
	fakeClaude(t, f.engine, script+"\ntool list_subissues '"+args+"' '"+out+"'")
	if err := f.engine.RunOnce(t.Context()); err != nil {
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
	db, err := sql.Open("sqlite", rawDSN(f.dbPath))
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

func (unlistedTracker) SubTasks(_ context.Context, parentKey string) ([]factory.Ticket, error) {
	return nil, fmt.Errorf("list the sub-tasks of %s: %w", parentKey, ticket.ErrUnsupported)
}

func TestListSubissues_AnswersThatTheTrackerCannotListSubTasks(t *testing.T) {
	t.Parallel()

	// Given G-1's ticket acme/widgets#7 in a tracker that cannot list sub-tasks
	f := newFixture(t, "")
	f.engine.Definition.Current().Factories[0].Stations[0].Tools = []factory.Tool{{Name: "list_subissues"}}
	tracker := &trackertest.Memory{}
	if err := tracker.Put(factory.Ticket{Key: "acme/widgets#7", Title: "Label the button", State: factory.ToDo}, nil); err != nil {
		t.Fatal(err)
	}
	f.engine.Tickets = unlistedTracker{tracker}

	// When the agent calls list_subissues
	answer := listSubissuesRun(t, f, "", "{}")

	// Then it answers that the tracker cannot list sub-tasks
	want := "list_subissues: the tracker cannot list this work item's sub-tasks; build the work without them."
	if !answer.IsError || answer.Content[0].Text != want {
		t.Errorf("list_subissues = %+v, want the error %q", answer, want)
	}
}

func TestListSubissues_NamesOnlyTheTodoSubIssuesThatStillBlockATodoOne(t *testing.T) {
	t.Parallel()

	// Given #8 to #11 where #9 and #10 are blocked by #8 and #11 by #8, #9 and #10, with #8 merged
	gh := newSubIssuesGitHub("Add the label", "Style the button", "Test the button", "Ship it")
	labelled(gh.subs[0], "factory:subissue-done")
	gh.block(9, 1008)
	gh.block(10, 1008)
	gh.block(11, 1008, 1009, 1010)
	f := buildFixture(t, gh, "")

	// When the agent calls list_subissues
	answer := listSubissuesRun(t, f, "", "{}")

	// Then #9 and #10 are free and #11 is blocked by #9 and #10
	want := "#8 [merged] Add the label\n#9 [todo] Style the button\n#10 [todo] Test the button\n" +
		"#11 [todo, blocked by #9, #10] Ship it"
	if answer.IsError || answer.Content[0].Text != want {
		t.Errorf("answer = %+v, want %q", answer, want)
	}
}

func TestListSubissues_ReadsTheBlockersOfEachTodoSubIssueOnce(t *testing.T) {
	t.Parallel()

	// Given #8 to #11 with #8 merged, #9 skipped and #10 and #11 todo
	gh := newSubIssuesGitHub("Add the label", "Style the button", "Test the button", "Ship it")
	labelled(gh.subs[0], "factory:subissue-done")
	gh.subs[1]["state"] = "closed"
	f := buildFixture(t, gh, "")

	// When the agent calls list_subissues
	listSubissuesRun(t, f, "", "{}")

	// Then GitHub's blocked_by is read twice, once for each todo sub-issue
	if got := gh.blockerReads(); got != 2 {
		t.Errorf("blocked_by GETs = %d, want 2", got)
	}
}

func TestListSubissues_DoesNotNameASkippedBlocker(t *testing.T) {
	t.Parallel()

	// Given #8 closed without being merged and #9 blocked by it
	gh := newSubIssuesGitHub("Add the label", "Style the button")
	gh.subs[0]["state"] = "closed"
	gh.block(9, 1008)
	f := buildFixture(t, gh, "")

	// When the agent calls list_subissues
	answer := listSubissuesRun(t, f, "", "{}")

	// Then #9 is listed with nothing blocking it
	want := "#8 [skipped] Add the label\n#9 [todo] Style the button"
	if answer.IsError || answer.Content[0].Text != want {
		t.Errorf("answer = %+v, want %q", answer, want)
	}
}

func TestListSubissues_NamesABlockerOutsideTheSubIssuesByItsKeyUntilItIsClosed(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, state, want string
	}{
		{"open", "open", "#8 [todo, blocked by acme/other#5] Add the label"},
		{"closed", "closed", "#8 [todo] Add the label"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given #8 blocked by acme/other#5, which is not a sub-issue of #7, in the state of the case
			gh := newSubIssuesGitHub("Add the label")
			gh.others["5005"] = map[string]any{
				"number": 5, "id": 5005, "title": "Elsewhere", "state": tt.state,
				"repository_url": "https://api.github.com/repos/acme/other",
			}
			gh.block(8, 5005)
			f := buildFixture(t, gh, "")

			// When the agent calls list_subissues
			answer := listSubissuesRun(t, f, "", "{}")

			// Then acme/other#5 is named by its key only while it is open
			if answer.IsError || answer.Content[0].Text != tt.want {
				t.Errorf("answer = %+v, want %q", answer, tt.want)
			}
		})
	}
}

func TestListSubissues_AddsOneNoteWhenGitHubCannotListTheBlockers(t *testing.T) {
	t.Parallel()

	// Given two todo sub-issues and a GitHub answering 500 to every blocked_by read
	gh := newSubIssuesGitHub("Add the label", "Style the button")
	gh.failBlockers = true
	f := buildFixture(t, gh, "")

	// When the agent calls list_subissues
	answer := listSubissuesRun(t, f, "", "{}")

	// Then both sub-issues are listed without blockers and one line below says the blockers could not be read
	lines := strings.Split(answer.Content[0].Text, "\n")
	if answer.IsError || len(lines) != 3 || lines[0] != "#8 [todo] Add the label" || lines[1] != "#9 [todo] Style the button" ||
		!strings.HasPrefix(lines[2], "The tracker could not say which tasks are blocked (") ||
		!strings.HasSuffix(lines[2], "); check each task's blockers yourself before starting it.") {
		t.Errorf("answer = %+v, want two todo lines and one note that the blockers could not be read", answer)
	}
}

func TestListSubissues_AddsOneNoteWhenTheTrackerCannotReadBlockers(t *testing.T) {
	t.Parallel()

	// Given G-1's ticket acme/widgets#7 with two todo sub-tasks in a tracker that keeps no blockers
	f := newFixture(t, "")
	f.engine.Definition.Current().Factories[0].Stations[0].Tools = []factory.Tool{{Name: "list_subissues"}}
	tracker := &trackertest.Memory{}
	if err := tracker.Put(factory.Ticket{Key: "acme/widgets#7", Title: "Label the button", State: factory.ToDo}, nil); err != nil {
		t.Fatal(err)
	}
	for i, title := range []string{"Add the label", "Style the button"} {
		sub := factory.Ticket{Key: fmt.Sprintf("acme/widgets#%d", 8+i), Title: title, State: factory.ToDo}
		if err := tracker.PutSubTask("acme/widgets#7", sub); err != nil {
			t.Fatal(err)
		}
	}
	f.engine.Tickets = tracker

	// When the agent calls list_subissues
	answer := listSubissuesRun(t, f, "", "{}")

	// Then both are listed and one line below says the tracker cannot say which tasks are blocked
	want := "#8 [todo] Add the label\n#9 [todo] Style the button\n" +
		"The tracker cannot say which tasks are blocked; check each task's blockers yourself before starting it."
	if answer.IsError || answer.Content[0].Text != want {
		t.Errorf("answer = %+v, want %q", answer, want)
	}
}
