package mcpclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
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

// ServerError is a failure in what a server answered or did. Its Error() holds only this package's own words, so that
// it may be logged; what the server said is kept apart in Detail.
type ServerError struct {
	// Code is the JSON-RPC error code the server answered with, or 0.
	Code int
	// Detail is the server's own text: a JSON-RPC error's message, the last lines of a stopped program's stderr, or what
	// a failed request or a malformed answer said. It may hold anything, also a token or a variable's value the server
	// was given, so check it before showing or logging it. It is at most maxDetail bytes.
	Detail string
	// cut is whether Detail is the end of a longer text, so that it may start inside a secret.
	cut  bool
	what string
	// cause is one that code checks for with errors.Is, such as ErrServerStopped or context.DeadlineExceeded, or nil.
	cause error
}

func (e *ServerError) Error() string { return e.what }

func (e *ServerError) Unwrap() error { return e.cause }

// maxMessage bounds a message from a server, so that a server cannot fill this process's memory.
const maxMessage = 16 * 1024 * 1024

// maxDetail bounds a ServerError's Detail.
const maxDetail = 4 * 1024

// serverError is the ServerError what with detail as its Detail, cut to maxDetail bytes.
func serverError(what, detail string) *ServerError {
	limited, cut := limitDetail(detail)
	return &ServerError{Detail: limited, cut: cut, what: what}
}

func rpcFailure(e *rpcError) *ServerError {
	failure := serverError(fmt.Sprintf("JSON-RPC error %d", e.Code), e.Message)
	failure.Code = e.Code
	return failure
}

// malformed is the error of an answer that could not be read, with what reading it said as the detail.
func malformed(what string, err error) *ServerError {
	failure := serverError(what, err.Error())
	failure.cause = checkedCause(err)
	return failure
}

// checkedCause is the cause of err that code checks for, or nil; any other is dropped, as its text may be the server's.
func checkedCause(err error) error {
	for _, cause := range []error{ErrClosed, errTimedOut, context.DeadlineExceeded, context.Canceled} {
		if errors.Is(err, cause) {
			return cause
		}
	}
	return nil
}

// limitDetail is at most the last maxDetail bytes of s, starting at a whole character, and whether it is shorter than s.
func limitDetail(s string) (string, bool) {
	if len(s) <= maxDetail {
		return s, false
	}
	s = s[len(s)-maxDetail:]
	for len(s) > 0 && !utf8.RuneStart(s[0]) {
		s = s[1:]
	}
	// A copy, so that the detail does not keep the whole message in memory.
	return strings.Clone(s), true
}
