package sqlite

import (
	"errors"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
)

func storeCleanup(t *testing.T, s *Store, c factory.Cleanup) int64 {
	t.Helper()
	id, err := s.AddCleanup(t.Context(), c, admitted)
	if err != nil {
		t.Fatalf("add clean-up: %v", err)
	}
	return id
}

func dueCleanupIDs(t *testing.T, s *Store, at time.Time) []int64 {
	t.Helper()
	due, err := s.DueCleanups(t.Context(), at)
	if err != nil {
		t.Fatalf("due clean-ups: %v", err)
	}
	var ids []int64
	for _, c := range due {
		ids = append(ids, c.ID)
	}
	return ids
}

func TestAddCleanup_StoresACleanupDueAtOnce(t *testing.T) {
	// Given an empty store
	s := openRunStore(t)

	// When a release of G-1's worktree keeping its work and reading it for an unrecorded branch is added
	id := storeCleanup(t, s, factory.Cleanup{
		Kind: factory.CleanupRelease, WorkItem: "G-1", Repo: "acme/widgets", RunID: 3, SpawnRunID: 4, KeepWork: true,
		ClaimBranch: true,
	})

	// Then it is due from the time it was added, with no try made
	due, err := s.DueCleanups(t.Context(), admitted)
	if err != nil {
		t.Fatal(err)
	}
	want := []factory.Cleanup{{
		ID: id, Kind: factory.CleanupRelease, WorkItem: "G-1", Repo: "acme/widgets", RunID: 3, SpawnRunID: 4,
		KeepWork: true, ClaimBranch: true, NextTry: admitted, CreatedAt: admitted,
	}}
	if diff := cmp.Diff(want, due); diff != "" {
		t.Errorf("due (-want +got):\n%s", diff)
	}
	if early := dueCleanupIDs(t, s, admitted.Add(-time.Second)); len(early) != 0 {
		t.Errorf("due a second before = %v, want none", early)
	}
}

func TestFailCleanup_CountsTheTryKeepsTheErrorAndMakesItDueAtTheNextTry(t *testing.T) {
	// Given a stored clean-up
	s := openRunStore(t)
	id := storeCleanup(t, s, factory.Cleanup{Kind: factory.CleanupReleaseTmp, WorkItem: "G-1", RunID: 3})

	// When a try of it fails with "device busy", to be tried again a minute later
	next := admitted.Add(time.Minute)
	if err := s.FailCleanup(t.Context(), id, "device busy", next); err != nil {
		t.Fatal(err)
	}

	// Then it has one attempt and the error, and is due only from the next try
	all, err := s.Cleanups(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 || all[0].Attempts != 1 || all[0].LastError != "device busy" || !all[0].NextTry.Equal(next) {
		t.Errorf("clean-ups = %+v, want one with 1 attempt, the error and next try %v", all, next)
	}
	if got := dueCleanupIDs(t, s, next.Add(-time.Millisecond)); len(got) != 0 {
		t.Errorf("due before the next try = %v, want none", got)
	}
	if diff := cmp.Diff([]int64{id}, dueCleanupIDs(t, s, next)); diff != "" {
		t.Errorf("due at the next try (-want +got):\n%s", diff)
	}
}

func TestDeleteCleanup_RemovesOnlyThatCleanup(t *testing.T) {
	// Given two stored clean-ups
	s := openRunStore(t)
	first := storeCleanup(t, s, factory.Cleanup{Kind: factory.CleanupPrune})
	second := storeCleanup(t, s, factory.Cleanup{Kind: factory.CleanupRemoveLeftovers})

	// When the first is deleted
	if err := s.DeleteCleanup(t.Context(), first); err != nil {
		t.Fatal(err)
	}

	// Then only the second is left
	if diff := cmp.Diff([]int64{second}, dueCleanupIDs(t, s, admitted)); diff != "" {
		t.Errorf("left (-want +got):\n%s", diff)
	}
}

func TestCleanupSuperseded_TellsWhetherTheFolderIsInUseAgain(t *testing.T) {
	tests := []struct {
		name string
		// cleanup is the clean-up, given G-1's ended run ended and its running run running.
		cleanup func(ended, running int64) factory.Cleanup
		want    bool
	}{
		{
			name: "temporary folder of an ended run",
			cleanup: func(ended, _ int64) factory.Cleanup {
				return factory.Cleanup{Kind: factory.CleanupReleaseTmp, WorkItem: "G-1", RunID: ended}
			},
		},
		{
			name: "temporary folder of a running run",
			cleanup: func(_, running int64) factory.Cleanup {
				return factory.Cleanup{Kind: factory.CleanupReleaseTmp, WorkItem: "G-1", RunID: running}
			},
			want: true,
		},
		{
			name: "main line's worktree of an ended run, followed by a running one",
			cleanup: func(ended, _ int64) factory.Cleanup {
				return factory.Cleanup{Kind: factory.CleanupRelease, WorkItem: "G-1", Repo: "o/r", RunID: ended}
			},
			want: true,
		},
		{
			name: "read folder of an ended run, followed by a running one",
			cleanup: func(ended, _ int64) factory.Cleanup {
				return factory.Cleanup{Kind: factory.CleanupRelease, WorkItem: "G-1", RunID: ended}
			},
		},
		{
			name: "read folder of a running run",
			cleanup: func(_, running int64) factory.Cleanup {
				return factory.Cleanup{Kind: factory.CleanupRelease, WorkItem: "G-1", RunID: running}
			},
			want: true,
		},
		{
			name: "main line's worktree removed for the latest run",
			cleanup: func(_, running int64) factory.Cleanup {
				return factory.Cleanup{Kind: factory.CleanupRemove, WorkItem: "G-1", Repo: "o/r", RunID: running}
			},
			want: true,
		},
		{
			name: "spawn's worktree of an ended spawn",
			cleanup: func(ended, _ int64) factory.Cleanup {
				return factory.Cleanup{Kind: factory.CleanupRelease, WorkItem: "G-1", Repo: "o/r", RunID: ended, SpawnRunID: ended}
			},
		},
		{
			name: "every temporary folder while a run is running",
			cleanup: func(int64, int64) factory.Cleanup {
				return factory.Cleanup{Kind: factory.CleanupRemoveLeftovers}
			},
			want: true,
		},
		{
			name: "prune while a run is running",
			cleanup: func(int64, int64) factory.Cleanup {
				return factory.Cleanup{Kind: factory.CleanupPrune}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given G-1 with an ended run followed by a running one, and the clean-up
			s := openRunStore(t)
			ended := startRun(t, s, 1)
			failRun(t, s, ended)
			if _, err := s.QueueRun(t.Context(), "g", 1, factory.RunFailed, admitted); err != nil {
				t.Fatal(err)
			}
			running := startRun(t, s, 1)
			id := storeCleanup(t, s, tt.cleanup(ended, running))

			// When reading whether it is superseded
			got, err := s.CleanupSuperseded(t.Context(), id)
			// Then it is as wanted
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("superseded = %t, want %t", got, tt.want)
			}
		})
	}
}

