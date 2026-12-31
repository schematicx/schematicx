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
	if err := s.SaveSubissueAttempt(t.Context(), first, "Add", "a1"); err != nil {
		t.Fatal(err)
	}

	// When a later run of G-1 reads it, deletes it and reads it again
	before, err := s.SubissueAttempt(t.Context(), later, "Add")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSubissueAttempt(t.Context(), later, "Add"); err != nil {
		t.Fatal(err)
	}
	after, err := s.SubissueAttempt(t.Context(), later, "Add")
	if err != nil {
		t.Fatal(err)
	}

	// Then it answers the attempt before the delete and none after it
	if before != "a1" || after != "" {
		t.Errorf("attempts = %q then %q, want a1 then none", before, after)
	}
}

func TestCommentAttempt_AnswersTheAttemptAsLastSavedForItsRunAlone(t *testing.T) {
	// Given a run that saved an attempt to comment on PR #12, and then saved it as recorded
	s := openRunStore(t)
	runID, other := startRun(t, s, 1), startRun(t, s, 1)
	want := factory.CommentAttempt{PR: 12, Text: "hi", AfterID: 7}
	for _, recorded := range []bool{false, true} {
		want.Recorded = recorded
		if err := s.SaveCommentAttempt(t.Context(), runID, want); err != nil {
			t.Fatal(err)
		}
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

	// Then that run has the recorded attempt and the other none
	if diff := cmp.Diff(want, got); !found || foundOther || diff != "" {
		t.Errorf("found = %t, for the other run %t, attempt (-want +got):\n%s", found, foundOther, diff)
	}
}
