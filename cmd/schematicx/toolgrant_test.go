package main

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/gateway"
	"github.com/schematicx/schematicx/internal/gatewayjobs"
	"github.com/schematicx/schematicx/internal/mcpauth"
	"github.com/schematicx/schematicx/internal/mcpclient"
)

const toolRun = 41

// lockedBuffer is a buffer a logger may write to from several goroutines.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// toolServer is an MCP server over HTTP with the tools read and write, keeping the methods and called tools it got.
type toolServer struct {
	url string

	mu      sync.Mutex
	methods []string
	called  []string
}

func startToolServer(t *testing.T) *toolServer {
	t.Helper()
	s := &toolServer{}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Name string `json:"name"`
			} `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		s.mu.Lock()
		s.methods = append(s.methods, req.Method)
		if req.Method == "tools/call" {
			s.called = append(s.called, req.Params.Name)
		}
		s.mu.Unlock()
		if req.ID == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var result any
		switch req.Method {
		case "initialize":
			result = map[string]any{
				"protocolVersion": "2025-06-18", "capabilities": map[string]any{},
				"serverInfo": map[string]any{"name": "srv", "version": "1"},
			}
		case "tools/list":
			result = map[string]any{"tools": []map[string]any{
				{"name": "read", "inputSchema": map[string]any{"type": "object"}},
				{"name": "write", "inputSchema": map[string]any{"type": "object"}},
			}}
		case "tools/call":
			result = map[string]any{"content": []map[string]any{{"type": "text", "text": "done"}}}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	t.Cleanup(ts.Close)
	s.url = ts.URL + "/mcp"
	return s
}

func (s *toolServer) seen() (methods, called []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.methods...), append([]string(nil), s.called...)
}

// grantedToolServers are toolServers checking runs, as start wires them, against a gateway that takes the engine's
// calls as jobs and whose run toolRun is granted tools, the engine's client of the gateway and the gateway's log.
func grantedToolServers(t *testing.T, tools ...string) (toolServers, *gateway.Client, *lockedBuffer) {
	t.Helper()
	logs := &lockedBuffer{}
	logger := slog.New(slog.NewTextHandler(logs, nil))
	gw, err := gateway.New(gateway.Tokens{GitHubURL: "http://127.0.0.1:1", Main: staticToken("t")}, nil,
		gateway.CopiesConfig{Dir: t.TempDir(), URL: func(string) string { return "" }}, logger)
	if err != nil {
		t.Fatal(err)
	}
	board := gatewayjobs.NewBoard()
	jobs := httptest.NewServer(gatewayjobs.NewHandler(board, "jobs-key", logger))
	t.Cleanup(jobs.Close)
	stop := pullGatewayJobs(t.Context(), gw, board, &gatewayjobs.Taker{
		BaseURL: jobs.URL, Key: "jobs-key", HTTP: jobs.Client(),
	}, logger)
	t.Cleanup(stop)
	client := gw.Client("http://gateway.invalid", &http.Client{Transport: board})
	grant := factory.RunGrant{RunID: toolRun, Repo: "acme/widget", Tools: tools}
	if _, err := client.GrantRun(t.Context(), grant); err != nil {
		t.Fatal(err)
	}
	return toolServers{log: logger, access: mcpauth.NewStore(t.TempDir()), allows: client.AllowsTool}, client, logs
}

func TestToolServersConnect_RefusesAToolTheRunsGrantDoesNotNameBeforeReachingTheServer(t *testing.T) {
	t.Parallel()
	// Given a run granted srv/read and a server srv with read and write
	srv := startToolServer(t)
	servers, _, logs := grantedToolServers(t, "srv/read")

	// When the engine asks to connect the run to srv's read and write
	_, err := servers.Connect(t.Context(), toolRun, []mcpclient.Server{
		{Name: "srv", URL: srv.url, Tools: []string{"read", "write"}},
	})

	// Then it is refused before srv gets any request, and the refusal is logged with the run and the tool
	if err == nil {
		t.Fatal("Connect = nil error, want a refusal")
	}
	if methods, _ := srv.seen(); len(methods) != 0 {
		t.Errorf("srv got %v, want nothing", methods)
	}
	if log := logs.String(); !strings.Contains(log, "run=41") || !strings.Contains(log, "tool=write") {
		t.Errorf("log %q does not name run 41 and the tool write", log)
	}
}

func TestToolServersConnect_RefusesTheCallsOfARunThatEnded(t *testing.T) {
	t.Parallel()
	// Given a run granted srv/read and connected to srv's read, whose grant then ended
	srv := startToolServer(t)
	servers, gw, logs := grantedToolServers(t, "srv/read")
	client, err := servers.Connect(t.Context(), toolRun, []mcpclient.Server{
		{Name: "srv", URL: srv.url, Tools: []string{"read"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	if err := gw.EndRun(t.Context(), toolRun); err != nil {
		t.Fatal(err)
	}
	methodsBefore, _ := srv.seen()

	// When it calls read and lists its tools
	_, callErr := client.Call(t.Context(), "srv", "read", json.RawMessage(`{}`))
	tools, listErr := client.Tools(t.Context())

	// Then the call is refused and the listing holds nothing, neither reaching srv, and the refusal is logged
	if callErr == nil {
		t.Error("Call = nil error, want a refusal")
	}
	if _, called := srv.seen(); len(called) != 0 {
		t.Errorf("srv was called with %v, want no call", called)
	}
	if listErr != nil || len(tools) != 0 {
		t.Errorf("Tools = %v, %v; want none", tools, listErr)
	}
	if methods, _ := srv.seen(); len(methods) != len(methodsBefore) {
		t.Errorf("srv got %v after the run ended, want nothing new after %v", methods, methodsBefore)
	}
	if log := logs.String(); !strings.Contains(log, "run=41") || !strings.Contains(log, "tool=read") {
		t.Errorf("log %q does not name run 41 and the tool read", log)
	}
}

func TestToolServersConnect_AllowsEveryToolOfAServerGrantedWhole(t *testing.T) {
	t.Parallel()
	// Given a run granted srv/* and connected to all of srv's tools
	srv := startToolServer(t)
	servers, _, _ := grantedToolServers(t, "srv/*")
	client, err := servers.Connect(t.Context(), toolRun, []mcpclient.Server{
		{Name: "srv", URL: srv.url, Tools: []string{mcpclient.AllTools}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })

	// When it calls write
	_, callErr := client.Call(t.Context(), "srv", "write", json.RawMessage(`{}`))

	// Then the call reaches srv
	if callErr != nil {
		t.Fatalf("Call: %v", callErr)
	}
	if _, called := srv.seen(); !cmp.Equal(called, []string{"write"}) {
		t.Errorf("srv was called with %v, want [write]", called)
	}
}
