package gateway

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/schematicx/schematicx/internal/commandoutput"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/process"
)

// DefaultMaxPushSize is the largest pack a runner may hand in when Config.MaxPushSize is not set.
const DefaultMaxPushSize = 256 << 20

// CopiesConfig is what the gateway's copies of the repos are made from.
type CopiesConfig struct {
	// Dir is the home of the copies, each at <Dir>/<owner>/<repo>.git.
	Dir string
	// URL names a repo's ("owner/repo") place on GitHub, the only address the key is sent to, or "" for a repo the
	// gateway does not serve; tests point it at a local stand-in.
	URL func(repo string) string
	// Token gives the key sent to GitHub, read for each call that reaches it; nil sends none.
	Token github.TokenSource
	// HiddenEnvs are the variables git does not get.
	HiddenEnvs []string
	// MaxPushSize is the largest pack a runner may hand in, in bytes; 0 is DefaultMaxPushSize.
	MaxPushSize int64
	// Now is the clock the runs' grants end by; nil is time.Now.
	Now func() time.Time
	// Logger logs what the copies refuse a run; nil logs nothing.
	Logger *slog.Logger
	// RestoredWait is how long a run's git waits for the engine to renew a grant read at the gateway's start;
	// 0 is DefaultRestoredWait.
	RestoredWait time.Duration
}

// DefaultRestoredWait is long enough for a few of the engine's passes, each of which renews the grants it keeps.
const DefaultRestoredWait = 30 * time.Second

// Copies are the gateway's bare copies of GitHub's repos, which runners fetch from and hand their commits in to over
// git's HTTP protocol, each under its run's place, and the pushes of those commits to GitHub.
type Copies struct {
	dir         string
	url         func(repo string) string
	token       github.TokenSource
	hiddenEnvs  []string
	maxPushSize int64
	secret      []byte
	gitPath     string
	hooks       string
	making      string
	grants      *runGrants
	reads       *readGrants
	logger      *slog.Logger
	// restoredWait is CopiesConfig.RestoredWait.
	restoredWait time.Duration

	mu    sync.Mutex
	locks map[string]chan struct{}
}

// NewCopies makes the copies, with their home folder, the secret of the run keys they give out and the runs' grants,
// both kept in the home folder so running runs' keys and grants stay valid when the gateway starts again.
func NewCopies(c CopiesConfig) (*Copies, error) {
	if c.Dir == "" || c.URL == nil {
		return nil, errors.New("new gateway: a home folder and a URL for each repo are needed")
	}
	gitPath, err := exec.LookPath("git")
	if err != nil {
		return nil, fmt.Errorf("new gateway: find git: %w", err)
	}
	dir, err := filepath.Abs(c.Dir)
	if err != nil {
		return nil, fmt.Errorf("new gateway: %w", err)
	}
	// Owners never start with a dot, so these folders are never taken for a copy.
	hooks := filepath.Join(dir, ".hooks")
	making := filepath.Join(dir, ".making")
	for _, d := range []string{hooks, making} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, fmt.Errorf("new gateway: %w", err)
		}
	}
	secret, err := runKeySecret(filepath.Join(dir, ".run-key-secret"))
	if err != nil {
		return nil, fmt.Errorf("new gateway: %w", err)
	}
	grants, err := newRunGrants(c.Now, filepath.Join(dir, ".run-grants"))
	if err != nil {
		return nil, fmt.Errorf("new gateway: %w", err)
	}
	logger := c.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	limit := c.MaxPushSize
	if limit <= 0 {
		limit = DefaultMaxPushSize
	}
	wait := c.RestoredWait
	if wait <= 0 {
		wait = DefaultRestoredWait
	}
	g := &Copies{
		restoredWait: wait,
		dir:          dir, url: c.URL, token: c.Token, hiddenEnvs: c.HiddenEnvs, maxPushSize: limit, secret: secret, gitPath: gitPath,
		hooks: hooks, making: making, grants: grants, reads: newReadGrants(), logger: logger, locks: map[string]chan struct{}{},
	}
	return g, nil
}

