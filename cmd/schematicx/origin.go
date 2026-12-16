package main

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// errNotGitHub never carries the URL itself, which may hold credentials.
var errNotGitHub = errors.New("origin is not a GitHub repository URL")

// originGitHub returns the owner/repo of the GitHub repository that the clone at repo has as its origin.
func originGitHub(ctx context.Context, repo string) (string, error) {
	out, err := exec.CommandContext(ctx, "git", "-C", repo, "remote", "get-url", "origin").Output()
	if err != nil {
		return "", fmt.Errorf("read origin of %s: %w", repo, err)
	}
	return parseGitHubURL(strings.TrimSpace(string(out)))
}

func parseGitHubURL(url string) (string, error) {
	var rest string
	found := false
	for _, prefix := range []string{"https://github.com/", "git@github.com:", "ssh://git@github.com/"} {
		if after, ok := strings.CutPrefix(url, prefix); ok {
			rest, found = after, true
			break
		}
	}
	if !found {
		return "", errNotGitHub
	}
	slug := strings.TrimSuffix(strings.TrimSuffix(rest, "/"), ".git")
	if !githubSlug.MatchString(slug) {
		return "", errNotGitHub
	}
	return slug, nil
}
