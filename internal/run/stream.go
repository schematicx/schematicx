package run

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"time"
)

// maxToolText is how many characters of a tool call's arg or detail are kept.
const maxToolText = 200

// argFields are the input fields that say best what a tool call is about, in the order they are looked for.
var argFields = []string{"file_path", "path", "pattern", "command", "url", "progress"}

// Usage is the tokens a run's result reports, each kind apart: InputTokens holds neither the cache read nor the cache
// creation. codex reports no cache creation.
type Usage struct {
	InputTokens         int64
	OutputTokens        int64
	CacheReadTokens     int64
	CacheCreationTokens int64
}

// StreamParser turns claude's stream-json output, fed one line at a time, into run entries: assistant text, tool calls
// with their results, and the final result with its token usage. It recreates the old engine's StreamJsonParser.
type StreamParser struct {
	log       *slog.Logger
	pending   []*toolGroup
	usage     Usage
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
	id   string
	call ToolCall
	done bool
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

// Feed reads one line and returns the entries it completes, made at at. A line that is not JSON or of a type the
// parser does not know is skipped; the error is only an entry that cannot be encoded.
func (p *StreamParser) Feed(line []byte, at time.Time) ([]Entry, error) {
	var l parsedLine
	if err := json.Unmarshal(line, &l); err != nil {
		p.log.Debug("skip a claude output line that is not JSON", "err", err)
		return nil, nil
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
		p.usage = Usage{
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
			return nil, nil
		}
		e, err := NewEntry(KindDone, EndData{At: formatTime(at), Text: l.Result}, at)
		if err != nil {
			return nil, err
		}
		return []Entry{e}, nil
	default:
		p.log.Debug("skip a claude output line of an unknown type", "type", l.Type)
		return nil, nil
	}
}

// Result reports the usage of the result line and whether one came.
func (p *StreamParser) Result() (Usage, bool) {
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

func (p *StreamParser) assistant(l parsedLine, at time.Time) ([]Entry, error) {
	var entries []Entry
	for _, c := range l.Message.Content {
		switch c.Type {
		case "text":
			if strings.TrimSpace(c.Text) == "" {
				continue
			}
			p.lastText = c.Text
			e, err := NewEntry(KindMessage, MessageData{Text: c.Text}, at)
			if err != nil {
				return nil, err
			}
			entries = append(entries, e)
		case "tool_use":
			g := p.group(l.Message.ID)
			g.calls = append(g.calls, pendingCall{id: c.ID, call: ToolCall{Name: strings.TrimPrefix(c.Name, mcpToolPrefix), Arg: toolArg(c.Input)}})
		}
	}
	return entries, nil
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

func (p *StreamParser) user(l parsedLine, at time.Time) ([]Entry, error) {
	for _, c := range l.Message.Content {
		if c.Type == "tool_result" {
			p.resolve(c)
		}
	}
	// A group whose result line was skipped never completes; it must not hold back the groups after it.
	var entries []Entry
	var waiting []*toolGroup
	for _, g := range p.pending {
		if !g.complete() {
			waiting = append(waiting, g)
			continue
		}
		tools := make([]ToolCall, 0, len(g.calls))
		for _, c := range g.calls {
			tools = append(tools, c.call)
		}
		e, err := NewEntry(KindTools, ToolsData{Tools: tools}, at)
		if err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	p.pending = waiting
	return entries, nil
}

func (p *StreamParser) resolve(result contentBlock) {
	for _, g := range p.pending {
		for i := range g.calls {
			c := &g.calls[i]
			if c.id != result.ToolUseID || c.done {
				continue
			}
			c.done = true
			c.call.Detail = cut(firstNonEmptyLine(resultText(result.Content)))
			c.call.State = ToolOK
			if result.IsError {
				c.call.State = ToolFailed
			}
			return
		}
	}
	p.log.Debug("skip a tool result without its tool call", "tool_use_id", result.ToolUseID)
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

// cut keeps s to maxToolText characters, ending in … when it was longer.
func cut(s string) string {
	runes := []rune(s)
	if len(runes) <= maxToolText {
		return s
	}
	return string(runes[:maxToolText-1]) + "…"
}
