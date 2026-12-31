package engine_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
)

// headGitHub is a fake GitHub for acme/widgets with PR #12 open at head with no review threads, and each commit of
// trees with that tree. onCommitTree, when not nil, runs once, before the first commit's tree is answered.
type headGitHub struct {
	mu           sync.Mutex
	head         string
	trees        map[string]string
	onCommitTree func()
}

func (g *headGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if hook := g.onCommitTree; hook != nil && strings.HasPrefix(r.URL.Path, "/repos/acme/widgets/git/commits/") {
		g.onCommitTree = nil
		hook()
	}
	switch path := r.URL.Path; {
	case path == "/repos/acme/widgets/pulls/12":
		pr := ghPull(12, "open", false)
		pr["head"] = map[string]any{"sha": g.head}
		pr["base"] = map[string]any{"sha": readPRBase}
		_ = json.NewEncoder(w).Encode(pr)
	case path == "/repos/acme/widgets/compare/"+readPRBase+"..."+g.head:
		_, _ = w.Write([]byte(readPRDiff))
	case path == "/graphql":
		_, _ = w.Write([]byte(reviewThreadsAnswer()))
	case path == "/repos/acme/widgets/pulls/12/reviews", path == "/repos/acme/widgets/issues/12/comments":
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

// acceptFixture is acceptFixtureOn with its fake GitHub left out.
func acceptFixture(t *testing.T, reviewArgs, head string) fixture {
	t.Helper()
	f, _ := acceptFixtureOn(t, reviewArgs, head)
	return f
}

// acceptFixtureOn is G-1 with PR #12, whose main-line review read it and finished with reviewArgs at head abc123
// (tree t1); afterwards the head is head. Commit def456 has tree t1 and commit fff999 tree t2.
func acceptFixtureOn(t *testing.T, reviewArgs, head string) (fixture, *headGitHub) {
	t.Helper()
	f := newFixture(t, "")
	withMainLineReview(t, f, 0)
	gh := &headGitHub{head: "abc123", trees: map[string]string{"abc123": "t1", "def456": "t1", "fff999": "t2"}}
	f.engine.Pulls = githubClient(t, gh)
	scriptedClaude(t, f.engine, "tool read_pr '{}'\nfinish '"+reviewArgs+"'", "finish_ok")
	runOnce(t, f.engine)
	gh.moveHead(head)
	return f, gh
}

// latestReviewedHead is the reviewed head of G-1's latest finished review, as the merge gate reads it.
func latestReviewedHead(t *testing.T, f fixture) string {
	t.Helper()
	return latestReview(t, f).Finish.ReviewedHead
}

// latestReview is G-1's latest finished review, as the merge gate reads it.
func latestReview(t *testing.T, f fixture) factory.Run {
	t.Helper()
	latest, ok := factory.LatestReview(runsOfG1(t, f), func(r factory.Run) bool { return r.Station == "review" })
	if !ok {
		t.Fatal("G-1 has no finished review")
	}
	return latest
}

func TestAcceptHead_MovesThePassingReviewToANewHeadWithTheSameTree(t *testing.T) {
	t.Parallel()

	// Given G-1 whose review passed at head abc123 (tree t1), and PR #12 now at def456 with the same tree t1
	f := acceptFixture(t, passArgs, "def456")

	// When accepting G-1's head
	accepted, err := f.engine.AcceptHead(t.Context(), "G", 1, nil)
	if err != nil {
		t.Fatalf("AcceptHead: %v", err)
	}

	// Then it answers abc123 to def456, and the latest review's reviewed head is def456
	if want := (engine.AcceptedHead{PR: 12, Old: "abc123", New: "def456", Tree: "t1"}); accepted != want {
		t.Errorf("accepted = %+v, want %+v", accepted, want)
	}
	if got := latestReviewedHead(t, f); got != "def456" {
		t.Errorf("reviewed head = %q, want def456", got)
	}
}

func TestAcceptHead_RefusesANewHeadWithAnotherTreeNamingBothHeadsAndTrees(t *testing.T) {
	t.Parallel()

	// Given G-1 whose review passed at head abc123 (tree t1), and PR #12 now at fff999 with tree t2
	f := acceptFixture(t, passArgs, "fff999")

	// When accepting G-1's head
	_, err := f.engine.AcceptHead(t.Context(), "G", 1, nil)

	// Then it is refused naming both heads and both trees, and the reviewed head stays abc123
	var refused *engine.NotAcceptedError
	if !errors.As(err, &refused) {
		t.Fatalf("err = %v, want a *engine.NotAcceptedError", err)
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
	t.Parallel()

	// Given G-1 whose review asked for changes, and PR #12 now at def456
	f := acceptFixture(t, changesArgs, "def456")

	// When accepting G-1's head
	_, err := f.engine.AcceptHead(t.Context(), "G", 1, nil)

	// Then it is refused saying no review passed, and the latest review still has no reviewed head
	var refused *engine.NotAcceptedError
	if !errors.As(err, &refused) || !strings.Contains(refused.Why, "did not pass") {
		t.Fatalf("err = %v, want a *engine.NotAcceptedError saying the latest review did not pass", err)
	}
	if got := latestReviewedHead(t, f); got != "" {
		t.Errorf("reviewed head = %q, want none", got)
	}
}

func TestAcceptHead_RefusesAHeadThatHasNotChanged(t *testing.T) {
	t.Parallel()

	// Given G-1 whose review passed at head abc123, and PR #12 still at abc123
	f := acceptFixture(t, passArgs, "abc123")

	// When accepting G-1's head
	_, err := f.engine.AcceptHead(t.Context(), "G", 1, nil)

	// Then it is refused saying the head is still the reviewed one, and the reviewed head stays abc123
	var refused *engine.NotAcceptedError
	if !errors.As(err, &refused) || !strings.Contains(refused.Why, "still the reviewed head abc123") {
		t.Fatalf("err = %v, want a *engine.NotAcceptedError saying the head is still the reviewed head", err)
	}
	if got := latestReviewedHead(t, f); got != "abc123" {
		t.Errorf("reviewed head = %q, want abc123", got)
	}
}

func TestAcceptHead_RefusesWhenANewerReviewFinishesWhileAccepting(t *testing.T) {
	t.Parallel()

	// Given G-1 whose review passed at head abc123 (tree t1), PR #12 now at def456 with the same tree t1, and a
	// newer review that did not pass finishing while GitHub answers the first commit tree
	f, gh := acceptFixtureOn(t, passArgs, "def456")
	older := latestReview(t, f)
	gh.onCommitTree = func() { finishNewerReview(t, f) }

	// When accepting G-1's head
	_, err := f.engine.AcceptHead(t.Context(), "G", 1, nil)

	// Then it is refused naming the newer review, and the older review's reviewed head stays abc123
	var refused *engine.NotAcceptedError
	if !errors.As(err, &refused) {
		t.Fatalf("err = %v, want a *engine.NotAcceptedError", err)
	}
	newer := latestReview(t, f)
	if newer.ID == older.ID {
		t.Fatal("no newer review finished")
	}
	if want := fmt.Sprintf("review %d", newer.Number); !strings.Contains(refused.Why, want) {
		t.Errorf("why = %q, want it to name %s", refused.Why, want)
	}
	for _, r := range runsOfG1(t, f) {
		if r.ID == older.ID && r.Finish.ReviewedHead != "abc123" {
			t.Errorf("older review's reviewed head = %q, want abc123", r.Finish.ReviewedHead)
		}
	}
}

// finishNewerReview stores a review of G-1 that ends a minute after now without passing.
func finishNewerReview(t *testing.T, f fixture) {
	t.Helper()
	setStation(t, f, "review")
	at := now.Add(time.Minute)
	start, err := factory.NewEntry(factory.KindIssue, factory.IssueData{Title: "Label the button"}, at)
	if err != nil {
		t.Error(err)
		return
	}
	runID, _, err := f.store.StartRun(t.Context(), "G", 1, at, start)
	if err != nil {
		t.Errorf("start newer review: %v", err)
		return
	}
	done, err := factory.NewEntry(factory.KindDone, map[string]string{}, at.Add(time.Minute))
	if err != nil {
		t.Error(err)
		return
	}
	finish := factory.Finish{Summary: "Changes needed.", Short: "changes", Next: factory.End}
	if _, _, _, err := f.store.FinishRunAndMove(t.Context(), runID, done, finish, factory.Arrival{Station: finish.Next},
		at.Add(time.Minute)); err != nil {
		t.Errorf("finish newer review: %v", err)
	}
}
