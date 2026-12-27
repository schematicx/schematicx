package run_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/ticket"
	"github.com/schematicx/schematicx/internal/ticket/trackertest"
	"github.com/schematicx/schematicx/internal/workitem"
)

// memoryTicket is G-1's ticket in the memory tracker, as it was when G-1 was admitted.
var memoryTicket = ticket.Ticket{
	Tracker: "memory", Key: "acme/widgets#7", Title: "Label the button", Text: "The save button has no label.",
	State: ticket.InProgress,
}

// newMemoryFixture is newFixture with G-1 admitted from memoryTicket and tracker as the runner's tracker.
func newMemoryFixture(t *testing.T, tracker *trackertest.Memory) fixture {
	t.Helper()
	tk := memoryTicket
	f := newFixtureForItem(t, "", workitem.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets", Ticket: &tk,
		Title: tk.Title, Body: tk.Text, Station: "implement", CreatedAt: now.Add(-time.Minute),
	}, nil)
	f.runner.Tickets = tracker
	return f
}

func putTicket(t *testing.T, tracker *trackertest.Memory, tk ticket.Ticket) {
	t.Helper()
	if err := tracker.Put(tk, nil); err != nil {
		t.Fatalf("put ticket: %v", err)
	}
}

func TestRefreshIssue_StoresTheChangedTextOfATicketFromAnyTracker(t *testing.T) {
	t.Parallel()

	// Given G-1 from the memory tracker, whose ticket's text has changed there
	tracker := &trackertest.Memory{}
	f := newMemoryFixture(t, tracker)
	changedTicket := memoryTicket
	changedTicket.State, changedTicket.Text = ticket.ToDo, "Label it Save."
	putTicket(t, tracker, changedTicket)

	// When refreshing G-1's issue
	changed, err := f.runner.RefreshIssue(t.Context(), "G", 1, nil)
	if err != nil {
		t.Fatalf("RefreshIssue: %v", err)
	}

	// Then it changed and G-1 holds the new text
	if !changed {
		t.Errorf("changed = false, want true")
	}
	if got := detail(t, f.store).Item.Body; got != "Label it Save." {
		t.Errorf("body = %q, want Label it Save.", got)
	}
}

func TestRefreshIssue_KeepsTheStoredTextWhenTheTrackerCannotReadTheTicket(t *testing.T) {
	t.Parallel()

	// Given G-1 from the memory tracker, which no longer has its ticket
	f := newMemoryFixture(t, &trackertest.Memory{})

	// When refreshing G-1's issue
	_, err := f.runner.RefreshIssue(t.Context(), "G", 1, nil)

	// Then the answer wraps ErrIssueUnreadable and G-1 keeps its text
	if !errors.Is(err, run.ErrIssueUnreadable) {
		t.Errorf("err = %v, want one wrapping ErrIssueUnreadable", err)
	}
	w := detail(t, f.store).Item
	if diff := cmp.Diff([]string{"Label the button", "The save button has no label."}, []string{w.Title, w.Body}); diff != "" {
		t.Errorf("title and body (-want +got):\n%s", diff)
	}
}

func TestEndWorkItem_EndsAWorkItemWhoseTicketIsDoneInItsTracker(t *testing.T) {
	t.Parallel()

	// Given G-1 from the memory tracker whose run failed, with no PR and its ticket done
	tracker := &trackertest.Memory{}
	f := newMemoryFixture(t, tracker)
	doneTicket := memoryTicket
	doneTicket.State = ticket.Done
	putTicket(t, tracker, doneTicket)
	failFirstRun(t, f)

	// When ending G-1
	grounds, err := f.runner.EndWorkItem(t.Context(), "G", 1, "Ended via My laptop.", nil)
	if err != nil {
		t.Fatalf("EndWorkItem: %v", err)
	}

	// Then G-1 is at end, on the grounds that its ticket is done
	if grounds != "ticket acme/widgets#7 is done" {
		t.Errorf("grounds = %q, want ticket acme/widgets#7 is done", grounds)
	}
	assertDoneAtEnd(t, f)
}

func TestEndWorkItem_RefusesNamingTheErrorWhenTheTrackerCannotReadTheTicket(t *testing.T) {
	t.Parallel()

	// Given G-1 from the memory tracker whose run failed, with no PR, and a tracker that no longer has its ticket
	f := newMemoryFixture(t, &trackertest.Memory{})
	failFirstRun(t, f)

	// When ending G-1
	_, err := f.runner.EndWorkItem(t.Context(), "G", 1, "Ended via My laptop.", nil)

	// Then it is refused naming the tracker's error, and G-1 stays at implement with its failed run as its latest
	var notEndable *run.NotEndableError
	want := "it has no PR and ticket acme/widgets#7 cannot be read from its tracker (read ticket acme/widgets#7: no such ticket)"
	if !errors.As(err, &notEndable) || notEndable.Why != want {
		t.Fatalf("err = %v, want a NotEndableError saying %q", err, want)
	}
	visits := []visit{{Station: "implement", Number: 1, Status: run.Failed}}
	if diff := cmp.Diff(visits, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
}

func TestRunOnce_GivesTheAgentTheTitleAndTextOfATicketFromAnyTracker(t *testing.T) {
	t.Parallel()

	// Given G-1 from the memory tracker and a claude that records how it was run
	f := newMemoryFixture(t, &trackertest.Memory{})
	called := recordClaude(t, f.runner)

	// When the runner runs it
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the prompt holds the ticket's title and text after the station prompt
	prompt := "Build what the issue asks for.\n\n# Label the button\n\nThe save button has no label.\n\n"
	if got := flagValue(t, called().args, "-p"); !strings.HasPrefix(got, prompt) {
		t.Errorf("prompt = %q, want it to start with %q", got, prompt)
	}
}

func failFirstRun(t *testing.T, f fixture) {
	t.Helper()
	fakeClaudeScript(t, f.runner, "exit 1")
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
}
