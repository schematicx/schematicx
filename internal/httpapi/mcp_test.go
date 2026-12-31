package httpapi_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/httpapi"
)

const mcpToken = "a-long-random-token-of-the-run-0123456789abcdef"

// newMCPServer serves the real router with work item G-1 at station implement of factory gizmo, whose running run
// has mcpToken as its MCP token. No session is signed in.
func newMCPServer(t *testing.T) fixture {
	t.Helper()
	f := newServer(t)
	f.engine.Definition = definition.Fixed(factory.Definition{Factories: []factory.Factory{{
		Key: "gizmo", Letter: "G",
		Stations: []factory.Station{{Name: "implement", Tools: []factory.Tool{{Name: "Edit"}}}},
	}}})
	insertWorkItem(t, f.store, factory.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: 7, Author: "octocat", CreatedAt: start,
		}, factory.InProgress),
		Title:   "Label the button",
		Station: "implement", CreatedAt: start,
	})
	issue, err := factory.NewEntry(factory.KindIssue, factory.IssueData{Title: "Label the button"}, start)
	if err != nil {
		t.Fatal(err)
	}
	runID, _, err := f.store.StartRun(t.Context(), "G", 1, start, issue)
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	sum := sha256.Sum256([]byte(mcpToken))
	if err := f.store.SetRunMCPTokenHash(t.Context(), runID, hex.EncodeToString(sum[:])); err != nil {
		t.Fatalf("set MCP token hash: %v", err)
	}
	return f
}

type mcpReply struct {
	status int
	header http.Header
	body   string
}

func postMCPAs(t *testing.T, f fixture, method, host, token, body string) mcpReply {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, f.server.URL+"/mcp/"+token, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if host != "" {
		req.Host = host
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := f.server.Client().Do(req)
	if err != nil {
		t.Fatalf("%s /mcp: %v", method, err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read /mcp: %v", err)
	}
	return mcpReply{status: resp.StatusCode, header: resp.Header, body: string(b)}
}

func postMCP(t *testing.T, f fixture, body string) mcpReply {
	t.Helper()
	return postMCPAs(t, f, http.MethodPost, "", mcpToken, body)
}

type rpcReply struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Code int `json:"code"`
	} `json:"error"`
}

// call posts one JSON-RPC request with id 1 and returns its decoded answer, failing unless it is HTTP 200.
func call(t *testing.T, f fixture, method, params string) rpcReply {
	t.Helper()
	body := `{"jsonrpc":"2.0","id":1,"method":"` + method + `"`
	if params != "" {
		body += `,"params":` + params
	}
	return decodeRPC(t, postMCP(t, f, body+"}"))
}

func decodeRPC(t *testing.T, r mcpReply) rpcReply {
	t.Helper()
	if r.status != http.StatusOK {
		t.Fatalf("status = %d, want 200; body %s", r.status, r.body)
	}
	var reply rpcReply
	if err := json.Unmarshal([]byte(r.body), &reply); err != nil {
		t.Fatalf("decode %s: %v", r.body, err)
	}
	return reply
}

func errorCode(reply rpcReply) int {
	if reply.Error == nil {
		return 0
	}
	return reply.Error.Code
}

type callResult struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	IsError bool `json:"isError"`
}

func callTool(t *testing.T, f fixture, params string) callResult {
	t.Helper()
	reply := call(t, f, "tools/call", params)
	if reply.Error != nil {
		t.Fatalf("tools/call answered error %d, want a result", reply.Error.Code)
	}
	var result callResult
	if err := json.Unmarshal(reply.Result, &result); err != nil {
		t.Fatalf("decode result %s: %v", reply.Result, err)
	}
	if len(result.Content) != 1 || result.Content[0].Type != "text" || result.Content[0].Text == "" {
		t.Fatalf("content = %+v, want one non-empty text", result.Content)
	}
	return result
}

