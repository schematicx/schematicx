package gateway_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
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

	// Given a commit only run 2 handed in, and run 1 granted
	gh, work := newGitHub(t)
	g, _, url := localGateway(t, gh, gateway.CopiesConfig{})
	head := commit(t, work, "work")
	handIn(t, g, work, url, 2, head)
	grantRun(t, g, 1)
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

func TestPush_RemovesTheRunsRefOnceGitHubHasTheCommit(t *testing.T) {
	t.Parallel()

	// Given a commit run 1 handed in
	gh, work := newGitHub(t)
	g, copies, url := localGateway(t, gh, gateway.CopiesConfig{})
	head := commit(t, work, "work")
	handIn(t, g, work, url, 1, head)

	// When the gateway pushes it to the work item's branch
	err := g.Push(t.Context(), repo, 1, ref, branch, head)
	// Then the copy no longer has the run's ref
	if err != nil {
		t.Fatalf("Push() = %v", err)
	}
	if refs := gitIn(t, copyOf(copies), "for-each-ref", gateway.RunPlace(1)); refs != "" {
		t.Errorf("run 1's refs = %q, want none", refs)
	}
}

// failingLater is a token source that gives key until fail is set, and an error after.
type failingLater struct {
	key  string
	fail atomic.Bool
}

func (f *failingLater) Token(context.Context) (string, error) {
	if f.fail.Load() {
		return "", errors.New("the token file is gone")
	}
	return f.key, nil
}

func TestPush_AnswersNoAccessNamingTheRepoWhenTheKeyCannotBeRead(t *testing.T) {
	t.Parallel()

	// Given a commit run 1 handed in, and then the GitHub key no longer readable
	gh, work := newGitHub(t)
	server := gh.serve(t, "key")
	token := &failingLater{key: "key"}
	g := newGateway(t, gateway.CopiesConfig{URL: func(r string) string { return server.URL + "/" + r + ".git" }, Token: token})
	head := commit(t, work, "work")
	handIn(t, g, work, newServer(t, g)+"/"+repo+".git", 1, head)
	token.fail.Store(true)

	// When the gateway pushes it
	err := g.Push(t.Context(), repo, 1, ref, branch, head)

	// Then the error is no access to the repo
	var noAccess *gateway.NoAccessError
	if !errors.As(err, &noAccess) || noAccess.Repo != repo {
		t.Errorf("Push() = %v, want a *gateway.NoAccessError for %s", err, repo)
	}
}

func TestPush_RefusesACommitOfARunThatEndedAfterHandingItInAndSendsNothing(t *testing.T) {
	t.Parallel()

	// Given a commit run 1 handed in, after which the run ended
	gh, work := newGitHub(t)
	g, _, url := localGateway(t, gh, gateway.CopiesConfig{})
	head := commit(t, work, "work")
	handIn(t, g, work, url, 1, head)
	if err := g.EndRun(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	before := gh.refs(t)

	// When the gateway is asked to push it for run 1
	err := g.Push(t.Context(), repo, 1, ref, branch, head)

	// Then it refuses for want of a live grant and GitHub's refs are as they were
	var refused *gateway.NotGrantedError
	if !errors.As(err, &refused) || !strings.Contains(refused.Missing, "live grant") {
		t.Errorf("Push() = %v, want a *gateway.NotGrantedError naming a live grant", err)
	}
	if after := gh.refs(t); after != before {
		t.Errorf("GitHub's refs changed:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}
