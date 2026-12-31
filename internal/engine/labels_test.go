package engine_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/ticket"
	"github.com/schematicx/schematicx/internal/ticket/trackertest"
)

// Recreates the "the station label is swapped" case of MultiFactoryEndToEndTest of the old engine at 723c29a5.

// fakeLabeler records each label call as "add <label> to <repo>#<n>" or "remove <label> from <repo>#<n>", failing
// every call with err when it is set.
type fakeLabeler struct {
	mu    sync.Mutex
	calls []string
	err   error
}

func (f *fakeLabeler) AddLabels(_ context.Context, repo string, number int, labels ...string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, l := range labels {
		f.calls = append(f.calls, "add "+l+" to "+repo+"#"+strconv.Itoa(number))
	}
	return f.err
}

func (f *fakeLabeler) RemoveLabel(_ context.Context, repo string, number int, label string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "remove "+label+" from "+repo+"#"+strconv.Itoa(number))
	return f.err
}

// issueLabels holds the labels on each issue, keyed "<repo>#<n>", as GitHub would after each call.
type issueLabels struct {
	mu     sync.Mutex
	labels map[string]map[string]bool
}

func newIssueLabels(issue string, labels ...string) *issueLabels {
	set := map[string]bool{}
	for _, l := range labels {
		set[l] = true
	}
	return &issueLabels{labels: map[string]map[string]bool{issue: set}}
}

func (l *issueLabels) AddLabels(_ context.Context, repo string, number int, labels ...string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	issue := repo + "#" + strconv.Itoa(number)
	if l.labels[issue] == nil {
		l.labels[issue] = map[string]bool{}
	}
	for _, label := range labels {
		l.labels[issue][label] = true
	}
	return nil
}

func (l *issueLabels) RemoveLabel(_ context.Context, repo string, number int, label string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.labels[repo+"#"+strconv.Itoa(number)], label)
	return nil
}

// on answers the labels on issue, sorted.
func (l *issueLabels) on(issue string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Sorted(maps.Keys(l.labels[issue]))
}

// issueLabeler adds labels to and removes a label from a GitHub issue, as fakeLabeler and issueLabels do.
type issueLabeler interface {
	AddLabels(ctx context.Context, repo string, number int, labels ...string) error
	RemoveLabel(ctx context.Context, repo string, number int, label string) error
}

