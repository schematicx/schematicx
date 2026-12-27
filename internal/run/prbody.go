package run

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/agentcli"
	"github.com/schematicx/schematicx/internal/process"
	"github.com/schematicx/schematicx/internal/worktree"
)

// Recreates app/build/PullRequestBody.kt and the summary part of app/agents/BuildPullRequests.kt of the old engine.

// DefaultPRSummaryLimit is how long claude may take to write a PR's summary before the fallback body is used.
const DefaultPRSummaryLimit = 5 * time.Minute

// builtinPRSummaryPrompt is the summary prompt of a factory without pr-summary.md.
const builtinPRSummaryPrompt = "Write the description of a pull request that implements the issue below, for the " +
	"people who review it. Summarise what the change does and why in a few short paragraphs or a bullet list, " +
	"based on the diff. Answer with the description only, in Markdown, without a title and without a closing line."

// maxPRDiffBytes keeps the prompt, which goes to claude as one argument, under Linux's 128 KiB limit per argument.
const maxPRDiffBytes = 64 << 10

// maxPRDiffStatBytes keeps the diff stat small enough that the prompt with the cut diff stays under that limit too.
const maxPRDiffStatBytes = 4 << 10

// prSummaryNoTools follows every summary prompt, pr-summary.md or not: claude runs without tools, and when it does not
// know, it writes a tool call out as text instead of a summary.
const prSummaryNoTools = "You have no tools: do not run commands or read files. Write the description only from the " +
	"issue, the diff and the diff stat above; when the diff is cut off, use the stat for the files it does not show."

type prSummaryInput struct {
	worktree, base, factory string
	issue                   int
	title, body             string
}

// prBodyWithSummary is the description of the PR from in.worktree: claude's summary of the change followed by a line
// closing the issue, or the fallback body when claude fails, times out or writes nothing. A work item without an issue
// gets no closing line. A title holding tool-call markup is left out of the fallback body, so no body holds such markup.
func (r *Runner) prBodyWithSummary(ctx context.Context, in prSummaryInput) string {
	closes, implements := "", "This PR implements "+in.title
	switch titled := !holdsToolCallMarkup(in.title); {
	case in.issue != 0 && titled:
		implements = fmt.Sprintf("This PR implements #%d: %s", in.issue, in.title)
	case in.issue != 0:
		implements = fmt.Sprintf("This PR implements #%d.", in.issue)
	case !titled:
		implements = "This PR implements its work item."
	}
	if in.issue != 0 {
		closes = fmt.Sprintf("\n\nCloses #%d", in.issue)
	}
	log := r.logger().With("issue", in.issue, "worktree", in.worktree)
	summary, err := r.prSummary(ctx, in, log)
	if err != nil {
		log.Warn("pr summary failed, using the fallback body", "err", err)
		return implements + closes
	}
	return summary + closes
}

func (r *Runner) prSummary(ctx context.Context, in prSummaryInput, log *slog.Logger) (string, error) {
	claude, err := agentcli.ClaudeProgram(r.ClaudeCommand)
	if err != nil {
		return "", fmt.Errorf("find claude: %w", err)
	}
	diff, err := worktree.Git(ctx, in.worktree, "diff", "origin/"+in.base+"...HEAD")
	if err != nil {
		log.Warn("pr summary without the diff", "err", err)
		diff = ""
	}
	stat, err := worktree.Git(ctx, in.worktree, "diff", "--stat", "origin/"+in.base+"...HEAD")
	if err != nil {
		log.Warn("pr summary without the diff stat", "err", err)
		stat = ""
	}
	limit := r.PRSummaryLimit
	if limit == 0 {
		limit = DefaultPRSummaryLimit
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, claude, "-p", r.prSummaryPrompt(in, diff, stat), "--output-format", "text", //nolint:gosec // claude is ClaudeCommand or found on PATH; arguments are built here, no shell
		"--tools", "", "--strict-mcp-config")
	cmd.Dir = in.worktree
	cmd.Env = agentcli.WithoutEnv(os.Environ(), r.TokenEnvs...)
	process.KillGroupOnCancel(cmd)
	cmd.WaitDelay = process.DrainDelay
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return "", fmt.Errorf("claude ran past %s: %w", limit, ctx.Err())
	}
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return "", fmt.Errorf("claude: %w: %s", err, worktree.FirstLine(string(exitErr.Stderr), err))
		}
		return "", fmt.Errorf("claude: %w", err)
	}
	summary := strings.TrimSpace(string(out))
	if summary == "" {
		return "", errors.New("claude wrote no summary")
	}
	if holdsToolCallMarkup(summary) {
		return "", errors.New("claude wrote tool-call markup instead of a summary")
	}
	return summary, nil
}

// toolCallMarkers are traces of a tool call that claude wrote out as text, which no PR summary may hold.
var toolCallMarkers = []string{"<invoke", "<parameter", "<function_calls>", "antml:"}

func holdsToolCallMarkup(summary string) bool {
	for _, m := range toolCallMarkers {
		if strings.Contains(summary, m) {
			return true
		}
	}
	return false
}

func (r *Runner) prSummaryPrompt(in prSummaryInput, diff, stat string) string {
	prompt := builtinPRSummaryPrompt
	for _, f := range r.Definition.Current().Factories {
		if f.Key == in.factory && strings.TrimSpace(f.PRSummary) != "" {
			prompt = strings.TrimSpace(f.PRSummary)
		}
	}
	if len(diff) > maxPRDiffBytes {
		diff = diff[:maxPRDiffBytes] + "\n(the diff is cut off here)\n"
	}
	if len(stat) > maxPRDiffStatBytes {
		stat = stat[:maxPRDiffStatBytes] + "\n(the diff stat is cut off here)\n"
	}
	var b strings.Builder
	b.WriteString(prompt)
	for _, part := range []struct{ tag, text string }{
		{"issue_title", in.title}, {"issue_body", in.body}, {"diff", diff}, {"diff_stat", stat},
	} {
		fmt.Fprintf(&b, "\n\n<%s>\n%s\n</%s>", part.tag, tagEscaper.Replace(part.text), part.tag)
	}
	b.WriteString("\n\n" + prSummaryNoTools)
	return b.String()
}

func (r *Runner) logger() *slog.Logger {
	if r.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return r.Logger
}
