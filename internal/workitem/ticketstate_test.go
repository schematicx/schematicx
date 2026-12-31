package workitem_test

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/jira"
	"github.com/schematicx/schematicx/internal/jira/jiratest"
	"github.com/schematicx/schematicx/internal/sqlite"
	"github.com/schematicx/schematicx/internal/sqlite/sqlitetest"
	"github.com/schematicx/schematicx/internal/ticket"
	"github.com/schematicx/schematicx/internal/workitem"
)

// jiraPoller polls Jira project ABC, whose repo is acme/widgets, through api into s for factory g, whose build station
// starts on ready, trusting alice, and logs to logs.
func jiraPoller(api *jiratest.API, s *sqlite.Store, logs *bytes.Buffer) *workitem.Poller {
	def := factory.Definition{Factories: []factory.Factory{{
		Key: "g", Letter: "G",
		Stations: []factory.Station{{Name: "build", StartsOn: factory.StartsOn{Label: "ready"}}, {Name: "review"}},
	}}}
	return &workitem.Poller{
		Tracker: jira.NewTracker(api, "https://example.atlassian.net"), Trust: jira.NewTrust([]string{"alice"}),
		Store: s, Definition: definition.Fixed(def), Repos: []string{"ABC"},
		RepoOf: map[string]string{"ABC": "acme/widgets"}, WritesOf: jira.TrackerName,
		Comments: jira.NewTracker(api, "https://example.atlassian.net"),
		Logger:   slog.New(slog.NewTextHandler(logs, nil)), Now: func() time.Time { return pollTime },
	}
}

func pendingJiraWrites(t *testing.T, s *sqlite.Store) []string {
	t.Helper()
	pending, err := s.PendingTicketWrites(t.Context(), jira.TrackerName)
	if err != nil {
		t.Fatal(err)
	}
	var writes []string
	for _, w := range pending {
		writes = append(writes, w.Ticket+" "+string(w.State))
	}
	return writes
}

func pollOnce(t *testing.T, p *workitem.Poller) {
	t.Helper()
	if err := p.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
}

var unavailable = &jira.StatusError{Method: http.MethodPost, Path: "/rest/api/3/issue/ABC-7/transitions", Code: 503}

