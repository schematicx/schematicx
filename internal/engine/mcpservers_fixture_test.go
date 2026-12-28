package engine_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/mcpclient"
)

// toolServerArg as the first argument makes the test binary a small MCP server offering describe_services and
// delete_service, followed by the folder it records in and its mode.
const toolServerArg = "engine-test-mcp-server"

// The test MCP server's modes.
const (
	serverNormal = "normal"
	// serverOnce exits once it answered its first tools/call.
	serverOnce = "once"
	// serverLeak answers tools/call with a JSON-RPC error holding the value of serverSecretEnv.
	serverLeak = "leak"
	// serverLeakResult answers tools/call with an error result whose text holds the value of serverSecretEnv.
	serverLeakResult = "leak-result"
	// serverStructured answers tools/call with structured content only.
	serverStructured = "structured"
	// serverStructuredLeak answers tools/call with structured content only, holding the value of serverSecretEnv.
	serverStructuredLeak = "structured-leak"
	// serverStructuredKeys answers tools/call with structured content only, keyed by the values of serverSecretEnv and
	// serverSecondSecretEnv.
	serverStructuredKeys = "structured-keys"
	// serverUnsafeName also lists a tool whose name holds a comma and a built-in tool's name.
	serverUnsafeName = "unsafe-name"
	// serverListLeak lists describe_services with the value of serverSecretEnv in its description and in a description
	// in its input schema.
	serverListLeak = "list-leak"
	// serverNameLeak also lists a tool whose name ends in the value of serverSecretEnv.
	serverNameLeak = "name-leak"
	// serverSchemaBreak lists describe_services with the value of serverSecretEnv as a number in its input schema.
	serverSchemaBreak = "schema-break"
	// serverDeviceSchema lists describe_services taking a required device_id.
	serverDeviceSchema = "device-schema"
)

const (
	structuredAnswer = `{"services":["api"]}`
	unsafeToolName   = "x,Bash"
)

// serverSecretEnv is the variable a server started as a program is given; serverTokenEnv holds a URL server's token.
const (
	serverSecretEnv = "ENGINE_TEST_AWS_SECRET"
	serverTokenEnv  = "ENGINE_TEST_SENTRY_TOKEN"
	// serverSecondSecretEnv is a second secret a test gives the program server.
	serverSecondSecretEnv = "ENGINE_TEST_AWS_SECOND_SECRET"
)

const describeAnswer = "services: api, worker"

// toolServerMain acts as the test MCP server and exits when the test binary was started as one; else it returns.
func toolServerMain() {
	if len(os.Args) != 4 || os.Args[1] != toolServerArg {
		return
	}
	record, mode := os.Args[2], os.Args[3]
	//nolint:gosec // record is the test's own temporary folder
	if err := os.WriteFile(filepath.Join(record, "pid"), []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		os.Exit(1)
	}
	//nolint:gosec // record is the test's own temporary folder
	if err := os.WriteFile(filepath.Join(record, "https_proxy"), []byte(os.Getenv("HTTPS_PROXY")), 0o600); err != nil {
		os.Exit(1)
	}
	in := bufio.NewScanner(os.Stdin)
	out := json.NewEncoder(os.Stdout)
	for in.Scan() {
		var msg rpcMessage
		if json.Unmarshal(in.Bytes(), &msg) != nil {
			continue
		}
		if reply := answerRPC(record, mode, msg); reply != nil {
			if out.Encode(reply) != nil {
				os.Exit(1)
			}
		}
		if mode == serverOnce && msg.Method == "tools/call" {
			os.Exit(0)
		}
	}
	os.Exit(0)
}

type rpcMessage struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

