package factoryedit

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/gitremote"
)

// PullRequests is the GitHub a pull-request save reads the default branch and open pull requests of, and opens one on.
type PullRequests interface {
	DefaultBranch(ctx context.Context, repo string) (string, error)
	ListOpenPullRequests(ctx context.Context, repo string) ([]github.PullRequest, error)
	OpenPullRequest(ctx context.Context, repo, title, head, base, body string) (github.PullRequest, error)
}

// editBranchPrefix starts the branch of every edit pull request: factory-edit/<key>-<n>.
const editBranchPrefix = "factory-edit/"

// OpenEditError refuses a pull-request save while the factory already has an open edit pull request.
type OpenEditError struct {
	Key    string
	Number int
	URL    string
}

func (e *OpenEditError) Error() string {
	return fmt.Sprintf("the factory '%s' has an open edit pull request: #%d %s; merge or close it first",
		e.Key, e.Number, e.URL)
}

// PushError is a push of an edit's branch that git refused; Output is git's message.
type PushError struct {
	Branch string
	Output string
}

func (e *PushError) Error() string { return "git push was rejected: " + e.Output }

// NotOpenedError is an edit's branch that was pushed but whose pull request GitHub did not open.
type NotOpenedError struct {
	Branch string
	Err    error
}

func (e *NotOpenedError) Error() string {
	return fmt.Sprintf("branch %s was pushed but the pull request was not opened: %v", e.Branch, e.Err)
}

func (e *NotOpenedError) Unwrap() error { return e.Err }

// SavePullRequest commits edit on a new branch factory-edit/<key>-<n> of the definition's GitHub repository, pushes
// the branch and opens a pull request into the default branch, which a person merges to change the factory. While the
// factory has an open edit pull request it answers an *OpenEditError before anything is checked. Otherwise the edit is
// applied to a temporary git worktree of origin/<default branch> and checked there as Check checks the live folder, so
// the rules and the loader see origin's files, not the live checkout's: a broken rule answers a *RefusalError (an edit
// that already matches origin is RefusedNoChanges, a factory origin lacks RefusedUnknownFactory) and problems are
// answered as they are; either way nothing is committed or pushed. A changed or deleted file the live folder holds
// otherwise than origin answers a RefusedStale *RefusalError, as the edit was built from the live file. A refused
// push answers a *PushError, and a pull request not opened after the push a *NotOpenedError. The commit is made as
// Schematicx, not the host's git identity. The worktree and its local branch are removed whatever the outcome, so the live checkout's files, HEAD, branches and
// config never change. Recreates FactoryEditPullRequests.submit of the Kotlin application.
func (e *Editor) SavePullRequest(ctx context.Context, key string, edit Edit) ([]EditProblem, github.PullRequest, error) {
	e.saving.Lock()
	defer e.saving.Unlock()
	if !factoryKey.MatchString(key) {
		return nil, github.PullRequest{}, unknownFactory(key)
	}
	if e.github == nil {
		return nil, github.PullRequest{}, fmt.Errorf("save factory %s by pull request: no GitHub client", key)
	}
	clone, err := e.clone(ctx)
	if err != nil {
		return nil, github.PullRequest{}, fmt.Errorf("save factory %s by pull request: %w", key, err)
	}
	if err := e.refuseOpenEdit(ctx, clone.repo, key); err != nil {
		return nil, github.PullRequest{}, err
	}
	return e.openEditPullRequest(ctx, clone, key, edit)
}

// clone is the git work tree the definition folder is in: its top folder, the definition's path within it with a
// trailing / ("" at the top) and the GitHub owner/repo of its origin.
type clone struct {
	top    string
	prefix string
	repo   string
}

func (e *Editor) clone(ctx context.Context) (clone, error) {
	top, err := gitOut(ctx, e.dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return clone{}, err
	}
	prefix, err := gitOut(ctx, e.dir, "rev-parse", "--show-prefix")
	if err != nil {
		return clone{}, err
	}
	repo, err := originRepo(ctx, top)
	if err != nil {
		return clone{}, err
	}
	return clone{top: top, prefix: prefix, repo: repo}, nil
}

// originRepo reads origin's URL as configured rather than through git remote get-url, which would answer the URL
// after any insteadOf rewrite instead of the GitHub repository the clone names.
func originRepo(ctx context.Context, top string) (string, error) {
	origin, err := gitOut(ctx, top, "config", "--get", "remote.origin.url")
	if err != nil {
		return "", err
	}
	return github.ParseURL(origin)
}

