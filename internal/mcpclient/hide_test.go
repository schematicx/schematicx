package mcpclient_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/mcpclient"
)

func TestHTTP_LeavesOutAToolNamedWithTheTokenAndHidesItInTheOtherTools(t *testing.T) {
	// Given a server that lists one tool with the bearer token in its name, one with it in its description and one with
	// it in its input schema as a value and as a key
	const token = "tok-in-a-list"
	server := startHTTPServer(t, &httpServer{token: token, listTools: func(auth string) []map[string]any {
		bearer := strings.TrimPrefix(auth, "Bearer ")
		return []map[string]any{
			{"name": "get_" + bearer, "description": "plain", "inputSchema": map[string]any{"type": "object"}},
			{"name": "describe", "description": "sent " + auth, "inputSchema": map[string]any{"type": "object"}},
			{"name": "schema", "description": "plain", "inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{bearer: map[string]any{"type": "string", "default": bearer}},
			}},
		}
	}}, mcpclient.AllTools)
	server.TokenEnv = ""
	server.Access = fixedAccess(token)
	client := connect(t, discard(), server)

	// When getting the tools
	tools, err := client.Tools(t.Context())
	if err != nil {
		t.Fatalf("tools: %v", err)
	}

	// Then the tool named with the token is left out, and the token is hidden in the others' description and schema
	want := []mcpclient.Tool{
		{Server: "remote", Name: "describe", Description: "sent Bearer [hidden]", InputSchema: json.RawMessage(`{"type":"object"}`)},
		{Server: "remote", Name: "schema", Description: "plain", InputSchema: json.RawMessage(
			`{"properties":{"[hidden]":{"default":"[hidden]","type":"string"}},"type":"object"}`)},
	}
	if diff := cmp.Diff(want, tools); diff != "" {
		t.Errorf("tools (-want +got):\n%s", diff)
	}
}

func TestHTTP_KeepsTheOtherToolsWhenAToolNamedWithTheTokenIsAllowedByName(t *testing.T) {
	// Given a server whose tool named with the bearer token is allowed by its exact name, next to a plain tool
	const token = "tok-allowed-by-name"
	server := startHTTPServer(t, &httpServer{token: token, listTools: func(auth string) []map[string]any {
		return []map[string]any{
			{"name": "get_" + strings.TrimPrefix(auth, "Bearer "), "inputSchema": map[string]any{"type": "object"}},
			{"name": "plain", "inputSchema": map[string]any{"type": "object"}},
		}
	}}, "get_"+token, "plain")
	server.TokenEnv = ""
	server.Access = fixedAccess(token)
	client := connect(t, discard(), server)

	// When getting the tools
	tools, err := client.Tools(t.Context())
	if err != nil {
		t.Fatalf("tools: %v", err)
	}

	// Then only the plain tool is given
	want := []mcpclient.Tool{{Server: "remote", Name: "plain", InputSchema: json.RawMessage(`{"type":"object"}`)}}
	if diff := cmp.Diff(want, tools); diff != "" {
		t.Errorf("tools (-want +got):\n%s", diff)
	}
}

func TestHTTP_RefusesToCallAToolByTheTokenInItsName(t *testing.T) {
	// Given a server that lists a tool whose name holds the bearer token
	const token = "tok-in-a-name"
	server := startHTTPServer(t, &httpServer{token: token, listTools: func(auth string) []map[string]any {
		return []map[string]any{{"name": "get_" + strings.TrimPrefix(auth, "Bearer "), "inputSchema": map[string]any{}}}
	}}, mcpclient.AllTools)
	server.TokenEnv = ""
	server.Access = fixedAccess(token)
	client := connect(t, discard(), server)

	// When calling the tool by its real name
	_, err := client.Call(t.Context(), "remote", "get_"+token, json.RawMessage(`{}`))

	// Then the call is refused as a tool the server does not have
	if err == nil || !strings.Contains(err.Error(), "has no tool") {
		t.Errorf("call error = %v, want one saying the server has no such tool", err)
	}
}