// DropRunRefs removes from every copy what runs handed in before g was made, but for the runs whose grant g kept and
// whose time limit has not passed: an engine that went on while the gateway started again may still ask for the push of
// a commit such a run handed in.
func (g *Copies) DropRunRefs(ctx context.Context) error {
	copies, err := filepath.Glob(filepath.Join(g.dir, "*", "*.git"))
	if err != nil {
		return fmt.Errorf("find the gateway's copies: %w", err)
	}
	for _, path := range copies {
		out, err := g.git(ctx, path, "", "for-each-ref", "--format=delete %(refname)", "refs/runs/")
		if err != nil {
			return fmt.Errorf("read the run refs of %s: %s", path, commandoutput.FirstLine(out, err))
		}
		var drop strings.Builder
		for line := range strings.Lines(out) {
			place, _, _ := strings.Cut(strings.TrimPrefix(line, "delete refs/runs/"), "/")
			if id, err := strconv.ParseInt(place, 10, 64); err == nil && g.grants.kept(id) {
				continue
			}
			drop.WriteString(line)
		}
		if drop.Len() == 0 {
			continue
		}
		cmd := append(append([]string{"-C", path}, g.hardening()...), "update-ref", "--stdin")
		update := exec.CommandContext(ctx, g.gitPath, cmd...) //nolint:gosec // git with arguments the gateway builds, no shell
		env, err := g.env(ctx, "")
		if err != nil {
			return err
		}
		update.Env = env
		update.Stdin = strings.NewReader(drop.String())
		if out, err := update.CombinedOutput(); err != nil {
			return fmt.Errorf("remove the run refs of %s: %s", path, commandoutput.FirstLine(string(out), err))
		}
	}
	return nil
}

// secretSize is the run-key secret's size in bytes.
const secretSize = 32

// runKeySecret reads the run-key secret from path, making it with mode 0600 when it is missing. A file of another size,
// or one others may read or write, is refused.
func runKeySecret(path string) ([]byte, error) {
	secret := make([]byte, secretSize)
	if _, err := rand.Read(secret); err != nil {
		return nil, fmt.Errorf("make the run-key secret: %w", err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // path is under the home folder
	if err == nil {
		_, err = f.Write(secret)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			_ = os.Remove(path)
			return nil, fmt.Errorf("write the run-key secret %s: %w", path, err)
		}
		return secret, nil
	}
	if !errors.Is(err, os.ErrExist) {
		return nil, fmt.Errorf("make the run-key secret %s: %w", path, err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, fmt.Errorf("read the run-key secret %s: %w", path, err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("the run-key secret %s must be a file of mode 0600, not %v", path, info.Mode())
	}
	kept, err := os.ReadFile(path) //nolint:gosec // path is under the home folder
	if err != nil {
		return nil, fmt.Errorf("read the run-key secret %s: %w", path, err)
	}
	if len(kept) != secretSize {
		return nil, fmt.Errorf("the run-key secret %s holds %d bytes, not %d", path, len(kept), secretSize)
	}
	return kept, nil
}

// RunKey is the key that lets run runID hand in commits under refs/runs/<runID>/, sent in RunKeyHeader.
func (g *Copies) RunKey(runID int64) string {
	mac := hmac.New(sha256.New, g.secret)
	mac.Write([]byte(strconv.FormatInt(runID, 10)))
	return hex.EncodeToString(mac.Sum(nil))
}

// RunAuthorization is the value of an Authorization header that lets run runID fetch and hand in commits as RunKey
// does: Basic, with the run's id as the user and its RunKey as the password. The gateway's API refuses it, so the
// agent's git may hold it.
func (g *Copies) RunAuthorization(runID int64) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(strconv.FormatInt(runID, 10)+":"+g.RunKey(runID)))
}

// runnerUser is the user name of RunnerAuthorization, which no run's id can be.
const runnerUser = "runner"

func (g *Copies) runnerKey() string {
	mac := hmac.New(sha256.New, g.secret)
	mac.Write([]byte(runnerUser))
	return hex.EncodeToString(mac.Sum(nil))
}

// engineUser names the engine's key, which no run's id can be.
const engineUser = "engine"

// engineKey is the key of the engine's client of the gateway serving g, the same at each start over g's home folder.
func (g *Copies) engineKey() string {
	mac := hmac.New(sha256.New, g.secret)
	mac.Write([]byte(engineUser))
	return hex.EncodeToString(mac.Sum(nil))
}

// RunnerAuthorization is the value of an Authorization header that lets the runner itself fetch every repo the copies
// serve, for the fetches no run makes, such as measuring merged PRs; it hands nothing in.
func (g *Copies) RunnerAuthorization() string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(runnerUser+":"+g.runnerKey()))
}

