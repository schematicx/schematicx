package engine_test

import (
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
)

// planBuildMerge is factory gizmo where plan, listing Read and set_repo, leads to build, which lists Edit, Write, Bash
// and open_pr and leads to merge, which lists merge_pr and leads to end once
// checks passed.
func planBuildMerge() *definition.Holder {
	return definition.Fixed(factory.Definition{Factories: []factory.Factory{{
		Key: "gizmo", Letter: "G", Model: "claude-opus-5-5",
		Stations: []factory.Station{
			{
				Name: "plan", StartsOn: factory.StartsOn{Label: "ready"},
				Tools: []factory.Tool{{Name: "Read"}, {Name: "set_repo"}},
				Next:  factory.Next{Station: "build"}, Prompt: "Choose the repo.",
			},
			{
				Name:  "build",
				Tools: []factory.Tool{{Name: "Read"}, {Name: "Edit"}, {Name: "Write"}, {Name: "Bash"}, {Name: "open_pr"}},
				Next:  factory.Next{Station: "merge"}, Prompt: "Build it.",
			},
			{
				Name: "merge", Tools: []factory.Tool{{Name: "merge_pr"}},
				Next: factory.Next{
					Station: factory.End, Requires: map[string]*factory.Requires{"": {ChecksPassed: true}},
				},
				Prompt: "Merge it.",
			},
		},
	}}})
}

// twoReposFixture is G-1 stored with no repo at plan of planBuildMerge, with acme/other, whose origin is the path it
// answers, served besides Acme/Widgets.
func twoReposFixture(t *testing.T) (fixture, string) {
	t.Helper()
	f := newFixtureForItem(t, "", noRepoItem(), nil)
	otherOrigin := t.TempDir()
	gitIn(t, otherOrigin, "init", "--quiet", "--bare", "--initial-branch=main")
	gitIn(t, f.clone, "push", "--quiet", otherOrigin, "main")
	work := workOf(t, f.engine)
	work.Clones = append(work.Clones, f.gateway.clone("acme/other", otherOrigin, ""))
	f.engine.Repos = work.Repos()
	f.engine.Definition = planBuildMerge()
	return f, otherOrigin
}

func TestFinish_RefusesToMoveAWorkItemWithoutARepoToAStationThatBuilds(t *testing.T) {
	t.Parallel()

	// Given G-1, which has no repo, at plan, whose exit leads to build, which lists Edit, with two served repos
	f, _ := twoReposFixture(t)
	answer := filepath.Join(t.TempDir(), "answer")
	fakeClaude(t, f.engine, `finish '{"summary":"Planned it.","short":"planned"}' '`+answer+`'`)

	// When its agent calls finish without calling set_repo
	runOnce(t, f.engine)

	// Then finish is refused naming build and set_repo, and G-1 is still at plan with no repo
	if got := readToolAnswer(t, answer); !got.IsError || !strings.Contains(got.Content[0].Text, "Build") ||
		!strings.Contains(got.Content[0].Text, "set_repo") {
		t.Errorf("finish = %+v, want a refusal naming Build and set_repo", got)
	}
	if d := detail(t, f.store); d.Item.Station != "plan" || d.Item.Repo != "" {
		t.Errorf("G-1 at %s with repo %q, want at plan with none", d.Item.Station, d.Item.Repo)
	}
}

func TestFinish_LetsAWorkItemOnToAStationThatBuildsOnceSetRepoGaveItARepo(t *testing.T) {
	t.Parallel()

	// Given G-1, which has no repo, at plan, whose exit leads to build, which lists Edit, with two served repos
	f, _ := twoReposFixture(t)
	answer := filepath.Join(t.TempDir(), "answer")
	scriptedClaude(t, f.engine, `tool set_repo '{"repo":"acme/other"}'
finish '{"summary":"Planned it.","short":"planned"}' '`+answer+`'`, "true")

	// When its agent calls set_repo with acme/other, then finish
	runOnce(t, f.engine)

	// Then finish is accepted and plan's run is done with build next
	if got := readToolAnswer(t, answer); got.IsError {
		t.Errorf("finish = %+v, want it accepted", got)
	}
	visits := visitsOf(t, f, 1)
	want := visit{Station: "plan", Number: 1, Status: factory.RunDone, Next: "build"}
	if len(visits) == 0 || visits[0] != want {
		t.Errorf("runs = %+v, want the first %+v", visits, want)
	}
}

