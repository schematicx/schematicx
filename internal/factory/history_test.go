package factory_test

import (
	"testing"

	"github.com/schematicx/schematicx/internal/factory"
)

func TestHistoryEntryText_NamesTheConnectionTheActionAndTheReason(t *testing.T) {
	// Given a retry made over the connection "Claude on my laptop"
	h := factory.HistoryEntry{
		Connection: "Claude on my laptop", Action: factory.ActionRetried, Reason: "PR #307 is merged",
	}

	// When writing it as a line
	text := h.Text()

	// Then it reads via the connection, the action and the reason
	if want := "via Claude on my laptop: retried — PR #307 is merged"; text != want {
		t.Errorf("Text = %q, want %q", text, want)
	}
}