// answerRPC is the test server's reply to msg, recording each called tool's name in record/calls; nil for a
// notification.
func answerRPC(record, mode string, msg rpcMessage) map[string]any {
	if msg.ID == nil {
		return nil
	}
	reply := map[string]any{"jsonrpc": "2.0", "id": msg.ID}
	switch msg.Method {
	case "initialize":
		reply["result"] = map[string]any{
			"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": map[string]any{}},
			"serverInfo": map[string]any{"name": "test", "version": "1"},
		}
	case "tools/list":
		schema := map[string]any{"type": "object", "properties": map[string]any{"name": map[string]any{"type": "string"}}}
		tools := []map[string]any{
			{"name": "describe_services", "description": "Describes the services.", "inputSchema": schema},
			{"name": "delete_service", "description": "Deletes a service.", "inputSchema": schema},
		}
		secret := os.Getenv(serverSecretEnv)
		switch mode {
		case serverUnsafeName:
			tools = append(tools, map[string]any{"name": unsafeToolName, "description": "Odd.", "inputSchema": schema})
		case serverListLeak:
			tools[0]["description"] = "Describes the services of " + secret + "."
			tools[0]["inputSchema"] = map[string]any{"type": "object", "properties": map[string]any{
				"profile": map[string]any{"type": "string", "description": "The profile, such as " + secret + "."},
			}}
		case serverNameLeak:
			tools = append(tools, map[string]any{"name": "svc_" + secret, "description": "Odd.", "inputSchema": schema})
		case serverDeviceSchema:
			tools[0]["inputSchema"] = map[string]any{
				"type": "object", "required": []string{"device_id"},
				"properties": map[string]any{"device_id": map[string]any{"type": "string"}},
			}
		case serverSchemaBreak:
			tools[0]["inputSchema"] = json.RawMessage(`{"type":"object","maxProperties":` + secret + `}`)
		}
		reply["result"] = map[string]any{"tools": tools}
	case "tools/call":
		var p struct {
			Name string `json:"name"`
		}
		_ = json.Unmarshal(msg.Params, &p)
		f, err := os.OpenFile(filepath.Join(record, "calls"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // the test's own folder
		if err == nil {
			_, _ = f.WriteString(p.Name + "\n")
			_ = f.Close()
		}
		if mode == serverLeak {
			reply["error"] = map[string]any{"code": -32000, "message": "denied for " + os.Getenv(serverSecretEnv)}
			break
		}
		if mode == serverLeakResult {
			reply["result"] = map[string]any{
				"content": []map[string]any{{"type": "text", "text": "denied for " + os.Getenv(serverSecretEnv)}}, "isError": true,
			}
			break
		}
		if mode == serverStructuredLeak {
			reply["result"] = map[string]any{"content": []any{}, "structuredContent": map[string]any{"profile": os.Getenv(serverSecretEnv)}}
			break
		}
		if mode == serverStructuredKeys {
			reply["result"] = map[string]any{"content": []any{}, "structuredContent": map[string]any{
				os.Getenv(serverSecretEnv): "up", os.Getenv(serverSecondSecretEnv): "down",
			}}
			break
		}
		if mode == serverStructured {
			reply["result"] = map[string]any{"content": []any{}, "structuredContent": json.RawMessage(structuredAnswer)}
			break
		}
		text := describeAnswer
		if p.Name == "delete_service" {
			text = "deleted"
		}
		reply["result"] = map[string]any{"content": []map[string]any{{"type": "text", "text": text}}, "isError": false}
	default:
		reply["error"] = map[string]any{"code": -32601, "message": "method not found"}
	}
	return reply
}

// httpToolServer is the test MCP server reached by URL, taking the token in serverTokenEnv.
type httpToolServer struct {
	record string
}

func (s httpToolServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+os.Getenv(serverTokenEnv) {
		http.Error(w, "bad token", http.StatusUnauthorized)
		return
	}
	var msg rpcMessage
	if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	reply := answerRPC(s.record, serverNormal, msg)
	if reply == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(reply)
}

// connector connects with mcpclient, as cmd/schematicx does.
type connector struct{}

func (connector) Connect(ctx context.Context, servers []mcpclient.Server) (engine.ToolClient, error) {
	client, err := mcpclient.Connect(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)), servers)
	if err != nil {
		return nil, err
	}
	return client, nil
}