// twoReposWith is twoReposFixture with the factory's stations.
func twoReposWith(t *testing.T, stations ...factory.Station) fixture {
	t.Helper()
	f, _ := twoReposFixture(t)
	f.engine.Definition = definition.Fixed(factory.Definition{Factories: []factory.Factory{{
		Key: "gizmo", Letter: "G", Model: "claude-opus-5-5", Stations: stations,
	}}})
	return f
}

func TestFinish_RefusesToMoveAWorkItemWithoutARepoToAStationWhoseOnlyExitNeedsPassedChecks(t *testing.T) {
	t.Parallel()

	// Given G-1, which has no repo, at plan, whose exit leads to verify, which lists Read and whose only exit requires
	// passed checks, with two served repos
	f := twoReposWith(t,
		factory.Station{
			Name: "plan", StartsOn: factory.StartsOn{Label: "ready"},
			Tools: []factory.Tool{{Name: "Read"}, {Name: "set_repo"}}, Next: factory.Next{Station: "verify"}, Prompt: "P.",
		},
		factory.Station{
			Name: "verify", Tools: []factory.Tool{{Name: "Read"}}, Prompt: "V.",
			Next: factory.Next{Station: factory.End, Requires: map[string]*factory.Requires{"": {ChecksPassed: true}}},
		},
	)
	answer := filepath.Join(t.TempDir(), "answer")
	fakeClaude(t, f.engine, `finish '{"summary":"Planned it.","short":"planned"}' '`+answer+`'`)

	// When its agent calls finish without calling set_repo
	runOnce(t, f.engine)

	// Then finish is refused naming set_repo, and G-1 is still at plan
	if got := readToolAnswer(t, answer); !got.IsError || !strings.Contains(got.Content[0].Text, "set_repo") {
		t.Errorf("finish = %+v, want a refusal naming set_repo", got)
	}
	if d := detail(t, f.store); d.Item.Station != "plan" {
		t.Errorf("G-1 at %s, want at plan", d.Item.Station)
	}
}

func TestSpawn_RefusesToSpawnAtAStationThatBuildsForAWorkItemWithoutARepo(t *testing.T) {
	t.Parallel()

	// Given G-1, which has no repo, at plan, which spawns at implement, which lists Edit, with two served repos
	f := twoReposWith(t,
		factory.Station{
			Name: "plan", StartsOn: factory.StartsOn{Label: "ready"}, Tools: []factory.Tool{{Name: "Read"}},
			Spawns: []string{"implement"}, Next: factory.Next{Station: factory.End}, Prompt: "P.",
		},
		factory.Station{
			Name: "implement", Tools: []factory.Tool{{Name: "Edit"}}, Next: factory.Next{Station: factory.End},
			Prompt: "I.",
		},
	)
	answer := filepath.Join(t.TempDir(), "answer")
	fakeClaude(t, f.engine, `tool spawn '{"station":"implement","title":"Part","message":"Do it."}' '`+answer+`'`)

	// When its agent spawns at implement
	runOnce(t, f.engine)

	// Then spawn is refused naming set_repo, and no run is made at implement
	if got := readToolAnswer(t, answer); !got.IsError || !strings.Contains(got.Content[0].Text, "set_repo") {
		t.Errorf("spawn = %+v, want a refusal naming set_repo", got)
	}
	for _, v := range visitsOf(t, f, 1) {
		if v.Station == "implement" {
			t.Errorf("runs = %+v, want none at implement", visitsOf(t, f, 1))
		}
	}
}

// otherRepoGitHub is GitHub for acme/other: a PR opened there is #5, and every other call on acme/other is answered by
// gh as its call on acme/widgets would be; a call
// on any other repo is not found. It records the paths PRs were opened at.
type otherRepoGitHub struct {
	gh     *mergeGitHub
	mu     sync.Mutex
	opened []string
}

