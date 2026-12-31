package engine_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/engine/fakeclaude"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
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
		pr := map[string]any{
			"number": 12, "html_url": "https://github.com/acme/widgets/pull/12", "state": "open",
			"title": "Label the button", "additions": 214, "deletions": 38,
		}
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
	return commitFilesScript(head, "echo made > made.txt")
}

// commitFilesScript is a claude script line that runs write, commits every file it made, and notes the commit in head.
func commitFilesScript(head, write string) string {
	return write + " && git add -A && git -c user.name=t -c user.email=t commit -q -m made && " +
		"git rev-parse HEAD > '" + head + "'"
}

// prFixture is a fixture whose implement station lists open_pr, reading the fake GitHub gh.
func prFixture(t *testing.T, gh http.Handler) fixture {
	t.Helper()
	f := newFixture(t, "")
	station := &f.engine.Definition.Current().Factories[0].Stations[0]
	station.Tools = append(station.Tools, factory.Tool{Name: "open_pr"})
	server := httptest.NewServer(gh)
	t.Cleanup(server.Close)
	f.engine.Pulls = &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t")}
	return f
}

// openPRRun runs G-1 at a station listing open_pr with a claude that runs script, then calls open_pr with args, and
// answers what open_pr answered.
func openPRRun(t *testing.T, f fixture, script, args string) toolAnswer {
	t.Helper()
	out := filepath.Join(t.TempDir(), "answer")
	fakeClaudeStream(t, f.engine, "success.jsonl", script+"\ntool open_pr '"+args+"' '"+out+"'")
	if err := f.engine.RunOnce(t.Context()); err != nil {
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
	t.Parallel()

	// Given a station listing open_pr and a claude that commits a file, calls open_pr, then finish
	gh := &pullsGitHub{}
	f := prFixture(t, gh)
	dir := t.TempDir()
	head, prOut, finishOut := filepath.Join(dir, "head"), filepath.Join(dir, "pr"), filepath.Join(dir, "finish")
	fakeClaudeStream(t, f.engine, "success.jsonl", commitScript(head)+"\ntool open_pr '{}' '"+prOut+"'\n"+
		"finish '{\"summary\":\"Opened the PR.\",\"short\":\"pr opened\"}' '"+finishOut+"'")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then origin has the branch at the commit, GitHub got one PR from it into main closing #7, and the run is done
	commit := readFileTrimmed(t, head)
	if got := strings.TrimSpace(gitIn(t, f.origin, "rev-parse", "refs/heads/"+branch)); got != commit {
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
	if d := detail(t, f.store); d.Run == nil || d.Run.Status != factory.RunDone {
		t.Errorf("run = %+v, want done", d.Run)
	}
}

func TestOpenPR_PushesAndOpensThePRWhileTheTurnHoldsTheRunnersOnlyPlace(t *testing.T) {
	t.Parallel()

	// Given a station listing open_pr, a runner of one place, and a claude that commits a file and calls open_pr
	f := prFixture(t, &pullsGitHub{})
	f.setPlaces(t, 1)
	head := filepath.Join(t.TempDir(), "head")

	// When the agent, in the only place, calls open_pr
	answer := openPRRun(t, f, commitScript(head), "{}")

	// Then the PR is answered open and origin has the branch at the commit
	if answer.IsError || answer.Content[0].Text != "PR #12 is open: https://github.com/acme/widgets/pull/12" {
		t.Errorf("open_pr answer = %+v, want PR #12 with its URL", answer)
	}
	if got, commit := originBranch(t, f), readFileTrimmed(t, head); got != commit {
		t.Errorf("origin's %s = %s, want the commit %s", branch, got, commit)
	}
}

func TestOpenPR_StoresThePRNumberAndURLOnTheWorkItem(t *testing.T) {
	t.Parallel()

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

func TestOpenPR_StoresTheOpenedPRsTitleAndChangedLinesOnTheWorkItem(t *testing.T) {
	t.Parallel()

	// Given a station listing open_pr, a GitHub that opens PR #12 titled Label the button with +214 -38, and a claude
	// that commits a file and calls open_pr
	f := prFixture(t, &pullsGitHub{})

	// When the run ends
	openPRRun(t, f, commitScript(filepath.Join(t.TempDir(), "head")), "{}")

	// Then the work item's PR has that title and those line counts
	pr := detail(t, f.store).PR
	if pr == nil || pr.Title != "Label the button" || pr.Additions == nil || *pr.Additions != 214 ||
		pr.Deletions == nil || *pr.Deletions != 38 {
		t.Errorf("PR = %+v, want title Label the button, 214 additions and 38 deletions", pr)
	}
}

func TestFinish_IsRefusedAtAStationListingOpenPRWithoutAnOpenPR(t *testing.T) {
	t.Parallel()

	// Given a station listing open_pr and a claude that commits a file and calls finish without open_pr
	gh := &pullsGitHub{}
	f := prFixture(t, gh)
	out := filepath.Join(t.TempDir(), "finish")
	fakeClaudeStream(t, f.engine, "success.jsonl", commitScript(filepath.Join(t.TempDir(), "head"))+"\n"+
		"finish '"+`{"summary":"Done.","short":"done"}`+"' '"+out+"'")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then finish is refused, telling the agent to call open_pr
	answer := readToolAnswer(t, out)
	if !answer.IsError || answer.Content[0].Text != "this station needs an open PR before finish: call open_pr" {
		t.Errorf("finish answer = %+v, want the open PR refusal", answer)
	}
}

// closedAfterOpenGitHub is a pullsGitHub that, once PR #12 is opened, answers it with state and merged.
type closedAfterOpenGitHub struct {
	*pullsGitHub
	merged bool
}

func (g closedAfterOpenGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet && len(g.posts()) > 0 {
		_ = json.NewEncoder(w).Encode([]map[string]any{ghPull(12, "closed", g.merged)})
		return
	}
	g.pullsGitHub.ServeHTTP(w, r)
}

func TestFinish_AtAStationListingOpenPRTakesAMergedPRAndRefusesAClosedOne(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name   string
		merged bool
		want   string
	}{
		{name: "merged", merged: true},
		{
			name: "closed without merging",
			want: "this station needs an open PR before finish: call open_pr; PR #12 is no longer open",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// Given a station listing open_pr, a claude that commits, calls open_pr and finishes, and a GitHub
			// whose PR #12, once opened, is closed, merged or not
			f := prFixture(t, closedAfterOpenGitHub{pullsGitHub: &pullsGitHub{}, merged: tt.merged})
			dir := t.TempDir()
			finishOut := filepath.Join(dir, "finish")
			fakeClaudeStream(t, f.engine, "success.jsonl", commitScript(filepath.Join(dir, "head"))+
				"\ntool open_pr '{}' '"+filepath.Join(dir, "pr")+"'\n"+
				"finish '{\"summary\":\"PR #12 was merged on GitHub.\",\"short\":\"pr merged\"}' '"+finishOut+"'")

			// When the engine runs once
			if err := f.engine.RunOnce(t.Context()); err != nil {
				t.Fatalf("RunOnce: %v", err)
			}

			// Then finish is accepted for the merged PR and refused for the closed one
			answer := readToolAnswer(t, finishOut)
			if tt.want == "" && answer.IsError {
				t.Errorf("finish answer = %+v, want it accepted", answer)
			}
			if tt.want != "" && (!answer.IsError || answer.Content[0].Text != tt.want) {
				t.Errorf("finish answer = %+v, want the refusal %q", answer, tt.want)
			}
		})
	}
}

func TestOpenPR_RefusesWithoutPushingOrOpening(t *testing.T) {
	t.Parallel()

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
			if refs := gitIn(t, f.origin, "for-each-ref", "refs/heads/schematicx/"); refs != "" {
				t.Errorf("origin's branches = %q, want none pushed", refs)
			}
		})
	}
}

