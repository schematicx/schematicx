package httpapi_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/engine/fakeclaude"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
)

// streamEvent mirrors WorkItemEventWire in web/src/types.ts, with the entry left as a JSON object.
type streamEvent struct {
	Type    string         `json:"type"`
	Seq     int64          `json:"seq"`
	Entry   map[string]any `json:"entry,omitempty"`
	Status  string         `json:"status,omitempty"`
	Station string         `json:"station,omitempty"`
	Number  *int           `json:"number,omitempty"`
	Agent   *parentWire    `json:"agent,omitempty"`
}

// eventStream reads the unnamed events of a server-sent event stream.
type eventStream struct {
	t       *testing.T
	scanner *bufio.Scanner
}

// next returns the next event, or false when the body ended.
func (s eventStream) next() (streamEvent, bool) {
	s.t.Helper()
	for s.scanner.Scan() {
		data, ok := strings.CutPrefix(s.scanner.Text(), "data: ")
		if !ok {
			continue
		}
		dec := json.NewDecoder(strings.NewReader(data))
		dec.DisallowUnknownFields()
		var e streamEvent
		if err := dec.Decode(&e); err != nil {
			s.t.Fatalf("decode event %q: %v", data, err)
		}
		return e, true
	}
	if err := s.scanner.Err(); err != nil {
		s.t.Fatalf("read event stream: %v", err)
	}
	return streamEvent{}, false
}

// rest returns the events up to the end of the body.
func (s eventStream) rest() []streamEvent {
	s.t.Helper()
	var events []streamEvent
	for {
		e, ok := s.next()
		if !ok {
			return events
		}
		events = append(events, e)
	}
}

func openEvents(t *testing.T, f fixture, path string) (status int, contentType string, stream eventStream) {
	t.Helper()
	ctx, cancel := streamContext(t)
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.server.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	cookie := sessionCookie(t, f.server)
	req.AddCookie(&http.Cookie{Name: cookie.Name, Value: cookie.Value})
	resp, err := f.server.Client().Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp.StatusCode, resp.Header.Get("Content-Type"), eventStream{t: t, scanner: bufio.NewScanner(resp.Body)}
}

// streamContext ends shortly before t's deadline, or with t when go test runs without -timeout.
func streamContext(t *testing.T) (context.Context, context.CancelFunc) {
	deadline, ok := t.Deadline()
	if !ok {
		return context.WithCancel(t.Context())
	}
	// A fixed read deadline fails on a loaded machine; the margin lets the test report a hang before the binary panics.
	margin := min(time.Minute, time.Until(deadline)/10)
	return context.WithDeadline(t.Context(), deadline.Add(-margin))
}

// newStreamRunner stores G-1 at station implement of factory gizmo, whose implement leads to end, and returns f's
// runner, set up for it on a fresh clone, with a claude that waits for the file gate, calls finish and then prints the
// recorded successful stream one line every 50ms.
func newStreamRunner(t *testing.T, f fixture) (runner *engine.Engine, gate string) {
	t.Helper()
	return newStreamRunnerOf(t, f, factory.Station{
		Name: "implement", StartsOn: factory.StartsOn{Label: "ready"}, Next: factory.Next{Station: factory.End},
		Prompt: "Build it.",
	})
}

