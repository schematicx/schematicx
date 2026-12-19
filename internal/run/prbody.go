package run

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"strings"
	"time"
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

type prSummaryInput struct {
	worktree, base, factory string
	issue                   int
	title, body             string
}

// prBodyWithSummary is the description of the PR from in.worktree: claude's summary of the change followed by a line
// closing the issue, or the fallback body when claude fails, times out or writes nothing. A work item without an issue
// gets no closing line.
func (r *Runner) prBodyWithSummary(ctx context.Context, in prSummaryInput) string {
	closes, implements := "", "This PR implements "+in.title
	if in.issue != 0 {
		closes = fmt.Sprintf("\n\nCloses #%d", in.issue)
		implements = fmt.Sprintf("This PR implements #%d: %s", in.issue, in.title)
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
	claude, err := exec.LookPath("claude")
	if err != nil {
		return "", fmt.Errorf("find claude: %w", err)
	}
	diff, err := git(ctx, in.worktree, "diff", "origin/"+in.base+"...HEAD")
	if err != nil {
		log.Warn("pr summary without the diff", "err", err)
		diff = ""
	}
	limit := r.PRSummaryLimit
	if limit == 0 {
		limit = DefaultPRSummaryLimit
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, claude, "-p", r.prSummaryPrompt(in, diff), "--output-format", "text",
		"--tools", "", "--strict-mcp-config")
	cmd.Dir = in.worktree
	killGroupOnCancel(cmd)
	cmd.WaitDelay = drainDelay
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return "", fmt.Errorf("claude ran past %s: %w", limit, ctx.Err())
	}
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return "", fmt.Errorf("claude: %w: %s", err, firstLine(string(exitErr.Stderr), err))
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

func (r *Runner) prSummaryPrompt(in prSummaryInput, diff string) string {
	prompt := builtinPRSummaryPrompt
	for _, f := range r.Definition.Current().Factories {
		if f.Key == in.factory && strings.TrimSpace(f.PRSummary) != "" {
			prompt = strings.TrimSpace(f.PRSummary)
		}
	}
	if len(diff) > maxPRDiffBytes {
		diff = diff[:maxPRDiffBytes] + "\n(the diff is cut off here)\n"
	}
	var b strings.Builder
	b.WriteString(prompt)
	for _, part := range []struct{ tag, text string }{
		{"issue_title", in.title}, {"issue_body", in.body}, {"diff", diff},
	} {
		fmt.Fprintf(&b, "\n\n<%s>\n%s\n</%s>", part.tag, tagEscaper.Replace(part.text), part.tag)
	}
	return b.String()
}

func (r *Runner) logger() *slog.Logger {
	if r.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return r.Logger
}