func TestOpenPR_AnswersAnOpenPRAsItIsAfterPushingWithoutOpeningAnother(t *testing.T) {
	t.Parallel()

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
	if got := strings.TrimSpace(gitIn(t, f.origin, "rev-parse", "refs/heads/"+branch)); got !=
		readFileTrimmed(t, head) {
		t.Errorf("origin's %s = %s, want the new commit", branch, got)
	}
}

func TestOpenPR_RefusesWhenTheBranchsPRIsClosedOrMerged(t *testing.T) {
	t.Parallel()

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
	t.Parallel()

	// Given origin already has a different commit on the branch, and a claude that commits a file
	gh := &pullsGitHub{}
	f := prFixture(t, gh)
	other := strings.TrimSpace(gitIn(t, f.clone, "-c", "user.name=t", "-c", "user.email=t", "commit-tree",
		"HEAD^{tree}", "-p", "HEAD", "-m", "other"))
	gitIn(t, f.clone, "push", "--quiet", f.origin, other+":refs/heads/"+branch)

	// When the agent calls open_pr
	answer := openPRRun(t, f, commitScript(filepath.Join(t.TempDir(), "head")), "{}")

	// Then the answer is the rejection with git's message, origin's branch is unchanged, and no PR was posted
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "git push was rejected") ||
		!strings.Contains(answer.Content[0].Text, "[rejected]") {
		t.Errorf("answer = %+v, want the rejected push with git's message", answer)
	}
	if got := strings.TrimSpace(gitIn(t, f.origin, "rev-parse", "refs/heads/"+branch)); got != other {
		t.Errorf("origin's %s = %s, want it still at %s", branch, got, other)
	}
	if posts := gh.posts(); len(posts) != 0 {
		t.Errorf("POSTs = %+v, want none", posts)
	}
}

