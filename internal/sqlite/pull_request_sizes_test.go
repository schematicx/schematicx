package sqlite

import (
	"errors"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/usage"
)

func TestRecordPullRequestSize_KeepsTheFirstSizeOfAPullRequest(t *testing.T) {
	// Given a stored size of acme/widgets#7
	s := openMigrated(t)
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
	s := openMigrated(t)

	// When reading the size of a pull request never measured
	_, err := s.PullRequestSize(t.Context(), "acme/widgets", 7)

	// Then the error is ErrNotFound
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestUnmeasuredPullRequests_ListsThePullRequestsOfTheGivenReposThatHaveNoSize(t *testing.T) {
	// Given work items with PR acme/widgets#7, measured, Acme/Widgets#8 and other/repo#9, both unmeasured, and one
	// acme/widgets work item without a PR
	s := openMigrated(t)
	for i, item := range []struct {
		repo string
		pr   any
	}{{"acme/widgets", 7}, {"Acme/Widgets", 8}, {"other/repo", 9}, {"acme/widgets", nil}} {
		number, err := s.InsertWorkItem(t.Context(), newWorkItem("g", item.repo, i+1, admitted))
		if err != nil {
			t.Fatalf("insert: %v", err)
		}
		if _, err := s.writer.ExecContext(t.Context(), "UPDATE work_items SET pr_number = ? WHERE number = ?",
			item.pr, number); err != nil {
			t.Fatalf("set PR: %v", err)
		}
	}
	if err := s.RecordPullRequestSize(t.Context(), usage.PullRequestSize{
		Repo: "acme/widgets", Number: 7, MergeCommit: "aaa", Title: "Add x", MergedAt: admitted,
	}); err != nil {
		t.Fatalf("record: %v", err)
	}

	// When listing the unmeasured pull requests of acme/widgets
	got, err := s.UnmeasuredPullRequests(t.Context(), []string{"acme/widgets"})
	if err != nil {
		t.Fatalf("list: %v", err)
	}

	// Then only Acme/Widgets#8 is listed
	if diff := cmp.Diff(map[string][]int{"Acme/Widgets": {8}}, got); diff != "" {
		t.Errorf("unmeasured (-want +got):\n%s", diff)
	}
}

func TestLatestRunOfPullRequest_AnswersTheRunAndRefOfTheWorkItemWithThePullRequest(t *testing.T) {
	// Given g-1 with PR acme/widgets#7 and g-2 with PR acme/widgets#8, each with a run
	s := openMigrated(t)
	runs := map[int]int64{}
	for i, pr := range []int{7, 8} {
		number := i + 1
		if _, err := s.InsertWorkItem(t.Context(), newWorkItem("g", "acme/widgets", number, admitted)); err != nil {
			t.Fatalf("insert: %v", err)
		}
		if _, err := s.writer.ExecContext(t.Context(), "UPDATE work_items SET pr_number = ? WHERE number = ?",
			pr, number); err != nil {
			t.Fatalf("set PR: %v", err)
		}
		runID, _, err := s.StartRun(t.Context(), "g", number, admitted, newEntry(t, factory.KindIssue))
		if err != nil {
			t.Fatalf("start run: %v", err)
		}
		runs[number] = runID
	}

	// When reading the latest run of Acme/Widgets#8
	runID, ref, err := s.LatestRunOfPullRequest(t.Context(), "Acme/Widgets", 8)
	// Then it is g-2's run
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if want := factory.Ref("g", 2); runID != runs[2] || ref != want {
		t.Errorf("run, ref = %d, %q; want %d, %q", runID, ref, runs[2], want)
	}
}

func TestLatestRunOfPullRequest_AnswersNotFoundForAPullRequestOfAWorkItemWithoutARun(t *testing.T) {
	// Given g-1 with PR acme/widgets#7 and no run
	s := openMigrated(t)
	if _, err := s.InsertWorkItem(t.Context(), newWorkItem("g", "acme/widgets", 1, admitted)); err != nil {
		t.Fatalf("insert: %v", err)
	}
	if _, err := s.writer.ExecContext(t.Context(), "UPDATE work_items SET pr_number = 7 WHERE number = 1"); err != nil {
		t.Fatalf("set PR: %v", err)
	}

	// When reading the latest run of acme/widgets#7
	_, _, err := s.LatestRunOfPullRequest(t.Context(), "acme/widgets", 7)

	// Then the error is ErrNotFound
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}
