package main

import (
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/engine/fakeclaude"
)

func TestStart_MeasuresAnEndedWorkItemsUnmeasuredPullRequestOffTheStartPath(t *testing.T) {
	// Given a home whose M-1 ended done with PR #12 before origin's main had its squash commit "Add a widget (#12)",
	// which it has now, and a git whose fetch waits for a release file
	dir := t.TempDir()
	stream, err := filepath.Abs(filepath.Join("..", "..", "internal", "engine", "testdata", "success.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	fakeClaudeOnPath(t, fakeclaude.Header(t)+"finish_ok; cat '"+stream+"'")
	home, clone, token, opts := runHome(t)
	base, stop := startWithOptions(t, opts)
	cookie := signInCookie(t, base, token)
	for deadline := time.Now().Add(10 * time.Second); getDetail(t, base, cookie).Status != "done"; {
		if time.Now().After(deadline) {
			t.Fatal("M-1 did not end done")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if result := stop(); result.code != 0 {
		t.Fatalf("first stop = %d, stderr %q", result.code, result.stderr)
	}
	db, err := sql.Open("sqlite", filepath.Join(home, "schematicx.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(t.Context(), "UPDATE work_items SET pr_number = 12 WHERE number = 1"); err != nil {
		t.Fatal(err)
	}
	gitRun(t, clone, "remote", "set-head", "origin", "main")
	gitRun(t, clone, "-c", "user.name=test", "-c", "user.email=test", "commit", "--quiet", "--allow-empty",
		"-m", "Add a widget (#12)")
	gitRun(t, clone, "push", "--quiet", "origin", "main")
	gitRun(t, clone, "reset", "--quiet", "--hard", "HEAD^")
	gitRun(t, clone, "update-ref", "refs/remotes/origin/main", "HEAD")
	release := filepath.Join(dir, "release")
	fetchWaitsFor(t, release)

	// When starting again
	base, stop = startWithOptions(t, opts)

	// Then the server answers while the sweep's fetch waits, and once it is released #12's size is stored with its
	// title, the address was printed and no failed grant or fetch was logged
	signInCookie(t, base, token)
	if title := sizeTitle(t, db, 12); title != "" {
		t.Errorf("size of #12 before the fetch ended has title %q, want none", title)
	}
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); sizeTitle(t, db, 12) != "Add a widget"; {
		if time.Now().After(deadline) {
			t.Fatal("no size of #12 was stored")
		}
		time.Sleep(10 * time.Millisecond)
	}
	result := stop()
	if result.code != 0 || result.stdout != base+"/\n" {
		t.Errorf("second stop = %d, stdout %q; want 0 and the address", result.code, result.stdout)
	}
	for _, failure := range []string{"grant a read", "fetch the default branch", "gateway refused a request"} {
		if strings.Contains(result.log, failure) {
			t.Errorf("second start logged %q:\n%s", failure, result.log)
		}
	}
}

// fetchWaitsFor puts a git first on PATH that, for a fetch, waits until release exists before running the real git.
func fetchWaitsFor(t *testing.T, release string) {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	script := "#!/bin/sh\ncase \" $* \" in *\" fetch \"*) while [ ! -e '" + release + "' ]; do sleep 0.01; done;; esac\n" +
		"exec '" + real + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// sizeTitle is the stored title of acme/widgets' PR number, "" when it has no size.
func sizeTitle(t *testing.T, db *sql.DB, number int) string {
	t.Helper()
	var title string
	err := db.QueryRowContext(t.Context(), "SELECT title FROM pull_request_sizes WHERE repo = 'acme/widgets' AND number = ?",
		number).Scan(&title)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
	return title
}

func gitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	if out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestUsage_ListsGatewayStartAndTheRunnersGatewayFlag(t *testing.T) {
	// Given no command
	// When running schematicx
	code, _, stderr := runCommand()

	// Then the usage it prints lists gateway start and runner start's --gateway
	if code != 2 || !strings.Contains(stderr, "\n  gateway start [--dir <folder>]\n") ||
		!strings.Contains(stderr, "runner start [--dir <folder>] --gateway <url>") {
		t.Errorf("code = %d, stderr = %q; want 2 listing gateway start and runner start --gateway", code, stderr)
	}
}
