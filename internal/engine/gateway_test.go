package engine_test

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/cgi" //nolint:gosec // httpoxy is fixed since Go 1.6.3, which drops the Proxy header
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/engine/fakeclaude"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/runner"
)

// serveStandIn serves the bare repo at bare as GitHub would over git's HTTP protocol, answering 401 unless the request
// carries key as the gateway sends it, and 503 while the file down exists when it is set. It answers the repo's URL.
func serveStandIn(t *testing.T, bare, key, down string) string {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	backend := &cgi.Handler{
		Path: git,
		Args: []string{"-c", "http.receivepack=true", "http-backend"},
		Env:  []string{"GIT_PROJECT_ROOT=" + filepath.Dir(bare), "GIT_HTTP_EXPORT_ALL=1"},
	}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+key))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down != "" {
			if _, err := os.Stat(down); err == nil {
				http.Error(w, "GitHub is down", http.StatusServiceUnavailable)
				return
			}
		}
		if r.Header.Get("Authorization") != want {
			w.Header().Set("WWW-Authenticate", `Basic realm="GitHub"`)
			http.Error(w, "no access", http.StatusUnauthorized)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return server.URL + "/" + filepath.Base(bare)
}

// losingAccess serves the stand-in at standIn, answering 404 as GitHub does for a key without access while the file
// lost exists. It answers the repo's URL.
func losingAccess(t *testing.T, standIn, lost string) string {
	t.Helper()
	target, err := url.Parse(standIn)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: target.Scheme, Host: target.Host})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := os.Stat(lost); err == nil {
			http.Error(w, "Repository not found", http.StatusNotFound)
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return server.URL + target.Path
}

// refsOf is every ref of the git repo at dir with its commit.
func refsOf(t *testing.T, dir string) string {
	t.Helper()
	return gitIn(t, dir, "for-each-ref", "--format=%(refname) %(objectname)")
}

// withPrePushHook makes the hook script the pre-push hook of f's runner clone.
func withPrePushHook(t *testing.T, f fixture, script string) {
	t.Helper()
	hooks := t.TempDir()
	fakeclaude.WriteExecutable(t, filepath.Join(hooks, "pre-push"), "#!/bin/sh\n"+script+"\n")
	// A core.hooksPath in the user's global git config would otherwise bypass the clone's hooks.
	gitIn(t, f.clone, "config", "core.hooksPath", hooks)
}

func TestPushBranch_TheKeyIsNowhereWhereTheAgentWorksAndGitHubGetsTheAgentsCommits(t *testing.T) {
	t.Parallel()

	// Given G-1 with an open PR and a stand-in GitHub that refuses any request without the gateway's key, and a claude
	// that commits, opens the PR, commits again, pushes, and notes every file of its worktree and the runner's clones
	// that holds the key
	gh := &pullsGitHub{}
	f := prFixture(t, gh)
	station := &f.engine.Definition.Current().Factories[0].Stations[0]
	station.Tools = append(station.Tools, factory.Tool{Name: "push_branch"})
	f.gateway.setStandIn("Acme/Widgets", serveStandIn(t, f.origin, testGitHubKey, ""))
	dir := t.TempDir()
	first, second := filepath.Join(dir, "first"), filepath.Join(dir, "second")
	opened, pushed, found := filepath.Join(dir, "opened"), filepath.Join(dir, "pushed"), filepath.Join(dir, "found")
	basic := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + testGitHubKey))
	clones := filepath.Join(f.home, "clones")
	fakeClaudeStream(t, f.engine, "success.jsonl", "if [ ! -e '"+found+"' ]; then\n"+commitScript(first)+"\n"+
		"tool open_pr '{}' '"+opened+"'\n"+
		commitFilesScript(second, "echo more > more.txt")+"\n"+
		"tool push_branch '{}' '"+pushed+"'\n"+
		"grep -rlF -e '"+testGitHubKey+"' -e '"+basic+"' \"$PWD\" '"+clones+"' > '"+found+"' || true\nfi")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the PR was opened and pushed onto, the stand-in has the branch at the second commit, and no file where the
	// agent worked, nor under the runner's clones and worktrees afterwards, holds the key
	if answer := readToolAnswer(t, opened); answer.IsError {
		t.Errorf("open_pr = %+v, want the PR opened", answer)
	}
	if answer := readToolAnswer(t, pushed); answer.IsError {
		t.Errorf("push_branch = %+v, want the commit pushed", answer)
	}
	if got, want := originBranch(t, f), readFileTrimmed(t, second); got != want {
		t.Errorf("the stand-in's %s = %q, want the agent's second commit %s", branch, got, want)
	}
	if got := readFileTrimmed(t, found); got != "" {
		t.Errorf("files holding the key while the agent worked:\n%s", got)
	}
	for _, folder := range []string{clones, filepath.Join(f.home, "checkouts")} {
		out, err := exec.CommandContext(t.Context(), "grep", "-rlF", "-e", testGitHubKey, "-e", basic, folder).Output()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 {
			t.Errorf("grep for the key under %s = %v, files:\n%s, want none found", folder, err, out)
		}
	}
}

