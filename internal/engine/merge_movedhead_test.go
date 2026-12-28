package engine_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
)

// movingHeadGitHub is mergeGitHub with PR #5's head read from headFile, which a claude script overwrites to push.
type movingHeadGitHub struct {
	*mergeGitHub
	headFile string
}

func (g movingHeadGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if head, err := os.ReadFile(g.headFile); err == nil {
		g.mu.Lock()
		if g.pull != nil {
			g.pull["head"] = map[string]any{"sha": strings.TrimSpace(string(head)), "ref": branch}
		}
		g.mu.Unlock()
	}
	g.mergeGitHub.ServeHTTP(w, r)
}

// movedHeadFixture is G-1 with PR #5 open at abc, mergeable without approval, its head in the returned file.
func movedHeadFixture(t *testing.T, stations ...factory.Station) (fixture, *mergeGitHub, string) {
	t.Helper()
	headFile := filepath.Join(t.TempDir(), "head")
	if err := os.WriteFile(headFile, []byte("abc\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gh := &mergeGitHub{pull: mergePull(branch, "open", false), files: map[string]string{"main": mergesWithoutReview}}
	f := newFixture(t, "")
	f.runner.Pulls = githubClient(t, movingHeadGitHub{mergeGitHub: gh, headFile: headFile})
	f.runner.MayMerge = []string{"acme/widgets"}
	f.runner.Trust = github.NewTrust("factory-bot", nil)
	withStations(t, f, stations...)
	setPR(t, f, 5)
	return f, gh, headFile
}

var mergeStation = factory.Station{
	Name: "merge", Tools: []factory.Tool{{Name: "merge_pr"}},
	Next: factory.Next{Station: factory.End, Requires: mergeConditions()},
}

// withMainLineReviewBeforeMerge is movedHeadFixture with G-1 at review, whose pass leads to merge and changes to build.
func withMainLineReviewBeforeMerge(t *testing.T) (fixture, *mergeGitHub, string) {
	t.Helper()
	return movedHeadFixture(t, reviewStation("merge", "build"), mergeStation, station("build", to(factory.End)))
}

// withSpawnedReviewBeforeMerge is movedHeadFixture with G-1 at build, which may spawn at review and leads to merge.
func withSpawnedReviewBeforeMerge(t *testing.T) (fixture, *mergeGitHub, string) {
	t.Helper()
	return movedHeadFixture(t,
		factory.Station{Name: "build", Next: to("merge"), Spawns: []string{"review"}},
		reviewStation(factory.End, "build"),
		mergeStation,
	)
}

// spawnedReviewThenMergeClaude makes build spawn a review running review, then finish, and the merge agent run merge.
func spawnedReviewThenMergeClaude(t *testing.T, runner *engine.Runner, review, merge string) {
	t.Helper()
	spawningClaude(t, runner, "case \"$prompt\" in\n'At station merge.'*)\n"+merge+"\n;;\n*)\n"+
		`if [ -n "$resume" ]; then finish_ok; else tool spawn '`+spawnArgs+`'; tool wait '{}'; fi`+"\n;;\nesac", review)
}

// pushedBeforePassReview reads PR #5 at abc, pushes def456, passes (answer in refused), then asks for changes.
func pushedBeforePassReview(headFile, refused string) string {
	return "tool read_pr '{}'\necho def456 > '" + headFile + "'\nfinish '" + passArgs + "' '" + refused + "'\n" +
		"finish '" + changesArgs + "'"
}

const refusedPassAtDef456 = "cannot pass the review: you read abc but pull request #5 is now at def456; call read_pr " +
	"to read the new diff, then finish again"

func TestMergeStation_NeverReachedWhenAMainLineReviewsPassIsRefusedForACommitPushedAfterItsRead(t *testing.T) {
	t.Parallel()

	// Given G-1 at review, whose agent reads PR #5 at abc, sees def456 pushed and finishes pass, then asks for changes
	f, gh, headFile := withMainLineReviewBeforeMerge(t)
	refused := filepath.Join(t.TempDir(), "refused")
	scriptedClaude(t, f.runner, pushedBeforePassReview(headFile, refused))

	// When the runner runs once
	runOnce(t, f.runner)

	// Then the pass was refused naming both commits, G-1 is at build rather than merge, and no merge was asked
	wantAnswer(t, "pass", refused, refusedPassAtDef456)
	if d := detail(t, f.store); d.Item.Station != "build" {
		t.Errorf("G-1 at %s, want build", d.Item.Station)
	}
	if got := gh.mergesAsked(); len(got) != 0 {
		t.Errorf("merges asked = %v, want none", got)
	}
}

func TestMergeStation_DoesNotMergeWhenASpawnedReviewsPassIsRefusedForACommitPushedAfterItsRead(t *testing.T) {
	t.Parallel()

	// Given G-1 at build, whose agent spawns a review that reads PR #5 at abc, sees def456 pushed and finishes pass,
	// then asks for changes, and goes on to merge anyway, where the agent calls merge_pr
	f, gh, headFile := withSpawnedReviewBeforeMerge(t)
	dir := t.TempDir()
	refused, merged := filepath.Join(dir, "refused"), filepath.Join(dir, "merged")
	spawnedReviewThenMergeClaude(t, f.runner, pushedBeforePassReview(headFile, refused), "tool merge_pr '{}' '"+merged+"'")

	// When the runner runs the build agent, then the merge agent
	runOnce(t, f.runner)
	runOnce(t, f.runner)

	// Then the pass was refused naming both commits, merge_pr was refused as review did not pass, and no merge was
	// asked
	wantAnswer(t, "pass", refused, refusedPassAtDef456)
	want := "review did not pass in its latest review; it cannot merge. Do not work around this."
	if answer := readToolAnswer(t, merged); !answer.IsError || answer.Content[0].Text != want {
		t.Errorf("merge_pr answer = %+v, want the error %q", answer, want)
	}
	if got := gh.mergesAsked(); len(got) != 0 {
		t.Errorf("merges asked = %v, want none", got)
	}
}

func TestMergePR_MergesACommitPushedAfterTheReviewPassedPinnedToIt(t *testing.T) {
	t.Parallel()

	paths := []struct {
		name   string
		setUp  func(t *testing.T) (fixture, *mergeGitHub, string)
		claude func(t *testing.T, runner *engine.Runner, review, merge string)
	}{
		{name: "Spawned", setUp: withSpawnedReviewBeforeMerge, claude: spawnedReviewThenMergeClaude},
		{
			name: "MainLine", setUp: withMainLineReviewBeforeMerge,
			claude: func(t *testing.T, runner *engine.Runner, review, merge string) {
				scriptedClaude(t, runner, review, merge)
			},
		},
	}
	for _, path := range paths {
		t.Run(path.name, func(t *testing.T) {
			// Given G-1's review, which reads PR #5 at abc and passes, then def456 pushed before the merge agent calls
			// merge_pr
			f, gh, headFile := path.setUp(t)
			dir := t.TempDir()
			passed, merged := filepath.Join(dir, "passed"), filepath.Join(dir, "merged")
			path.claude(t, f.runner, "tool read_pr '{}'\nfinish '"+passArgs+"' '"+passed+"'",
				"echo def456 > '"+headFile+"'\ntool merge_pr '{}' '"+merged+"'")

			// When the runner runs the review through to the merge station, then the merge agent
			runOnce(t, f.runner)
			runOnce(t, f.runner)

			// Then the pass was accepted, and merge_pr merged by one squash merge pinned to def456
			wantAnswer(t, "pass", passed, "")
			want := "Merged pull request #5 by squash; its branch is kept. Now call finish."
			if answer := readToolAnswer(t, merged); answer.IsError || answer.Content[0].Text != want {
				t.Errorf("merge_pr answer = %+v, want %q", answer, want)
			}
			if diff := cmp.Diff([]map[string]string{{"merge_method": "squash", "sha": "def456"}}, gh.mergesAsked()); diff != "" {
				t.Errorf("merges asked (-want +got):\n%s", diff)
			}
		})
	}
}
