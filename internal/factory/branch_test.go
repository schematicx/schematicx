package factory

import (
	"strings"
	"testing"
)

func TestSlugFor_FormsALowercaseSlugOrFallsBackToIssue(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, title, want string
	}{
		{"lowercases and joins words with dashes", "Label the Save button!", "label-the-save-button"},
		{"keeps digits inside words", "Fix v2 API", "fix-v2-api"},
		{"cuts at 30 characters without a trailing dash", "Make the widget list sortable by name", "make-the-widget-list-sortable"},
		{"an all-digit title is not an all-digit slug", "2026", "issue"},
		{"a digits and symbols title is not an all-digit slug", "1 / 2 - 3", "issue"},
		{"a symbol-only title still gives a slug", "!!! ???", "issue"},
		{"drops letters outside ASCII", "Café menü", "caf-men"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given the title tt.title

			// When making its slug
			got := slugFor(tt.title)

			// Then it is tt.want
			if got != tt.want {
				t.Errorf("slugFor(%q) = %q, want %q", tt.title, got, tt.want)
			}
		})
	}
}

func TestSlugFor_IsAtMost30CharactersAndDoesNotEndInADash(t *testing.T) {
	t.Parallel()

	// Given a title whose 30th character falls right after a word
	title := strings.Repeat("abcd ", 10)

	// When making its slug
	got := slugFor(title)

	// Then it is at most 30 characters and does not end in a dash
	if len(got) > 30 || strings.HasSuffix(got, "-") {
		t.Errorf("slugFor(%q) = %q, want at most 30 characters and no trailing dash", title, got)
	}
}

func TestBranchFor_IsTheSchematicxPrefixTheRefAndTheSlug(t *testing.T) {
	t.Parallel()

	// Given work item G-1 titled "Label the button"

	// When naming its branch
	got := BranchFor("G-1", "Label the button")

	// Then it is schematicx/G-1-label-the-button
	if got != "schematicx/G-1-label-the-button" {
		t.Errorf("BranchFor = %q, want schematicx/G-1-label-the-button", got)
	}
}

func TestBranchFor_PutsIssueBeforeASlugShapedLikeASpawnsBranch(t *testing.T) {
	t.Parallel()

	// Given work item G-1 titled like a spawn's branch

	// When naming its branch
	got := BranchFor("G-1", "Spawn review 2")

	// Then the slug starts with issue, so it is not taken for a spawn's branch
	if got != "schematicx/G-1-issue-spawn-review-2" {
		t.Errorf("BranchFor = %q, want schematicx/G-1-issue-spawn-review-2", got)
	}
}

func TestIsWorkItemBranch_TakesOnlyTheRefsOwnBranch(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, branch string
		want         bool
	}{
		{"the work item's own branch", "schematicx/G-1-the-button", true},
		{"a spawned agent's branch", "schematicx/G-1-spawn-implement-1", false},
		{"the branch of a ref that shares its start", "schematicx/G-12-other-work", false},
		{"the bare prefix", "schematicx/G-1-", false},
		{"a branch outside the factory", "main", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given the branch tt.branch

			// When asking whether it is G-1's own branch
			got := IsWorkItemBranch(tt.branch, "G-1")

			// Then the answer is tt.want
			if got != tt.want {
				t.Errorf("IsWorkItemBranch(%q, G-1) = %v, want %v", tt.branch, got, tt.want)
			}
		})
	}
}
