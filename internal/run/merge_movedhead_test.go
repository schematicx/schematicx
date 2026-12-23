package run_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/run"
)

// movingHeadGitHub is mergeGitHub with PR #5's head at the commit written in headFile, which a claude script may
// overwrite to push a commit.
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

// movedHeadFixture is G-1 with its PR #5 open at abc in a repo the factory may merge without approval, on a fake
// GitHub that reads the PR's head from the returned file.
func movedHeadFixture(t *testing.T, stations ...definition.Station) (fixture, *mergeGitHub, string) {
	t.Helper()
	headFile := filepath.Join(t.TempDir(), "head")
	if err := os.WriteFile(headFile, []byte("abc\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gh := &mergeGitHub{pull: mergePull(branch, "open", false), files: map[string]string{"main": mergesWithoutReview}}
	f := newFixture(t, "")
	f.runner.Pulls = githubClient(t, movingHeadGitHub{mergeGitHub: gh, headFile: headFile})
	f.runner.MayMerge = []string{"acme/widgets"}
	withStations(t, f, stations...)
	setPR(t, f, 5)
	return f, gh, headFile
}

var mergeStation = definition.Station{Name: "merge", Tools: []definition.Tool{{Name: "merge_pr"}}, Next: to(run.End)}

// withMainLineReviewBeforeMerge is movedHeadFixture with G-1 at review, whose pass leads to merge and changes to build.
func withMainLineReviewBeforeMerge(t *testing.T) (fixture, *mergeGitHub, string) {
	t.Helper()
	return movedHeadFixture(t, reviewStation("merge", "build"), mergeStation, station("build", to(run.End)))
}

// withSpawnedReviewBeforeMerge is movedHeadFixture with G-1 at build, which may spawn at review and leads to merge.
func withSpawnedReviewBeforeMerge(t *testing.T) (fixture, *mergeGitHub, string) {
	t.Helper()
	return movedHeadFixture(t,
		definition.Station{Name: "build", Next: to("merge"), Spawns: []string{"review"}},
		reviewStation(run.End, "build"),
		mergeStation,
	)
}

// spawnedReviewThenMergeClaude makes the build agent spawn a review that runs review and finish once collected, and
// the merge agent run merge.
func spawnedReviewThenMergeClaude(t *testing.T, review, merge string) {
	t.Helper()
	spawningClaude(t, "case \"$prompt\" in\n'At station merge.'*)\n"+merge+"\n;;\n*)\n"+
		`if [ -n "$resume" ]; then finish_ok; else tool spawn '`+spawnArgs+`'; tool wait '{}'; fi`+"\n;;\nesac", review)
}

// pushedBeforePassReview is a claude script that reads PR #5 at abc, pushes def456 and finishes pass, with the answer
// in refused, then asks for changes.
func pushedBeforePassReview(headFile, refused string) string {
	return "tool read_pr '{}'\necho def456 > '" + headFile + "'\nfinish '" + passArgs + "' '" + refused + "'\n" +
		"finish '" + changesArgs + "'"
}

const refusedPassAtDef456 = "cannot pass the review: you read abc but pull request #5 is now at def456; call read_pr " +
	"to read the new diff, then finish again"

func TestMergeStation_NeverReachedWhenAMainLineReviewsPassIsRefusedForACommitPushedAfterItsRead(t *testing.T) {
	// Given G-1 at review, whose agent reads PR #5 at abc, sees def456 pushed and finishes pass, then asks for changes
	f, gh, headFile := withMainLineReviewBeforeMerge(t)
	refused := filepath.Join(t.TempDir(), "refused")
	scriptedClaude(t, pushedBeforePassReview(headFile, refused))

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
	// Given G-1 at build, whose agent spawns a review that reads PR #5 at abc, sees def456 pushed and finishes pass,
	// then asks for changes, and goes on to merge anyway, where the agent calls merge_pr
	f, gh, headFile := withSpawnedReviewBeforeMerge(t)
	dir := t.TempDir()
	refused, merged := filepath.Join(dir, "refused"), filepath.Join(dir, "merged")
	spawnedReviewThenMergeClaude(t, pushedBeforePassReview(headFile, refused), "tool merge_pr '{}' '"+merged+"'")

	// When the runner runs the build agent, then the merge agent
	runOnce(t, f.runner)
	runOnce(t, f.runner)

	// Then the pass was refused naming both commits, merge_pr was refused as no review approved a head, and no merge
	// was asked
	wantAnswer(t, "pass", refused, refusedPassAtDef456)
	want := "no review approved a recorded head commit of pull request #5, so it cannot be known that what merges " +
		"was approved. Do not work around this."
	if answer := readToolAnswer(t, merged); !answer.IsError || answer.Content[0].Text != want {
		t.Errorf("merge_pr answer = %+v, want the error %q", answer, want)
	}
	if got := gh.mergesAsked(); len(got) != 0 {
		t.Errorf("merges asked = %v, want none", got)
	}
}

func TestMergePR_RefusesACommitPushedAfterTheReviewPassed(t *testing.T) {
	paths := []struct {
		name   string
		setUp  func(t *testing.T) (fixture, *mergeGitHub, string)
		claude func(t *testing.T, review, merge string)
	}{
		{name: "Spawned", setUp: withSpawnedReviewBeforeMerge, claude: spawnedReviewThenMergeClaude},
		{
			name: "MainLine", setUp: withMainLineReviewBeforeMerge,
			claude: func(t *testing.T, review, merge string) { scriptedClaude(t, review, merge) },
		},
	}
	for _, path := range paths {
		t.Run(path.name, func(t *testing.T) {
			// Given G-1's review, which reads PR #5 at abc and passes, then def456 pushed before the merge agent calls
			// merge_pr
			f, gh, headFile := path.setUp(t)
			dir := t.TempDir()
			passed, merged := filepath.Join(dir, "passed"), filepath.Join(dir, "merged")
			path.claude(t, "tool read_pr '{}'\nfinish '"+passArgs+"' '"+passed+"'",
				"echo def456 > '"+headFile+"'\ntool merge_pr '{}' '"+merged+"'")

			// When the runner runs the review through to the merge station, then the merge agent
			runOnce(t, f.runner)
			runOnce(t, f.runner)

			// Then the pass was accepted, merge_pr was refused naming both commits, and no merge was asked
			wantAnswer(t, "pass", passed, "")
			want := "pull request #5 changed after the review (reviewed abc, now def456); it needs a new review. " +
				"Do not work around this."
			if answer := readToolAnswer(t, merged); !answer.IsError || answer.Content[0].Text != want {
				t.Errorf("merge_pr answer = %+v, want the error %q", answer, want)
			}
			if got := gh.mergesAsked(); len(got) != 0 {
				t.Errorf("merges asked = %v, want none", got)
			}
		})
	}
}
