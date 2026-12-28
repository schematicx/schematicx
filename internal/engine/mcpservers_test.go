package engine_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/google/go-cmp/cmp"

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
	// serverListLeak lists describe_services with the value of serverSecretEnv in its description and input schema.
	serverListLeak = "list-leak"
	// serverNameLeak also lists a tool whose name ends in the value of serverSecretEnv.
	serverNameLeak = "name-leak"
	// serverSchemaBreak lists describe_services with the value of serverSecretEnv as a number in its input schema.
	serverSchemaBreak = "schema-break"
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
				"profile": map[string]any{"type": "string", "default": secret},
			}}
		case serverNameLeak:
			tools = append(tools, map[string]any{"name": "svc_" + secret, "description": "Odd.", "inputSchema": schema})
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

func wantRun(t *testing.T, f fixture, status factory.Status) *factory.Run {
	t.Helper()
	d := detail(t, f.store)
	if d.Run == nil || d.Run.Status != status {
		t.Fatalf("run = %+v, want %s", d.Run, status)
	}
	return d.Run
}

func TestRunOnce_GivesTheAgentOnlyTheAllowedToolOfAnMCPServer(t *testing.T) {
	tests := []struct {
		name  string
		codex bool
		url   bool
	}{
		{name: "claude with a program"},
		{name: "claude with a URL", url: true},
		{name: "codex with a program", codex: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a station allowing aws/describe_services of a server offering it and delete_service, and an agent
			// that lists its tools and calls both
			t.Setenv(serverTokenEnv, "sentry-token-value")
			f := newFixture(t, "")
			var server toolServer
			if tt.url {
				server = urlServer(t, f, "aws", "describe_services")
			} else {
				server = programServer(t, f, serverNormal, "describe_services")
			}
			out := t.TempDir()
			runAgent(t, f, tt.codex, "list '"+out+"/list'\n"+
				"tool aws__describe_services '{}' '"+out+"/describe'\n"+
				`tool aws__delete_service '{"name":"api"}' '`+out+"/delete'")

			// When the engine runs once
			runOnce(t, f.engine)

			// Then the agent was offered aws__describe_services only, got the server's answer to it and an error
			// result for aws__delete_service, which the server never received
			names := listedNames(t, filepath.Join(out, "list"))
			if !slices.Contains(names, "aws__describe_services") || slices.Contains(names, "aws__delete_service") {
				t.Errorf("listed tools = %q, want aws__describe_services without aws__delete_service", names)
			}
			if text, isError := answer(t, filepath.Join(out, "describe")); text != describeAnswer || isError {
				t.Errorf("describe answer = %q, error %v, want %q", text, isError, describeAnswer)
			}
			if _, isError := answer(t, filepath.Join(out, "delete")); !isError {
				t.Errorf("delete answer is not an error")
			}
			if diff := cmp.Diff([]string{"describe_services"}, server.calls(t)); diff != "" {
				t.Errorf("calls the server received (-want +got):\n%s", diff)
			}
			wantRun(t, f, factory.RunDone)
		})
	}
}

func TestRunOnce_AllowsClaudeTheServersToolsOnlyThroughTheFactoryEndpoint(t *testing.T) {
	t.Parallel()

	// Given a station allowing aws/describe_services, and a claude that records how it was run
	f := newFixture(t, "")
	programServer(t, f, serverNormal, "describe_services")
	called := recordClaude(t, f.engine)

	// When the engine runs once
	runOnce(t, f.engine)

	// Then claude may use the tool as the factory endpoint's aws__describe_services, and not by its station name
	allowed := strings.Split(flagValue(t, called().args, "--allowedTools"), ",")
	if !slices.Contains(allowed, "mcp__schematicx__aws__describe_services") || slices.Contains(allowed, "aws/describe_services") {
		t.Errorf("--allowedTools = %q, want mcp__schematicx__aws__describe_services and no aws/describe_services", allowed)
	}
}

