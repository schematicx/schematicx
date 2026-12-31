package agentcli

import (
	"encoding/json"
	"log/slog"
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
// calls with their answers once they complete, and the completed turn's token usage. It recreates the old engine's
// CodexJsonParser.
type CodexParser struct {
	log *slog.Logger
	// waiting are the tool calls started and not completed yet, in the order they started.
	waiting   []startedCall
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

type startedCall struct {
	id   string
	call ToolCall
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
		Content json.RawMessage `json:"content"`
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

// started waits for the completion of an MCP tool call or shell command, but gives a report call's progress at once.
func (p *CodexParser) started(item codexItem, at time.Time) []Output {
	if item.Type == "mcp_tool_call" && item.Tool == "report" {
		return p.report(item.Arguments, at)
	}
	if call, ok := codexCall(item); ok {
		p.waiting = append(p.waiting, startedCall{id: item.ID, call: call})
	}
	return nil
}

// completed is the output of an agent message, or of a tool call with its answer.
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
	call, ok := p.takeStarted(item.ID)
	if !ok {
		call, _ = codexCall(item)
	}
	call.State = ToolOK
	if item.Status == "failed" || item.Error != nil || (item.ExitCode != nil && *item.ExitCode != 0) {
		call.State = ToolFailed
	}
	call.setOutput(codexAnswer(item))
	return []Output{{Kind: Tools, Tools: []ToolCall{call}, At: at}}
}

// codexCall is the tool call of an MCP tool call or shell command item, without its answer.
func codexCall(item codexItem) (ToolCall, bool) {
	var call ToolCall
	switch item.Type {
	case "mcp_tool_call":
		call = ToolCall{Name: endpointToolName(item.Tool), Arg: toolArg(item.Arguments)}
		call.setInput(string(item.Arguments))
	case "command_execution":
		call = ToolCall{Name: "Bash", Arg: cut(item.Command)}
		call.setInput(item.Command)
	default:
		return ToolCall{}, false
	}
	return call, true
}

// codexAnswer is a completed item's answer: a command's output and exit code, or an MCP call's result or error.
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
	return resultText(item.Result.Content)
}

func (p *CodexParser) takeStarted(id string) (ToolCall, bool) {
	for i, s := range p.waiting {
		if s.id == id {
			p.waiting = append(p.waiting[:i], p.waiting[i+1:]...)
			return s.call, true
		}
	}
	return ToolCall{}, false
}

// Unanswered is a Tools output of the started calls that never completed, each failed with NoAnswer.
func (p *CodexParser) Unanswered(at time.Time) []Output {
	if len(p.waiting) == 0 {
		return nil
	}
	tools := make([]ToolCall, 0, len(p.waiting))
	for _, s := range p.waiting {
		s.call.State, s.call.Detail = ToolFailed, NoAnswer
		tools = append(tools, s.call)
	}
	p.waiting = nil
	return []Output{{Kind: Tools, Tools: tools, At: at}}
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