func TestMCP_InitializeAnswersTheServerInfoAndTheToolsCapability(t *testing.T) {
	t.Parallel()

	// Given a running run with an MCP token
	f := newMCPServer(t)

	// When initializing with protocol version 2025-06-18
	reply := call(t, f, "initialize", `{"protocolVersion":"2025-06-18","capabilities":{},`+
		`"clientInfo":{"name":"claude","version":"1"}}`)

	// Then it answers the version, the server name schematicx and a tools capability, for id 1
	var result struct {
		ProtocolVersion string                     `json:"protocolVersion"`
		Capabilities    map[string]json.RawMessage `json:"capabilities"`
		ServerInfo      struct {
			Name string `json:"name"`
		} `json:"serverInfo"`
	}
	if err := json.Unmarshal(reply.Result, &result); err != nil {
		t.Fatalf("decode %s: %v", reply.Result, err)
	}
	if string(reply.ID) != "1" || reply.JSONRPC != "2.0" {
		t.Errorf("reply id %s jsonrpc %q, want 1 and 2.0", reply.ID, reply.JSONRPC)
	}
	if result.ProtocolVersion != "2025-06-18" || result.ServerInfo.Name != "schematicx" {
		t.Errorf("result = %+v, want protocol 2025-06-18 and server schematicx", result)
	}
	if _, ok := result.Capabilities["tools"]; !ok {
		t.Errorf("capabilities = %v, want tools", result.Capabilities)
	}
}

func TestMCP_PingAnswersAnEmptyObject(t *testing.T) {
	t.Parallel()

	// Given a running run with an MCP token
	f := newMCPServer(t)

	// When pinging
	reply := call(t, f, "ping", "")

	// Then the result is {}
	if string(reply.Result) != "{}" || reply.Error != nil {
		t.Errorf("result = %s, error = %+v, want {}", reply.Result, reply.Error)
	}
}

