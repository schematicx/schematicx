package gateway_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/gateway"
)

func TestPush_RefusesABranchThatIsNotTheWorkItemsOwnAndSendsNothing(t *testing.T) {
	t.Parallel()

	for _, other := range []string{"main", "schematicx/G-2-other-work"} {
		t.Run(other, func(t *testing.T) {
			t.Parallel()

			// Given a commit run 1 handed in
			gh, work := newGitHub(t)
			g, _, url := localGateway(t, gh, gateway.CopiesConfig{})
			head := commit(t, work, "work")
			handIn(t, g, work, url, 1, head)
			before := gh.refs(t)

			// When the gateway is asked to push it to a branch that is not the work item's
			err := g.Push(t.Context(), repo, 1, ref, other, head)

			// Then it refuses and GitHub's refs are as they were
			var notOwn *factory.NotWorkItemBranchError
			if !errors.As(err, &notOwn) {
				t.Errorf("Push() = %v, want a *factory.NotWorkItemBranchError", err)
			}
			if after := gh.refs(t); after != before {
				t.Errorf("GitHub's refs changed:\nbefore:\n%s\nafter:\n%s", before, after)
			}
		})
	}
}

func TestPush_RefusesACommitAnotherRunHandedInAndSendsNothing(t *testing.T) {
	t.Parallel()

	// Given a commit only run 2 handed in
	gh, work := newGitHub(t)
	g, _, url := localGateway(t, gh, gateway.CopiesConfig{})
	head := commit(t, work, "work")
	handIn(t, g, work, url, 2, head)
	before := gh.refs(t)

	// When the gateway is asked to push it for run 1
	err := g.Push(t.Context(), repo, 1, ref, branch, head)

	// Then it refuses and GitHub's refs are as they were
	var notRun *gateway.NotRunCommitError
	if !errors.As(err, &notRun) {
		t.Errorf("Push() = %v, want a *gateway.NotRunCommitError", err)
	}
	if after := gh.refs(t); after != before {
		t.Errorf("GitHub's refs changed:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

func TestPush_PushesTheRunsOwnCommitToTheWorkItemsBranch(t *testing.T) {
	t.Parallel()

	// Given a commit run 1 handed in
	gh, work := newGitHub(t)
	g, copies, url := localGateway(t, gh, gateway.CopiesConfig{})
	head := commit(t, work, "work")
	handIn(t, g, work, url, 1, head)

	// When the gateway pushes it to the work item's branch
	err := g.Push(t.Context(), repo, 1, ref, branch, head)
	// Then GitHub's branch and the copy's are at the commit
	if err != nil {
		t.Fatalf("Push() = %v", err)
	}
	for name, dir := range map[string]string{"GitHub": gh.path(repo), "the copy": copyOf(copies)} {
		if got := strings.TrimSpace(gitIn(t, dir, "rev-parse", "refs/heads/"+branch)); got != head {
			t.Errorf("%s's %s = %s, want %s", name, branch, got, head)
		}
	}
}

func TestPush_RefusesACommitThatIsNotAFastForward(t *testing.T) {
	t.Parallel()

	// Given GitHub's work item branch at a commit, and a commit run 1 handed in that does not descend from it
	gh, work := newGitHub(t)
	g, _, url := localGateway(t, gh, gateway.CopiesConfig{})
	theirs := commit(t, work, "theirs")
	gitIn(t, work, "push", "--quiet", "origin", theirs+":refs/heads/"+branch)
	gitIn(t, work, "reset", "--quiet", "--hard", "HEAD~1")
	ours := commit(t, work, "ours")
	handIn(t, g, work, url, 1, ours)

	// When the gateway pushes it
	err := g.Push(t.Context(), repo, 1, ref, branch, ours)

	// Then GitHub rejects it and its branch stays at its commit
	var rejected *factory.PushError
	if !errors.As(err, &rejected) {
		t.Errorf("Push() = %v, want a *factory.PushError", err)
	}
	if got := strings.TrimSpace(gitIn(t, gh.path(repo), "rev-parse", "refs/heads/"+branch)); got != theirs {
		t.Errorf("GitHub's %s = %s, want %s", branch, got, theirs)
	}
}

func TestPush_GivesTheRetryableErrorWhenGitHubIsGone(t *testing.T) {
	t.Parallel()

	// Given a commit run 1 handed in, and a GitHub that no longer answers
	gh, work := newGitHub(t)
	server := gh.serve(t, "key")
	g := newGateway(t, gateway.CopiesConfig{URL: func(r string) string { return server.URL + "/" + r + ".git" }, Token: staticTokenSource("key")})
	head := commit(t, work, "work")
	handIn(t, g, work, newServer(t, g)+"/"+repo+".git", 1, head)
	server.Close()

	// When the gateway pushes it
	err := g.Push(t.Context(), repo, 1, ref, branch, head)

	// Then the error is the gateway's retryable one
	var unreachable *gateway.UnreachableError
	if !errors.As(err, &unreachable) {
		t.Errorf("Push() = %v, want a *gateway.UnreachableError", err)
	}
}
