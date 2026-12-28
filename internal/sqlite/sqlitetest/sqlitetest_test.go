package sqlitetest_test

import (
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/sqlite"
	"github.com/schematicx/schematicx/internal/sqlite/sqlitetest"
)

func TestPath_GivesEachTestItsOwnFile(t *testing.T) {
	// Given a work item written through the store on one copy
	first := sqlitetest.Path(t)
	firstStore := open(t, first)
	created := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	item := factory.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: 7, Author: "octocat", CreatedAt: created.Add(-time.Hour),
		}, factory.InProgress),
		Title: "Label the button", Station: "implement", CreatedAt: created,
	}
	if _, err := firstStore.InsertWorkItem(t.Context(), item); err != nil {
		t.Fatalf("insert work item: %v", err)
	}

	// When asking for a second copy
	second := sqlitetest.Path(t)
	items, err := open(t, second).ListWorkItems(t.Context())
	if err != nil {
		t.Fatalf("list work items: %v", err)
	}

	// Then the second copy is another file, without the work item
	if first == second {
		t.Errorf("both copies are %s, want two files", first)
	}
	if diff := cmp.Diff([]factory.WorkItem{}, items); diff != "" {
		t.Errorf("work items in the second copy (-want +got):\n%s", diff)
	}
}

func open(t *testing.T, path string) *sqlite.Store {
	t.Helper()
	s, err := sqlite.Open(t.Context(), path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}