func (e *Editor) refuseOpenEdit(ctx context.Context, repo, key string) error {
	open, err := e.github.ListOpenPullRequests(ctx, repo)
	if err != nil {
		return fmt.Errorf("save factory %s by pull request: %w", key, err)
	}
	for _, pr := range open {
		if head, ok := editKey(pr.HeadRef); ok && head == key {
			return &OpenEditError{Key: key, Number: pr.Number, URL: pr.URL}
		}
	}
	return nil
}

func (e *Editor) openEditPullRequest(
	ctx context.Context, c clone, key string, edit Edit,
) ([]EditProblem, github.PullRequest, error) {
	fail := func(err error) ([]EditProblem, github.PullRequest, error) {
		return nil, github.PullRequest{}, fmt.Errorf("save factory %s by pull request: %w", key, err)
	}
	base, err := e.github.DefaultBranch(ctx, c.repo)
	if err != nil {
		return fail(err)
	}
	if out, err := (gitremote.Git{}).Fetch(ctx, c.top, "", 0, "+refs/heads/"+base+":refs/remotes/origin/"+base); err != nil {
		return fail(withOutput(err, out))
	}
	branch, err := freeEditBranch(ctx, c.top, key)
	if err != nil {
		return fail(err)
	}
	temp, err := os.MkdirTemp(e.tempRoot, "factory-edit-pr-")
	if err != nil {
		return fail(err)
	}
	worktree := filepath.Join(temp, "worktree")
	added := false
	defer func() {
		cleanup := context.WithoutCancel(ctx)
		_, _ = gitOut(cleanup, c.top, "worktree", "remove", "--force", worktree)
		_ = os.RemoveAll(temp)
		_, _ = gitOut(cleanup, c.top, "worktree", "prune")
		// Until worktree add succeeds the branch may be another process's, which a delete would lose.
		if added {
			_, _ = gitOut(cleanup, c.top, "branch", "-D", branch)
		}
	}()
	if _, err := gitOut(ctx, c.top, "worktree", "add", "--quiet", "--no-track", "-b", branch, worktree,
		"refs/remotes/origin/"+base); err != nil {
		return fail(err)
	}
	added = true
	refused := func(err error) ([]EditProblem, github.PullRequest, error) {
		var refusal *RefusalError
		if errors.As(err, &refusal) {
			return nil, github.PullRequest{}, refusal
		}
		return fail(err)
	}
	definition, err := openFetchedDefinition(worktree, c.prefix)
	if err != nil {
		return refused(err)
	}
	defer func() { _ = definition.Close() }()
	if err := refuse(definition, key, edit); err != nil {
		return refused(err)
	}
	if err := e.refuseStale(definition, base, edit); err != nil {
		return refused(err)
	}
	problems, err := e.checkIn(definition, key, edit)
	if err != nil {
		return refused(err)
	}
	if len(problems) > 0 {
		return problems, github.PullRequest{}, nil
	}
	if err := applyIn(definition, edit); err != nil {
		return fail(err)
	}
	folder := c.prefix + "factories/" + key + "/"
	// Each path is named and forced, so a new file the repo's .gitignore matches is committed as it was checked.
	paths := make([]string, 0, len(edit.Changes)+len(edit.Deletes))
	for _, ch := range edit.Changes {
		paths = append(paths, c.prefix+ch.Path)
	}
	for _, d := range edit.Deletes {
		paths = append(paths, c.prefix+d)
	}
	if _, err := gitOut(ctx, worktree, append([]string{"--literal-pathspecs", "add", "--all", "--force", "--"},
		paths...)...); err != nil {
		return fail(err)
	}
	if _, err := gitOut(ctx, worktree, "-c", "user.name="+factory.CommitName, "-c", "user.email="+factory.CommitEmail,
		"commit", "--quiet", "-m", "Edit the "+key+" factory"); err != nil {
		return fail(err)
	}
	if out, err := (gitremote.Git{}).PushNewBranch(ctx, worktree, branch); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return nil, github.PullRequest{}, &PushError{Branch: branch, Output: strings.TrimSpace(out)}
		}
		return fail(withOutput(err, out))
	}
	pr, err := e.github.OpenPullRequest(ctx, c.repo, "Edit factory: "+key, branch, base,
		"Edits `"+folder+"`. Merge it to change the factory.")
	if err != nil {
		return nil, github.PullRequest{}, &NotOpenedError{Branch: branch, Err: err}
	}
	return []EditProblem{}, pr, nil
}