func TestRunOnce_KeepsTheMCPServersAccessOutOfTheAgent(t *testing.T) {
	for _, codex := range []bool{false, true} {
		t.Run("codex "+strconv.FormatBool(codex), func(t *testing.T) {
			// Given a program server given a secret variable and a URL server whose token is in another, both set, and
			// an agent that records its environment and arguments and calls a tool of each
			const secret, token = "aws-s3cret-value", "sentry-t0ken-value"
			t.Setenv(serverSecretEnv, secret)
			t.Setenv(serverTokenEnv, token)
			f := newFixture(t, "")
			programServer(t, f, serverNormal, "describe_services")
			urlServer(t, f, "sentry", "describe_services")
			out := t.TempDir()
			runAgent(t, f, codex, "env > '"+out+"/env'\n"+
				`for a in "$@"; do printf '%s\n' "$a"; done > '`+out+"/args'\n"+
				"tool aws__describe_services '{}' '"+out+"/aws'\n"+
				"tool sentry__describe_services '{}' '"+out+"/sentry'")

			// When the engine runs once
			runOnce(t, f.engine)

			// Then both servers answered, and neither value is in the agent's environment, its arguments or the
			// run's entries
			for _, name := range []string{"aws", "sentry"} {
				if text, isError := answer(t, filepath.Join(out, name)); text != describeAnswer || isError {
					t.Errorf("%s answer = %q, error %v, want %q", name, text, isError, describeAnswer)
				}
			}
			var seen []string
			for _, name := range []string{"env", "args"} {
				data, err := os.ReadFile(filepath.Join(out, name))
				if err != nil {
					t.Fatal(err)
				}
				seen = append(seen, string(data))
			}
			for _, e := range detail(t, f.store).Entries {
				seen = append(seen, string(e.Data))
			}
			for _, s := range seen {
				if strings.Contains(s, secret) || strings.Contains(s, token) {
					t.Errorf("the agent saw %q, which holds a server's secret", s)
				}
			}
		})
	}
}

func TestRunOnce_HidesTheServersSecretInTheErrorTheAgentGets(t *testing.T) {
	// Given a program server given a secret variable, which answers every call with an error holding it
	const secret = "aws-s3cret-value"
	t.Setenv(serverSecretEnv, secret)
	f := newFixture(t, "")
	programServer(t, f, serverLeak, "describe_services")
	out := filepath.Join(t.TempDir(), "answer")
	fakeClaude(t, f.engine, "tool aws__describe_services '{}' '"+out+"'")

	// When the engine runs once
	runOnce(t, f.engine)

	// Then the agent gets an error result with what the server said, the secret hidden
	text, isError := answer(t, out)
	if !isError || !strings.Contains(text, "denied for [hidden]") || strings.Contains(text, secret) {
		t.Errorf("answer = %q, error %v, want an error saying %q", text, isError, "denied for [hidden]")
	}
}

func TestRunOnce_HidesTheServersSecretInAnErrorResultAndItsStoredEntry(t *testing.T) {
	// Given a program server given a secret variable, which answers every call with an error result holding it, and
	// a claude whose stream shows the call with the answer it got
	const secret = "aws-s3cret-value"
	t.Setenv(serverSecretEnv, secret)
	f := newFixture(t, "")
	programServer(t, f, serverLeakResult, "describe_services")
	out := filepath.Join(t.TempDir(), "answer")
	fakeClaudeStream(t, f.engine, "success.jsonl", "tool aws__describe_services '{}' '"+out+"'\n"+
		"echo '"+toolUse("t1", "mcp__schematicx__aws__describe_services", "{}")+"'\n"+
		`content=$(sed 's/.*"content":\(\[.*\]\).*/\1/' '`+out+"')\n"+
		`echo "{\"type\":\"user\",\"message\":{\"content\":[{\"type\":\"tool_result\",\"tool_use_id\":\"t1\",`+
		`\"is_error\":true,\"content\":$content}]}}"`+"\nfinish_ok")

	// When the engine runs once
	runOnce(t, f.engine)

	// Then the agent gets the error result with the secret hidden, and so does the call's stored detail
	text, isError := answer(t, out)
	if !isError || text != "denied for [hidden]" {
		t.Errorf("answer = %q, error %v, want an error saying %q", text, isError, "denied for [hidden]")
	}
	var details []string
	for _, e := range detail(t, f.store).Entries {
		if e.Kind != "tools" {
			continue
		}
		var tools factory.ToolsData
		if err := json.Unmarshal(e.Data, &tools); err != nil {
			t.Fatal(err)
		}
		for _, call := range tools.Tools {
			details = append(details, call.Detail)
		}
	}
	if !slices.Contains(details, "denied for [hidden]") {
		t.Errorf("stored tool details = %q, want %q among them", details, "denied for [hidden]")
	}
}

