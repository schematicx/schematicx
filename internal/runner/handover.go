package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/schematicx/schematicx/internal/agentcli"
	"github.com/schematicx/schematicx/internal/commandoutput"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/process"
	"github.com/schematicx/schematicx/internal/worktree"
)

// HandOverRequest names a commit of a run's checkout to hand to origin as refs/runs/<RunID>/<Branch>.
type HandOverRequest struct {
	Repo, Ref string
	// SpawnRunID is the spawned run whose checkout the push runs in, or 0 for the work item's own worktree.
	SpawnRunID int64
	RunID      int64
	// Branch is the work item's branch, or a spawn's, that the commit is handed over for.
	Branch string
	// Commit is the full or abbreviated hex name of the commit handed over.
	Commit string
	// Authorization is the run's key for origin, the value of the Authorization header git sends.
	Authorization string
}

// HandedOver is a hand-over's answer: the ref origin took, or, when the pre-push hook failed or origin refused the
// push, Refused with git's output and nothing handed over.
type HandedOver struct {
	Ref     string
	Refused bool
	Output  string
}

// isCommitName reports whether s is a full or abbreviated hex object name and nothing else.
func isCommitName(s string) bool {
	return len(s) >= 4 && len(s) <= 64 && strings.Trim(s, "0123456789abcdef") == ""
}

// HandOver runs the repo's pre-push hook, which the clone's settings name, once in the run's checkout, with neither the
// key nor HiddenEnvs in its environment; when it passes, it pushes req's commit from there to its clone's origin as
// refs/runs/<RunID>/<Branch>, with the key given to that git alone, through its environment, and written nowhere. The
// push may move the run's own ref to a commit that does not descend from it, as after a rebase. A gateway answering
// 503 is a *factory.UnreachableError and 502 a *factory.NoAccessError; any other error is that of a request that could
// not be tried.
func (f *Folders) HandOver(ctx context.Context, req HandOverRequest) (HandedOver, error) {
	clone, ok := f.ClonePath(req.Repo)
	if !ok {
		return HandedOver{}, fmt.Errorf("hand over %s: %w %s", req.Ref, ErrNoClone, req.Repo)
	}
	if !strings.HasPrefix(req.Branch, factory.BranchPrefix(req.Ref)) {
		return HandedOver{}, fmt.Errorf("hand over %s: %q is no branch of the work item", req.Ref, req.Branch)
	}
	// A name such as +<commit> would let the commit move a ref of another place.
	if !isCommitName(req.Commit) {
		return HandedOver{}, fmt.Errorf("hand over %s: %q is no commit name", req.Ref, req.Commit)
	}
	if req.RunID <= 0 {
		return HandedOver{}, fmt.Errorf("hand over %s: run %d is no run", req.Ref, req.RunID)
	}
	dir := f.Path(req.Ref, req.SpawnRunID)
	if !f.Exists(req.Ref, req.SpawnRunID) {
		return HandedOver{}, fmt.Errorf("hand over %s: the run's checkout %s is not there", req.Ref, dir)
	}
	c, _ := f.config(req.Repo)
	if err := refresh(ctx, clone, cloneSettings(ctx, c, clone)); err != nil {
		return HandedOver{}, fmt.Errorf("hand over %s: %w", req.Ref, err)
	}
	ref := fmt.Sprintf("refs/runs/%d/%s", req.RunID, req.Branch)
	if out, err := worktree.Git(ctx, dir, "check-ref-format", ref); err != nil {
		return HandedOver{}, fmt.Errorf("hand over %s: %q is no ref name: %s", req.Ref, ref, strings.TrimSpace(out))
	}
	env := agentcli.WithoutEnv(os.Environ(), f.HiddenEnvs...)
	refspec := "+" + req.Commit + ":" + ref
	out, err := gitWithEnv(ctx, dir, keyEnv(env, req.Authorization), "-c", "core.abbrev=no", "push", "--dry-run",
		"--porcelain", "--no-verify", "origin", refspec)
	if err != nil {
		return pushFailed(ctx, req, out, err)
	}
	tip, err := previousTip(out, ref)
	if err != nil {
		return HandedOver{}, fmt.Errorf("hand over %s: %w", req.Ref, err)
	}
	out, err = f.runPrePush(ctx, dir, req.Commit, ref, tip, keyEnv(env, ""))
	if err != nil {
		var exitErr *exec.ExitError
		if ctx.Err() != nil || !errors.As(err, &exitErr) {
			return HandedOver{}, fmt.Errorf("hand over %s: run the pre-push hook: %w", req.Ref, errors.Join(err,
				context.Cause(ctx)))
		}
		return HandedOver{Refused: true, Output: strings.TrimSpace(out)}, nil
	}
	// The hook ran above, without the key, so the git that holds the key runs none.
	out, err = gitWithEnv(ctx, dir, keyEnv(env, req.Authorization), "push", "--no-verify", "origin", refspec)
	if err != nil {
		return pushFailed(ctx, req, out, err)
	}
	return HandedOver{Ref: ref}, nil
}

