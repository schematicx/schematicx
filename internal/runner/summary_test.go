package runner_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/runner"
)

func TestSummarize_RunsClaudeWithoutToolsInTheMainLineWorktree(t *testing.T) {
	// Given claude that prints a summary
	agents := newAgents(t)
	program, records := fakeProgram(t, "The button gets a label.\n")
	agents.ClaudeCommand = program

	// When summarizing G-1 with a prompt
	summary, err := agents.Summarize(context.Background(), runner.SummaryRequest{
		Ref: "G-1", Prompt: []byte("Describe the change."), TimeLimit: time.Minute,
	})
	// Then claude's output is the summary, from claude run in G-1's worktree with no tools and only the prompt
	if err != nil {
		t.Fatal(err)
	}
	if summary != "The button gets a label.\n" {
		t.Errorf("summary = %q", summary)
	}
	wantArgs := "-p\n--output-format\ntext\n--tools\n\n--strict-mcp-config\n"
	if diff := cmp.Diff(wantArgs, readRecord(t, records, "args")); diff != "" {
		t.Errorf("args (-want +got):\n%s", diff)
	}
	if got := readRecord(t, records, "stdin"); got != "Describe the change." {
		t.Errorf("stdin = %q, want the prompt", got)
	}
	wantDir, err := filepath.EvalSymlinks(agents.Folders.Path("G-1", 0))
	if err != nil {
		t.Fatal(err)
	}
	if dir := strings.TrimSpace(readRecord(t, records, "dir")); dir != wantDir {
		t.Errorf("dir = %q, want %q", dir, wantDir)
	}
}

func TestSummarize_KeepsTheHiddenEnvsOutOfClaudesEnvironment(t *testing.T) {
	// Given a token env set in the engine's environment, hidden from the agents, and an unrelated variable
	t.Setenv("SCHEMATICX_TEST_TOKEN", "secret")
	t.Setenv("UNRELATED_SETTING", "kept")
	agents := newAgents(t)
	program, records := fakeProgram(t, "summary\n")
	agents.ClaudeCommand = program

	// When summarizing
	if _, err := agents.Summarize(context.Background(), runner.SummaryRequest{
		Ref: "G-1", Prompt: []byte("Describe."), TimeLimit: time.Minute,
	}); err != nil {
		t.Fatal(err)
	}

	// Then claude gets the unrelated variable but not the token
	names := envNames(readRecord(t, records, "env"))
	if slices.Contains(names, "SCHEMATICX_TEST_TOKEN") {
		t.Error("claude's environment holds SCHEMATICX_TEST_TOKEN")
	}
	if !slices.Contains(names, "UNRELATED_SETTING") {
		t.Error("claude's environment lacks UNRELATED_SETTING")
	}
}

func TestSummarize_KillsClaudeThatRunsPastTheLimit(t *testing.T) {
	// Given claude whose child holds its output open for a minute
	agents := newAgents(t)
	pidFile := filepath.Join(t.TempDir(), "child")
	t.Cleanup(func() { killPIDFrom(pidFile) })
	program := filepath.Join(t.TempDir(), "claude")
	script := "#!/bin/sh\nsleep 60 &\necho $! > '" + pidFile + "'\nwait\n"
	if err := os.WriteFile(program, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	agents.ClaudeCommand = program

	// When summarizing within 1 s
	start := time.Now()
	_, err := agents.Summarize(context.Background(), runner.SummaryRequest{
		Ref: "G-1", Prompt: []byte("Describe."), TimeLimit: time.Second,
	})
	elapsed := time.Since(start)

	// Then it fails as having run past the limit well before the child's minute, and claude's child is no longer running
	if err == nil || !strings.HasPrefix(err.Error(), "claude ran past 1s: ") {
		t.Fatalf("err = %v, want claude ran past 1s", err)
	}
	if elapsed > 30*time.Second {
		t.Errorf("Summarize took %s, want the limit to stop claude", elapsed)
	}
	pidText, readErr := os.ReadFile(pidFile)
	if readErr != nil {
		t.Fatalf("claude did not start its child: %v", readErr)
	}
	pid, convErr := strconv.Atoi(strings.TrimSpace(string(pidText)))
	if convErr != nil || pid <= 0 {
		t.Fatalf("child pid = %q, want a positive number", pidText)
	}
	deadline := time.Now().Add(2 * time.Second)
	for alive(t, pid) {
		if time.Now().After(deadline) {
			t.Fatalf("child sleep %d is still alive", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// alive reports whether pid is a process that has not exited; a zombie counts as exited.
func alive(t *testing.T, pid int) bool {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && len(out) == 0 {
		return false
	}
	if err != nil {
		t.Fatalf("ps -p %d: %v", pid, err)
	}
	state := strings.TrimSpace(string(out))
	return state != "" && !strings.HasPrefix(state, "Z")
}

// killPIDFrom kills the process whose number is in file, so a failed test leaves no sleep behind.
func killPIDFrom(file string) {
	pid, err := os.ReadFile(file)
	if err != nil {
		return
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(pid)))
	if err != nil {
		return
	}
	if p, err := os.FindProcess(n); err == nil {
		_ = p.Kill()
	}
}

func TestSummarize_FailsWithClaudesFirstStderrLine(t *testing.T) {
	// Given claude that fails with a message on standard error
	agents := newAgents(t)
	program := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(program, []byte("#!/bin/sh\necho 'not logged in' >&2\necho more >&2\nexit 3\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	agents.ClaudeCommand = program

	// When summarizing
	_, err := agents.Summarize(context.Background(), runner.SummaryRequest{
		Ref: "G-1", Prompt: []byte("Describe."), TimeLimit: time.Minute,
	})

	// Then the error names the exit and the first line claude wrote on standard error
	if err == nil || err.Error() != "claude: exit status 3: not logged in" {
		t.Errorf("err = %v, want claude: exit status 3: not logged in", err)
	}
}

func TestSummarize_FailsWhenClaudeCannotBeFound(t *testing.T) {
	// Given a claude command that does not exist
	agents := newAgents(t)
	agents.ClaudeCommand = filepath.Join(t.TempDir(), "missing")

	// When summarizing
	_, err := agents.Summarize(context.Background(), runner.SummaryRequest{
		Ref: "G-1", Prompt: []byte("Describe."), TimeLimit: time.Minute,
	})

	// Then it fails finding claude
	if err == nil || !strings.HasPrefix(err.Error(), "find claude: ") {
		t.Errorf("err = %v, want find claude", err)
	}
}
