package workitem_test

import (
	"testing"

	"github.com/schematicx/schematicx/internal/workitem"
)

func TestHistoryEntryText_NamesTheConnectionTheActionAndTheReason(t *testing.T) {
	// Given a retry made over the connection "Claude on my laptop"
	h := workitem.HistoryEntry{
		Connection: "Claude on my laptop", Action: workitem.ActionRetried, Reason: "PR #307 is merged",
	}

	// When writing it as a line
	text := h.Text()

	// Then it reads via the connection, the action and the reason
	if want := "via Claude on my laptop: retried — PR #307 is merged"; text != want {
		t.Errorf("Text = %q, want %q", text, want)
	}
}
