package store

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/workitem"
)

var admitted = time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)

func newWorkItem(factory, repo string, issue int, created time.Time) workitem.WorkItem {
	return workitem.WorkItem{
		Factory:        factory,
		Letter:         strings.ToUpper(factory),
		Repo:           repo,
		Issue:          issue,
		Title:          "Issue title",
		Body:           "Issue body",
		Author:         "octocat",
		IssueCreatedAt: created.Add(-time.Hour),
		Station:        "implement",
		CreatedAt:      created,
	}
}

func countWorkItems(t *testing.T, s *Store) int {
	t.Helper()
	var rows int
	if err := s.reader.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM work_items").Scan(&rows); err != nil {
		t.Fatalf("count: %v", err)
	}
	return rows
}

func TestInsertWorkItem_NumbersEachFactoryFromOne(t *testing.T) {
	// Given a freshly migrated database
	s, _ := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), migrationFiles)

	// When inserting two work items for factory g and one for factory h
	var got []int
	for i, factory := range []string{"g", "g", "h"} {
		n, err := s.InsertWorkItem(t.Context(), newWorkItem(factory, "acme/widgets", i+1, admitted))
		if err != nil {
			t.Fatalf("insert %d: %v", i, err)
		}
		got = append(got, n)
	}

	// Then the numbers are 1, 2 and 1
	if diff := cmp.Diff([]int{1, 2, 1}, got); diff != "" {
		t.Errorf("numbers (-want +got):\n%s", diff)
	}
}

func TestInsertWorkItem_RefusesTheSameRepoAndIssueTwice(t *testing.T) {
	// Given a stored work item for acme/widgets#7
	s, _ := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), migrationFiles)
	if _, err := s.InsertWorkItem(t.Context(), newWorkItem("g", "acme/widgets", 7, admitted)); err != nil {
		t.Fatalf("first insert: %v", err)
	}

	// When inserting acme/widgets#7 again
	_, err := s.InsertWorkItem(t.Context(), newWorkItem("h", "acme/widgets", 7, admitted))

	// Then it fails and one row remains
	if err == nil {
		t.Error("second insert succeeded, want an error")
	}
	if rows := countWorkItems(t, s); rows != 1 {
		t.Errorf("rows = %d, want 1", rows)
	}
}

func TestInsertWorkItem_NeverReusesANumberAfterItsRowIsGone(t *testing.T) {
	// Given factory g's work item 1, deleted
	s, _ := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), migrationFiles)
	if _, err := s.InsertWorkItem(t.Context(), newWorkItem("g", "acme/widgets", 1, admitted)); err != nil {
		t.Fatalf("first insert: %v", err)
	}
	if _, err := s.writer.ExecContext(t.Context(), "DELETE FROM work_items"); err != nil {
		t.Fatalf("delete: %v", err)
	}

	// When inserting another work item for g
	n, err := s.InsertWorkItem(t.Context(), newWorkItem("g", "acme/widgets", 2, admitted))
	if err != nil {
		t.Fatalf("second insert: %v", err)
	}

	// Then its number is 2
	if n != 2 {
		t.Errorf("number = %d, want 2", n)
	}
}

func TestInsertWorkItem_GoesOnCountingALetterThatMovesToAnotherFactory(t *testing.T) {
	// Given work item G-1 of factory gizmo, whose letter G then goes to factory gauge
	s, _ := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), migrationFiles)
	gizmo := newWorkItem("gizmo", "acme/widgets", 1, admitted)
	gizmo.Letter = "G"
	if _, err := s.InsertWorkItem(t.Context(), gizmo); err != nil {
		t.Fatalf("first insert: %v", err)
	}
	gauge := newWorkItem("gauge", "acme/widgets", 2, admitted.Add(time.Minute))
	gauge.Letter = "g"

	// When inserting gauge's first work item and listing them all
	if _, err := s.InsertWorkItem(t.Context(), gauge); err != nil {
		t.Fatalf("second insert: %v", err)
	}
	items, err := s.ListWorkItems(t.Context())
	if err != nil {
		t.Fatalf("list: %v", err)
	}

	// Then gauge's is G-2 and gizmo's keeps G-1
	var refs []string
	for _, w := range items {
		refs = append(refs, w.Ref())
	}
	if diff := cmp.Diff([]string{"G-2", "G-1"}, refs); diff != "" {
		t.Errorf("references (-want +got):\n%s", diff)
	}
}

