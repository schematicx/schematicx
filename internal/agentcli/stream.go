package agentcli

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
)

// maxShownText is how many characters of a tool call's arg or detail are kept.
const maxShownText = 200

// argFields are the input fields that say best what a tool call is about, in the order they are looked for.
var argFields = []string{"file_path", "path", "pattern", "command", "url", "progress"}

// StreamParser turns claude's stream-json output, fed one line at a time, into outputs: assistant text, tool calls with
// their results, and the final result with its token usage. It recreates the old engine's StreamJsonParser.
type StreamParser struct {
	log       *slog.Logger
	pending   []*toolGroup
	usage     factory.Usage
	sawResult bool
	errorText string
	sessionID string
	lastText  string
}

// toolGroup is the tool calls of one assistant message, waiting for their results.
type toolGroup struct {
	messageID string
	calls     []pendingCall
}

type pendingCall struct {
	call ToolCall
	// parts are the Answer outputs of the parts of the call's answer after the first.
	parts []Output
	done  bool
}

// NewStreamParser is a parser that logs the lines it skips to log.
func NewStreamParser(log *slog.Logger) *StreamParser {
	return &StreamParser{log: log}
}

type contentBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
}

type parsedLine struct {
	Type      string `json:"type"`
	SessionID string `json:"session_id"`
	Message   struct {
		ID      string         `json:"id"`
		Content []contentBlock `json:"content"`
	} `json:"message"`
	Result  string `json:"result"`
	IsError bool   `json:"is_error"`
	Usage   struct {
		InputTokens              int64 `json:"input_tokens"`
		OutputTokens             int64 `json:"output_tokens"`
		CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
		CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
	} `json:"usage"`
}

// Feed reads one line and returns the outputs it completes, read at at. A line that is not JSON or of a type the
// parser does not know is skipped.
func (p *StreamParser) Feed(line []byte, at time.Time) []Output {
	var l parsedLine
	if err := json.Unmarshal(line, &l); err != nil {
		p.log.Debug("skip a claude output line that is not JSON", "err", err)
		return nil
	}
	if l.SessionID != "" {
		p.sessionID = l.SessionID
	}
	switch l.Type {
	case "assistant":
		return p.assistant(l, at)
	case "user":
		return p.user(l, at)
	case "result":
		p.sawResult = true
		p.usage = factory.Usage{
			InputTokens:         l.Usage.InputTokens,
			OutputTokens:        l.Usage.OutputTokens,
			CacheReadTokens:     l.Usage.CacheReadInputTokens,
			CacheCreationTokens: l.Usage.CacheCreationInputTokens,
		}
		if l.IsError {
			p.errorText = firstNonEmptyLine(l.Result)
			if p.errorText == "" {
				p.errorText = "claude ended with an error result"
			}
			return nil
		}
		return []Output{{Kind: End, Text: l.Result, At: at}}
	default:
		p.log.Debug("skip a claude output line of an unknown type", "type", l.Type)
		return nil
	}
}

// Result reports the usage of the result line and whether one came.
func (p *StreamParser) Result() (factory.Usage, bool) {
	return p.usage, p.sawResult
}

// ResultError is the first line of the result's text when the result is an error, else "".
func (p *StreamParser) ResultError() string {
	return p.errorText
}

// SessionID is the session_id of the stream's lines, "" when none carried one.
func (p *StreamParser) SessionID() string {
	return p.sessionID
}

// LastMessage is the text of the last assistant text block, "" when there was none.
func (p *StreamParser) LastMessage() string {
	return p.lastText
}

func (p *StreamParser) assistant(l parsedLine, at time.Time) []Output {
	var outputs []Output
	for _, c := range l.Message.Content {
		switch c.Type {
		case "text":
			if strings.TrimSpace(c.Text) == "" {
				continue
			}
			p.lastText = c.Text
			outputs = append(outputs, Output{Kind: Text, Text: c.Text, At: at})
		case "tool_use":
			g := p.group(l.Message.ID)
			name := c.Name
			if tool, ok := strings.CutPrefix(name, mcpToolPrefix); ok {
				name = endpointToolName(tool)
			}
			call := ToolCall{ID: c.ID, Name: name, Arg: toolArg(c.Input)}
			call.setInput(string(c.Input))
			g.calls = append(g.calls, pendingCall{call: call})
		}
	}
	return outputs
}

// group is the waiting group of the assistant message messageID, added when there is none. claude streams each
// content block of a message as its own line with the same message id.
func (p *StreamParser) group(messageID string) *toolGroup {
	if messageID != "" {
		for _, g := range p.pending {
			if g.messageID == messageID {
				return g
			}
		}
	}
	g := &toolGroup{messageID: messageID}
	p.pending = append(p.pending, g)
	return g
}

