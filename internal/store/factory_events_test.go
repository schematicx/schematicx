package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/run"
)

var factoryEventsAt = time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)

func storeWithFactoryEvents(t *testing.T, events ...run.FactoryEvent) *Store {
	t.Helper()
	s, _ := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), migrationFiles)
	for _, e := range events {
		if err := s.AddFactoryEvent(t.Context(), e); err != nil {
			t.Fatalf("add factory event: %v", err)
		}
	}
	return s
}

func TestFactoryEvents_ListsTheStoredEventsNewestFirst(t *testing.T) {
	// Given a pause by ops and the resume an hour later
	paused := run.FactoryEvent{At: factoryEventsAt, Kind: run.FactoryPaused, Connection: "ops", Reason: "updating"}
	resumed := run.FactoryEvent{
		At: factoryEventsAt.Add(time.Hour), Kind: run.FactoryResumed, Connection: "ops", Reason: "updated",
	}
	s := storeWithFactoryEvents(t, paused, resumed)

	// When listing the factory events of all time
	got, more, err := s.FactoryEvents(t.Context(), nil, 10)
	if err != nil {
		t.Fatalf("FactoryEvents: %v", err)
	}

	// Then both are listed, the resume first, and none was cut
	if diff := cmp.Diff([]run.FactoryEvent{resumed, paused}, got); diff != "" || more {
		t.Errorf("more = %v; events (-want +got):\n%s", more, diff)
	}
}

func TestFactoryEvents_LeavesOutEventsBeforeSince(t *testing.T) {
	// Given a pause, and a resume an hour later
	paused := run.FactoryEvent{At: factoryEventsAt, Kind: run.FactoryPaused, Connection: "ops", Reason: "updating"}
	resumed := run.FactoryEvent{
		At: factoryEventsAt.Add(time.Hour), Kind: run.FactoryResumed, Connection: "ops", Reason: "updated",
	}
	s := storeWithFactoryEvents(t, paused, resumed)

	// When listing the factory events since the resume
	since := resumed.At
	got, _, err := s.FactoryEvents(t.Context(), &since, 10)
	if err != nil {
		t.Fatalf("FactoryEvents: %v", err)
	}

	// Then only the resume is listed
	if diff := cmp.Diff([]run.FactoryEvent{resumed}, got); diff != "" {
		t.Errorf("events (-want +got):\n%s", diff)
	}
}

func TestFactoryEvents_CutsToTheLimitAndSaysMore(t *testing.T) {
	// Given a pause, and a resume an hour later
	paused := run.FactoryEvent{At: factoryEventsAt, Kind: run.FactoryPaused, Connection: "ops", Reason: "updating"}
	resumed := run.FactoryEvent{
		At: factoryEventsAt.Add(time.Hour), Kind: run.FactoryResumed, Connection: "ops", Reason: "updated",
	}
	s := storeWithFactoryEvents(t, paused, resumed)

	// When listing one factory event
	got, more, err := s.FactoryEvents(t.Context(), nil, 1)
	if err != nil {
		t.Fatalf("FactoryEvents: %v", err)
	}

	// Then only the newer resume is listed and more is true
	if diff := cmp.Diff([]run.FactoryEvent{resumed}, got); diff != "" || !more {
		t.Errorf("more = %v; events (-want +got):\n%s", more, diff)
	}
}