func TestPushBranch_AnswersTheFailingPrePushHooksOutputAndSendsNothing(t *testing.T) {
	t.Parallel()

	// Given PR #5 open, and a pre-push hook of the repo that fails with a message
	f := pushFixture(t, &pullsGitHub{pulls: []map[string]any{ghPull(5, "open", false)}})
	withPrePushHook(t, f, "echo 'lint failed: tabs in made.txt' >&2\nexit 1")
	before := refsOf(t, f.origin)

	// When the agent commits and calls push_branch
	answer := pushBranchRun(t, f, commitScript("/dev/null"), "{}")

	// Then the answer holds the hook's output, and the stand-in's refs are unchanged
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "lint failed: tabs in made.txt") {
		t.Errorf("answer = %+v, want the hook's output", answer)
	}
	if after := refsOf(t, f.origin); after != before {
		t.Errorf("the stand-in's refs = %q, want them unchanged at %q", after, before)
	}
}

func TestPushBranch_RunsAPassingPrePushHookOncePerPushWithoutTheKey(t *testing.T) {
	t.Parallel()

	// Given PR #5 open, and a pre-push hook that notes each time it runs and any setting or variable naming the key
	f := pushFixture(t, &pullsGitHub{pulls: []map[string]any{ghPull(5, "open", false)}})
	dir := t.TempDir()
	ran, keys := filepath.Join(dir, "ran"), filepath.Join(dir, "keys")
	withPrePushHook(t, f, "echo ran >> '"+ran+"'\n{ env; git config --list; } | grep -F '"+testGitHubKey+"' >> '"+
		keys+"'\ntrue")
	first, second := filepath.Join(dir, "first"), filepath.Join(dir, "second")

	// When the agent commits and pushes twice
	fakeClaudeStream(t, f.engine, "success.jsonl", "if [ ! -e '"+second+"' ]; then\n"+
		commitScript("/dev/null")+"\ntool push_branch '{}' '"+first+"'\n"+
		commitFilesScript("/dev/null", "echo more > more.txt")+"\ntool push_branch '{}' '"+second+"'\nfi")
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then both pushes went through, the hook ran once for each, and it never saw the key
	for _, out := range []string{first, second} {
		if answer := readToolAnswer(t, out); answer.IsError {
			t.Errorf("push_branch = %+v, want the commit pushed", answer)
		}
	}
	if got := readFileTrimmed(t, ran); got != "ran\nran" {
		t.Errorf("the hook ran %q, want twice", got)
	}
	if data, _ := os.ReadFile(keys); len(data) != 0 {
		t.Errorf("the hook saw the key: %s", data)
	}
}