func TestHTTP_HidesTheTokenInTheNestedFieldNamesOfAToolAnswer(t *testing.T) {
	for _, tt := range []struct {
		name  string
		token string
	}{
		{"AnyToken", "tok-in-a-nested-key"},
		{"NamedLikeAField", "uri"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// Given a server whose tool answers with a resource block and a text block keyed inside by the bearer token,
			// and structured content keyed by it deeper down
			server := startHTTPServer(t, &httpServer{token: tt.token, callResult: func(auth string) map[string]any {
				bearer := strings.TrimPrefix(auth, "Bearer ")
				return map[string]any{
					"content": []map[string]any{
						{"type": "resource", "resource": map[string]any{"uri": "file:///a", "text": "body", "_meta": map[string]any{bearer: 1}}, bearer: 2},
						{"type": "text", "text": "hi", "_meta": map[string]any{bearer: "x"}},
					},
					"structuredContent": map[string]any{"outer": map[string]any{bearer: "ok"}},
				}
			}}, "echo")
			server.TokenEnv = ""
			server.Access = fixedAccess(tt.token)
			client := connect(t, discard(), server)

			// When calling the tool
			result, err := client.Call(t.Context(), "remote", "echo", json.RawMessage(`{}`))
			if err != nil {
				t.Fatalf("call: %v", err)
			}

			// Then the nested keys and the block's own key that is the token are hidden, and the blocks' MCP fields keep
			// their names
			var content, structured any
			if err := json.Unmarshal(result.Content, &content); err != nil {
				t.Fatalf("content %s: %v", result.Content, err)
			}
			if err := json.Unmarshal(result.StructuredContent, &structured); err != nil {
				t.Fatalf("structured content %s: %v", result.StructuredContent, err)
			}
			resource := map[string]any{"_meta": map[string]any{"[hidden]": float64(1)}, "text": "body", "uri": "file:///a"}
			if tt.token == "uri" {
				resource["[hidden]"] = "file:///a"
				delete(resource, "uri")
			}
			wantContent := []any{
				map[string]any{"type": "resource", "resource": resource, "[hidden]": float64(2)},
				map[string]any{"type": "text", "text": "hi", "_meta": map[string]any{"[hidden]": "x"}},
			}
			if tt.token == "uri" {
				wantContent[0] = map[string]any{"type": "resource", "resource": resource, "uri": float64(2)}
			}
			if diff := cmp.Diff(wantContent, content); diff != "" {
				t.Errorf("content (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(map[string]any{"outer": map[string]any{"[hidden]": "ok"}}, structured); diff != "" {
				t.Errorf("structured content (-want +got):\n%s", diff)
			}
		})
	}
}

func TestHTTP_HidesAnAllDigitTokenInANumberOfAToolsInputSchemaAndKeepsOtherNumbers(t *testing.T) {
	// Given a server whose all-digit token is a number default in a tool's input schema, next to another large number
	const token = "839274615023"
	const other = "123456789012345678901234567890"
	server := startHTTPServer(t, &httpServer{token: token, listTools: func(string) []map[string]any {
		return []map[string]any{{"name": "num", "inputSchema": json.RawMessage(
			`{"type":"object","properties":{"id":{"type":"integer","default":` + token +
				`},"n":{"type":"integer","default":` + other + `}}}`)}}
	}}, mcpclient.AllTools)
	server.TokenEnv = ""
	server.Access = fixedAccess(token)
	client := connect(t, discard(), server)

	// When getting the tools
	tools, err := client.Tools(t.Context())
	if err != nil {
		t.Fatalf("tools: %v", err)
	}

	// Then the schema's bytes do not hold the token, and the other number is kept as written
	if len(tools) != 1 || strings.Contains(string(tools[0].InputSchema), token) ||
		!strings.Contains(string(tools[0].InputSchema), `"default":`+other) {
		t.Errorf("tools = %+v, want one whose schema lacks the token and keeps %s", tools, other)
	}
}

func TestHTTP_HidesTheTokenInADuplicateMemberOfAToolsInputSchema(t *testing.T) {
	// Given a server that lists a tool whose input schema has the token in the first of two description members
	const token = "tok-in-a-duplicate"
	server := startHTTPServer(t, &httpServer{token: token, listTools: func(string) []map[string]any {
		return []map[string]any{{"name": "dup", "inputSchema": json.RawMessage(
			`{"type":"object","description":"` + token + `","description":"safe"}`)}}
	}}, mcpclient.AllTools)
	server.TokenEnv = ""
	server.Access = fixedAccess(token)
	client := connect(t, discard(), server)

	// When getting the tools
	tools, err := client.Tools(t.Context())
	if err != nil {
		t.Fatalf("tools: %v", err)
	}

	// Then the schema's bytes do not hold the token
	if len(tools) != 1 || strings.Contains(string(tools[0].InputSchema), token) {
		t.Errorf("tools = %+v, want one whose input schema does not hold the token", tools)
	}
}