func TestMCP_ToolsListAnswersReportAndFinishWithTheirSchemas(t *testing.T) {
	t.Parallel()

	// Given a running run with an MCP token at a station whose only listed tool is Edit
	f := newMCPServer(t)

	// When listing the tools
	reply := call(t, f, "tools/list", "")

	// Then the tools are report, taking a progress string, and finish, taking a summary and a short phrase
	var result struct {
		Tools []struct {
			Name        string `json:"name"`
			InputSchema struct {
				Type       string                     `json:"type"`
				Properties map[string]json.RawMessage `json:"properties"`
			} `json:"inputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(reply.Result, &result); err != nil {
		t.Fatalf("decode %s: %v", reply.Result, err)
	}
	if len(result.Tools) != 2 || result.Tools[0].Name != "report" || result.Tools[1].Name != "finish" {
		t.Fatalf("tools = %+v, want report and finish", result.Tools)
	}
	report := result.Tools[0].InputSchema
	if _, ok := report.Properties["progress"]; report.Type != "object" || !ok {
		t.Errorf("report schema = %+v, want an object with progress", report)
	}
	finish := result.Tools[1].InputSchema
	_, hasSummary := finish.Properties["summary"]
	_, hasShort := finish.Properties["short"]
	if finish.Type != "object" || !hasSummary || !hasShort {
		t.Errorf("finish schema = %+v, want an object with summary and short", finish)
	}
}

func TestMCP_ToolsListOffersFetchDesignAtAStationThatListsIt(t *testing.T) {
	t.Parallel()

	// Given a running run with an MCP token at a station that lists Edit and fetch_design
	f := newMCPServer(t)
	f.engine.Definition.Current().Factories[0].Stations[0].Tools = []factory.Tool{{Name: "Edit"}, {Name: "fetch_design"}}

	// When listing the tools
	reply := call(t, f, "tools/list", "")

	// Then the tools are report, finish and fetch_design
	var result struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(reply.Result, &result); err != nil {
		t.Fatalf("decode %s: %v", reply.Result, err)
	}
	var names []string
	for _, tool := range result.Tools {
		names = append(names, tool.Name)
	}
	if diff := cmp.Diff([]string{"report", "finish", "fetch_design"}, names); diff != "" {
		t.Errorf("tools (-want +got):\n%s", diff)
	}
}

func TestMCP_ReportWithASentenceAnswersANonErrorResult(t *testing.T) {
	t.Parallel()

	// Given a running run with an MCP token
	f := newMCPServer(t)

	// When calling report with a sentence
	result := callTool(t, f, `{"name":"report","arguments":{"progress":"Writing the tests."}}`)

	// Then the result is not an error
	if result.IsError {
		t.Errorf("result = %+v, want not an error", result)
	}
}

func TestMCP_ReportWithoutAProgressSentenceAnswersAnErrorResult(t *testing.T) {
	t.Parallel()
	for _, args := range []string{`{"progress":""}`, `{"progress":"   "}`, `{}`} {
		t.Run(args, func(t *testing.T) {
			t.Parallel()

			// Given a running run with an MCP token
			f := newMCPServer(t)

			// When calling report without a sentence
			result := callTool(t, f, `{"name":"report","arguments":`+args+`}`)

			// Then the result is an error
			if !result.IsError {
				t.Errorf("result = %+v, want isError", result)
			}
		})
	}
}

func TestMCP_CallingAToolTheStationDoesNotOfferAnswersAnErrorResultNamingIt(t *testing.T) {
	t.Parallel()

	// Given a running run with an MCP token
	f := newMCPServer(t)

	// When calling open_pr, which the station does not offer
	result := callTool(t, f, `{"name":"open_pr","arguments":{}}`)

	// Then the result, not a JSON-RPC error, is an error naming open_pr
	if !result.IsError || !strings.Contains(result.Content[0].Text, "open_pr") {
		t.Errorf("result = %+v, want isError naming open_pr", result)
	}
}

func TestMCP_AnswersJSONRPCErrorsForMalformedMessages(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		body string
		want int
	}{
		{"malformed JSON", `{"jsonrpc":"2.0",`, -32700},
		{"a JSON array", `[{"jsonrpc":"2.0","id":1,"method":"ping"}]`, -32600},
		{"no jsonrpc", `{"id":1,"method":"ping"}`, -32600},
		{"no method", `{"jsonrpc":"2.0","id":1}`, -32600},
		{"an unknown method", `{"jsonrpc":"2.0","id":1,"method":"foo"}`, -32601},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Given a running run with an MCP token
			f := newMCPServer(t)

			// When posting the message
			reply := decodeRPC(t, postMCP(t, f, tc.body))

			// Then it answers the JSON-RPC error code
			if got := errorCode(reply); got != tc.want {
				t.Errorf("error code = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestMCP_ANotificationAnswers202WithAnEmptyBody(t *testing.T) {
	t.Parallel()

	// Given a running run with an MCP token
	f := newMCPServer(t)

	// When posting the initialized notification, which has no id
	r := postMCP(t, f, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)

	// Then it answers 202 with no body
	if r.status != http.StatusAccepted || r.body != "" {
		t.Errorf("answer = %d %q, want 202 and no body", r.status, r.body)
	}
}

func TestMCP_RefusesABodyOver100000Characters(t *testing.T) {
	t.Parallel()

	// Given a running run with an MCP token
	f := newMCPServer(t)

	// When posting a report of more than 100 000 characters
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"report","arguments":{"progress":"` +
		strings.Repeat("x", 100_000) + `"}}}`
	r := postMCP(t, f, body)

	// Then it answers 413
	if r.status != http.StatusRequestEntityTooLarge {
		t.Errorf("status = %d, want 413", r.status)
	}
}

func TestMCP_AcceptsABodyOf100000CharactersThatTakeMoreBytes(t *testing.T) {
	t.Parallel()

	// Given a running run with an MCP token
	f := newMCPServer(t)

	// When posting a ping whose id holds 50 000 two-byte characters, well under 100 000 characters in all
	body := `{"jsonrpc":"2.0","id":"` + strings.Repeat("é", 50_000) + `","method":"ping"}`
	r := postMCP(t, f, body)

	// Then it answers 200
	if r.status != http.StatusOK {
		t.Errorf("status = %d, want 200", r.status)
	}
}

func TestMCP_GetAnswers405AllowingPost(t *testing.T) {
	t.Parallel()

	// Given a running run with an MCP token
	f := newMCPServer(t)

	// When getting its endpoint
	r := postMCPAs(t, f, http.MethodGet, "", mcpToken, "")

	// Then it answers 405 with Allow: POST
	if r.status != http.StatusMethodNotAllowed || r.header.Get("Allow") != "POST" {
		t.Errorf("answer = %d Allow %q, want 405 Allow POST", r.status, r.header.Get("Allow"))
	}
}

func TestMCP_AnswersNotFoundForATokenWithoutARunningRun(t *testing.T) {
	t.Parallel()

	// Given a running run with an MCP token, and a second work item whose run has ended with its own token
	f := newMCPServer(t)
	insertWorkItem(t, f.store, factory.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: 8, Author: "octocat", CreatedAt: start,
		}, factory.InProgress),
		Title:   "Old",
		Station: "implement", CreatedAt: start,
	})
	issue, err := factory.NewEntry(factory.KindIssue, factory.IssueData{Title: "Old"}, start)
	if err != nil {
		t.Fatal(err)
	}
	endedID, _, err := f.store.StartRun(t.Context(), "G", 2, start, issue)
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	const endedToken = "the-token-of-a-run-that-has-ended-0123456789abcdef"
	sum := sha256.Sum256([]byte(endedToken))
	if err := f.store.SetRunMCPTokenHash(t.Context(), endedID, hex.EncodeToString(sum[:])); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.EndRun(t.Context(), endedID, factory.RunDone, "", start); err != nil {
		t.Fatalf("end run: %v", err)
	}
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	for _, tc := range []struct{ name, token string }{
		{"an unknown token", "not-a-token"},
		{"the token of an ended run", endedToken},
		{"the stored hash instead of the token", hex.EncodeToString(sum[:])},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// When pinging with the token
			r := postMCPAs(t, f, http.MethodPost, "", tc.token, ping)

			// Then it answers 404
			if r.status != http.StatusNotFound {
				t.Errorf("status = %d, want 404", r.status)
			}
		})
	}
}

