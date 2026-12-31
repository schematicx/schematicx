package agentcli

import (
	"encoding/json"
	"log/slog"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
)

// maxCodexError is how many characters of a failed codex turn's message become the run's failure reason.
const maxCodexError = 300

// codexErrorDefault is the failure reason of a failed codex turn or error line that carries no message.
const codexErrorDefault = "codex reported an error"

// CodexParser turns the JSONL stream of `codex exec --json`, fed one line at a time, into outputs: agent messages, tool
// calls as they start and their answers once they complete, and the completed turn's token usage. It recreates the old
// engine's CodexJsonParser.
type CodexParser struct {
	log *slog.Logger
	// waiting are the ids of the tool calls started and not completed yet, in the order they started.
	waiting   []string
	usage     factory.Usage
	sawResult bool
	errorText string
	threadID  string
	lastText  string
}

// NewCodexParser is a parser that logs the lines it skips to log.
func NewCodexParser(log *slog.Logger) *CodexParser {
	return &CodexParser{log: log}
}

type codexItem struct {
	ID               string          `json:"id"`
	Type             string          `json:"type"`
	Text             string          `json:"text"`
	Command          string          `json:"command"`
	AggregatedOutput string          `json:"aggregated_output"`
	ExitCode         *int            `json:"exit_code"`
	Status           string          `json:"status"`
	Tool             string          `json:"tool"`
	Arguments        json.RawMessage `json:"arguments"`
	Result           *struct {
		Content           json.RawMessage `json:"content"`
		StructuredContent json.RawMessage `json:"structured_content"`
	} `json:"result"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

type codexLine struct {
	Type     string    `json:"type"`
	ThreadID string    `json:"thread_id"`
	Item     codexItem `json:"item"`
	Message  string    `json:"message"`
	Error    struct {
		Message string `json:"message"`
	} `json:"error"`
	Usage struct {
		InputTokens       int64 `json:"input_tokens"`
		CachedInputTokens int64 `json:"cached_input_tokens"`
		OutputTokens      int64 `json:"output_tokens"`
	} `json:"usage"`
}

// Feed reads one line and returns the outputs it gives, read at at. A line that is not JSON or of a type the parser
// does not use is skipped.
func (p *CodexParser) Feed(line []byte, at time.Time) []Output {
	var l codexLine
	if err := json.Unmarshal(line, &l); err != nil {
		p.log.Debug("skip a codex output line that is not JSON", "err", err)
		return nil
	}
	switch l.Type {
	case "thread.started":
		if l.ThreadID != "" {
			p.threadID = l.ThreadID
		}
	case "item.started":
		return p.started(l.Item, at)
	case "item.completed":
		return p.completed(l.Item, at)
	case "turn.completed":
		p.sawResult = true
		p.usage = factory.Usage{
			InputTokens:     l.Usage.InputTokens - l.Usage.CachedInputTokens,
			OutputTokens:    l.Usage.OutputTokens,
			CacheReadTokens: l.Usage.CachedInputTokens,
		}
	case "turn.failed":
		p.fail(l.Error.Message)
	case "error":
		p.fail(l.Message)
	default:
		p.log.Debug("skip a codex output line of an unused type", "type", l.Type)
	}
	return nil
}

// started is the output of an MCP tool call or shell command as it starts, waiting for its answer, or of a report
// call's progress.
func (p *CodexParser) started(item codexItem, at time.Time) []Output {
	if item.Type == "mcp_tool_call" && item.Tool == "report" {
		return p.report(item.Arguments, at)
	}
	call, ok := codexCall(item)
	if !ok {
		return nil
	}
	call.State = ToolOK
	// An answer names its call by id, so a call without one can be given no answer and is not shown as waiting.
	if item.ID != "" {
		p.waiting = append(p.waiting, item.ID)
		call.Waiting = true
	}
	return []Output{{Kind: Tools, Tools: []ToolCall{call}, At: at}}
}

// completed is the output of an agent message, or of a tool call's answer: an Answer output of the call given when it
// started, or a Tools output when its start never came.
func (p *CodexParser) completed(item codexItem, at time.Time) []Output {
	switch item.Type {
	case "agent_message":
		if strings.TrimSpace(item.Text) == "" {
			return nil
		}
		p.lastText = item.Text
		return []Output{{Kind: Text, Text: item.Text, At: at}}
	case "mcp_tool_call":
		if item.Tool == "report" {
			return nil
		}
	case "command_execution":
	default:
		return nil
	}
	kind, call := Answer, ToolCall{ID: item.ID}
	if !p.takeWaiting(item.ID) {
		kind = Tools
		call, _ = codexCall(item)
	}
	call.State = ToolOK
	if item.Status == "failed" || item.Error != nil || (item.ExitCode != nil && *item.ExitCode != 0) {
		call.State = ToolFailed
	}
	call.setAnswer(codexAnswer(item))
	return []Output{{Kind: kind, Tools: []ToolCall{call}, At: at}}
}

// codexCall is the tool call of an MCP tool call or shell command item, without its answer.
func codexCall(item codexItem) (ToolCall, bool) {
	call := ToolCall{ID: item.ID}
	switch item.Type {
	case "mcp_tool_call":
		call.Name, call.Arg = endpointToolName(item.Tool), toolArg(item.Arguments)
		call.setInput(string(item.Arguments))
	case "command_execution":
		call.Name, call.Arg = "Bash", cut(item.Command)
		call.setInput(item.Command)
	default:
		return ToolCall{}, false
	}
	return call, true
}

// codexAnswer is a completed item's answer: a command's output and exit code, or an MCP call's error, or its result's
// content, with its structured content as JSON when that has no text.
func codexAnswer(item codexItem) string {
	if item.Type == "command_execution" {
		if item.ExitCode == nil {
			return item.AggregatedOutput
		}
		text := item.AggregatedOutput
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		return text + "exit code " + strconv.Itoa(*item.ExitCode)
	}
	if item.Error != nil {
		return item.Error.Message
	}
	if item.Result == nil {
		return ""
	}
	answer, text := resultText(item.Result.Content)
	structured := item.Result.StructuredContent
	if text != "" || len(structured) == 0 || string(structured) == "null" {
		return answer
	}
	if answer == "" {
		return string(structured)
	}
	return answer + "\n" + string(structured)
}

func (p *CodexParser) takeWaiting(id string) bool {
	if i := slices.Index(p.waiting, id); i >= 0 {
		p.waiting = slices.Delete(p.waiting, i, i+1)
		return true
	}
	return false
}

// Skipped answers the waiting call of an item.completed line too long to read, with AnswerOverLineLimit and the
// state the line's start shows.
func (p *CodexParser) Skipped(prefix []byte, at time.Time) []Output {
	if !codexCompletedLine.Match(prefix) {
		return nil
	}
	m := codexItemID.FindSubmatch(prefix)
	if m == nil || !p.takeWaiting(string(m[1])) {
		return nil
	}
	id := string(m[1])
	call := ToolCall{ID: id, State: ToolOK, Detail: AnswerOverLineLimit}
	if codexFailedStart.Match(prefix) {
		call.State = ToolFailed
	}
	return []Output{{Kind: Answer, Tools: []ToolCall{call}, At: at}}
}

var (
	// The item's id is the line's first id field.
	codexItemID        = regexp.MustCompile(`"id"\s*:\s*"([^"\\]+)"`)
	codexCompletedLine = regexp.MustCompile(`^\{\s*"type"\s*:\s*"item\.completed"`)
	codexFailedStart   = regexp.MustCompile(`"status"\s*:\s*"failed"|"exit_code"\s*:\s*-?[1-9]`)
)

