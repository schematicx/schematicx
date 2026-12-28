// Package gateway keeps the gateway's copies of the repos: bare copies of GitHub's repos that runners fetch from and
// hand their commits in to over git's HTTP protocol, each under its run's place, and the pushes of those commits to
// GitHub. It is the only place that holds the key to GitHub.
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
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/schematicx/schematicx/internal/commandoutput"
	"github.com/schematicx/schematicx/internal/process"
)

// DefaultMaxPushSize is the largest pack a runner may hand in when Config.MaxPushSize is not set.
const DefaultMaxPushSize = 256 << 20

// Config is what a Gateway is made from.
type Config struct {
	// Dir is the home of the copies, each at <Dir>/<owner>/<repo>.git.
	Dir string
	// URL names a repo's ("owner/repo") place on GitHub; tests point it at a local stand-in.
	URL func(repo string) string
	// Key is the key sent to GitHub; empty sends none.
	Key string
	// MaxPushSize is the largest pack a runner may hand in, in bytes; 0 is DefaultMaxPushSize.
	MaxPushSize int64
}

// Gateway keeps the copies of the repos and is the only one that reaches GitHub with the key.
type Gateway struct {
	dir         string
	url         func(repo string) string
	key         string
	maxPushSize int64
	secret      []byte
	gitPath     string
	hooks       string
	making      string

	mu    sync.Mutex
	locks map[string]chan struct{}
}

// New makes a Gateway, with its home folder and a new secret for the run keys it gives out.
func New(c Config) (*Gateway, error) {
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
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return nil, fmt.Errorf("new gateway: make the secret: %w", err)
	}
	limit := c.MaxPushSize
	if limit <= 0 {
		limit = DefaultMaxPushSize
	}
	return &Gateway{
		dir: dir, url: c.URL, key: c.Key, maxPushSize: limit, secret: secret, gitPath: gitPath,
		hooks: hooks, making: making, locks: map[string]chan struct{}{},
	}, nil
}

// RunKey is the key that lets run runID hand in commits under refs/runs/<runID>/, sent in RunKeyHeader.
func (g *Gateway) RunKey(runID int64) string {
	mac := hmac.New(sha256.New, g.secret)
	mac.Write([]byte(strconv.FormatInt(runID, 10)))
	return hex.EncodeToString(mac.Sum(nil))
}

func (g *Gateway) runKeyValid(runID int64, key string) bool {
	return runID > 0 && hmac.Equal([]byte(key), []byte(g.RunKey(runID)))
}

// RunPlace is the prefix of the refs run runID may hand commits in to.
func RunPlace(runID int64) string {
	return "refs/runs/" + strconv.FormatInt(runID, 10) + "/"
}

// NoAccessError is GitHub refusing the key for Repo, or not having Repo.
type NoAccessError struct {
	Repo   string
	Output string
}

func (e *NoAccessError) Error() string {
	return fmt.Sprintf("the key has no access to %s, or it does not exist: %s", e.Repo, e.Output)
}

// UnreachableError is GitHub not answering for Repo; the same call may be tried again.
type UnreachableError struct {
	Repo   string
	Output string
}

func (e *UnreachableError) Error() string {
	return fmt.Sprintf("GitHub cannot be reached for %s, try again: %s", e.Repo, e.Output)
}

// NotRunCommitError is a push refused before anything was sent because Commit is not the tip of a ref under the
// run's place.
type NotRunCommitError struct {
	RunID  int64
	Commit string
}

