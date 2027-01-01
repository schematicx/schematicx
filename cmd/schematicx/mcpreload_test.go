package main

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/definition"
)

const (
	awsOnly      = "mcp_servers:\n  aws:\n    command: [uvx, awslabs.aws-api-mcp-server]\n    env: [AWS_PROFILE]\n"
	awsAndSentry = awsOnly + "  sentry:\n    url: https://mcp.sentry.example.com/mcp\n    token_env: NEW_TOKEN\n"
)

func writeText(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// startedReloader is a reloader of a config.yaml in t.TempDir() holding content, loaded as at start.
func startedReloader(t *testing.T, content string, logs *bytes.Buffer, namesChanged ...func([]string)) (string,
	*mcpReloader,
) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	writeText(t, path, content)
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return path, newMCPReloader(path, cfg.MCPServers, slog.New(slog.NewTextHandler(logs, nil)), namesChanged...)
}

func TestMCPReloader_GivesTheServersOfConfigYAMLAsRewrittenSinceTheLastRead(t *testing.T) {
	// Given a reloader of a config.yaml naming aws, read once, and config.yaml rewritten to name aws and sentry
	var told [][]string
	path, r := startedReloader(t, awsOnly, &bytes.Buffer{}, func(names []string) { told = append(told, names) })
	r.Servers()
	writeText(t, path, awsAndSentry)

	// When its servers and hidden variables are read again
	servers := r.Servers()
	hidden := r.HiddenEnvs()

	// Then they hold sentry and its token_env, and the new names were told once
	if got := servers["sentry"].URL; got != "https://mcp.sentry.example.com/mcp" {
		t.Errorf("sentry's URL = %q, want the rewritten file's", got)
	}
	if !slices.Contains(hidden, "NEW_TOKEN") {
		t.Errorf("hidden variables = %q, want NEW_TOKEN among them", hidden)
	}
	if diff := cmp.Diff([][]string{{"aws", "sentry"}}, told); diff != "" {
		t.Errorf("names told (-want +got):\n%s", diff)
	}
}

func TestMCPReloader_GivesTheServersOfAFileRenamedOverConfigYAMLWithItsSizeAndTime(t *testing.T) {
	// Given a reloader of a config.yaml naming aws, read once, and a file of the same size and modification time
	// naming kms instead renamed over it
	path, r := startedReloader(t, awsOnly, &bytes.Buffer{})
	r.Servers()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	next := filepath.Join(filepath.Dir(path), "next.yaml")
	writeText(t, next, strings.Replace(awsOnly, "aws:", "kms:", 1))
	if err := os.Chtimes(next, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(next, path); err != nil {
		t.Fatal(err)
	}

	// When its servers are read again
	servers := r.Servers()

	// Then they are the renamed file's
	if diff := cmp.Diff([]string{"kms"}, mcpNames(servers)); diff != "" {
		t.Errorf("servers (-want +got):\n%s", diff)
	}
}

func TestMCPReloader_KeepsHidingTheVariableOfAServerRemovedSinceItWasRead(t *testing.T) {
	// Given a reloader of a config.yaml naming aws and sentry, read once, and config.yaml rewritten to name aws alone
	path, r := startedReloader(t, awsAndSentry, &bytes.Buffer{})
	r.Servers()
	writeText(t, path, awsOnly)

	// When its hidden variables are read again
	hidden := r.HiddenEnvs()

	// Then they still hold sentry's token_env, which a run connected before the removal may still use
	if !slices.Contains(hidden, "NEW_TOKEN") {
		t.Errorf("hidden variables = %q, want NEW_TOKEN among them", hidden)
	}
}

func TestMCPReloader_GivesAServerAddedBetweenTheLoadAtStartAndTheReloadersStart(t *testing.T) {
	// Given config.yaml naming aws, loaded at start, then rewritten to name aws and sentry before the reloader starts
	path := filepath.Join(t.TempDir(), "config.yaml")
	writeText(t, path, awsOnly)
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	writeText(t, path, awsAndSentry)
	r := newMCPReloader(path, cfg.MCPServers, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))

	// When its servers are read
	servers := r.Servers()

	// Then they hold sentry
	if diff := cmp.Diff([]string{"aws", "sentry"}, mcpNames(servers)); diff != "" {
		t.Errorf("servers (-want +got):\n%s", diff)
	}
}

func TestMCPReloader_KeepsTheLastGoodServersAndLogsOnceWhenConfigYAMLDoesNotLoad(t *testing.T) {
	// Given a reloader of a config.yaml naming aws, and config.yaml edited into something config.Load refuses
	var logs bytes.Buffer
	path, r := startedReloader(t, awsOnly, &logs)
	writeText(t, path, awsOnly+"  broken:\n    no_such_field: true\n")

	// When its servers are read twice
	r.Servers()
	servers := r.Servers()

	// Then they are still aws alone, and the error was logged once
	if diff := cmp.Diff([]string{"aws"}, mcpNames(servers)); diff != "" {
		t.Errorf("servers (-want +got):\n%s", diff)
	}
	if n := strings.Count(logs.String(), "not reloaded"); n != 1 {
		t.Errorf("logs = %q, want one not reloaded line", logs.String())
	}
}

func TestMCPReloader_LetsTheDefinitionHolderTakeAStationNamingAServerConfigYAMLGained(t *testing.T) {
	// Given the minimal example whose station uses newserver/tool, held while config.yaml names only aws, which
	// refuses the station, and a reloader telling the holder config.yaml's server names
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(filepath.Join("..", "..", "examples", "minimal"))); err != nil {
		t.Fatal(err)
	}
	def, err := definition.NewHolder(dir, nil, nil, nil, []string{"aws"}, nil, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	writeText(t, filepath.Join(dir, "factories", "minimal", "stations", "answer.md"),
		"---\nstarts_on: { label: ready }\ntools: [newserver/tool]\nnext: end\n---\nUse the new server.\n")
	def.ReloadIfChanged()
	if got := def.Current().Factories[0].Stations[0].Prompt; got == "Use the new server.\n" {
		t.Fatalf("prompt = %q, want the station naming newserver refused", got)
	}
	path, r := startedReloader(t, awsOnly, &bytes.Buffer{}, def.SetMCPServers)

	// When config.yaml gains newserver and the reloader reads it on the next pass
	writeText(t, path, awsOnly+"  newserver:\n    url: https://mcp.example.com/mcp\n")
	r.Servers()

	// Then the holder takes the station naming newserver
	if got := def.Current().Factories[0].Stations[0].Prompt; got != "Use the new server.\n" {
		t.Errorf("prompt = %q, want the station naming newserver", got)
	}
}
