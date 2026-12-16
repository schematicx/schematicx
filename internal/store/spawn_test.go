package store

import (
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/schematicx/schematicx/internal/run"
)

func TestSpawnRun_LeavesTheWorkItemsShownRunAndRetryOnItsMainLine(t *testing.T) {
	// Given G-1 whose run failed and spawned a run that is queued
	s := openRunStore(t)
	failed := failedRun(t, s)
	if _, _, err := s.SpawnRun(t.Context(), failed, "review", "Review it", "Check it.", admitted); err != nil {
		t.Fatalf("spawn: %v", err)
	}

	// When reading G-1, the waiting work items and the work items with runs, then retrying G-1 and starting it
	d := detail(t, s)
	waiting, err := s.ListWaitingWorkItems(t.Context())
	if err != nil {
		t.Fatalf("list waiting: %v", err)
	}
	withRuns, err := s.ListWorkItemsWithRuns(t.Context())
	if err != nil {
		t.Fatalf("list with runs: %v", err)
	}
	if _, err := s.QueueRun(t.Context(), "G", 1, run.Failed, admitted); err != nil {
		t.Fatalf("retry: %v", err)
	}
	started, _, err := s.StartRun(t.Context(), "G", 1, admitted, newEntry(t, run.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}

	// Then the failed run is G-1's shown run, G-1 is not waiting, the retry queues and starts a main-line run and the
	// spawn stays queued
	if d.Run == nil || d.Run.ID != failed {
		t.Errorf("shown run = %+v, want the failed run %d", d.Run, failed)
	}
	if len(waiting) != 0 {
		t.Errorf("waiting = %+v, want none", waiting)
	}
	if len(withRuns) != 1 || withRuns[0].Run == nil || withRuns[0].Run.ID != failed {
		t.Errorf("work items with runs = %+v, want G-1 with the failed run", withRuns)
	}
	spawns, err := s.ListQueuedSpawns(t.Context())
	if err != nil {
		t.Fatalf("list spawns: %v", err)
	}
	if len(spawns) != 1 || spawns[0].ID == started {
		t.Errorf("queued spawns = %+v, want the spawn still queued apart from run %d", spawns, started)
	}
}

func TestSpawnRun_QueuesTheNextAgentAtTheStationOneLevelDeeperUntilStarted(t *testing.T) {
	// Given G-1 with a running run at its station, agent 1
	s := openRunStore(t)
	parent, _, err := s.StartRun(t.Context(), "G", 1, admitted, newEntry(t, run.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}

	// When it spawns a run at review and the spawn is started
	runID, number, err := s.SpawnRun(t.Context(), parent, "review", "Review it", "Check it.", admitted)
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	queued, err := s.ListQueuedSpawns(t.Context())
	if err != nil {
		t.Fatalf("list spawns: %v", err)
	}
	startErr := s.StartQueuedSpawn(t.Context(), runID, admitted)
	again := s.StartQueuedSpawn(t.Context(), runID, admitted)
	left, err := s.ListQueuedSpawns(t.Context())
	if err != nil {
		t.Fatalf("list spawns: %v", err)
	}

	// Then the spawn is agent 1 at review, listed queued with its spawner, title, message and depth 1 until it starts,
	// once
	want := []run.QueuedSpawn{{
		ID: runID, Station: "review", Number: 1,
		SpawnedBy: run.SpawnedBy{RunID: parent, Station: detail(t, s).Item.Station, Number: 1},
		Title:     "Review it", Message: "Check it.", Depth: 1,
	}}
	if number != 1 {
		t.Errorf("number = %d, want 1", number)
	}
	if diff := cmp.Diff(want, queued, cmpopts.IgnoreFields(run.QueuedSpawn{}, "Item")); diff != "" {
		t.Errorf("queued spawns (-want +got):\n%s", diff)
	}
	if startErr != nil || !errors.Is(again, ErrNotFound) || len(left) != 0 {
		t.Errorf("start = %v, again = %v, left = %+v; want started once and none left", startErr, again, left)
	}
}
