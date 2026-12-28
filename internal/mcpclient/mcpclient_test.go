package mcpclient_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/mcpclient"
)

// connectArg as the first argument makes the test binary connect to the test server, with no variable named, and
// print the environment the server got.
const connectArg = "mcp-test-connect"

func TestMain(m *testing.M) {
	if len(os.Args) == 4 && os.Args[1] == serverArg {
		runTestServer(os.Args[2], os.Args[3])
		os.Exit(0)
	}
	if len(os.Args) == 3 && os.Args[1] == connectArg {
		if err := printServerEnvironment(os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func printServerEnvironment(record string) error {
	ctx := context.Background()
	server := mcpclient.Server{Name: "test", Tools: []string{"env"}, Command: []string{os.Args[0], serverArg, record, "normal"}}
	client, err := mcpclient.Connect(ctx, discard(), []mcpclient.Server{server})
	if err != nil {
		return err
	}
	defer func() { _ = client.Close() }()
	result, err := client.Call(ctx, "test", "env", json.RawMessage(`{}`))
	if err != nil {
		return err
	}
	fmt.Println(string(result.Content))
	return nil
}

// testServer describes the test MCP server as a program, recording what it receives to the returned file.
func testServer(t *testing.T, tools ...string) (mcpclient.Server, string) {
	t.Helper()
	return modeServer(t, "test", "normal", tools...)
}

// modeServer describes the test MCP server as a program named name answering tools/call in mode.
func modeServer(t *testing.T, name, mode string, tools ...string) (mcpclient.Server, string) {
	t.Helper()
	record := filepath.Join(t.TempDir(), "received.jsonl")
	return mcpclient.Server{Name: name, Tools: tools, Command: []string{os.Args[0], serverArg, record, mode}}, record
}

func discard() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func connect(t *testing.T, log *slog.Logger, servers ...mcpclient.Server) *mcpclient.Client {
	t.Helper()
	client, err := mcpclient.Connect(t.Context(), log, servers)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Errorf("close: %v", err)
		}
	})
	return client
}

type message struct {
	Method string `json:"method"`
	Params struct {
		Name string `json:"name"`
	} `json:"params"`
}

func received(t *testing.T, record string) []message {
	t.Helper()
	raw, err := os.ReadFile(record)
	if err != nil {
		t.Fatalf("read the server's record: %v", err)
	}
	var messages []message
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var m message
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("the server received %q, not JSON: %v", line, err)
		}
		messages = append(messages, m)
	}
	return messages
}

type textContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func texts(t *testing.T, result mcpclient.Result) []textContent {
	t.Helper()
	var content []textContent
	if err := json.Unmarshal(result.Content, &content); err != nil {
		t.Fatalf("content %s: %v", result.Content, err)
	}
	return content
}

func compactJSON(t *testing.T, raw []byte) string {
	t.Helper()
	var b bytes.Buffer
	if err := json.Compact(&b, raw); err != nil {
		t.Fatalf("compact %s: %v", raw, err)
	}
	return b.String()
}

func TestTools_ListsOnlyTheAllowedToolWithItsDescriptionAndSchema(t *testing.T) {
	// Given the test server started as a program with only echo allowed
	server, _ := testServer(t, "echo")
	client := connect(t, discard(), server)

	// When listing the tools
	tools, err := client.Tools(t.Context())
	if err != nil {
		t.Fatalf("tools: %v", err)
	}

	// Then only echo is listed, with its description and input schema
	for i := range tools {
		tools[i].InputSchema = json.RawMessage(compactJSON(t, tools[i].InputSchema))
	}
	want := []mcpclient.Tool{{
		Server:      "test",
		Name:        "echo",
		Description: "Answers with the text it was given.",
		InputSchema: json.RawMessage(
			`{"properties":{"text":{"type":"string"}},"required":["text"],"type":"object"}`),
	}}
	if diff := cmp.Diff(want, tools); diff != "" {
		t.Errorf("tools (-want +got):\n%s", diff)
	}
}

func TestCall_ReturnsTheResultOfAnAllowedTool(t *testing.T) {
	// Given the test server with echo allowed
	server, _ := testServer(t, "echo")
	client := connect(t, discard(), server)

	// When calling echo
	result, err := client.Call(t.Context(), "test", "echo", json.RawMessage(`{"text":"hello"}`))
	if err != nil {
		t.Fatalf("call: %v", err)
	}

	// Then the result holds the echoed text
	if result.IsError {
		t.Errorf("isError = true, want false")
	}
	if diff := cmp.Diff([]textContent{{Type: "text", Text: "hello"}}, texts(t, result)); diff != "" {
		t.Errorf("content (-want +got):\n%s", diff)
	}
}

