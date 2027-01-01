package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/agentcli"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/worktree"
)

// Agents starts the agents' programs, claude and codex, one turn at a time, each in its run's worktree with the run's
// temporary folder as TMPDIR.
type Agents struct {
	// ClaudeCommand is the claude program; empty means claude on PATH.
	ClaudeCommand string
	// CodexCommand is the codex program; empty means codex on PATH.
	CodexCommand string
	// HiddenEnvs are the environment variables no agent's program gets.
	HiddenEnvs []string
	// CurrentHiddenEnvs, when set, gives more such variables, read as each program starts, so variables named after
	// start are hidden too.
	CurrentHiddenEnvs func() []string
	// Folders names the runs' worktrees and temporary folders.
	Folders *Folders
	// Logger receives the output lines a turn skips; nil discards them.
	Logger *slog.Logger
	// Now dates the outputs; nil means time.Now.
	Now func() time.Time
}

// TurnRequest is one turn of an agent: the run RunID of the work item Ref, in the worktree of the spawned run
// SpawnRunID (0 on the main line), on Provider's Model ("" for the program's default), with Prompt, going on in
// Session unless that is "". claude may use AllowedTools; the run's MCP endpoint is at MCPURL, and a tool call on it
// may last TimeLimit.
type TurnRequest struct {
	RunID        int64
	Ref          string
	SpawnRunID   int64
	Provider     string
	Model        string
	Prompt       string
	Session      string
	AllowedTools []string
	MCPURL       string
	TimeLimit    time.Duration
	// Authorization is the run's key, given to the agent's git as the Authorization header of its fetches from origin.
	Authorization string
	// Read has the agent work in the run's read folder (Folders.ReadPath), for a work item with no repo yet.
	Read bool
}

// Kind is what an Output is.
type Kind int

// The kinds of output a turn gives.
const (
	// Text is the agent's text.
	Text Kind = iota + 1
	// Report is the progress sentence of a report call.
	Report
	// Tools is a group of tool calls.
	Tools
	// End is the turn's result text.
	End
	// Answer is the answer of the one call in Tools, given before by a Tools output with the same call ID.
	Answer
)

// Output is one thing an agent's program printed, read at At. Text holds the text of a Text, Report or End output,
// Tools the calls of a Tools output or the one call of an Answer output.
type Output struct {
	Kind  Kind
	Text  string
	Tools []ToolCall
	At    time.Time
}

// ToolCall is one tool call: its ID in the program's stream, the tool, what it was called on, the first line of its
// result and its state, its Input and the text of its answer, Output, each with how many characters were left out of
// its middle. Waiting is set on a call given before its answer came. The fields left out when empty came with protocol
// version 2; an engine of version 1 refuses a report that names one.
type ToolCall struct {
	ID        string `json:",omitempty"`
	Name      string
	Arg       string
	Detail    string
	State     string
	Input     string `json:",omitempty"`
	InputCut  int    `json:",omitempty"`
	Output    string `json:",omitempty"`
	OutputCut int    `json:",omitempty"`
	Waiting   bool   `json:",omitempty"`
}

// Event is what one line of the program's output gave, and the session the output has named so far.
type Event struct {
	Outputs []Output
	Session string
}

// TurnEnd is how a turn ended: StartFailure when the program never started, else what its output reported and how it
// exited. ExitReason says how the program failed when ExitFailed; ResumeRefused tells that it refused to go on in
// the session, for RefusalReason. TimedOut tells that the runner ended the program at the turn's time limit.
type TurnEnd struct {
	StartFailure  string
	Usage         factory.Usage
	SawResult     bool
	Session       string
	LastMessage   string
	ResultError   string
	ExitFailed    bool
	ExitReason    string
	ResumeRefused bool
	RefusalReason string
	TimedOut      bool
}

// Turn is a started turn. Read Events until it closes, then End.
type Turn struct {
	events chan Event
	done   chan struct{}
	end    TurnEnd
}