func TestMCP_AnswersARunsTokenAtAnyHost(t *testing.T) {
	t.Parallel()

	// Given a running run with an MCP token
	f := newMCPServer(t)

	// When pinging its endpoint at a host name the engine does not listen on
	r := postMCPAs(t, f, http.MethodPost, "engine.internal:7243", mcpToken, `{"jsonrpc":"2.0","id":1,"method":"ping"}`)

	// Then it answers 200
	if r.status != http.StatusOK {
		t.Errorf("status = %d, want 200", r.status)
	}
}

func TestMCP_ToolsListOffersCommentPROnlyAtAStationThatListsIt(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		tools []factory.Tool
		want  []string
	}{
		{name: "not listed", tools: []factory.Tool{{Name: "Edit"}}, want: []string{"report", "finish"}},
		{
			name: "listed", tools: []factory.Tool{{Name: "Edit"}, {Name: "comment_pr"}},
			want: []string{"report", "finish", "comment_pr"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given a running run at a station with the case's tools
			f := newMCPServer(t)
			f.engine.Definition.Current().Factories[0].Stations[0].Tools = tt.tools

			// When listing the tools
			reply := call(t, f, "tools/list", "")

			// Then comment_pr is offered only when the station lists it
			var result struct {
				Tools []struct {
					Name string `json:"name"`
				} `json:"tools"`
			}
			if err := json.Unmarshal(reply.Result, &result); err != nil {
				t.Fatalf("decode %s: %v", reply.Result, err)
			}
			var names []string
			for _, tool := range result.Tools {
				names = append(names, tool.Name)
			}
			if diff := cmp.Diff(tt.want, names); diff != "" {
				t.Errorf("tools (-want +got):\n%s", diff)
			}
		})
	}
}