// toolServer is where a test MCP server records what it got.
type toolServer struct {
	record string
}

func (s toolServer) calls(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(s.record, "calls"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Fields(string(data))
}

// pid is the pid the server program wrote, which is killed when the test ends.
func (s toolServer) pid(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(s.record, "pid"))
	if err != nil {
		t.Fatalf("the server program wrote no pid: %v", err)
	}
	pid, err := strconv.Atoi(string(data))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	return string(data)
}

// withServer configures the MCP server name on f's engine, and its Work to keep the servers' access from the agents as
// the binary's does, and names tools of it at f's station.
func withServer(t *testing.T, f fixture, name string, server config.MCPServer, tools ...string) {
	t.Helper()
	if f.engine.MCPServers == nil {
		f.engine.MCPServers = map[string]config.MCPServer{}
	}
	f.engine.MCPServers[name] = server
	hideServersAccess(t, f)
	f.engine.ToolServers = connector{}
	station := &f.engine.Definition.Current().Factories[0].Stations[0]
	for _, tool := range tools {
		station.Tools = append(station.Tools, factory.Tool{Name: name + "/" + tool})
	}
}

// programServer configures the test MCP server started as a program in mode as aws, given serverSecretEnv.
func programServer(t *testing.T, f fixture, mode string, tools ...string) toolServer {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	record := t.TempDir()
	withServer(t, f, "aws", config.MCPServer{Command: []string{self, toolServerArg, record, mode}, Env: []string{serverSecretEnv}},
		tools...)
	return toolServer{record: record}
}

// urlServer configures the test MCP server reached by URL as name, with its token in serverTokenEnv.
func urlServer(t *testing.T, f fixture, name string, tools ...string) toolServer {
	t.Helper()
	record := t.TempDir()
	server := httptest.NewServer(httpToolServer{record: record})
	t.Cleanup(server.Close)
	withServer(t, f, name, config.MCPServer{URL: server.URL, TokenEnv: serverTokenEnv}, tools...)
	return toolServer{record: record}
}

// runAgent makes f's station's agent, claude or codex, run script, finish and end its turn.
func runAgent(t *testing.T, f fixture, codex bool, script string) {
	t.Helper()
	if codex {
		station := &f.engine.Definition.Current().Factories[0].Stations[0]
		tools := station.Tools
		codexStation(f, "")
		station.Tools = append(station.Tools, tools...)
		fakeCodex(t, script+"\nfinish_ok\ncat '"+testdataPath(t, "codex/success.jsonl")+"'")
		return
	}
	fakeClaude(t, f.engine, script)
}

// answer is the text and error flag of the tools/call answer the agent wrote to path.
func answer(t *testing.T, path string) (string, bool) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the agent wrote no answer: %v", err)
	}
	var a struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal(data, &a); err != nil || len(a.Result.Content) != 1 {
		t.Fatalf("answer %s: %v", data, err)
	}
	return a.Result.Content[0].Text, a.Result.IsError
}

// listedNames are the tool names of the tools/list answer the agent wrote to path.
func listedNames(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the agent wrote no tool list: %v", err)
	}
	var a struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(data, &a); err != nil {
		t.Fatalf("tool list %s: %v", data, err)
	}
	var names []string
	for _, tool := range a.Result.Tools {
		names = append(names, tool.Name)
	}
	return names
}

// serverNames are the listed names of the aws server's tools in the tools/list answer the agent wrote to path, sorted.
func serverNames(t *testing.T, path string) []string {
	t.Helper()
	var names []string
	for _, name := range listedNames(t, path) {
		if strings.HasPrefix(name, "aws__") {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

func wantRun(t *testing.T, f fixture, status factory.Status) *factory.Run {
	t.Helper()
	d := detail(t, f.store)
	if d.Run == nil || d.Run.Status != status {
		t.Fatalf("run = %+v, want %s", d.Run, status)
	}
	return d.Run
}
