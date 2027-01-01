package engine_test

import (
	"bytes"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/jira"
	"github.com/schematicx/schematicx/internal/jira/jiratest"
	"github.com/schematicx/schematicx/internal/sqlite"
	"github.com/schematicx/schematicx/internal/workitem"
)

const jiraSite = "https://example.atlassian.net"

// abcStatuses is project ABC's statuses: In Progress at each station of the fixtures' factories, and Done at end.
var abcStatuses = map[string]map[string]string{
	"ABC": {"a": "In Progress", "b": "In Progress", "c": "In Progress", "verify": "In Progress", "end": "Done"},
}

// jiraTicketFixture is newFixture for a G-1 from Jira issue ABC-12 at station a of stations, its engine setting
// tickets through api, which holds ABC-12 to do, and logging to logs.
func jiraTicketFixture(t *testing.T, api *jiratest.API, logs *bytes.Buffer, stations ...factory.Station) fixture {
	t.Helper()
	item := issueItem(7, "The save button has no label.")
	item.Ticket = &factory.Ticket{Tracker: jira.TrackerName, Key: "ABC-12", TrackerID: "10012", State: factory.InProgress}
	f := newFixtureForItem(t, "", item, nil)
	withStations(t, f, stations...)
	api.Put("ABC-12", "alice")
	f.engine.Tickets = jira.NewTracker(api, jiraSite).WithStatuses(abcStatuses)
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
	sendJiraWrites(t, f, jira.NewTracker(api, jiraSite).WithStatuses(abcStatuses))

	// Then both runs are done, the failure of ABC-12 is logged, ABC-12 is still to do and its writes for b and end are
	// pending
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
	if diff := cmp.Diff([]string{"ABC-12 in_progress", "ABC-12 in_progress"}, pendingJira(t, f)); diff != "" {
		t.Errorf("pending writes (-want +got):\n%s", diff)
	}

	// When the Jira poller next retries the pending writes
	poller := &workitem.Poller{
		Tracker: jira.NewTracker(api, jiraSite).WithStatuses(abcStatuses), Store: f.store, Definition: f.engine.Definition,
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

func TestRunOnce_AStatusTheJiraWorkflowDoesNotOfferWarnsOnceAndTheWorkItemGoesOn(t *testing.T) {
	t.Parallel()

	// Given G-1 from Jira issue ABC-12 at station a of a factory a → b → c → end, a claude that finishes at each, and
	// project ABC naming In Review for a, which its workflow does not offer, with G-1's move to a kept
	api := &jiratest.API{}
	var logs bytes.Buffer
	f := jiraTicketFixture(t, api, &logs, station("a", to("b")), station("b", to("c")), station("c", to(factory.End)))
	scriptedClaude(t, f.engine, "finish_ok", "finish_ok", "finish_ok")
	tracker := jira.NewTracker(api, jiraSite).WithStatuses(map[string]map[string]string{"ABC": {"a": "In Review"}})

	moveTicketTo(t, f, "a")

	// When the engine runs once and two rounds send the pending writes
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	sendJiraWrites(t, f, tracker)
	sendJiraWrites(t, f, tracker)

	// Then G-1 went through every station, one warning names ABC-12, In Review and the statuses offered, Jira got no
	// move and nothing is pending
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
		if strings.Contains(line, "level=WARN") && strings.Contains(line, "ticket=ABC-12") &&
			strings.Contains(line, `wanted="In Review"`) && strings.Contains(line, `offered="[In Progress Done]"`) {
			warnings = append(warnings, line)
		}
	}
	if len(warnings) != 1 {
		t.Errorf("log %q has %d warnings naming ABC-12, In Review and the statuses offered, want one", logs.String(),
			len(warnings))
	}
	if got := api.Posted(); len(got) != 0 {
		t.Errorf("transition POSTs = %v, want none", got)
	}
	if got := pendingJira(t, f); len(got) != 0 {
		t.Errorf("pending writes = %v, want none", got)
	}
}

// moveTicketTo keeps a move of G-1's ticket to station, as the engine keeps one when G-1 arrives there.
func moveTicketTo(t *testing.T, f fixture, station string) {
	t.Helper()
	if _, err := f.store.AddTicketStateWrite(t.Context(), "G", 1, factory.InProgress, station, time.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestRunOnce_MovesAJiraTicketToTheStatusOfEachStationItArrivesAtAndToEndsOnceMerged(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name    string
		restart bool
	}{
		{"sent by the same engine", false},
		{"sent after a restart with the writes pending", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			// Given G-1 from ABC-12 at build of a factory build → review, where review sends it back once and then
			// ends it, its PR #5 merged, and project ABC naming In Progress for build, In Review for review and Ready
			// for QA for end
			api, gh := &jiratest.API{}, &onePullGitHub{pull: ghPull(5, "closed", true)}
			f := mirroredPRFixture(t, api, gh, station("build", to("review")),
				station("review", factory.Next{Outcomes: map[string]string{"pass": factory.End, "changes": "build"}}))
			api.SetWorkflow([]jira.Transition{
				{ID: "21", To: jira.Status{Name: "In Progress", StatusCategory: jira.StatusCategory{Key: "indeterminate"}}},
				{ID: "41", To: jira.Status{Name: "In Review", StatusCategory: jira.StatusCategory{Key: "indeterminate"}}},
				{ID: "51", To: jira.Status{Name: "Ready for QA", StatusCategory: jira.StatusCategory{Key: "indeterminate"}}},
				{ID: "31", To: jira.Status{Name: "Done", StatusCategory: jira.StatusCategory{Key: "done"}}},
			})
			tracker := jira.NewTracker(api, jiraSite).WithStatuses(map[string]map[string]string{
				"ABC": {"build": "In Progress", "review": "In Review", "end": "Ready for QA"},
			})
			moveTicketTo(t, f.fixture, "build")
			scriptedClaude(t, f.engine, "finish_ok", finishWith("changes"), "finish_ok", finishWith("pass"))

			// When the engine runs once, and its pending writes are sent, by a store opened again for a restart
			if err := f.engine.RunOnce(t.Context()); err != nil {
				t.Fatalf("RunOnce: %v", err)
			}
			store := f.store
			if c.restart {
				reopened, err := sqlite.Open(t.Context(), f.dbPath)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = reopened.Close() })
				store = reopened
			}
			if err := workitem.RetryTicketWrites(t.Context(), tracker, tracker, store, f.engine.Logger,
				jira.TrackerName, f.engine.Now); err != nil {
				t.Fatal(err)
			}

			// Then ABC-12 went In Progress, In Review, In Progress, In Review and then Ready for QA
			if diff := cmp.Diff([]string{"ABC-12 21", "ABC-12 41", "ABC-12 21", "ABC-12 41", "ABC-12 51"},
				api.Posted()); diff != "" {
				t.Errorf("transition POSTs (-want +got):\n%s", diff)
			}
		})
	}
}