// Events gives each line's outputs in the order the program printed them, and closes once the program has exited.
// The program waits while an event is not read.
func (t *Turn) Events() <-chan Event { return t.events }

// End waits for the turn to end and gives how it ended.
func (t *Turn) End() TurnEnd {
	<-t.done
	return t.end
}

func failedTurn(end TurnEnd) *Turn {
	t := &Turn{events: make(chan Event), done: make(chan struct{})}
	t.finish(end)
	return t
}

func (t *Turn) finish(end TurnEnd) {
	t.end = end
	close(t.done)
	close(t.events)
}

// Unavailable is why provider's program cannot be found, "" when it can.
func (a *Agents) Unavailable(provider string) string {
	_, reason := agentcli.Program(provider, a.ClaudeCommand, a.CodexCommand)
	return reason
}

// Start starts the turn req under ctx. Ending ctx stops the program; children it leaves behind are killed when it
// exits.
func (a *Agents) Start(ctx context.Context, req TurnRequest) *Turn {
	t := &Turn{events: make(chan Event), done: make(chan struct{})}
	program, reason := agentcli.Program(req.Provider, a.ClaudeCommand, a.CodexCommand)
	if reason != "" {
		t.finish(TurnEnd{StartFailure: reason})
		return t
	}
	run, err := a.turn(ctx, program, req)
	if err != nil {
		t.finish(TurnEnd{StartFailure: fmt.Sprintf("Could not start the turn: %v", err)})
		return t
	}
	go func() {
		// Run's error is only the callback's, which has none.
		end, _ := run.Run(ctx, func(outputs []agentcli.Output, session string) error {
			t.events <- Event{Outputs: outputsOf(outputs), Session: session}
			return nil
		})
		t.finish(endOf(end))
	}()
	return t
}

func (a *Agents) turn(ctx context.Context, program string, req TurnRequest) (agentcli.Turn, error) {
	tmp := a.Folders.tmpPath(req.RunID)
	dir := a.Folders.Path(req.Ref, req.SpawnRunID)
	if req.Read {
		dir = a.Folders.ReadPath(req.RunID)
	}
	origin := ""
	if req.Authorization != "" {
		origin = worktree.OriginURL(ctx, dir)
	}
	t := agentcli.Turn{
		Program: program, Provider: req.Provider, Dir: dir, Stdin: req.Prompt, Now: a.now,
		Log: a.logger().With("work_item", req.Ref, "run", req.RunID),
	}
	if req.Provider == factory.ProviderCodex {
		// codex prefers an API key in its environment over the login of `codex login`, which a codex station runs on.
		env, err := a.env(ctx, req, dir, origin, "OPENAI_API_KEY", "TMPDIR")
		if err != nil {
			return agentcli.Turn{}, err
		}
		t.Env = slices.Concat(env, []string{"TMPDIR=" + tmp})
		t.Args = agentcli.CodexArgs(req.MCPURL, req.TimeLimit, req.Model, req.Session)
		return t, nil
	}
	mcpConfig, err := mcpConfig(req.MCPURL)
	if err != nil {
		return agentcli.Turn{}, fmt.Errorf("write the MCP config: %w", err)
	}
	env, err := a.env(ctx, req, dir, origin, "TMPDIR")
	if err != nil {
		return agentcli.Turn{}, err
	}
	// claude's own MCP call timeout would otherwise end a long tool call before the run's time limit does.
	t.Env = slices.Concat(env, []string{
		fmt.Sprintf("MCP_TOOL_TIMEOUT=%d", req.TimeLimit.Milliseconds()),
		"TMPDIR=" + tmp,
	})
	t.Args = agentcli.ClaudeArgs(req.AllowedTools, mcpConfig, req.Model, req.Session)
	return t, nil
}

