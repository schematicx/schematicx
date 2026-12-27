package store

import (
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/run"
)

func TestTicketComments_ARecordedCommentReadsPostedForItsTicketKindAndMarkdownOnly(t *testing.T) {
	// Given G-1 with a run that recorded the skip comment "Skipped: A" on acme/widgets#8, twice
	s := openRunStore(t)
	runID, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, run.KindIssue))
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.RecordTicketComment(t.Context(), runID, "acme/widgets#8", "skip", "Skipped: A", admitted); err != nil {
			t.Fatalf("RecordTicketComment: %v", err)
		}
	}

	// When asking about that comment on #8 under another case, and other comments
	posted := map[string]bool{}
	for name, q := range map[string]struct{ key, kind, markdown string }{
		"skip A on #8":       {"Acme/Widgets#8", "skip", "Skipped: A"},
		"skip B on #8":       {"acme/widgets#8", "skip", "Skipped: B"},
		"other kind A on #8": {"acme/widgets#8", "done", "Skipped: A"},
		"skip A on #9":       {"acme/widgets#9", "skip", "Skipped: A"},
	} {
		got, err := s.TicketCommentPosted(t.Context(), runID, q.key, q.kind, q.markdown)
		if err != nil {
			t.Fatalf("TicketCommentPosted %s: %v", name, err)
		}
		posted[name] = got
	}

	// Then only the skip comment "Skipped: A" on #8 is posted
	want := map[string]bool{"skip A on #8": true, "skip B on #8": false, "other kind A on #8": false, "skip A on #9": false}
	if diff := cmp.Diff(want, posted); diff != "" {
		t.Errorf("posted (-want +got):\n%s", diff)
	}
}

func TestTicketCommentsMigration_KeepsTheWorkItemsGoingAndRecordsTheirComments(t *testing.T) {
	// Given a database at migration 0042 holding G-1 with a running run
	path := filepath.Join(t.TempDir(), "schematicx.db")
	s, _, err := open(t.Context(), path, migrationsUpTo(t, 42))
	if err != nil {
		t.Fatalf("open at 0042: %v", err)
	}
	if _, err := s.InsertWorkItem(t.Context(), newWorkItem("g", "acme/widgets", 7, admitted)); err != nil {
		t.Fatalf("insert work item: %v", err)
	}
	runID, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, run.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// When opening it with every migration, recording a comment for the run and ending it
	s, _ = openFS(t, path, migrationFiles)
	if err := s.RecordTicketComment(t.Context(), runID, "acme/widgets#8", "skip", "Skipped: A", admitted); err != nil {
		t.Fatalf("RecordTicketComment: %v", err)
	}
	posted, err := s.TicketCommentPosted(t.Context(), runID, "acme/widgets#8", "skip", "Skipped: A")
	if err != nil {
		t.Fatalf("TicketCommentPosted: %v", err)
	}
	if _, err := s.EndRun(t.Context(), runID, run.Done, "", admitted); err != nil {
		t.Fatalf("end run: %v", err)
	}

	// Then the comment reads posted and G-1's run is the one it had, now done
	if !posted {
		t.Error("TicketCommentPosted = false, want true")
	}
	if d := detail(t, s); d.Run == nil || d.Run.ID != runID || d.Run.Status != run.Done {
		t.Errorf("run = %+v, want run %d done", d.Run, runID)
	}
}
