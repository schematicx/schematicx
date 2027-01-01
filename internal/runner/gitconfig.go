package runner

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/schematicx/schematicx/internal/agentcli"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/worktree"
)

// systemConfig writes the file in home that an agent's git reads as its system settings, and gives its path:
// factory.CommitName and factory.CommitEmail, then the system settings git reads in dir under env. Git ranks system
// settings lowest, so an identity set anywhere else wins, also one a program sets later in a repo of its own;
// GIT_AUTHOR_NAME and its kin would not. It is not in the run's TMPDIR, which starts empty and which an agent may empty.
// Turns whose system settings are in different files get files of their own, as they can run at the same time.
func systemConfig(ctx context.Context, env []string, home, dir string, log *slog.Logger) (string, error) {
	system := systemConfigPath(ctx, env, dir, log)
	content := "[user]\n\tname = " + factory.CommitName + "\n\temail = " + factory.CommitEmail + "\n"
	//nolint:gosec // the file git itself reads its system settings from
	if old, err := os.ReadFile(system); err == nil && strings.HasPrefix(string(old), content) {
		return system, nil // it has the fallback already, as when an agent started this runner
	}
	sum := sha256.Sum256([]byte(system))
	path := filepath.Join(home, fmt.Sprintf("agents-%x.gitconfig", sum[:8]))
	if system != "" {
		content += "[include]\n\tpath = \"" + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(system) + "\"\n"
	}
	if old, err := os.ReadFile(path); err == nil && string(old) == content { //nolint:gosec // a fixed name in the runner's own home
		return path, nil
	}
	// A rename, as the git of another turn may be reading the file.
	file, err := os.CreateTemp(home, ".agents.gitconfig-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.Remove(file.Name()) }()
	_, err = file.WriteString(content)
	if err := errors.Join(err, file.Close()); err != nil {
		return "", err
	}
	return path, os.Rename(file.Name(), path)
}

// systemConfigPath is the file git reads its system settings from in dir, the folder a turn starts in, under env, ""
// when env tells it to read none or git can't say.
func systemConfigPath(ctx context.Context, env []string, dir string, log *slog.Logger) string {
	if gitTrue(envValue(env, "GIT_CONFIG_NOSYSTEM")) {
		return ""
	}
	if path := envValue(env, "GIT_CONFIG_SYSTEM"); path != "" {
		if !filepath.IsAbs(path) {
			return filepath.Join(dir, path) // git takes it from the worktree, but an include's path from the including file
		}
		return path
	}
	// Older versions of git have no `git var GIT_CONFIG_SYSTEM`; an editor that prints its argument works on every version.
	cmd := worktree.Command(ctx, dir, "config", "--system", "--edit")
	cmd.Env = append(agentcli.WithoutEnv(env, "GIT_EDITOR"), "GIT_EDITOR=echo")
	out, err := cmd.Output()
	if err != nil {
		log.Warn("find git's system settings; the agent runs without them", "err", err)
		return ""
	}
	return strings.TrimSpace(string(out))
}

func envValue(env []string, name string) string {
	for _, kv := range slices.Backward(env) {
		if value, ok := strings.CutPrefix(kv, name+"="); ok {
			return value
		}
	}
	return ""
}

// gitTrue reports whether git reads value, of a variable that is on or off, as on.
func gitTrue(value string) bool {
	return !slices.Contains([]string{"", "0", "false", "no", "off"}, strings.ToLower(value))
}