func TestOpenPR_IsRefusedWithoutAGitHubClient(t *testing.T) {
	t.Parallel()

	// Given a station listing open_pr with no GitHub client
	f := prFixture(t, &pullsGitHub{})
	f.engine.Pulls = nil

	// When the agent calls open_pr
	answer := openPRRun(t, f, commitScript(filepath.Join(t.TempDir(), "head")), "{}")

	// Then the answer is an error saying GitHub cannot be reached
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "no GitHub client") {
		t.Errorf("answer = %+v, want a refusal naming the missing GitHub client", answer)
	}
}

// fakePRSummary makes the fake claude run script, with claude's arguments and stdin, when it is asked for a PR summary.
func fakePRSummary(t *testing.T, script string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "summary.sh")
	if err := os.WriteFile(path, []byte(script+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(fakeclaude.EnvPRSummary, path)
}

// postedPRBody is the body of the one PR posted to gh.
func postedPRBody(t *testing.T, gh *pullsGitHub) string {
	t.Helper()
	posts := gh.posts()
	if len(posts) != 1 {
		t.Fatalf("POSTs = %+v, want one", posts)
	}
	var body map[string]string
	if err := json.Unmarshal([]byte(posts[0].Body), &body); err != nil {
		t.Fatalf("POST body %q: %v", posts[0].Body, err)
	}
	return body["body"]
}

func TestOpenPR_BodyIsClaudesSummaryFollowedByTheClosingLine(t *testing.T) {
	// Given a claude that answers a PR summary request with a summary between blank lines
	gh := &pullsGitHub{}
	f := prFixture(t, gh)
	fakePRSummary(t, `printf '\n  The button gets the label Save.\n\n'`)

	// When the agent commits a file and calls open_pr
	openPRRun(t, f, commitScript(filepath.Join(t.TempDir(), "head")), "{}")

	// Then the PR's body is the trimmed summary, a blank line and Closes #7
	if got, want := postedPRBody(t, gh), "The button gets the label Save.\n\nCloses #7"; got != want {
		t.Errorf("PR body = %q, want %q", got, want)
	}
}

func TestOpenPR_SummaryPromptIsTheFactorysPRSummaryFollowedByTheIssueAndTheDiff(t *testing.T) {
	// Given a factory with a pr-summary.md and a claude that saves the summary prompt it gets
	gh := &pullsGitHub{}
	f := prFixture(t, gh)
	f.engine.Definition.Current().Factories[0].PRSummary = "Summarise the PR for the release notes.\n"
	prompt := filepath.Join(t.TempDir(), "prompt")
	fakePRSummary(t, `cat > '`+prompt+`'; echo Summary.`)

	// When the agent commits made.txt and calls open_pr
	openPRRun(t, f, commitScript(filepath.Join(t.TempDir(), "head")), "{}")

	// Then the prompt opens with pr-summary.md's text and holds the issue's title and the diff adding made.txt
	got := readFileTrimmed(t, prompt)
	if !strings.HasPrefix(got, "Summarise the PR for the release notes.\n\n<issue_title>\nLabel the button\n</issue_title>") ||
		!strings.Contains(got, "<diff>\ndiff --git a/made.txt b/made.txt") {
		t.Errorf("summary prompt = %q, want pr-summary.md, then the issue title and the diff of made.txt", got)
	}
}

func TestOpenPR_SummaryPromptHoldsTheWholeDiffAndItsStatWhenTheDiffIsSmall(t *testing.T) {
	// Given a claude that saves the summary prompt it gets
	gh := &pullsGitHub{}
	f := prFixture(t, gh)
	prompt := filepath.Join(t.TempDir(), "prompt")
	fakePRSummary(t, `cat > '`+prompt+`'; echo Summary.`)

	// When the agent commits made.txt and calls open_pr
	openPRRun(t, f, commitScript(filepath.Join(t.TempDir(), "head")), "{}")

	// Then the prompt holds the uncut diff followed by a diff stat naming made.txt
	got := readFileTrimmed(t, prompt)
	if strings.Contains(got, "(the diff is cut off here)") {
		t.Errorf("summary prompt = %q, want the diff uncut", got)
	}
	diff, stat := strings.Index(got, "</diff>"), strings.Index(got, "<diff_stat>\n")
	if diff < 0 || stat < diff || !strings.Contains(got[stat:], "made.txt") {
		t.Errorf("summary prompt = %q, want a diff_stat section naming made.txt after the diff", got)
	}
}

func TestOpenPR_SummaryPromptHoldsTheDiffStatUnderACutDiff(t *testing.T) {
	// Given a claude that saves the summary prompt it gets
	gh := &pullsGitHub{}
	f := prFixture(t, gh)
	prompt := filepath.Join(t.TempDir(), "prompt")
	fakePRSummary(t, `cat > '`+prompt+`'; echo Summary.`)

	// When the agent commits a file of over 64 KiB and a small made.txt, which sorts after it, and calls open_pr
	write := "seq 1 20000 > big.txt && echo made > made.txt"
	openPRRun(t, f, commitFilesScript(filepath.Join(t.TempDir(), "head"), write), "{}")

	// Then the prompt cuts the diff, then holds a diff stat naming both files, then the line saying claude has no tools
	got := readFileTrimmed(t, prompt)
	cut := strings.Index(got, "(the diff is cut off here)")
	stat := strings.Index(got, "<diff_stat>\n")
	noTools := strings.Index(got, "You have no tools: do not run commands or read files.")
	if cut < 0 || stat < cut || noTools < stat {
		t.Fatalf("summary prompt = %q, want the cut diff, then the diff stat, then the no-tools line", got)
	}
	section := got[stat:noTools]
	if !strings.Contains(section, "big.txt") || !strings.Contains(section, "made.txt") {
		t.Errorf("diff stat section = %q, want big.txt and made.txt", section)
	}
}

func TestOpenPR_SummaryPromptIsTheBuiltInOneWithoutPRSummary(t *testing.T) {
	// Given a factory without a pr-summary.md and a claude that saves the summary prompt it gets
	gh := &pullsGitHub{}
	f := prFixture(t, gh)
	prompt := filepath.Join(t.TempDir(), "prompt")
	fakePRSummary(t, `cat > '`+prompt+`'; echo Summary.`)

	// When the agent commits a file and calls open_pr
	openPRRun(t, f, commitScript(filepath.Join(t.TempDir(), "head")), "{}")

	// Then the prompt opens with the built-in instruction to describe the pull request
	if got := readFileTrimmed(t, prompt); !strings.HasPrefix(got, "Write the description of a pull request") {
		t.Errorf("summary prompt = %q, want the built-in prompt", got)
	}
}

func TestOpenPR_FallsBackToTheImplementsBodyWhenClaudeFails(t *testing.T) {
	tests := []struct {
		name   string
		script string
	}{
		{name: "claude exits 1", script: "echo partial; exit 1"},
		{name: "claude runs past the limit", script: "echo partial; sleep 30"},
		{name: "claude writes nothing", script: "printf '\\n'"},
		{
			name:   "claude writes a tool call",
			script: `printf '%s\n' '<invoke name="Bash"><parameter name="command">git log main..HEAD</parameter></invoke>'`,
		},
		{name: "claude writes an invoke tag", script: `printf '%s\n' 'Adds a label. <invoke name="Bash">'`},
		{name: "claude writes a parameter tag", script: `printf '%s\n' 'Adds a label. <parameter name="command">'`},
		{name: "claude writes a function_calls tag", script: `printf '%s\n' 'Adds a label. <function_calls>'`},
		{name: "claude writes an antml prefix", script: `printf '%s\n' 'Adds a label. antml:invoke'`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a claude that fails at the PR summary, under a short summary limit
			gh := &pullsGitHub{}
			f := prFixture(t, gh)
			f.engine.PRSummaryLimit = 300 * time.Millisecond
			fakePRSummary(t, tt.script)

			// When the agent commits a file and calls open_pr
			answer := openPRRun(t, f, commitScript(filepath.Join(t.TempDir(), "head")), "{}")

			// Then the PR is opened with the fallback body closing #7
			if answer.IsError || answer.Content[0].Text != "PR #12 is open: https://github.com/acme/widgets/pull/12" {
				t.Errorf("answer = %+v, want PR #12 opened", answer)
			}
			if got, want := postedPRBody(t, gh), "This PR implements #7: Label the button\n\nCloses #7"; got != want {
				t.Errorf("PR body = %q, want %q", got, want)
			}
		})
	}
}