func (g *otherRepoGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/pulls") {
		_, _ = io.Copy(io.Discard, r.Body)
		g.mu.Lock()
		g.opened = append(g.opened, r.URL.Path)
		g.mu.Unlock()
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"number":5,"html_url":"https://github.com/acme/other/pull/5","state":"open"}`))
		return
	}
	if r.Method == http.MethodGet && r.URL.Path == "/repos/acme/other/pulls" {
		g.mu.Lock()
		opened := len(g.opened) > 0
		g.mu.Unlock()
		if !opened {
			_, _ = w.Write([]byte(`[]`))
			return
		}
		_, _ = w.Write([]byte(`[{"number":5,"html_url":"https://github.com/acme/other/pull/5","state":"open"}]`))
		return
	}
	if strings.HasPrefix(r.URL.Path, "/repos/") && !strings.HasPrefix(r.URL.Path, "/repos/acme/other") {
		http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
		return
	}
	r.URL.Path = strings.Replace(r.URL.Path, "/repos/acme/other", "/repos/acme/widgets", 1)
	g.gh.ServeHTTP(w, r)
}

func (g *otherRepoGitHub) openedAt() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.opened...)
}

func TestRunOnce_PlansAWorkItemWithoutARepoIntoTheSecondServedRepoThenBuildsAndMergesItThere(t *testing.T) {
	t.Parallel()

	// Given G-1 stored with no repo at plan, Acme/Widgets and acme/other served, acme/other mergeable by the factory
	// with no review and green checks, and agents that set the repo to acme/other, commit and open a PR, and merge it
	f, otherOrigin := twoReposFixture(t)
	gh := &mergeGitHub{
		pull:      mergePull(factory.BranchFor("G-1", "Label the button"), "open", false),
		files:     map[string]string{"main": mergesWithoutReview},
		checkRuns: [][]map[string]any{{checkRun("build", "completed", "success")}},
	}
	other := &otherRepoGitHub{gh: gh}
	server := httptest.NewServer(other)
	t.Cleanup(server.Close)
	f.engine.Pulls = &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t")}
	f.engine.MayMerge = []string{"acme/other"}
	f.engine.Trust = github.NewTrust("factory-bot", nil)
	head := filepath.Join(t.TempDir(), "head")
	scriptedClaude(t, f.engine,
		"tool set_repo '{\"repo\":\"acme/other\"}'\nfinish_ok",
		commitScript(head)+"\ntool open_pr '{}'\nfinish_ok",
		"tool merge_pr '{}'\nfinish_ok")

	// When the engine runs plan, build and merge
	runOnce(t, f.engine)
	runOnce(t, f.engine)
	runOnce(t, f.engine)

	// Then G-1's repo is acme/other, whose origin has its branch at the build's commit, its PR was opened in acme/other
	// and squash-merged, and G-1 went plan, build, merge to end
	d := detail(t, f.store)
	if d.Item.Repo != "acme/other" {
		t.Errorf("G-1's repo = %q, want acme/other", d.Item.Repo)
	}
	branch := factory.BranchFor("G-1", "Label the button")
	if got := strings.TrimSpace(gitIn(t, otherOrigin, "rev-parse", "refs/heads/"+branch)); got != readFileTrimmed(t, head) {
		t.Errorf("acme/other's %s = %s, want the build's commit", branch, got)
	}
	if diff := cmp.Diff([]string{"/repos/acme/other/pulls"}, other.openedAt()); diff != "" {
		t.Errorf("PRs opened at (-want +got):\n%s", diff)
	}
	if got := gh.mergesAsked(); len(got) != 1 || got[0]["merge_method"] != "squash" {
		t.Errorf("merges asked = %v, want one squash merge", got)
	}
	want := []visit{
		{Station: "plan", Number: 1, Status: factory.RunDone, Next: "build"},
		{Station: "build", Number: 1, Status: factory.RunDone, Next: "merge"},
		{Station: "merge", Number: 1, Status: factory.RunDone, Next: factory.End},
	}
	if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
}

func TestSpawn_StartsASpawnOfASpawnThatSetTheRepoAtTheHeadOfItsCheckoutOfThatRepo(t *testing.T) {
	t.Parallel()

	// Given G-1, which has no repo, at plan, which spawns research, which lists set_repo and spawns implement, which
	// lists Edit, with two served repos, and agents where research sets the repo to acme/other and spawns implement
	f, otherOrigin := twoReposFixture(t)
	otherHead := pushFile(t, otherOrigin, "other.txt", "other")
	f.engine.Definition = definition.Fixed(factory.Definition{Factories: []factory.Factory{{
		Key: "gizmo", Letter: "G", Model: "claude-opus-5-5", Stations: []factory.Station{
			{
				Name: "plan", StartsOn: factory.StartsOn{Label: "ready"}, Tools: []factory.Tool{{Name: "Read"}},
				Spawns: []string{"research"}, Next: factory.Next{Station: factory.End}, Prompt: "P.",
			},
			{
				Name: "research", Tools: []factory.Tool{{Name: "Read"}, {Name: "set_repo"}},
				Spawns: []string{"implement"}, Next: factory.Next{Station: factory.End}, Prompt: "R.",
			},
			{Name: "implement", Tools: writingTools, Next: factory.Next{Station: factory.End}, Prompt: "I."},
		},
	}}})
	dir := t.TempDir()
	fakeClaudeStream(t, f.engine, "success.jsonl", `case "$prompt" in
