package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"time"

	"github.com/schematicx/schematicx/internal/agentcli"
	"github.com/schematicx/schematicx/internal/commandoutput"
	"github.com/schematicx/schematicx/internal/process"
)

// SummaryRequest is a one-off claude call in the main-line worktree of the work item Ref: Prompt, answered as text
// within TimeLimit. Prompt is bytes since it holds a diff, which need not be UTF-8 and which JSON keeps only as bytes.
type SummaryRequest struct {
	Ref       string
	Prompt    []byte
	TimeLimit time.Duration
}

// Summarize runs claude without tools or MCP servers on req's prompt and gives what it printed. claude and the
// processes it started are killed when ctx ends or the time limit passes.
func (a *Agents) Summarize(ctx context.Context, req SummaryRequest) (string, error) {
	claude, err := agentcli.ClaudeProgram(a.ClaudeCommand)
	if err != nil {
		return "", fmt.Errorf("find claude: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, req.TimeLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, claude, "-p", "--output-format", "text", //nolint:gosec // claude is ClaudeCommand or found on PATH; arguments are built here, no shell
		"--tools", "", "--strict-mcp-config")
	cmd.Stdin = bytes.NewReader(req.Prompt)
	cmd.Dir = a.Folders.Path(req.Ref, 0)
	cmd.Env = agentcli.WithoutEnv(os.Environ(), append(a.alsoHidden(), a.HiddenEnvs...)...)
	process.KillGroupOnCancel(cmd)
	cmd.WaitDelay = process.DrainDelay
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return "", fmt.Errorf("claude ran past %s: %w", req.TimeLimit, ctx.Err())
	}
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return "", fmt.Errorf("claude: %w: %s", err, commandoutput.FirstLine(string(exitErr.Stderr), err))
		}
		return "", fmt.Errorf("claude: %w", err)
	}
	return string(out), nil
}