// env is the agent's program's environment without hidden and the hidden variables, with req's key for git's
// requests to origin, and with factory.CommitName and factory.CommitEmail as the author and committer of git's commits
// in dir for what its settings there name nobody for, unless the environment already names them.
func (a *Agents) env(ctx context.Context, req TurnRequest, dir, origin string, hidden ...string) ([]string, error) {
	env := agentcli.WithoutEnv(os.Environ(), append(a.alsoHidden(hidden...), a.HiddenEnvs...)...)
	if req.Authorization != "" {
		env = worktree.KeyEnv(env, origin, req.Authorization)
	}
	missing, err := missingIdentity(ctx, dir, env)
	if err != nil {
		return nil, err
	}
	for _, key := range missing {
		variables := []string{"GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME"}
		if key[0] == "user.email" {
			variables = []string{"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"}
		}
		for _, name := range variables {
			if !slices.ContainsFunc(env, func(kv string) bool { return strings.HasPrefix(kv, name+"=") }) {
				env = append(env, name+"="+key[1])
			}
		}
	}
	return env, nil
}

// alsoHidden are names and the CurrentHiddenEnvs of now, the variables an agent's program misses besides HiddenEnvs.
func (a *Agents) alsoHidden(names ...string) []string {
	if a.CurrentHiddenEnvs == nil {
		return names
	}
	return slices.Concat(names, a.CurrentHiddenEnvs())
}

// mcpConfig is claude's --mcp-config naming one server, the run's endpoint at url.
func mcpConfig(url string) (string, error) {
	type server struct {
		Type string `json:"type"`
		URL  string `json:"url"`
	}
	raw, err := json.Marshal(map[string]map[string]server{"mcpServers": {
		factory.MCPServerName: {Type: "http", URL: url},
	}})
	return string(raw), err
}

func (a *Agents) now() time.Time {
	if a.Now == nil {
		return time.Now()
	}
	return a.Now()
}

func (a *Agents) logger() *slog.Logger {
	if a.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return a.Logger
}

func endOf(e agentcli.TurnEnd) TurnEnd {
	end := TurnEnd{
		StartFailure: e.StartFailure, Usage: e.Usage, SawResult: e.SawResult, Session: e.Session,
		LastMessage: e.LastMessage, ResultError: e.ResultError, ExitFailed: e.WaitErr != nil,
		ResumeRefused: e.StartFailure == "" && e.ResumeRefused(),
	}
	if end.ExitFailed {
		end.ExitReason = e.ExitReason()
	}
	if end.ResumeRefused {
		end.RefusalReason = e.RefusalReason()
	}
	return end
}

// Parser reads an agent program's output, one line at a time, into outputs.
type Parser struct {
	p agentcli.Parser
}

// NewClaudeParser reads claude's stream-json output.
func NewClaudeParser(log *slog.Logger) Parser { return Parser{agentcli.NewStreamParser(log)} }

// NewCodexParser reads codex's --json output.
func NewCodexParser(log *slog.Logger) Parser { return Parser{agentcli.NewCodexParser(log)} }

// Feed reads one line and returns the outputs it completes, read at at.
func (p Parser) Feed(line []byte, at time.Time) []Output {
	return outputsOf(p.p.Feed(line, at))
}

func outputsOf(outputs []agentcli.Output) []Output {
	out := make([]Output, 0, len(outputs))
	for _, o := range outputs {
		var tools []ToolCall
		for _, c := range o.Tools {
			tools = append(tools, ToolCall{
				ID: c.ID, Name: c.Name, Arg: c.Arg, Detail: c.Detail, State: c.State,
				Input: c.Input, InputCut: c.InputCut, Output: c.Output, OutputCut: c.OutputCut, Waiting: c.Waiting,
			})
		}
		out = append(out, Output{Kind: kindOf(o.Kind), Text: o.Text, Tools: tools, At: o.At})
	}
	return out
}

func kindOf(k agentcli.Kind) Kind {
	switch k {
	case agentcli.Text:
		return Text
	case agentcli.Report:
		return Report
	case agentcli.Tools:
		return Tools
	case agentcli.End:
		return End
	case agentcli.Answer:
		return Answer
	default:
		return Kind(0)
	}
}
