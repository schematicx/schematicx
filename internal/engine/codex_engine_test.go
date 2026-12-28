package engine_test

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/engine/fakeclaude"
	"github.com/schematicx/schematicx/internal/factory"
)

const codexThread = "0199a213-81c0-7800-8aa1-bbab2a035a53"

// codexCall is how a fake codex was run: its arguments, environment and stdin.
type codexCall struct {
	args  []string
	env   []string
	stdin string
}

// codexStation makes the fixture's one station a read-only codex station with model, "" for none.
func codexStation(f fixture, model string) {
	station := &f.engine.Definition.Current().Factories[0].Stations[0]
	station.Provider = factory.ProviderCodex
	station.Tools = []factory.Tool{{Name: "Read"}}
	station.Model = model
	f.engine.Definition.Current().Factories[0].Model = ""
}

// fakeCodex puts a codex first on PATH that records how it was run, then runs script; it returns the recording.
func fakeCodex(t *testing.T, script string) func() codexCall {
	t.Helper()
	record := t.TempDir()
	dir := t.TempDir()
	body := "#!/bin/sh\n" + fakeclaude.CodexHeader(t, record) + script + "\n"
	fakeclaude.WriteExecutable(t, filepath.Join(dir, "codex"), body)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() codexCall {
		t.Helper()
		read := func(name string) string {
			data, err := os.ReadFile(filepath.Join(record, name))
			if err != nil {
				t.Fatalf("codex did not run: %v", err)
			}
			return string(data)
		}
		return codexCall{
			args:  strings.Split(strings.TrimSuffix(read("args"), "\x00"), "\x00"),
			env:   strings.Split(read("env"), "\n"),
			stdin: read("stdin"),
		}
	}
}

// claudeCalls puts a claude first on PATH that only counts its calls in the returned file.
func claudeCalls(t *testing.T, eng *engine.Engine) string {
	t.Helper()
	calls := filepath.Join(t.TempDir(), "calls")
	fakeClaudeScript(t, eng, "echo call >> '"+calls+"'\ncat '"+testdataPath(t, "success.jsonl")+"'")
	return calls
}

func wantCodexArgs(mcpURL, model string) []string {
	args := []string{
		"exec", "--json", "--sandbox", "read-only", "--skip-git-repo-check",
		"-c", `approval_policy="never"`,
		"-c", `mcp_servers.schematicx.url="` + mcpURL + `"`,
		"-c", "mcp_servers.schematicx.tool_timeout_sec=3600",
		"-c", `mcp_servers.schematicx.default_tools_approval_mode="approve"`,
	}
	if model != "" {
		args = append(args, "--model", model)
	}
	return append(args, "-")
}

// codexMCPURL is the URL in the mcp_servers.schematicx.url argument of args, unquoted.
func codexMCPURL(t *testing.T, args []string) string {
	t.Helper()
	for _, a := range args {
		if v, ok := strings.CutPrefix(a, "mcp_servers.schematicx.url="); ok {
			return strings.Trim(v, `"`)
		}
	}
	t.Fatalf("args %q name no MCP URL", args)
	return ""
}

func TestRunOnce_RunsACodexStationReadOnlyWithItsMCPURLModelAndPromptOnStdinAndEndsDone(t *testing.T) {
	// Given a codex station with a model, and a codex that calls finish and prints the recorded stream
	f := newFixture(t, "")
	codexStation(f, "gpt-5-codex")
	called := fakeCodex(t, "finish_ok\ncat '"+testdataPath(t, "codex/success.jsonl")+"'")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run is done, codex got exactly the read-only argv with the run's MCP URL and the model, and the
	// station's prompt on stdin
	d := detail(t, f.store)
	if d.Run == nil || d.Run.Status != factory.RunDone {
		t.Fatalf("run = %+v, want done", d.Run)
	}
	call := called()
	url := codexMCPURL(t, call.args)
	token, ok := strings.CutPrefix(url, "http://"+f.engine.Listen+"/mcp/")
	if !ok || len(token) < 43 || strings.Contains(token, "/") {
		t.Errorf("MCP URL = %q, want a long token under the listen address", url)
	}
	if diff := cmp.Diff(wantCodexArgs(url, "gpt-5-codex"), call.args); diff != "" {
		t.Errorf("codex args (-want +got):\n%s", diff)
	}
	wantPrompt := "Build what the issue asks for.\n\n# Label the button\n\nThe save button has no label.\n\n## How to finish"
	if !strings.HasPrefix(call.stdin, wantPrompt) {
		t.Errorf("codex stdin = %q, want the station's prompt starting %q", call.stdin, wantPrompt)
	}
}

func TestRunOnce_StoresACodexRunsThreadUsageProviderAndModel(t *testing.T) {
	// Given a codex station with a model, and a codex whose recorded turn used 24763 input tokens, 24448 of them
	// cached, and 122 output
	f := newFixture(t, "")
	codexStation(f, "gpt-5-codex")
	fakeCodex(t, "finish_ok\ncat '"+testdataPath(t, "codex/success.jsonl")+"'")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run holds the thread as its session, the uncached input, cache read and output apart, and codex with
	// the model
	r := detail(t, f.store).Run
	if r == nil {
		t.Fatal("no run")
	}
	got := []any{r.SessionID, r.InputTokens, r.CacheReadTokens, r.OutputTokens, r.Provider, r.Model}
	want := []any{codexThread, int64(24763 - 24448), int64(24448), int64(122), "codex", "gpt-5-codex"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("session, input, cache read, output, provider, model (-want +got):\n%s", diff)
	}
}

