package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

var claudeCheckTimeout = 10 * time.Second

// claudeStatus runs `claude -p ok` with --tools, which every station turn passes, and returns one line saying whether
// claude is ready or what the user should do.
func claudeStatus(ctx context.Context) string {
	path, err := exec.LookPath("claude")
	if err != nil {
		return "claude is not on PATH: install Claude Code and put `claude` on PATH"
	}
	ctx, cancel := context.WithTimeout(ctx, claudeCheckTimeout)
	defer cancel()
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, path, "-p", "ok", "--tools", "Read,Grep,Glob") //nolint:gosec // claude is the binary found on PATH, run with fixed arguments and no shell
	cmd.Stderr = &stderr
	// A grandchild holding stderr open must not keep Wait blocked past the timeout.
	cmd.WaitDelay = time.Second
	err = cmd.Run()
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return fmt.Sprintf("claude timed out after %v: run `claude` once and sign in", claudeCheckTimeout)
	case err != nil && strings.Contains(stderr.String(), "unknown option") && strings.Contains(stderr.String(), "--tools"):
		return "claude is too old, it has no --tools option: run `claude update`"
	case err != nil:
		detail := firstLine(stderr.String())
		if detail == "" {
			detail = err.Error()
		}
		return fmt.Sprintf("claude failed: run `claude` once and sign in (%s)", detail)
	default:
		return "claude is ready"
	}
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(line)
}
