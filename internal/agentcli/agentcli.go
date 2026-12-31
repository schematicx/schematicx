// Package agentcli starts the agents' programs (claude, codex) and reads their output. It is not a command line of
// our own.
package agentcli

import (
	"fmt"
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
	// Answer is the answer, or the next part of it, of the one call in Tools, given before by a Tools output with the
	// same call ID.
	Answer
)

// The states of a tool call.
const (
	ToolOK     = "ok"
	ToolFailed = "failed"
)

// Output is one thing an agent's program printed that a reader completed, read at At. Text holds the text of a Text,
// Report or End output, Tools the calls of a Tools output or the one call of an Answer output.
type Output struct {
	Kind  Kind
	Text  string
	Tools []ToolCall
	At    time.Time
}

// ToolCall is one tool call: its ID in the program's stream, the tool, what it was called on, the first line of its
// result and its state, and its Input, kept to MaxToolText bytes with how many bytes past it were cut. Output is the
// text of its answer, or of a part of it, at most MaxToolText bytes, and OutputCut how many bytes of the answer follow
// in the Answer outputs after this one. Waiting is set on a call given before its answer came.
type ToolCall struct {
	ID        string
	Name      string
	Arg       string
	Detail    string
	State     string
	Input     string
	InputCut  int
	Output    string
	OutputCut int
	Waiting   bool
}

// MaxToolText is how many bytes of a tool call's input are kept, and how many bytes of its answer one output holds, so
// that a report stays well under the runner's body limit.
const MaxToolText = 1 << 20

// NoAnswer is the detail of a tool call that was still waiting for its answer when the program's output ended.
const NoAnswer = "no answer: the program ended first"

// AnswerOverLineLimit is the detail of a tool call whose answer came on a line longer than the reader takes, so its
// text was not kept.
var AnswerOverLineLimit = fmt.Sprintf("answer not kept: its line was over the %d MiB limit", maxLineBytes>>20)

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

// answer sets c's Output to the first part of text and returns the Answer outputs, read at at, of the parts after it.
func (c *ToolCall) answer(text string, at time.Time) []Output {
	c.Output, c.OutputCut = bounded(text)
	var parts []Output
	for rest := text[len(c.Output):]; rest != ""; {
		part := ToolCall{ID: c.ID}
		part.Output, part.OutputCut = bounded(rest)
		rest = rest[len(part.Output):]
		parts = append(parts, Output{Kind: Answer, Tools: []ToolCall{part}, At: at})
	}
	return parts
}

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
	// Skipped reads the first bytes of a line too long to read whole and returns the outputs it completes, read at at:
	// a tool call it answered has AnswerOverLineLimit as its detail.
	Skipped(prefix []byte, at time.Time) []Output
	// Unanswered is, at the end of the stream, the tool calls still waiting for their answers, failed with NoAnswer,
	// as outputs read at at. It gives them once.
	Unanswered(at time.Time) []Output
}