func (p *StreamParser) user(l parsedLine, at time.Time) []Output {
	for _, c := range l.Message.Content {
		if c.Type == "tool_result" {
			p.resolve(c.ToolUseID, func(call *ToolCall) []Output {
				text := resultText(c.Content)
				call.Detail = cut(firstNonEmptyLine(text))
				call.State = ToolOK
				if c.IsError {
					call.State = ToolFailed
				}
				return call.answer(text, at)
			})
		}
	}
	return p.completeGroups(at)
}

// Skipped answers the calls a tool result line too long to read names in its start, with AnswerOverLineLimit and the
// state the line's start shows, so that their group comes out in its place.
func (p *StreamParser) Skipped(prefix []byte, at time.Time) []Output {
	ids := toolUseIDs.FindAllSubmatch(prefix, -1)
	if len(ids) == 0 {
		return nil
	}
	state := ToolOK
	if errorResult.Match(prefix) {
		state = ToolFailed
	}
	for _, id := range ids {
		p.resolve(string(id[1]), func(call *ToolCall) []Output {
			call.Detail, call.State = AnswerOverLineLimit, state
			return nil
		})
	}
	return p.completeGroups(at)
}

var (
	toolUseIDs  = regexp.MustCompile(`"tool_use_id"\s*:\s*"([^"\\]+)"`)
	errorResult = regexp.MustCompile(`"is_error"\s*:\s*true`)
)

// completeGroups is the outputs of the groups whose calls all have their results, each followed by the later parts of
// its answers. A group whose result line was skipped never completes; it must not hold back the groups after it.
func (p *StreamParser) completeGroups(at time.Time) []Output {
	var outputs []Output
	var waiting []*toolGroup
	for _, g := range p.pending {
		if !g.complete() {
			waiting = append(waiting, g)
			continue
		}
		outputs = append(outputs, g.outputs(at)...)
	}
	p.pending = waiting
	return outputs
}

// Unanswered is the outputs of each group still waiting, its calls without a result failed with NoAnswer.
func (p *StreamParser) Unanswered(at time.Time) []Output {
	var outputs []Output
	for _, g := range p.pending {
		for i := range g.calls {
			if c := &g.calls[i]; !c.done {
				c.done = true
				c.call.State, c.call.Detail = ToolFailed, NoAnswer
			}
		}
		outputs = append(outputs, g.outputs(at)...)
	}
	p.pending = nil
	return outputs
}

// outputs is g's Tools output, read at at, followed by the later parts of its calls' answers.
func (g *toolGroup) outputs(at time.Time) []Output {
	tools := make([]ToolCall, 0, len(g.calls))
	var parts []Output
	for _, c := range g.calls {
		tools = append(tools, c.call)
		parts = append(parts, c.parts...)
	}
	return append([]Output{{Kind: Tools, Tools: tools, At: at}}, parts...)
}

// resolve gives the waiting call id its result through answer, which sets the call's fields and returns the Answer
// outputs of its answer's later parts.
func (p *StreamParser) resolve(id string, answer func(call *ToolCall) []Output) {
	for _, g := range p.pending {
		for i := range g.calls {
			c := &g.calls[i]
			if c.call.ID != id || c.done {
				continue
			}
			c.done = true
			c.parts = answer(&c.call)
			return
		}
	}
	p.log.Debug("skip a tool result without its tool call", "tool_use_id", id)
}

func (g *toolGroup) complete() bool {
	for _, c := range g.calls {
		if !c.done {
			return false
		}
	}
	return true
}

func toolArg(input json.RawMessage) string {
	var fields map[string]json.RawMessage
	if json.Unmarshal(input, &fields) == nil {
		for _, name := range argFields {
			var s string
			if json.Unmarshal(fields[name], &s) == nil && s != "" {
				return cut(s)
			}
		}
	}
	var compact bytes.Buffer
	if json.Compact(&compact, input) != nil {
		return cut(string(input))
	}
	return cut(compact.String())
}

// resultText is a tool result's content, which claude sends either as a string or as text blocks.
func resultText(content json.RawMessage) string {
	var s string
	if json.Unmarshal(content, &s) == nil {
		return s
	}
	var blocks []contentBlock
	if json.Unmarshal(content, &blocks) != nil {
		return ""
	}
	var texts []string
	for _, b := range blocks {
		if b.Type == "text" {
			texts = append(texts, b.Text)
		}
	}
	return strings.Join(texts, "\n")
}

func firstNonEmptyLine(s string) string {
	for line := range strings.SplitSeq(s, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}

// cut keeps s to maxShownText characters, ending in … when it was longer.
func cut(s string) string {
	runes := []rune(s)
	if len(runes) <= maxShownText {
		return s
	}
	return string(runes[:maxShownText-1]) + "…"
}
