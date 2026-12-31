package httpapi_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/ticket"
	"github.com/schematicx/schematicx/internal/workitem"
)

// namedEvent is one event of a server-sent event stream: its name and its data.
type namedEvent struct {
	Name, Data string
}

// nextNamed returns the next event of s, or false when the body ended.
func (s eventStream) nextNamed() (namedEvent, bool) {
	s.t.Helper()
	var e namedEvent
	for s.scanner.Scan() {
		line := s.scanner.Text()
		if line == "" {
			if e != (namedEvent{}) {
				return e, true
			}
			continue
		}
		if name, ok := strings.CutPrefix(line, "event: "); ok {
			e.Name = name
		}
		if data, ok := strings.CutPrefix(line, "data: "); ok {
			e.Data = data
		}
	}
	if err := s.scanner.Err(); err != nil {
		s.t.Fatalf("read event stream: %v", err)
	}
	return namedEvent{}, false
}

// nextSnapshot returns the next work-items event's snapshot, skipping pings, and fails t when the body ends first.
func (s eventStream) nextSnapshot() workItemsResponse {
	s.t.Helper()
	for {
		e, ok := s.nextNamed()
		if !ok {
			s.t.Fatal("the stream ended before a work-items event")
		}
		if e.Name == "work-items" {
			return decodeWorkItems(s.t, e.Data)
		}
	}
}

func insertGizmoAndSprocketItems(t *testing.T, f fixture) {
	t.Helper()
	older := start.Add(-10 * time.Minute)
	newer := start.Add(-5 * time.Minute)
	insertWorkItem(t, f.store, factory.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: 7, Author: "octocat", CreatedAt: older.Add(-time.Hour),
		}, factory.InProgress),
		Title: "Older", Body: "b",
		Station: "implement", CreatedAt: older,
	})
	insertWorkItem(t, f.store, factory.WorkItem{
		Factory: "sprocket", Letter: "S", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: 8, Author: "octocat", CreatedAt: newer.Add(-time.Hour),
		}, factory.InProgress),
		Title: "Newer", Body: "b",
		Station: "review", CreatedAt: newer,
	})
}

func TestWorkItemsStream_SendsTheListsBodyAsAWorkItemsEventOnConnect(t *testing.T) {
	t.Parallel()

	// Given a session and stored work items of factories gizmo and sprocket
	f := newServer(t)
	insertGizmoAndSprocketItems(t, f)

	// When opening the work items stream and reading its first event
	code, contentType, stream := openEvents(t, f, "/api/work-items/stream")
	first, ok := stream.nextNamed()

	// Then it is an event-stream whose first event is work-items with GET /api/work-items's body as its data
	if code != http.StatusOK || contentType != "text/event-stream" {
		t.Fatalf("GET /api/work-items/stream = %d %q, want 200 text/event-stream", code, contentType)
	}
	if !ok || first.Name != "work-items" {
		t.Fatalf("first event = %+v (ok %v), want a work-items event", first, ok)
	}
	_, list := getWorkItems(t, f)
	if diff := cmp.Diff(decodeWorkItems(t, list), decodeWorkItems(t, first.Data)); diff != "" {
		t.Errorf("snapshot (-list +stream):\n%s", diff)
	}
}

func TestWorkItemsStream_SendsANewSnapshotWithinASecondOfAMoveToTheNextStation(t *testing.T) {
	t.Parallel()

	// Given G-1 at implement of a factory implement → review → end, its run held by its claude, and a stream open on it
	f := newServer(t)
	eng, gate := newStreamEngineOf(t, f,
		factory.Station{
			Name: "implement", StartsOn: factory.StartsOn{Label: "ready"}, Next: factory.Next{Station: "review"},
			Prompt: "Build it.",
		},
		factory.Station{Name: "review", Next: factory.Next{Station: factory.End}, Prompt: "Review it."},
	)
	movedAt := make(chan time.Time, 1)
	all, unsubscribe := f.events.SubscribeAll()
	t.Cleanup(unsubscribe)
	go func() {
		for e := range all {
			if e.Moved != nil {
				movedAt <- time.Now()
				return
			}
		}
	}()
	ran := make(chan error, 1)
	go func() { ran <- eng.RunOnce(t.Context()) }()
	ranErr := sync.OnceValue(func() error { return <-ran })
	t.Cleanup(func() {
		openGate(t, gate)
		_ = ranErr()
	})
	_, _, stream := openEvents(t, f, "/api/work-items/stream")
	if got := stream.nextSnapshot().Items[0].Station; got != "implement" {
		t.Fatalf("station on connect = %q, want implement", got)
	}

	// When the run at implement ends and moves G-1 to review
	openGate(t, gate)

	// Then a snapshot showing G-1 at review arrives within a second of the move's event
	for {
		snapshot := stream.nextSnapshot()
		if snapshot.Items[0].Station == "review" {
			break
		}
	}
	if took := time.Since(<-movedAt); took > time.Second {
		t.Errorf("snapshot at review came %v after the move, want within 1s", took)
	}
}

