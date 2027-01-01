package engine_test

import (
	"bytes"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/jira"
	"github.com/schematicx/schematicx/internal/jira/jiratest"
	"github.com/schematicx/schematicx/internal/workitem"
)

const jiraSite = "https://example.atlassian.net"

// jiraTicketFixture is newFixture for a G-1 from Jira issue ABC-12 at station a of stations, its engine setting
// tickets through api, which holds ABC-12 to do, and logging to logs.
func jiraTicketFixture(t *testing.T, api *jiratest.API, logs *bytes.Buffer, stations ...factory.Station) fixture {
	t.Helper()
	item := issueItem(7, "The save button has no label.")
	item.Ticket = &factory.Ticket{Tracker: jira.TrackerName, Key: "ABC-12", TrackerID: "10012", State: factory.InProgress}
	f := newFixtureForItem(t, "", item, nil)
	withStations(t, f, stations...)
	api.Put("ABC-12", "alice")
	f.engine.Tickets = jira.NewTracker(api, jiraSite)
	f.engine.Logger = slog.New(slog.NewTextHandler(logs, nil))
	return f
}

// jiraTracker sends and finds what the engine writes to Jira tickets.
type jiraTracker interface {
	workitem.StateSetter
	workitem.TicketCommenter
}

// sendJiraWrites sends f's pending writes through tracker, as a round of the Jira poller's loop does.
func sendJiraWrites(t *testing.T, f fixture, tracker jiraTracker) {
	t.Helper()
	if err := workitem.RetryTicketWrites(t.Context(), tracker, tracker, f.store, f.engine.Logger, jira.TrackerName,
		f.engine.Now); err != nil {
		t.Fatal(err)
	}
}

func pendingJira(t *testing.T, f fixture) []string {
	t.Helper()
	pending, err := f.store.PendingTicketWrites(t.Context(), jira.TrackerName)
	if err != nil {
		t.Fatal(err)
	}
	var writes []string
	for _, w := range pending {
		writes = append(writes, w.Ticket+" "+string(w.State))
	}
	return writes
}

func TestRunOnce_AFailingJiraMoveStillMovesTheWorkItemAndThePollMakesItLater(t *testing.T) {
	t.Parallel()

	// Given G-1 from Jira issue ABC-12 at station a of a factory a → b → end, a claude that finishes at both, and a
	// Jira answering its first move 503 without making it
	api := &jiratest.API{}
	unavailable := &jira.StatusError{Method: http.MethodPost, Path: "/rest/api/3/issue/ABC-12/transitions", Code: 503}
	api.AnswerNext(jiratest.Answer{Err: unavailable})
	var logs bytes.Buffer
	f := jiraTicketFixture(t, api, &logs, station("a", to("b")), station("b", to(factory.End)))
	scriptedClaude(t, f.engine, "finish_ok", "finish_ok")

	// When the engine runs once and the pending writes are sent
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	sendJiraWrites(t, f, jira.NewTracker(api, jiraSite))

	// Then both runs are done, the failure of ABC-12 is logged, ABC-12 is still to do and its write is pending
	want := []visit{
		{Station: "a", Number: 1, Status: factory.RunDone, Next: "b"},
		{Station: "b", Number: 1, Status: factory.RunDone, Next: factory.End},
	}
	if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
	if !strings.Contains(logs.String(), "level=ERROR") || !strings.Contains(logs.String(), "ticket=ABC-12") {
		t.Errorf("log %q names no failure of ABC-12", logs.String())
	}
	if got := api.Category("ABC-12"); got != "new" {
		t.Errorf("ABC-12 in category %q, want new", got)
	}
	if diff := cmp.Diff([]string{"ABC-12 in_progress"}, pendingJira(t, f)); diff != "" {
		t.Errorf("pending writes (-want +got):\n%s", diff)
	}

	// When the Jira poller next retries the pending writes
	poller := &workitem.Poller{
		Tracker: jira.NewTracker(api, jiraSite), Store: f.store, Definition: f.engine.Definition,
		WritesOf: jira.TrackerName, Logger: f.engine.Logger, Now: f.engine.Now,
	}
	if err := poller.RetryWrites(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Then ABC-12 is in progress and no write is pending
	if got := api.Category("ABC-12"); got != "indeterminate" {
		t.Errorf("ABC-12 in category %q, want indeterminate", got)
	}
	if got := pendingJira(t, f); len(got) != 0 {
		t.Errorf("pending writes = %v, want none", got)
	}
}

func TestRunOnce_AJiraWorkflowWithoutAFittingMoveWarnsOnceAndIsNotTriedAgain(t *testing.T) {
	t.Parallel()

	// Given G-1 from Jira issue ABC-12 at station a of a factory a → b → c → end, a claude that finishes at each, and
	// a Jira refusing the move to In Progress with 400
	api := &jiratest.API{}
	refused := &jira.StatusError{Method: http.MethodPost, Path: "/rest/api/3/issue/ABC-12/transitions", Code: 400}
	api.AnswerNext(jiratest.Answer{Err: refused})
	var logs bytes.Buffer
	f := jiraTicketFixture(t, api, &logs, station("a", to("b")), station("b", to("c")), station("c", to(factory.End)))
	scriptedClaude(t, f.engine, "finish_ok", "finish_ok", "finish_ok")

	// When the engine runs once and two rounds send the pending writes
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	sendJiraWrites(t, f, jira.NewTracker(api, jiraSite))
	sendJiraWrites(t, f, jira.NewTracker(api, jiraSite))

	// Then G-1 went through every station, one warning names ABC-12, and Jira got only the first try
	want := []visit{
		{Station: "a", Number: 1, Status: factory.RunDone, Next: "b"},
		{Station: "b", Number: 1, Status: factory.RunDone, Next: "c"},
		{Station: "c", Number: 1, Status: factory.RunDone, Next: factory.End},
	}
	if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
	var warnings []string
	for line := range strings.Lines(logs.String()) {
		if strings.Contains(line, "level=WARN") && strings.Contains(line, "ticket=ABC-12") {
			warnings = append(warnings, line)
		}
	}
	if len(warnings) != 1 {
		t.Errorf("warnings naming ABC-12 = %q, want one", warnings)
	}
	if diff := cmp.Diff([]string{"ABC-12 21"}, api.Posted()); diff != "" {
		t.Errorf("transition POSTs (-want +got):\n%s", diff)
	}
}
