package engine_test

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
)

// mcpServerURL is the URL of the one server named schematicx in the --mcp-config of args.
func mcpServerURL(t *testing.T, args []string) string {
	t.Helper()
	var config struct {
		MCPServers map[string]struct {
			Type string `json:"type"`
			URL  string `json:"url"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(flagValue(t, args, "--mcp-config")), &config); err != nil {
		t.Fatalf("--mcp-config: %v", err)
	}
	server, ok := config.MCPServers["schematicx"]
	if len(config.MCPServers) != 1 || !ok || server.Type != "http" {
		t.Fatalf("--mcp-config servers = %+v, want one http server schematicx", config.MCPServers)
	}
	return server.URL
}

func TestRunOnce_PointsClaudeAtTheRunsOwnMCPEndpointOnly(t *testing.T) {
	t.Parallel()

	// Given an engine whose server listens at its Listen address, and a claude that records how it was run
	f := newFixture(t, "")
	called := recordClaude(t, f.engine)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then claude gets one MCP server at the listen address with a long token in its path, and no other servers
	args := called().args
	base := "http://" + f.engine.Listen + "/mcp/"
	token, ok := strings.CutPrefix(mcpServerURL(t, args), base)
	if !ok || len(token) < 43 || strings.Contains(token, "/") {
		t.Errorf("MCP URL token = %q, want a long token under %s", token, base)
	}
	if !slices.Contains(args, "--strict-mcp-config") {
		t.Errorf("args %q lack --strict-mcp-config", args)
	}
}

func TestRunOnce_StoresOnlyTheSHA256OfTheRunsMCPToken(t *testing.T) {
	t.Parallel()

	// Given a claude that records how it was run
	f := newFixture(t, "")
	called := recordClaude(t, f.engine)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the runs table holds the SHA-256 hex of the token claude got, and not the token, and no job's request holds it
	token := strings.TrimPrefix(mcpServerURL(t, called().args), "http://"+f.engine.Listen+"/mcp/")
	db, err := sql.Open("sqlite", rawDSN(f.dbPath))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var stored string
	if err := db.QueryRowContext(t.Context(), "SELECT mcp_token_hash FROM runs").Scan(&stored); err != nil {
		t.Fatalf("read mcp_token_hash: %v", err)
	}
	sum := sha256.Sum256([]byte(token))
	if want := hex.EncodeToString(sum[:]); stored != want {
		t.Errorf("mcp_token_hash = %q, want the token's SHA-256 %q", stored, want)
	}
	var withToken int
	if err := db.QueryRowContext(t.Context(), "SELECT count(*) FROM jobs WHERE instr(request, ?) > 0",
		token).Scan(&withToken); err != nil {
		t.Fatalf("read jobs: %v", err)
	}
	if withToken != 0 {
		t.Errorf("%d jobs' requests hold the MCP token, want none", withToken)
	}
}

func TestRunOnce_GivesClaudeTheTimeLimitAsItsMCPToolTimeout(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		limit time.Duration
		want  string
	}{
		{name: "the default hour", limit: 0, want: "3600000"},
		{name: "the station's time_limit", limit: 90 * time.Second, want: "90000"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a station with the time limit and a claude that records how it was run
			f := newFixture(t, "")
			f.engine.Definition.Current().Factories[0].Stations[0].TimeLimit = tt.limit
			called := recordClaude(t, f.engine)

			// When the engine runs once
			if err := f.engine.RunOnce(t.Context()); err != nil {
				t.Fatalf("RunOnce: %v", err)
			}

			// Then claude's MCP_TOOL_TIMEOUT is the time limit in milliseconds
			if got := called().mcpToolTimeout; got != tt.want {
				t.Errorf("MCP_TOOL_TIMEOUT = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRunOnce_FailsAStationWithADeferredToolWithoutStartingClaude(t *testing.T) {
	t.Parallel()

	for _, tool := range []string{"open_spec_pr", "create_issue"} {
		t.Run(tool, func(t *testing.T) {
			// Given a station that lists the deferred tool, and a claude that counts its calls
			f := newFixture(t, "")
			station := &f.engine.Definition.Current().Factories[0].Stations[0]
			station.Tools = append(station.Tools, factory.Tool{Name: tool})
			calls := filepath.Join(t.TempDir(), "calls")
			fakeClaudeScript(t, f.engine, "echo call >> '"+calls+"'\ncat '"+testdataPath(t, "success.jsonl")+"'")

			// When the engine runs once
			if err := f.engine.RunOnce(t.Context()); err != nil {
				t.Fatalf("RunOnce: %v", err)
			}

			// Then the run failed naming the tool, and claude never ran
			d := detail(t, f.store)
			want := "station implement uses " + tool + ", which this engine does not implement yet"
			if d.Run == nil || d.Run.Status != factory.RunFailed || d.Run.FailureReason != want {
				t.Errorf("run = %+v, want failed with %q", d.Run, want)
			}
			if _, err := os.Stat(calls); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("claude calls file: %v, want claude never run", err)
			}
		})
	}
}

func TestRunOnce_PointsClaudeAtLoopbackWhenTheServerListensOnEveryAddress(t *testing.T) {
	t.Parallel()

	for _, listen := range []string{"0.0.0.0:4620", "[::]:4620", ":4620"} {
		t.Run(listen, func(t *testing.T) {
			// Given an engine whose server listens on a wildcard address, and a claude that records how it was run
			f := newFixture(t, "")
			f.engine.Listen = listen
			called := recordClaude(t, f.engine)

			// When the engine runs once
			if err := f.engine.RunOnce(t.Context()); err != nil {
				t.Fatalf("RunOnce: %v", err)
			}

			// Then claude's MCP server is on 127.0.0.1 with the listen port
			if got := mcpServerURL(t, called().args); !strings.HasPrefix(got, "http://127.0.0.1:4620/mcp/") {
				t.Errorf("MCP URL = %q, want it under http://127.0.0.1:4620/mcp/", got)
			}
		})
	}
}