// labelWith makes f's engine set its work items' tickets through GitHub's issue tracker, over a fake GitHub that hands
// each label call to labels, answering a failing one 422, and every other request to rest, or answers it 404 when rest
// is nil; labels also takes the engine's sub-issue labels.
func labelWith(t *testing.T, f fixture, labels issueLabeler, rest http.Handler) {
	t.Helper()
	mux := http.NewServeMux()
	fail := func(w http.ResponseWriter, err error) {
		http.Error(w, `{"message":`+strconv.Quote(err.Error())+`}`, http.StatusUnprocessableEntity)
	}
	mux.HandleFunc("POST /repos/{owner}/{repo}/issues/{number}/labels", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Labels []string `json:"labels"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		number, _ := strconv.Atoi(r.PathValue("number"))
		if err := labels.AddLabels(r.Context(), r.PathValue("owner")+"/"+r.PathValue("repo"), number, in.Labels...); err != nil {
			fail(w, err)
			return
		}
		_, _ = w.Write([]byte(`[]`))
	})
	mux.HandleFunc("DELETE /repos/{owner}/{repo}/issues/{number}/labels/{label}", func(w http.ResponseWriter, r *http.Request) {
		number, _ := strconv.Atoi(r.PathValue("number"))
		repo := r.PathValue("owner") + "/" + r.PathValue("repo")
		if err := labels.RemoveLabel(r.Context(), repo, number, r.PathValue("label")); err != nil {
			fail(w, err)
			return
		}
		_, _ = w.Write([]byte(`[]`))
	})
	if rest == nil {
		rest = http.NotFoundHandler()
	}
	mux.Handle("/", rest)
	f.engine.Tickets = github.IssueTracker{Client: githubClient(t, mux)}
	f.engine.Labels = github.IssueTracker{Client: githubClient(t, mux)}
}

func (f *fakeLabeler) recorded() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func TestRunOnce_SwapsTheStationLabelOnEachMoveAndEndsOnFactoryDone(t *testing.T) {
	t.Parallel()

	// Given G-1 (acme/widgets#7) at station a of a factory a → b → end, a claude that finishes at both, and a labeler
	f := newFixture(t, "")
	withStations(t, f, station("a", to("b")), station("b", to(factory.End)))
	scriptedClaude(t, f.engine, "finish_ok", "finish_ok")
	labels := &fakeLabeler{}
	labelWith(t, f, labels, nil)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the move to b swapped factory:a for factory:b, and the finish to end swapped factory:b for factory:done
	want := []string{
		"add factory:b to acme/widgets#7",
		"remove factory:a from acme/widgets#7",
		"add factory:done to acme/widgets#7",
		"remove factory:b from acme/widgets#7",
	}
	if diff := cmp.Diff(want, labels.recorded()); diff != "" {
		t.Errorf("label calls (-want +got):\n%s", diff)
	}
}

func TestRunOnce_AFailingLabelerStillMovesTheWorkItemAndRunsItsNextAgent(t *testing.T) {
	t.Parallel()

	// Given G-1 at station a of a factory a → b → end, a claude that finishes at both, and a labeler failing every call
	f := newFixture(t, "")
	withStations(t, f, station("a", to("b")), station("b", to(factory.End)))
	scriptedClaude(t, f.engine, "finish_ok", "finish_ok")
	labelWith(t, f, &fakeLabeler{err: errors.New("GitHub is down")}, nil)
	var logs bytes.Buffer
	f.engine.Logger = slog.New(slog.NewTextHandler(&logs, nil))

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then both runs are done, G-1 is at b, and the log names the label that could not be added and the work item
	want := []visit{
		{Station: "a", Number: 1, Status: factory.RunDone, Next: "b"},
		{Station: "b", Number: 1, Status: factory.RunDone, Next: factory.End},
	}
	if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
	if d := detail(t, f.store); d.Item.Station != "b" {
		t.Errorf("G-1 at %q, want b", d.Item.Station)
	}
	if !strings.Contains(logs.String(), "factory:b") || !strings.Contains(logs.String(), "work_item=G-1") {
		t.Errorf("log %q does not name label factory:b and work item G-1", logs.String())
	}
}

// startedAt records station as G-1's start station in SQL, with trigger as that station's trigger label.
func startedAt(t *testing.T, f fixture, station, trigger string) {
	t.Helper()
	for i, st := range f.engine.Definition.Current().Factories[0].Stations {
		if st.Name == station {
			f.engine.Definition.Current().Factories[0].Stations[i].StartsOn.Label = trigger
		}
	}
	db, err := sql.Open("sqlite", rawDSN(f.dbPath))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(t.Context(), "UPDATE work_items SET start_station = ? WHERE number = 1",
		station); err != nil {
		t.Fatalf("set start station of G-1: %v", err)
	}
}

func TestRunOnce_AFinishToEndRemovesTheTriggerLabelOfTheStartStation(t *testing.T) {
	t.Parallel()

	// Given G-1 started at station a by factory:ready, a factory a → b → end, a claude that finishes at both, and an
	// issue labelled factory:gizmo, factory:ready and factory:a
	f := newFixture(t, "")
	withStations(t, f, station("a", to("b")), station("b", to(factory.End)))
	startedAt(t, f, "a", "factory:ready")
	scriptedClaude(t, f.engine, "finish_ok", "finish_ok")
	labels := newIssueLabels("acme/widgets#7", "factory:gizmo", "factory:ready", "factory:a")
	labelWith(t, f, labels, nil)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the issue carries factory:done and factory:gizmo, and no longer factory:ready or a station label
	if diff := cmp.Diff([]string{"factory:done", "factory:gizmo"}, labels.on("acme/widgets#7")); diff != "" {
		t.Errorf("labels on acme/widgets#7 (-want +got):\n%s", diff)
	}
}

// recordingTracker is the small memory tracker, which cannot show a ticket in progress, recording the state of each
// SetState call.
type recordingTracker struct {
	trackertest.Memory
	mu  sync.Mutex
	set []factory.State
}

func (r *recordingTracker) SetState(ctx context.Context, key string, change ticket.StateChange) error {
	r.mu.Lock()
	r.set = append(r.set, change.State)
	r.mu.Unlock()
	return r.Memory.SetState(ctx, key, change)
}

func (r *recordingTracker) states() []factory.State {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.set)
}

func TestRunOnce_MovesToTheNextStationAlthoughTheTrackerCannotShowInProgress(t *testing.T) {
	t.Parallel()

	// Given G-1 at station a of a factory a → b → end, a claude that finishes at both, and a tracker answering
	// ErrUnsupported to in progress
	f := newFixture(t, "")
	withStations(t, f, station("a", to("b")), station("b", to(factory.End)))
	scriptedClaude(t, f.engine, "finish_ok", "finish_ok")
	tracker := &recordingTracker{}
	f.engine.Tickets = tracker
	var logs bytes.Buffer
	f.engine.Logger = slog.New(slog.NewTextHandler(&logs, nil))

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the tracker was asked for in progress on both moves, both runs are done, and nothing is logged as an error
	if diff := cmp.Diff([]factory.State{factory.InProgress, factory.InProgress}, tracker.states()); diff != "" {
		t.Errorf("states set (-want +got):\n%s", diff)
	}
	want := []visit{
		{Station: "a", Number: 1, Status: factory.RunDone, Next: "b"},
		{Station: "b", Number: 1, Status: factory.RunDone, Next: factory.End},
	}
	if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
	if strings.Contains(logs.String(), "level=ERROR") {
		t.Errorf("log = %q, want no error", logs.String())
	}
}

func TestRunOnce_AScheduledItemReachingEndMakesNoTrackerCall(t *testing.T) {
	t.Parallel()

	// Given a scheduled G-1, which has no ticket, a claude that finishes to end, and a tracker
	f := newScheduledFixture(t)
	fakeClaude(t, f.engine, "")
	tracker := &recordingTracker{}
	f.engine.Tickets = tracker

	// When the engine runs it
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then its run ended done to end and the tracker was not called
	if d := detail(t, f.store); d.Run == nil || d.Run.Status != factory.RunDone || d.Run.Finish.Next != factory.End {
		t.Errorf("run = %+v, want done to end", d.Run)
	}
	if states := tracker.states(); len(states) != 0 {
		t.Errorf("states set = %q, want none", states)
	}
}

func TestCheckWaits_SettlingAWaitToEndRemovesTheTriggerLabelOfTheStartStation(t *testing.T) {
	t.Parallel()

	// Given G-1 started at review by factory:ready, held there waiting for PR #12 to merge before end, PR #12 merged,
	// and an issue labelled factory:gizmo, factory:ready and factory:review
	gh := &prGitHub{}
	f := newFixture(t, "")
	review := station("review", to(factory.End))
	review.WaitsFor = factory.WaitPRMerged
	withStations(t, f, review)
	startedAt(t, f, "review", "factory:ready")
	setPR(t, f, 12)
	gh.set("open", false, 0)
	f.engine.Pulls = githubClient(t, gh)
	finishHeld(t, f)
	gh.set("closed", true, 0)
	labels := newIssueLabels("acme/widgets#7", "factory:gizmo", "factory:ready", "factory:review")
	labelWith(t, f, labels, nil)

	// When the waits are checked
	checkWaits(t, f.engine)

	// Then the issue carries factory:done and factory:gizmo, and no longer factory:ready or factory:review
	if diff := cmp.Diff([]string{"factory:done", "factory:gizmo"}, labels.on("acme/widgets#7")); diff != "" {
		t.Errorf("labels on acme/widgets#7 (-want +got):\n%s", diff)
	}
}

func TestRunOnce_AFinishToEndKeepsATriggerLabelThatIsAlsoTheDoneOrFactoryLabel(t *testing.T) {
	t.Parallel()

	for _, trigger := range []string{"factory:done", "factory:gizmo"} {
		t.Run(trigger, func(t *testing.T) {
			// Given G-1 of factory gizmo started at station a by the trigger, a factory a → end, a claude that finishes,
			// and an issue labelled factory:gizmo, factory:a and the trigger
			f := newFixture(t, "")
			withStations(t, f, station("a", to(factory.End)))
			startedAt(t, f, "a", trigger)
			scriptedClaude(t, f.engine, "finish_ok")
			labels := newIssueLabels("acme/widgets#7", "factory:gizmo", "factory:a", trigger)
			labelWith(t, f, labels, nil)

			// When the engine runs once
			if err := f.engine.RunOnce(t.Context()); err != nil {
				t.Fatalf("RunOnce: %v", err)
			}

			// Then the issue still carries factory:done and factory:gizmo
			if diff := cmp.Diff([]string{"factory:done", "factory:gizmo"}, labels.on("acme/widgets#7")); diff != "" {
				t.Errorf("labels on acme/widgets#7 (-want +got):\n%s", diff)
			}
		})
	}
}

func (*recordingTracker) Newest(context.Context, string) (string, error) { return "", nil }

func (*recordingTracker) CreateSubTask(context.Context, string, ticket.NewSubTask) (factory.Ticket, error) {
	return factory.Ticket{}, ticket.ErrUnsupported
}

func (*recordingTracker) SubTasks(context.Context, string) ([]factory.Ticket, error) { return nil, nil }

func (*recordingTracker) Blockers(context.Context, string) ([]factory.Ticket, error) { return nil, nil }

func (*recordingTracker) LinkSubTask(context.Context, string, string, []string) error { return nil }

func (*recordingTracker) Comment(context.Context, string, string) error { return nil }