// newStreamRunnerOf is newStreamRunner with stations as gizmo's stations, the first being implement.
func newStreamRunnerOf(t *testing.T, f fixture, stations ...factory.Station) (runner *engine.Engine, gate string) {
	t.Helper()
	clone, origin := t.TempDir(), t.TempDir()
	for _, args := range [][]string{
		{"-C", origin, "init", "--quiet", "--bare", "--initial-branch=main"},
		{"-C", clone, "init", "--quiet", "--initial-branch=main"},
		{"-C", clone, "-c", "user.name=test", "-c", "user.email=test", "commit", "--quiet", "--allow-empty", "-m", "init"},
		{"-C", clone, "remote", "add", "origin", origin},
		{"-C", clone, "push", "--quiet", "origin", "main"},
	} {
		if out, err := exec.CommandContext(t.Context(), "git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	insertWorkItem(t, f.store, factory.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: 7, Author: "octocat", CreatedAt: start.Add(-time.Hour),
		}, factory.InProgress),
		Title:   "Label the button",
		Body:    "The save button has no label.",
		Station: "implement", CreatedAt: start,
	})
	stream, err := filepath.Abs(filepath.Join("..", "engine", "testdata", "success.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	gate = filepath.Join(t.TempDir(), "gate")
	script := "#!/bin/sh\n" + fakeclaude.Header(t) + "while [ ! -e '" + gate + "' ]; do sleep 0.01; done\nfinish_ok\n" +
		"while IFS= read -r line; do printf '%s\\n' \"$line\"; sleep 0.05; done < '" + stream + "'\n"
	runner = f.runner
	runner.ClaudeCommand = filepath.Join(t.TempDir(), "claude")
	fakeclaude.WriteExecutable(t, runner.ClaudeCommand, script)
	runner.Definition = definition.Fixed(factory.Definition{Factories: []factory.Factory{{
		Key: "gizmo", Letter: "G", Stations: stations,
	}}})
	runner.Repos = []config.Repo{{Path: clone, GitHub: "acme/widgets"}}
	runner.Home = t.TempDir()
	runner.Now = time.Now
	return runner, gate
}

func openGate(t *testing.T, gate string) {
	t.Helper()
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

type kindAndStatus struct {
	Type, Kind, Status, Station string
	Number                      int
}

func kindsOf(events []streamEvent) []kindAndStatus {
	got := make([]kindAndStatus, 0, len(events))
	for _, e := range events {
		kind, _ := e.Entry["kind"].(string)
		var number int
		if e.Number != nil {
			number = *e.Number
		}
		got = append(got, kindAndStatus{Type: e.Type, Kind: kind, Status: e.Status, Station: e.Station, Number: number})
	}
	return got
}

var doneRunEvents = []kindAndStatus{
	{Type: "entry", Kind: factory.KindIssue},
	{Type: "entry", Kind: factory.KindMessage},
	{Type: "entry", Kind: factory.KindDone},
	{Type: "status", Status: "done"},
}

func assertIncreasingSeq(t *testing.T, events []streamEvent) {
	t.Helper()
	for i := 1; i < len(events); i++ {
		if events[i].Seq <= events[i-1].Seq {
			t.Errorf("event %d seq %d after seq %d, want strictly increasing", i, events[i].Seq, events[i-1].Seq)
		}
	}
}

func TestWorkItemEvents_StreamsTheRunsEntriesThenItsDoneStatusAndEnds(t *testing.T) {
	t.Parallel()

	// Given G-1 whose run is going, held by its claude before printing anything
	f := newServer(t)
	runner, gate := newStreamRunner(t, f)
	ran := make(chan error, 1)
	go func() { ran <- runner.RunOnce(t.Context()) }()
	ranErr := sync.OnceValue(func() error { return <-ran })
	t.Cleanup(func() {
		openGate(t, gate)
		_ = ranErr()
	})

	// When opening G-1's event stream, reading its first event, then letting claude print slowly to the end
	status, contentType, stream := openEvents(t, f, "/api/work-items/G-1/events")
	first, ok := stream.next()
	if !ok {
		t.Fatal("the stream ended before its first event")
	}
	openGate(t, gate)
	events := append([]streamEvent{first}, stream.rest()...)

	// Then it answers an event stream of the issue, message and done entries with increasing seq, the done status,
	// and then the end of the body
	if status != http.StatusOK || contentType != "text/event-stream" {
		t.Errorf("GET events = %d %q, want 200 text/event-stream", status, contentType)
	}
	if diff := cmp.Diff(doneRunEvents, kindsOf(events)); diff != "" {
		t.Errorf("events (-want +got):\n%s", diff)
	}
	assertIncreasingSeq(t, events)
	if err := ranErr(); err != nil {
		t.Errorf("RunOnce: %v", err)
	}
}

func TestWorkItemEvents_StreamsAMoveBetweenTheDoneEntryAndTheNextStationsRunAndEndsAtEnd(t *testing.T) {
	t.Parallel()

	// Given G-1 at implement of a factory implement → review → end, its run held by its claude before printing
	f := newServer(t)
	runner, gate := newStreamRunnerOf(t, f,
		factory.Station{
			Name: "implement", StartsOn: factory.StartsOn{Label: "ready"}, Next: factory.Next{Station: "review"},
			Prompt: "Build it.",
		},
		factory.Station{Name: "review", Next: factory.Next{Station: factory.End}, Prompt: "Review it."},
	)
	ran := make(chan error, 1)
	go func() { ran <- runner.RunOnce(t.Context()) }()
	ranErr := sync.OnceValue(func() error { return <-ran })
	t.Cleanup(func() {
		openGate(t, gate)
		_ = ranErr()
	})

	// When opening G-1's event stream, reading its first event, then letting both stations' claudes run to the end
	_, _, stream := openEvents(t, f, "/api/work-items/G-1/events")
	first, ok := stream.next()
	if !ok {
		t.Fatal("the stream ended before its first event")
	}
	openGate(t, gate)
	events := append([]streamEvent{first}, stream.rest()...)

	// Then implement's entries come first, then the move to review's agent 1, the stream staying open for review's
	// entries, its handoff after its issue, and it ends after the done status at end, all in increasing seq
	want := []kindAndStatus{
		{Type: "entry", Kind: factory.KindIssue},
		{Type: "entry", Kind: factory.KindMessage},
		{Type: "entry", Kind: factory.KindDone},
		{Type: "moved", Station: "review", Number: 1},
		{Type: "entry", Kind: factory.KindIssue},
		{Type: "entry", Kind: factory.KindHandoff},
		{Type: "entry", Kind: factory.KindMessage},
		{Type: "entry", Kind: factory.KindDone},
		{Type: "status", Status: "done"},
	}
	if diff := cmp.Diff(want, kindsOf(events)); diff != "" {
		t.Errorf("events (-want +got):\n%s", diff)
	}
	assertIncreasingSeq(t, events)
	if err := ranErr(); err != nil {
		t.Errorf("RunOnce: %v", err)
	}
}

func TestWorkItemEvents_ReplaysAnEndedRunsEntriesAndStatusThenEnds(t *testing.T) {
	t.Parallel()

	// Given G-1 whose run has ended done
	f := newServer(t)
	runner, gate := newStreamRunner(t, f)
	openGate(t, gate)
	if err := runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// When opening G-1's event stream and reading it to its end
	_, _, stream := openEvents(t, f, "/api/work-items/G-1/events")
	events := stream.rest()

	// Then it holds the stored entries as GET /api/work-items/G-1 shows them, then the done status at the item's seq
	if diff := cmp.Diff(doneRunEvents, kindsOf(events)); diff != "" {
		t.Fatalf("events (-want +got):\n%s", diff)
	}
	_, body := getAuthed(t, f, "/api/work-items/G-1")
	detail := decodeDetail(t, body)
	entries := make([]map[string]any, 0, len(events))
	for _, e := range events[:len(events)-1] {
		entries = append(entries, e.Entry)
	}
	if diff := cmp.Diff(detail.Run.Entries, entries); diff != "" {
		t.Errorf("entries (-GET +events):\n%s", diff)
	}
	if last := events[len(events)-1]; last.Seq != detail.Seq {
		t.Errorf("status seq = %d, want the item's seq %d", last.Seq, detail.Seq)
	}
	assertIncreasingSeq(t, events)
}

func TestWorkItemEvents_AnswersNotFoundForAnUnknownWorkItem(t *testing.T) {
	t.Parallel()

	// Given a server without work items
	f := newServer(t)

	// When opening the event stream of G-999
	code, _ := getAuthed(t, f, "/api/work-items/G-999/events")

	// Then it answers 404
	if code != http.StatusNotFound {
		t.Errorf("GET /api/work-items/G-999/events = %d, want 404", code)
	}
}

func TestWorkItemEvents_AnswersUnauthorizedWithoutASession(t *testing.T) {
	t.Parallel()

	// Given a server without a session for the caller
	f := newServer(t)

	// When opening the event stream of G-1 without a cookie
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, f.server.URL+"/api/work-items/G-1/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := f.server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	// Then it answers 401
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("GET events without a session = %d, want 401", resp.StatusCode)
	}
}

// publishEntry stores e on run runID and publishes it to G-1's stream, as the runner does.
func publishEntry(t *testing.T, f fixture, runID int64, e factory.Entry) {
	t.Helper()
	seq, err := f.store.AddRunEntry(t.Context(), runID, e)
	if err != nil {
		t.Fatalf("add %s entry: %v", e.Kind, err)
	}
	e.Seq = seq
	f.events.Publish(engine.Event{WorkItem: "G-1", Seq: seq, Entry: &e})
}

func TestWorkItemEvents_StreamsTheQuestionThenTheWaitingStatusAndStaysOpen(t *testing.T) {
	t.Parallel()

	// Given G-1 with a running run and its event stream open past the stored issue entry
	f := newServer(t)
	runID := insertRunningRun(t, f)
	_, _, stream := openEvents(t, f, "/api/work-items/G-1/events")
	if first, ok := stream.next(); !ok || first.Type != "entry" {
		t.Fatalf("first event = %+v, %v, want the issue entry", first, ok)
	}

	// When the run is parked with its question, both published as ask_person does, then a later entry is published
	question, waitSeq := parkRun(t, f, runID)
	f.events.Publish(engine.Event{WorkItem: "G-1", Seq: question.Seq, Entry: &question})
	f.events.Publish(engine.Event{WorkItem: "G-1", Seq: waitSeq, Status: factory.RunWaiting})
	publishEntry(t, f, runID, entry(t, factory.KindMessage, factory.MessageData{Text: "Using Save."}, start))
	var events []streamEvent
	for range 3 {
		e, ok := stream.next()
		if !ok {
			t.Fatalf("the stream ended after %+v", events)
		}
		events = append(events, e)
	}

	// Then it sends the question entry, then the waiting status, and stays open for the later message entry
	want := []kindAndStatus{
		{Type: "entry", Kind: factory.KindQuestion},
		{Type: "status", Status: "waiting"},
		{Type: "entry", Kind: factory.KindMessage},
	}
	if diff := cmp.Diff(want, kindsOf(events)); diff != "" {
		t.Errorf("events (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(map[string]any{"kind": "question", "text": "Which label?", "at": "2026-12-16T09:00:00Z"},
		events[0].Entry); diff != "" {
		t.Errorf("question entry (-want +got):\n%s", diff)
	}
	assertIncreasingSeq(t, events)
}

func TestWorkItemEvents_ReplaysAWaitingRunsEntriesAndStatusAndStaysOpen(t *testing.T) {
	t.Parallel()

	// Given G-1 whose run asked a question and waits for the person
	f := newServer(t)
	runID := insertRunningRun(t, f)
	_, waitSeq := parkRun(t, f, runID)

	// When opening G-1's event stream, reading the stored events, then publishing a later entry
	_, _, stream := openEvents(t, f, "/api/work-items/G-1/events")
	var events []streamEvent
	for range 3 {
		e, ok := stream.next()
		if !ok {
			t.Fatalf("the stream ended after %+v", events)
		}
		events = append(events, e)
	}
	publishEntry(t, f, runID, entry(t, factory.KindMessage, factory.MessageData{Text: "Using Save."}, start))
	later, open := stream.next()

	// Then it sends the issue and question entries, the waiting status at the item's seq, and the later entry after
	want := []kindAndStatus{
		{Type: "entry", Kind: factory.KindIssue},
		{Type: "entry", Kind: factory.KindQuestion},
		{Type: "status", Status: "waiting"},
	}
	if diff := cmp.Diff(want, kindsOf(events)); diff != "" {
		t.Errorf("events (-want +got):\n%s", diff)
	}
	if events[2].Seq != waitSeq {
		t.Errorf("status seq = %d, want %d", events[2].Seq, waitSeq)
	}
	if !open || later.Type != "entry" || later.Entry["kind"] != factory.KindMessage {
		t.Errorf("event after waiting = %+v, open %v, want the message entry", later, open)
	}
}

func TestWorkItemEvents_ReplaysAHeldWorkItemAsWaitingAndStaysOpenForTheMergedEvent(t *testing.T) {
	t.Parallel()

	// Given G-1 whose run finished done and is held at implement until PR #12 merges
	f := newServer(t)
	runID := insertRunningRun(t, f)
	holdRun(t, f, runID)

	// When opening G-1's event stream, reading the stored events, then publishing the merged event entry
	_, _, stream := openEvents(t, f, "/api/work-items/G-1/events")
	var events []streamEvent
	for range 3 {
		e, ok := stream.next()
		if !ok {
			t.Fatalf("the stream ended after %+v", events)
		}
		events = append(events, e)
	}
	publishEntry(t, f, runID, entry(t, factory.KindEvent, factory.EventData{
		Event: factory.EventMerged, PR: 12, At: "2026-12-16T09:05:00Z",
	}, start))
	later, open := stream.next()

	// Then it sends the issue and done entries, then waiting rather than done, and the event entry after
	want := []kindAndStatus{
		{Type: "entry", Kind: factory.KindIssue},
		{Type: "entry", Kind: factory.KindDone},
		{Type: "status", Status: "waiting"},
	}
	if diff := cmp.Diff(want, kindsOf(events)); diff != "" {
		t.Errorf("events (-want +got):\n%s", diff)
	}
	if !open || later.Type != "entry" || later.Entry["kind"] != factory.KindEvent {
		t.Errorf("event after waiting = %+v, open %v, want the event entry", later, open)
	}
}

func TestWorkItemEvents_StreamsAMoveIntoAWaitStationWithNumberZeroThenWaiting(t *testing.T) {
	t.Parallel()

	// Given G-1 with a running run and its event stream open past the stored issue entry
	f := newServer(t)
	insertRunningRun(t, f)
	_, _, stream := openEvents(t, f, "/api/work-items/G-1/events")
	if first, ok := stream.next(); !ok || first.Type != "entry" {
		t.Fatalf("first event = %+v, %v, want the issue entry", first, ok)
	}

	// When the runner publishes a move into the wait station merge, with no agent, then the waiting status
	f.events.Publish(engine.Event{WorkItem: "G-1", Seq: 10, Moved: &factory.Move{Station: "merge"}})
	f.events.Publish(engine.Event{WorkItem: "G-1", Seq: 11, Status: factory.RunWaiting})
	moved, _ := stream.next()
	waiting, open := stream.next()

	// Then it sends the moved event with number 0 written out, then waiting, and stays open
	if moved.Type != "moved" || moved.Station != "merge" || moved.Number == nil || *moved.Number != 0 {
		t.Errorf("moved event = %+v, want moved to merge with number 0", moved)
	}
	if !open || waiting.Type != "status" || waiting.Status != "waiting" {
		t.Errorf("event after the move = %+v, open %v, want the waiting status", waiting, open)
	}
}

func TestWorkItemEvents_StreamsASpawnedAgentsEntriesAndEndWithItsAgentAndStaysOpen(t *testing.T) {
	t.Parallel()

	// Given G-1 whose build 1 waits on reviews 1 and 2, and its event stream open past build's entry and waiting status
	f := newServer(t)
	build, review1, _ := insertBuildWithTwoReviews(t, f)
	if _, err := f.store.ParkRunOnSpawns(t.Context(), build); err != nil {
		t.Fatalf("park on spawns: %v", err)
	}
	_, _, stream := openEvents(t, f, "/api/work-items/G-1/events")
	for range 2 {
		if _, ok := stream.next(); !ok {
			t.Fatal("the stream ended before build's entry and status")
		}
	}

	// When review 1's message, done entry and done status are published for it, then an entry of build 1
	review := &engine.AgentRef{Station: "review", Number: 1}
	message := entry(t, factory.KindMessage, factory.MessageData{Text: "Looks fine."}, start)
	seq, err := f.store.AddRunEntry(t.Context(), review1, message)
	if err != nil {
		t.Fatalf("add entry: %v", err)
	}
	message.Seq = seq
	f.events.Publish(engine.Event{WorkItem: "G-1", Seq: seq, Entry: &message, Agent: review})
	done := entry(t, factory.KindDone, factory.EndData{At: "2026-12-16T09:00:00Z", Text: "Fine."}, start)
	entrySeq, endSeq, err := f.store.EndRunWithEntry(t.Context(), review1, done, factory.RunDone, "", factory.Finish{}, start)
	if err != nil {
		t.Fatalf("end review 1: %v", err)
	}
	done.Seq = entrySeq
	f.events.Publish(engine.Event{WorkItem: "G-1", Seq: entrySeq, Entry: &done, Agent: review})
	f.events.Publish(engine.Event{WorkItem: "G-1", Seq: endSeq, Status: factory.RunDone, Agent: review})
	publishEntry(t, f, build, entry(t, factory.KindMessage, factory.MessageData{Text: "Collected."}, start))
	var events []streamEvent
	for range 4 {
		e, ok := stream.next()
		if !ok {
			t.Fatalf("the stream ended after %+v", events)
		}
		events = append(events, e)
	}

	// Then review 1's events carry review 1 as their agent, and the stream stays open for build's entry, which has none
	review1Wire := &parentWire{Station: "review", Number: 1}
	got := make([]any, 0, len(events))
	for _, e := range events {
		got = append(got, []any{e.Type, e.Entry["kind"], e.Status, e.Agent})
	}
	want := []any{
		[]any{"entry", factory.KindMessage, "", review1Wire},
		[]any{"entry", factory.KindDone, "", review1Wire},
		[]any{"status", nil, "done", review1Wire},
		[]any{"entry", factory.KindMessage, "", (*parentWire)(nil)},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("events (-want +got):\n%s", diff)
	}
	assertIncreasingSeq(t, events)
}