// pushFailed is the answer to a git push to the gateway that failed with out: the gateway's 503 is GitHub not
// reachable, its 502 a key with no access to the repo, and any other refusal git's output.
func pushFailed(ctx context.Context, req HandOverRequest, out string, err error) (HandedOver, error) {
	if ctx.Err() != nil {
		return HandedOver{}, fmt.Errorf("hand over %s: %w", req.Ref, context.Cause(ctx))
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return HandedOver{}, fmt.Errorf("hand over %s: %w", req.Ref, err)
	}
	switch {
	case strings.Contains(out, "returned error: 503"):
		return HandedOver{}, fmt.Errorf("hand over %s: %w", req.Ref,
			&factory.UnreachableError{Repo: req.Repo, Output: commandoutput.FirstLine(out, err)})
	case strings.Contains(out, "returned error: 502"):
		return HandedOver{}, fmt.Errorf("hand over %s: %w", req.Ref,
			&factory.NoAccessError{Repo: req.Repo, Output: commandoutput.FirstLine(out, err)})
	}
	return HandedOver{Refused: true, Output: strings.TrimSpace(out)}, nil
}

// remoteTip is where origin's ref is before a push: at Old, "" when the ref is new, or UpToDate when it already is at
// the pushed commit.
type remoteTip struct {
	Old      string
	UpToDate bool
}

// previousTip reads where origin's ref is from a porcelain dry-run push of it with full object names.
func previousTip(porcelain, ref string) (remoteTip, error) {
	for line := range strings.SplitSeq(porcelain, "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) != 3 || !strings.HasSuffix(fields[1], ":"+ref) {
			continue
		}
		switch fields[0] {
		case "*":
			return remoteTip{}, nil
		case "=":
			return remoteTip{UpToDate: true}, nil
		case " ", "+":
			old, _, ok := strings.Cut(fields[2], "..")
			if ok && isCommitName(old) {
				return remoteTip{Old: old}, nil
			}
		}
		return remoteTip{}, fmt.Errorf("read origin's %s from %q", ref, line)
	}
	return remoteTip{}, fmt.Errorf("read origin's %s: the dry run named no such ref: %s", ref, strings.TrimSpace(porcelain))
}

// runPrePush runs the pre-push hook in dir, if there is one, with the arguments and input git push gives it for a push
// of commit to origin's ref, which is at tip: no input line when the ref is up to date, as git gives none for it.
func (f *Folders) runPrePush(ctx context.Context, dir, commit, ref string, tip remoteTip, env []string) (string, error) {
	url, err := worktree.Git(ctx, dir, "remote", "get-url", "--push", "origin")
	if err != nil {
		return "", fmt.Errorf("read origin's URL: %s", commandoutput.FirstLine(url, err))
	}
	full, err := worktree.Git(ctx, dir, "rev-parse", "--verify", "--quiet", commit+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("%s is no commit of the checkout", commit)
	}
	input, err := os.CreateTemp("", "pre-push-*")
	if err != nil {
		return "", fmt.Errorf("write the pre-push hook's input: %w", err)
	}
	defer func() { _ = os.Remove(input.Name()) }()
	if !tip.UpToDate {
		object := strings.TrimSpace(full)
		old := tip.Old
		if old == "" {
			old = strings.Repeat("0", len(object))
		}
		_, err = fmt.Fprintf(input, "%s %s %s %s\n", commit, object, ref, old)
	}
	if closeErr := input.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", fmt.Errorf("write the pre-push hook's input: %w", err)
	}
	return gitWithEnv(ctx, dir, env, "hook", "run", "--ignore-missing", "--to-stdin="+input.Name(), "pre-push", "--",
		"origin", strings.TrimSpace(url))
}

// gitWithEnv runs git in dir with env as its whole environment, killing its process group when ctx ends.
func gitWithEnv(ctx context.Context, dir string, env []string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...) //nolint:gosec // git with arguments the program builds, no shell
	cmd.Env = env
	process.KillGroupOnCancel(cmd)
	cmd.WaitDelay = process.DrainDelay
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// Pushed records in req.Repo's clone that origin's req.Branch is at commit, as a push of it from the clone would, so
// the commits up to it no longer count as unpushed. Commit must be in the clone, as a handed-over one is.
func (f *Folders) Pushed(ctx context.Context, req PushRequest, commit string) error {
	clone, ok := f.ClonePath(req.Repo)
	if !ok {
		return fmt.Errorf("record the push of %s: %w %s", req.Ref, ErrNoClone, req.Repo)
	}
	if !factory.IsWorkItemBranch(req.Branch, req.Ref) {
		return fmt.Errorf("record the push of %s: %q is not the work item's branch", req.Ref, req.Branch)
	}
	if !isCommitName(commit) {
		return fmt.Errorf("record the push of %s: %q is no commit name", req.Ref, commit)
	}
	unlock, err := worktree.LockClone(ctx, clone)
	if err != nil {
		return fmt.Errorf("record the push of %s: %w", req.Ref, err)
	}
	defer unlock()
	if out, err := worktree.Git(ctx, clone, "update-ref", "refs/remotes/origin/"+req.Branch, commit); err != nil {
		return fmt.Errorf("record the push of %s: %s", req.Ref, commandoutput.FirstLine(out, err))
	}
	return nil
}

// keyEnv is env with git's settings from the environment replaced by an Authorization header of key, when it is set;
// git reads GIT_CONFIG_COUNT's settings as if they were given with -c, so the key is in no file.
func keyEnv(env []string, key string) []string {
	kept := make([]string, 0, len(env)+4)
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if name == "GIT_CONFIG_COUNT" || strings.HasPrefix(name, "GIT_CONFIG_KEY_") ||
			strings.HasPrefix(name, "GIT_CONFIG_VALUE_") {
			continue
		}
		kept = append(kept, kv)
	}
	kept = append(kept, "GIT_TERMINAL_PROMPT=0")
	if key == "" {
		return kept
	}
	return append(kept, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http.extraHeader",
		"GIT_CONFIG_VALUE_0=Authorization: "+key)
}
