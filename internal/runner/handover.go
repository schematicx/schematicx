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

// HandOver pushes req's commit, never forced, from the run's checkout to its clone's origin as
// refs/runs/<RunID>/<Branch>, so the repo's pre-push hook the clone's settings name runs there once. The key is given
// to that git alone, through its environment, and is written nowhere; neither it nor the hook gets HiddenEnvs. Its error is that of a request that could not
// be tried.
func (f *Folders) HandOver(ctx context.Context, req HandOverRequest) (HandedOver, error) {
	clone, ok := f.ClonePath(req.Repo)
	if !ok {
		return HandedOver{}, fmt.Errorf("hand over %s: %w %s", req.Ref, ErrNoClone, req.Repo)
	}
	if !strings.HasPrefix(req.Branch, factory.BranchPrefix(req.Ref)) {
		return HandedOver{}, fmt.Errorf("hand over %s: %q is no branch of the work item", req.Ref, req.Branch)
	}
	// A name such as +<commit> would make the push a forced one.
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
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "push", "origin", req.Commit+":"+ref) //nolint:gosec // git with arguments the program builds, no shell
	cmd.Env = keyEnv(agentcli.WithoutEnv(os.Environ(), f.HiddenEnvs...), req.Authorization)
	process.KillGroupOnCancel(cmd)
	cmd.WaitDelay = process.DrainDelay
	out, err := cmd.CombinedOutput()
	if err != nil {
		if ctx.Err() != nil {
			return HandedOver{}, fmt.Errorf("hand over %s: %w", req.Ref, context.Cause(ctx))
		}
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			return HandedOver{}, fmt.Errorf("hand over %s: %w", req.Ref, err)
		}
		return HandedOver{Refused: true, Output: strings.TrimSpace(string(out))}, nil
	}
	return HandedOver{Ref: ref}, nil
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
