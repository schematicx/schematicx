package agentcli

import (
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
)

// maxCodexError is how many characters of a failed codex turn's message become the run's failure reason.
const maxCodexError = 300

// codexErrorDefault is the failure reason of a failed codex turn or error line that carries no message.
const codexErrorDefault = "codex reported an error"

// CodexParser turns the JSONL stream of `codex exec --json`, fed one line at a time, into outputs: agent messages, tool
// calls as they start, and the completed turn's token usage. It recreates the old engine's CodexJsonParser.
type CodexParser struct {
	log       *slog.Logger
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
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Command   string          `json:"command"`
	Tool      string          `json:"tool"`
	Arguments json.RawMessage `json:"arguments"`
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
		if l.Item.Type != "agent_message" || strings.TrimSpace(l.Item.Text) == "" {
			return nil
		}
		p.lastText = l.Item.Text
		return []Output{{Kind: Text, Text: l.Item.Text, At: at}}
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

// started is the output of an MCP tool call or shell command as it starts; codex's stream gives no other step.
func (p *CodexParser) started(item codexItem, at time.Time) []Output {
	var call ToolCall
	switch item.Type {
	case "mcp_tool_call":
		if item.Tool == "report" {
			return p.report(item.Arguments, at)
		}
		call = ToolCall{Name: endpointToolName(item.Tool), Arg: toolArg(item.Arguments), State: ToolOK}
	case "command_execution":
		call = ToolCall{Name: "Bash", Arg: cut(item.Command), State: ToolOK}
	default:
		return nil
	}
	return []Output{{Kind: Tools, Tools: []ToolCall{call}, At: at}}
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