func TestPushBranch_AnswersThatItCanBeTriedAgainWhileGitHubIsDownAndPushesOnceItIsBack(t *testing.T) {
	t.Parallel()

	// Given PR #5 open, G-1's branch made by a first run, and then a stand-in GitHub that is down until the agent
	// removes the file down
	f := pushFixture(t, &pullsGitHub{pulls: []map[string]any{ghPull(5, "open", false)}})
	down := filepath.Join(t.TempDir(), "down")
	scriptedClaude(t, f.engine, "exit 1", "")
	runOnce(t, f.engine)
	gitIn(t, f.clone, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
	f.gateway.setStandIn("Acme/Widgets", serveStandIn(t, f.origin, testGitHubKey, down))
	if err := os.WriteFile(down, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	head, first, second := filepath.Join(dir, "head"), filepath.Join(dir, "first"), filepath.Join(dir, "second")
	scriptedClaude(t, f.engine, commitScript(head)+" && tool push_branch '{}' '"+first+"' && rm '"+down+"' && "+
		"tool push_branch '{}' '"+second+"'")

	// When the run is retried, and its agent pushes while GitHub is down and again once it is back
	if err := f.engine.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	runOnce(t, f.engine)

	// Then the turn ran, the first push answers that it can be tried again, and the second pushes the commit to the
	// stand-in
	if answer := readToolAnswer(t, first); !answer.IsError || !strings.Contains(answer.Content[0].Text, "try") ||
		!strings.Contains(answer.Content[0].Text, "again") {
		t.Errorf("first push_branch = %+v, want an error saying it can be tried again", answer)
	}
	if answer := readToolAnswer(t, second); answer.IsError {
		t.Errorf("second push_branch = %+v, want the commit pushed", answer)
	}
	if got, want := originBranch(t, f), readFileTrimmed(t, head); got != want {
		t.Errorf("the stand-in's %s = %q, want %s", branch, got, want)
	}
}

func TestPushBranch_ChecksOutAndPushesWhenTheGatewaysCopyWasDeleted(t *testing.T) {
	t.Parallel()

	// Given PR #5 open, and the gateway's copy of the repo deleted before the run
	f := pushFixture(t, &pullsGitHub{pulls: []map[string]any{ghPull(5, "open", false)}})
	if err := os.RemoveAll(filepath.Join(f.home, "gateway", "Acme", "Widgets.git")); err != nil {
		t.Fatal(err)
	}
	head := filepath.Join(t.TempDir(), "head")

	// When the agent commits and calls push_branch
	answer := pushBranchRun(t, f, commitScript(head), "{}")

	// Then the commit is pushed to the stand-in
	if answer.IsError {
		t.Errorf("answer = %+v, want the commit pushed", answer)
	}
	if got, want := originBranch(t, f), readFileTrimmed(t, head); got != want {
		t.Errorf("the stand-in's %s = %q, want %s", branch, got, want)
	}
}

func TestRunOnce_FailsATicketForARepoGitHubRefusesTheKeyForNamingTheRepo(t *testing.T) {
	t.Parallel()

	// Given no runner's clone nor gateway's copy of the repo yet, and a stand-in GitHub that refuses the key
	f := newFixture(t, "")
	for _, dir := range []string{f.clone, filepath.Join(f.home, "gateway", "Acme", "Widgets.git")} {
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
	}
	f.gateway.setStandIn("Acme/Widgets", serveStandIn(t, f.origin, "another-key", ""))
	fakeClaude(t, f.engine, "")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run failed with a reason that says the key has no access to the repo
	d := detail(t, f.store)
	if d.Run == nil || d.Run.Status != factory.RunFailed ||
		!strings.Contains(d.Run.FailureReason, "no access to Acme/Widgets") {
		t.Errorf("run = %+v, want failed naming the repo the key has no access to", d.Run)
	}
}

func TestPushBranch_RefusesABranchOtherThanTheWorkItemsAndLeavesGitHubAsItWas(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, checkout, want string
	}{
		{name: "main", checkout: "main", want: "the worktree is on main"},
		{name: "another work item's branch", checkout: "schematicx/G-2-other", want: "the worktree is on schematicx/G-2-other"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given PR #5 open
			f := pushFixture(t, &pullsGitHub{pulls: []map[string]any{ghPull(5, "open", false)}})
			before := refsOf(t, f.origin)

			// When the agent commits on the other branch and calls push_branch
			answer := pushBranchRun(t, f, "git switch -q --ignore-other-worktrees -C "+tt.checkout+" && "+commitScript("/dev/null"), "{}")

			// Then the push is refused with a message, and the stand-in's refs are as they were
			if !answer.IsError || !strings.Contains(answer.Content[0].Text, tt.want) {
				t.Errorf("answer = %+v, want a refusal saying %q", answer, tt.want)
			}
			if after := refsOf(t, f.origin); after != before {
				t.Errorf("the stand-in's refs = %q, want them unchanged at %q", after, before)
			}
		})
	}
}

