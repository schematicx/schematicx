package factoryedit_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factoryedit"
	"github.com/schematicx/schematicx/internal/github"
)

const (
	buildPath  = "factories/full/stations/build.md"
	reviewPath = "factories/full/stations/review.md"
)

type token string

func (t token) Token(context.Context) (string, error) { return string(t), nil }

// fakeGitHub answers acme/factory's default branch main, its open pull requests and a new pull request #7, or
// openStatus when it is set.
type fakeGitHub struct {
	mu         sync.Mutex
	open       string
	openStatus int
	calls      []string
	opened     []map[string]string
}

func (f *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/factory":
		_, _ = w.Write([]byte(`{"default_branch":"main"}`))
	case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/factory/pulls":
		open := f.open
		if open == "" {
			open = "[]"
		}
		_, _ = w.Write([]byte(open))
	case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/factory/pulls":
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.opened = append(f.opened, body)
		if f.openStatus != 0 {
			w.WriteHeader(f.openStatus)
			_, _ = w.Write([]byte(`{"message":"Validation Failed"}`))
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"number":7,"html_url":"https://github.com/acme/factory/pull/7","state":"open"}`))
	default:
		http.NotFound(w, r)
	}
}

// definitionClone is a clone whose origin names github.com/acme/factory, rewritten to a bare repository, with
// examples/full committed under definition/ on main in both.
type definitionClone struct {
	clone  string
	dir    string
	bare   string
	github *fakeGitHub
	editor *factoryedit.Editor
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func newDefinitionClone(t *testing.T) definitionClone {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	parent := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(parent))
	bare := filepath.Join(parent, "origin.git")
	clone := filepath.Join(parent, "clone")
	git(t, parent, "init", "--quiet", "--bare", "--initial-branch=main", bare)
	git(t, parent, "init", "--quiet", "--initial-branch=main", clone)
	for _, kv := range [][2]string{
		{"user.name", "Factory"},
		{"user.email", "factory@example.com"},
		{"commit.gpgsign", "false"},
		{"url." + bare + ".insteadOf", "https://github.com/acme/factory.git"},
	} {
		git(t, clone, "config", kv[0], kv[1])
	}
	git(t, clone, "remote", "add", "origin", "https://github.com/acme/factory.git")
	dir := filepath.Join(clone, "definition")
	if err := os.CopyFS(dir, os.DirFS(filepath.Join("..", "..", "examples", "full"))); err != nil {
		t.Fatalf("copy examples/full: %v", err)
	}
	git(t, clone, "add", "--all")
	git(t, clone, "commit", "--quiet", "-m", "Add the definition")
	git(t, clone, "push", "--quiet", "origin", "main")
	fake := &fakeGitHub{}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: token("t1")}
	editor := factoryedit.New(dir, []string{"acme/widgets", "acme/gadgets"}, nil, nil, nil, nil, t.TempDir(), client)
	return definitionClone{clone: clone, dir: dir, bare: bare, github: fake, editor: editor}
}

func (d definitionClone) live(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(d.dir, filepath.FromSlash(path)))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func (d definitionClone) reviewPassingTo(t *testing.T, station string) string {
	t.Helper()
	return strings.Replace(d.live(t, reviewPath), "pass: merge", "pass: "+station, 1)
}

func TestSavePullRequest_CommitsTheEditOnANewBranchPushesItAndOpensAPullRequest(t *testing.T) {
	// Given a definition clone of acme/factory and a clean edit of review.md
	d := newDefinitionClone(t)
	review := strings.Replace(d.live(t, reviewPath), "# Review", "# Review the change", 1)
	liveReview := d.live(t, reviewPath)
	headBefore := git(t, d.clone, "rev-parse", "HEAD")
	main := git(t, d.bare, "rev-parse", "main")

	// When saving it by pull request
	problems, pr, err := d.editor.SavePullRequest(t.Context(), "full",
		factoryedit.Edit{Changes: []factoryedit.FileChange{{Path: reviewPath, Content: review}}})
	// Then one commit on factory-edit/full-1 of the remote changes exactly review.md, PR #7 is opened for it into main,
	// and the live checkout's file, HEAD and worktrees are unchanged
	if err != nil || len(problems) > 0 {
		t.Fatalf("SavePullRequest = %v, %v", problems, err)
	}
	if pr.Number != 7 || pr.URL != "https://github.com/acme/factory/pull/7" {
		t.Errorf("PR = %+v, want #7", pr)
	}
	if got := git(t, d.bare, "log", "--format=%s", "main..factory-edit/full-1"); got != "Edit the full factory" {
		t.Errorf("commits on factory-edit/full-1 = %q, want one: Edit the full factory", got)
	}
	if got := git(t, d.bare, "rev-parse", "factory-edit/full-1^"); got != main {
		t.Errorf("parent of factory-edit/full-1 = %s, want main %s", got, main)
	}
	changed := git(t, d.bare, "diff", "--name-only", "main", "factory-edit/full-1")
	if changed != "definition/"+reviewPath {
		t.Errorf("changed files = %q, want definition/%s", changed, reviewPath)
	}
	if got := git(t, d.bare, "show", "factory-edit/full-1:definition/"+reviewPath); got != strings.TrimSpace(review) {
		t.Errorf("review.md on the branch = %q, want the edit", got)
	}
	wantOpened := []map[string]string{{
		"title": "Edit factory: full", "head": "factory-edit/full-1", "base": "main",
		"body": "Edits `definition/factories/full/`. Merge it to change the factory.",
	}}
	if diff := cmp.Diff(wantOpened, d.github.opened); diff != "" {
		t.Errorf("opened PRs (-want +got):\n%s", diff)
	}
	if got := d.live(t, reviewPath); got != liveReview {
		t.Errorf("live review.md = %q, want it unchanged", got)
	}
	if got := git(t, d.clone, "rev-parse", "HEAD"); got != headBefore {
		t.Errorf("live HEAD = %s, want %s", got, headBefore)
	}
	if got := git(t, d.clone, "status", "--porcelain"); got != "" {
		t.Errorf("live status = %q, want clean", got)
	}
	if got := git(t, d.clone, "worktree", "list"); strings.Count(got, "\n") != 0 {
		t.Errorf("worktrees = %q, want only the live checkout", got)
	}
}

func TestSavePullRequest_TakesTheNextNumberWhenTheRemoteHasTheFirstBranch(t *testing.T) {
	// Given a definition clone whose remote has factory-edit/full-1, whose pull request is closed
	d := newDefinitionClone(t)
	git(t, d.clone, "push", "--quiet", "origin", "main:refs/heads/factory-edit/full-1")

	// When saving a clean edit by pull request
	_, _, err := d.editor.SavePullRequest(t.Context(), "full", factoryedit.Edit{
		Changes: []factoryedit.FileChange{{Path: reviewPath, Content: d.reviewPassingTo(t, "merge") + "\nMore.\n"}},
	})
	// Then the edit is pushed to factory-edit/full-2 and the PR is opened from it
	if err != nil {
		t.Fatal(err)
	}
	if got := git(t, d.bare, "log", "--format=%s", "main..factory-edit/full-2"); got != "Edit the full factory" {
		t.Errorf("commits on factory-edit/full-2 = %q, want the edit", got)
	}
	if len(d.github.opened) != 1 || d.github.opened[0]["head"] != "factory-edit/full-2" {
		t.Errorf("opened PRs = %v, want one from factory-edit/full-2", d.github.opened)
	}
}

func TestSavePullRequest_CommitsTheDeletes(t *testing.T) {
	// Given a definition clone and an edit that deletes implement and drops it from build's spawns
	d := newDefinitionClone(t)
	build := strings.Replace(d.live(t, buildPath), "spawns: [implement]\n", "", 1)

	// When saving it by pull request
	_, _, err := d.editor.SavePullRequest(t.Context(), "full", factoryedit.Edit{
		Changes: []factoryedit.FileChange{{Path: buildPath, Content: build}},
		Deletes: []string{"factories/full/stations/implement.md"},
	})
	// Then the branch's commit changes build.md and deletes implement.md, which the live checkout still has
	if err != nil {
		t.Fatal(err)
	}
	got := git(t, d.bare, "diff", "--name-status", "main", "factory-edit/full-1")
	want := "M\tdefinition/" + buildPath + "\nD\tdefinition/factories/full/stations/implement.md"
	if got != want {
		t.Errorf("changes = %q, want %q", got, want)
	}
	if _, err := os.Stat(filepath.Join(d.dir, "factories", "full", "stations", "implement.md")); err != nil {
		t.Errorf("live implement.md: %v, want it kept", err)
	}
}

func TestSavePullRequest_NamesThePushedBranchWhenThePullRequestIsNotOpened(t *testing.T) {
	// Given a definition clone and a GitHub that refuses to open the pull request
	d := newDefinitionClone(t)
	d.github.openStatus = http.StatusUnprocessableEntity

	// When saving a clean edit by pull request
	_, _, err := d.editor.SavePullRequest(t.Context(), "full", factoryedit.Edit{
		Changes: []factoryedit.FileChange{{Path: reviewPath, Content: d.live(t, reviewPath) + "\nMore.\n"}},
	})
	// Then it fails naming the branch, which the remote has, and no worktree is left
	var notOpened *factoryedit.NotOpenedError
	if !errors.As(err, &notOpened) ||
		!strings.HasPrefix(err.Error(), "branch factory-edit/full-1 was pushed but the pull request was not opened: ") {
		t.Fatalf("err = %v, want a NotOpenedError naming factory-edit/full-1", err)
	}
	git(t, d.bare, "rev-parse", "--verify", "factory-edit/full-1")
	if got := git(t, d.clone, "worktree", "list"); strings.Count(got, "\n") != 0 {
		t.Errorf("worktrees = %q, want only the live checkout", got)
	}
}

func TestSavePullRequest_OpensThePullRequestWhenAHookKeepsThePushsOutputOpen(t *testing.T) {
	// Given a definition clone whose pre-push hook exits 0 but leaves a process holding git's output open
	d := newDefinitionClone(t)
	hooks := filepath.Join(d.clone, ".git", "hooks")
	if err := os.WriteFile(filepath.Join(hooks, "pre-push"), []byte("#!/bin/sh\nsleep 3 &\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, d.clone, "config", "core.hooksPath", hooks)

	// When saving a clean edit by pull request
	problems, pr, err := d.editor.SavePullRequest(t.Context(), "full", factoryedit.Edit{
		Changes: []factoryedit.FileChange{{Path: reviewPath, Content: d.live(t, reviewPath) + "\nMore.\n"}},
	})
	// Then the remote has factory-edit/full-1 and PR #7 is opened for it
	if err != nil || len(problems) > 0 {
		t.Fatalf("SavePullRequest = %v, %v", problems, err)
	}
	git(t, d.bare, "rev-parse", "--verify", "factory-edit/full-1")
	if pr.Number != 7 || len(d.github.opened) != 1 || d.github.opened[0]["head"] != "factory-edit/full-1" {
		t.Errorf("PR = %+v, opened = %v, want #7 for factory-edit/full-1", pr, d.github.opened)
	}
}

func TestSavePullRequest_AnswersGitsMessageWhenThePushIsRefused(t *testing.T) {
	// Given a definition clone whose remote refuses every push with a message
	d := newDefinitionClone(t)
	git(t, d.bare, "config", "core.hooksPath", filepath.Join(d.bare, "hooks"))
	hook := filepath.Join(d.bare, "hooks", "pre-receive")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho 'pushes are frozen' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	// When saving a clean edit by pull request
	_, _, err := d.editor.SavePullRequest(t.Context(), "full", factoryedit.Edit{
		Changes: []factoryedit.FileChange{{Path: reviewPath, Content: d.live(t, reviewPath) + "\nMore.\n"}},
	})
	// Then it fails with git's message and opens no pull request
	var pushErr *factoryedit.PushError
	if !errors.As(err, &pushErr) || !strings.Contains(err.Error(), "pushes are frozen") {
		t.Fatalf("err = %v, want a PushError with git's message", err)
	}
	if len(d.github.opened) != 0 {
		t.Errorf("opened PRs = %v, want none", d.github.opened)
	}
}

func TestSavePullRequest_RefusesWhileTheFactoryHasAnOpenEditPullRequest(t *testing.T) {
	// Given a definition clone whose repo has an open edit PR #4 for full, besides one for full-extra
	d := newDefinitionClone(t)
	d.github.open = `[{"number":5,"html_url":"https://github.com/acme/factory/pull/5","head":{"ref":"factory-edit/full-extra-1"}},` +
		`{"number":4,"html_url":"https://github.com/acme/factory/pull/4","head":{"ref":"factory-edit/full-1"}}]`

	// When saving a clean edit of full by pull request
	_, _, err := d.editor.SavePullRequest(t.Context(), "full", factoryedit.Edit{
		Changes: []factoryedit.FileChange{{Path: reviewPath, Content: d.live(t, reviewPath) + "\nMore.\n"}},
	})
	// Then it is refused naming PR #4, and nothing is pushed
	want := "the factory 'full' has an open edit pull request: #4 https://github.com/acme/factory/pull/4; " +
		"merge or close it first"
	var open *factoryedit.OpenEditError
	if !errors.As(err, &open) || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
	if got := git(t, d.bare, "for-each-ref", "refs/heads/factory-edit/"); got != "" {
		t.Errorf("remote edit branches = %q, want none", got)
	}
}

func TestSavePullRequest_OpensNothingForAnEditWithProblems(t *testing.T) {
	// Given a definition clone and an edit that sends review's pass to a station that does not exist
	d := newDefinitionClone(t)

	// When saving it by pull request
	problems, _, err := d.editor.SavePullRequest(t.Context(), "full", factoryedit.Edit{
		Changes: []factoryedit.FileChange{{Path: reviewPath, Content: d.reviewPassingTo(t, "nowhere")}},
	})
	// Then it answers the problem, pushes no branch and opens no pull request
	if err != nil || len(problems) == 0 {
		t.Fatalf("SavePullRequest = %v, %v, want problems", problems, err)
	}
	if got := git(t, d.bare, "for-each-ref", "refs/heads/factory-edit/"); got != "" {
		t.Errorf("remote edit branches = %q, want none", got)
	}
	if len(d.github.opened) != 0 {
		t.Errorf("opened PRs = %v, want none", d.github.opened)
	}
}

func TestSavePullRequest_KeepsTheModeOfAnExecutableFileItChanges(t *testing.T) {
	// Given a definition clone whose main holds an executable helper.sh in the factory
	d := newDefinitionClone(t)
	helper := filepath.Join(d.dir, "factories", "full", "helper.sh")
	if err := os.WriteFile(helper, []byte("#!/bin/sh\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(helper, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, d.clone, "add", "--all")
	git(t, d.clone, "commit", "--quiet", "-m", "Add helper")
	git(t, d.clone, "push", "--quiet", "origin", "main")

	// When saving an edit of helper.sh by pull request
	_, _, err := d.editor.SavePullRequest(t.Context(), "full", factoryedit.Edit{
		Changes: []factoryedit.FileChange{{Path: "factories/full/helper.sh", Content: "#!/bin/sh\necho hi\n"}},
	})
	// Then the branch's commit changes only its content, leaving it executable
	if err != nil {
		t.Fatal(err)
	}
	got := git(t, d.bare, "ls-tree", "factory-edit/full-1", "--", "definition/factories/full/helper.sh")
	if !strings.HasPrefix(got, "100755 ") {
		t.Errorf("helper.sh on the branch = %q, want mode 100755", got)
	}
}

func TestSavePullRequest_RefusesADefinitionWithALinkAndPushesNothing(t *testing.T) {
	cases := []struct{ name, target string }{
		{"a link to a file outside", outsideFile(t)},
		{"a link to a folder outside", t.TempDir()},
		{"a link to a file inside", "stations/review.md"},
		{"a link to a folder inside", "stations"},
		{"a link that leads nowhere", "nowhere.md"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Given a definition clone whose main holds factories/full/shared, a link
			d := newDefinitionClone(t)
			if err := os.Symlink(tc.target, filepath.Join(d.dir, "factories", "full", "shared")); err != nil {
				t.Fatal(err)
			}
			git(t, d.clone, "add", "--all")
			git(t, d.clone, "commit", "--quiet", "-m", "Add a link")
			git(t, d.clone, "push", "--quiet", "origin", "main")

			// When saving a clean edit of review.md by pull request
			_, _, err := d.editor.SavePullRequest(t.Context(), "full", factoryedit.Edit{
				Changes: []factoryedit.FileChange{{Path: reviewPath, Content: d.live(t, reviewPath) + "More.\n"}},
			})

			// Then it is refused naming the link, and no edit branch is pushed
			assertLinkRefusal(t, err, "factories/full/shared")
			if got := git(t, d.bare, "for-each-ref", "refs/heads/factory-edit/"); got != "" {
				t.Errorf("remote edit branches = %q, want none", got)
			}
		})
	}
}

func TestSavePullRequest_RefusesAnEditWhenTheFetchedBranchHoldsALink(t *testing.T) {
	// Given a definition clone whose origin's main gained factories/full/shared, a link, that the live checkout lacks
	d := newDefinitionClone(t)
	if err := os.Symlink("stations", filepath.Join(d.dir, "factories", "full", "shared")); err != nil {
		t.Fatal(err)
	}
	git(t, d.clone, "add", "--all")
	git(t, d.clone, "commit", "--quiet", "-m", "Add a link")
	git(t, d.clone, "push", "--quiet", "origin", "main")
	git(t, d.clone, "reset", "--quiet", "--hard", "HEAD~1")

	// When saving a clean edit of review.md by pull request
	_, _, err := d.editor.SavePullRequest(t.Context(), "full", factoryedit.Edit{
		Changes: []factoryedit.FileChange{{Path: reviewPath, Content: d.live(t, reviewPath) + "More.\n"}},
	})

	// Then it is refused naming the link, and no edit branch is pushed
	assertLinkRefusal(t, err, "factories/full/shared")
	if got := git(t, d.bare, "for-each-ref", "refs/heads/factory-edit/"); got != "" {
		t.Errorf("remote edit branches = %q, want none", got)
	}
}

func TestSavePullRequest_LeavesNoLocalEditBranchWhenRefused(t *testing.T) {
	// Given a definition clone whose origin's main gained factories/full/shared, a link
	d := newDefinitionClone(t)
	if err := os.Symlink("stations", filepath.Join(d.dir, "factories", "full", "shared")); err != nil {
		t.Fatal(err)
	}
	git(t, d.clone, "add", "--all")
	git(t, d.clone, "commit", "--quiet", "-m", "Add a link")
	git(t, d.clone, "push", "--quiet", "origin", "main")
	git(t, d.clone, "reset", "--quiet", "--hard", "HEAD~1")

	// When a save by pull request is refused for the link
	_, _, err := d.editor.SavePullRequest(t.Context(), "full", factoryedit.Edit{
		Changes: []factoryedit.FileChange{{Path: reviewPath, Content: d.live(t, reviewPath) + "More.\n"}},
	})
	assertLinkRefusal(t, err, "factories/full/shared")

	// Then the clone keeps no factory-edit branch
	if got := git(t, d.clone, "for-each-ref", "refs/heads/factory-edit/"); got != "" {
		t.Errorf("local edit branches = %q, want none", got)
	}
}

func TestSavePullRequest_KeepsABranchAnotherProcessCreatedWhenTheWorktreeCannotBeAdded(t *testing.T) {
	// Given another process that creates factory-edit/full-1 at an unpushed commit just before the worktree is added
	d := newDefinitionClone(t)
	git(t, d.clone, "commit", "--quiet", "--allow-empty", "-m", "Unpushed")
	unpushed := git(t, d.clone, "rev-parse", "HEAD")
	git(t, d.clone, "reset", "--quiet", "--hard", "HEAD~1")
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	wrapper := "#!/bin/sh\n" +
		"if [ \"$3\" = worktree ] && [ \"$4\" = add ]; then\n" +
		"  '" + real + "' -C \"$2\" branch factory-edit/full-1 " + unpushed + "\n" +
		"fi\n" +
		"exec '" + real + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(wrapper), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	// When a save by pull request fails because the branch now exists
	_, _, err = d.editor.SavePullRequest(t.Context(), "full", factoryedit.Edit{
		Changes: []factoryedit.FileChange{{Path: reviewPath, Content: d.live(t, reviewPath) + "More.\n"}},
	})
	if err == nil {
		t.Fatal("SavePullRequest succeeded, want it to fail")
	}

	// Then the other process's branch still points at its commit
	if got := git(t, d.clone, "rev-parse", "refs/heads/factory-edit/full-1"); got != unpushed {
		t.Errorf("factory-edit/full-1 = %s, want %s", got, unpushed)
	}
}

func TestSavePullRequest_RefusesAnEditWhenTheFetchedDefinitionFolderIsALink(t *testing.T) {
	cases := []struct {
		name   string
		target func(t *testing.T, d definitionClone) string
	}{
		{"a link to a copy outside the repo", func(t *testing.T, d definitionClone) string {
			elsewhere := filepath.Join(t.TempDir(), "elsewhere")
			if err := os.CopyFS(elsewhere, os.DirFS(d.dir)); err != nil {
				t.Fatal(err)
			}
			return elsewhere
		}},
		{"a link to a copy inside the repo", func(t *testing.T, d definitionClone) string {
			if err := os.CopyFS(filepath.Join(d.clone, "copy"), os.DirFS(d.dir)); err != nil {
				t.Fatal(err)
			}
			return "copy"
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Given a definition clone whose origin's main replaced definition/ by a link to a link-free copy
			d := newDefinitionClone(t)
			review := d.live(t, reviewPath)
			target := tc.target(t, d)
			git(t, d.clone, "rm", "-r", "--quiet", "definition")
			if err := os.Symlink(target, d.dir); err != nil {
				t.Fatal(err)
			}
			git(t, d.clone, "add", "--all")
			git(t, d.clone, "commit", "--quiet", "-m", "Link the definition")
			git(t, d.clone, "push", "--quiet", "origin", "main")
			git(t, d.clone, "reset", "--quiet", "--hard", "HEAD~1")

			// When saving a clean edit of review.md by pull request
			_, _, err := d.editor.SavePullRequest(t.Context(), "full", factoryedit.Edit{
				Changes: []factoryedit.FileChange{{Path: reviewPath, Content: review + "More.\n"}},
			})

			// Then it is refused naming the link, and no edit branch is pushed
			var refusal *factoryedit.RefusalError
			want := "the definition folder's path in the repo holds a symbolic link at 'definition': " +
				"a definition with links can't be edited here, only in its files"
			if !errors.As(err, &refusal) || refusal.Kind != factoryedit.RefusedSymbolicLink || refusal.Message != want {
				t.Errorf("err = %v, want a RefusedSymbolicLink refusal %q", err, want)
			}
			if got := git(t, d.bare, "for-each-ref", "refs/heads/factory-edit/"); got != "" {
				t.Errorf("remote edit branches = %q, want none", got)
			}
		})
	}
}

func TestSavePullRequest_RefusesAFactoryTheFetchedBranchLacks(t *testing.T) {
	// Given a definition clone whose origin's main holds only a README, not definition/
	d := newDefinitionClone(t)
	git(t, d.clone, "rm", "-r", "--quiet", "definition")
	if err := os.WriteFile(filepath.Join(d.clone, "README.md"), []byte("readme\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git(t, d.clone, "add", "--all")
	git(t, d.clone, "commit", "--quiet", "-m", "Only a README")
	git(t, d.clone, "push", "--quiet", "origin", "main")
	git(t, d.clone, "reset", "--quiet", "--hard", "HEAD~1")

	// When saving a clean edit of review.md by pull request
	_, _, err := d.editor.SavePullRequest(t.Context(), "full", factoryedit.Edit{
		Changes: []factoryedit.FileChange{{Path: reviewPath, Content: d.live(t, reviewPath) + "More.\n"}},
	})

	// Then it is refused as an unknown factory, and no edit branch is pushed
	var refusal *factoryedit.RefusalError
	if !errors.As(err, &refusal) || refusal.Kind != factoryedit.RefusedUnknownFactory {
		t.Errorf("err = %v, want a RefusedUnknownFactory refusal", err)
	}
	if got := git(t, d.bare, "for-each-ref", "refs/heads/factory-edit/"); got != "" {
		t.Errorf("remote edit branches = %q, want none", got)
	}
}

// pushToOriginOnly commits what change does in the clone, pushes it to origin's main and puts the live checkout back,
// so the live checkout is behind origin.
func (d definitionClone) pushToOriginOnly(t *testing.T, change func()) {
	t.Helper()
	change()
	git(t, d.clone, "add", "--all")
	git(t, d.clone, "commit", "--quiet", "-m", "Change origin")
	git(t, d.clone, "push", "--quiet", "origin", "main")
	git(t, d.clone, "reset", "--quiet", "--hard", "HEAD~1")
}

func (d definitionClone) write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(d.dir, filepath.FromSlash(path)), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSavePullRequest_KeepsOriginsNewerFilesWhenTheLiveCheckoutIsBehind(t *testing.T) {
	// Given a definition clone whose origin changed review.md after the live checkout
	d := newDefinitionClone(t)
	originReview := d.live(t, reviewPath) + "Origin's change.\n"
	d.pushToOriginOnly(t, func() { d.write(t, reviewPath, originReview) })
	build := d.live(t, buildPath) + "More.\n"

	// When saving an edit of build.md by pull request
	_, _, err := d.editor.SavePullRequest(t.Context(), "full", factoryedit.Edit{
		Changes: []factoryedit.FileChange{{Path: buildPath, Content: build}},
	})
	// Then the pushed branch holds origin's review.md and changes only build.md
	if err != nil {
		t.Fatal(err)
	}
	if got := git(t, d.bare, "show", "factory-edit/full-1:definition/"+reviewPath); got != strings.TrimSpace(originReview) {
		t.Errorf("review.md on the branch = %q, want origin's", got)
	}
	if got := git(t, d.bare, "diff", "--name-only", "main", "factory-edit/full-1"); got != "definition/"+buildPath {
		t.Errorf("changed files = %q, want definition/%s", got, buildPath)
	}
}

func TestSavePullRequest_RefusesAnEditOfAFileOriginChangedSinceTheLiveCheckout(t *testing.T) {
	// Given a definition clone whose origin changed review.md after the live checkout
	d := newDefinitionClone(t)
	d.pushToOriginOnly(t, func() { d.write(t, reviewPath, d.live(t, reviewPath)+"Origin's change.\n") })

	// When saving an edit of review.md built from the live file
	_, _, err := d.editor.SavePullRequest(t.Context(), "full", factoryedit.Edit{
		Changes: []factoryedit.FileChange{{Path: reviewPath, Content: d.live(t, reviewPath) + "More.\n"}},
	})

	// Then it is refused as stale and nothing is pushed
	var refusal *factoryedit.RefusalError
	want := "the live definition folder's " + reviewPath + " differs from origin/main's: " +
		"pull the live checkout, then edit again"
	if !errors.As(err, &refusal) || refusal.Kind != factoryedit.RefusedStale || refusal.Message != want {
		t.Errorf("err = %v, want a RefusedStale refusal %q", err, want)
	}
	if got := git(t, d.bare, "for-each-ref", "refs/heads/factory-edit/"); got != "" {
		t.Errorf("remote edit branches = %q, want none", got)
	}
}

func TestSavePullRequest_CommitsANewStationFileTheRepoIgnores(t *testing.T) {
	// Given a definition clone whose repo ignores probe.md, and an edit sending review's pass to a new probe station
	d := newDefinitionClone(t)
	if err := os.WriteFile(filepath.Join(d.clone, ".gitignore"), []byte("probe.md\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git(t, d.clone, "add", ".gitignore")
	git(t, d.clone, "commit", "--quiet", "-m", "Ignore probe.md")
	git(t, d.clone, "push", "--quiet", "origin", "main")
	probePath := "factories/full/stations/probe.md"
	probe := "---\ntools: [Read]\nnext: merge\n---\n# Probe\n"

	// When saving it by pull request
	problems, _, err := d.editor.SavePullRequest(t.Context(), "full", factoryedit.Edit{Changes: []factoryedit.FileChange{
		{Path: reviewPath, Content: d.reviewPassingTo(t, "probe")},
		{Path: probePath, Content: probe},
	}})
	// Then the branch's commit adds probe.md beside the changed review.md
	if err != nil || len(problems) > 0 {
		t.Fatalf("SavePullRequest = %v, %v", problems, err)
	}
	got := git(t, d.bare, "diff", "--name-status", "main", "factory-edit/full-1")
	want := "A\tdefinition/" + probePath + "\nM\tdefinition/" + reviewPath
	if got != want {
		t.Errorf("changes = %q, want %q", got, want)
	}
}

func TestSavePullRequest_AnswersTheProblemsFoundInOriginsFiles(t *testing.T) {
	// Given a definition clone whose origin removed triage, and an edit sending review's changes to triage,
	// which is clean against the live folder
	d := newDefinitionClone(t)
	d.pushToOriginOnly(t, func() { git(t, d.clone, "rm", "--quiet", "definition/factories/full/stations/triage.md") })
	edit := factoryedit.Edit{Changes: []factoryedit.FileChange{{
		Path:    reviewPath,
		Content: strings.Replace(d.live(t, reviewPath), "changes: build", "changes: triage", 1),
	}}}
	if problems, err := d.editor.Check("full", edit); err != nil || len(problems) != 0 {
		t.Fatalf("Check on the live folder = %v, %v, want clean", problems, err)
	}

	// When saving it by pull request
	problems, _, err := d.editor.SavePullRequest(t.Context(), "full", edit)
	// Then it answers review's next.changes problem and pushes nothing
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range problems {
		found = found || (p.File == reviewPath && p.Station == "review" && p.Key == "next.changes")
	}
	if !found {
		t.Errorf("problems = %+v, want one at %s next.changes", problems, reviewPath)
	}
	if got := git(t, d.bare, "for-each-ref", "refs/heads/factory-edit/"); got != "" {
		t.Errorf("remote edit branches = %q, want none", got)
	}
	if len(d.github.opened) != 0 {
		t.Errorf("opened PRs = %v, want none", d.github.opened)
	}
}

func TestSavePullRequest_RefusesAnEditThatAlreadyMatchesOrigin(t *testing.T) {
	// Given a definition clone whose origin changed review.md after the live checkout
	d := newDefinitionClone(t)
	originReview := d.live(t, reviewPath) + "Origin's change.\n"
	d.pushToOriginOnly(t, func() { d.write(t, reviewPath, originReview) })

	// When saving an edit that sets review.md to origin's content
	_, _, err := d.editor.SavePullRequest(t.Context(), "full", factoryedit.Edit{
		Changes: []factoryedit.FileChange{{Path: reviewPath, Content: originReview}},
	})

	// Then it is refused as changing nothing
	var refusal *factoryedit.RefusalError
	want := "the edit changes nothing: every file already matches factories/full/"
	if !errors.As(err, &refusal) || refusal.Kind != factoryedit.RefusedNoChanges || refusal.Message != want {
		t.Errorf("err = %v, want a RefusedNoChanges refusal %q", err, want)
	}
}

func TestSavePullRequest_RefusesAnEditWithProblemsWhileTheFactoryHasAnOpenEditPullRequest(t *testing.T) {
	// Given a definition clone whose repo has an open edit PR #4 for full
	d := newDefinitionClone(t)
	d.github.open = `[{"number":4,"html_url":"https://github.com/acme/factory/pull/4","head":{"ref":"factory-edit/full-1"}}]`

	// When saving an edit that sends review's pass to a station that does not exist
	problems, _, err := d.editor.SavePullRequest(t.Context(), "full", factoryedit.Edit{
		Changes: []factoryedit.FileChange{{Path: reviewPath, Content: d.reviewPassingTo(t, "nowhere")}},
	})

	// Then it is refused naming PR #4 rather than answering the problems
	var open *factoryedit.OpenEditError
	if !errors.As(err, &open) || open.Number != 4 {
		t.Errorf("SavePullRequest = %v, %v, want an OpenEditError naming #4", problems, err)
	}
}

func TestSavePullRequest_CommitsAsSchematicxWhenNoGitIdentityIsConfigured(t *testing.T) {
	// Given a definition clone with no git identity in its own, the global or the system config
	d := newDefinitionClone(t)
	git(t, d.clone, "config", "--unset", "user.name")
	git(t, d.clone, "config", "--unset", "user.email")
	empty := filepath.Join(t.TempDir(), "empty")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", empty)
	t.Setenv("GIT_CONFIG_SYSTEM", empty)
	t.Setenv("EMAIL", "")

	// When saving a clean edit by pull request
	_, _, err := d.editor.SavePullRequest(t.Context(), "full", factoryedit.Edit{
		Changes: []factoryedit.FileChange{{Path: reviewPath, Content: d.live(t, reviewPath) + "More.\n"}},
	})
	// Then the pushed commit's author is Schematicx
	if err != nil {
		t.Fatal(err)
	}
	if got := git(t, d.bare, "log", "-1", "--format=%an <%ae>", "factory-edit/full-1"); got != "Schematicx <schematicx@example.com>" {
		t.Errorf("author = %q, want Schematicx <schematicx@example.com>", got)
	}
}

func TestSavePullRequest_LeavesNoLocalEditBranchOrItsConfig(t *testing.T) {
	cases := []struct {
		name   string
		freeze bool
	}{
		{"after a pull request is opened", false},
		{"after a refused push", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Given a definition clone, whose remote refuses every push in the refused case
			d := newDefinitionClone(t)
			if tc.freeze {
				git(t, d.bare, "config", "core.hooksPath", filepath.Join(d.bare, "hooks"))
				hook := filepath.Join(d.bare, "hooks", "pre-receive")
				if err := os.WriteFile(hook, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
					t.Fatal(err)
				}
			}

			// When saving a clean edit by pull request
			_, pr, err := d.editor.SavePullRequest(t.Context(), "full", factoryedit.Edit{
				Changes: []factoryedit.FileChange{{Path: reviewPath, Content: d.live(t, reviewPath) + "More.\n"}},
			})

			// Then the save got as far as the case says, and the clone has no factory-edit branch and no
			// branch.factory-edit/ config
			var push *factoryedit.PushError
			if tc.freeze && !errors.As(err, &push) {
				t.Fatalf("err = %v, want a PushError", err)
			}
			if !tc.freeze && (err != nil || pr.Number != 7) {
				t.Fatalf("SavePullRequest = %+v, %v, want PR #7", pr, err)
			}
			if got := git(t, d.clone, "for-each-ref", "refs/heads/factory-edit/"); got != "" {
				t.Errorf("local edit branches = %q, want none", got)
			}
			out, _ := exec.CommandContext(t.Context(), "git", "-C", d.clone,
				"config", "--get-regexp", `^branch\.factory-edit/`).CombinedOutput()
			if got := strings.TrimSpace(string(out)); got != "" {
				t.Errorf("edit branch config = %q, want none", got)
			}
		})
	}
}

func assertLinkRefusal(t *testing.T, err error, link string) {
	t.Helper()
	var refusal *factoryedit.RefusalError
	want := "the definition folder holds a symbolic link at '" + link +
		"': a definition with links can't be edited here, only in its files"
	if !errors.As(err, &refusal) || refusal.Kind != factoryedit.RefusedSymbolicLink || refusal.Message != want {
		t.Errorf("err = %v, want a RefusedSymbolicLink refusal %q", err, want)
	}
}

func outsideFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "outside.md")
	if err := os.WriteFile(path, []byte("outside\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