func TestWorkItemsStream_AnswersUnauthorizedWithoutAnEventStreamWithoutASession(t *testing.T) {
	t.Parallel()

	// Given a server without a session for the caller
	f := newServer(t)

	// When opening the work items stream without a cookie
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, f.server.URL+"/api/work-items/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := f.server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	// Then it answers 401 with no event-stream content type
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("GET /api/work-items/stream without a session = %d, want 401", resp.StatusCode)
	}
	if got := resp.Header.Get("Content-Type"); got == "text/event-stream" {
		t.Errorf("content type = %q, want no event stream", got)
	}
}

func TestWorkItemsStream_KeepsOnlyTheNamedFactorysItems(t *testing.T) {
	t.Parallel()

	// Given a session and stored work items of factories gizmo and sprocket
	f := newServer(t)
	insertGizmoAndSprocketItems(t, f)

	// When opening the work items stream of factory sprocket
	_, _, stream := openEvents(t, f, "/api/work-items/stream?factory=sprocket")
	snapshot := stream.nextSnapshot()

	// Then the snapshot holds only sprocket's work item
	var got []string
	for _, item := range snapshot.Items {
		got = append(got, item.ID)
	}
	if diff := cmp.Diff([]string{"S-1"}, got); diff != "" {
		t.Errorf("item ids (-want +got):\n%s", diff)
	}
}

func TestWorkItemsStream_SendsTheFilteredListsBodyForAFactory(t *testing.T) {
	t.Parallel()

	// Given a session and stored work items of factories gizmo and sprocket
	f := newServer(t)
	insertGizmoAndSprocketItems(t, f)

	// When opening the work items stream of factory sprocket and getting the list of factory sprocket
	_, _, stream := openEvents(t, f, "/api/work-items/stream?factory=sprocket")
	snapshot := stream.nextSnapshot()
	_, list := getWorkItemsAt(t, f, "/api/work-items?factory=sprocket")

	// Then both hold the same snapshot
	if diff := cmp.Diff(decodeWorkItems(t, list), snapshot); diff != "" {
		t.Errorf("snapshot (-list +stream):\n%s", diff)
	}
}

func TestWorkItemsStream_SendsPingsWhileIdle(t *testing.T) {
	t.Parallel()

	// Given a session on a server whose work items stream pings after 20ms of quiet
	f := newServerPinging(t, testWorkItems, 20*time.Millisecond)

	// When opening the work items stream and reading the three events after the snapshot, with nothing changing
	_, _, stream := openEvents(t, f, "/api/work-items/stream")
	stream.nextSnapshot()
	var got []namedEvent
	for range 3 {
		e, ok := stream.nextNamed()
		if !ok {
			t.Fatal("the stream ended while idle")
		}
		got = append(got, e)
	}

	// Then each is a ping with the data {}
	ping := namedEvent{Name: "ping", Data: "{}"}
	if diff := cmp.Diff([]namedEvent{ping, ping, ping}, got); diff != "" {
		t.Errorf("idle events (-want +got):\n%s", diff)
	}
}

// labelledIssues lists one open issue, #7 labelled factory:gizmo and ready by octocat, on every repo and label.
type labelledIssues struct{}

func (labelledIssues) Started(_ context.Context, repo, _ string) ([]factory.Ticket, error) {
	tk := *github.Ticket(repo, github.Issue{
		Number: 7, Title: "Label the button", Body: "b", State: "open", Author: "octocat",
		CreatedAt: start.Add(-time.Hour),
	}, factory.ToDo)
	tk.Labels = []string{"factory:gizmo", "ready"}
	return []factory.Ticket{tk}, nil
}

func (labelledIssues) Read(context.Context, string) (factory.Ticket, error) {
	return factory.Ticket{}, ticket.ErrUnsupported
}

func (labelledIssues) StartedBy(context.Context, string) (map[string]string, error) {
	return map[string]string{"factory:gizmo": "octocat", "ready": "octocat"}, nil
}

func (labelledIssues) SetState(context.Context, string, ticket.StateChange) error {
	return ticket.ErrUnsupported
}

type trustEveryone struct{}

func (trustEveryone) MayStart(string) bool { return true }