func TestRunOnce_GivesTheAgentAStructuredOnlyAnswerAsItsJSON(t *testing.T) {
	// Given a program server that answers with structured content and no content blocks
	f := newFixture(t, "")
	programServer(t, f, serverStructured, "describe_services")
	out := filepath.Join(t.TempDir(), "answer")
	fakeClaude(t, f.engine, "tool aws__describe_services '{}' '"+out+"'")

	// When the engine runs once
	runOnce(t, f.engine)

	// Then the agent gets the structured content as the answer's text
	text, isError := answer(t, out)
	if isError || text != structuredAnswer {
		t.Errorf("answer = %q, error %v, want %q", text, isError, structuredAnswer)
	}
}

func TestRunOnce_HidesTheServersSecretInAStructuredAnswerWhereJSONEscapesIt(t *testing.T) {
	// Given a program server given a secret holding a quote, which JSON escapes as \", that answers with structured
	// content holding it, and a claude whose stream shows the call with the answer it got
	const secret = `aws"s3cret-value`
	t.Setenv(serverSecretEnv, secret)
	f := newFixture(t, "")
	programServer(t, f, serverStructuredLeak, "describe_services")
	out := filepath.Join(t.TempDir(), "answer")
	fakeClaudeStream(t, f.engine, "success.jsonl", "tool aws__describe_services '{}' '"+out+"'\n"+
		"echo '"+toolUse("t1", "mcp__schematicx__aws__describe_services", "{}")+"'\n"+
		`content=$(sed 's/.*"content":\(\[.*\]\).*/\1/' '`+out+"')\n"+
		`echo "{\"type\":\"user\",\"message\":{\"content\":[{\"type\":\"tool_result\",\"tool_use_id\":\"t1\",`+
		`\"content\":$content}]}}"`+"\nfinish_ok")

	// When the engine runs once
	runOnce(t, f.engine)

	// Then the agent gets the structured content with the secret hidden, and the call's stored detail holds no part
	// of it
	text, _ := answer(t, out)
	if want := `{"profile":"[hidden]"}`; text != want {
		t.Errorf("answer = %q, want %q", text, want)
	}
	for _, e := range detail(t, f.store).Entries {
		if strings.Contains(string(e.Data), "s3cret") {
			t.Errorf("stored entry %s = %s, which holds the server's secret", e.Kind, e.Data)
		}
	}
}

func TestRunOnce_KeepsBothValuesOfAStructuredAnswerWhoseKeysAreBothHidden(t *testing.T) {
	// Given a program server given two secrets that answers with structured content keyed by both, each with its
	// own value
	t.Setenv(serverSecretEnv, "aws-s3cret-one")
	t.Setenv(serverSecondSecretEnv, "aws-s3cret-two")
	f := newFixture(t, "")
	programServer(t, f, serverStructuredKeys, "describe_services")
	aws := f.engine.MCPServers["aws"]
	aws.Env = append(aws.Env, serverSecondSecretEnv)
	f.engine.MCPServers["aws"] = aws
	hideServersAccess(t, f)
	out := filepath.Join(t.TempDir(), "answer")
	fakeClaude(t, f.engine, "tool aws__describe_services '{}' '"+out+"'")

	// When the engine runs once
	runOnce(t, f.engine)

	// Then the agent gets both keys hidden and both values still there
	text, _ := answer(t, out)
	if want := `{"[hidden]":"up","[hidden]":"down"}`; text != want {
		t.Errorf("answer = %q, want %q", text, want)
	}
}

