package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/usage"
)

func TestRecordPullRequestSize_KeepsTheFirstSizeOfAPullRequest(t *testing.T) {
	// Given a stored size of acme/widgets#7
	s, _ := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), migrationFiles)
	first := usage.PullRequestSize{
		Repo: "acme/widgets", Number: 7, MergeCommit: "aaa", Title: "Add x",
		MergedAt: time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC), ChangedLines: 12,
	}
	if err := s.RecordPullRequestSize(t.Context(), first); err != nil {
		t.Fatalf("record: %v", err)
	}

	// When recording another size of the same pull request
	second := first
	second.MergeCommit, second.Title, second.ChangedLines = "bbb", "Add y", 40
	if err := s.RecordPullRequestSize(t.Context(), second); err != nil {
		t.Fatalf("record again: %v", err)
	}

	// Then the first size is the one stored
	got, err := s.PullRequestSize(t.Context(), "acme/widgets", 7)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if diff := cmp.Diff(first, got); diff != "" {
		t.Errorf("size (-want +got):\n%s", diff)
	}
}

func TestPullRequestSize_AnswersNotFoundForAPullRequestWithoutSize(t *testing.T) {
	// Given a freshly migrated database
	s, _ := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), migrationFiles)

	// When reading the size of a pull request never measured
	_, err := s.PullRequestSize(t.Context(), "acme/widgets", 7)

	// Then the error is ErrNotFound
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}
