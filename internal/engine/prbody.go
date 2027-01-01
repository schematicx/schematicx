package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/runner"
)

// Recreates app/build/PullRequestBody.kt and the summary part of app/agents/BuildPullRequests.kt of the old engine.

// DefaultPRSummaryLimit is how long claude may take to write a PR's summary before the fallback body is used.
const DefaultPRSummaryLimit = 5 * time.Minute

// builtinPRSummaryPrompt is the summary prompt of a factory without pr-summary.md.
const builtinPRSummaryPrompt = "Write the description of a pull request that implements the issue below, for the " +
	"people who review it. Summarise what the change does and why in a few short paragraphs or a bullet list, " +
	"based on the diff. Answer with the description only, in Markdown, without a title and without a closing line."

const maxPRDiffBytes = 64 << 10

const maxPRDiffStatBytes = 4 << 10

// prSummaryNoTools follows every summary prompt, pr-summary.md or not: claude runs without tools, and when it does not
// know, it writes a tool call out as text instead of a summary.
const prSummaryNoTools = "You have no tools: do not run commands or read files. Write the description only from the " +
	"issue, the diff and the diff stat above; when the diff is cut off, use the stat for the files it does not show."

// prSummaryInput's change is the one in the main-line worktree of the work item ref since origin/<base>, read for run
// runID. A Jira ticket's ticketKey is set; its title and body are then kept off GitHub.
type prSummaryInput struct {
	ref, base, factory string
	runID              int64
	issue              int
	ticketKey          string
	title, body        string
}

// prBodyWithSummary is the description of the PR from in.ref's main-line worktree: claude's summary of the change followed by a line
// closing the issue, or the fallback body when claude fails, times out or writes nothing. A work item without an issue
// gets no closing line, and one for a Jira ticket a line naming its key. A title holding tool-call markup is left out of
// the fallback body, so no body holds such markup.
func (r *Engine) prBodyWithSummary(ctx context.Context, in prSummaryInput) string {
	closes, implements := "", "This PR implements "+in.title
	switch titled := !holdsToolCallMarkup(in.title); {
	case in.ticketKey != "":
		implements = fmt.Sprintf("This PR implements %s.", in.ticketKey)
	case in.issue != 0 && titled:
		implements = fmt.Sprintf("This PR implements #%d: %s", in.issue, in.title)
	case in.issue != 0:
		implements = fmt.Sprintf("This PR implements #%d.", in.issue)
	case !titled:
		implements = "This PR implements its work item."
	}
	switch {
	case in.ticketKey != "":
		closes = "\n\nTicket: " + in.ticketKey
	case in.issue != 0:
		closes = fmt.Sprintf("\n\nCloses #%d", in.issue)
	}
	log := r.logger().With("issue", in.issue, "ref", in.ref)
	summary, err := r.prSummary(ctx, in, log)
	if err != nil {
		log.Warn("pr summary failed, using the fallback body", "err", err)
		return implements + closes
	}
	return summary + closes
}

func (r *Engine) prSummary(ctx context.Context, in prSummaryInput, log *slog.Logger) (string, error) {
	diffAnswer, err := r.act(ctx, in.ref, in.runID, runner.ActionRequest{
		Kind: runner.ActionDiff, Ref: in.ref, Base: in.base,
	})
	if err := failed(diffAnswer, err); err != nil {
		log.Warn("pr summary without the diff", "err", err)
	}
	diff := string(diffAnswer.Bytes)
	statAnswer, err := r.act(ctx, in.ref, in.runID, runner.ActionRequest{
		Kind: runner.ActionDiffStat, Ref: in.ref, Base: in.base,
	})
	stat := statAnswer.Text
	if err := failed(statAnswer, err); err != nil {
		log.Warn("pr summary without the diff stat", "err", err)
		stat = ""
	}
	limit := r.PRSummaryLimit
	if limit == 0 {
		limit = DefaultPRSummaryLimit
	}
	out, err := r.act(ctx, in.ref, in.runID, runner.ActionRequest{
		Kind: runner.ActionSummarize, Summary: runner.SummaryRequest{
			Ref: in.ref, Prompt: []byte(r.prSummaryPrompt(in, diff, stat)), TimeLimit: limit,
		},
	})
	if err := failed(out, err); err != nil {
		return "", err
	}
	summary := strings.TrimSpace(out.Text)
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

func (r *Engine) prSummaryPrompt(in prSummaryInput, diff, stat string) string {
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
	parts := []struct{ tag, text string }{{"diff", diff}, {"diff_stat", stat}}
	if in.ticketKey == "" {
		parts = append([]struct{ tag, text string }{{"issue_title", in.title}, {"issue_body", in.body}}, parts...)
	}
	var b strings.Builder
	b.WriteString(prompt)
	for _, part := range parts {
		fmt.Fprintf(&b, "\n\n<%s>\n%s\n</%s>", part.tag, tagEscaper.Replace(part.text), part.tag)
	}
	if ticket := prSummaryTicket(in); ticket != "" {
		b.WriteString("\n\n" + ticket)
	}
	b.WriteString("\n\n" + prSummaryNoTools)
	return b.String()
}

// prSummaryTicket names the ticket the PR is for after every summary prompt, pr-summary.md or not, because the
// factory adds the line naming it to the body and a guessed one would name another ticket.
func prSummaryTicket(in prSummaryInput) string {
	switch {
	case in.ticketKey != "":
		return fmt.Sprintf("This pull request is for Jira ticket %s. The factory adds the line naming it below your "+
			"description, so do not name the ticket again and write no GitHub issue number for it.", in.ticketKey)
	case in.issue != 0:
		return fmt.Sprintf("This pull request is for GitHub issue #%d. The factory adds the line that closes it "+
			"below your description, so write no ticket line of your own.", in.issue)
	}
	return ""
}

func (r *Engine) logger() *slog.Logger {
	if r.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return r.Logger
}
