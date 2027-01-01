package httpapi_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/engine/fakeclaude"
	"github.com/schematicx/schematicx/internal/factoryedit"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/httpapi"
)

// factoryGitHub answers acme/factory's default branch main and its pull requests in the asked state, opens a pull
// request #7 that it then lists, or answers openStatus when it is set and pullsStatus to a list when that is set; it
// records every call.
type factoryGitHub struct {
	mu          sync.Mutex
	pulls       []fakePull
	openStatus  int
	pullsStatus int
	calls       []string
}

type fakePull struct {
	Number int    `json:"number"`
	URL    string `json:"html_url"`
	State  string `json:"state"`
	Head   struct {
		Ref string `json:"ref"`
	} `json:"head"`
}

func (f *factoryGitHub) add(number int, head, state string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := fakePull{Number: number, URL: "https://github.com/acme/factory/pull/" + strconv.Itoa(number), State: state}
	p.Head.Ref = head
	f.pulls = append(f.pulls, p)
}

func (f *factoryGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/factory":
		_, _ = w.Write([]byte(`{"default_branch":"main"}`))
	case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/factory/pulls" && f.pullsStatus != 0:
		w.WriteHeader(f.pullsStatus)
		_, _ = w.Write([]byte(`{"message":"Server Error"}`))
	case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/factory/pulls":
		listed := []fakePull{}
		for _, p := range f.pulls {
			if p.State == r.URL.Query().Get("state") {
				listed = append(listed, p)
			}
		}
		_ = json.NewEncoder(w).Encode(listed)
	case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/factory/pulls" && f.openStatus != 0:
		w.WriteHeader(f.openStatus)
		_, _ = w.Write([]byte(`{"message":"Validation Failed"}`))
	case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/factory/pulls":
		var body struct {
			Head string `json:"head"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		p := fakePull{Number: 7, URL: "https://github.com/acme/factory/pull/7", State: "open"}
		p.Head.Ref = body.Head
		f.pulls = append(f.pulls, p)
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(p)
	default:
		http.NotFound(w, r)
	}
}

type factoryToken string

func (t factoryToken) Token(context.Context) (string, error) { return string(t), nil }

type pullRequestEditFixture struct {
	editFixture
	clone  string
	bare   string
	github *factoryGitHub
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// newPullRequestEditServer serves a copy of the full example committed in a clone whose origin names
// github.com/acme/factory, rewritten to a bare repository, with a fake GitHub for that repository.
func newPullRequestEditServer(t *testing.T) pullRequestEditFixture {
	t.Helper()
	return newPullRequestEditServerWith(t, func(*httpapi.WorkItems) {})
}

// newPullRequestEditServerWith is newPullRequestEditServer with the served work items changed by tweak.
func newPullRequestEditServerWith(t *testing.T, tweak func(*httpapi.WorkItems)) pullRequestEditFixture {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	dir := copyFullExample(t)
	clone := filepath.Dir(dir)
	bare := filepath.Join(t.TempDir(), "origin.git")
	gitIn(t, clone, "init", "--quiet", "--bare", "--initial-branch=main", bare)
	gitIn(t, clone, "init", "--quiet", "--initial-branch=main")
	for _, kv := range [][2]string{
		{"user.name", "Factory"},
		{"user.email", "factory@example.com"},
		{"commit.gpgsign", "false"},
		{"url." + bare + ".insteadOf", "https://github.com/acme/factory.git"},
	} {
		gitIn(t, clone, "config", kv[0], kv[1])
	}
	gitIn(t, clone, "remote", "add", "origin", "https://github.com/acme/factory.git")
	gitIn(t, clone, "add", "--all")
	gitIn(t, clone, "commit", "--quiet", "-m", "Add the definition")
	gitIn(t, clone, "push", "--quiet", "origin", "main")

	fake := &factoryGitHub{}
	gh := httptest.NewServer(fake)
	t.Cleanup(gh.Close)
	client := &github.Client{BaseURL: gh.URL, HTTP: gh.Client(), Tokens: factoryToken("t1")}
	tempRoot := t.TempDir()
	holder, err := definition.NewHolder(dir, testWorkItems.Repos, nil, nil, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("NewHolder: %v", err)
	}
	workItems := testWorkItems
	workItems.Definition = holder
	workItems.Editor = factoryedit.New(dir, testWorkItems.Repos, nil, nil, nil, nil, tempRoot, client)
	tweak(&workItems)
	return pullRequestEditFixture{
		editFixture: editFixture{fixture: newServerWith(t, workItems), dir: dir, tempRoot: tempRoot, definition: holder},
		clone:       clone, bare: bare, github: fake,
	}
}

func moreReview(t *testing.T, f pullRequestEditFixture) string {
	t.Helper()
	return editJSON(t, editBody{Changes: []fileChange{{Path: reviewPath, Content: liveFile(t, f.dir, reviewPath) +
		"\nMore.\n"}}})
}

func TestEditFactory_OpensAPullRequestForACleanEditOfAGitHubClone(t *testing.T) {
	t.Parallel()

	// Given a session and the full example in a clone of acme/factory
	f := newPullRequestEditServer(t)
	filesBefore := filesUnder(t, f.dir)
	headBefore := gitIn(t, f.clone, "rev-parse", "HEAD")

	// When posting a clean edit of review.md
	code, answer := postEdit(t, f.editFixture, "full", moreReview(t, f))

	// Then it answers 201 with PR #7, factory-edit/full-1 holds one commit of review.md in the remote, and the live
	// checkout's files, HEAD and worktrees are unchanged
	want := `{"key":"full","problems":[],"pullRequest":7,"url":"https://github.com/acme/factory/pull/7"}`
	if code != http.StatusCreated || answer != want {
		t.Errorf("POST edits = %d %s, want 201 %s", code, answer, want)
	}
	if got := gitIn(t, f.bare, "diff", "--name-only", "main", "factory-edit/full-1"); got != "definition/"+reviewPath {
		t.Errorf("changed on factory-edit/full-1 = %q, want definition/%s", got, reviewPath)
	}
	if got := gitIn(t, f.bare, "rev-list", "--count", "main..factory-edit/full-1"); got != "1" {
		t.Errorf("commits on factory-edit/full-1 = %s, want 1", got)
	}
	if diff := cmp.Diff(filesBefore, filesUnder(t, f.dir)); diff != "" {
		t.Errorf("live files (-before +after):\n%s", diff)
	}
	if got := gitIn(t, f.clone, "rev-parse", "HEAD"); got != headBefore {
		t.Errorf("live HEAD = %s, want %s", got, headBefore)
	}
	if got := gitIn(t, f.clone, "worktree", "list"); strings.Contains(got, "\n") {
		t.Errorf("worktrees = %q, want only the live checkout", got)
	}
}

func TestEditFactory_AnswersConflictWhileTheFactoryHasAnOpenEditPullRequest(t *testing.T) {
	t.Parallel()

	// Given a session, the full example in a clone of acme/factory and an open edit PR #7 for full
	f := newPullRequestEditServer(t)
	f.github.add(7, "factory-edit/full-1", "open")

	// When posting a second clean edit of full
	code, answer := postEdit(t, f.editFixture, "full", moreReview(t, f))

	// Then it answers 409 naming the open PR
	want := `{"error":"the factory 'full' has an open edit pull request: #7 https://github.com/acme/factory/pull/7; ` +
		`merge or close it first"}`
	if code != http.StatusConflict || answer != want {
		t.Errorf("POST edits = %d %s, want 409 %s", code, answer, want)
	}
}

func TestEditFactory_AnswersConflictToASecondEditAfterARealFirstOne(t *testing.T) {
	t.Parallel()

	// Given a session, the full example in a clone of acme/factory and a first edit opened as PR #7
	f := newPullRequestEditServer(t)
	if code, answer := postEdit(t, f.editFixture, "full", moreReview(t, f)); code != http.StatusCreated {
		t.Fatalf("first POST edits = %d %s, want 201", code, answer)
	}

	// When posting a second edit of full, which sends review's pass to a station that does not exist
	review := strings.Replace(liveFile(t, f.dir, reviewPath), "pass: merge", "pass: nowhere", 1)
	code, answer := postEdit(t, f.editFixture, "full", editJSON(t, editBody{Changes: []fileChange{{
		Path: reviewPath, Content: review,
	}}}))

	// Then it answers 409 naming PR #7, not 422
	want := `{"error":"the factory 'full' has an open edit pull request: #7 https://github.com/acme/factory/pull/7; ` +
		`merge or close it first"}`
	if code != http.StatusConflict || answer != want {
		t.Errorf("POST edits = %d %s, want 409 %s", code, answer, want)
	}
}

func TestEditFactory_AnswersConflictRatherThanProblemsWhileTheFactoryHasAnOpenEditPullRequest(t *testing.T) {
	t.Parallel()

	// Given a session, the full example in a clone of acme/factory and an open edit PR #7 for full
	f := newPullRequestEditServer(t)
	f.github.add(7, "factory-edit/full-1", "open")

	// When posting an edit that sends review's pass to a station that does not exist
	review := strings.Replace(liveFile(t, f.dir, reviewPath), "pass: merge", "pass: nowhere", 1)
	code, answer := postEdit(t, f.editFixture, "full", editJSON(t, editBody{Changes: []fileChange{{
		Path: reviewPath, Content: review,
	}}}))

	// Then it answers 409 naming the open PR, not 422
	want := `{"error":"the factory 'full' has an open edit pull request: #7 https://github.com/acme/factory/pull/7; ` +
		`merge or close it first"}`
	if code != http.StatusConflict || answer != want {
		t.Errorf("POST edits = %d %s, want 409 %s", code, answer, want)
	}
}

func TestEditFactory_AnswersBadGatewayNamingTheBranchWhenThePullRequestIsNotOpened(t *testing.T) {
	t.Parallel()

	// Given a session, the full example in a clone of acme/factory and a GitHub that refuses to open the PR
	f := newPullRequestEditServer(t)
	f.github.openStatus = http.StatusUnprocessableEntity

	// When posting a clean edit
	code, answer := postEdit(t, f.editFixture, "full", moreReview(t, f))

	// Then it answers 502 saying factory-edit/full-1 was pushed but its PR not opened
	var got struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(answer), &got); err != nil {
		t.Fatalf("answer %q: %v", answer, err)
	}
	prefix := "branch factory-edit/full-1 was pushed but the pull request was not opened: "
	if code != http.StatusBadGateway || !strings.HasPrefix(got.Error, prefix) {
		t.Errorf("POST edits = %d %s, want 502 starting %q", code, answer, prefix)
	}
}

func TestEditFactory_AnswersBadGatewayWithGitsMessageWhenThePushIsRefused(t *testing.T) {
	t.Parallel()

	// Given a session, the full example in a clone of acme/factory whose remote refuses every push
	f := newPullRequestEditServer(t)
	gitIn(t, f.bare, "config", "core.hooksPath", filepath.Join(f.bare, "hooks"))
	hook := filepath.Join(f.bare, "hooks", "pre-receive")
	fakeclaude.WriteExecutable(t, hook, "#!/bin/sh\necho 'pushes are frozen' >&2\nexit 1\n")

	// When posting a clean edit
	code, answer := postEdit(t, f.editFixture, "full", moreReview(t, f))

	// Then it answers 502 with git's message
	if code != http.StatusBadGateway || !strings.Contains(answer, "pushes are frozen") {
		t.Errorf("POST edits = %d %s, want 502 with git's message", code, answer)
	}
}

func TestEditFactory_DryRunOfAGitHubCloneMakesNoGitHubCall(t *testing.T) {
	t.Parallel()

	// Given a session and the full example in a clone of acme/factory
	f := newPullRequestEditServer(t)

	// When posting a clean edit as a dry run
	body := editJSON(t, editBody{
		Changes: []fileChange{{Path: reviewPath, Content: liveFile(t, f.dir, reviewPath) + "\nMore.\n"}}, DryRun: true,
	})
	code, answer := postEdit(t, f.editFixture, "full", body)

	// Then it answers 200 with no problems and GitHub is not called
	if code != http.StatusOK || answer != `{"key":"full","problems":[]}` {
		t.Errorf("POST edits = %d %s, want 200 with no problems", code, answer)
	}
	if len(f.github.calls) != 0 {
		t.Errorf("GitHub calls = %v, want none", f.github.calls)
	}
}