// GrantRun lets run grant.RunID fetch grant.Repo and hand commits in to it with its key until EndRun or grant.Until,
// replacing what an earlier grant of the run let it do. A grant with no Repo lets it fetch each of grant.ReadRepos and
// hand in nothing.
func (g *Copies) GrantRun(_ context.Context, grant factory.RunGrant) error {
	if grant.RunID <= 0 {
		return fmt.Errorf("grant run %d: not a run's id", grant.RunID)
	}
	if err := g.checkGrantRepos(grant); err != nil {
		return fmt.Errorf("grant run %d: %w", grant.RunID, err)
	}
	if err := g.grants.grant(grant); err != nil {
		return fmt.Errorf("grant run %d: %w", grant.RunID, err)
	}
	return nil
}

// RenewRun grants run grant.RunID as GrantRun does when the gateway holds no grant of it and knows of no end of it, as
// after its file of grants was lost; it keeps a grant it holds, and refuses a run whose grant ended.
func (g *Copies) RenewRun(_ context.Context, grant factory.RunGrant) error {
	if grant.RunID <= 0 {
		return fmt.Errorf("renew run %d: not a run's id", grant.RunID)
	}
	if err := g.checkGrantRepos(grant); err != nil {
		return fmt.Errorf("renew run %d: %w", grant.RunID, err)
	}
	if err := g.grants.renew(grant); err != nil {
		return fmt.Errorf("renew run %d: %w", grant.RunID, err)
	}
	return nil
}

// checkGrantRepos refuses a grant whose Repo, or with no Repo any of whose ReadRepos, is not an owner/repo name, and
// a grant with a Repo that also names ReadRepos.
func (g *Copies) checkGrantRepos(grant factory.RunGrant) error {
	if grant.Repo != "" {
		if len(grant.ReadRepos) > 0 {
			return errors.New("a grant of a repo names no repos to read")
		}
		_, err := g.copyPath(grant.Repo)
		return err
	}
	for _, repo := range grant.ReadRepos {
		if _, err := g.copyPath(repo); err != nil {
			return err
		}
	}
	return nil
}

// EndRun ends run runID's grant, so its key fetches and hands in nothing more; a run with none is left as it is.
func (g *Copies) EndRun(_ context.Context, runID int64) error {
	if err := g.grants.end(runID); err != nil {
		return fmt.Errorf("end run %d: %w", runID, err)
	}
	return nil
}

// EndAllRuns ends every run's grant the gateway holds but those of the runs keep, as EndRun does for each.
func (g *Copies) EndAllRuns(_ context.Context, keep []int64) error {
	if err := g.grants.endAll(keep); err != nil {
		return fmt.Errorf("end every run: %w", err)
	}
	return nil
}

// RunPlace is the prefix of the refs run runID may hand commits in to.
func RunPlace(runID int64) string {
	return "refs/runs/" + strconv.FormatInt(runID, 10) + "/"
}

// NoAccessError is GitHub refusing the key for a repo, or not having it.
type NoAccessError = factory.NoAccessError

// UnreachableError is GitHub not answering for a repo; the same call may be tried again.
type UnreachableError = factory.UnreachableError

// NotRunCommitError is a push refused before anything was sent because the commit is not the tip of a ref under the
// run's place.
type NotRunCommitError = factory.NotRunCommitError

// UnknownRepoError is a repo the gateway does not serve, as Config.URL names no place on GitHub for it.
type UnknownRepoError struct{ Repo string }

func (e *UnknownRepoError) Error() string {
	return fmt.Sprintf("the gateway does not serve %s", e.Repo)
}

// place is repo's place on GitHub, or an *UnknownRepoError.
func (g *Copies) place(repo string) (string, error) {
	if url := g.url(repo); url != "" {
		return url, nil
	}
	return "", &UnknownRepoError{Repo: repo}
}

// InvalidRepoError is a repo name that is not "owner/repo".
type InvalidRepoError struct{ Repo string }

func (e *InvalidRepoError) Error() string {
	return fmt.Sprintf("%q is not a repo name of the form owner/repo", e.Repo)
}

var (
	ownerName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	repoName  = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
)

func (g *Copies) copyPath(repo string) (string, error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok || !ownerName.MatchString(owner) || !repoName.MatchString(name) || name == "." || name == ".." {
		return "", &InvalidRepoError{Repo: repo}
	}
	return filepath.Join(g.dir, owner, name+".git"), nil
}

