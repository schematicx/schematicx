package workitem_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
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
		Tracker: jira.NewTracker(api, "https://example.atlassian.net").WithStatuses(abcStatuses), Trust: jira.NewTrust([]string{"alice"}),
		Store: s, Definition: definition.Fixed(def), Repos: []string{"ABC"},
		RepoOf: map[string]string{"ABC": "acme/widgets"}, WritesOf: jira.TrackerName,
		Comments: jira.NewTracker(api, "https://example.atlassian.net").WithStatuses(abcStatuses),
		Logger:   slog.New(slog.NewTextHandler(logs, nil)), Now: func() time.Time { return pollTime },
	}
}

// abcStatuses is project ABC's statuses: In Progress at build, In Review at review and Done at end.
var abcStatuses = map[string]map[string]string{"ABC": {"build": "In Progress", "review": "In Review", "end": "Done"}}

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

// pollOnce polls and then retries p's pending writes, as Run does side by side.
func pollOnce(t *testing.T, p *workitem.Poller) {
	t.Helper()
	if err := p.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := p.RetryWrites(t.Context()); err != nil {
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

func TestPollOnce_MovesATicketAdmittedJustBeforeARestartInProgressOnce(t *testing.T) {
	// Given a database closed, as at a stop, right after G-1 from Jira issue ABC-7 was stored in it
	path := sqlitetest.Path(t)
	before, err := sqlite.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = before.InsertWorkItem(t.Context(), factory.WorkItem{
		Factory: "g", Letter: "G", Repo: "acme/widgets", Title: "Issue ABC-7", Station: "build", CreatedAt: pollTime,
		Ticket: &factory.Ticket{Tracker: jira.TrackerName, Key: "ABC-7", State: factory.InProgress, CreatedAt: pollTime},
	})
	if err != nil {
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
		if _, err := s.AddTicketStateWrite(t.Context(), "G", number, state, "build", pollTime); err != nil {
			t.Fatal(err)
		}
	}
	api := &jiratest.API{}
	api.Put("ABC-7", "alice")
	api.AnswerNext(jiratest.Answer{Err: unavailable})
	tracker := jira.NewTracker(api, "https://example.atlassian.net").WithStatuses(abcStatuses)
	log := slog.New(slog.DiscardHandler)

	// When retrying the pending Jira writes
	if err := workitem.RetryTicketWrites(t.Context(), tracker, tracker, s, log, jira.TrackerName, clockAt(pollTime)); err != nil {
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
	w := jiraWorkItem(t, s)
	if _, err := s.AddTicketStateWrite(t.Context(), "G", w.Number, factory.InProgress, "build", pollTime); err != nil {
		t.Fatal(err)
	}
	api := &jiratest.Stepwise{API: &jiratest.API{}}
	api.Put("ABC-7", "alice")
	tracker := jira.NewTracker(api, "https://example.atlassian.net").WithStatuses(abcStatuses)
	log := slog.New(slog.DiscardHandler)

	// When setting G-1's ticket done, and then retrying the pending writes
	workitem.SetTicketState(t.Context(), tracker, s, log, w,
		ticket.StateChange{State: factory.Done, Reason: ticket.Completed}, pollTime)
	if err := workitem.RetryTicketWrites(t.Context(), tracker, tracker, s, log, jira.TrackerName, clockAt(pollTime)); err != nil {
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

func TestRetryTicketWrites_SetsATicketDoneWhileItsCommentKeepsFailing(t *testing.T) {
	// Given G-1 from ABC-7 with a pending comment that Jira refuses with a 403, and a later pending done write
	s := sqlitetest.Open(t)
	w := jiraWorkItem(t, s)
	if _, err := s.AddTicketCommentWrite(t.Context(), "G", w.Number, prLink, prComment, pollTime); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddTicketStateWrite(t.Context(), "G", w.Number, factory.Done, "", pollTime); err != nil {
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

func TestRetryTicketWrites_TriesAWriteJiraKeepsRefusingEachRoundAtFirstAndThenHourlyUntilItIsTaken(t *testing.T) {
	// Given G-1 from ABC-7 with a pending in progress write, which Jira refuses with a 403 for 30 tries
	s := sqlitetest.Open(t)
	w := jiraWorkItem(t, s)
	if _, err := s.AddTicketStateWrite(t.Context(), "G", w.Number, factory.InProgress, "build", pollTime); err != nil {
		t.Fatal(err)
	}
	forbidden := &jira.StatusError{Method: http.MethodPost, Path: "/rest/api/3/issue/ABC-7/transitions", Code: 403}
	api := &jiratest.API{}
	api.Put("ABC-7", "alice")
	for range 30 {
		api.AnswerNext(jiratest.Answer{Err: forbidden})
	}
	tracker := jira.NewTracker(api, "https://example.atlassian.net").WithStatuses(abcStatuses)
	// retryFor retries each minute from minute from until minute to and answers how many tries reached Jira.
	retryFor := func(from, to int) int {
		t.Helper()
		before := len(api.Posted())
		for minute := from; minute < to; minute++ {
			if err := workitem.RetryTicketWrites(t.Context(), tracker, tracker, s, slog.New(slog.DiscardHandler),
				jira.TrackerName, clockAt(pollTime.Add(time.Duration(minute)*time.Minute))); err != nil {
				t.Fatal(err)
			}
		}
		return len(api.Posted()) - before
	}

	// When retrying each minute for five minutes, for five hours, for ten hours, and for two days
	first, backingOff, late := retryFor(0, 5), retryFor(5, 300), retryFor(300, 900)
	retryFor(900, 3780)

	// Then each of the first five tries it, the ten hours try it ten times, and it is taken once Jira allows it
	if first != 5 || backingOff > 11 || late != 10 {
		t.Errorf("tries = %d, %d and %d, want 5, at most 11 and 10", first, backingOff, late)
	}
	if got := api.Category("ABC-7"); got != "indeterminate" {
		t.Errorf("ABC-7 in category %q, want indeterminate", got)
	}
}

// stuckJira is a Jira that answers no move of ABC-7 until the call is ended, telling stuck once one began.
type stuckJira struct {
	*jiratest.API
	stuck chan struct{}
}

func (j *stuckJira) Transition(ctx context.Context, key, id string) error {
	if key != "ABC-7" {
		return j.API.Transition(ctx, key, id)
	}
	close(j.stuck)
	<-ctx.Done()
	return ctx.Err()
}

func TestRun_AdmitsATicketWhileTheRetryOfAnothersWriteHangs(t *testing.T) {
	// Given G-1 from ABC-7 with a pending in progress write, a Jira that never answers its move, and a new ABC-8
	// labelled factory:g and ready by alice
	s := sqlitetest.Open(t)
	w := jiraWorkItem(t, s)
	if _, err := s.AddTicketStateWrite(t.Context(), "G", w.Number, factory.InProgress, "build", pollTime); err != nil {
		t.Fatal(err)
	}
	api := &stuckJira{API: &jiratest.API{}, stuck: make(chan struct{})}
	api.Put("ABC-7", "alice")
	p := jiraPoller(api.API, s, &bytes.Buffer{})
	p.Tracker = jira.NewTracker(api, "https://example.atlassian.net").WithStatuses(abcStatuses)
	p.Interval = 10 * time.Millisecond
	created := make(chan string, 1)
	p.Created = func(workItem string) { created <- workItem }
	ctx, stop := context.WithCancel(t.Context())
	ran := make(chan struct{})
	go func() { defer close(ran); p.Run(ctx) }()
	<-api.stuck

	// When ABC-8 is labelled while the move of ABC-7 hangs
	api.Put("ABC-8", "alice", "factory:g", "ready")

	// Then ABC-8 is admitted as G-2
	select {
	case got := <-created:
		if got != "G-2" {
			t.Errorf("created %s, want G-2", got)
		}
	case <-time.After(20 * time.Second):
		t.Error("ABC-8 was not admitted while the move of ABC-7 hung")
	}
	stop()
	<-ran
}

// fullStore is a store that can keep no state write.
type fullStore struct{ *sqlite.Store }

func (fullStore) AddTicketStateWrite(context.Context, string, int, factory.State, string, time.Time) (factory.TicketWrite, error) {
	return factory.TicketWrite{}, errors.New("disk full")
}

func TestSetTicketState_SendsNoMoveOfAJiraTicketThatCouldNotBeKept(t *testing.T) {
	// Given G-1 from ABC-7 and a store that can keep no write
	s := sqlitetest.Open(t)
	w := jiraWorkItem(t, s)
	api := &jiratest.API{}
	api.Put("ABC-7", "alice")
	var logs bytes.Buffer

	// When setting its ticket done
	workitem.SetTicketState(t.Context(), jira.NewTracker(api, "https://example.atlassian.net").WithStatuses(abcStatuses), fullStore{s},
		slog.New(slog.NewTextHandler(&logs, nil)), w, ticket.StateChange{State: factory.Done}, pollTime)

	// Then Jira got no move, and the failure is logged
	if got := api.Posted(); len(got) != 0 {
		t.Errorf("transition POSTs = %v, want none", got)
	}
	if !strings.Contains(logs.String(), "disk full") {
		t.Errorf("log %q names no failure", logs.String())
	}
}

func TestSetTicketState_KeepsAJiraTicketsMoveWithoutCallingJira(t *testing.T) {
	// Given G-1 from ABC-7
	s := sqlitetest.Open(t)
	w := jiraWorkItem(t, s)
	api := &jiratest.API{}
	api.Put("ABC-7", "alice")

	// When setting its ticket in progress
	workitem.SetTicketState(t.Context(), jira.NewTracker(api, "https://example.atlassian.net").WithStatuses(abcStatuses), s,
		slog.New(slog.DiscardHandler), w, ticket.StateChange{State: factory.InProgress, To: "build"}, pollTime)

	// Then Jira got no move, and the move is pending
	if got := api.Posted(); len(got) != 0 {
		t.Errorf("transition POSTs = %v, want none", got)
	}
	if diff := cmp.Diff([]string{"ABC-7 in_progress"}, pendingJiraWrites(t, s)); diff != "" {
		t.Errorf("pending writes (-want +got):\n%s", diff)
	}
}

// slowJira is a Jira that fails each write ten minutes after it began, by its own clock.
type slowJira struct {
	now   time.Time
	tries int
}

func (j *slowJira) fail() error {
	j.tries++
	j.now = j.now.Add(10 * time.Minute)
	return errors.New("timed out")
}

func (j *slowJira) SetState(context.Context, string, ticket.StateChange) error { return j.fail() }

func (j *slowJira) PostComment(context.Context, string, string) (string, error) { return "", j.fail() }

func (j *slowJira) OwnComment(context.Context, string, string) (string, error) { return "", nil }

func TestRetryTicketWrites_WaitsFromWhenASlowTryFailedNotFromWhenItBegan(t *testing.T) {
	for _, c := range []struct {
		name string
		keep func(*sqlite.Store, factory.WorkItem) (factory.TicketWrite, error)
	}{
		{"a move", func(s *sqlite.Store, w factory.WorkItem) (factory.TicketWrite, error) {
			return s.AddTicketStateWrite(t.Context(), w.Letter, w.Number, factory.InProgress, "build", pollTime)
		}},
		{"a comment", func(s *sqlite.Store, w factory.WorkItem) (factory.TicketWrite, error) {
			return s.AddTicketCommentWrite(t.Context(), w.Letter, w.Number, prLink, prComment, pollTime)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Given a pending write that failed four times, so that it waits two minutes after the fifth failure
			s := sqlitetest.Open(t)
			w := jiraWorkItem(t, s)
			kept, err := c.keep(s, w)
			if err != nil {
				t.Fatal(err)
			}
			for range 4 {
				if err := s.SetTicketWriteOutcome(t.Context(), kept.ID, factory.WritePending, "503", pollTime); err != nil {
					t.Fatal(err)
				}
			}
			api := &slowJira{now: pollTime}
			retry := func() {
				t.Helper()
				if err := workitem.RetryTicketWrites(t.Context(), api, api, s, slog.New(slog.DiscardHandler),
					jira.TrackerName, func() time.Time { return api.now }); err != nil {
					t.Fatal(err)
				}
			}

			// When a try fails after ten minutes, and retries run one and two minutes after that
			retry()
			api.now = api.now.Add(time.Minute)
			retry()
			early := api.tries
			api.now = api.now.Add(time.Minute)
			retry()

			// Then only the later retry tries the write again
			if early != 1 || api.tries != 2 {
				t.Errorf("tries = %d after a minute and %d after two, want 1 and 2", early, api.tries)
			}
		})
	}
}

func TestRetryTicketWrites_GivesUpAMoveTheWorkflowDoesNotOfferWithOneWarningAndGoesOn(t *testing.T) {
	// Given G-1 from ABC-7 with a pending write for review, whose In Review its workflow does not offer, then for done
	s := sqlitetest.Open(t)
	w := jiraWorkItem(t, s)
	if _, err := s.AddTicketStateWrite(t.Context(), "G", w.Number, factory.InProgress, "review", pollTime); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddTicketStateWrite(t.Context(), "G", w.Number, factory.Done, "", pollTime); err != nil {
		t.Fatal(err)
	}
	api := &jiratest.API{}
	api.Put("ABC-7", "alice")
	tracker := jira.NewTracker(api, "https://example.atlassian.net").WithStatuses(abcStatuses)
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))

	// When retrying the pending writes twice
	for range 2 {
		if err := workitem.RetryTicketWrites(t.Context(), tracker, tracker, s, log, jira.TrackerName,
			clockAt(pollTime)); err != nil {
			t.Fatal(err)
		}
	}

	// Then one warning names ABC-7, In Review and the statuses offered, ABC-7 went on to Done, and nothing is pending
	warnings := strings.Count(logs.String(), "level=WARN")
	if warnings != 1 {
		t.Errorf("log %q has %d warnings, want 1", logs.String(), warnings)
	}
	for _, want := range []string{"ticket=ABC-7", `wanted="In Review"`, `offered="[In Progress Done]"`} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("log %q does not hold %s", logs.String(), want)
		}
	}
	if diff := cmp.Diff([]string{"ABC-7 31"}, api.Posted()); diff != "" {
		t.Errorf("transition POSTs (-want +got):\n%s", diff)
	}
	if got := pendingJiraWrites(t, s); len(got) != 0 {
		t.Errorf("pending writes = %v, want none", got)
	}
}

func TestPollOnce_AdmitsNoFinishedTicketLeftOutsideDoneWithItsStartLabels(t *testing.T) {
	// Given ABC-7, labelled factory:g and ready by alice, admitted as G-1, which then ended while ABC-7 went to Ready for
	// QA, a status outside Jira's done category, keeping its labels
	api := &jiratest.API{}
	api.Put("ABC-7", "alice", "factory:g", "ready")
	s := sqlitetest.Open(t)
	p := jiraPoller(api, s, &bytes.Buffer{})
	pollOnce(t, p)
	entry, err := factory.NewEntry(factory.KindDone, factory.MessageData{Text: "Ended."}, pollTime)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := s.EndWorkItem(t.Context(), "G", 1, entry, factory.Finish{Summary: "Ended.", Next: factory.End},
		pollTime, nil); err != nil {
		t.Fatal(err)
	}
	api.SetWorkflow([]jira.Transition{
		{ID: "51", To: jira.Status{Name: "Ready for QA", StatusCategory: jira.StatusCategory{Key: "indeterminate"}}},
	})
	if err := api.Transition(t.Context(), "ABC-7", "51"); err != nil {
		t.Fatal(err)
	}

	// When polling again
	pollOnce(t, p)

	// Then G-1 is still the only work item
	items, err := s.ListWorkItems(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Errorf("work items = %+v, want only G-1", items)
	}
}
