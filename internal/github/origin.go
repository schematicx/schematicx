package github

import (
	"errors"
	"regexp"
	"strings"
)

// ErrNotGitHub is answered for a URL that does not name a GitHub repository; it never carries the URL itself, which
// may hold credentials.
var ErrNotGitHub = errors.New("origin is not a GitHub repository URL")

var slug = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9._-]+$`)

// IsSlug tells whether s names a GitHub repository as owner/repo.
func IsSlug(s string) bool {
	return slug.MatchString(s)
}

// ParseURL returns the owner/repo of a GitHub remote URL (https, scp-like or ssh), or ErrNotGitHub.
func ParseURL(url string) (string, error) {
	var rest string
	found := false
	for _, prefix := range []string{"https://github.com/", "git@github.com:", "ssh://git@github.com/"} {
		if after, ok := strings.CutPrefix(url, prefix); ok {
			rest, found = after, true
			break
		}
	}
	if !found {
		return "", ErrNotGitHub
	}
	s := strings.TrimSuffix(strings.TrimSuffix(rest, "/"), ".git")
	if !IsSlug(s) {
		return "", ErrNotGitHub
	}
	return s, nil
}
