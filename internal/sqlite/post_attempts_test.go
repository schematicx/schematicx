package sqlite

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
)

func TestSubissueAttempt_AnswersALaterRunOfTheSameWorkItemUntilItIsDeleted(t *testing.T) {
	// Given a run of G-1 that stored an attempt for the task "Add"
	s := openRunStore(t)
	first, later := startRun(t, s, 1), startRun(t, s, 1)
	want := factory.SubissueAttempt{Title: "Add", ID: "a1", After: "acme/widgets#7"}
	if err := s.SaveSubissueAttempt(t.Context(), first, want); err != nil {
		t.Fatal(err)
	}

	// When a later run of G-1 reads it, deletes it and reads it again
	before, found, err := s.SubissueAttempt(t.Context(), later, "Add")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSubissueAttempt(t.Context(), later, "Add"); err != nil {
		t.Fatal(err)
	}
	_, foundAfter, err := s.SubissueAttempt(t.Context(), later, "Add")
	if err != nil {
		t.Fatal(err)
	}

	// Then it answers the attempt before the delete and none after it
	if diff := cmp.Diff(want, before); !found || foundAfter || diff != "" {
		t.Errorf("found = %t, after the delete %t, attempt (-want +got):\n%s", found, foundAfter, diff)
	}
}

func TestCommentAttempt_AnswersTheAttemptForItsRunAlone(t *testing.T) {
	// Given a run that saved an attempt to comment on PR #12
	s := openRunStore(t)
	runID, other := startRun(t, s, 1), startRun(t, s, 1)
	want := factory.CommentAttempt{PR: 12, Text: "hi", AfterID: 7}
	if err := s.SaveCommentAttempt(t.Context(), runID, want); err != nil {
		t.Fatal(err)
	}

	// When reading it for that run and for another
	got, found, err := s.CommentAttempt(t.Context(), runID, 12, "hi")
	if err != nil {
		t.Fatal(err)
	}
	_, foundOther, err := s.CommentAttempt(t.Context(), other, 12, "hi")
	if err != nil {
		t.Fatal(err)
	}

	// Then that run has the attempt and the other none
	if diff := cmp.Diff(want, got); !found || foundOther || diff != "" {
		t.Errorf("found = %t, for the other run %t, attempt (-want +got):\n%s", found, foundOther, diff)
	}
}

// commentEntryCount is how many comment entries run runID holds.
func commentEntryCount(t *testing.T, s *Store, runID int64) int {
	t.Helper()
	entries, err := s.RunEntries(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range entries {
		if e.Kind == factory.KindComment {
			n++
		}
	}
	return n
}

func TestRecordComment_AddsTheEntryAndForgetsTheAttempt(t *testing.T) {
	// Given a run that saved an attempt to comment on PR #12
	s := openRunStore(t)
	runID := startRun(t, s, 1)
	attempt := factory.CommentAttempt{PR: 12, Text: "hi", AfterID: 7}
	if err := s.SaveCommentAttempt(t.Context(), runID, attempt); err != nil {
		t.Fatal(err)
	}

	// When recording its comment
	_, err := s.RecordComment(t.Context(), runID, attempt, newEntry(t, factory.KindComment))
	if err != nil {
		t.Fatal(err)
	}

	// Then the run holds one comment entry and no attempt
	_, found, err := s.CommentAttempt(t.Context(), runID, 12, "hi")
	if n := commentEntryCount(t, s, runID); err != nil || n != 1 || found {
		t.Errorf("%d comment entries, attempt found = %t, %v; want 1 and no attempt", n, found, err)
	}
}

func TestRecordComment_AddsNoEntryWhenTheAttemptCannotBeForgotten(t *testing.T) {
	// Given a run that saved an attempt to comment on PR #12, in a database that refuses to delete it
	s := openRunStore(t)
	runID := startRun(t, s, 1)
	attempt := factory.CommentAttempt{PR: 12, Text: "hi", AfterID: 7}
	if err := s.SaveCommentAttempt(t.Context(), runID, attempt); err != nil {
		t.Fatal(err)
	}
	_, err := s.writer.ExecContext(t.Context(), "CREATE TRIGGER keep_attempts BEFORE DELETE ON comment_attempts "+
		"BEGIN SELECT RAISE(ABORT, 'kept'); END")
	if err != nil {
		t.Fatal(err)
	}

	// When recording its comment
	_, err = s.RecordComment(t.Context(), runID, attempt, newEntry(t, factory.KindComment))

	// Then it fails and the run holds no comment entry
	if n := commentEntryCount(t, s, runID); err == nil || n != 0 {
		t.Errorf("err = %v with %d comment entries, want an error and none", err, n)
	}
}
