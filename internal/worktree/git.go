// Package worktree runs git in a clone and names and finds the branches of its work items.
package worktree

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/process"
)

// Git runs git in dir in its own process group, killed whole when ctx ends, so a hanging hook and its children go too.
func Git(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...) //nolint:gosec // git with arguments the program builds, no shell
	process.KillGroupOnCancel(cmd)
	cmd.WaitDelay = process.DrainDelay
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
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...) //nolint:gosec // git with arguments the program builds, no shell
	process.KillGroupOnCancel(cmd)
	cmd.WaitDelay = process.DrainDelay
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}

// FirstLine is the first non-blank line of a command's output, or err's own text when the output has none.
func FirstLine(output string, err error) string {
	line, _, _ := strings.Cut(strings.TrimSpace(output), "\n")
	if line = strings.TrimSpace(line); line != "" {
		return line
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.String()
	}
	return err.Error()
}
