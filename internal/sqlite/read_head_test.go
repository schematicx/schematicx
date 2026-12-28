package sqlite

import (
	"errors"
	"testing"
)

func TestReadHead_AnswersTheLastHeadSetAndNoneBeforeIt(t *testing.T) {
	// Given a run of G-1 whose read head is first read unset, then set to abc123 and then to def456
	s := openRunStore(t)
	runID := startRun(t, s, 1)
	before, err := s.ReadHead(t.Context(), runID)
	if err != nil {
		t.Fatalf("read head before: %v", err)
	}

	// When setting its read head twice
	for _, head := range []string{"abc123", "def456"} {
		if err := s.SetReadHead(t.Context(), runID, head); err != nil {
			t.Fatalf("set read head %s: %v", head, err)
		}
	}

	// Then it had none before and answers the last one set
	if before != "" {
		t.Errorf("read head before = %q, want none", before)
	}
	got, err := s.ReadHead(t.Context(), runID)
	if err != nil {
		t.Fatalf("read head: %v", err)
	}
	if got != "def456" {
		t.Errorf("read head = %q, want def456", got)
	}
}

func TestReadHead_AnswersErrNotFoundForAnUnknownRun(t *testing.T) {
	// Given a store without run 99
	s := openRunStore(t)

	// When setting and reading run 99's read head
	setErr := s.SetReadHead(t.Context(), 99, "abc123")
	_, readErr := s.ReadHead(t.Context(), 99)

	// Then both answer ErrNotFound
	if !errors.Is(setErr, ErrNotFound) || !errors.Is(readErr, ErrNotFound) {
		t.Errorf("set err = %v, read err = %v, want ErrNotFound for both", setErr, readErr)
	}
}