func TestHasWorkItem_FindsTheRepoSpelledInAnotherCase(t *testing.T) {
	// Given a stored work item for acme/widgets#7
	s, _ := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), migrationFiles)
	if _, err := s.InsertWorkItem(t.Context(), newWorkItem("g", "acme/widgets", 7, admitted)); err != nil {
		t.Fatalf("insert: %v", err)
	}

	// When asking for Acme/Widgets#7
	found, err := s.HasWorkItem(t.Context(), "Acme/Widgets", 7)

	// Then it is found
	if err != nil || !found {
		t.Errorf("HasWorkItem = %t, %v; want true, nil", found, err)
	}
}

func TestHasWorkItem_FindsOnlyTheStoredRepoAndIssue(t *testing.T) {
	// Given a stored work item for acme/widgets#7
	s, _ := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), migrationFiles)
	if _, err := s.InsertWorkItem(t.Context(), newWorkItem("g", "acme/widgets", 7, admitted)); err != nil {
		t.Fatalf("insert: %v", err)
	}

	// When asking for it, another issue and another repo
	stored, errStored := s.HasWorkItem(t.Context(), "acme/widgets", 7)
	otherIssue, errIssue := s.HasWorkItem(t.Context(), "acme/widgets", 8)
	otherRepo, errRepo := s.HasWorkItem(t.Context(), "acme/gadgets", 7)

	// Then only the stored one is found
	for _, err := range []error{errStored, errIssue, errRepo} {
		if err != nil {
			t.Fatalf("has work item: %v", err)
		}
	}
	if !stored || otherIssue || otherRepo {
		t.Errorf("stored, other issue, other repo = %t, %t, %t; want true, false, false", stored, otherIssue, otherRepo)
	}
}

func TestListWorkItems_ReturnsEveryFieldNewestFirst(t *testing.T) {
	// Given a work item admitted at 10:00 and one admitted at 11:00
	s, _ := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), migrationFiles)
	older := newWorkItem("g", "acme/widgets", 1, admitted)
	newer := newWorkItem("h", "acme/gadgets", 2, admitted.Add(time.Hour))
	for _, w := range []workitem.WorkItem{older, newer} {
		if _, err := s.InsertWorkItem(t.Context(), w); err != nil {
			t.Fatalf("insert: %v", err)
		}
	}

	// When listing work items
	got, err := s.ListWorkItems(t.Context())
	if err != nil {
		t.Fatalf("list: %v", err)
	}

	// Then both come back numbered, the 11:00 one first
	older.Number, newer.Number = 1, 1
	if diff := cmp.Diff([]workitem.WorkItem{newer, older}, got); diff != "" {
		t.Errorf("work items (-want +got):\n%s", diff)
	}
}

func TestListWorkItems_OrdersTheSameAdmissionTimeByInsertion(t *testing.T) {
	// Given two work items admitted at the same second
	s, _ := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), migrationFiles)
	for issue := 1; issue <= 2; issue++ {
		if _, err := s.InsertWorkItem(t.Context(), newWorkItem("g", "acme/widgets", issue, admitted)); err != nil {
			t.Fatalf("insert: %v", err)
		}
	}

	// When listing work items
	got, err := s.ListWorkItems(t.Context())
	if err != nil {
		t.Fatalf("list: %v", err)
	}

	// Then the later insert comes first
	var numbers []int
	for _, w := range got {
		numbers = append(numbers, w.Number)
	}
	if diff := cmp.Diff([]int{2, 1}, numbers); diff != "" {
		t.Errorf("numbers (-want +got):\n%s", diff)
	}
}
