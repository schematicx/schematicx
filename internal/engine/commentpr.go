package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/schematicx/schematicx/internal/commandoutput"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
)

const (
	commentPRName     = "comment_pr"
	commentPRMaxRunes = 4000
)

var commentPRTool = mcpTool{
	name:   commentPRName,
	listed: true,
	info: func(factory.Station) ToolInfo {
		return ToolInfo{
			Name: commentPRName,
			Description: "Post one comment on the work item's own open pull request. The text is plain Markdown of " +
				"at most 4,000 characters.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"text":{"type":"string",` +
				`"description":"The comment, plain Markdown of at most 4,000 characters."}},"required":["text"],` +
				`"additionalProperties":false}`),
		}
	},
	call: callCommentPR,
}

func callCommentPR(ctx context.Context, s ToolSet, args json.RawMessage) (ToolResult, error) {
	var in struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(args, &in)
	if strings.TrimSpace(in.Text) == "" {
		return refused("comment_pr: the text is empty; it takes {\"text\": string}."), nil
	}
	if n := utf8.RuneCountInString(in.Text); n > commentPRMaxRunes {
		return refused(fmt.Sprintf("comment_pr: the text is %d characters long, more than %d.", n,
			commentPRMaxRunes)), nil
	}
	if s.pulls() == nil {
		return refused("comment_pr cannot reach GitHub: no GitHub client is set up."), nil
	}
	poster, ok := s.poster()
	if !ok {
		return refused(fmt.Sprintf("comment_pr cannot post as %s: no such identity is set up.", s.station.PostsAs)), nil
	}
	if s.identityUnchecked() {
		return refused(fmt.Sprintf("comment_pr cannot post as %s yet: %s", s.station.PostsAs, uncheckedIdentities)), nil
	}
	number, _, err := s.engine.Store.PullRequest(ctx, s.run.ID)
	if err != nil {
		return ToolResult{}, err
	}
	if number == 0 {
		return refused("comment_pr: the work item has no pull request yet."), nil
	}
	pr, err := s.pulls().PullRequest(ctx, s.run.Repo, number)
	if err != nil {
		return refused("comment_pr could not reach GitHub: " + commandoutput.FirstLine(err.Error(), err)), nil
	}
	if pr.Merged {
		return refused(fmt.Sprintf("comment_pr: pull request #%d is merged.", number)), nil
	}
	if pr.State != "open" {
		return refused(fmt.Sprintf("comment_pr: pull request #%d is closed.", number)), nil
	}
	// One call at a time, so an overlapping retry cannot post before the first call's comment is looked for.
	unlock := s.engine.lockRef(fmt.Sprintf("comment_pr %d", s.run.ID))
	defer unlock()
	attempt, lost, err := s.engine.Store.CommentAttempt(ctx, s.run.ID, number, in.Text)
	if err != nil {
		return ToolResult{}, err
	}
	// Someone may have edited or deleted the comment since, so a found one is not looked for again.
	if attempt.Recorded {
		return alreadyCommented(number), nil
	}
	if lost {
		shown, err := s.showsComment(ctx, attempt)
		if err != nil {
			return refused(fmt.Sprintf("comment_pr could not check whether your last comment reached pull request #%d; "+
				"nothing was posted, call comment_pr again: %s", number, commandoutput.FirstLine(err.Error(), err))), nil
		}
		if shown {
			if err := s.recordFoundComment(ctx, attempt); err != nil {
				return ToolResult{}, err
			}
			return alreadyCommented(number), nil
		}
	} else {
		comments, err := s.pulls().PullRequestComments(ctx, s.run.Repo, number)
		if err != nil {
			return refused("comment_pr could not reach GitHub: " + commandoutput.FirstLine(err.Error(), err)), nil
		}
		attempt = factory.CommentAttempt{PR: number, Text: in.Text}
		for _, c := range comments {
			attempt.AfterID = max(attempt.AfterID, c.ID)
		}
		// Stored before posting, so that a comment GitHub took but whose answer was lost is found on the next call.
		if err := s.engine.Store.SaveCommentAttempt(ctx, s.run.ID, attempt); err != nil {
			return ToolResult{}, err
		}
	}
	// A comment GitHub may already hold must reach the history even when the agent's call is canceled meanwhile.
	ctx = context.WithoutCancel(ctx)
	if err := poster.CreateComment(ctx, s.run.Repo, number, in.Text); err != nil {
		if outcomeUnknown(err) {
			return s.commentUnanswered(ctx, attempt, err)
		}
		if !lost {
			if err := s.engine.Store.DeleteCommentAttempt(ctx, s.run.ID, number, in.Text); err != nil {
				return ToolResult{}, err
			}
		}
		reason := "comment_pr could not reach GitHub: " + commandoutput.FirstLine(err.Error(), err)
		if lost {
			reason += fmt.Sprintf(". The comment of your earlier call, whose answer was lost, may still appear on pull "+
				"request #%d; call comment_pr again with the same text, which looks for it before posting", number)
		}
		return refused(reason), nil
	}
	if err := s.recordComment(ctx, number, in.Text); err != nil {
		return ToolResult{}, err
	}
	if err := s.engine.Store.DeleteCommentAttempt(ctx, s.run.ID, number, in.Text); err != nil {
		return ToolResult{}, err
	}
	return commented(number), nil
}

