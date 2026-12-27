package worktree

import (
	"os/exec"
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

func TestFindBranch_DoesNotTakeTheBranchOfARefThatSharesItsStart(t *testing.T) {
	t.Parallel()

	// Given a clone whose only work item branch is G-12's
	clone := t.TempDir()
	for _, args := range [][]string{
		{"init", "--quiet"},
		{"-c", "user.name=test", "-c", "user.email=test", "commit", "--quiet", "--allow-empty", "-m", "init"},
		{"branch", "schematicx/G-12-other-work"},
	} {
		if out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", clone}, args...)...).
			CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	// When finding G-1's branch and G-12's
	g1, err1 := FindBranch(t.Context(), clone, "G-1")
	g12, err12 := FindBranch(t.Context(), clone, "G-12")

	// Then G-1 has none and G-12 has its own
	if err1 != nil || g1 != "" {
		t.Errorf("FindBranch(G-1) = %q, %v; want none", g1, err1)
	}
	if err12 != nil || g12 != "schematicx/G-12-other-work" {
		t.Errorf("FindBranch(G-12) = %q, %v; want schematicx/G-12-other-work", g12, err12)
	}
}

func TestFindBranch_SkipsTheBranchesOfSpawnedAgents(t *testing.T) {
	t.Parallel()

	// Given a clone with G-1's branch and, sorting before it, branches of its spawned implement and review agents
	clone := t.TempDir()
	for _, args := range [][]string{
		{"init", "--quiet"},
		{"-c", "user.name=test", "-c", "user.email=test", "commit", "--quiet", "--allow-empty", "-m", "init"},
		{"branch", "schematicx/G-1-spawn-implement-1"},
		{"branch", "schematicx/G-1-spawn-code-review-12"},
		{"branch", "schematicx/G-1-the-button"},
	} {
		if out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", clone}, args...)...).
			CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	// When finding G-1's branch
	got, err := FindBranch(t.Context(), clone, "G-1")

	// Then it is the work item's own branch
	if err != nil || got != "schematicx/G-1-the-button" {
		t.Errorf("FindBranch(G-1) = %q, %v; want schematicx/G-1-the-button", got, err)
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
