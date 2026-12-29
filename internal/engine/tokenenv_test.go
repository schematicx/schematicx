package engine_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRunOnce_KeepsTheIdentitiesTokenEnvOutOfTheAgentsEnvironment(t *testing.T) {
	tests := []struct {
		name    string
		codex   bool
		postsAs string
	}{
		{name: "claude station posting as altair", postsAs: "altair"},
		{name: "claude station without posts_as"},
		{name: "codex station posting as altair", codex: true, postsAs: "altair"},
		{name: "codex station without posts_as", codex: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given altair configured with ALTAIR_GITHUB_TOKEN set in the engine's environment, an unrelated variable,
			// and an agent that records its environment
			t.Setenv("ALTAIR_GITHUB_TOKEN", "altair-token")
			t.Setenv("UNRELATED_SETTING", "kept")
			f := newFixture(t, "")
			workOf(t, f.engine).HiddenEnvs = []string{"ALTAIR_GITHUB_TOKEN"}
			var env func() []string
			if tt.codex {
				codexStation(f, "")
				called := fakeCodex(t, "finish_ok\ncat '"+testdataPath(t, "codex/success.jsonl")+"'")
				env = func() []string { return called().env }
			} else {
				out := filepath.Join(t.TempDir(), "env")
				fakeClaude(t, f.engine, "env > '"+out+"'")
				env = func() []string {
					data, err := os.ReadFile(out)
					if err != nil {
						t.Fatalf("claude did not run: %v", err)
					}
					return strings.Split(string(data), "\n")
				}
			}
			f.engine.Definition.Current().Factories[0].Stations[0].PostsAs = tt.postsAs

			// When the engine runs once
			if err := f.engine.RunOnce(t.Context()); err != nil {
				t.Fatalf("RunOnce: %v", err)
			}

			// Then the agent's environment has no ALTAIR_GITHUB_TOKEN but still has the unrelated variable
			got := env()
			if i := slices.IndexFunc(got, func(kv string) bool { return strings.HasPrefix(kv, "ALTAIR_GITHUB_TOKEN=") }); i >= 0 {
				t.Errorf("agent env holds %q, want no ALTAIR_GITHUB_TOKEN", got[i])
			}
			if !slices.Contains(got, "UNRELATED_SETTING=kept") {
				t.Errorf("agent env lacks UNRELATED_SETTING=kept")
			}
		})
	}
}

func TestRunOnce_GivesTheAgentNoMainGitHubToken(t *testing.T) {
	// Given GITHUB_TOKEN and GH_TOKEN set in the engine's environment, and an agent that records its environment
	t.Setenv("GITHUB_TOKEN", "main-token")
	t.Setenv("GH_TOKEN", "gh-token")
	f := newFixture(t, "")
	out := filepath.Join(t.TempDir(), "env")
	fakeClaude(t, f.engine, "env > '"+out+"'")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the agent's environment holds neither token
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("claude did not run: %v", err)
	}
	for _, token := range []string{"main-token", "gh-token"} {
		if strings.Contains(string(data), token) {
			t.Errorf("agent env holds %q", token)
		}
	}
}
