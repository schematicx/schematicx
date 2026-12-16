package run_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/run"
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

func (f *fakeLabeler) recorded() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func TestRunOnce_SwapsTheStationLabelOnEachMoveAndEndsOnFactoryDone(t *testing.T) {
	// Given G-1 (acme/widgets#7) at station a of a factory a → b → end, a claude that finishes at both, and a labeler
	f := newFixture(t, "")
	withStations(t, f, station("a", to("b")), station("b", to(run.End)))
	scriptedClaude(t, "finish_ok", "finish_ok")
	labels := &fakeLabeler{}
	f.runner.Labels = labels

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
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
	// Given G-1 at station a of a factory a → b → end, a claude that finishes at both, and a labeler failing every call
	f := newFixture(t, "")
	withStations(t, f, station("a", to("b")), station("b", to(run.End)))
	scriptedClaude(t, "finish_ok", "finish_ok")
	f.runner.Labels = &fakeLabeler{err: errors.New("GitHub is down")}
	var logs bytes.Buffer
	f.runner.Logger = slog.New(slog.NewTextHandler(&logs, nil))

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then both runs are done, G-1 is at b, and the log names the label that could not be added
	want := []visit{
		{Station: "a", Number: 1, Status: run.Done, Next: "b"},
		{Station: "b", Number: 1, Status: run.Done, Next: run.End},
	}
	if diff := cmp.Diff(want, visitsOf(t, f, "G", 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
	if d := detail(t, f.store); d.Item.Station != "b" {
		t.Errorf("G-1 at %q, want b", d.Item.Station)
	}
	if !strings.Contains(logs.String(), "label=factory:b") || !strings.Contains(logs.String(), "work_item=G-1") {
		t.Errorf("log %q does not name label factory:b and work item G-1", logs.String())
	}
}