*'Label it.'*)
echo "$(git rev-parse HEAD) $(git symbolic-ref --short HEAD)" > '`+dir+`/implement-start'
finish_ok ;;
*'Find the repo.'*)
if [ -z "$resume" ]; then
tool set_repo '{"repo":"acme/other"}'
tool spawn '{"station":"implement","title":"Label","message":"Label it."}' '`+dir+`/spawn'
tool wait '{}'
else
finish_ok
fi ;;
*)
if [ -z "$resume" ]; then
tool spawn '{"station":"research","title":"Repo","message":"Find the repo."}'
tool wait '{}'
else
finish_ok
fi ;;
esac`)

	// When the engine runs once
	runOnce(t, f.engine)

	// Then implement started on its own branch at the head of acme/other's main, which research read
	if answer := readToolAnswer(t, filepath.Join(dir, "spawn")); answer.IsError {
		t.Fatalf("spawn = %+v, want it accepted", answer)
	}
	if got, want := readNote(t, dir, "implement-start"), otherHead+" schematicx/G-1-spawn-implement-1"; got != want {
		t.Errorf("implement started on %q, want %q", got, want)
	}
}

func TestReply_RemovesTheReadFolderOfARunThatSetTheRepoBeforeItAskedAndResumedInAWorktree(t *testing.T) {
	t.Parallel()

	// Given G-1 with no repo at plan, listing set_repo and ask_person, with two served repos, whose agent set the repo
	// to acme/other, asked the person and waits with its read folder kept
	f := twoReposWith(t, factory.Station{
		Name: "plan", StartsOn: factory.StartsOn{Label: "ready"},
		Tools: []factory.Tool{{Name: "Read"}, {Name: "set_repo"}, {Name: "ask_person"}},
		Next:  factory.Next{Station: factory.End}, Prompt: "Choose the repo.",
	})
	askingClaude(t, f.engine, `if [ -n "$resume" ]; then
  finish_ok
else
  tool set_repo '{"repo":"acme/other"}'
  tool ask_person '{"question":"Which repo?"}'
fi`)
	parkG1(t, f)
	read := workOf(t, f.engine).ReadPath(detail(t, f.store).Run.ID)
	if _, err := os.Stat(read); err != nil {
		t.Fatalf("read folder after parking: %v", err)
	}

	// When the person replies, the run resumes in a worktree of acme/other and finishes
	if err := f.engine.Reply(t.Context(), "G", 1, "plan", 1, "That one.", nil); err != nil {
		t.Fatalf("Reply: %v", err)
	}
	runOnce(t, f.engine)
	f.engine.WaitForCleanups()

	// Then the run is done and its read folder is gone
	if d := detail(t, f.store); d.Run.Status != factory.RunDone {
		t.Fatalf("run = %+v, want done", d.Run)
	}
	if _, err := os.Stat(read); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat read folder = %v, want it gone", err)
	}
}
