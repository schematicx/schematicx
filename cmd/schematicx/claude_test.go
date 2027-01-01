package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/engine/fakeclaude"
)

const (
	claudeReady     = "#!/bin/sh\necho ok\n"
	claudeLoggedOut = "#!/bin/sh\necho 'Invalid API key · Please run /login' >&2\nexit 1\n"
	claudeHangs     = "#!/bin/sh\nexec sleep 30\n"
	claudeTooOld    = `#!/bin/sh
for arg; do
	if [ "$arg" = --tools ]; then
		echo "error: unknown option '--tools'" >&2
		exit 1
	fi
done
echo ok
`
	claudeTooOldUnquoted = "#!/bin/sh\necho 'error: unknown option: --tools' >&2\nexit 1\n"
)

// TestMain puts a fake claude that is ready in front of PATH, so no test ever runs a real claude. Started with
// fakeMCPProgramArg, the test binary is a fake MCP server instead, with childEngineEnv set, an engine alone, and with
// childRunnerEnv set, a runner.
func TestMain(m *testing.M) {
	standBehindWall()
	runChildEngine()
	runChildRunner()
	if len(os.Args) == 2 && os.Args[1] == fakeMCPProgramArg {
		runFakeMCPProgram()
		os.Exit(0)
	}
	fakeclaude.Main()
	dir, err := os.MkdirTemp("", "fake-claude-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(claudeReady), 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := os.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH")); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func fakeClaude(t *testing.T, script string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func initForClaude(t *testing.T) (home, stdout string) {
	t.Helper()
	home = t.TempDir()
	code, stdout, stderr := runCommand("init", "--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes")
	if code != 0 {
		t.Fatalf("init = %d, stderr %q; want 0", code, stderr)
	}
	return home, stdout
}

func TestInit_SaysClaudeIsReadyWhenItAnswers(t *testing.T) {
	// Given a claude that exits 0
	fakeClaude(t, claudeReady)

	// When running init
	_, stdout := initForClaude(t)

	// Then stdout says claude is ready
	if !strings.Contains(stdout, "claude is ready") {
		t.Errorf("stdout %q does not say claude is ready", stdout)
	}
}

func TestInit_TellsToSignInAndStillCreatesTheHomeWhenClaudeFails(t *testing.T) {
	// Given a claude that is not signed in
	fakeClaude(t, claudeLoggedOut)

	// When running init
	home, stdout := initForClaude(t)

	// Then stdout tells to sign in with claude's error, and config, database and token are all created
	if !strings.Contains(stdout, "sign in") || !strings.Contains(stdout, "Invalid API key · Please run /login") {
		t.Errorf("stdout %q does not tell to sign in with claude's error", stdout)
	}
	for _, name := range []string{"config.yaml", "schematicx.db"} {
		if _, err := os.Stat(filepath.Join(home, name)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if !tokenLine.MatchString(stdout) {
		t.Errorf("stdout %q holds no access token", stdout)
	}
	if storedTokenHash(t, home) == "" {
		t.Error("no access token hash stored")
	}
}

func TestInit_TellsToUpdateAClaudeThatDoesNotKnowTheToolsOption(t *testing.T) {
	for name, script := range map[string]string{
		"option quoted":     claudeTooOld,
		"option not quoted": claudeTooOldUnquoted,
	} {
		t.Run(name, func(t *testing.T) {
			// Given a claude that refuses --tools, which every station turn passes
			fakeClaude(t, script)

			// When running init
			_, stdout := initForClaude(t)

			// Then stdout tells to update Claude Code
			if !strings.Contains(stdout, "claude is too old") || !strings.Contains(stdout, "claude update") {
				t.Errorf("stdout %q does not tell to update Claude Code", stdout)
			}
		})
	}
}

func TestInit_TellsToInstallClaudeCodeWhenClaudeIsNotOnPath(t *testing.T) {
	// Given a PATH that holds only an empty folder
	t.Setenv("PATH", t.TempDir())

	// When running init
	_, stdout := initForClaude(t)

	// Then stdout tells to install Claude Code
	if !strings.Contains(stdout, "install Claude Code") {
		t.Errorf("stdout %q does not tell to install Claude Code", stdout)
	}
}

func TestInit_GivesUpOnAClaudeThatHangsAfterTheTimeout(t *testing.T) {
	// Given a claude that sleeps and a short timeout
	fakeClaude(t, claudeHangs)
	saved := claudeCheckTimeout
	claudeCheckTimeout = 200 * time.Millisecond
	t.Cleanup(func() { claudeCheckTimeout = saved })

	// When running init
	start := time.Now()
	_, stdout := initForClaude(t)
	elapsed := time.Since(start)

	// Then init returns within the timeout plus a margin and tells to sign in
	if elapsed > 5*time.Second {
		t.Errorf("init took %v, want under 5s", elapsed)
	}
	if !strings.Contains(stdout, "sign in") || !strings.Contains(stdout, "timed out") {
		t.Errorf("stdout %q does not report the timeout", stdout)
	}
}

func assertTokenBefore(t *testing.T, stdout, claudeLine string) {
	t.Helper()
	token := tokenLine.FindStringIndex(stdout)
	if token == nil {
		t.Fatalf("stdout %q holds no access token", stdout)
	}
	claude := strings.Index(stdout, claudeLine)
	if claude < 0 {
		t.Fatalf("stdout %q does not say %q", stdout, claudeLine)
	}
	if token[0] > claude {
		t.Errorf("stdout %q shows the access token after the claude status, want before", stdout)
	}
}

func TestInit_PrintsTheAccessTokenBeforeTheClaudeStatusWhenClaudeFails(t *testing.T) {
	// Given a claude that is not signed in
	fakeClaude(t, claudeLoggedOut)

	// When running init
	_, stdout := initForClaude(t)

	// Then the access token is printed before the line telling to sign in
	assertTokenBefore(t, stdout, "sign in")
}

func TestInit_PrintsTheAccessTokenBeforeTheClaudeStatusWhenClaudeHangs(t *testing.T) {
	// Given a claude that sleeps and a short timeout
	fakeClaude(t, claudeHangs)
	saved := claudeCheckTimeout
	claudeCheckTimeout = 200 * time.Millisecond
	t.Cleanup(func() { claudeCheckTimeout = saved })

	// When running init
	_, stdout := initForClaude(t)

	// Then the access token is printed before the line reporting the timeout
	assertTokenBefore(t, stdout, "timed out")
}
