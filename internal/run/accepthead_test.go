package run_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/schematicx/schematicx/internal/run"
)

// headGitHub is a fake GitHub for acme/widgets with PR #12 open at head, and each commit of trees with that tree.
type headGitHub struct {
	mu    sync.Mutex
	head  string
	trees map[string]string
}

func (g *headGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	switch path := r.URL.Path; {
	case path == "/repos/acme/widgets/pulls/12":
		pr := ghPull(12, "open", false)
		pr["head"] = map[string]any{"sha": g.head}
		_ = json.NewEncoder(w).Encode(pr)
	case path == "/repos/acme/widgets/pulls/12/reviews":
		_, _ = w.Write([]byte(`[]`))
	case strings.HasPrefix(path, "/repos/acme/widgets/git/commits/"):
		tree, ok := g.trees[strings.TrimPrefix(path, "/repos/acme/widgets/git/commits/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"tree": map[string]any{"sha": tree}})
	default:
		http.NotFound(w, r)
	}
}

func (g *headGitHub) moveHead(head string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.head = head
}

// acceptFixture is G-1 with PR #12, whose main-line review finished with reviewArgs while PR #12's head was abc123
// (tree t1); afterwards the head is head. Commit def456 has tree t1 and commit fff999 tree t2.
func acceptFixture(t *testing.T, reviewArgs, head string) fixture {
	t.Helper()
	f := newFixture(t, "")
	withMainLineReview(t, f, 0)
	gh := &headGitHub{head: "abc123", trees: map[string]string{"abc123": "t1", "def456": "t1", "fff999": "t2"}}
	f.runner.Pulls = githubClient(t, gh)
	scriptedClaude(t, "finish '"+reviewArgs+"'", "finish_ok")
	runOnce(t, f.runner)
	gh.moveHead(head)
	return f
}

// latestReviewedHead is the reviewed head of G-1's latest finished review, as the merge gate reads it.
func latestReviewedHead(t *testing.T, f fixture) string {
	t.Helper()
	latest, ok := run.LatestReview(runsOfG1(t, f), func(station string) bool { return station == "review" })
	if !ok {
		t.Fatal("G-1 has no finished review")
	}
	return latest.Finish.ReviewedHead
}

func TestAcceptHead_MovesThePassingReviewToANewHeadWithTheSameTree(t *testing.T) {
	// Given G-1 whose review passed at head abc123 (tree t1), and PR #12 now at def456 with the same tree t1
	f := acceptFixture(t, passArgs, "def456")

	// When accepting G-1's head
	accepted, err := f.runner.AcceptHead(t.Context(), "G", 1, nil)
	if err != nil {
		t.Fatalf("AcceptHead: %v", err)
	}

	// Then it answers abc123 to def456, and the latest review's reviewed head is def456
	if want := (run.AcceptedHead{PR: 12, Old: "abc123", New: "def456", Tree: "t1"}); accepted != want {
		t.Errorf("accepted = %+v, want %+v", accepted, want)
	}
	if got := latestReviewedHead(t, f); got != "def456" {
		t.Errorf("reviewed head = %q, want def456", got)
	}
}

func TestAcceptHead_RefusesANewHeadWithAnotherTreeNamingBothHeadsAndTrees(t *testing.T) {
	// Given G-1 whose review passed at head abc123 (tree t1), and PR #12 now at fff999 with tree t2
	f := acceptFixture(t, passArgs, "fff999")

	// When accepting G-1's head
	_, err := f.runner.AcceptHead(t.Context(), "G", 1, nil)

	// Then it is refused naming both heads and both trees, and the reviewed head stays abc123
	var refused *run.NotAcceptedError
	if !errors.As(err, &refused) {
		t.Fatalf("err = %v, want a *run.NotAcceptedError", err)
	}
	for _, want := range []string{"abc123", "t1", "fff999", "t2"} {
		if !strings.Contains(refused.Why, want) {
			t.Errorf("why = %q, want it to name %s", refused.Why, want)
		}
	}
	if got := latestReviewedHead(t, f); got != "abc123" {
		t.Errorf("reviewed head = %q, want abc123", got)
	}
}

func TestAcceptHead_RefusesAWorkItemWhoseLatestReviewDidNotPass(t *testing.T) {
	// Given G-1 whose review asked for changes, and PR #12 now at def456
	f := acceptFixture(t, changesArgs, "def456")

	// When accepting G-1's head
	_, err := f.runner.AcceptHead(t.Context(), "G", 1, nil)

	// Then it is refused saying no review passed, and the latest review still has no reviewed head
	var refused *run.NotAcceptedError
	if !errors.As(err, &refused) || !strings.Contains(refused.Why, "did not pass") {
		t.Fatalf("err = %v, want a *run.NotAcceptedError saying the latest review did not pass", err)
	}
	if got := latestReviewedHead(t, f); got != "" {
		t.Errorf("reviewed head = %q, want none", got)
	}
}

func TestAcceptHead_RefusesAHeadThatHasNotChanged(t *testing.T) {
	// Given G-1 whose review passed at head abc123, and PR #12 still at abc123
	f := acceptFixture(t, passArgs, "abc123")

	// When accepting G-1's head
	_, err := f.runner.AcceptHead(t.Context(), "G", 1, nil)

	// Then it is refused saying the head is still the reviewed one, and the reviewed head stays abc123
	var refused *run.NotAcceptedError
	if !errors.As(err, &refused) || !strings.Contains(refused.Why, "still the reviewed head abc123") {
		t.Fatalf("err = %v, want a *run.NotAcceptedError saying the head is still the reviewed head", err)
	}
	if got := latestReviewedHead(t, f); got != "abc123" {
		t.Errorf("reviewed head = %q, want abc123", got)
	}
}
