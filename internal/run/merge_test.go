package run_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/run"
)

// mergeGitHub is a fake GitHub for merge_pr: acme/widgets with default branch main, PR #5 as pull (404 when nil) and
// .factory/repo.yaml at each ref of files (404 at any other). It records each request's path and query.
type mergeGitHub struct {
	mu       sync.Mutex
	pull     map[string]any
	files    map[string]string
	requests []string
}

func (g *mergeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.requests = append(g.requests, r.URL.Path+"?"+r.URL.RawQuery)
	switch r.URL.Path {
	case "/repos/acme/widgets":
		_, _ = w.Write([]byte(`{"full_name":"acme/widgets","default_branch":"main"}`))
		return
	case "/repos/acme/widgets/pulls/5":
		if g.pull != nil {
			_ = json.NewEncoder(w).Encode(g.pull)
			return
		}
	case "/repos/acme/widgets/contents/.factory/repo.yaml":
		if content, ok := g.files[r.URL.Query().Get("ref")]; ok {
			_, _ = w.Write([]byte(content))
			return
		}
	}
	http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
}

func (g *mergeGitHub) recorded() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.requests...)
}

// mergePull is PR #5 of acme/widgets on headRef in state, merged when merged is set.
func mergePull(headRef, state string, merged bool) map[string]any {
	pr := ghPull(5, state, merged)
	pr["head"] = map[string]any{"sha": "abc", "ref": headRef}
	return pr
}

// mergePRFixture is a fixture whose implement station lists merge_pr, reading gh, with mayMerge as the server's
// may_merge.
func mergePRFixture(t *testing.T, gh *mergeGitHub, mayMerge ...string) fixture {
	t.Helper()
	f := newFixture(t, "")
	station := &f.runner.Definition.Factories[0].Stations[0]
	station.Tools = append(station.Tools, definition.Tool{Name: "merge_pr"})
	server := httptest.NewServer(gh)
	t.Cleanup(server.Close)
	f.runner.Pulls = &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t")}
	f.runner.MayMerge = mayMerge
	return f
}

// callMergePR starts a run of G-1 whose work item holds PR prNumber (none when 0) and answers what merge_pr answers
// to args through the run's tools.
func callMergePR(t *testing.T, f fixture, prNumber int, args string) run.ToolResult {
	t.Helper()
	issue, err := run.NewEntry(run.KindIssue, run.IssueData{Title: "Label the button"}, now)
	if err != nil {
		t.Fatal(err)
	}
	runID, _, err := f.store.StartRun(t.Context(), "G", 1, now.Add(-time.Minute), issue)
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	if prNumber != 0 {
		if err := f.store.SetPullRequest(t.Context(), runID, prNumber, "https://github.com/acme/widgets/pull/5"); err != nil {
			t.Fatal(err)
		}
	}
	const token = "merge-token"
	sum := sha256.Sum256([]byte(token))
	if err := f.store.SetRunMCPTokenHash(t.Context(), runID, hex.EncodeToString(sum[:])); err != nil {
		t.Fatal(err)
	}
	tools, ok, err := f.runner.MCPTools(t.Context(), token)
	if err != nil || !ok {
		t.Fatalf("MCPTools = %t, %v; want the run's tools", ok, err)
	}
	answer, err := tools.Call(t.Context(), "merge_pr", json.RawMessage(args))
	if err != nil {
		t.Fatalf("Call merge_pr: %v", err)
	}
	return answer
}

const factoryMerges = "merge: factory\n"

func TestMergePR_RefusesWhatItMustNotMerge(t *testing.T) {
	tests := []struct {
		name     string
		pull     map[string]any
		prNumber int
		args     string
		want     string
	}{
		{
			name: "an argument", pull: mergePull(branch, "open", false), prNumber: 5, args: `{"number":7}`,
			want: "merge_pr takes no arguments: it merges this work item's own pull request and no other. " +
				"Do not work around this.",
		},
		{
			name: "no stored PR", pull: mergePull(branch, "open", false), args: "{}",
			want: "the work item has no pull request, so there is nothing to merge. Do not work around this.",
		},
		{
			name: "a PR GitHub does not have", prNumber: 5, args: "{}",
			want: "pull request #5 does not exist. Do not work around this.",
		},
		{
			name: "a PR on another work item's branch", pull: mergePull("schematicx/G-12-other", "open", false),
			prNumber: 5, args: "{}",
			want: "pull request #5 is on branch schematicx/G-12-other, not this work item's branch; the factory " +
				"merges only the work item's own pull request. Do not work around this.",
		},
		{
			name: "a PR on a spawn's branch", pull: mergePull("schematicx/G-1-spawn-implement-1", "open", false),
			prNumber: 5, args: "{}",
			want: "pull request #5 is on branch schematicx/G-1-spawn-implement-1, not this work item's branch; the " +
				"factory merges only the work item's own pull request. Do not work around this.",
		},
		{
			name: "a PR closed without merging", pull: mergePull(branch, "closed", false), prNumber: 5, args: "{}",
			want: "pull request #5 was closed without merging, so a person has to decide what happens to the work " +
				"item. Do not work around this.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a repo the factory may merge, whose default branch says merge: factory, and the case's PR
			gh := &mergeGitHub{pull: tt.pull, files: map[string]string{"main": factoryMerges}}
			f := mergePRFixture(t, gh, "acme/widgets")

			// When the agent calls merge_pr with the case's arguments
			answer := callMergePR(t, f, tt.prNumber, tt.args)

			// Then it is refused with the case's reason
			if !answer.IsError || answer.Text != tt.want {
				t.Errorf("answer = %+v, want the error %q", answer, tt.want)
			}
		})
	}
}

