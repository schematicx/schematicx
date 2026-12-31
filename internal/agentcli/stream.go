package agentcli

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
)

// maxShownText is how many characters of a tool call's arg or detail are kept.
const maxShownText = 200

// argFields are the input fields that say best what a tool call is about, in the order they are looked for.
var argFields = []string{"file_path", "path", "pattern", "command", "url", "progress"}

// StreamParser turns claude's stream-json output, fed one line at a time, into outputs: assistant text, tool calls as
// they start and their results once they come, and the final result with its token usage. It recreates the old
// engine's StreamJsonParser.
type StreamParser struct {
	log *slog.Logger
	// waiting are the ids of the tool calls given and not answered yet, in the order they came.
	waiting   []string
	usage     factory.Usage
	sawResult bool
	errorText string
	sessionID string
	lastText  string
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

// assistant is the outputs of an assistant line: its texts, and its tool calls, given as they start and waiting for
// their results, those next to each other as one Tools output.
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
			name := c.Name
			if tool, ok := strings.CutPrefix(name, mcpToolPrefix); ok {
				name = endpointToolName(tool)
			}
			call := ToolCall{ID: c.ID, Name: name, Arg: toolArg(c.Input), State: ToolOK}
			call.setInput(string(c.Input))
			// An answer names its call by id, so a call without one can be given no answer and is not shown as waiting.
			if c.ID != "" {
				p.waiting = append(p.waiting, c.ID)
				call.Waiting = true
			}
			if n := len(outputs); n > 0 && outputs[n-1].Kind == Tools {
				outputs[n-1].Tools = append(outputs[n-1].Tools, call)
				continue
			}
			outputs = append(outputs, Output{Kind: Tools, Tools: []ToolCall{call}, At: at})
		}
	}
	return outputs
}

// user is an Answer output for each tool result of a user line whose call is waiting.
func (p *StreamParser) user(l parsedLine, at time.Time) []Output {
	var outputs []Output
	for _, c := range l.Message.Content {
		if c.Type != "tool_result" || !p.takeWaiting(c.ToolUseID) {
			continue
		}
		answer, text := resultText(c.Content)
		call := ToolCall{ID: c.ToolUseID, Detail: cut(firstNonEmptyLine(text)), State: ToolOK}
		if c.IsError {
			call.State = ToolFailed
		}
		call.setAnswer(answer)
		outputs = append(outputs, Output{Kind: Answer, Tools: []ToolCall{call}, At: at})
	}
	return outputs
}

// Skipped answers the waiting calls a tool result line too long to read names in its start, with AnswerOverLineLimit
// and the state the line's start shows.
func (p *StreamParser) Skipped(prefix []byte, at time.Time) []Output {
	state := ToolOK
	if errorResult.Match(prefix) {
		state = ToolFailed
	}
	var outputs []Output
	for _, id := range toolUseIDs.FindAllSubmatch(prefix, -1) {
		if !p.takeWaiting(string(id[1])) {
			continue
		}
		call := ToolCall{ID: string(id[1]), Detail: AnswerOverLineLimit, State: state}
		outputs = append(outputs, Output{Kind: Answer, Tools: []ToolCall{call}, At: at})
	}
	return outputs
}

var (
	toolUseIDs  = regexp.MustCompile(`"tool_use_id"\s*:\s*"([^"\\]+)"`)
	errorResult = regexp.MustCompile(`"is_error"\s*:\s*true`)
)

// Unanswered is an Answer output for each call still waiting, failed with NoAnswer.
func (p *StreamParser) Unanswered(at time.Time) []Output {
	outputs := make([]Output, 0, len(p.waiting))
	for _, id := range p.waiting {
		call := ToolCall{ID: id, State: ToolFailed, Detail: NoAnswer}
		outputs = append(outputs, Output{Kind: Answer, Tools: []ToolCall{call}, At: at})
	}
	p.waiting = nil
	return outputs
}

func (p *StreamParser) takeWaiting(id string) bool {
	if i := slices.Index(p.waiting, id); i >= 0 {
		p.waiting = slices.Delete(p.waiting, i, i+1)
		return true
	}
	p.log.Debug("skip a tool result without its tool call", "tool_use_id", id)
	return false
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

// resultText is a tool result's content, a string or a list of blocks, as one answer and as its text alone. The answer
// holds each text block's text, and each other block as the JSON it came as.
func resultText(content json.RawMessage) (answer, text string) {
	var s string
	if json.Unmarshal(content, &s) == nil {
		return s, s
	}
	var blocks []json.RawMessage
	if json.Unmarshal(content, &blocks) != nil {
		return "", ""
	}
	var parts, texts []string
	for _, b := range blocks {
		var block struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(b, &block) == nil && block.Type == "text" {
			parts, texts = append(parts, block.Text), append(texts, block.Text)
			continue
		}
		parts = append(parts, string(b))
	}
	return strings.Join(parts, "\n"), strings.Join(texts, "\n")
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
