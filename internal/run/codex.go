package run

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os/exec"
	"strings"
	"time"
)

// maxCodexError is how many characters of a failed codex turn's message become the run's failure reason.
const maxCodexError = 300

// codexErrorDefault is the failure reason of a failed codex turn or error line that carries no message.
const codexErrorDefault = "codex reported an error"

// CodexParser turns the JSONL stream of `codex exec --json`, fed one line at a time, into run entries: agent messages,
// tool calls as they start, and the completed turn's token usage. It recreates the old engine's CodexJsonParser.
type CodexParser struct {
	log       *slog.Logger
	usage     Usage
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

// Feed reads one line and returns the entries it gives, made at at. A line that is not JSON or of a type the parser
// does not use is skipped; the error is only an entry that cannot be encoded.
func (p *CodexParser) Feed(line []byte, at time.Time) ([]Entry, error) {
	var l codexLine
	if err := json.Unmarshal(line, &l); err != nil {
		p.log.Debug("skip a codex output line that is not JSON", "err", err)
		return nil, nil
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
			return nil, nil
		}
		p.lastText = l.Item.Text
		e, err := NewEntry(KindMessage, MessageData{Text: l.Item.Text}, at)
		if err != nil {
			return nil, err
		}
		return []Entry{e}, nil
	case "turn.completed":
		p.sawResult = true
		p.usage = Usage{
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
	return nil, nil
}

// started is the entry of an MCP tool call or shell command as it starts; codex's stream gives no other step.
func (p *CodexParser) started(item codexItem, at time.Time) ([]Entry, error) {
	var call ToolCall
	switch item.Type {
	case "mcp_tool_call":
		if item.Tool == "report" {
			return p.report(item.Arguments, at)
		}
		call = ToolCall{Name: item.Tool, Arg: toolArg(item.Arguments), State: ToolOK}
	case "command_execution":
		call = ToolCall{Name: "Bash", Arg: cut(item.Command), State: ToolOK}
	default:
		return nil, nil
	}
	e, err := NewEntry(KindTools, ToolsData{Tools: []ToolCall{call}}, at)
	if err != nil {
		return nil, err
	}
	return []Entry{e}, nil
}

// report is the report entry of a report call: its progress sentence, shown as progress rather than a tool step.
func (p *CodexParser) report(arguments json.RawMessage, at time.Time) ([]Entry, error) {
	var args struct {
		Progress string `json:"progress"`
	}
	// Arguments that are not a report's leave Progress empty and give no entry: the tool call refuses them anyway.
	_ = json.Unmarshal(arguments, &args)
	if strings.TrimSpace(args.Progress) == "" {
		return nil, nil
	}
	e, err := NewEntry(KindReport, ReportData{Text: cut(args.Progress)}, at)
	if err != nil {
		return nil, err
	}
	return []Entry{e}, nil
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
func (p *CodexParser) Result() (Usage, bool) {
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

// maxCodexStderr is how many characters of the end of codex's stderr a failure reason keeps.
const maxCodexStderr = 2000

// codexArgs is the argv of `codex exec`, reading its prompt from stdin, read-only, with the run's MCP endpoint at mcpURL
// as its one schematicx server whose tool calls may last limit. It resumes thread when that is not "".
func codexArgs(mcpURL string, limit time.Duration, model, thread string) []string {
	server := "mcp_servers." + MCPServerName
	args := []string{
		"exec", "--json", "--sandbox", "read-only", "--skip-git-repo-check",
		"-c", `approval_policy="never"`,
		"-c", server + `.url="` + mcpURL + `"`,
		"-c", fmt.Sprintf("%s.tool_timeout_sec=%d", server, int64(math.Ceil(limit.Seconds()))),
		"-c", server + `.default_tools_approval_mode="approve"`,
	}
	if model != "" {
		args = append(args, "--model", model)
	}
	if thread != "" {
		args = append(args, "resume", thread)
	}
	return append(args, "-")
}

// withoutEnv is env without the variable name. codex prefers an API key in its environment over the login of
// `codex login`, which is what a codex station runs on.
func withoutEnv(env []string, name string) []string {
	kept := make([]string, 0, len(env))
	for _, kv := range env {
		if !strings.HasPrefix(kv, name+"=") {
			kept = append(kept, kv)
		}
	}
	return kept
}

// codexExitReason is how codex exited, with the end of what it printed to stderr.
func codexExitReason(stderr string, waitErr error) string {
	var exitErr *exec.ExitError
	if !errors.As(waitErr, &exitErr) {
		return "codex failed: " + waitErr.Error()
	}
	if exitErr.ExitCode() < 0 {
		return "codex was stopped: " + exitErr.String()
	}
	output := strings.TrimSpace(stderr)
	if runes := []rune(output); len(runes) > maxCodexStderr {
		output = strings.TrimSpace(string(runes[len(runes)-maxCodexStderr:]))
	}
	if output == "" {
		output = "no output"
	}
	return fmt.Sprintf("codex exited with code %d: %s", exitErr.ExitCode(), output)
}