func TestWorkItemsStream_SendsASnapshotWithinASecondOfThePollerAdmittingAnIssue(t *testing.T) {
	t.Parallel()

	// Given a stream open on no work items, and a poller wired to the events that sees issue #7 labelled for gizmo
	f := newServer(t)
	createdAt := make(chan time.Time, 1)
	poller := &workitem.Poller{
		Tracker: labelledIssues{}, Trust: trustEveryone{}, Store: f.store, Repos: []string{"acme/widgets"},
		Definition: definition.Fixed(factory.Definition{Factories: []factory.Factory{{
			Key: "gizmo", Letter: "G", Stations: []factory.Station{{
				Name: "implement", StartsOn: factory.StartsOn{Label: "ready"}, Next: factory.Next{Station: factory.End},
			}},
		}}}),
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: f.clock.now,
		Created: func(workItem string) {
			createdAt <- time.Now()
			f.events.Changed(workItem)
		},
	}
	_, _, stream := openEvents(t, f, "/api/work-items/stream")
	if got := stream.nextSnapshot().Items; len(got) != 0 {
		t.Fatalf("items on connect = %+v, want none", got)
	}

	// When the poller admits the issue as G-1
	if err := poller.PollOnce(t.Context()); err != nil {
		t.Fatalf("PollOnce: %v", err)
	}

	// Then the next snapshot holds G-1, within a second of its creation
	snapshot := stream.nextSnapshot()
	if took := time.Since(<-createdAt); took > time.Second {
		t.Errorf("snapshot came %v after G-1 was created, want within 1s", took)
	}
	var got []string
	for _, item := range snapshot.Items {
		got = append(got, item.ID)
	}
	if diff := cmp.Diff([]string{"G-1"}, got); diff != "" {
		t.Errorf("item ids (-want +got):\n%s", diff)
	}
}

func TestWorkItemsStream_SendsASnapshotShowingTheRecordedPRWithinASecond(t *testing.T) {
	t.Parallel()

	// Given G-1 with a running run and no PR, and a stream open on it
	f := newServer(t)
	insertWorkItem(t, f.store, factory.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: 7, Author: "octocat", CreatedAt: start.Add(-time.Hour),
		}, factory.InProgress),
		Title: "Label the button", Body: "b",
		Station: "implement", CreatedAt: start,
	})
	runID := startActivityRun(t, f, "G", start)
	_, _, stream := openEvents(t, f, "/api/work-items/stream")
	if got := stream.nextSnapshot().Items[0].PullRequests; len(got) != 0 {
		t.Fatalf("pull requests on connect = %+v, want none", got)
	}

	// When PR #12 is recorded on G-1 and the change is told
	if err := f.store.SetPullRequest(t.Context(), runID, 12, "https://github.com/acme/widgets/pull/12"); err != nil {
		t.Fatalf("set PR: %v", err)
	}
	changed := time.Now()
	f.events.Changed("G-1")

	// Then the next snapshot shows PR #12 on G-1, within a second
	snapshot := stream.nextSnapshot()
	if took := time.Since(changed); took > time.Second {
		t.Errorf("snapshot came %v after the PR was recorded, want within 1s", took)
	}
	var got []int
	for _, pr := range snapshot.Items[0].PullRequests {
		got = append(got, pr.Number)
	}
	if diff := cmp.Diff([]int{12}, got); diff != "" {
		t.Errorf("G-1's PR numbers (-want +got):\n%s", diff)
	}
}

func TestWorkItemEvents_NeitherEndsNorSendsAnythingOnAChangeOutsideTheRun(t *testing.T) {
	t.Parallel()

	// Given G-1 without a run, and its events stream open
	f := newServer(t)
	insertWorkItem(t, f.store, factory.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: 7, Author: "octocat", CreatedAt: start.Add(-time.Hour),
		}, factory.InProgress),
		Title: "Label the button", Body: "b",
		Station: "implement", CreatedAt: start,
	})
	_, _, stream := openEvents(t, f, "/api/work-items/G-1/events")

	// When G-1 changes outside its run, and then its run publishes a waiting status
	f.events.Changed("G-1")
	f.events.Publish(engine.Event{WorkItem: "G-1", Seq: 1000, Status: factory.RunWaiting})

	// Then the stream's first event is that waiting status
	got, ok := stream.next()
	if !ok {
		t.Fatal("the stream ended, want it open")
	}
	if diff := cmp.Diff(streamEvent{Type: "status", Seq: 1000, Status: "waiting"}, got); diff != "" {
		t.Errorf("first event (-want +got):\n%s", diff)
	}
}

func (labelledIssues) Newest(context.Context, string) (string, error) { return "", nil }

func (labelledIssues) CreateSubTask(context.Context, string, ticket.NewSubTask) (factory.Ticket, error) {
	return factory.Ticket{}, ticket.ErrUnsupported
}

func (labelledIssues) SubTasks(context.Context, string) ([]factory.Ticket, error) { return nil, nil }

func (labelledIssues) Blockers(context.Context, string) ([]factory.Ticket, error) { return nil, nil }

func (labelledIssues) LinkSubTask(context.Context, string, string, []string) error { return nil }

func (labelledIssues) AddLabel(context.Context, string, string) error { return ticket.ErrUnsupported }

func (labelledIssues) List(context.Context, string, ticket.ListQuery) ([]factory.Ticket, error) {
	return nil, ticket.ErrUnsupported
}

func (labelledIssues) Comment(context.Context, string, string) error { return nil }