func TestRemotePush_RefusesACommitAnotherRunHandedOverAndLeavesGitHubAsItWas(t *testing.T) {
	t.Parallel()

	// Given G-1's branch with a commit that run 1 handed over to the gateway
	f := newFixture(t, "")
	work := workOf(t, f.engine)
	if err := f.engine.Remote.GrantRun(t.Context(), factory.RunGrant{RunID: 1, Repo: "Acme/Widgets"}); err != nil {
		t.Fatal(err)
	}
	prepared, err := work.Prepare(t.Context(), runner.FolderRequest{
		Repo: "Acme/Widgets", Ref: "G-1", RunID: 1, Branch: branch, Authorization: f.engine.Remote.RunAuthorization(1),
	})
	if err != nil || prepared.Failure != nil {
		t.Fatalf("Prepare = %+v, %v", prepared, err)
	}
	worktree := work.WorktreePath("G-1")
	gitIn(t, worktree, "-c", "user.name=t", "-c", "user.email=t", "commit", "--quiet", "--allow-empty", "-m", "work")
	commit := strings.TrimSpace(gitIn(t, worktree, "rev-parse", "HEAD"))
	handed, err := work.HandOver(t.Context(), runner.HandOverRequest{
		Repo: "Acme/Widgets", Ref: "G-1", RunID: 1, Branch: branch, Commit: commit,
		Authorization: f.engine.Remote.RunAuthorization(1),
	})
	if err != nil || handed.Refused {
		t.Fatalf("HandOver = %+v, %v", handed, err)
	}
	grant := factory.RunGrant{RunID: 2, Repo: "Acme/Widgets", Branch: branch, Tools: []string{"push_branch"}}
	if err := f.engine.Remote.GrantRun(t.Context(), grant); err != nil {
		t.Fatal(err)
	}
	before := refsOf(t, f.origin)

	// When the engine's remote is asked to push that commit for run 2, granted the branch with push_branch
	err = f.engine.Remote.Push(t.Context(), "Acme/Widgets", 2, "G-1", branch, commit)

	// Then it is refused as not run 2's, and the stand-in's refs are as they were
	var notRun *factory.NotRunCommitError
	if !errors.As(err, &notRun) {
		t.Errorf("Push = %v, want a *factory.NotRunCommitError", err)
	}
	if after := refsOf(t, f.origin); after != before {
		t.Errorf("the stand-in's refs = %q, want them unchanged at %q", after, before)
	}
}