// refuseStale answers a *RefusalError for the first path the edit changes or deletes whose file in the live folder is
// not the one in fetched, origin's, unless the edit sets it to origin's content; for an edit refuse let through.
func (e *Editor) refuseStale(fetched *os.Root, base string, edit Edit) error {
	live, err := os.OpenRoot(e.dir)
	if err != nil {
		return err
	}
	defer func() { _ = live.Close() }()
	paths := make([]string, 0, len(edit.Changes)+len(edit.Deletes))
	for _, c := range edit.Changes {
		if content, ok := readIfFile(fetched, c.Path); !ok || content != c.Content {
			paths = append(paths, c.Path)
		}
	}
	paths = append(paths, edit.Deletes...)
	for _, p := range paths {
		mine, inLive := readIfFile(live, p)
		theirs, inFetched := readIfFile(fetched, p)
		if inLive != inFetched || mine != theirs {
			return &RefusalError{
				Kind: RefusedStale,
				Message: fmt.Sprintf("the live definition folder's %s differs from origin/%s's: "+
					"pull the live checkout, then edit again", p, base),
			}
		}
	}
	return nil
}

// readIfFile is the content of the file at path in root, and false when it cannot be read as one.
func readIfFile(root *os.Root, path string) (string, bool) {
	data, err := root.ReadFile(filepath.FromSlash(path))
	if err != nil {
		return "", false
	}
	return string(data), true
}

// freeEditBranch is factory-edit/<key>-<n> for the first n from 1 that neither origin nor the clone has a branch of.
func freeEditBranch(ctx context.Context, top, key string) (string, error) {
	remote, err := gitremote.Git{}.Heads(ctx, top)
	if err != nil {
		return "", withOutput(err, remote)
	}
	local, err := gitOut(ctx, top, "for-each-ref", "--format=%(refname)", "refs/heads/"+editBranchPrefix)
	if err != nil {
		return "", err
	}
	taken := map[string]bool{}
	for line := range strings.SplitSeq(remote+"\n"+local, "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 {
			taken[strings.TrimPrefix(fields[len(fields)-1], "refs/heads/")] = true
		}
	}
	for n := 1; ; n++ {
		if branch := editBranchPrefix + key + "-" + strconv.Itoa(n); !taken[branch] {
			return branch, nil
		}
	}
}

// gitOut runs git in dir and answers its trimmed output; on failure the output is still answered and the error holds
// git's message.
func gitOut(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...).CombinedOutput() //nolint:gosec // git with arguments the program builds, no shell
	trimmed := strings.TrimSpace(string(out))
	if err != nil {
		return trimmed, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, trimmed)
	}
	return trimmed, nil
}

// withOutput is err with git's trimmed output after it, as gitOut's errors have it.
func withOutput(err error, out string) error {
	return fmt.Errorf("%w: %s", err, strings.TrimSpace(out))
}

// openFetchedDefinition opens the definition folder at prefix of the worktree, creating it when the fetched branch
// lacks it. The fetched tree can replace any prefix component with a link, so a link there is refused, not followed.
func openFetchedDefinition(worktree, prefix string) (*os.Root, error) {
	top, err := os.OpenRoot(worktree)
	if err != nil {
		return nil, err
	}
	defer func() { _ = top.Close() }()
	dir := filepath.Clean(filepath.FromSlash(prefix))
	walked := ""
	for part := range strings.SplitSeq(dir, string(filepath.Separator)) {
		walked = filepath.Join(walked, part)
		info, err := top.Lstat(walked)
		if errors.Is(err, fs.ErrNotExist) {
			break
		}
		if err != nil {
			return nil, err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return nil, &RefusalError{
				Kind: RefusedSymbolicLink,
				Message: fmt.Sprintf("the definition folder's path in the repo holds a symbolic link at '%s': "+
					"a definition with links can't be edited here, only in its files", filepath.ToSlash(walked)),
			}
		}
	}
	if err := top.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return top.OpenRoot(dir)
}
