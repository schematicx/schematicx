package engine_test

import (
	"bytes"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/workitem"
)

// liveDefinition is a definition folder on disk whose factory gizmo has implement and review, read by one holder that
// f's engine and a poller share. The holder logs into logs.
type liveDefinition struct {
	dir    string
	logs   *bytes.Buffer
	poller *workitem.Poller
}

// stationFile is a station file that goes next to next.
func stationFile(next string) string {
	return "---\nnext: " + next + "\n---\nAt station.\n"
}

func newLiveDefinition(t *testing.T, f fixture, implementNext string) liveDefinition {
	t.Helper()
	dir := t.TempDir()
	stations := filepath.Join(dir, "factories", "gizmo", "stations")
	if err := os.MkdirAll(stations, 0o755); err != nil {
		t.Fatal(err)
	}
	live := liveDefinition{dir: dir, logs: &bytes.Buffer{}}
	live.write(t, "factory.yaml", "name: Gizmo\nletter: G\ncolor: oklch(0.68 0.12 230)\n")
	live.write(t, "stations/implement.md",
		"---\nstarts_on: { label: ready }\nnext: "+implementNext+"\n---\nAt station implement.\n")
	live.write(t, "stations/review.md", stationFile(factory.End))
	holder, err := definition.NewHolder(dir, nil, nil, nil, nil, nil, slog.New(slog.NewTextHandler(live.logs, nil)))
	if err != nil {
		t.Fatalf("NewHolder: %v", err)
	}
	f.engine.Definition = holder
	live.poller = &workitem.Poller{
		Tracker: noIssues{}, Store: f.store, Definition: holder, Repos: []string{"acme/widgets"},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return now },
	}
	return live
}

// write writes content to path under factories/gizmo.
func (l liveDefinition) write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(l.dir, "factories", "gizmo", path), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (l liveDefinition) pollOnce(t *testing.T) {
	t.Helper()
	if err := l.poller.PollOnce(t.Context()); err != nil {
		t.Fatalf("PollOnce: %v", err)
	}
}

func TestRunOnce_KeepsThePreviousDefinitionWhenTheChangedOneHasProblems(t *testing.T) {
	t.Parallel()

	// Given G-1 at implement of a live definition where implement ends, changed on disk to go next to a missing station
	f := newFixture(t, "")
	live := newLiveDefinition(t, f, factory.End)
	live.write(t, "stations/implement.md", "---\nstarts_on: { label: ready }\nnext: missing\n---\nAt station implement.\n")
	scriptedClaude(t, f.engine, "finish_ok")

	// When a poll pass runs and then the engine runs once
	live.pollOnce(t)
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the pass logged that the definition was not reloaded with the problem, and G-1 ended on the previous one
	logs := live.logs.String()
	if want := "definition " + live.dir + " not reloaded:"; !strings.Contains(logs, want) ||
		!strings.Contains(logs, "missing") {
		t.Errorf("logs = %q, want %q naming the missing station", logs, want)
	}
	want := []visit{{Station: "implement", Number: 1, Status: factory.RunDone, Next: factory.End}}
	if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
}

func TestRunOnce_MovesOnTheRouteChangedOnDiskAfterOnePollPass(t *testing.T) {
	t.Parallel()

	// Given G-1 at implement of a live definition where implement ends, changed on disk to go next to review
	f := newFixture(t, "")
	live := newLiveDefinition(t, f, factory.End)
	live.write(t, "stations/implement.md", "---\nstarts_on: { label: ready }\nnext: review\n---\nAt station implement.\n")
	scriptedClaude(t, f.engine, "finish_ok", "finish_ok")

	// When a poll pass runs and then the same engine runs once
	live.pollOnce(t)
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then G-1 went from implement to review and ended there
	want := []visit{
		{Station: "implement", Number: 1, Status: factory.RunDone, Next: "review"},
		{Station: "review", Number: 1, Status: factory.RunDone, Next: factory.End},
	}
	if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
}

func TestRunOnce_FailsAWorkItemAtAStationRemovedFromTheDefinition(t *testing.T) {
	t.Parallel()

	// Given G-1 queued at review of a live definition, whose review is then removed from disk with implement ending
	f := newFixture(t, "")
	live := newLiveDefinition(t, f, "review")
	setStation(t, f, "review")
	live.write(t, "stations/implement.md", "---\nstarts_on: { label: ready }\nnext: end\n---\nAt station implement.\n")
	if err := os.Remove(filepath.Join(live.dir, "factories", "gizmo", "stations", "review.md")); err != nil {
		t.Fatal(err)
	}
	scriptedClaude(t, f.engine, "finish_ok")

	// When a poll pass runs and then the engine runs once
	live.pollOnce(t)
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then G-1's run failed because review is not in the definition
	d := detail(t, f.store)
	want := "Station review of factory gizmo is not in the definition."
	if d.Run == nil || d.Run.Status != factory.RunFailed || d.Run.FailureReason != want {
		t.Errorf("run = %+v, want failed with %q", d.Run, want)
	}
}
