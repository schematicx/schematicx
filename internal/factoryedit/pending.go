package factoryedit

import (
	"cmp"
	"context"
	"fmt"
	"regexp"
	"slices"
)

// PendingEdit is an open edit pull request of a factory.
type PendingEdit struct {
	PullRequest int
	URL         string
}

// editBranch is factory-edit/<key>-<n>; the greedy key makes factory-edit/a-b-1 a-b's, never a's.
var editBranch = regexp.MustCompile(`^` + regexp.QuoteMeta(editBranchPrefix) + `(.+)-[0-9]+$`)

// editKey answers the factory key of an edit pull request's head branch, and false for a branch of another shape.
func editKey(head string) (string, bool) {
	m := editBranch.FindStringSubmatch(head)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// PendingEdits answers the open factory-edit/<key>-<n> pull requests of the definition's GitHub repository by factory
// key, each key's ordered by number. A folder-saved definition has none and GitHub is not asked then. Recreates
// PendingFactoryEdits.byFactory of the Kotlin application.
func (e *Editor) PendingEdits(ctx context.Context) (map[string][]PendingEdit, error) {
	if e.SaveBy(ctx) == SaveByFolder {
		return map[string][]PendingEdit{}, nil
	}
	if e.github == nil {
		return nil, fmt.Errorf("list pending factory edits: no GitHub client")
	}
	c, err := e.clone(ctx)
	if err != nil {
		return nil, fmt.Errorf("list pending factory edits: %w", err)
	}
	open, err := e.github.ListOpenPullRequests(ctx, c.repo)
	if err != nil {
		return nil, fmt.Errorf("list pending factory edits: %w", err)
	}
	pending := map[string][]PendingEdit{}
	for _, pr := range open {
		if key, ok := editKey(pr.HeadRef); ok {
			pending[key] = append(pending[key], PendingEdit{PullRequest: pr.Number, URL: pr.URL})
		}
	}
	for _, edits := range pending {
		slices.SortFunc(edits, func(x, y PendingEdit) int { return cmp.Compare(x.PullRequest, y.PullRequest) })
	}
	return pending, nil
}
