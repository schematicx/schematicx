package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"unicode/utf8"

	"github.com/schematicx/schematicx/internal/engine"
)

// maxMCPBody is the largest MCP request body accepted, in characters.
const maxMCPBody = 100_000

// defaultMCPProtocolVersion is answered to an initialize that names no protocol version.
const defaultMCPProtocolVersion = "2025-06-18"

// cutNote follows the error result of a tool call whose context ended, as the tool may have acted before that.
const cutNote = "The engine stopped during this call, so it may have been carried out all the same. " +
	"Check whether it was before calling the tool again."

// JSON-RPC 2.0 error codes.
const (
	rpcParseError     = -32700
	rpcInvalidRequest = -32600
	rpcMethodNotFound = -32601
	rpcInvalidParams  = -32602
)

// MCPTools finds the MCP tools of a running run by its token; *engine.Engine is one.
type MCPTools interface {
	// MCPTools answers false when no running run has token.
	MCPTools(ctx context.Context, token string) (engine.ToolSet, bool, error)
}

// mcpToolSet is the tools one MCP endpoint offers: a run's, or a connection's factory tools.
type mcpToolSet interface {
	List() []engine.ToolInfo
	Call(ctx context.Context, name string, args json.RawMessage) (engine.ToolResult, error)
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type mcpToolWire struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
}

type mcpContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type mcpCallResult struct {
	Content []mcpContent `json:"content"`
	IsError bool         `json:"isError"`
}

// mcpMethodNotAllowed handles every method but POST on /mcp and /mcp/{token}: the endpoint streams nothing, so GET answers 405.
func (a *api) mcpMethodNotAllowed(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Allow", http.MethodPost)
	a.writeError(w, r, http.StatusMethodNotAllowed, "only POST is allowed")
}

// mcp handles POST /mcp/{token}, the MCP endpoint of the running run whose token is token: one JSON-RPC 2.0 message
// per request, answered as one JSON body. It serves initialize, ping, tools/list and tools/call; a notification
// answers 202 without a body. An unknown token or a run that is not running answers 404, and a body over 100 000
// characters 413. A tool call that fails after its context ended answers 503 with CutText, or its error result with
// cutNote.
func (a *api) mcp(w http.ResponseWriter, r *http.Request) {
	tools, ok, err := a.mcpTools.MCPTools(r.Context(), r.PathValue("token"))
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	if !ok {
		a.writeError(w, r, http.StatusNotFound, "no such run")
		return
	}
	a.serveMCP(w, r, tools)
}

// serveMCP answers one JSON-RPC 2.0 message with tools.
func (a *api) serveMCP(w http.ResponseWriter, r *http.Request, tools mcpToolSet) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxMCPBody*utf8.UTFMax))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) || utf8.RuneCount(body) > maxMCPBody {
		a.writeError(w, r, http.StatusRequestEntityTooLarge, "the request body is too large")
		return
	}
	if err != nil {
		a.writeError(w, r, http.StatusBadRequest, "could not read the request body")
		return
	}
	if !json.Valid(body) {
		a.writeRPCError(w, r, nil, rpcParseError, "parse error")
		return
	}
	var fields map[string]json.RawMessage
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || trimmed[0] != '{' || json.Unmarshal(trimmed, &fields) != nil {
		a.writeRPCError(w, r, nil, rpcInvalidRequest, "invalid request: the body must be one JSON-RPC object")
		return
	}
	var version, method string
	id, hasID := fields["id"]
	if json.Unmarshal(fields["jsonrpc"], &version) != nil || version != "2.0" ||
		json.Unmarshal(fields["method"], &method) != nil || method == "" {
		a.writeRPCError(w, r, id, rpcInvalidRequest, "invalid request: jsonrpc 2.0 and a method are required")
		return
	}
	if !hasID {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	a.answerMCP(w, r, tools, id, method, fields["params"])
}

func (a *api) answerMCP(w http.ResponseWriter, r *http.Request, tools mcpToolSet, id json.RawMessage, method string,
	params json.RawMessage,
) {
	switch method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(params, &p)
		if p.ProtocolVersion == "" {
			p.ProtocolVersion = defaultMCPProtocolVersion
		}
		a.writeRPCResult(w, r, id, map[string]any{
			"protocolVersion": p.ProtocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]string{"name": engine.MCPServerName, "version": "1"},
		})
	case "ping":
		a.writeRPCResult(w, r, id, map[string]any{})
	case "tools/list":
		list := tools.List()
		wire := make([]mcpToolWire, 0, len(list))
		for _, t := range list {
			wire = append(wire, mcpToolWire{Name: t.Name, Description: t.Description, InputSchema: t.InputSchema})
		}
		a.writeRPCResult(w, r, id, map[string]any{"tools": wire})
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if json.Unmarshal(params, &p) != nil || p.Name == "" {
			a.writeRPCError(w, r, id, rpcInvalidParams, "invalid params: tools/call needs a tool name")
			return
		}
		result, err := tools.Call(r.Context(), p.Name, p.Arguments)
		// A tool cut off by the end of its context can fail after its post reached GitHub.
		cut := r.Context().Err() != nil
		if err != nil && cut {
			a.logger.Error("a tool call was cut off", "tool", p.Name, "err", err)
			WriteCut(w)
			return
		}
		if err != nil {
			a.internalError(w, r, err)
			return
		}
		if result.IsError && cut {
			result.Text += "\n\n" + cutNote
		}
		a.writeRPCResult(w, r, id, mcpCallResult{
			Content: []mcpContent{{Type: "text", Text: result.Text}}, IsError: result.IsError,
		})
	default:
		a.writeRPCError(w, r, id, rpcMethodNotFound, "method not found: "+method)
	}
}

func (a *api) writeRPCResult(w http.ResponseWriter, r *http.Request, id json.RawMessage, result any) {
	a.writeJSON(w, r, http.StatusOK, rpcResponse{JSONRPC: "2.0", ID: id, Result: result})
}

func (a *api) writeRPCError(w http.ResponseWriter, r *http.Request, id json.RawMessage, code int, message string) {
	if id == nil {
		id = json.RawMessage("null")
	}
	a.writeJSON(w, r, http.StatusOK, rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: code, Message: message}})
}