// listedTools answers the names tools/list gives the connection whose bearer token is bearer.
func listedTools(c oauthClient, bearer string) []string {
	c.t.Helper()
	reply := c.postMCP("/mcp", bearer, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	var rpc rpcReply
	reply.decode(c.t, &rpc)
	var list struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(rpc.Result, &list); err != nil {
		c.t.Fatalf("tools/list = %s: %v", reply.body, err)
	}
	var names []string
	for _, tool := range list.Tools {
		names = append(names, tool.Name)
	}
	return names
}

func TestFactoryMCP_PausesTheEngineForAConnectionGivenPause(t *testing.T) {
	t.Parallel()

	// Given a connection named "My laptop" given pause
	c := newOAuthServer(t)
	token := c.connectWith([]string{"pause"})

	// When it lists its tools and calls pause
	listed := listedTools(c, token)
	result := c.callWith(token, "pause", `{"reason":"Updating the factory"}`)

	// Then pause is listed, the call succeeds, and the engine is paused by the connection for the reason
	if diff := cmp.Diff([]string{"pause"}, listed); diff != "" {
		t.Errorf("tools/list (-want +got):\n%s", diff)
	}
	if result.IsError {
		t.Fatalf("pause = error %q", result.Content[0].Text)
	}
	got, paused := c.f.engine.Paused()
	if diff := cmp.Diff(engine.Pause{Since: start, Connection: "My laptop", Reason: "Updating the factory"}, got); !paused ||
		diff != "" {
		t.Errorf("pause (paused %v) (-want +got):\n%s", paused, diff)
	}
}

func TestFactoryMCP_RefusesPauseToAConnectionNotGivenIt(t *testing.T) {
	t.Parallel()

	// Given a connection given only retry
	c := newOAuthServer(t)
	token := c.connectWith([]string{"retry"})

	// When it lists its tools and calls pause
	listed := listedTools(c, token)
	result := c.callWith(token, "pause", `{"reason":"Updating the factory"}`)

	// Then pause is not listed, the call answers an error, and the engine is not paused
	if diff := cmp.Diff([]string{"retry"}, listed); diff != "" {
		t.Errorf("tools/list (-want +got):\n%s", diff)
	}
	if !result.IsError {
		t.Errorf("pause = %q, want an error", result.Content[0].Text)
	}
	if _, paused := c.f.engine.Paused(); paused {
		t.Error("the engine is paused, want not paused")
	}
}

// cutTools are the engine's tools, each request for which waits until its context ended before it gets them.
type cutTools struct {
	tools   httpapi.MCPTools
	entered chan struct{}
}

func (c cutTools) MCPTools(ctx context.Context, token string) (engine.ToolSet, bool, error) {
	tools, ok, err := c.tools.MCPTools(ctx, token)
	close(c.entered)
	<-ctx.Done()
	return tools, ok, err
}

// callCutTool calls the tool with params as the run of newMCPServer behind a gate that closes, with no time left for
// the calls under way, once the call is.
func callCutTool(t *testing.T, params string) *httptest.ResponseRecorder {
	t.Helper()
	f := newMCPServer(t)
	f.engine.Definition.Current().Factories[0].Stations[0].Tools = []factory.Tool{{Name: "comment_pr"}}
	f.engine.Pulls = &github.Client{}
	tools := cutTools{tools: f.engine, entered: make(chan struct{})}
	gate := &httpapi.Gate{}
	h := gate.Wrap(httpapi.New(slog.New(slog.DiscardHandler), f.store, f.events, f.listen, 90, f.clock.now,
		testWorkItems, f.engine, f.engine, tools))
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+f.listen+"/mcp/"+mcpToken,
		strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":`+params+`}`))
	rec := httptest.NewRecorder()
	served := make(chan struct{})
	go func() {
		defer close(served)
		h.ServeHTTP(rec, req)
	}()
	<-tools.entered
	noTime, cancel := context.WithCancel(t.Context())
	cancel()
	gate.Close(noTime)
	<-served
	return rec
}

func TestMCP_AnswersAToolCallThatFailsAfterItsContextEndedThatItMayHaveBeenCarriedOut(t *testing.T) {
	t.Parallel()

	// Given a stopping engine that ends the context of a call of comment_pr under way

	// When the tool fails on its ended context
	rec := callCutTool(t, `{"name":"comment_pr","arguments":{"text":"Done."}}`)

	// Then it answers 503 that the call may have been carried out, without the header that has a relay send it again
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), httpapi.CutText) {
		t.Errorf("call = %d %s, want 503 with %q", rec.Code, rec.Body, httpapi.CutText)
	}
	if got := rec.Header().Get(factory.NotTakenHeader); got != "" {
		t.Errorf("%s = %q, want none", factory.NotTakenHeader, got)
	}
}

func TestMCP_KeepsAToolsOwnErrorResultAfterItsContextEndedAndSaysItMayHaveBeenCarriedOut(t *testing.T) {
	t.Parallel()

	// Given a stopping engine that ends the context of a call of comment_pr under way

	// When the tool answers an error result of its own, for an empty text
	rec := callCutTool(t, `{"name":"comment_pr","arguments":{"text":""}}`)

	// Then the agent gets the tool's text, and after it that the call may have been carried out
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "the text is empty") ||
		!strings.Contains(body, "may have been carried out") {
		t.Errorf("call = %d %s, want 200 with the tool's text and that it may have been carried out", rec.Code, body)
	}
}