func TestPushBranch_PushesARebasedCommitInTheSameRunAfterGitHubRefusedThePushBefore(t *testing.T) {
	t.Parallel()

	// Given PR #5 open, and an agent that pushes, sees GitHub's branch move on, commits, pushes, rebases its commit onto
	// GitHub's branch and pushes again
	f := pushFixture(t, &pullsGitHub{pulls: []map[string]any{ghPull(5, "open", false)}})
	dir := t.TempDir()
	first, refused, rebased, head := filepath.Join(dir, "first"), filepath.Join(dir, "refused"),
		filepath.Join(dir, "rebased"), filepath.Join(dir, "head")
	moveGitHub := "git push -q '" + f.origin + "' $(git -c user.name=t -c user.email=t commit-tree 'HEAD^{tree}' " +
		"-p HEAD -m theirs):refs/heads/" + branch
	fakeClaudeStream(t, f.engine, "success.jsonl", "if [ ! -e '"+rebased+"' ]; then\n"+
		commitScript("/dev/null")+"\ntool push_branch '{}' '"+first+"'\n"+moveGitHub+"\n"+
		commitFilesScript("/dev/null", "echo more > more.txt")+"\ntool push_branch '{}' '"+refused+"'\n"+
		"git -c user.name=t -c user.email=t pull -q --rebase origin "+branch+" && git rev-parse HEAD > '"+head+"'\n"+
		"tool push_branch '{}' '"+rebased+"'\nfi")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then GitHub refused the second push, and the rebased commit reached GitHub's branch
	if answer := readToolAnswer(t, refused); !answer.IsError || !strings.Contains(answer.Content[0].Text, "rejected") {
		t.Errorf("second push_branch = %+v, want it rejected", answer)
	}
	if answer := readToolAnswer(t, rebased); answer.IsError {
		t.Errorf("third push_branch = %+v, want the rebased commit pushed", answer)
	}
	if got, want := originBranch(t, f), readFileTrimmed(t, head); got != want {
		t.Errorf("GitHub's %s = %q, want the rebased commit %s", branch, got, want)
	}
}

func TestPushBranch_AnswersThatItCanBeTriedAgainNamingTheRepoWhenTheGatewayCannotTakeTheHandOver(t *testing.T) {
	t.Parallel()

	// Given PR #5 open, and a pre-push hook during which GitHub goes down and the gateway's copy is deleted, so the
	// gateway answers the hand-over 503
	f := pushFixture(t, &pullsGitHub{pulls: []map[string]any{ghPull(5, "open", false)}})
	down := filepath.Join(t.TempDir(), "down")
	f.gateway.setStandIn("Acme/Widgets", serveStandIn(t, f.origin, testGitHubKey, down))
	withPrePushHook(t, f, "rm -rf '"+filepath.Join(f.home, "gateway", "Acme", "Widgets.git")+"' && touch '"+down+"'")
	out := filepath.Join(t.TempDir(), "answer")

	// When the agent commits and calls push_branch
	fakeClaudeStream(t, f.engine, "success.jsonl", "if [ ! -e '"+out+"' ]; then\n"+commitScript("/dev/null")+
		"\ntool push_branch '{}' '"+out+"'\nfi")
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the answer names the repo and says that the push can be tried again, not that it was rejected
	answer := readToolAnswer(t, out)
	text := answer.Content[0].Text
	if !answer.IsError || !strings.Contains(text, "Acme/Widgets") || !strings.Contains(text, "try again") ||
		strings.Contains(text, "rejected") {
		t.Errorf("answer = %+v, want an error naming Acme/Widgets that says to try again", answer)
	}
}

func TestPushBranch_AnswersThatTheKeyHasNoAccessNamingTheRepoWhenTheGatewayCannotRemakeItsCopy(t *testing.T) {
	t.Parallel()

	// Given PR #5 open, and a pre-push hook during which the key loses its access to the repo and the gateway's copy is
	// deleted, so the gateway answers the hand-over 502
	f := pushFixture(t, &pullsGitHub{pulls: []map[string]any{ghPull(5, "open", false)}})
	lost := filepath.Join(t.TempDir(), "lost")
	f.gateway.setStandIn("Acme/Widgets", losingAccess(t, serveStandIn(t, f.origin, testGitHubKey, ""), lost))
	withPrePushHook(t, f, "rm -rf '"+filepath.Join(f.home, "gateway", "Acme", "Widgets.git")+"' && touch '"+lost+"'")
	out := filepath.Join(t.TempDir(), "answer")

	// When the agent commits and calls push_branch
	fakeClaudeStream(t, f.engine, "success.jsonl", "if [ ! -e '"+out+"' ]; then\n"+commitScript("/dev/null")+
		"\ntool push_branch '{}' '"+out+"'\nfi")
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the answer says the key has no access to the repo, and not that the push can be tried again
	answer := readToolAnswer(t, out)
	text := answer.Content[0].Text
	if !answer.IsError || !strings.Contains(text, "no access to Acme/Widgets") || strings.Contains(text, "try again") {
		t.Errorf("answer = %+v, want an error saying the key has no access to Acme/Widgets", answer)
	}
}

