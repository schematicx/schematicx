// Package worktree runs git in a clone and finds the branches in it.
package worktree

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/agentcli"
	"github.com/schematicx/schematicx/internal/process"
)

type hiddenEnvKey struct{}

// hiddenEnv are the variables ctx hides from git.
type hiddenEnv struct{ HiddenEnvs []string }

// WithoutEnv is ctx under which Git and GitStdout start git, and so every hook git runs, without the environment
// variables names, as well as any ctx already hides.
func WithoutEnv(ctx context.Context, names ...string) context.Context {
	hidden, _ := ctx.Value(hiddenEnvKey{}).(hiddenEnv)
	return context.WithValue(ctx, hiddenEnvKey{}, hiddenEnv{HiddenEnvs: append(slices.Clip(hidden.HiddenEnvs), names...)})
}

// env is git's environment under ctx: nil, the program's own, unless WithoutEnv hides some of it.
func env(ctx context.Context) []string {
	hidden, _ := ctx.Value(hiddenEnvKey{}).(hiddenEnv)
	if len(hidden.HiddenEnvs) == 0 {
		return nil
	}
	return agentcli.WithoutEnv(os.Environ(), hidden.HiddenEnvs...)
}

// Command is git with args in dir, in its own process group killed whole when ctx ends, with the environment ctx
// leaves it, as WithoutEnv says.
func Command(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...) //nolint:gosec // git with arguments the program builds, no shell
	cmd.Env = env(ctx)
	process.KillGroupOnCancel(cmd)
	cmd.WaitDelay = process.DrainDelay
	return cmd
}

// Git runs git in dir in its own process group, killed whole when ctx ends, so a hanging hook and its children go too.
func Git(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := Command(ctx, dir, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return string(out), nil
}

// GitStdout runs git in dir like Git, within limit, and returns its standard output alone, so a warning on standard
// error never reads as part of a diff or log.
func GitStdout(ctx context.Context, dir string, limit time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cmd := Command(ctx, dir, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}
