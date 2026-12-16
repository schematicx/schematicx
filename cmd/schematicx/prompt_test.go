package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/config"
)

func TestInit_AsksEachQuestionAndWritesTheAnswersToTheConfig(t *testing.T) {
	// Given a clone, a definition folder and answers to every question
	home := t.TempDir()
	repo, defDir := t.TempDir(), t.TempDir()
	input := repo + "\nacme/widgets\nn\n" + defDir + "\n"

	// When running init with only --home
	code, stdout, stderr := runCommandWithInput(input, "init", "--home", home)

	// Then config.yaml holds the answers and stdout shows each question
	if code != 0 {
		t.Fatalf("init = %d, stderr %q; want 0", code, stderr)
	}
	got, err := config.Load(filepath.Join(home, "config.yaml"))
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if diff := cmp.Diff([]config.Repo{{Path: repo, GitHub: "acme/widgets"}}, got.Repos); diff != "" {
		t.Errorf("repos (-want +got):\n%s", diff)
	}
	if got.Definition != defDir {
		t.Errorf("definition = %q, want %q", got.Definition, defDir)
	}
	for _, q := range []string{repoQuestion, githubQuestion, exampleQuestion, definitionQuestion} {
		if !strings.Contains(stdout, q) {
			t.Errorf("stdout %q does not ask %q", stdout, q)
		}
	}
}

func TestInit_EmptyAnswersTakeTheDefaults(t *testing.T) {
	// Given the working directory is a clone whose origin is on GitHub
	home := t.TempDir()
	repo := cloneWithOrigin(t, "https://github.com/acme/widgets.git")
	t.Chdir(repo)

	// When running init with only --home and an empty line for every question
	code, stdout, stderr := runCommandWithInput("\n\n\n", "init", "--home", home)

	// Then the config names the working directory and the origin's repository, and the example is copied
	if code != 0 {
		t.Fatalf("init = %d, stderr %q; want 0", code, stderr)
	}
	got, err := config.Load(filepath.Join(home, "config.yaml"))
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if diff := cmp.Diff([]config.Repo{{Path: repo, GitHub: "acme/widgets"}}, got.Repos); diff != "" {
		t.Errorf("repos (-want +got):\n%s", diff)
	}
	if !strings.Contains(stdout, "["+repo+"]") || !strings.Contains(stdout, "[acme/widgets]") {
		t.Errorf("stdout %q does not show the defaults in brackets", stdout)
	}
	if _, err := os.Stat(filepath.Join(home, "definition", "factories")); err != nil {
		t.Errorf("example not copied: %v", err)
	}
}

func TestInit_FailsNamingTheGitHubQuestionWhenStdinEndsWithoutAnOrigin(t *testing.T) {
	// Given a clone with no origin
	home := t.TempDir()
	repo := t.TempDir()

	// When running init without --github and with empty stdin
	code, _, stderr := runCommandWithInput("", "init", "--home", home, "--repo", repo)

	// Then it exits 1 naming the GitHub question and writes no config.yaml
	if code != 1 || !strings.Contains(stderr, githubQuestion) {
		t.Errorf("init = %d, stderr %q; want 1 naming %q", code, stderr, githubQuestion)
	}
	if _, err := os.Stat(filepath.Join(home, "config.yaml")); !os.IsNotExist(err) {
		t.Errorf("config.yaml exists: %v", err)
	}
}

func TestInit_DoesNotAskTheGitHubQuestionWhenTheFlagGivesIt(t *testing.T) {
	// Given --github and answers for the other questions
	home := t.TempDir()
	repo := t.TempDir()

	// When running init with piped answers
	code, stdout, stderr := runCommandWithInput(repo+"\ny\n", "init", "--home", home, "--github", "acme/widgets")

	// Then it succeeds without asking for the GitHub repository
	if code != 0 {
		t.Fatalf("init = %d, stderr %q; want 0", code, stderr)
	}
	if strings.Contains(stdout, githubQuestion) {
		t.Errorf("stdout %q asks %q", stdout, githubQuestion)
	}
	if got := configGitHub(t, home); got != "acme/widgets" {
		t.Errorf("github = %q, want acme/widgets", got)
	}
}

func TestInit_RejectsAMalformedGitHubAnswerLikeTheFlag(t *testing.T) {
	// Given a clone with no origin and a malformed GitHub answer
	home := t.TempDir()

	// When running init with that answer
	code, _, stderr := runCommandWithInput("notaslug\n", "init", "--home", home, "--repo", t.TempDir())

	// Then it exits 2 and writes no config.yaml
	if code != 2 || !strings.Contains(stderr, "owner/repo") {
		t.Errorf("init = %d, stderr %q; want 2 asking for owner/repo", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(home, "config.yaml")); !os.IsNotExist(err) {
		t.Errorf("config.yaml exists: %v", err)
	}
}

func TestInit_FailsWhenTheRepoAnswerDoesNotExist(t *testing.T) {
	// Given a repository path answer that does not exist
	home := t.TempDir()
	missing := filepath.Join(t.TempDir(), "does-not-exist")

	// When running init with that answer
	code, _, stderr := runCommandWithInput(missing+"\n", "init", "--home", home, "--github", "acme/widgets")

	// Then it exits 1 naming the path and writes no config.yaml
	if code != 1 || !strings.Contains(stderr, missing) {
		t.Errorf("init = %d, stderr %q; want 1 naming %s", code, stderr, missing)
	}
	if _, err := os.Stat(filepath.Join(home, "config.yaml")); !os.IsNotExist(err) {
		t.Errorf("config.yaml exists: %v", err)
	}
}