func TestRunOnce_EndsTheRunsGrantSoItsKeyFetchesNothingAfterTheRun(t *testing.T) {
	t.Parallel()

	// Given G-1, and a claude that fetches from origin in its worktree before it finishes, failing when it cannot
	f := newFixture(t, "")
	fakeClaude(t, f.engine, "git fetch --quiet origin || exit 1")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run, which fetched with its key, is done, and a fetch with its key afterwards is answered 403
	d := detail(t, f.store)
	if d.Run == nil || d.Run.Status != factory.RunDone {
		t.Fatalf("run = %+v, want done", d.Run)
	}
	key := "http.extraHeader=Authorization: " + f.engine.Remote.RunAuthorization(d.Run.ID)
	out, err := exec.CommandContext(t.Context(), "git", "-C", f.clone, "-c", key, "fetch", "--quiet", "origin").
		CombinedOutput()
	if err == nil || !strings.Contains(string(out), "403") {
		t.Errorf("fetch after the run = %v\n%s, want it answered 403", err, out)
	}
}

// failingFirstEnd is a Remote whose first EndRun fails without reaching the gateway, as an end a gateway could not keep
// before it started again.
type failingFirstEnd struct {
	engine.Remote
	once *sync.Once
}

func (f failingFirstEnd) EndRun(ctx context.Context, runID int64) error {
	failed := false
	f.once.Do(func() { failed = true })
	if failed {
		return errors.New("the gateway answered: read-only file system")
	}
	return f.Remote.EndRun(ctx, runID)
}

func TestRunOnce_EndsAgainARunsGrantWhoseEndFailedSoItsKeyFetchesNothing(t *testing.T) {
	t.Parallel()

	// Given G-1, a claude that finishes, and a gateway whose first end of a grant fails
	f := newFixture(t, "")
	fakeClaude(t, f.engine, "")
	f.engine.Remote = failingFirstEnd{Remote: f.engine.Remote, once: &sync.Once{}}

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then a fetch with the run's key is answered 403
	d := detail(t, f.store)
	if d.Run == nil || d.Run.Status != factory.RunDone {
		t.Fatalf("run = %+v, want done", d.Run)
	}
	key := "http.extraHeader=Authorization: " + f.engine.Remote.RunAuthorization(d.Run.ID)
	out, err := exec.CommandContext(t.Context(), "git", "-C", f.clone, "-c", key, "fetch", "--quiet", "origin").
		CombinedOutput()
	if err == nil || !strings.Contains(string(out), "403") {
		t.Errorf("fetch after the run = %v\n%s, want it answered 403", err, out)
	}
}

// refusingGrants is a Remote whose gateway refuses every grant.
type refusingGrants struct{ engine.Remote }

func (refusingGrants) GrantRun(context.Context, factory.RunGrant) error {
	return errors.New("the gateway answered: the gateway is closing")
}

func TestRunOnce_FailsTheRunWithTheGatewaysMessageWhenTheGrantIsRefused(t *testing.T) {
	t.Parallel()

	// Given G-1, a claude that would finish, and a gateway that refuses every grant
	f := newFixture(t, "")
	fakeClaude(t, f.engine, "")
	f.engine.Remote = refusingGrants{Remote: f.engine.Remote}

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run failed with the gateway's message
	d := detail(t, f.store)
	if d.Run == nil || d.Run.Status != factory.RunFailed || !strings.Contains(d.Run.FailureReason, "the gateway is closing") {
		t.Errorf("run = %+v, want failed with the gateway's message", d.Run)
	}
}