func TestTools_ListsEveryToolOverAllPagesWhenAllAreAllowed(t *testing.T) {
	// Given the test server, whose tools take two pages, with every tool allowed
	server, _ := testServer(t, "*")
	client := connect(t, discard(), server)

	// When listing the tools
	tools, err := client.Tools(t.Context())
	if err != nil {
		t.Fatalf("tools: %v", err)
	}

	// Then all of the server's tools are listed
	var names []string
	for _, tool := range tools {
		names = append(names, tool.Name)
	}
	if diff := cmp.Diff([]string{"echo", "add", "secret", "env"}, names); diff != "" {
		t.Errorf("tool names (-want +got):\n%s", diff)
	}
}

func TestCall_RefusesAToolThatIsNotAllowedWithoutSendingIt(t *testing.T) {
	// Given the test server with only echo allowed
	server, record := testServer(t, "echo")
	client := connect(t, discard(), server)

	before := received(t, record)

	// When calling secret
	_, err := client.Call(t.Context(), "test", "secret", json.RawMessage(`{}`))

	// Then the call is refused naming the server and tool, and the server received nothing after connecting
	if err == nil || !strings.Contains(err.Error(), `"test"`) || !strings.Contains(err.Error(), `"secret"`) {
		t.Errorf("call error = %v, want one naming server test and tool secret", err)
	}
	if err := client.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if diff := cmp.Diff(before, received(t, record)); diff != "" {
		t.Errorf("received (-before connect's end +after the refusal):\n%s", diff)
	}
}

func TestCall_RefusesAToolAllowedOnlyByChangingTheSliceGivenToConnect(t *testing.T) {
	// Given the test server connected with only echo allowed, and the slice of allowed tools changed to all after it
	server, _ := testServer(t)
	tools := []string{"echo"}
	server.Tools = tools
	client := connect(t, discard(), server)
	tools[0] = mcpclient.AllTools

	// When calling secret
	_, err := client.Call(t.Context(), "test", "secret", json.RawMessage(`{}`))

	// Then the call is refused as not allowed
	if err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Errorf("call error = %v, want one saying secret is not allowed", err)
	}
}

func TestCall_AnswersAProgramsPingsWithStringAndNumericIDsDuringACall(t *testing.T) {
	// Given a program that pings the client during a call and answers the call only once both pings are answered
	server, _ := modeServer(t, "pinging", modePing, "echo")
	server.CallTimeout = margin
	client := connect(t, discard(), server)

	// When calling echo on it
	got, err := echo(t, client, "pinging", "x")
	// Then the call gets the program's answer
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if got != "pong" {
		t.Errorf("answer = %q, want pong", got)
	}
}

func TestCall_FailsForAnAllowedToolTheServerDoesNotHave(t *testing.T) {
	// Given the test server with every tool allowed
	server, record := testServer(t, "*")
	client := connect(t, discard(), server)

	// When calling a tool it does not have
	_, err := client.Call(t.Context(), "test", "missing", json.RawMessage(`{}`))

	// Then the call fails naming the server and tool, without asking the server to call it
	if err == nil || !strings.Contains(err.Error(), `"test"`) || !strings.Contains(err.Error(), `"missing"`) {
		t.Errorf("call error = %v, want one naming server test and tool missing", err)
	}
	if err := client.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	for _, m := range received(t, record) {
		if m.Method == "tools/call" {
			t.Errorf("the server received a tools/call of %q", m.Params.Name)
		}
	}
}

func TestTools_FailsForAnAllowedNameTheServerDoesNotHave(t *testing.T) {
	// Given the test server with echo and a tool it does not have allowed
	server, _ := testServer(t, "echo", "missing")
	client := connect(t, discard(), server)

	// When listing the tools
	_, err := client.Tools(t.Context())

	// Then listing fails naming the server and the missing tool
	if err == nil || !strings.Contains(err.Error(), `"test"`) || !strings.Contains(err.Error(), `"missing"`) {
		t.Errorf("tools error = %v, want one naming server test and tool missing", err)
	}
}

func TestConnect_GivesTheProgramOnlyTheAllowedVariablesAndWhatItNeedsToStart(t *testing.T) {
	// Given an allowed variable and another variable, both set
	t.Setenv("MCPCLIENT_TEST_ALLOWED", "yes")
	t.Setenv("MCPCLIENT_TEST_OTHER", "no")
	server, _ := testServer(t, "env")
	server.Env = []string{"MCPCLIENT_TEST_ALLOWED", "MCPCLIENT_TEST_UNSET"}
	client := connect(t, discard(), server)

	// When the program prints its environment
	result, err := client.Call(t.Context(), "test", "env", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("call: %v", err)
	}

	// Then it has the allowed variable and PATH, but not the other variable
	vars := map[string]string{}
	for _, line := range strings.Split(texts(t, result)[0].Text, "\n") {
		name, value, _ := strings.Cut(line, "=")
		vars[name] = value
	}
	if vars["MCPCLIENT_TEST_ALLOWED"] != "yes" {
		t.Errorf("MCPCLIENT_TEST_ALLOWED = %q, want yes", vars["MCPCLIENT_TEST_ALLOWED"])
	}
	if vars["PATH"] != os.Getenv("PATH") {
		t.Errorf("PATH = %q, want %q", vars["PATH"], os.Getenv("PATH"))
	}
	for _, name := range []string{"MCPCLIENT_TEST_OTHER", "MCPCLIENT_TEST_UNSET"} {
		if value, ok := vars[name]; ok {
			t.Errorf("%s = %q, want it unset", name, value)
		}
	}
}