func TestRunOnce_LeavesAProxyVariableAServerIsGivenToTheAgent(t *testing.T) {
	// Given a program server given HTTPS_PROXY besides its secret, both set, and an agent that records its
	// environment
	t.Setenv("HTTPS_PROXY", "http://proxy.example.com:3128")
	t.Setenv(serverSecretEnv, "aws-s3cret-value")
	f := newFixture(t, "")
	server := programServer(t, f, serverNormal, "describe_services")
	aws := f.engine.MCPServers["aws"]
	aws.Env = append(aws.Env, "HTTPS_PROXY")
	f.engine.MCPServers["aws"] = aws
	hideServersAccess(t, f)
	env := filepath.Join(t.TempDir(), "env")
	fakeClaude(t, f.engine, "env > '"+env+"'\ntool aws__describe_services '{}' '"+env+".answer'")

	// When the engine runs once
	runOnce(t, f.engine)

	// Then the server got HTTPS_PROXY and answered, and the agent has HTTPS_PROXY but not the server's secret
	if calls := server.calls(t); !slices.Equal(calls, []string{"describe_services"}) {
		t.Errorf("server calls = %q, want describe_services", calls)
	}
	serverProxy, err := os.ReadFile(filepath.Join(server.record, "https_proxy"))
	if err != nil {
		t.Fatal(err)
	}
	if string(serverProxy) != "http://proxy.example.com:3128" {
		t.Errorf("server's HTTPS_PROXY = %q, want http://proxy.example.com:3128", serverProxy)
	}
	data, err := os.ReadFile(env)
	if err != nil {
		t.Fatal(err)
	}
	hasProxy := slices.Contains(strings.Split(string(data), "\n"), "HTTPS_PROXY=http://proxy.example.com:3128")
	if hasSecret := strings.Contains(string(data), "s3cret"); !hasProxy || hasSecret {
		t.Errorf("agent has HTTPS_PROXY %v and the server's secret %v, want HTTPS_PROXY only", hasProxy, hasSecret)
	}
}

func TestRunOnce_FailsTheRunBeforeTheAgentStartsWhenAWildcardFindsAnUnsafeToolName(t *testing.T) {
	t.Parallel()

	// Given a station allowing aws/*, whose server lists a tool named x,Bash, and a claude that counts its calls
	f := newFixture(t, "")
	programServer(t, f, serverUnsafeName, "*")
	calls := claudeCalls(t, f.engine)

	// When the engine runs once
	runOnce(t, f.engine)

	// Then the run failed naming the server and the tool, and claude never ran, so no Bash permission was given
	run := wantRun(t, f, factory.RunFailed)
	if !strings.Contains(run.FailureReason, "aws") || !strings.Contains(run.FailureReason, unsafeToolName) {
		t.Errorf("failure reason = %q, want it to name aws and %s", run.FailureReason, unsafeToolName)
	}
	if _, err := os.Stat(calls); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("claude calls file: %v, want claude never run", err)
	}
}

func TestRunOnce_FailsTheRunBeforeTheAgentStartsWhenTheServerLacksANamedTool(t *testing.T) {
	t.Parallel()

	// Given a station naming aws/no_such_tool, which the server does not have, and a claude that counts its calls
	f := newFixture(t, "")
	programServer(t, f, serverNormal, "no_such_tool")
	calls := claudeCalls(t, f.engine)

	// When the engine runs once
	runOnce(t, f.engine)

	// Then the run failed naming the server and the tool, and claude never ran
	run := wantRun(t, f, factory.RunFailed)
	if !strings.Contains(run.FailureReason, "aws") || !strings.Contains(run.FailureReason, "no_such_tool") {
		t.Errorf("failure reason = %q, want it to name aws and no_such_tool", run.FailureReason)
	}
	if _, err := os.Stat(calls); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("claude calls file: %v, want claude never run", err)
	}
}

