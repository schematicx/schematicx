package main

import (
	"context"
	"fmt"
	"os/exec"
	"strings"

	"github.com/schematicx/schematicx/internal/github"
)

// originGitHub returns the owner/repo of the GitHub repository that the clone at repo has as its origin.
func originGitHub(ctx context.Context, repo string) (string, error) {
	out, err := exec.CommandContext(ctx, "git", "-C", repo, "remote", "get-url", "origin").Output() //nolint:gosec // git with the operator's repo path as one argument, no shell
	if err != nil {
		return "", fmt.Errorf("read origin of %s: %w", repo, err)
	}
	return github.ParseURL(strings.TrimSpace(string(out)))
}
