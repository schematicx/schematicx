package run_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/run"
)

type prRequest struct {
	Method string
	Path   string
	Query  string
	Body   string
}

// pullsGitHub is a fake GitHub whose pulls list answers pulls; a POST adds PR #12 as open and answers it. It records
// each request.
type pullsGitHub struct {
	mu       sync.Mutex
	pulls    []map[string]any
	requests []prRequest
}

func (g *pullsGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	g.mu.Lock()
	defer g.mu.Unlock()
	g.requests = append(g.requests, prRequest{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Body: string(body)})
	if r.Method == http.MethodPost {
		pr := map[string]any{"number": 12, "html_url": "https://github.com/acme/widgets/pull/12", "state": "open"}
		g.pulls = append([]map[string]any{pr}, g.pulls...)
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(pr)
		return
	}
	_ = json.NewEncoder(w).Encode(g.pulls)
}

func (g *pullsGitHub) posts() []prRequest {
	g.mu.Lock()
	defer g.mu.Unlock()
	var posts []prRequest
	for _, r := range g.requests {
		if r.Method == http.MethodPost {
			posts = append(posts, r)
		}
	}
	return posts
}

func ghPull(number int, state string, merged bool) map[string]any {
	pr := map[string]any{
		"number": number, "html_url": fmt.Sprint("https://github.com/acme/widgets/pull/", number),
		"state": state, "merged_at": nil,
	}
	if merged {
		pr["merged_at"] = "2026-12-01T10:00:00Z"
	}
	return pr
}

// commitScript is a claude script line that commits a new file and notes the commit in the file head.
func commitScript(head string) string {
	return "echo made > made.txt && git add made.txt && git -c user.name=t -c user.email=t commit -q -m made && " +
		"git rev-parse HEAD > '" + head + "'"
}

// prFixture is a fixture whose implement station lists open_pr, reading the fake GitHub gh.
func prFixture(t *testing.T, gh *pullsGitHub) fixture {
	t.Helper()
	f := newFixture(t, "")
	station := &f.runner.Definition.Factories[0].Stations[0]
	station.Tools = append(station.Tools, definition.Tool{Name: "open_pr"})
	server := httptest.NewServer(gh)
	t.Cleanup(server.Close)
	f.runner.Pulls = &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t")}
	return f
}

// openPRRun runs G-1 at a station listing open_pr with a claude that runs script, then calls open_pr with args, and
// answers what open_pr answered.
func openPRRun(t *testing.T, f fixture, script, args string) toolAnswer {
	t.Helper()
	out := filepath.Join(t.TempDir(), "answer")
	fakeClaudeStream(t, "success.jsonl", script+"\ntool open_pr '"+args+"' '"+out+"'")
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	return readToolAnswer(t, out)
}

func readFileTrimmed(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(data))
}

func TestOpenPR_PushesTheBranchOpensAPRThatClosesTheIssueAndLetsFinishThrough(t *testing.T) {
	// Given a station listing open_pr and a claude that commits a file, calls open_pr, then finish
	gh := &pullsGitHub{}
	f := prFixture(t, gh)
	dir := t.TempDir()
	head, prOut, finishOut := filepath.Join(dir, "head"), filepath.Join(dir, "pr"), filepath.Join(dir, "finish")
	fakeClaudeStream(t, "success.jsonl", commitScript(head)+"\ntool open_pr '{}' '"+prOut+"'\n"+
		"finish '{\"summary\":\"Opened the PR.\",\"short\":\"pr opened\"}' '"+finishOut+"'")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then origin has the branch at the commit, GitHub got one PR from it into main closing #7, and the run is done
	commit := readFileTrimmed(t, head)
	if got := strings.TrimSpace(gitIn(t, originOf(t, f.clone), "rev-parse", "refs/heads/"+branch)); got != commit {
		t.Errorf("origin's %s = %s, want the commit %s", branch, got, commit)
	}
	posts := gh.posts()
	if len(posts) != 1 || posts[0].Path != "/repos/acme/widgets/pulls" {
		t.Fatalf("POSTs = %+v, want one to /repos/acme/widgets/pulls", posts)
	}
	var body map[string]string
	if err := json.Unmarshal([]byte(posts[0].Body), &body); err != nil {
		t.Fatalf("POST body %q: %v", posts[0].Body, err)
	}
	if body["head"] != branch || body["base"] != "main" || body["title"] != "Label the button" ||
		!strings.HasSuffix(body["body"], "Closes #7") {
		t.Errorf("POST body = %v, want head %s, base main, the issue's title and a body ending in Closes #7", body, branch)
	}
	if answer := readToolAnswer(t, prOut); answer.IsError ||
		answer.Content[0].Text != "PR #12 is open: https://github.com/acme/widgets/pull/12" {
		t.Errorf("open_pr answer = %+v, want PR #12 with its URL", answer)
	}
	if answer := readToolAnswer(t, finishOut); answer.IsError {
		t.Errorf("finish answer = %+v, want it accepted", answer)
	}
	if d := detail(t, f.store); d.Run == nil || d.Run.Status != run.Done {
		t.Errorf("run = %+v, want done", d.Run)
	}
}

