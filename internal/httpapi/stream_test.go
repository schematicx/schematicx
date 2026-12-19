package httpapi_test

import (
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/run"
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
	insertWorkItem(t, f.store, workitem.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets", Issue: 7, Title: "Older", Body: "b", Author: "octocat",
		IssueCreatedAt: older.Add(-time.Hour), Station: "implement", CreatedAt: older,
	})
	insertWorkItem(t, f.store, workitem.WorkItem{
		Factory: "sprocket", Letter: "S", Repo: "acme/widgets", Issue: 8, Title: "Newer", Body: "b", Author: "octocat",
		IssueCreatedAt: newer.Add(-time.Hour), Station: "review", CreatedAt: newer,
	})
}

func TestWorkItemsStream_SendsTheListsBodyAsAWorkItemsEventOnConnect(t *testing.T) {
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
	// Given G-1 at implement of a factory implement → review → end, its run held by its claude, and a stream open on it
	f := newServer(t)
	runner, gate := newStreamRunnerOf(t, f,
		definition.Station{
			Name: "implement", StartsOn: definition.StartsOn{Label: "ready"}, Next: definition.Next{Station: "review"},
			Prompt: "Build it.",
		},
		definition.Station{Name: "review", Next: definition.Next{Station: run.End}, Prompt: "Review it."},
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
	go func() { ran <- runner.RunOnce(t.Context()) }()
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

func TestWorkItemsStream_SendsPingsWhileIdle(t *testing.T) {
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