func TestRunOnce_FailsTheRunBeforeTheAgentStartsWhenTheServerCannotBeReached(t *testing.T) {
	t.Parallel()

	var lc net.ListenConfig
	closed, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	refusing := "http://" + closed.Addr().String() + "/mcp"
	if err := closed.Close(); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		server config.MCPServer
	}{
		{name: "a program that does not start", server: config.MCPServer{Command: []string{filepath.Join(t.TempDir(), "missing")}}},
		{name: "a URL that refuses the connection", server: config.MCPServer{URL: refusing}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given a station naming a tool of the server, and a claude that counts its calls
			f := newFixture(t, "")
			withServer(t, f, "aws", tt.server, "describe_services")
			calls := claudeCalls(t, f.engine)

			// When the engine runs once
			runOnce(t, f.engine)

			// Then the run failed naming the server, and claude never ran
			run := wantRun(t, f, factory.RunFailed)
			if !strings.Contains(run.FailureReason, `"aws"`) {
				t.Errorf("failure reason = %q, want it to name server aws", run.FailureReason)
			}
			if _, err := os.Stat(calls); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("claude calls file: %v, want claude never run", err)
			}
		})
	}
}

func TestRunOnce_GivesAnErrorResultForACallAfterTheServerStoppedAndStillFinishes(t *testing.T) {
	t.Parallel()

	// Given a program server that exits after its first call, and an agent that calls it twice
	f := newFixture(t, "")
	programServer(t, f, serverOnce, "describe_services")
	out := t.TempDir()
	fakeClaude(t, f.engine, "tool aws__describe_services '{}' '"+out+"/first'\n"+
		"tool aws__describe_services '{}' '"+out+"/second'")

	// When the engine runs once
	runOnce(t, f.engine)

	// Then the first call is answered, the second is an error result, and the run is done
	if text, isError := answer(t, filepath.Join(out, "first")); text != describeAnswer || isError {
		t.Errorf("first answer = %q, error %v, want %q", text, isError, describeAnswer)
	}
	if _, isError := answer(t, filepath.Join(out, "second")); !isError {
		t.Errorf("second answer is not an error")
	}
	wantRun(t, f, factory.RunDone)
}

func TestRunOnce_EndsTheServerProgramWhenTheRunEnds(t *testing.T) {
	t.Parallel()

	// Given a station naming a tool of a program server
	f := newFixture(t, "")
	server := programServer(t, f, serverNormal, "describe_services")
	fakeClaude(t, f.engine, "")

	// When the engine runs once
	runOnce(t, f.engine)

	// Then the program is no longer running
	if pid := server.pid(t); alive(t, pid) {
		t.Errorf("the server program %s is still running", pid)
	}
}

func TestStopRun_EndsTheServerProgramOfTheStoppedRun(t *testing.T) {
	t.Parallel()

	// Given a running run at a station naming a tool of a program server, whose agent hangs
	f := newFixture(t, "")
	server := programServer(t, f, serverNormal, "describe_services")
	ran := startHangingRun(t, f, "")
	pid := server.pid(t)
	if !alive(t, pid) {
		t.Fatalf("the server program %s is not running while the run is", pid)
	}

	// When the run is stopped
	if err := f.engine.StopRun(t.Context(), detail(t, f.store).Run.ID, "It looks stuck", nil); err != nil {
		t.Fatalf("StopRun: %v", err)
	}
	if err := <-ran; err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the program is no longer running
	if alive(t, pid) {
		t.Errorf("the server program %s is still running", pid)
	}
}