func (e *NotRunCommitError) Error() string {
	return fmt.Sprintf("%s was not handed in by run %d, so it is not pushed", e.Commit, e.RunID)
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

func (g *Gateway) copyPath(repo string) (string, error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok || !ownerName.MatchString(owner) || !repoName.MatchString(name) || name == "." || name == ".." {
		return "", &InvalidRepoError{Repo: repo}
	}
	return filepath.Join(g.dir, owner, name+".git"), nil
}

// lock serializes the calls that reach GitHub for one repo; the returned function unlocks.
func (g *Gateway) lock(ctx context.Context, repo string) (func(), error) {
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
func (g *Gateway) hardening() []string {
	return []string{
		"-c", "core.hooksPath=" + g.hooks,
		"-c", "credential.helper=",
		"-c", "transfer.fsckObjects=true",
		"-c", "fetch.fsckObjects=true",
		"-c", "receive.fsckObjects=true",
		"-c", "receive.maxInputSize=" + strconv.FormatInt(g.maxPushSize, 10),
		"-c", "receive.denyDeletes=true",
		"-c", "receive.advertisePushOptions=false",
		"-c", "http.receivepack=true",
	}
}

// env is the git programs' environment: no setting from the system's or a user's git config, no prompt, and the
// key, when asked for, as a setting in the environment so it is never written to a copy's config.
func (g *Gateway) env(withKey bool) []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			env = append(env, kv)
		}
	}
	env = append(env, "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	if withKey && g.key != "" {
		basic := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + g.key))
		env = append(env, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http.extraHeader",
			"GIT_CONFIG_VALUE_0=Authorization: Basic "+basic)
	}
	return env
}

func (g *Gateway) git(ctx context.Context, dir string, withKey bool, args ...string) (string, error) {
	full := append(append([]string{"-C", dir}, g.hardening()...), args...)
	cmd := exec.CommandContext(ctx, g.gitPath, full...) //nolint:gosec // git with arguments the gateway builds, no shell
	process.KillGroupOnCancel(cmd)
	cmd.WaitDelay = process.DrainDelay
	cmd.Env = g.env(withKey)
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
	if containsAny(out, noAccessSigns) {
		return &NoAccessError{Repo: repo, Output: line}
	}
	return &UnreachableError{Repo: repo, Output: line}
}

// Update brings repo's copy up to date with GitHub, making it when it is missing.
func (g *Gateway) Update(ctx context.Context, repo string) error {
	return g.sync(ctx, repo, true)
}

// ensure makes repo's copy when it is missing, and otherwise leaves it as it is.
func (g *Gateway) ensure(ctx context.Context, repo string) error {
	return g.sync(ctx, repo, false)
}

func (g *Gateway) sync(ctx context.Context, repo string, fetch bool) error {
	path, err := g.copyPath(repo)
	if err != nil {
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

func (g *Gateway) fetch(ctx context.Context, repo, path string) error {
	out, err := g.git(ctx, path, true, "fetch", "--quiet", "--prune", "--no-tags", g.url(repo), "+refs/heads/*:refs/heads/*")
	if err != nil {
		return reachError(ctx, repo, out, err)
	}
	return nil
}

// makeCopy makes the copy aside and moves it in place only once it holds GitHub's branches, so a failed first fetch
// leaves no copy behind.
func (g *Gateway) makeCopy(ctx context.Context, repo, path string) error {
	tmp, err := os.MkdirTemp(g.making, "copy-*")
	if err != nil {
		return fmt.Errorf("make the copy of %s: %w", repo, err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	if out, err := g.git(ctx, tmp, false, "init", "--quiet", "--bare"); err != nil {
		return fmt.Errorf("make the copy of %s: %s", repo, commandoutput.FirstLine(out, err))
	}
	if err := g.fetch(ctx, repo, tmp); err != nil {
		return err
	}
	branch, err := g.remoteHead(ctx, repo, tmp)
	if err != nil {
		return err
	}
	if out, err := g.git(ctx, tmp, false, "symbolic-ref", "HEAD", "refs/heads/"+branch); err != nil {
		return fmt.Errorf("make the copy of %s: set HEAD: %s", repo, commandoutput.FirstLine(out, err))
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil { //nolint:gosec // copyPath checked the owner and repo names, so path stays under the home folder
		return fmt.Errorf("make the copy of %s: %w", repo, err)
	}
	if err := os.Rename(tmp, path); err != nil { //nolint:gosec // copyPath checked the owner and repo names, so path stays under the home folder
		return fmt.Errorf("make the copy of %s: %w", repo, err)
	}
	return nil
}

func (g *Gateway) remoteHead(ctx context.Context, repo, path string) (string, error) {
	out, err := g.git(ctx, path, true, "ls-remote", "--symref", g.url(repo), "HEAD")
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
func (g *Gateway) DefaultBranch(ctx context.Context, repo string) (string, error) {
	if err := g.ensure(ctx, repo); err != nil {
		return "", err
	}
	path, err := g.copyPath(repo)
	if err != nil {
		return "", err
	}
	return g.remoteHead(ctx, repo, path)
}
