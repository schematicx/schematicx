// Package agentcli starts the agents' programs (claude, codex) and reads their output. It is not a command line of
// our own.
package agentcli

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/schematicx/schematicx/internal/factory"
)

const mcpToolPrefix = "mcp__" + factory.MCPServerName + "__"

// endpointToolName is how a tool of the factory's MCP endpoint is shown: <server>/<tool> for one the endpoint passes on
// to another MCP server as <server>__<tool>, else its name. No factory tool's name holds __.
func endpointToolName(name string) string {
	if server, tool, ok := strings.Cut(name, "__"); ok {
		return server + "/" + tool
	}
	return name
}

// Kind is what an Output is.
type Kind int

// The kinds of output the readers give.
const (
	// Text is the agent's text.
	Text Kind = iota + 1
	// Report is the progress sentence of a report call.
	Report
	// Tools is a group of tool calls.
	Tools
	// End is the turn's result text.
	End
)

// The states of a tool call.
const (
	ToolOK     = "ok"
	ToolFailed = "failed"
)

// Output is one thing an agent's program printed that a reader completed, read at At. Text holds the text of a Text,
// Report or End output, Tools the calls of a Tools output.
type Output struct {
	Kind  Kind
	Text  string
	Tools []ToolCall
	At    time.Time
}

// ToolCall is one tool call: the tool, what it was called on, the first line of its result and its state, and in full
// its Input and the text of its answer, Output, each kept to MaxToolText bytes with how many bytes past it were cut.
type ToolCall struct {
	Name      string
	Arg       string
	Detail    string
	State     string
	Input     string
	InputCut  int
	Output    string
	OutputCut int
}

// MaxToolText is how many bytes of a tool call's input or answer are kept, so that a report holding a group of calls
// stays well under the runner's body limit.
const MaxToolText = 1 << 20

// NoAnswer is the detail of a tool call that was still waiting for its answer when the program's output ended.
const NoAnswer = "no answer: the program ended first"

// bounded is s kept to MaxToolText bytes, ending on a whole character, and how many bytes were cut.
func bounded(s string) (string, int) {
	if len(s) <= MaxToolText {
		return s, 0
	}
	end := MaxToolText
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end], len(s) - end
}

func (c *ToolCall) setInput(s string) { c.Input, c.InputCut = bounded(s) }

func (c *ToolCall) setOutput(s string) { c.Output, c.OutputCut = bounded(s) }

// Parser reads an agent program's output stream, one line at a time, into outputs and the turn's result.
type Parser interface {
	// Feed reads one line and returns the outputs it completes, read at at.
	Feed(line []byte, at time.Time) []Output
	// Result is the usage of the turn's result and whether one came.
	Result() (factory.Usage, bool)
	// ResultError is why the program reported the turn failed, "" when it did not.
	ResultError() string
	// SessionID is the session or thread the turn can be resumed in, "" until the stream names it.
	SessionID() string
	// LastMessage is the agent's last text, "" when there was none.
	LastMessage() string
	// Unanswered is, at the end of the stream, the tool calls still waiting for their answers, as Tools outputs read
	// at at whose waiting calls have failed with NoAnswer. It gives them once.
	Unanswered(at time.Time) []Output
}
