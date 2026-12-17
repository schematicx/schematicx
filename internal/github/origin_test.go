package github_test

import (
	"testing"

	"github.com/schematicx/schematicx/internal/github"
)

func TestParseURL_ReadsOwnerAndRepoFromGitHubURLs(t *testing.T) {
	cases := map[string]struct{ url, want string }{
		"https":            {"https://github.com/acme/widgets", "acme/widgets"},
		"https with .git":  {"https://github.com/acme/widgets.git", "acme/widgets"},
		"scp-like":         {"git@github.com:acme/widgets", "acme/widgets"},
		"scp-like .git":    {"git@github.com:acme/widgets.git", "acme/widgets"},
		"ssh":              {"ssh://git@github.com/acme/widgets", "acme/widgets"},
		"ssh with .git":    {"ssh://git@github.com/acme/widgets.git", "acme/widgets"},
		"trailing slash":   {"https://github.com/acme/widgets/", "acme/widgets"},
		"dots in the name": {"https://github.com/acme/widgets.js.git", "acme/widgets.js"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			// Given a GitHub remote URL

			// When parsing it
			got, err := github.ParseURL(c.url)

			// Then it gives owner/repo
			if err != nil || got != c.want {
				t.Errorf("github.ParseURL(%q) = %q, %v; want %q", c.url, got, err, c.want)
			}
		})
	}
}

func TestParseURL_RefusesURLsThatAreNotGitHubRepositories(t *testing.T) {
	cases := map[string]string{
		"gitlab":        "https://gitlab.com/acme/widgets.git",
		"gitlab ssh":    "git@gitlab.com:acme/widgets.git",
		"no repo":       "https://github.com/acme",
		"too deep":      "https://github.com/acme/widgets/extra",
		"local path":    "/srv/git/widgets.git",
		"github lookup": "https://github.com.evil.example/acme/widgets",
	}
	for name, url := range cases {
		t.Run(name, func(t *testing.T) {
			// Given a URL that does not name a GitHub repository

			// When parsing it
			got, err := github.ParseURL(url)

			// Then it is refused
			if err == nil {
				t.Errorf("github.ParseURL(%q) = %q; want an error", url, got)
			}
		})
	}
}