func TestCleanupSuperseded_IsFalseForTheMainLinesWorktreeOnceItsRunEnded(t *testing.T) {
	// Given G-1's only run, ended, and a removal of the main line's worktree for it
	s := openRunStore(t)
	runID := startRun(t, s, 1)
	failRun(t, s, runID)
	id := storeCleanup(t, s, factory.Cleanup{Kind: factory.CleanupRemove, WorkItem: "G-1", RunID: runID})

	// When reading whether it is superseded
	got, err := s.CleanupSuperseded(t.Context(), id)
	// Then it is not
	if err != nil || got {
		t.Errorf("superseded = %t, %v; want false", got, err)
	}
}

func TestCleanupSuperseded_AnswersErrCleanupGoneForADeletedCleanup(t *testing.T) {
	// Given a clean-up that was carried out and deleted
	s := openRunStore(t)
	runID := startRun(t, s, 1)
	id := storeCleanup(t, s, factory.Cleanup{Kind: factory.CleanupRemove, WorkItem: "G-1", RunID: runID})
	if err := s.DeleteCleanup(t.Context(), id); err != nil {
		t.Fatal(err)
	}

	// When reading whether it is superseded
	_, err := s.CleanupSuperseded(t.Context(), id)

	// Then the answer is ErrCleanupGone
	if !errors.Is(err, factory.ErrCleanupGone) {
		t.Errorf("err = %v, want factory.ErrCleanupGone", err)
	}
}

func TestAddCleanup_GivesNoDeletedCleanupsID(t *testing.T) {
	// Given a store whose last clean-up was carried out and deleted
	s := openRunStore(t)
	deleted := storeCleanup(t, s, factory.Cleanup{Kind: factory.CleanupPrune})
	if err := s.DeleteCleanup(t.Context(), deleted); err != nil {
		t.Fatal(err)
	}

	// When storing another clean-up
	id := storeCleanup(t, s, factory.Cleanup{Kind: factory.CleanupPrune})

	// Then it gets an id of its own
	if id == deleted {
		t.Errorf("id = %d, the deleted clean-up's", id)
	}
}

func TestCreateActionJob_StoresAnActionOfNoRun(t *testing.T) {
	// Given an empty store
	s := openRunStore(t)

	// When an action of no run, run 0, is created
	id, err := s.CreateActionJob(t.Context(), 0, "", []byte(`{"Kind":"prune"}`), admitted.Add(time.Minute), admitted)
	// Then it is stored and can be taken
	if err != nil {
		t.Fatalf("create action of no run: %v", err)
	}
	job, ok, err := s.TakeActionJob(t.Context(), "local", []string{""})
	if err != nil || !ok || job.ID != id {
		t.Errorf("take = %+v, %t, %v; want action %d", job, ok, err, id)
	}
}