// restartingBeforeFirstTool makes f's gateway start again over its home folder just before the run's first tool call
// reaches it, and answers what the engine gave ForRun for the last tool call: the run's id, key and regrant.
func restartingBeforeFirstTool(t *testing.T, f fixture) func() (int64, string, func(context.Context) error) {
	t.Helper()
	forRun := f.engine.ForRun
	var once sync.Once
	var mu sync.Mutex
	var id int64
	var key string
	var again func(context.Context) error
	f.engine.ForRun = func(runID int64, authorization string, regrant func(context.Context) error) engine.RunClients {
		once.Do(func() { f.gateway.restart(t) })
		mu.Lock()
		id, key, again = runID, authorization, regrant
		mu.Unlock()
		return forRun(runID, authorization, regrant)
	}
	return func() (int64, string, func(context.Context) error) {
		mu.Lock()
		defer mu.Unlock()
		return id, key, again
	}
}

func TestGatewayRestart_ARunningAgentsToolCallAndFetchWorkAgainWithNoOtherStep(t *testing.T) {
	t.Parallel()

	// Given a station listing comment_pr whose work item's PR #12 is open, reached through the gateway in the run's
	// name, and a gateway that starts again over the same home folder once the run is going
	gh := &commentPRGitHub{state: "open"}
	f := grantedCommentFixture(t, gh)
	f.gateway.setStandIn("Acme/Widgets", serveStandIn(t, f.origin, testGitHubKey, ""))
	setPR(t, f, 12)
	restartingBeforeFirstTool(t, f)
	dir := t.TempDir()
	answer, fetched := filepath.Join(dir, "answer"), filepath.Join(dir, "fetched")

	// When the agent comments on its PR and then fetches from origin
	fakeClaude(t, f.engine, "tool comment_pr '"+textArgs(t, "@coderabbitai review")+"' '"+answer+"'\n"+
		"git fetch --quiet origin > '"+fetched+"' 2>&1 && echo fetched >> '"+fetched+"'")
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the comment is posted on #12 and the fetch succeeds
	if got := readToolAnswer(t, answer); got.IsError {
		t.Errorf("comment_pr = %+v, want the comment posted", got)
	}
	if got := gh.posted(); len(got) != 1 || got[0] != "@coderabbitai review" {
		t.Errorf("comments = %q, want one with the text", got)
	}
	if got := readFileTrimmed(t, fetched); got != "fetched" {
		t.Errorf("git fetch said %q, want it done", got)
	}
}

func TestGatewayRestart_ARunningAgentsPushIsHandedOverAgainAndReachesGitHub(t *testing.T) {
	t.Parallel()

	// Given PR #5 open, and a gateway that starts again over the same home folder just before the agent's push
	f := pushFixture(t, &pullsGitHub{pulls: []map[string]any{ghPull(5, "open", false)}})
	pulls := f.engine.Pulls
	f.engine.ForRun = func(int64, string, func(context.Context) error) engine.RunClients {
		return engine.RunClients{Pulls: pulls}
	}
	restartingBeforeFirstTool(t, f)
	head := filepath.Join(t.TempDir(), "head")

	// When the agent commits and calls push_branch
	answer := pushBranchRun(t, f, commitScript(head), "{}")

	// Then the push is done and the stand-in has the branch at the agent's commit
	if answer.IsError {
		t.Errorf("push_branch = %+v, want the commit pushed", answer)
	}
	if got, want := originBranch(t, f), readFileTrimmed(t, head); got != want {
		t.Errorf("the stand-in's %s = %q, want the agent's commit %s", branch, got, want)
	}
}