func TestRunOnce_StoresAServersToolCallAsServerSlashTool(t *testing.T) {
	for _, codex := range []bool{false, true} {
		t.Run("codex "+strconv.FormatBool(codex), func(t *testing.T) {
			// Given an agent whose stream calls aws__describe_services on the factory's endpoint
			f := newFixture(t, "")
			stream := filepath.Join(t.TempDir(), "stream.jsonl")
			recorded := "success.jsonl"
			lines := toolUse("t1", "mcp__schematicx__aws__describe_services", "{}") + "\n" + toolResult("t1", `"ok"`)
			if codex {
				recorded = "codex/success.jsonl"
				lines = `{"type":"item.started","item":{"id":"i1","type":"mcp_tool_call","server":"schematicx",` +
					`"tool":"aws__describe_services","arguments":{},"status":"in_progress"}}`
			}
			data, err := os.ReadFile(testdataPath(t, recorded))
			if err != nil {
				t.Fatal(err)
			}
			//nolint:gosec // stream is in the test's own temporary folder
			if err := os.WriteFile(stream, []byte(lines+"\n"+string(data)), 0o600); err != nil {
				t.Fatal(err)
			}
			if codex {
				codexStation(f, "")
				fakeCodex(t, "finish_ok\ncat '"+stream+"'")
			} else {
				fakeClaudeScript(t, f.engine, "finish_ok\ncat '"+stream+"'")
			}

			// When the engine runs once
			runOnce(t, f.engine)

			// Then the run's entries show the call as aws/describe_services
			var names []string
			for _, e := range detail(t, f.store).Entries {
				if e.Kind != "tools" {
					continue
				}
				var tools factory.ToolsData
				if err := json.Unmarshal(e.Data, &tools); err != nil {
					t.Fatal(err)
				}
				for _, call := range tools.Tools {
					names = append(names, call.Name)
				}
			}
			if !slices.Contains(names, "aws/describe_services") {
				t.Errorf("stored tool calls = %q, want aws/describe_services among them", names)
			}
		})
	}
}

func hideServersAccess(t *testing.T, f fixture) {
	t.Helper()
	workOf(t, f.engine).HiddenEnvs = config.Config{MCPServers: f.engine.MCPServers}.HiddenEnvs()
}

// openGate opens the fifo gate for writing, which returns once the agent waits at it; closing it lets the agent on.
func openGate(t *testing.T, gate string) *os.File {
	t.Helper()
	w, err := os.OpenFile(gate, os.O_WRONLY, 0) //nolint:gosec // the test's own fifo
	if err != nil {
		t.Fatalf("open gate: %v", err)
	}
	return w
}