func TestOpenPR_BodyOfAnItemWithoutAnIssueHasNoClosingLine(t *testing.T) {
	tests := []struct {
		name, script, want string
	}{
		{name: "with claude's summary", script: "echo Swept the branches.", want: "Swept the branches."},
		{name: "with the fallback body", script: "exit 1", want: "This PR implements Sweep stale branches"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a scheduled G-1 without an issue at a station listing open_pr, and the case's PR summary claude
			gh := &pullsGitHub{}
			f := newScheduledFixture(t)
			f.engine.Definition.Current().Factories[0].Stations[0].Tools = []factory.Tool{{Name: "open_pr"}}
			server := httptest.NewServer(gh)
			t.Cleanup(server.Close)
			f.engine.Pulls = &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t")}
			fakePRSummary(t, tt.script)

			// When the agent commits a file and calls open_pr
			openPRRun(t, f, commitScript(filepath.Join(t.TempDir(), "head")), "{}")

			// Then the PR's body has no Closes line
			if got := postedPRBody(t, gh); got != tt.want {
				t.Errorf("PR body = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestOpenPR_FallbackBodyLeavesOutATitleHoldingToolCallMarkup(t *testing.T) {
	tests := []struct {
		name  string
		issue int
		want  string
	}{
		{name: "with an issue", issue: 7, want: "This PR implements #7.\n\nCloses #7"},
		{name: "without an issue", want: "This PR implements its work item."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given G-1 titled with tool-call markup at a station listing open_pr, and a claude that fails at the summary
			gh := &pullsGitHub{}
			item := factory.WorkItem{
				Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
				Ticket: github.Ticket("acme/widgets", github.Issue{
					Number: tt.issue, CreatedAt: now.Add(-time.Hour),
				}, factory.InProgress),
				Title:   `Remove <invoke name="Bash">`,
				Station: "implement", CreatedAt: now.Add(-time.Minute),
			}
			if tt.issue == 0 {
				item.Ticket, item.ScheduledBy = nil, "implement"
			}
			f := newFixtureForItem(t, "", item, nil)
			f.engine.Definition.Current().Factories[0].Stations[0].Tools = []factory.Tool{{Name: "open_pr"}}
			server := httptest.NewServer(gh)
			t.Cleanup(server.Close)
			f.engine.Pulls = &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t")}
			fakePRSummary(t, "exit 1")

			// When the agent commits a file and calls open_pr
			openPRRun(t, f, commitScript(filepath.Join(t.TempDir(), "head")), "{}")

			// Then the fallback body names no title
			if got := postedPRBody(t, gh); got != tt.want {
				t.Errorf("PR body = %q, want %q", got, tt.want)
			}
		})
	}
}

// pushFixture is a fixture whose implement station lists push_branch, reading the fake GitHub gh.
func pushFixture(t *testing.T, gh *pullsGitHub) fixture {
	t.Helper()
	f := newFixture(t, "")
	station := &f.engine.Definition.Current().Factories[0].Stations[0]
	station.Tools = append(station.Tools, factory.Tool{Name: "push_branch"})
	server := httptest.NewServer(gh)
	t.Cleanup(server.Close)
	f.engine.Pulls = &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t")}
	return f
}

// pushBranchRun runs G-1 with a claude that runs script, then calls push_branch with args, and answers its answer.
func pushBranchRun(t *testing.T, f fixture, script, args string) toolAnswer {
	t.Helper()
	out := filepath.Join(t.TempDir(), "answer")
	fakeClaudeStream(t, f.engine, "success.jsonl", script+"\ntool push_branch '"+args+"' '"+out+"'")
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	return readToolAnswer(t, out)
}

// originBranch is the commit origin's branch points at, or "" when origin has no such branch.
func originBranch(t *testing.T, f fixture) string {
	t.Helper()
	return strings.TrimSpace(gitIn(t, f.origin, "for-each-ref", "--format=%(objectname)",
		"refs/heads/"+branch))
}

// moveOriginBranch points origin's branch at a new commit made beside the clone's HEAD, as another clone would.
func moveOriginBranch(t *testing.T, f fixture) {
	t.Helper()
	other := strings.TrimSpace(gitIn(t, f.clone, "-c", "user.name=t", "-c", "user.email=t", "commit-tree",
		"HEAD^{tree}", "-p", "HEAD", "-m", "other"))
	gitIn(t, f.clone, "push", "--quiet", f.origin, other+":refs/heads/"+branch)
}

func TestPushBranch_RefusesWithoutMovingTheRemoteBranch(t *testing.T) {
	t.Parallel()

	openPR := []map[string]any{ghPull(5, "open", false)}
	tests := []struct {
		name       string
		pulls      []map[string]any
		moveOrigin bool
		script     string
		args       string
		want       string
	}{
		{
			name: "an argument", pulls: openPR, script: commitScript("/dev/null"), args: `{"force":true}`,
			want: "takes no arguments",
		},
		{
			name: "a dirty tree", pulls: openPR, script: "echo made > made.txt", args: "{}",
			want: "the worktree has uncommitted changes: commit or remove them first",
		},
		{
			name: "no commits beyond the base", pulls: openPR, script: "true", args: "{}",
			want: branch + " has no commits beyond origin/main: commit your work first",
		},
		{
			name: "another branch", pulls: openPR, script: "git checkout -q -b other && " + commitScript("/dev/null"),
			args: "{}", want: "the worktree is on other, not on the work item's branch " + branch + ": check out " + branch +
				" again",
		},
		{
			name: "a detached HEAD", pulls: openPR, script: commitScript("/dev/null") + " && git checkout -q --detach",
			args: "{}", want: "the worktree's HEAD is not on a branch: check out " + branch + " again",
		},
		{name: "no open PR", script: commitScript("/dev/null"), args: "{}", want: "call open_pr"},
		{
			name: "a rejected push", pulls: openPR, moveOrigin: true, script: commitScript("/dev/null"), args: "{}",
			want: "[rejected]",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a station listing push_branch, a fake GitHub with the case's PRs, and origin's branch as it is
			f := pushFixture(t, &pullsGitHub{pulls: tt.pulls})
			if tt.moveOrigin {
				moveOriginBranch(t, f)
			}
			before := originBranch(t, f)

			// When the agent leaves its worktree so and calls push_branch
			answer := pushBranchRun(t, f, tt.script, tt.args)

			// Then the answer is a refusal naming why and origin's branch is unchanged
			if !answer.IsError || !strings.Contains(answer.Content[0].Text, tt.want) {
				t.Errorf("answer = %+v, want a refusal containing %q", answer, tt.want)
			}
			if got := originBranch(t, f); got != before {
				t.Errorf("origin's %s = %q, want it unchanged at %q", branch, got, before)
			}
		})
	}
}

func TestPushBranch_PushesANewCommitOntoTheOpenPR(t *testing.T) {
	t.Parallel()

	// Given a fake GitHub with PR #5 open for the branch and a claude that commits a file
	f := pushFixture(t, &pullsGitHub{pulls: []map[string]any{ghPull(5, "open", false)}})
	head := filepath.Join(t.TempDir(), "head")

	// When the agent calls push_branch
	answer := pushBranchRun(t, f, commitScript(head), "{}")

	// Then origin's branch is at the new commit and the answer names the commit and PR #5
	commit := readFileTrimmed(t, head)
	if got := originBranch(t, f); got != commit {
		t.Errorf("origin's %s = %q, want the new commit %s", branch, got, commit)
	}
	if answer.IsError || !strings.Contains(answer.Content[0].Text, commit) ||
		!strings.Contains(answer.Content[0].Text, "PR #5") {
		t.Errorf("answer = %+v, want the pushed commit and PR #5", answer)
	}
}

func TestFinish_IsRefusedWithAnUnpushedCommitAndAcceptedAfterPushBranch(t *testing.T) {
	t.Parallel()

	// Given a station listing push_branch, PR #5 open, and a claude that commits, finishes, pushes, finishes again
	f := pushFixture(t, &pullsGitHub{pulls: []map[string]any{ghPull(5, "open", false)}})
	dir := t.TempDir()
	early, pushed, late := filepath.Join(dir, "early"), filepath.Join(dir, "push"), filepath.Join(dir, "late")
	finish := `{"summary":"Pushed the fix.","short":"pushed"}`
	fakeClaudeStream(t, f.engine, "success.jsonl", commitScript(filepath.Join(dir, "head"))+"\n"+
		"finish '"+finish+"' '"+early+"'\ntool push_branch '{}' '"+pushed+"'\nfinish '"+finish+"' '"+late+"'")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the finish before push_branch is refused for the unpushed commit and the one after it is accepted
	if answer := readToolAnswer(t, early); !answer.IsError ||
		answer.Content[0].Text != "commits are not pushed yet: call push_branch" {
		t.Errorf("first finish answer = %+v, want the unpushed refusal", answer)
	}
	if answer := readToolAnswer(t, pushed); answer.IsError {
		t.Errorf("push_branch answer = %+v, want it pushed", answer)
	}
	if answer := readToolAnswer(t, late); answer.IsError {
		t.Errorf("second finish answer = %+v, want it accepted", answer)
	}
	if d := detail(t, f.store); d.Run == nil || d.Run.Status != factory.RunDone {
		t.Errorf("run = %+v, want done", d.Run)
	}
}

func TestFinish_IsRefusedWhenAnUnpushedCommitIsHiddenByADetachedHead(t *testing.T) {
	t.Parallel()

	// Given a claude that commits and pushes, commits again, then detaches HEAD at the pushed commit and finishes
	f := pushFixture(t, &pullsGitHub{pulls: []map[string]any{ghPull(5, "open", false)}})
	dir := t.TempDir()
	pushed, finished := filepath.Join(dir, "push"), filepath.Join(dir, "finish")
	ran := filepath.Join(dir, "ran")
	fakeClaudeStream(t, f.engine, "success.jsonl", "if [ ! -e '"+ran+"' ]; then touch '"+ran+"'\n"+
		commitScript(filepath.Join(dir, "head"))+"\n"+
		"tool push_branch '{}' '"+pushed+"'\n"+
		"echo more > more.txt && git add more.txt && git -c user.name=t -c user.email=t commit -q -m more && "+
		"git checkout -q --detach HEAD~1\n"+
		`finish '{"summary":"Pushed the fix.","short":"pushed"}' '`+finished+"'\nfi")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the finish is refused, since the branch holds a commit origin lacks
	if answer := readToolAnswer(t, pushed); answer.IsError {
		t.Fatalf("push_branch answer = %+v, want it pushed", answer)
	}
	if answer := readToolAnswer(t, finished); !answer.IsError {
		t.Errorf("finish answer = %+v, want a refusal", answer)
	}
}

func TestFinish_IsRefusedWhenALocalBranchNamedLikeTheRemoteHidesAnUnpushedCommit(t *testing.T) {
	t.Parallel()

	// Given a claude that commits and pushes, commits again, makes a local branch origin/<branch> at HEAD and finishes
	f := pushFixture(t, &pullsGitHub{pulls: []map[string]any{ghPull(5, "open", false)}})
	dir := t.TempDir()
	pushed, finished := filepath.Join(dir, "push"), filepath.Join(dir, "finish")
	ran := filepath.Join(dir, "ran")
	fakeClaudeStream(t, f.engine, "success.jsonl", "if [ ! -e '"+ran+"' ]; then touch '"+ran+"'\n"+
		commitScript(filepath.Join(dir, "head"))+"\n"+
		"tool push_branch '{}' '"+pushed+"'\n"+
		"echo more > more.txt && git add more.txt && git -c user.name=t -c user.email=t commit -q -m more && "+
		"git branch \"origin/$(git symbolic-ref --short HEAD)\"\n"+
		`finish '{"summary":"Pushed the fix.","short":"pushed"}' '`+finished+"'\nfi")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the finish is refused, since origin's branch lacks the second commit
	if answer := readToolAnswer(t, pushed); answer.IsError {
		t.Fatalf("push_branch answer = %+v, want it pushed", answer)
	}
	if answer := readToolAnswer(t, finished); !answer.IsError {
		t.Errorf("finish answer = %+v, want a refusal", answer)
	}
}

func TestPushBranch_PushesWhenALocalBranchNamedLikeTheBaseIsAtHead(t *testing.T) {
	t.Parallel()

	// Given PR #5 open and a claude that commits a file and makes a local branch origin/main at HEAD
	f := pushFixture(t, &pullsGitHub{pulls: []map[string]any{ghPull(5, "open", false)}})
	head := filepath.Join(t.TempDir(), "head")

	// When the agent calls push_branch
	answer := pushBranchRun(t, f, commitScript(head)+" && git branch origin/main", "{}")

	// Then origin's branch is at the new commit
	if commit := readFileTrimmed(t, head); originBranch(t, f) != commit {
		t.Errorf("origin's %s = %q, want the new commit %s; answer = %+v", branch, originBranch(t, f), commit, answer)
	}
}

// watchChanges gives eng fresh Events and returns a func that ends the watch and answers the work items told as
// changed outside their runs, in order.
func watchChanges(eng *engine.Engine) func() []string {
	eng.Events = &engine.Events{}
	all, unsubscribe := eng.Events.SubscribeAll()
	var changed []string
	done := make(chan struct{})
	go func() {
		defer close(done)
		for e := range all {
			if e.Seq == 0 && e.Entry == nil && e.Moved == nil && e.Status == "" {
				changed = append(changed, e.WorkItem)
			}
		}
	}()
	return func() []string {
		unsubscribe()
		<-done
		return changed
	}
}

func TestOpenPR_TellsTheSubscribersOfEveryWorkItemThatTheWorkItemChanged(t *testing.T) {
	t.Parallel()

	// Given a station listing open_pr, a claude that commits a file, calls open_pr and then finish, and a watch on
	// every work item
	f := prFixture(t, &pullsGitHub{})
	dir := t.TempDir()
	fakeClaudeStream(t, f.engine, "success.jsonl", commitScript(filepath.Join(dir, "head"))+"\n"+
		"tool open_pr '{}' '"+filepath.Join(dir, "pr")+"'\n"+
		"finish '{\"summary\":\"Opened the PR.\",\"short\":\"pr opened\"}' '"+filepath.Join(dir, "finish")+"'")
	changes := watchChanges(f.engine)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then G-1 was told as changed once, for its PR
	if diff := cmp.Diff([]string{"G-1"}, changes()); diff != "" {
		t.Errorf("changed work items (-want +got):\n%s", diff)
	}
}

func TestOpenPR_KeepsTheIdentitiesTokenEnvOutOfTheSummaryClaudesEnvironment(t *testing.T) {
	// Given altair configured with ALTAIR_GITHUB_TOKEN set in the engine's environment, an unrelated variable, and a
	// summary claude that records its environment
	t.Setenv("ALTAIR_GITHUB_TOKEN", "altair-token")
	t.Setenv("UNRELATED_SETTING", "kept")
	gh := &pullsGitHub{}
	f := prFixture(t, gh)
	workOf(t, f.engine).HiddenEnvs = []string{"ALTAIR_GITHUB_TOKEN"}
	envFile := filepath.Join(t.TempDir(), "env")
	fakePRSummary(t, `env > '`+envFile+`'; echo Summary.`)

	// When the agent commits a file and calls open_pr
	openPRRun(t, f, commitScript(filepath.Join(t.TempDir(), "head")), "{}")

	// Then the summary claude's environment has no ALTAIR_GITHUB_TOKEN but still has the unrelated variable
	env := strings.Split(readFileTrimmed(t, envFile), "\n")
	if i := slices.IndexFunc(env, func(kv string) bool { return strings.HasPrefix(kv, "ALTAIR_GITHUB_TOKEN=") }); i >= 0 {
		t.Errorf("summary claude env holds %q, want no ALTAIR_GITHUB_TOKEN", env[i])
	}
	if !slices.Contains(env, "UNRELATED_SETTING=kept") {
		t.Errorf("summary claude env lacks UNRELATED_SETTING=kept")
	}
}

// jiraPRFixture is prFixture for a G-1 from Jira ticket ABC-12, whose title and text hold words found nowhere else.
func jiraPRFixture(t *testing.T, gh http.Handler) fixture {
	t.Helper()
	item := issueItem(7, "Move the walrus ledger to the vault.")
	item.Ticket = &factory.Ticket{Tracker: "jira", Key: "ABC-12", TrackerID: "10012", State: factory.InProgress}
	item.Title = "Rotate the zebra keys"
	f := newFixtureForItem(t, "", item, nil)
	station := &f.engine.Definition.Current().Factories[0].Stations[0]
	station.Tools = append(station.Tools, factory.Tool{Name: "open_pr"})
	server := httptest.NewServer(gh)
	t.Cleanup(server.Close)
	f.engine.Pulls = &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t")}
	return f
}

func TestOpenPR_NamesTheJiraKeyAndKeepsTheTicketsTextOffGitHub(t *testing.T) {
	tests := []struct {
		name, script, wantBody string
	}{
		{name: "with claude's summary", script: "echo Moves the ledger.", wantBody: "Moves the ledger.\n\nTicket: ABC-12"},
		{name: "with the fallback body", script: "exit 1", wantBody: "This PR implements ABC-12.\n\nTicket: ABC-12"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given G-1 from Jira ticket ABC-12 at a station listing open_pr, and the case's PR summary claude
			gh := &pullsGitHub{}
			f := jiraPRFixture(t, gh)
			fakePRSummary(t, tt.script)

			// When the agent commits a file and calls open_pr
			openPRRun(t, f, commitScript(filepath.Join(t.TempDir(), "head")), "{}")

			// Then the PR's title is the key, its body names the key, and the pushed branch is named after the key,
			// with none of the ticket's words on GitHub
			posts := gh.posts()
			if len(posts) != 1 {
				t.Fatalf("POSTs = %+v, want one", posts)
			}
			var body map[string]string
			if err := json.Unmarshal([]byte(posts[0].Body), &body); err != nil {
				t.Fatalf("POST body %q: %v", posts[0].Body, err)
			}
			if body["title"] != "ABC-12" || body["body"] != tt.wantBody || body["head"] != "schematicx/G-1-abc-12" {
				t.Errorf("POST body = %v, want title ABC-12, body %q and head schematicx/G-1-abc-12", body, tt.wantBody)
			}
			branches := gitIn(t, f.origin, "for-each-ref", "--format=%(refname)", "refs/heads/")
			if !strings.Contains(branches, "refs/heads/schematicx/G-1-abc-12\n") {
				t.Errorf("origin's branches = %q, want schematicx/G-1-abc-12", branches)
			}
			for _, word := range []string{"zebra", "Rotate", "walrus", "ledger to the vault"} {
				if strings.Contains(posts[0].Body, word) || strings.Contains(branches, strings.ToLower(word)) {
					t.Errorf("%q reached GitHub: POST %s, branches %q", word, posts[0].Body, branches)
				}
			}
		})
	}
}

func TestOpenPR_SummaryPromptOfAJiraTicketHoldsOnlyTheDiff(t *testing.T) {
	// Given G-1 from Jira ticket ABC-12 and a claude that saves the summary prompt it gets
	gh := &pullsGitHub{}
	f := jiraPRFixture(t, gh)
	prompt := filepath.Join(t.TempDir(), "prompt")
	fakePRSummary(t, `cat > '`+prompt+`'; echo Summary.`)

	// When the agent commits made.txt and calls open_pr
	openPRRun(t, f, commitScript(filepath.Join(t.TempDir(), "head")), "{}")

	// Then the prompt holds the diff of made.txt but no issue title, issue body or words of the ticket
	got := readFileTrimmed(t, prompt)
	if !strings.Contains(got, "<diff>\ndiff --git a/made.txt b/made.txt") {
		t.Errorf("summary prompt = %q, want the diff of made.txt", got)
	}
	for _, part := range []string{"<issue_title>", "<issue_body>", "zebra", "walrus"} {
		if strings.Contains(got, part) {
			t.Errorf("summary prompt = %q, want no %q", got, part)
		}
	}
}

func TestOpenPR_SummaryPromptOfAGitHubIssueHoldsItsTitleAndBody(t *testing.T) {
	// Given G-1 from GitHub issue #7 and a claude that saves the summary prompt it gets
	gh := &pullsGitHub{}
	f := prFixture(t, gh)
	prompt := filepath.Join(t.TempDir(), "prompt")
	fakePRSummary(t, `cat > '`+prompt+`'; echo Summary.`)

	// When the agent commits a file and calls open_pr
	openPRRun(t, f, commitScript(filepath.Join(t.TempDir(), "head")), "{}")

	// Then the prompt holds the issue's title and body, and the PR's body closes #7
	got := readFileTrimmed(t, prompt)
	if !strings.Contains(got, "<issue_title>\nLabel the button\n</issue_title>") ||
		!strings.Contains(got, "<issue_body>\nThe save button has no label.\n</issue_body>") {
		t.Errorf("summary prompt = %q, want the issue's title and body", got)
	}
	if got, want := postedPRBody(t, gh), "Summary.\n\nCloses #7"; got != want {
		t.Errorf("PR body = %q, want %q", got, want)
	}
}