// Unanswered is an Answer output for each started call that never completed, failed with NoAnswer.
func (p *CodexParser) Unanswered(at time.Time) []Output {
	outputs := make([]Output, 0, len(p.waiting))
	for _, id := range p.waiting {
		call := ToolCall{ID: id, State: ToolFailed, Detail: NoAnswer}
		outputs = append(outputs, Output{Kind: Answer, Tools: []ToolCall{call}, At: at})
	}
	p.waiting = nil
	return outputs
}

// report is the report output of a report call: its progress sentence, shown as progress rather than a tool step.
func (p *CodexParser) report(arguments json.RawMessage, at time.Time) []Output {
	var args struct {
		Progress string `json:"progress"`
	}
	// Arguments that are not a report's leave Progress empty and give no output: the tool call refuses them anyway.
	_ = json.Unmarshal(arguments, &args)
	if strings.TrimSpace(args.Progress) == "" {
		return nil
	}
	return []Output{{Kind: Report, Text: cut(args.Progress), At: at}}
}

func (p *CodexParser) fail(message string) {
	message = strings.TrimSpace(message)
	if message == "" {
		p.errorText = codexErrorDefault
		return
	}
	if runes := []rune(message); len(runes) > maxCodexError {
		message = string(runes[:maxCodexError])
	}
	p.errorText = message
}

// Result reports the usage of the turn.completed line and whether one came.
func (p *CodexParser) Result() (factory.Usage, bool) {
	return p.usage, p.sawResult
}

// ResultError is the message of the last turn.failed or error line, "" when none came.
func (p *CodexParser) ResultError() string {
	return p.errorText
}

// SessionID is the thread id of the thread.started line, "" when none came.
func (p *CodexParser) SessionID() string {
	return p.threadID
}

// LastMessage is the text of the last agent message, "" when there was none.
func (p *CodexParser) LastMessage() string {
	return p.lastText
}