func TestRunOnce_GivesACodexStationWithoutAModelNoModelFlag(t *testing.T) {
	// Given a codex station without a model in a factory without one
	f := newFixture(t, "")
	codexStation(f, "")
	called := fakeCodex(t, "finish_ok\ncat '"+testdataPath(t, "codex/success.jsonl")+"'")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then codex's args are the read-only ones without --model
	args := called().args
	if diff := cmp.Diff(wantCodexArgs(codexMCPURL(t, args), ""), args); diff != "" {
		t.Errorf("codex args (-want +got):\n%s", diff)
	}
}

func TestRunOnce_StoresNoUsageForACodexStreamWithoutACompletedTurn(t *testing.T) {
	// Given a codex station whose codex calls finish and prints a stream that never completes its turn
	f := newFixture(t, "")
	codexStation(f, "")
	fakeCodex(t, "finish_ok\ncat '"+testdataPath(t, "codex/no_turn_completed.jsonl")+"'")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run is done with no tokens stored
	r := detail(t, f.store).Run
	if r == nil || r.Status != factory.RunDone || r.InputTokens != 0 || r.CacheReadTokens != 0 || r.OutputTokens != 0 {
		t.Errorf("run = %+v, want done with zero tokens", r)
	}
}

func TestRunOnce_FailsACodexStationWithoutCodexAndStartsNoClaude(t *testing.T) {
	// Given a codex station, a PATH with git and a claude that counts its calls but no codex
	f := newFixture(t, "")
	codexStation(f, "")
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	tools := t.TempDir()
	if err := os.Symlink(gitPath, filepath.Join(tools, "git")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", tools)
	calls := claudeCalls(t, f.engine)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run failed as codex could not start, and claude never ran
	r := detail(t, f.store).Run
	if r == nil || r.Status != factory.RunFailed || !strings.HasPrefix(r.FailureReason, "cannot start codex: ") {
		t.Errorf("run = %+v, want failed with a reason starting %q", r, "cannot start codex: ")
	}
	if _, err := os.Stat(calls); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("claude calls file: %v, want claude never run", err)
	}
}

func TestRunOnce_FailsACodexRunThatExitsNonZeroWithTheEndOfItsStderr(t *testing.T) {
	tests := []struct {
		name   string
		script string
		want   string
	}{
		{name: "with stderr", script: "echo boom >&2\nexit 3", want: "codex exited with code 3: boom"},
		{name: "without stderr", script: "exit 3", want: "codex exited with code 3: no output"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a codex station whose codex exits 3
			f := newFixture(t, "")
			codexStation(f, "")
			fakeCodex(t, tt.script)

			// When the engine runs once
			if err := f.engine.RunOnce(t.Context()); err != nil {
				t.Fatalf("RunOnce: %v", err)
			}

			// Then the run failed with codex's exit code and stderr
			r := detail(t, f.store).Run
			if r == nil || r.Status != factory.RunFailed || r.FailureReason != tt.want {
				t.Errorf("run = %+v, want failed with %q", r, tt.want)
			}
		})
	}
}

func TestRunOnce_GivesCodexNoOpenAIAPIKey(t *testing.T) {
	// Given a codex station, an OPENAI_API_KEY in the engine's environment and a codex that records its own
	f := newFixture(t, "")
	codexStation(f, "")
	t.Setenv("OPENAI_API_KEY", "sk-test")
	called := fakeCodex(t, "finish_ok\ncat '"+testdataPath(t, "codex/success.jsonl")+"'")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then codex's environment has no OPENAI_API_KEY
	env := called().env
	if i := slices.IndexFunc(env, func(kv string) bool { return strings.HasPrefix(kv, "OPENAI_API_KEY=") }); i >= 0 {
		t.Errorf("codex env holds %q, want no OPENAI_API_KEY", env[i])
	}
}

func TestRunOnce_PassesAnthropicAPIKeyToClaude(t *testing.T) {
	// Given an ANTHROPIC_API_KEY in the engine's environment and a claude that records the key it gets
	f := newFixture(t, "")
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant-test")
	keyFile := filepath.Join(t.TempDir(), "key")
	fakeClaude(t, f.engine, "printf '%s' \"${ANTHROPIC_API_KEY-<unset>}\" > '"+keyFile+"'")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then claude got the engine's ANTHROPIC_API_KEY
	key, err := os.ReadFile(keyFile)
	if err != nil {
		t.Fatalf("read claude's key: %v", err)
	}
	if string(key) != "sk-ant-test" {
		t.Errorf("claude's ANTHROPIC_API_KEY = %q, want %q", key, "sk-ant-test")
	}
}

func TestRunOnce_RunsTheConfiguredCodexCommand(t *testing.T) {
	t.Parallel()

	// Given a codex station, no codex on PATH and the engine's CodexCommand naming a codex elsewhere
	f := newFixture(t, "")
	codexStation(f, "")
	record := t.TempDir()
	command := filepath.Join(t.TempDir(), "my-codex")
	body := "#!/bin/sh\n" + fakeclaude.CodexHeader(t, record) + "finish_ok\ncat '" +
		testdataPath(t, "codex/success.jsonl") + "'\n"
	fakeclaude.WriteExecutable(t, command, body)
	workOf(t, f.engine).CodexCommand = command

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run is done by that command
	if r := detail(t, f.store).Run; r == nil || r.Status != factory.RunDone {
		t.Errorf("run = %+v, want done", r)
	}
	if _, err := os.Stat(filepath.Join(record, "args")); err != nil {
		t.Errorf("the configured codex did not run: %v", err)
	}
}
