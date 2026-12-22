package run_test

import (
	"net/http"
	"path/filepath"
	"sync"
	"testing"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/run"
)

// Recreates SpawnedReviewTest of the old engine at 723c29a5.

const (
	passArgs    = `{"outcome":"pass","summary":"The change is right.","short":"review passed"}`
	changesArgs = `{"outcome":"changes","summary":"The label is wrong.","short":"asked for changes"}`
)

// failingGitHub is approvalGitHub with PR #12 at head abc123 that answers its first failures PR reads with a 500.
type failingGitHub struct {
	approvalGitHub
	mu       sync.Mutex
	failures int
}

func (g *failingGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	failing := g.failures > 0
	if failing {
		g.failures--
	}
	g.mu.Unlock()
	if failing {
		http.Error(w, `{"message":"GitHub is down"}`, http.StatusInternalServerError)
		return
	}
	g.approvalGitHub.ServeHTTP(w, r)
}

// reviewStation is a review station, listing read_pr and unable to write, whose pass leads to pass and changes to
// changes.
func reviewStation(pass, changes string) definition.Station {
	return definition.Station{
		Name: "review", Tools: []definition.Tool{{Name: "read_pr"}},
		Next: definition.Next{Outcomes: map[string]string{"pass": pass, "changes": changes}},
	}
}

// withMainLineReview makes f's factory review → merge_pr (listing merge_pr) or back to build, with G-1 at review, PR
// #12 open and failures failed PR reads ahead on the fake GitHub.
func withMainLineReview(t *testing.T, f fixture, failures int) {
	t.Helper()
	withStations(t, f,
		reviewStation("merge_pr", "build"),
		definition.Station{Name: "merge_pr", Next: to(run.End), Tools: []definition.Tool{{Name: "merge_pr"}}},
		station("build", to(run.End)),
	)
	reviewGitHub(t, f, failures)
}

func reviewGitHub(t *testing.T, f fixture, failures int) {
	t.Helper()
	setPR(t, f, 12)
	gh := &failingGitHub{failures: failures}
	gh.state = "open"
	f.runner.Pulls = githubClient(t, gh)
}

// withSpawnedReview makes f's factory a build station that may spawn at review, whose outcomes lead to end and build,
// with G-1 at build and PR #12 open.
func withSpawnedReview(t *testing.T, f fixture) {
	t.Helper()
	withStations(t, f,
		definition.Station{Name: "build", Next: to(run.End), Spawns: []string{"review"}},
		reviewStation(run.End, "build"),
	)
	reviewGitHub(t, f, 0)
}

// reviewedHeadAt is the reviewed head stored on G-1's first run at station.
func reviewedHeadAt(t *testing.T, f fixture, station string) string {
	t.Helper()
	for _, r := range runsOfG1(t, f) {
		if r.Station != station {
			continue
		}
		head, err := f.store.ReviewedHead(t.Context(), r.ID)
		if err != nil {
			t.Fatalf("reviewed head of run %d: %v", r.ID, err)
		}
		return head
	}
	t.Fatalf("G-1 has no run at %s", station)
	return ""
}

func TestSpawnedReview_StoresThePRHeadWhenItPassesAndNoneOnChanges(t *testing.T) {
	tests := []struct {
		name string
		args string
		want string
	}{
		{name: "Pass", args: passArgs, want: "abc123"},
		{name: "Changes", args: changesArgs, want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given G-1 at build, whose agent spawns a review, which finishes with the case's outcome while PR #12's
			// head is abc123
			f := newFixture(t, "")
			withSpawnedReview(t, f)
			spawningClaude(t, `if [ -n "$resume" ]; then finish_ok; else tool spawn '`+spawnArgs+`'; tool wait '{}'; fi`,
				"finish '"+tt.args+"'")

			// When the runner runs once
			runOnce(t, f.runner)

			// Then the review's run row holds the case's reviewed head
			if got := reviewedHeadAt(t, f, "review"); got != tt.want {
				t.Errorf("reviewed head = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestMainLineReview_StoresThePRHeadOnAnExitToTheMergeStationAndNoneBackToBuild(t *testing.T) {
	tests := []struct {
		name string
		args string
		want string
	}{
		{name: "PassToMergePR", args: passArgs, want: "abc123"},
		{name: "ChangesToBuild", args: changesArgs, want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given G-1 at review, whose agent finishes with the case's outcome while PR #12's head is abc123
			f := newFixture(t, "")
			withMainLineReview(t, f, 0)
			scriptedClaude(t, "finish '"+tt.args+"'", "finish_ok")

			// When the runner runs once
			runOnce(t, f.runner)

			// Then the review's run row holds the case's reviewed head
			if got := reviewedHeadAt(t, f, "review"); got != tt.want {
				t.Errorf("reviewed head = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestMainLineReview_RefusesFinishWhileThePRHeadCannotBeReadAndAcceptsItOnceGitHubRecovers(t *testing.T) {
	// Given G-1 at review with GitHub failing its first PR read, and a review agent that finishes pass twice
	f := newFixture(t, "")
	withMainLineReview(t, f, 1)
	down := &failingGitHub{failures: 1}
	_, githubErr := githubClient(t, down).PullRequest(t.Context(), "acme/widgets", 12)
	if githubErr == nil {
		t.Fatal("the failing fake GitHub answered the PR read")
	}
	dir := t.TempDir()
	first, second := filepath.Join(dir, "first"), filepath.Join(dir, "second")
	scriptedClaude(t, "finish '"+passArgs+"' '"+first+"'\nfinish '"+passArgs+"' '"+second+"'", "finish_ok")

	// When the runner runs once
	runOnce(t, f.runner)

	// Then the first finish is refused with GitHub's error, the run stayed running for the second, which is accepted,
	// and the review run stores the head
	wantAnswer(t, "first finish", first, "cannot finish the review yet: the pull request's head commit could not be "+
		"read ("+githubErr.Error()+"); call finish again")
	wantAnswer(t, "second finish", second, "")
	if got := reviewedHeadAt(t, f, "review"); got != "abc123" {
		t.Errorf("reviewed head = %q, want abc123", got)
	}
}