func TestPollOnce_KeepsAFailedMoveOfAJiraTicketAndMakesItAtTheNextPoll(t *testing.T) {
	// Given Jira issue ABC-7 labelled factory:g and ready by alice, and a Jira answering the first move 503 without it
	api := &jiratest.API{}
	api.Put("ABC-7", "alice", "factory:g", "ready")
	api.AnswerNext(jiratest.Answer{Err: unavailable})
	s := sqlitetest.Open(t)
	var logs bytes.Buffer
	p := jiraPoller(api, s, &logs)

	// When polling once
	pollOnce(t, p)

	// Then ABC-7 is admitted at build and still to do, the failure is logged and its in progress write is pending
	items, err := s.ListWorkItems(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Ticket.Key != "ABC-7" || items[0].Station != "build" {
		t.Fatalf("work items = %+v, want ABC-7 at build", items)
	}
	if got := api.Category("ABC-7"); got != "new" {
		t.Errorf("ABC-7 in category %q, want new", got)
	}
	if !strings.Contains(logs.String(), "level=ERROR") || !strings.Contains(logs.String(), "ticket=ABC-7") {
		t.Errorf("log %q names no failure of ABC-7", logs.String())
	}
	if diff := cmp.Diff([]string{"ABC-7 in_progress"}, pendingJiraWrites(t, s)); diff != "" {
		t.Errorf("pending writes (-want +got):\n%s", diff)
	}

	// When polling again
	pollOnce(t, p)

	// Then ABC-7 is in progress and no write is pending
	if got := api.Category("ABC-7"); got != "indeterminate" {
		t.Errorf("ABC-7 in category %q, want indeterminate", got)
	}
	if got := pendingJiraWrites(t, s); len(got) != 0 {
		t.Errorf("pending writes = %v, want none", got)
	}
}

func TestPollOnce_SendsAWriteKeptBeforeARestartOnce(t *testing.T) {
	// Given a database holding G-1 from Jira issue ABC-7 and its pending in progress write, closed as at a restart
	path := sqlitetest.Path(t)
	before, err := sqlite.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	number, err := before.InsertWorkItem(t.Context(), factory.WorkItem{
		Factory: "g", Letter: "G", Repo: "acme/widgets", Title: "Issue ABC-7", Station: "build", CreatedAt: pollTime,
		Ticket: &factory.Ticket{Tracker: jira.TrackerName, Key: "ABC-7", State: factory.InProgress, CreatedAt: pollTime},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := before.AddTicketStateWrite(t.Context(), "G", number, factory.InProgress, pollTime); err != nil {
		t.Fatal(err)
	}
	if err := before.Close(); err != nil {
		t.Fatal(err)
	}
	api := &jiratest.API{}
	api.Put("ABC-7", "alice", "factory:g", "ready")

	// When a fresh store opens the file and a fresh poller polls through it twice
	after, err := sqlite.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = after.Close() })
	p := jiraPoller(api, after, &bytes.Buffer{})
	pollOnce(t, p)
	pollOnce(t, p)

	// Then Jira got one move of ABC-7 to In Progress and no write is pending
	if diff := cmp.Diff([]string{"ABC-7 21"}, api.Posted()); diff != "" {
		t.Errorf("transition POSTs (-want +got):\n%s", diff)
	}
	if got := pendingJiraWrites(t, after); len(got) != 0 {
		t.Errorf("pending writes = %v, want none", got)
	}
}

func TestPollOnce_ReadsATicketWhoseMoveLostItsAnswerAndDoesNotMoveItAgain(t *testing.T) {
	// Given Jira issue ABC-7 labelled factory:g and ready by alice, and a Jira that makes the first move but answers 503
	api := &jiratest.API{}
	api.Put("ABC-7", "alice", "factory:g", "ready")
	api.AnswerNext(jiratest.Answer{Apply: true, Err: unavailable})
	s := sqlitetest.Open(t)
	p := jiraPoller(api, s, &bytes.Buffer{})

	// When polling twice
	pollOnce(t, p)
	pending := pendingJiraWrites(t, s)
	pollOnce(t, p)

	// Then the write was pending after the first poll, and after the second it is done with no second POST
	if diff := cmp.Diff([]string{"ABC-7 in_progress"}, pending); diff != "" {
		t.Errorf("pending writes after the first poll (-want +got):\n%s", diff)
	}
	if got := pendingJiraWrites(t, s); len(got) != 0 {
		t.Errorf("pending writes = %v, want none", got)
	}
	if diff := cmp.Diff([]string{"ABC-7 21"}, api.Posted()); diff != "" {
		t.Errorf("transition POSTs (-want +got):\n%s", diff)
	}
}

func TestRetryTicketWrites_KeepsATicketsLaterWriteWhileAnEarlierOneFails(t *testing.T) {
	// Given G-1 from ABC-7 with a pending in progress and then a pending done write, and a Jira answering 503 once
	s := sqlitetest.Open(t)
	number, err := s.InsertWorkItem(t.Context(), factory.WorkItem{
		Factory: "g", Letter: "G", Repo: "acme/widgets", Title: "Issue ABC-7", Station: "build", CreatedAt: pollTime,
		Ticket: &factory.Ticket{Tracker: jira.TrackerName, Key: "ABC-7", State: factory.InProgress, CreatedAt: pollTime},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []factory.State{factory.InProgress, factory.Done} {
		if _, err := s.AddTicketStateWrite(t.Context(), "G", number, state, pollTime); err != nil {
			t.Fatal(err)
		}
	}
	api := &jiratest.API{}
	api.Put("ABC-7", "alice")
	api.AnswerNext(jiratest.Answer{Err: unavailable})
	tracker := jira.NewTracker(api, "https://example.atlassian.net")
	log := slog.New(slog.DiscardHandler)

	// When retrying the pending Jira writes
	if err := workitem.RetryTicketWrites(t.Context(), tracker, tracker, s, log, jira.TrackerName); err != nil {
		t.Fatal(err)
	}

	// Then only the in progress move was tried, and both writes stay pending
	if diff := cmp.Diff([]string{"ABC-7 21"}, api.Posted()); diff != "" {
		t.Errorf("transition POSTs (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"ABC-7 in_progress", "ABC-7 done"}, pendingJiraWrites(t, s)); diff != "" {
		t.Errorf("pending writes (-want +got):\n%s", diff)
	}
}

func TestSetTicketState_LeavesDoneToTheRetryWhileInProgressIsPending(t *testing.T) {
	// Given G-1 from ABC-7 with a pending in progress write, in a Jira offering done only from in progress
	s := sqlitetest.Open(t)
	w := jiraWorkItem(t, s, "ABC-7")
	if _, err := s.AddTicketStateWrite(t.Context(), "G", w.Number, factory.InProgress, pollTime); err != nil {
		t.Fatal(err)
	}
	api := &stepwiseJira{API: &jiratest.API{}}
	api.Put("ABC-7", "alice")
	tracker := jira.NewTracker(api, "https://example.atlassian.net")
	log := slog.New(slog.DiscardHandler)

	// When setting G-1's ticket done, and then retrying the pending writes
	workitem.SetTicketState(t.Context(), tracker, s, log, w,
		ticket.StateChange{State: factory.Done, Reason: ticket.Completed}, pollTime)
	if err := workitem.RetryTicketWrites(t.Context(), tracker, tracker, s, log, jira.TrackerName); err != nil {
		t.Fatal(err)
	}

	// Then ABC-7 went in progress and then done, and no write is pending
	if diff := cmp.Diff([]string{"ABC-7 21", "ABC-7 31"}, api.Posted()); diff != "" {
		t.Errorf("transition POSTs (-want +got):\n%s", diff)
	}
	if got := api.Category("ABC-7"); got != "done" {
		t.Errorf("ABC-7 in category %q, want done", got)
	}
	if got := pendingJiraWrites(t, s); len(got) != 0 {
		t.Errorf("pending writes = %v, want none", got)
	}
}

// stepwiseJira offers an issue only the move to the category after its own.
type stepwiseJira struct{ *jiratest.API }

func (j *stepwiseJira) Transitions(_ context.Context, key string) ([]jira.Transition, error) {
	next := map[string]string{"new": "indeterminate", "indeterminate": "done"}[j.Category(key)]
	return slices.DeleteFunc(jiratest.Workflow(), func(t jira.Transition) bool {
		return t.To.StatusCategory.Key != next
	}), nil
}

func TestRetryTicketWrites_SetsATicketDoneWhileItsCommentKeepsFailing(t *testing.T) {
	// Given G-1 from ABC-7 with a pending comment that Jira refuses with a 403, and a later pending done write
	s := sqlitetest.Open(t)
	w := jiraWorkItem(t, s, "ABC-7")
	if _, err := s.AddTicketCommentWrite(t.Context(), "G", w.Number, prLink, prComment, pollTime); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddTicketStateWrite(t.Context(), "G", w.Number, factory.Done, pollTime); err != nil {
		t.Fatal(err)
	}
	api := &jiratest.API{}
	api.Put("ABC-7", "alice")
	api.AnswerNextComments(jiratest.Answer{Err: &jira.StatusError{
		Method: http.MethodPost, Path: "/rest/api/3/issue/ABC-7/comment", Code: http.StatusForbidden,
	}})

	// When retrying the pending writes
	retryJiraWrites(t, api, s)

	// Then ABC-7 is done and only the comment, which has no state, stays pending
	if got := api.Category("ABC-7"); got != "done" {
		t.Errorf("ABC-7 in category %q, want done", got)
	}
	if diff := cmp.Diff([]string{"ABC-7 "}, pendingJiraWrites(t, s)); diff != "" {
		t.Errorf("pending writes (-want +got):\n%s", diff)
	}
}
