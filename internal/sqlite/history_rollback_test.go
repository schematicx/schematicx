package sqlite

import (
	"testing"

	"github.com/schematicx/schematicx/internal/factory"
)

// rejectHistory makes every insert into the work item history fail, as a full disk or a broken row would.
func rejectHistory(t *testing.T, s *Store) {
	t.Helper()
	if _, err := s.writer.ExecContext(t.Context(), `CREATE TRIGGER reject_history BEFORE INSERT ON work_item_history
		BEGIN SELECT RAISE(ABORT, 'history rejected'); END`); err != nil {
		t.Fatalf("create trigger: %v", err)
	}
}

func latestRunOfG1(t *testing.T, s *Store) (factory.Run, int) {
	t.Helper()
	runs, err := s.Runs(t.Context(), "G", 1)
	if err != nil || len(runs) == 0 {
		t.Fatalf("runs of G-1 = %v, %v", runs, err)
	}
	return runs[len(runs)-1], len(runs)
}

func TestHistoryWithAChange_RollsTheChangeBackWhenTheHistoryCannotBeAdded(t *testing.T) {
	history := &factory.HistoryEntry{At: admitted, Connection: "My laptop", Action: "acted", Reason: "Because"}
	for _, tc := range []struct {
		name string
		// given sets G-1 up and returns a run the change acts on.
		given func(t *testing.T, s *Store) int64
		// change makes the change with history.
		change func(t *testing.T, s *Store, runID int64) error
		// unchanged fails t unless G-1 is as given left it.
		unchanged func(t *testing.T, s *Store, runID int64)
	}{
		{
			name:  "retry",
			given: failedRun,
			change: func(t *testing.T, s *Store, runID int64) error {
				_, err := s.QueueRetry(t.Context(), "G", 1, runID, admitted, nil, "Look at the test.", history)
				return err
			},
			unchanged: func(t *testing.T, s *Store, _ int64) {
				if r, n := latestRunOfG1(t, s); n != 1 || r.Status != factory.RunFailed {
					t.Errorf("G-1 has %d runs, the latest %s; want only the failed one", n, r.Status)
				}
			},
		},
		{
			name:  "granted retry",
			given: failedRun,
			change: func(t *testing.T, s *Store, runID int64) error {
				_, err := s.QueueGrantedRetry(t.Context(), "G", 1, runID, "review", admitted, nil, history)
				return err
			},
			unchanged: func(t *testing.T, s *Store, runID int64) {
				if r, n := latestRunOfG1(t, s); n != 1 || r.Status != factory.RunFailed {
					t.Errorf("G-1 has %d runs, the latest %s; want only the failed one", n, r.Status)
				}
				if _, granted, err := s.CountedVisits(t.Context(), runID, "review", "limit"); err != nil || granted != 0 {
					t.Errorf("granted visits = %d, %v; want 0", granted, err)
				}
			},
		},
		{
			name:  "issue text",
			given: func(*testing.T, *Store) int64 { return 0 },
			change: func(t *testing.T, s *Store, _ int64) error {
				return s.SetIssueText(t.Context(), "G", 1, factory.IssueText{Title: "New title", Body: "New body"}, history)
			},
			unchanged: func(t *testing.T, s *Store, _ int64) {
				w, err := s.WorkItem(t.Context(), "G", 1)
				if err != nil || w.Title == "New title" || w.Body == "New body" {
					t.Errorf("G-1 = %q %q, %v; want its old title and body", w.Title, w.Body, err)
				}
			},
		},
		{
			name:  "reply",
			given: waitingRun,
			change: func(t *testing.T, s *Store, _ int64) error {
				_, _, err := s.ReplyToRun(t.Context(), "G", 1, "implement", 1, replyEntry(t, "Blue."), "Blue.", history)
				return err
			},
			unchanged: func(t *testing.T, s *Store, _ int64) {
				if _, _, err := s.ReplyToRun(t.Context(), "G", 1, "implement", 1, replyEntry(t, "Red."), "Red.", nil); err != nil {
					t.Errorf("a reply without history = %v, want it taken as the run still waits without one", err)
				}
			},
		},
		{
			name: "stopped run",
			given: func(t *testing.T, s *Store) int64 {
				return startRun(t, s, 1)
			},
			change: func(t *testing.T, s *Store, runID int64) error {
				_, _, err := s.EndRunWithHistory(t.Context(), runID, newEntry(t, factory.KindFailed), factory.RunFailed,
					"stopped via My laptop: Because", factory.Finish{}, admitted, history)
				return err
			},
			unchanged: func(t *testing.T, s *Store, _ int64) {
				if r, _ := latestRunOfG1(t, s); r.Status != factory.RunRunning {
					t.Errorf("G-1's run is %s, want still running", r.Status)
				}
			},
		},
		{
			name:  "ended work item",
			given: failedRun,
			change: func(t *testing.T, s *Store, _ int64) error {
				_, _, _, err := s.EndWorkItem(t.Context(), "G", 1, newEntry(t, factory.KindDone),
					factory.Finish{Summary: "Ended.", Next: factory.End}, admitted, history)
				return err
			},
			unchanged: func(t *testing.T, s *Store, _ int64) {
				w, err := s.WorkItem(t.Context(), "G", 1)
				if r, n := latestRunOfG1(t, s); err != nil || w.Ended || n != 1 || r.Status != factory.RunFailed {
					t.Errorf("G-1 ended %v with %d runs, the latest %s (%v); want not ended with its failed run", w.Ended,
						n, r.Status, err)
				}
			},
		},
		{
			name: "accepted head",
			given: func(t *testing.T, s *Store) int64 {
				runID := startRun(t, s, 1)
				if _, _, err := s.EndRunWithEntry(t.Context(), runID, newEntry(t, factory.KindDone), factory.RunDone, "",
					factory.Finish{Summary: "Approved.", ReviewedHead: "abc123"}, admitted); err != nil {
					t.Fatalf("finish review: %v", err)
				}
				return runID
			},
			change: func(t *testing.T, s *Store, runID int64) error {
				return s.MoveReviewedHead(t.Context(), runID, "abc123", "def456", func(factory.Run) bool { return true }, history)
			},
			unchanged: func(t *testing.T, s *Store, _ int64) {
				if r, _ := latestRunOfG1(t, s); r.Finish.ReviewedHead != "abc123" {
					t.Errorf("reviewed head = %q, want still abc123", r.Finish.ReviewedHead)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given G-1 set up for the change, and a store that rejects every history entry
			s := openRunStore(t)
			runID := tc.given(t, s)
			rejectHistory(t, s)

			// When the change is made with a history entry
			err := tc.change(t, s, runID)

			// Then it fails and G-1 is as it was
			if err == nil {
				t.Fatal("change = nil error, want the rejected history's error")
			}
			tc.unchanged(t, s, runID)
		})
	}
}