func TestGatewayRestart_ARunThatEndedBeforeItIsNotGrantedAgain(t *testing.T) {
	t.Parallel()

	// Given a run at a station listing comment_pr that commented on PR #12 and ended, and then a gateway that started
	// again over the same home folder having lost its file of grants, so it knows nothing of the run
	gh := &commentPRGitHub{state: "open"}
	f := grantedCommentFixture(t, gh)
	setPR(t, f, 12)
	lastRun := restartingBeforeFirstTool(t, f)
	commentPRRun(t, f, textArgs(t, "first"))
	f.gateway.forgetGrants(t)
	f.gateway.restart(t)
	runID, key, regrant := lastRun()

	// When the ended run's client, with the regrant the engine gave it, comments on #12 again
	err := f.gateway.engineClient().ForRun(runID, key).WithRegrant(regrant).
		CreateComment(t.Context(), "acme/widgets", 12, "second")

	// Then the gateway refuses it as an unknown run, and only the first comment was posted
	var unknown *factory.UnknownRunError
	if !errors.As(err, &unknown) {
		t.Errorf("err = %v, want an *factory.UnknownRunError", err)
	}
	if got := gh.posted(); len(got) != 1 || got[0] != "first" {
		t.Errorf("comments = %q, want the first alone", got)
	}
}

func TestRunOnce_RenewsAGoingRunsGrantSoItsGitFetchesAfterTheGatewayStartsAgain(t *testing.T) {
	t.Parallel()

	// Given G-1, and a claude that waits while the gateway starts again, then fetches from origin, failing when it
	// cannot
	f := newFixture(t, "")
	waiting := filepath.Join(t.TempDir(), "waiting")
	restarted := filepath.Join(t.TempDir(), "restarted")
	fakeClaude(t, f.engine, "touch '"+waiting+"'\nwhile [ ! -e '"+restarted+"' ]; do sleep 0.01; done\n"+
		"git fetch --quiet origin || exit 1")
	done := make(chan error, 1)
	go func() { done <- f.engine.RunOnce(t.Context()) }()
	for {
		if _, err := os.Stat(waiting); err == nil {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("RunOnce ended before the claude waited: %v", err)
		case <-time.After(10 * time.Millisecond):
		}
	}

	// When the gateway starts again over its home folder, and the engine makes another pass
	f.gateway.restart(t)
	if err := os.WriteFile(restarted, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f.engine.Wake()

	// Then the run, which fetched with its key, is done
	if err := <-done; err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if d := detail(t, f.store); d.Run == nil || d.Run.Status != factory.RunDone {
		t.Errorf("run = %+v, want done", d.Run)
	}
}

// slowRegrants is a Remote whose gateway answers the first grant of a run and holds every later one until it is
// given up.
type slowRegrants struct {
	engine.Remote
	mu    *sync.Mutex
	given map[int64]bool
}

func (s slowRegrants) GrantRun(ctx context.Context, grant factory.RunGrant) error {
	s.mu.Lock()
	again := s.given[grant.RunID]
	s.given[grant.RunID] = true
	s.mu.Unlock()
	if again {
		<-ctx.Done()
		return ctx.Err()
	}
	return s.Remote.GrantRun(ctx, grant)
}

func TestRunOnce_FailsTheRunAtItsTimeLimitWhenTheGrantAfterTheCloneWaitOutlastsIt(t *testing.T) {
	t.Parallel()

	// Given G-1 at a station with a time limit of 1s, a claude that would finish, and a gateway that holds the grant
	// given again after the run's wait for the clone
	f := newFixture(t, "")
	f.engine.Definition.Current().Factories[0].Stations[0].TimeLimit = time.Second
	calls := filepath.Join(t.TempDir(), "calls")
	fakeClaude(t, f.engine, "echo call >> '"+calls+"'")
	f.engine.Remote = slowRegrants{Remote: f.engine.Remote, mu: &sync.Mutex{}, given: map[int64]bool{}}

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run failed at its time limit, not with the gateway's error
	if d := detail(t, f.store); d.Run == nil || d.Run.Status != factory.RunFailed ||
		d.Run.FailureReason != "stopped at the time limit of 1s" {
		t.Errorf("run = %+v, want failed at the time limit of 1s", d.Run)
	}
}
