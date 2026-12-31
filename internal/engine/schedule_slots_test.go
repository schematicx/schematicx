package engine_test

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/ticket"
	"github.com/schematicx/schematicx/internal/workitem"
)

// Recreates the slot cases of ScheduledTicksTest of the old engine: a scheduled item takes a working slot like any.

type noIssues struct{}

func (noIssues) Started(context.Context, string, string) ([]factory.Ticket, error) { return nil, nil }

func (noIssues) Read(context.Context, string) (factory.Ticket, error) {
	return factory.Ticket{}, ticket.ErrUnsupported
}

func (noIssues) StartedBy(context.Context, string) (map[string]string, error) { return nil, nil }

func (noIssues) SetState(context.Context, string, ticket.StateChange) error {
	return ticket.ErrUnsupported
}

// startScheduledByPoll makes implement run on 0 9 * * * and has a poller start its item due at now on acme/widgets.
func startScheduledByPoll(t *testing.T, f fixture) {
	t.Helper()
	station := &f.engine.Definition.Current().Factories[0].Stations[0]
	station.StartsOn.Schedule = "0 9 * * *"
	clock := now.Add(-23 * time.Hour)
	p := &workitem.Poller{
		Tracker:    noIssues{},
		Store:      f.store,
		Definition: f.engine.Definition,
		Repos:      []string{"acme/widgets"},
		Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now:        func() time.Time { return clock },
	}
	for _, at := range []time.Time{clock, now} {
		clock = at
		if err := p.PollOnce(t.Context()); err != nil {
			t.Fatalf("PollOnce at %s: %v", at, err)
		}
	}
}

// orderLoggingClaude puts a claude first on PATH that logs "start <ref>" and "end <ref>" around its turn, and returns
// the log's lines.
func orderLoggingClaude(t *testing.T, eng *engine.Engine) func() string {
	t.Helper()
	log := filepath.Join(t.TempDir(), "order")
	fakeClaudeStream(t, eng, "success.jsonl", `ref=$(basename "$PWD")
echo "start $ref" >> '`+log+`'
finish_ok
echo "end $ref" >> '`+log+`'`)
	return func() string {
		data, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
}

func TestRunOnce_AScheduledItemWaitsWhileTheSlotsAreFull(t *testing.T) {
	t.Parallel()

	// Given max_working 1, labelled G-1 waiting, and a poller that then starts scheduled G-2
	f := newFixture(t, "")
	f.setPlaces(t, 1)
	startScheduledByPoll(t, f)
	order := orderLoggingClaude(t, f.engine)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then G-2 starts only once G-1's run has ended
	if diff := cmp.Diff("start G-1\nend G-1\nstart G-2\nend G-2\n", order()); diff != "" {
		t.Errorf("run order (-want +got):\n%s", diff)
	}
}

func TestRunOnce_AScheduledItemTakesTheSlotFromALaterLabelledIssue(t *testing.T) {
	t.Parallel()

	// Given max_working 1, scheduled G-1 waiting, and labelled G-2 admitted after it
	f := newScheduledFixture(t)
	f.setPlaces(t, 1)
	f.engine.Definition.Current().Factories[0].Stations[0].StartsOn = factory.StartsOn{Label: "ready", Schedule: "@daily"}
	_, err := f.store.InsertWorkItem(t.Context(), factory.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: 8, Author: "octocat", CreatedAt: now.Add(-time.Hour),
		}, factory.InProgress),
		Title: "Another", Body: "More.",
		Station: "implement", CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("insert work item: %v", err)
	}
	order := orderLoggingClaude(t, f.engine)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then labelled G-2 starts only once scheduled G-1's run has ended
	if diff := cmp.Diff("start G-1\nend G-1\nstart G-2\nend G-2\n", order()); diff != "" {
		t.Errorf("run order (-want +got):\n%s", diff)
	}
}

func (noIssues) Newest(context.Context, string) (string, error) { return "", nil }

func (noIssues) CreateSubTask(context.Context, string, ticket.NewSubTask) (factory.Ticket, error) {
	return factory.Ticket{}, ticket.ErrUnsupported
}

func (noIssues) SubTasks(context.Context, string) ([]factory.Ticket, error) { return nil, nil }
func (noIssues) Blockers(context.Context, string) ([]factory.Ticket, error) { return nil, nil }

func (noIssues) LinkSubTask(context.Context, string, string, []string) error { return nil }

func (noIssues) AddLabel(context.Context, string, string) error { return ticket.ErrUnsupported }

func (noIssues) List(context.Context, string, ticket.ListQuery) ([]factory.Ticket, error) {
	return nil, ticket.ErrUnsupported
}

func (noIssues) Comment(context.Context, string, string) error { return nil }
