package mcpclient

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// rpcMessage is a JSON-RPC message from a server: a response to one of this client's requests, or a request or
// notification of the server's own. A server's request id may be a string or a number, so it is kept as sent.
type rpcMessage struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string { return fmt.Sprintf("JSON-RPC error %d: %s", e.Code, e.Message) }

// responseID is the id of a response; this client numbers its requests, so any other id is no answer to one.
func (m rpcMessage) responseID() (int64, bool) {
	if m.Method != "" {
		return 0, false
	}
	var id int64
	if err := json.Unmarshal(m.ID, &id); err != nil {
		return 0, false
	}
	return id, true
}

// isRequest reports whether m is a request of the server's own, which expects an answer.
func (m rpcMessage) isRequest() bool {
	return m.Method != "" && len(m.ID) > 0 && string(m.ID) != "null"
}

// answer is this client's answer to a server's request: an empty result to ping, as MCP requires, and method not
// found to anything else, as this client offers a server no capabilities.
func answer(request rpcMessage) map[string]any {
	reply := map[string]any{"jsonrpc": "2.0", "id": request.ID}
	if request.Method == "ping" {
		reply["result"] = map[string]any{}
	} else {
		reply["error"] = rpcError{Code: -32601, Message: "method not found"}
	}
	return reply
}

const redacted = "[redacted]"

// redactor replaces secret values, those of the variables a server is given and its token, in text a server wrote,
// so that none reaches an error or a log line.
type redactor struct {
	replacer *strings.Replacer
	longest  int
}

func newRedactor(values ...string) redactor {
	values = slices.DeleteFunc(slices.Clone(values), func(v string) bool { return v == "" })
	// Longest first, so that a value holding another is replaced whole.
	slices.SortFunc(values, func(a, b string) int { return cmp.Compare(len(b), len(a)) })
	var pairs []string
	r := redactor{}
	for _, v := range values {
		pairs = append(pairs, v, redacted)
		r.longest = max(r.longest, len(v))
	}
	r.replacer = strings.NewReplacer(pairs...)
	return r
}

func (r redactor) redact(s string) string {
	return r.replacer.Replace(s)
}

// redactCut redacts s, the start of a longer text, and drops its tail, where the start of a value cut in two may be.
func (r redactor) redactCut(s string) string {
	s = r.redact(s)
	return s[:len(s)-min(len(s), max(r.longest-1, 0))]
}
