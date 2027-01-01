package runner_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/runner"
)

const claudeSession = "5f2c9a3e-1b7d-4c1e-9a0b-2f6d8e4c7a10"

// claudeLines is the stream-json of a claude turn that says one thing and ends with a result.
const claudeLines = `{"type":"system","subtype":"init","session_id":"` + claudeSession + `","tools":["Read"]}
{"type":"assistant","message":{"id":"msg_01","content":[{"type":"text","text":"The button needs a label."}],"usage":{"input_tokens":120,"output_tokens":18}},"session_id":"` + claudeSession + `"}
{"type":"result","subtype":"success","is_error":false,"result":"The button gets the label Save.","session_id":"` + claudeSession + `","usage":{"input_tokens":120,"output_tokens":18}}
`

// fakeProgram writes a program into a folder of its own that records its arguments, environment, working folder and
// stdin in that folder, then prints lines; it returns the program's path and the folder.
func fakeProgram(t *testing.T, lines string) (program, records string) {
	t.Helper()
	records = t.TempDir()
	program = filepath.Join(records, "agent")
	script := "#!/bin/sh\n" +
		`for a in "$@"; do printf '%s\n' "$a"; done > '` + records + "/args'\n" +
		"env > '" + records + "/env'\n" +
		"pwd > '" + records + "/dir'\n" +
		"cat > '" + records + "/stdin'\n" +
		"cat <<'EOF'\n" + lines + "EOF\n"
	if err := os.WriteFile(program, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return program, records
}

func readRecord(t *testing.T, records, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(records, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// newAgents is an Agents on a home in t.TempDir() with the worktree of G-1's main line made.
func newAgents(t *testing.T) *runner.Agents {
	t.Helper()
	folders := &runner.Folders{Home: t.TempDir(), WorktreeRemoveLimit: time.Minute}
	if err := os.MkdirAll(folders.Path("G-1", 0), 0o700); err != nil {
		t.Fatal(err)
	}
	return &runner.Agents{Folders: folders, HiddenEnvs: []string{"SCHEMATICX_TEST_TOKEN"}}
}

// runTurn starts req and reads its events until the turn ends.
func runTurn(t *testing.T, agents *runner.Agents, req runner.TurnRequest) ([]runner.Event, runner.TurnEnd) {
	t.Helper()
	turn := agents.Start(context.Background(), req)
	var events []runner.Event
	for e := range turn.Events() {
		events = append(events, e)
	}
	return events, turn.End()
}

func envNames(env string) []string {
	var names []string
	for line := range strings.SplitSeq(env, "\n") {
		if name, _, ok := strings.Cut(line, "="); ok {
			names = append(names, name)
		}
	}
	return names
}

func TestAgentsStart_KeepsAVariableTheCurrentHiddenEnvsGainedOutOfTheNextTurn(t *testing.T) {
	// Given a claude, NEW_TOKEN set in the engine's environment, and agents whose current hidden variables gain it after
	// they were made
	t.Setenv("SCHEMATICX_TEST_NEW_TOKEN", "secret")
	agents := newAgents(t)
	var added []string
	agents.CurrentHiddenEnvs = func() []string { return added }
	program, records := fakeProgram(t, claudeLines)
	agents.ClaudeCommand = program
	added = []string{"SCHEMATICX_TEST_NEW_TOKEN"}

	// When a claude turn starts
	_, end := runTurn(t, agents, runner.TurnRequest{
		RunID: 7, Ref: "G-1", Provider: factory.ProviderClaude, Prompt: "Do it.", MCPURL: "http://127.0.0.1:1/mcp/tok",
		TimeLimit: time.Minute,
	})

	// Then claude's environment lacks NEW_TOKEN
	if end.StartFailure != "" {
		t.Fatalf("StartFailure = %q", end.StartFailure)
	}
	if slices.Contains(envNames(readRecord(t, records, "env")), "SCHEMATICX_TEST_NEW_TOKEN") {
		t.Error("env has SCHEMATICX_TEST_NEW_TOKEN")
	}
}

func TestAgentsStart_GivesClaudeItsArgumentsAndEnvironment(t *testing.T) {
	// Given a claude, a hidden token env and a TMPDIR in the engine's environment
	t.Setenv("SCHEMATICX_TEST_TOKEN", "secret")
	agents := newAgents(t)
	program, records := fakeProgram(t, claudeLines)
	t.Setenv("TMPDIR", t.TempDir())
	agents.ClaudeCommand = program

	// When a claude turn of run 7 starts, resuming a session
	_, end := runTurn(t, agents, runner.TurnRequest{
		RunID: 7, Ref: "G-1", Provider: factory.ProviderClaude, Model: "opus", Prompt: "Do it.", Session: "s-1",
		AllowedTools: []string{"Read", "mcp__schematicx__finish"}, MCPURL: "http://127.0.0.1:1/mcp/tok",
		TimeLimit: time.Minute,
	})

	// Then claude gets its arguments, works in the worktree, and has the run's TMPDIR and tool timeout but no token
	if end.StartFailure != "" {
		t.Fatalf("StartFailure = %q", end.StartFailure)
	}
	wantArgs := []string{
		"-p", "--output-format", "stream-json", "--verbose", "--tools", "Read",
		"--allowedTools", "Read,mcp__schematicx__finish",
		"--mcp-config", `{"mcpServers":{"schematicx":{"type":"http","url":"http://127.0.0.1:1/mcp/tok"}}}`,
		"--strict-mcp-config", "--model", "opus", "--resume", "s-1",
	}
	if diff := cmp.Diff(wantArgs, strings.Split(strings.TrimSuffix(readRecord(t, records, "args"), "\n"), "\n")); diff != "" {
		t.Errorf("args (-want +got):\n%s", diff)
	}
	dir, err := filepath.EvalSymlinks(agents.Folders.Path("G-1", 0))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(readRecord(t, records, "dir")); got != dir {
		t.Errorf("dir = %q, want %q", got, dir)
	}
	env := readRecord(t, records, "env")
	tmp := filepath.Join(agents.Folders.Home, "tmp", "7")
	for _, want := range []string{"MCP_TOOL_TIMEOUT=60000\n", "TMPDIR=" + tmp + "\n"} {
		if !strings.Contains(env, want) {
			t.Errorf("env lacks %q", want)
		}
	}
	names := envNames(env)
	if slices.Contains(names, "SCHEMATICX_TEST_TOKEN") {
		t.Error("env has SCHEMATICX_TEST_TOKEN")
	}
	if n := strings.Count(env, "\nTMPDIR="); n != 1 {
		t.Errorf("env has %d TMPDIR, want 1", n)
	}
}

func TestAgentsStart_GivesTheAgentsGitTheRunsKey(t *testing.T) {
	// Given a claude, and a git setting of the engine's own in its environment
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "user.name")
	t.Setenv("GIT_CONFIG_VALUE_0", "engine")
	agents := newAgents(t)
	program, records := fakeProgram(t, claudeLines)
	agents.ClaudeCommand = program
	const origin = "http://127.0.0.1:9/git/acme/widgets.git"
	dir := agents.Folders.Path("G-1", 0)
	for _, args := range [][]string{{"init", "--quiet"}, {"remote", "add", "origin", origin}} {
		cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	// When a claude turn of run 7 starts with the run's key, in a worktree whose origin is the gateway
	_, end := runTurn(t, agents, runner.TurnRequest{
		RunID: 7, Ref: "G-1", Provider: factory.ProviderClaude, Prompt: "Do it.", MCPURL: "http://127.0.0.1:1/mcp/tok",
		TimeLimit: time.Minute, Authorization: "Basic run-7-key",
	})

	// Then claude's git sends the key as the Authorization header to origin alone, as its only setting from the
	// environment
	if end.StartFailure != "" {
		t.Fatalf("StartFailure = %q", end.StartFailure)
	}
	env := readRecord(t, records, "env")
	for _, want := range []string{
		"GIT_CONFIG_COUNT=1\n", "GIT_CONFIG_KEY_0=http." + origin + ".extraHeader\n",
		"GIT_CONFIG_VALUE_0=Authorization: Basic run-7-key\n",
	} {
		if !strings.Contains(env, want) {
			t.Errorf("env lacks %q", want)
		}
	}
	if strings.Contains(env, "GIT_CONFIG_VALUE_0=engine") {
		t.Error("env keeps the engine's git setting")
	}
}

func TestAgentsStart_GivesCodexItsArgumentsEnvironmentAndPromptOnStdin(t *testing.T) {
	// Given a codex, a hidden token env and an OpenAI API key in the engine's environment
	t.Setenv("SCHEMATICX_TEST_TOKEN", "secret")
	t.Setenv("OPENAI_API_KEY", "sk-test")
	agents := newAgents(t)
	program, records := fakeProgram(t, "")
	agents.CodexCommand = program

	// When a codex turn of run 7 starts in a fresh thread
	_, end := runTurn(t, agents, runner.TurnRequest{
		RunID: 7, Ref: "G-1", Provider: factory.ProviderCodex, Model: "gpt", Prompt: "Do it.",
		MCPURL: "http://127.0.0.1:1/mcp/tok", TimeLimit: 90 * time.Second,
	})

	// Then codex gets its arguments, reads the prompt on stdin, and has the run's TMPDIR but no token or API key
	if end.StartFailure != "" {
		t.Fatalf("StartFailure = %q", end.StartFailure)
	}
	wantArgs := []string{
		"exec", "--json", "--sandbox", "read-only", "--skip-git-repo-check",
		"-c", `approval_policy="never"`,
		"-c", `mcp_servers.schematicx.url="http://127.0.0.1:1/mcp/tok"`,
		"-c", "mcp_servers.schematicx.tool_timeout_sec=90",
		"-c", `mcp_servers.schematicx.default_tools_approval_mode="approve"`,
		"--model", "gpt", "-",
	}
	if diff := cmp.Diff(wantArgs, strings.Split(strings.TrimSuffix(readRecord(t, records, "args"), "\n"), "\n")); diff != "" {
		t.Errorf("args (-want +got):\n%s", diff)
	}
	if got := readRecord(t, records, "stdin"); got != "Do it." {
		t.Errorf("stdin = %q, want %q", got, "Do it.")
	}
	env := readRecord(t, records, "env")
	if want := "TMPDIR=" + filepath.Join(agents.Folders.Home, "tmp", "7") + "\n"; !strings.Contains(env, want) {
		t.Errorf("env lacks %q", want)
	}
	names := envNames(env)
	for _, hidden := range []string{"SCHEMATICX_TEST_TOKEN", "OPENAI_API_KEY"} {
		if slices.Contains(names, hidden) {
			t.Errorf("env has %s", hidden)
		}
	}
}

func TestAgentsStart_StreamsTheOutputsInOrder(t *testing.T) {
	// Given a claude that says one thing and ends with a result
	agents := newAgents(t)
	at := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	agents.Now = func() time.Time { return at }
	agents.ClaudeCommand, _ = fakeProgram(t, claudeLines)

	// When its turn runs
	events, end := runTurn(t, agents, runner.TurnRequest{
		RunID: 7, Ref: "G-1", Provider: factory.ProviderClaude, Prompt: "Do it.", TimeLimit: time.Minute,
	})

	// Then the text comes before the result, each with the session named, and the end holds the result
	var got []runner.Event
	for _, e := range events {
		if len(e.Outputs) > 0 {
			got = append(got, e)
		}
	}
	want := []runner.Event{
		{Outputs: []runner.Output{{Kind: runner.Text, Text: "The button needs a label.", At: at}}, Session: claudeSession},
		{Outputs: []runner.Output{{Kind: runner.End, Text: "The button gets the label Save.", At: at}}, Session: claudeSession},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("events (-want +got):\n%s", diff)
	}
	wantEnd := runner.TurnEnd{
		Usage: factory.Usage{InputTokens: 120, OutputTokens: 18}, SawResult: true, Session: claudeSession,
		LastMessage: "The button needs a label.",
	}
	if diff := cmp.Diff(wantEnd, end); diff != "" {
		t.Errorf("end (-want +got):\n%s", diff)
	}
}

func TestAgentsStart_GivesAStartFailureWhenTheProgramIsMissing(t *testing.T) {
	// Given a configured claude that does not exist
	agents := newAgents(t)
	missing := filepath.Join(t.TempDir(), "claude")
	agents.ClaudeCommand = missing

	// When a claude turn starts
	events, end := runTurn(t, agents, runner.TurnRequest{RunID: 7, Ref: "G-1", Provider: factory.ProviderClaude})

	// Then it gives no output and a StartFailure naming the program and why
	want := `Could not start claude: exec: "` + missing + `": stat ` + missing + `: no such file or directory`
	if end.StartFailure != want || len(events) != 0 {
		t.Errorf("StartFailure = %q with %d events, want %q and none", end.StartFailure, len(events), want)
	}
}

func TestAgentsStart_SaysClaudeIsNotOnPathWhenNoneIsConfiguredOrFound(t *testing.T) {
	// Given no claude configured and none on PATH
	t.Setenv("PATH", t.TempDir())
	agents := newAgents(t)

	// When a claude turn starts
	_, end := runTurn(t, agents, runner.TurnRequest{RunID: 7, Ref: "G-1", Provider: factory.ProviderClaude})

	// Then its StartFailure says claude is not on PATH
	if want := "claude is not on PATH."; end.StartFailure != want {
		t.Errorf("StartFailure = %q, want %q", end.StartFailure, want)
	}
}

func TestAgentsStart_CommitsInTheTurnAsTheIdentityGitNamesElseAsSchematicx(t *testing.T) {
	tests := []struct {
		name   string
		global string
		// system is the content of the system settings, which git is told not to read when it is empty.
		system string
		// clone is added to the settings of the worktree's repo.
		clone string
		// env are variables set in the runner's own environment.
		env  map[string]string
		want string
	}{
		{
			name: "no identity anywhere",
			want: "Schematicx <schematicx@example.com> Schematicx <schematicx@example.com>",
		},
		{
			name:   "a global identity",
			global: "[user]\n\tname = Global Person\n\temail = global@example.com\n",
			want:   "Global Person <global@example.com> Global Person <global@example.com>",
		},
		{
			name:   "only a global name",
			global: "[user]\n\tname = Global Person\n",
			want:   "Global Person <schematicx@example.com> Global Person <schematicx@example.com>",
		},
		{
			name:   "a system identity",
			system: "[user]\n\tname = System Person\n\temail = system@example.com\n",
			want:   "System Person <system@example.com> System Person <system@example.com>",
		},
		{
			name:   "a clone's identity beside a global one",
			global: "[user]\n\tname = Global Person\n\temail = global@example.com\n",
			clone:  "[user]\n\tname = Clone Person\n\temail = clone@example.com\n",
			want:   "Clone Person <clone@example.com> Clone Person <clone@example.com>",
		},
		{
			name: "an author name in the runner's environment",
			env:  map[string]string{"GIT_AUTHOR_NAME": "Env Person"},
			want: "Env Person <schematicx@example.com> Schematicx <schematicx@example.com>",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given the case's system, global and clone settings and environment, a worktree that is a git repo, and a
			// claude that commits in it
			global := filepath.Join(t.TempDir(), "global.gitconfig")
			if err := os.WriteFile(global, []byte(tt.global), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("GIT_CONFIG_GLOBAL", global)
			if tt.system == "" {
				t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
			} else {
				system := filepath.Join(t.TempDir(), "system.gitconfig")
				if err := os.WriteFile(system, []byte(tt.system), 0o600); err != nil {
					t.Fatal(err)
				}
				t.Setenv("GIT_CONFIG_SYSTEM", system)
				t.Setenv("GIT_CONFIG_NOSYSTEM", "0")
			}
			for name, value := range tt.env {
				t.Setenv(name, value)
			}
			agents := newAgents(t)
			dir := agents.Folders.Path("G-1", 0)
			gitIn(t, dir, []string{"init", "--quiet"})
			program := filepath.Join(t.TempDir(), "claude")
			script := "#!/bin/sh\ngit commit --quiet --allow-empty -m work || exit 1\ncat <<'EOF'\n" + claudeLines + "EOF\n"
			if err := os.WriteFile(program, []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			agents.ClaudeCommand = program
			ownConfig := filepath.Join(dir, ".git", "config")
			own := readRecord(t, filepath.Dir(ownConfig), "config") + tt.clone
			if err := os.WriteFile(ownConfig, []byte(own), 0o600); err != nil {
				t.Fatal(err)
			}
			before := readRecord(t, filepath.Dir(ownConfig), "config") + readRecord(t, filepath.Dir(global), "global.gitconfig")

			// When a claude turn starts in the worktree
			_, end := runTurn(t, agents, runner.TurnRequest{
				RunID: 7, Ref: "G-1", Provider: factory.ProviderClaude, Prompt: "Do it.",
				MCPURL: "http://127.0.0.1:1/mcp/tok", TimeLimit: time.Minute,
			})

			// Then its commit has the identity git names, else Schematicx, and no git setting changed
			if end.StartFailure != "" {
				t.Fatalf("StartFailure = %q", end.StartFailure)
			}
			if got := gitIn(t, dir, []string{"log", "-1", "--format=%an <%ae> %cn <%ce>"}); got != tt.want {
				t.Errorf("author and committer = %q, want %q", got, tt.want)
			}
			after := readRecord(t, filepath.Dir(ownConfig), "config") + readRecord(t, filepath.Dir(global), "global.gitconfig")
			if after != before {
				t.Errorf("git settings changed from %q to %q", before, after)
			}
		})
	}
}

func TestAgentsStart_CommitsInARepoMadeInTheTurnAsTheIdentitySetThere(t *testing.T) {
	// Given no global or system git settings, and a claude that makes a repo, sets a name and e-mail in it and commits
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	agents := newAgents(t)
	repo := filepath.Join(t.TempDir(), "repo")
	agents.ClaudeCommand = filepath.Join(t.TempDir(), "claude")
	script := "#!/bin/sh\nset -e\ngit init --quiet '" + repo + "'\ncd '" + repo + "'\n" +
		"git config user.name 'A Person'\ngit config user.email person@example.com\n" +
		"git commit --quiet --allow-empty -m work\ncat <<'EOF'\n" + claudeLines + "EOF\n"
	if err := os.WriteFile(agents.ClaudeCommand, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	// When its turn runs
	_, end := runTurn(t, agents, runner.TurnRequest{
		RunID: 7, Ref: "G-1", Provider: factory.ProviderClaude, Prompt: "Do it.", TimeLimit: time.Minute,
	})

	// Then the commit's author and committer are the identity set in that repo
	if end.StartFailure != "" || end.ExitFailed {
		t.Fatalf("turn's end = %+v, want it done", end)
	}
	want := "A Person <person@example.com> A Person <person@example.com>"
	if got := gitIn(t, repo, []string{"log", "-1", "--format=%an <%ae> %cn <%ce>"}); got != want {
		t.Errorf("author and committer = %q, want %q", got, want)
	}
}

func TestAgentsStart_CommitsAsTheIdentityARelativeSystemPathNamesInEachWorktree(t *testing.T) {
	// Given a relative path of git's system settings that names another identity in each of two worktrees, and a claude
	// that commits once both turns have started
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "0")
	t.Setenv("GIT_CONFIG_SYSTEM", "team.gitconfig")
	agents := newAgents(t)
	people := map[string]string{"G-1": "First Person", "G-2": "Second Person"}
	for ref, name := range people {
		dir := agents.Folders.Path(ref, 0)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		settings := "[user]\n\tname = " + name + "\n\temail = person@example.com\n"
		if err := os.WriteFile(filepath.Join(dir, "team.gitconfig"), []byte(settings), 0o600); err != nil {
			t.Fatal(err)
		}
		gitIn(t, dir, []string{"init", "--quiet"})
	}
	started := filepath.Join(t.TempDir(), "started")
	agents.ClaudeCommand = filepath.Join(t.TempDir(), "claude")
	script := "#!/bin/sh\nuntil [ -e '" + started + "' ]; do sleep 0.01; done\n" +
		"git commit --quiet --allow-empty -m work || exit 1\ncat <<'EOF'\n" + claudeLines + "EOF\n"
	if err := os.WriteFile(agents.ClaudeCommand, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	// When a turn runs in each worktree at the same time
	turns := map[string]*runner.Turn{}
	for i, ref := range []string{"G-1", "G-2"} {
		turns[ref] = agents.Start(t.Context(), runner.TurnRequest{
			RunID: int64(7 + i), Ref: ref, Provider: factory.ProviderClaude, Prompt: "Do it.", TimeLimit: time.Minute,
		})
	}
	if err := os.WriteFile(started, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for ref, turn := range turns {
		for range turn.Events() {
		}
		if end := turn.End(); end.StartFailure != "" || end.ExitFailed {
			t.Fatalf("%s: turn's end = %+v, want it done", ref, end)
		}
	}

	// Then each commit's author and committer are the identity its own worktree's file names
	for ref, name := range people {
		want := name + " <person@example.com> " + name + " <person@example.com>"
		got := gitIn(t, agents.Folders.Path(ref, 0), []string{"log", "-1", "--format=%an <%ae> %cn <%ce>"})
		if got != want {
			t.Errorf("%s: author and committer = %q, want %q", ref, got, want)
		}
	}
}

func TestAgentsStart_CommitsAsSchematicxWhenSystemSettingsNamedLikeTheRunnersFileNameNobody(t *testing.T) {
	// Given system settings in the runner's home, named like the runner's own file, that forbid a made-up identity
	// and name none, and a claude that commits
	agents := newAgents(t)
	system := filepath.Join(agents.Folders.Home, "agents-team.gitconfig")
	if err := os.MkdirAll(agents.Folders.Home, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(system, []byte("[user]\n\tuseConfigOnly = true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "0")
	t.Setenv("GIT_CONFIG_SYSTEM", system)
	repo := filepath.Join(t.TempDir(), "repo")
	agents.ClaudeCommand = filepath.Join(t.TempDir(), "claude")
	script := "#!/bin/sh\nset -e\ngit init --quiet '" + repo + "'\ncd '" + repo + "'\n" +
		"git commit --quiet --allow-empty -m work\ncat <<'EOF'\n" + claudeLines + "EOF\n"
	if err := os.WriteFile(agents.ClaudeCommand, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	// When its turn runs
	_, end := runTurn(t, agents, runner.TurnRequest{
		RunID: 7, Ref: "G-1", Provider: factory.ProviderClaude, Prompt: "Do it.", TimeLimit: time.Minute,
	})

	// Then the commit's author and committer are Schematicx
	if end.StartFailure != "" || end.ExitFailed {
		t.Fatalf("turn's end = %+v, want it done", end)
	}
	want := "Schematicx <schematicx@example.com> Schematicx <schematicx@example.com>"
	if got := gitIn(t, repo, []string{"log", "-1", "--format=%an <%ae> %cn <%ce>"}); got != want {
		t.Errorf("author and committer = %q, want %q", got, want)
	}
}