func TestMergePR_AnswersAnAlreadyMergedPRWithFinish(t *testing.T) {
	// Given the work item's PR #5, already merged
	f := mergePRFixture(t, &mergeGitHub{pull: mergePull(branch, "closed", true)}, "acme/widgets")

	// When the agent calls merge_pr
	answer := callMergePR(t, f, 5, "{}")

	// Then the answer tells it to finish, not as an error
	if answer.IsError || answer.Text != "Pull request #5 is already merged. Now call finish." {
		t.Errorf("answer = %+v, want the already-merged answer", answer)
	}
}

func TestMergePR_LeavesTheMergeToAPersonWhenTheServerOrTheRepoSaysSo(t *testing.T) {
	tests := []struct {
		name     string
		mayMerge []string
		files    map[string]string
		why      string
	}{
		{
			name: "repo missing from may_merge", files: map[string]string{"main": factoryMerges},
			why: "the server's may_merge does not list acme/widgets",
		},
		{
			name: "default branch says merge: person", mayMerge: []string{"Acme/Widgets"},
			files: map[string]string{"main": "merge: person\n"},
			why:   "the .factory/repo.yaml of acme/widgets on main says merge: person",
		},
		{
			name: "default branch has no repo.yaml", mayMerge: []string{"acme/widgets"},
			why: "acme/widgets has no .factory/repo.yaml on main to say merge: factory",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given the work item's open PR #5 and the case's may_merge and repo.yaml
			gh := &mergeGitHub{pull: mergePull(branch, "open", false), files: tt.files}
			f := mergePRFixture(t, gh, tt.mayMerge...)

			// When the agent calls merge_pr
			answer := callMergePR(t, f, 5, "{}")

			// Then the answer, not an error, says a person merges and why
			want := "Not merged: " + tt.why + ", so a person merges pull request #5 on GitHub. Do not call merge_pr " +
				"again. Call finish with a summary that asks the person to merge PR #5."
			if answer.IsError || answer.Text != want {
				t.Errorf("answer = %+v, want %q", answer, want)
			}
		})
	}
}

func TestMergePR_ReadsTheRepoSettingsFromTheDefaultBranchNotThePRsBranch(t *testing.T) {
	for name, mainFile := range map[string]*string{"says merge: person": new("merge: person\n"), "has none": nil} {
		t.Run(name, func(t *testing.T) {
			// Given a repo in may_merge whose PR branch carries merge: factory while the default branch's repo.yaml
			// says merge: person or is missing
			files := map[string]string{branch: factoryMerges}
			if mainFile != nil {
				files["main"] = *mainFile
			}
			gh := &mergeGitHub{pull: mergePull(branch, "open", false), files: files}
			f := mergePRFixture(t, gh, "acme/widgets")

			// When the agent calls merge_pr
			answer := callMergePR(t, f, 5, "{}")

			// Then a person merges, and GitHub was never asked for the file at the PR's branch
			if answer.IsError || !strings.HasPrefix(answer.Text, "Not merged: ") {
				t.Errorf("answer = %+v, want that a person merges", answer)
			}
			for _, request := range gh.recorded() {
				if strings.Contains(request, "/contents/") && !strings.HasSuffix(request, "?ref=main") {
					t.Errorf("request %s reads contents at a ref other than main", request)
				}
			}
		})
	}
}

func TestMergePR_GetsPastThePolicyCheckWhenTheServerAndTheRepoLetTheFactoryMerge(t *testing.T) {
	// Given a repo in may_merge whose default branch says merge: factory, and the work item's open PR #5
	gh := &mergeGitHub{pull: mergePull(branch, "open", false), files: map[string]string{"main": factoryMerges}}
	f := mergePRFixture(t, gh, "acme/widgets")

	// When the agent calls merge_pr
	answer := callMergePR(t, f, 5, "{}")

	// Then it is refused only because the remaining gates are not built
	if !answer.IsError || strings.HasPrefix(answer.Text, "Not merged: ") ||
		!strings.Contains(answer.Text, "remaining gates") {
		t.Errorf("answer = %+v, want the refusal naming the remaining gates", answer)
	}
}

func TestMergePR_RefusesWhenTheRepoSettingsAreInvalid(t *testing.T) {
	// Given a repo in may_merge whose default branch's repo.yaml has an unknown setting
	gh := &mergeGitHub{pull: mergePull(branch, "open", false), files: map[string]string{"main": "automerge: true\n"}}
	f := mergePRFixture(t, gh, "acme/widgets")

	// When the agent calls merge_pr
	answer := callMergePR(t, f, 5, "{}")

	// Then it is refused saying the settings cannot be read, naming the repo, the file and the problem
	want := "the repository settings cannot be read, so nothing is merged: acme/widgets .factory/repo.yaml: " +
		"unknown setting automerge (known: check, merge, review). Do not work around this."
	if !answer.IsError || answer.Text != want {
		t.Errorf("answer = %+v, want the error %q", answer, want)
	}
}