// lock serializes the calls that reach GitHub for one repo; the returned function unlocks.
func (g *Copies) lock(ctx context.Context, repo string) (func(), error) {
	g.mu.Lock()
	l, ok := g.locks[repo]
	if !ok {
		l = make(chan struct{}, 1)
		g.locks[repo] = l
	}
	g.mu.Unlock()
	select {
	case l <- struct{}{}:
		return func() { <-l }, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("wait for %s: %w", repo, ctx.Err())
	}
}

// hardening is set on every git call, and so on every program git starts: no hook, no credential helper, and every
// object from GitHub or a runner checked.
func (g *Copies) hardening() []string {
	return []string{
		"-c", "core.hooksPath=" + g.hooks,
		"-c", "credential.helper=",
		"-c", "transfer.fsckObjects=true",
		"-c", "fetch.fsckObjects=true",
		"-c", "receive.fsckObjects=true",
		"-c", "receive.maxInputSize=" + strconv.FormatInt(g.maxPushSize, 10),
		"-c", "receive.denyDeletes=true",
		"-c", "receive.advertisePushOptions=false",
		"-c", "uploadpack.hideRefs=refs/runs",
		"-c", "http.receivepack=true",
	}
}

// env is the git programs' environment: no setting from the system's or a user's git config, no prompt, and the
// key, when keyFor names a place on GitHub, as a setting for that address alone in the environment, so it is never
// written to a copy's config nor sent to any other address, a redirect's included.
func (g *Copies) env(ctx context.Context, keyFor string) ([]string, error) {
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if !strings.HasPrefix(name, "GIT_") && !slices.Contains(g.hiddenEnvs, name) {
			env = append(env, kv)
		}
	}
	env = append(env, "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	if keyFor == "" || g.token == nil {
		return env, nil
	}
	key, err := g.token.Token(ctx)
	if err != nil {
		return nil, &keyError{err: err}
	}
	if key != "" {
		basic := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + key))
		env = append(env, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http."+keyFor+".extraHeader",
			"GIT_CONFIG_VALUE_0=Authorization: Basic "+basic)
	}
	return env, nil
}

// keyError is the GitHub key not read, so git was not run.
type keyError struct{ err error }

func (e *keyError) Error() string { return "read the GitHub token: " + e.err.Error() }

func (e *keyError) Unwrap() error { return e.err }

// git runs git in dir with the key for the place keyFor, "" for none.
func (g *Copies) git(ctx context.Context, dir, keyFor string, args ...string) (string, error) {
	full := append(append([]string{"-C", dir}, g.hardening()...), args...)
	cmd := exec.CommandContext(ctx, g.gitPath, full...) //nolint:gosec // git with arguments the gateway builds, no shell
	process.KillGroupOnCancel(cmd)
	cmd.WaitDelay = process.DrainDelay
	env, err := g.env(ctx, keyFor)
	if err != nil {
		return "", err
	}
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("git %s: %w", args[0], err)
	}
	return string(out), nil
}

var noAccessSigns = []string{
	"could not read Username",
	"could not read Password",
	"Authentication failed",
	"returned error: 401",
	"returned error: 403",
	"returned error: 404",
	"not found",
	"does not appear to be a git repository",
}

var unreachableSigns = []string{
	"unable to access",
	"Could not resolve",
	"Failed to connect",
	"Couldn't connect",
	"Connection refused",
	"Connection reset",
	"timed out",
	"returned error: 5",
	"RPC failed",
	"early EOF",
	"remote end hung up",
}

func containsAny(out string, signs []string) bool {
	for _, s := range signs {
		if strings.Contains(out, s) {
			return true
		}
	}
	return false
}

// reachError is the typed error of a git call to GitHub that failed: no access, or GitHub not reached.
func reachError(ctx context.Context, repo, out string, err error) error {
	if ctx.Err() != nil {
		return fmt.Errorf("reach GitHub for %s: %w", repo, ctx.Err())
	}
	line := commandoutput.FirstLine(out, err)
	var noKey *keyError
	if errors.As(err, &noKey) || containsAny(out, noAccessSigns) {
		return &NoAccessError{Repo: repo, Output: line}
	}
	return &UnreachableError{Repo: repo, Output: line}
}

// Update brings repo's copy up to date with GitHub, making it when it is missing.
func (g *Copies) Update(ctx context.Context, repo string) error {
	return g.sync(ctx, repo, true)
}