func TestOpenPR_StoresThePRNumberAndURLOnTheWorkItem(t *testing.T) {
	// Given a station listing open_pr and a claude that commits a file and calls open_pr
	f := prFixture(t, &pullsGitHub{})

	// When the run ends
	openPRRun(t, f, commitScript(filepath.Join(t.TempDir(), "head")), "{}")

	// Then the work item holds PR #12 and its URL
	number, url, err := f.store.PullRequest(t.Context(), detail(t, f.store).Run.ID)
	if err != nil || number != 12 || url != "https://github.com/acme/widgets/pull/12" {
		t.Errorf("PullRequest = %d, %q, %v; want 12 and its URL", number, url, err)
	}
}

func TestFinish_IsRefusedAtAStationListingOpenPRWithoutAnOpenPR(t *testing.T) {
	// Given a station listing open_pr and a claude that commits a file and calls finish without open_pr
	gh := &pullsGitHub{}
	f := prFixture(t, gh)
	out := filepath.Join(t.TempDir(), "finish")
	fakeClaudeStream(t, "success.jsonl", commitScript(filepath.Join(t.TempDir(), "head"))+"\n"+
		"finish '"+`{"summary":"Done.","short":"done"}`+"' '"+out+"'")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then finish is refused, telling the agent to call open_pr
	answer := readToolAnswer(t, out)
	if !answer.IsError || answer.Content[0].Text != "this station needs an open PR before finish: call open_pr" {
		t.Errorf("finish answer = %+v, want the open PR refusal", answer)
	}
}

func TestOpenPR_RefusesWithoutPushingOrOpening(t *testing.T) {
	tests := []struct {
		name   string
		script string
		args   string
		want   string
	}{
		{name: "an argument", script: commitScript("/dev/null"), args: `{"draft":true}`, want: "takes no arguments"},
		{name: "a dirty tree", script: "echo made > made.txt", args: "{}", want: "uncommitted changes"},
		{name: "no commits beyond the base", script: "true", args: "{}", want: "no commits beyond origin/main"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a station listing open_pr and a claude that leaves its worktree so
			gh := &pullsGitHub{}
			f := prFixture(t, gh)

			// When the agent calls open_pr
			answer := openPRRun(t, f, tt.script, tt.args)

			// Then the answer is a refusal naming why, no PR was opened and origin has no branch
			if !answer.IsError || !strings.Contains(answer.Content[0].Text, tt.want) {
				t.Errorf("answer = %+v, want a refusal containing %q", answer, tt.want)
			}
			if posts := gh.posts(); len(posts) != 0 {
				t.Errorf("POSTs = %+v, want none", posts)
			}
			if refs := gitIn(t, originOf(t, f.clone), "for-each-ref", "refs/heads/schematicx/"); refs != "" {
				t.Errorf("origin's branches = %q, want none pushed", refs)
			}
		})
	}
}