func commented(number int) ToolResult {
	return ToolResult{Text: fmt.Sprintf("Commented on pull request #%d.", number)}
}

func alreadyCommented(number int) ToolResult {
	return ToolResult{Text: fmt.Sprintf("Pull request #%d already got this comment from your earlier call, whose "+
		"answer was lost; nothing was posted again.", number)}
}

// commentUnanswered answers attempt, whose post lost its answer with lost, by looking for the comment on the PR. The
// attempt stays stored also when it is found, so the same call again posts nothing more.
func (s ToolSet) commentUnanswered(ctx context.Context, attempt factory.CommentAttempt, lost error) (ToolResult, error) {
	shown, err := s.showsComment(ctx, attempt)
	if !shown {
		err = errors.Join(lost, err)
		return refused(fmt.Sprintf("comment_pr: GitHub's answer was lost and the comment could not be found on pull "+
			"request #%d, where it may still appear; call comment_pr again with the same text, which looks for it "+
			"before posting: %s", attempt.PR, commandoutput.FirstLine(err.Error(), err))), nil
	}
	if err := s.recordFoundComment(ctx, attempt); err != nil {
		return ToolResult{}, err
	}
	return commented(attempt.PR), nil
}

// showsComment reports whether the PR holds attempt's comment by the login the run posts as, giving GitHub some seconds
// to show it. Only a comment newer than the attempt counts, as an earlier one may hold the same text.
func (s ToolSet) showsComment(ctx context.Context, attempt factory.CommentAttempt) (bool, error) {
	_, login, whose, ok := s.answerer(ctx)
	if !ok || login == "" {
		return false, fmt.Errorf("could not read %s login from GitHub", whose)
	}
	return github.LookFor(ctx, s.engine.LostAnswerDelay, func(ctx context.Context) (bool, error) {
		comments, err := s.pulls().PullRequestComments(ctx, s.run.Repo, attempt.PR)
		if err != nil {
			return false, err
		}
		for _, c := range comments {
			if c.ID > attempt.AfterID && strings.EqualFold(c.Author, login) && sameBody(c.Body, attempt.Text) {
				return true, nil
			}
		}
		return false, nil
	})
}

// recordFoundComment records attempt's comment, found on the PR, in the run's history unless it is there already.
func (s ToolSet) recordFoundComment(ctx context.Context, attempt factory.CommentAttempt) error {
	if attempt.Recorded {
		return nil
	}
	if err := s.recordComment(ctx, attempt.PR, attempt.Text); err != nil {
		return err
	}
	attempt.Recorded = true
	return s.engine.Store.SaveCommentAttempt(ctx, s.run.ID, attempt)
}

// recordComment records the comment of text on pull request number in the run's history.
func (s ToolSet) recordComment(ctx context.Context, number int, text string) error {
	if err := s.recordAnswer(ctx, factory.CommentData{PR: number, Text: text}, true); err != nil {
		return fmt.Errorf("record comment on PR #%d of run %d: %w", number, s.run.ID, err)
	}
	return nil
}
