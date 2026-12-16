package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/schematicx/schematicx/internal/config"
)

func TestParseGitHubURL_ReadsOwnerAndRepoFromGitHubURLs(t *testing.T) {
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
			got, err := parseGitHubURL(c.url)

			// Then it gives owner/repo
			if err != nil || got != c.want {
				t.Errorf("parseGitHubURL(%q) = %q, %v; want %q", c.url, got, err, c.want)
			}
		})
	}
}

func TestParseGitHubURL_RefusesURLsThatAreNotGitHubRepositories(t *testing.T) {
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
			got, err := parseGitHubURL(url)

			// Then it is refused
			if err == nil {
				t.Errorf("parseGitHubURL(%q) = %q; want an error", url, got)
			}
		})
	}
}

func TestInit_ReadsGitHubFromTheCloneOrigin(t *testing.T) {
	// Given a clone whose origin is a GitHub SSH URL
	home := t.TempDir()
	repo := cloneWithOrigin(t, "git@github.com:acme/widgets.git")

	// When running init without --github
	code, _, stderr := runCommand("init", "--home", home, "--repo", repo, "--yes")

	// Then the config names acme/widgets
	if code != 0 {
		t.Fatalf("init = %d, stderr %q; want 0", code, stderr)
	}
	if got := configGitHub(t, home); got != "acme/widgets" {
		t.Errorf("github = %q, want acme/widgets", got)
	}
}

func TestInit_FailsAskingForGitHubWhenTheOriginIsNotGitHub(t *testing.T) {
	// Given a clone whose origin is on GitLab
	home := t.TempDir()
	repo := cloneWithOrigin(t, "https://gitlab.com/acme/widgets.git")

	// When running init without --github
	code, _, stderr := runCommand("init", "--home", home, "--repo", repo, "--yes")

	// Then it exits 2 naming --github and writes no config.yaml
	if code != 2 || !strings.Contains(stderr, "--github") {
		t.Errorf("init = %d, stderr %q; want 2 naming --github", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(home, "config.yaml")); !os.IsNotExist(err) {
		t.Errorf("config.yaml exists: %v", err)
	}
}

func TestInit_DoesNotPrintAnOriginItCannotRead(t *testing.T) {
	// Given a clone whose origin URL carries a password
	home := t.TempDir()
	repo := cloneWithOrigin(t, "https://user:SECRET@github.com/acme/widgets.git")

	// When running init without --github
	code, stdout, stderr := runCommand("init", "--home", home, "--repo", repo, "--yes")

	// Then it exits 2 and the password appears in neither output
	if code != 2 {
		t.Errorf("init = %d, want 2", code)
	}
	if strings.Contains(stderr, "SECRET") || strings.Contains(stdout, "SECRET") {
		t.Errorf("output names the origin's password: stdout %q, stderr %q", stdout, stderr)
	}
}

func TestInit_GitHubFlagWinsOverTheOrigin(t *testing.T) {
	// Given a clone whose origin is a GitHub repository
	home := t.TempDir()
	repo := cloneWithOrigin(t, "git@github.com:acme/widgets.git")

	// When running init with --github naming another repository
	code, _, stderr := runCommand("init", "--home", home, "--repo", repo, "--github", "other/repo", "--yes")

	// Then the config names the flag's repository
	if code != 0 {
		t.Fatalf("init = %d, stderr %q; want 0", code, stderr)
	}
	if got := configGitHub(t, home); got != "other/repo" {
		t.Errorf("github = %q, want other/repo", got)
	}
}

func cloneWithOrigin(t *testing.T, origin string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "--quiet"}, {"remote", "add", "origin", origin}} {
		cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

func configGitHub(t *testing.T, home string) string {
	t.Helper()
	c, err := config.Load(filepath.Join(home, "config.yaml"))
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if len(c.Repos) != 1 {
		t.Fatalf("repos = %v, want one", c.Repos)
	}
	return c.Repos[0].GitHub
}