// ensure makes repo's copy when it is missing, and otherwise leaves it as it is.
func (g *Copies) ensure(ctx context.Context, repo string) error {
	return g.sync(ctx, repo, false)
}

func (g *Copies) sync(ctx context.Context, repo string, fetch bool) error {
	path, err := g.copyPath(repo)
	if err != nil {
		return err
	}
	if _, err := g.place(repo); err != nil {
		return err
	}
	unlock, err := g.lock(ctx, repo)
	if err != nil {
		return err
	}
	defer unlock()
	if _, err := os.Stat(path); err == nil { //nolint:gosec // copyPath checked the owner and repo names, so path stays under the home folder
		if !fetch {
			return nil
		}
		return g.fetch(ctx, repo, path)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("copy of %s: %w", repo, err)
	}
	return g.makeCopy(ctx, repo, path)
}

// fetch brings GitHub's branches into the copy at path, and points its HEAD at the branch GitHub's HEAD points at, so a
// change of the default branch on GitHub reaches the runners.
func (g *Copies) fetch(ctx context.Context, repo, path string) error {
	place, err := g.place(repo)
	if err != nil {
		return err
	}
	type head struct {
		branch string
		err    error
	}
	// Read alongside the fetch, so a fetch, which every runner's fetch and clone waits on, takes no longer.
	heads := make(chan head, 1)
	go func() {
		branch, err := g.remoteHead(ctx, repo, path)
		heads <- head{branch, err}
	}()
	out, err := g.git(ctx, path, place, "fetch", "--quiet", "--prune", "--no-tags", place, "+refs/heads/*:refs/heads/*")
	h := <-heads
	if err != nil {
		return reachError(ctx, repo, out, err)
	}
	if h.err != nil {
		return h.err
	}
	want := "ref: refs/heads/" + h.branch + "\n"
	if data, err := os.ReadFile(filepath.Join(path, "HEAD")); err == nil && string(data) == want { //nolint:gosec // path is a copy under the home folder, or one being made there
		return nil
	}
	if out, err := g.git(ctx, path, "", "symbolic-ref", "HEAD", "refs/heads/"+h.branch); err != nil {
		return fmt.Errorf("point the copy of %s at %s: %s", repo, h.branch, commandoutput.FirstLine(out, err))
	}
	return nil
}

// makeCopy makes the copy aside and moves it in place only once it holds GitHub's branches, so a failed first fetch
// leaves no copy behind.
func (g *Copies) makeCopy(ctx context.Context, repo, path string) error {
	tmp, err := os.MkdirTemp(g.making, "copy-*")
	if err != nil {
		return fmt.Errorf("make the copy of %s: %w", repo, err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	if out, err := g.git(ctx, tmp, "", "init", "--quiet", "--bare"); err != nil {
		return fmt.Errorf("make the copy of %s: %s", repo, commandoutput.FirstLine(out, err))
	}
	if err := g.fetch(ctx, repo, tmp); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil { //nolint:gosec // copyPath checked the owner and repo names, so path stays under the home folder
		return fmt.Errorf("make the copy of %s: %w", repo, err)
	}
	if err := os.Rename(tmp, path); err != nil { //nolint:gosec // copyPath checked the owner and repo names, so path stays under the home folder
		return fmt.Errorf("make the copy of %s: %w", repo, err)
	}
	return nil
}

func (g *Copies) remoteHead(ctx context.Context, repo, path string) (string, error) {
	place, err := g.place(repo)
	if err != nil {
		return "", err
	}
	out, err := g.git(ctx, path, place, "ls-remote", "--symref", place, "HEAD")
	if err != nil {
		return "", reachError(ctx, repo, out, err)
	}
	for line := range strings.SplitSeq(out, "\n") {
		target, ok := strings.CutPrefix(line, "ref: refs/heads/")
		if !ok {
			continue
		}
		name, _, _ := strings.Cut(target, "\t")
		return name, nil
	}
	return "", fmt.Errorf("%s has no HEAD branch", repo)
}

// DefaultBranch is the name of the branch repo's HEAD on GitHub points at, read through the copy, which it makes
// first when it is missing.
func (g *Copies) DefaultBranch(ctx context.Context, repo string) (string, error) {
	if err := g.ensure(ctx, repo); err != nil {
		return "", err
	}
	path, err := g.copyPath(repo)
	if err != nil {
		return "", err
	}
	return g.remoteHead(ctx, repo, path)
}
