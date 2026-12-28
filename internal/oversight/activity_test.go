package oversight_test

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/oversight"
	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/sqlite"
)

// storedRunner is a runner over a freshly migrated store, so its pauses and resumes are stored.
func storedRunner(t *testing.T) *run.Runner {
	t.Helper()
	s, err := sqlite.Open(t.Context(), filepath.Join(t.TempDir(), "schematicx.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return &run.Runner{Store: s}
}

type activityAnswer struct {
	Events []activityAnswerEvent `json:"events"`
	More   bool                  `json:"more"`
}

type activityAnswerEvent struct {
	At    string `json:"at"`
	Ref   string `json:"ref"`
	Floor string `json:"floor"`
	Kind  string `json:"kind"`
	Text  string `json:"text"`
}

func hoursAfterStatusAt(h int) time.Time { return statusAt.Add(time.Duration(h) * time.Hour) }

// callAt calls tool as the connection ops with the clock at.
func callAt(t *testing.T, s *sqlite.Store, runner *run.Runner, at time.Time, tool, args string) string {
	t.Helper()
	tools := oversight.New(s, gizmo, nil, runner, func() time.Time { return at }).
		For("ops", []string{"pause", "resume", "activity"})
	result, err := tools.Call(t.Context(), tool, json.RawMessage(args))
	if err != nil || result.IsError {
		t.Fatalf("%s = %+v, %v", tool, result, err)
	}
	return result.Text
}

func failRun(t *testing.T, s *sqlite.Store, runID int64, at time.Time) {
	t.Helper()
	last := newEntry(t, factory.KindMessage, factory.MessageData{Text: "Tests fail."})
	if _, _, err := s.EndRunWithEntry(t.Context(), runID, last, factory.RunFailed, "tests failed", factory.Finish{}, at); err != nil {
		t.Fatalf("end run %d: %v", runID, err)
	}
}

// pausedBetweenFailures is G-1 failing an hour after statusAt, ops pausing for updating at two hours, G-2 failing at
// three and ops resuming for updated at four, through the tools.
func pausedBetweenFailures(t *testing.T) (*sqlite.Store, *run.Runner) {
	t.Helper()
	s, runs := startedRuns(t, 2)
	runner := &run.Runner{Store: s}
	failRun(t, s, runs[0], hoursAfterStatusAt(1))
	callAt(t, s, runner, hoursAfterStatusAt(2), "pause", `{"reason":"updating"}`)
	failRun(t, s, runs[1], hoursAfterStatusAt(3))
	callAt(t, s, runner, hoursAfterStatusAt(4), "resume", `{"reason":"updated"}`)
	return s, runner
}

func activityOf(t *testing.T, s *sqlite.Store, runner *run.Runner, args string) activityAnswer {
	t.Helper()
	var got activityAnswer
	text := callAt(t, s, runner, hoursAfterStatusAt(5), "activity", args)
	if err := json.Unmarshal([]byte(text), &got); err != nil {
		t.Fatalf("decode %s: %v", text, err)
	}
	return got
}

var (
	resumedEvent = activityAnswerEvent{At: "2026-12-24T13:00:00Z", Kind: "resumed", Text: "resumed via ops: updated"}
	g2FailEvent  = activityAnswerEvent{
		At: "2026-12-24T12:00:00Z", Ref: "G-2", Floor: "gizmo", Kind: "fail", Text: "failed at build: tests failed",
	}
	pausedEvent = activityAnswerEvent{At: "2026-12-24T11:00:00Z", Kind: "paused", Text: "paused via ops: updating"}
	g1FailEvent = activityAnswerEvent{
		At: "2026-12-24T10:00:00Z", Ref: "G-1", Floor: "gizmo", Kind: "fail", Text: "failed at build: tests failed",
	}
)

func TestActivity_ListsThePauseAndResumeWithTheConnectionAndReasonAmongWorkItemEvents(t *testing.T) {
	// Given G-1 failing, then ops pausing, G-2 failing and ops resuming
	s, runner := pausedBetweenFailures(t)

	// When calling activity
	got := activityOf(t, s, runner, `{}`)

	// Then all four are listed newest first, the pause and resume naming ops and its reason
	want := activityAnswer{Events: []activityAnswerEvent{resumedEvent, g2FailEvent, pausedEvent, g1FailEvent}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("activity (-want +got):\n%s", diff)
	}
}

func TestActivity_LeavesOutFactoryEventsBeforeSince(t *testing.T) {
	// Given G-1 failing, then ops pausing, G-2 failing and ops resuming
	s, runner := pausedBetweenFailures(t)

	// When calling activity since G-2 failed
	got := activityOf(t, s, runner, `{"since":"2026-12-24T12:00:00Z"}`)

	// Then only the resume and G-2's failure are listed
	want := activityAnswer{Events: []activityAnswerEvent{resumedEvent, g2FailEvent}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("activity (-want +got):\n%s", diff)
	}
}

func TestActivity_CutsToTheLimitAcrossFactoryAndWorkItemEvents(t *testing.T) {
	// Given G-1 failing, then ops pausing, G-2 failing and ops resuming
	s, runner := pausedBetweenFailures(t)

	// When calling activity with limit 3
	got := activityOf(t, s, runner, `{"limit":3}`)

	// Then the three newest are listed and more is true
	want := activityAnswer{Events: []activityAnswerEvent{resumedEvent, g2FailEvent, pausedEvent}, More: true}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("activity (-want +got):\n%s", diff)
	}
}

func TestActivity_AnswersOnlyANewerFactoryEventAtLimitOne(t *testing.T) {
	// Given G-1 failing, then ops pausing, G-2 failing and ops resuming
	s, runner := pausedBetweenFailures(t)

	// When calling activity with limit 1
	got := activityOf(t, s, runner, `{"limit":1}`)

	// Then only the resume is listed and more is true
	want := activityAnswer{Events: []activityAnswerEvent{resumedEvent}, More: true}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("activity (-want +got):\n%s", diff)
	}
}
