package main

import (
	"context"
	"fmt"
	"os/exec"
	"strings"

	"github.com/schematicx/schematicx/internal/config"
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

// originURL is the URL of the origin of repo's configured clone, read and never changed, so the runner's clone fetches
// from where the configured clone does; with none readable it is repo's GitHub URL.
func originURL(ctx context.Context, repo config.Repo) string {
	out, err := exec.CommandContext(ctx, "git", "-C", repo.Path, "remote", "get-url", "origin").Output() //nolint:gosec // git with the operator's repo path as one argument, no shell
	if url := strings.TrimSpace(string(out)); err == nil && url != "" {
		return url
	}
	return "https://github.com/" + repo.GitHub + ".git"
}