func TestOpenPR_AnswersAnOpenPRAsItIsAfterPushingWithoutOpeningAnother(t *testing.T) {
	// Given a fake GitHub with PR #5 open for the branch and a claude that commits a file
	gh := &pullsGitHub{pulls: []map[string]any{ghPull(5, "open", false)}}
	f := prFixture(t, gh)
	head := filepath.Join(t.TempDir(), "head")

	// When the agent calls open_pr
	answer := openPRRun(t, f, commitScript(head), "{}")

	// Then the answer is PR #5 with its URL, no PR was posted, and origin has the new commit
	if answer.IsError || answer.Content[0].Text != "PR #5 is open: https://github.com/acme/widgets/pull/5" {
		t.Errorf("answer = %+v, want PR #5 with its URL", answer)
	}
	if posts := gh.posts(); len(posts) != 0 {
		t.Errorf("POSTs = %+v, want none", posts)
	}
	if got := strings.TrimSpace(gitIn(t, originOf(t, f.clone), "rev-parse", "refs/heads/"+branch)); got !=
		readFileTrimmed(t, head) {
		t.Errorf("origin's %s = %s, want the new commit", branch, got)
	}
}

func TestOpenPR_RefusesWhenTheBranchsPRIsClosedOrMerged(t *testing.T) {
	for _, tt := range []struct {
		name   string
		merged bool
		want   string
	}{{name: "closed", want: "PR #5 of " + branch + " is closed"}, {name: "merged", merged: true, want: "is merged"}} {
		t.Run(tt.name, func(t *testing.T) {
			// Given a fake GitHub with PR #5 of the branch closed or merged and a claude that commits a file
			gh := &pullsGitHub{pulls: []map[string]any{ghPull(5, "closed", tt.merged)}}
			f := prFixture(t, gh)

			// When the agent calls open_pr
			answer := openPRRun(t, f, commitScript(filepath.Join(t.TempDir(), "head")), "{}")

			// Then the answer is a refusal naming the PR's state and no PR was posted
			if !answer.IsError || !strings.Contains(answer.Content[0].Text, tt.want) {
				t.Errorf("answer = %+v, want a refusal containing %q", answer, tt.want)
			}
			if posts := gh.posts(); len(posts) != 0 {
				t.Errorf("POSTs = %+v, want none", posts)
			}
		})
	}
}

func TestOpenPR_AnswersARejectedPushWithGitsMessageAndOpensNoPR(t *testing.T) {
	// Given origin already has a different commit on the branch, and a claude that commits a file
	gh := &pullsGitHub{}
	f := prFixture(t, gh)
	other := strings.TrimSpace(gitIn(t, f.clone, "-c", "user.name=t", "-c", "user.email=t", "commit-tree",
		"HEAD^{tree}", "-p", "HEAD", "-m", "other"))
	gitIn(t, f.clone, "push", "--quiet", "origin", other+":refs/heads/"+branch)

	// When the agent calls open_pr
	answer := openPRRun(t, f, commitScript(filepath.Join(t.TempDir(), "head")), "{}")

	// Then the answer is the rejection with git's message, origin's branch is unchanged, and no PR was posted
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "git push was rejected") ||
		!strings.Contains(answer.Content[0].Text, "[rejected]") {
		t.Errorf("answer = %+v, want the rejected push with git's message", answer)
	}
	if got := strings.TrimSpace(gitIn(t, originOf(t, f.clone), "rev-parse", "refs/heads/"+branch)); got != other {
		t.Errorf("origin's %s = %s, want it still at %s", branch, got, other)
	}
	if posts := gh.posts(); len(posts) != 0 {
		t.Errorf("POSTs = %+v, want none", posts)
	}
}

func TestOpenPR_IsRefusedWithoutAGitHubClient(t *testing.T) {
	// Given a station listing open_pr with no GitHub client
	f := prFixture(t, &pullsGitHub{})
	f.runner.Pulls = nil

	// When the agent calls open_pr
	answer := openPRRun(t, f, commitScript(filepath.Join(t.TempDir(), "head")), "{}")

	// Then the answer is an error saying GitHub cannot be reached
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "no GitHub client") {
		t.Errorf("answer = %+v, want a refusal naming the missing GitHub client", answer)
	}
}