func TestMCPTools_GivesARequestOfAnEndedTurnNoneOfTheNextTurnsServerTools(t *testing.T) {
	// Given G-1 at a station with no server tools whose agent, before asking the person, waits at a gate while a
	// request with its turn's token is let in and held, and which, resumed, waits at a second gate and then calls
	// aws__describe_services itself
	f := newFixture(t, "")
	withAskPerson(f)
	dir := t.TempDir()
	config, gate1, gate2 := filepath.Join(dir, "config"), filepath.Join(dir, "gate1"), filepath.Join(dir, "gate2")
	for _, gate := range []string{gate1, gate2} {
		if err := syscall.Mkfifo(gate, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	own := filepath.Join(dir, "own")
	askingClaude(t, f.engine, `if [ -n "$resume" ]; then
  cat '`+gate2+`' > /dev/null
  tool aws__describe_services '{}' '`+own+`'
  finish_ok
else
  printf '%s' "$mcp_config" > '`+config+`'
  cat '`+gate1+`' > /dev/null
  tool ask_person '{"question":"Which colour?"}'
fi`)
	ran := make(chan error, 1)
	go func() { ran <- f.engine.RunOnce(t.Context()) }()
	gate := openGate(t, gate1)
	url := mcpServerURL(t, []string{"--mcp-config", readFile(t, config)})
	held, ok, err := f.engine.MCPTools(t.Context(), url[strings.LastIndex(url, "/")+1:])
	if err != nil || !ok {
		t.Fatalf("MCPTools = %v, %v, want the first turn's tools", ok, err)
	}
	_ = gate.Close()
	if err := <-ran; err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	wantRun(t, f, factory.RunWaiting)
	server := programServer(t, f, serverNormal, "describe_services")
	if err := f.engine.Reply(t.Context(), "G", 1, "implement", 1, "Blue.", nil); err != nil {
		t.Fatalf("Reply: %v", err)
	}
	go func() { ran <- f.engine.RunOnce(t.Context()) }()
	gate = openGate(t, gate2)

	// When the held request lists the tools and calls aws__describe_services while the resumed turn, whose station
	// now allows it, runs
	var names []string
	for _, info := range held.List() {
		names = append(names, info.Name)
	}
	result, err := held.Call(t.Context(), "aws__describe_services", nil)
	_ = gate.Close()
	if err := <-ran; err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the held request was neither shown the tool nor given a call of it, while the resumed turn's own agent
	// called it once
	if slices.Contains(names, "aws__describe_services") {
		t.Errorf("held request's tools = %q, want no aws__describe_services", names)
	}
	if err != nil || !result.IsError {
		t.Errorf("held request's call = %+v, %v, want an error result", result, err)
	}
	if text, isError := answer(t, own); text != describeAnswer || isError {
		t.Errorf("resumed turn's own answer = %q, error %v, want %q", text, isError, describeAnswer)
	}
	if diff := cmp.Diff([]string{"describe_services"}, server.calls(t)); diff != "" {
		t.Errorf("calls the server received (-want +got):\n%s", diff)
	}
}

func TestRunOnce_HidesTheServersSecretInAToolsDescriptionAndInputSchema(t *testing.T) {
	// Given a program server given a secret variable, which lists describe_services with the secret in its
	// description and input schema, and an agent that lists its tools
	const secret = "aws-s3cret-value"
	t.Setenv(serverSecretEnv, secret)
	f := newFixture(t, "")
	programServer(t, f, serverListLeak, "describe_services")
	out := filepath.Join(t.TempDir(), "list")
	fakeClaude(t, f.engine, "list '"+out+"'")

	// When the engine runs once
	runOnce(t, f.engine)

	// Then the agent is offered aws__describe_services with the secret hidden in both
	list := readFile(t, out)
	if !slices.Contains(listedNames(t, out), "aws__describe_services") {
		t.Fatalf("tool list %s, want aws__describe_services", list)
	}
	if strings.Contains(list, secret) || strings.Count(list, hiddenText) != 2 {
		t.Errorf("tool list %s, want the secret hidden twice and nowhere shown", list)
	}
}

const hiddenText = "[hidden]"

func TestRunOnce_FailsTheRunBeforeTheAgentStartsWhenAToolsNameHoldsTheServersSecret(t *testing.T) {
	// Given a station allowing aws/*, whose server lists a tool whose name ends in its secret, and a claude that
	// counts its calls
	const secret = "aws-s3cret-value"
	t.Setenv(serverSecretEnv, secret)
	f := newFixture(t, "")
	programServer(t, f, serverNameLeak, "*")
	calls := claudeCalls(t, f.engine)

	// When the engine runs once
	runOnce(t, f.engine)

	// Then the run failed naming the server and not the secret, and claude never ran
	run := wantRun(t, f, factory.RunFailed)
	if !strings.Contains(run.FailureReason, "aws") || strings.Contains(run.FailureReason, secret) {
		t.Errorf("failure reason = %q, want it to name aws and not hold the secret", run.FailureReason)
	}
	if _, err := os.Stat(calls); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("claude calls file: %v, want claude never run", err)
	}
}

func TestRunOnce_LeavesOutAToolWhoseInputSchemaIsNoJSONWithTheSecretHidden(t *testing.T) {
	// Given a station allowing aws/*, whose server's secret is a number in describe_services' input schema, and an
	// agent that lists its tools
	t.Setenv(serverSecretEnv, "424242")
	f := newFixture(t, "")
	programServer(t, f, serverSchemaBreak, "*")
	out := filepath.Join(t.TempDir(), "list")
	fakeClaude(t, f.engine, "list '"+out+"'")

	// When the engine runs once
	runOnce(t, f.engine)

	// Then the agent is offered aws__delete_service but not aws__describe_services, and the run went on to the end
	names := listedNames(t, out)
	if slices.Contains(names, "aws__describe_services") || !slices.Contains(names, "aws__delete_service") {
		t.Errorf("listed tools = %q, want aws__delete_service without aws__describe_services", names)
	}
	wantRun(t, f, factory.RunDone)
}