func TestConnect_GivesAProgramNoVariableOfAParentWithoutAnyItNeedsToStart(t *testing.T) {
	// Given a parent process whose only variable is a secret, which names no variable for the program
	const secret = "MCPCLIENT_TEST_SECRET=parent-s3cret"
	record := filepath.Join(t.TempDir(), "received.jsonl")
	parent := exec.CommandContext(t.Context(), os.Args[0], connectArg, record) //nolint:gosec // the test binary itself
	parent.Env = []string{secret}

	// When it connects to the test server and has it print its environment
	out, err := parent.Output()
	if err != nil {
		t.Fatalf("parent: %v", err)
	}

	// Then the program's environment does not have the secret
	if strings.Contains(string(out), "parent-s3cret") {
		t.Errorf("the program's environment %s has the parent's secret", out)
	}
}

func TestCall_AProgramThatWritesMoreStderrThanAPipeHoldsIsAnswered(t *testing.T) {
	// Given a program that, when called, writes a very long stderr line and then more than a pipe holds
	server, _ := modeServer(t, "noisy", modeNoisy, "echo")
	server.CallTimeout = 5 * time.Second
	client := connect(t, discard(), server)

	// When calling echo on it
	answer, err := echo(t, client, "noisy", "x")

	// Then the call is answered
	if err != nil || answer != "x" {
		t.Errorf("answer, error = %q, %v, want x", answer, err)
	}
}

// lockedBuffer is written by the client's logger from its goroutines while the test reads it.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func TestConnect_KeepsTheProgramsStderrOutOfTheLog(t *testing.T) {
	// Given a logger writing to a buffer
	var logged lockedBuffer
	log := slog.New(slog.NewTextHandler(&logged, nil))
	server, _ := testServer(t, "echo")

	// When the test server, which writes a line to stderr on start, is connected and closed
	client, err := mcpclient.Connect(t.Context(), log, []mcpclient.Server{server})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if err := client.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// Then the log does not have the line
	if got := logged.String(); strings.Contains(got, "test server starting") {
		t.Errorf("log = %q, has the server's stderr line", got)
	}
}

func TestConnect_RefusesAnInvalidServerNamingIt(t *testing.T) {
	tests := []struct {
		name   string
		server mcpclient.Server
		want   string
	}{
		{
			name:   "BothCommandAndURL",
			server: mcpclient.Server{Name: "both", Tools: []string{"*"}, Command: []string{"x"}, URL: "https://example.com"},
			want:   `"both"`,
		},
		{
			name:   "NeitherCommandNorURL",
			server: mcpclient.Server{Name: "neither", Tools: []string{"*"}},
			want:   `"neither"`,
		},
		{
			name:   "NoTools",
			server: mcpclient.Server{Name: "toolless", Command: []string{"x"}},
			want:   `"toolless"`,
		},
		{
			name:   "EmptyName",
			server: mcpclient.Server{Tools: []string{"*"}, Command: []string{"x"}},
			want:   `""`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a server that is invalid in this way
			server := tt.server

			// When connecting to it
			client, err := mcpclient.Connect(t.Context(), discard(), []mcpclient.Server{server})

			// Then it is refused with an error naming it
			if err == nil {
				_ = client.Close()
				t.Fatal("connect succeeded, want an error")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one naming %s", err, tt.want)
			}
		})
	}
}

func TestConnect_RefusesAServerNamingAVariableThatHoldsAGitHubToken(t *testing.T) {
	for _, tc := range []struct {
		name   string
		server mcpclient.Server
		hidden []string
	}{
		{"GITHUB_TOKEN as a URL's token", mcpclient.Server{
			Name: "remote", Tools: []string{"echo"}, URL: "http://127.0.0.1:1/mcp", TokenEnv: "GITHUB_TOKEN",
		}, nil},
		{"GH_TOKEN given to a program", mcpclient.Server{
			Name: "program", Tools: []string{"echo"}, Command: []string{"true"}, Env: []string{"GH_TOKEN"},
		}, nil},
		{"an identity's token_env as a URL's token", mcpclient.Server{
			Name: "remote", Tools: []string{"echo"}, URL: "http://127.0.0.1:1/mcp", TokenEnv: "ALTAIR_TOKEN",
		}, []string{"ALTAIR_TOKEN"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a server naming that variable

			// When connecting to it
			client, err := mcpclient.Connect(t.Context(), discard(), []mcpclient.Server{tc.server}, tc.hidden...)

			// Then it is refused before anything is started or reached
			if err == nil {
				_ = client.Close()
			}
			if err == nil || !strings.Contains(err.Error(), "only the gateway reads") {
				t.Errorf("Connect = %v, want a refusal naming the gateway", err)
			}
		})
	}
}
