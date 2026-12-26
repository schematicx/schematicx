package store

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/run"
)

func TestTicketComments_ARecordedCommentReadsPostedForItsTicketAndKindOnly(t *testing.T) {
	// Given G-1 with a run that recorded the skip comment on acme/widgets#8, twice
	s := openRunStore(t)
	runID, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, run.KindIssue))
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.RecordTicketComment(t.Context(), runID, "acme/widgets#8", "skip", admitted); err != nil {
			t.Fatalf("RecordTicketComment: %v", err)
		}
	}

	// When asking about the skip comment on #8 under another case, and other comments
	posted := map[string]bool{}
	for name, q := range map[string]struct{ key, kind string }{
		"skip on #8":       {"Acme/Widgets#8", "skip"},
		"other kind on #8": {"acme/widgets#8", "done"},
		"skip on #9":       {"acme/widgets#9", "skip"},
	} {
		got, err := s.TicketCommentPosted(t.Context(), runID, q.key, q.kind)
		if err != nil {
			t.Fatalf("TicketCommentPosted %s: %v", name, err)
		}
		posted[name] = got
	}

	// Then only the skip comment on #8 is posted
	want := map[string]bool{"skip on #8": true, "other kind on #8": false, "skip on #9": false}
	if diff := cmp.Diff(want, posted); diff != "" {
		t.Errorf("posted (-want +got):\n%s", diff)
	}
}
