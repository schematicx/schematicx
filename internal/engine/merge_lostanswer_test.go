package engine_test

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/gateway"
	"github.com/schematicx/schematicx/internal/github"
)

// lostMergeAnswer is Pulls whose merges GitHub carries out, but whose answer to each is lost on its way back from the
// gateway.
type lostMergeAnswer struct{ engine.Pulls }

func (l lostMergeAnswer) MergePullRequest(ctx context.Context, repo string, number int, sha string,
) (github.MergeAnswer, error) {
	if _, err := l.Pulls.MergePullRequest(ctx, repo, number, sha); err != nil {
		return github.MergeAnswer{}, err
	}
	return github.MergeAnswer{}, &gateway.OutcomeUnknownError{
		Method: http.MethodPut, Path: "/gateway/v1/repos/acme/widgets/pulls/5/merge", Err: io.ErrUnexpectedEOF,
	}
}

func TestMergePR_ReportsMergedWhenTheGatewaysAnswerToAMergeGitHubCarriedOutWasLost(t *testing.T) {
	t.Parallel()

	// Given GitHub merges pull request #5, and the gateway's answer to the merge is lost before any timeout
	gh := &mergeGitHub{}
	f := checksFixture(t, gh)
	f.engine.Pulls = lostMergeAnswer{f.engine.Pulls}

	// When the agent calls merge_pr
	answer := callMergePR(t, f, 5, "{}")

	// Then it reads the merge state and answers that #5 merged
	want := "Merged pull request #5 by squash; its branch is kept. Now call finish."
	if answer.IsError || answer.Text != want {
		t.Errorf("answer = %+v, want %q", answer, want)
	}
}

// lostCommentAnswer is Pulls whose comments GitHub posts, unless unsent, but whose answer to each is lost on its way
// back from the gateway.
type lostCommentAnswer struct {
	engine.Pulls
	unsent bool
}

func (l lostCommentAnswer) CreateComment(ctx context.Context, repo string, number int, body string) error {
	if !l.unsent {
		if err := l.Pulls.CreateComment(ctx, repo, number, body); err != nil {
			return err
		}
	}
	return &gateway.OutcomeUnknownError{
		Method: http.MethodPost, Path: "/gateway/v1/repos/acme/widgets/issues/12/comments", Err: io.ErrUnexpectedEOF,
	}
}

// lostCommentFixture is a comment_pr fixture on PR #12 whose token's login is factory-bot and whose gateway loses
// the answer to each comment, posting it unless unsent.
func lostCommentFixture(t *testing.T, gh *commentPRGitHub, unsent bool) fixture {
	t.Helper()
	f := commentPRFixture(t, gh)
	f.engine.Pulls = lostCommentAnswer{Pulls: f.engine.Pulls, unsent: unsent}
	f.engine.Trust = github.NewTrust("factory-bot", nil)
	setPR(t, f, 12)
	return f
}

func TestCommentPR_RecordsTheCommentWhenTheGatewaysAnswerWasLostButGitHubHasIt(t *testing.T) {
	t.Parallel()

	// Given a station listing comment_pr whose open PR #12 takes the comment, with the gateway's answer to it lost
	gh := &commentPRGitHub{state: "open"}
	f := lostCommentFixture(t, gh, false)

	// When the agent calls comment_pr
	answer := commentPRRun(t, f, textArgs(t, "hi"))

	// Then it answers that it commented, records one comment entry, and GitHub holds the comment once
	if answer.IsError || answer.Content[0].Text != "Commented on pull request #12." {
		t.Errorf("answer = %+v, want %q", answer, "Commented on pull request #12.")
	}
	if got := commentEntries(t, f); len(got) != 1 || got[0].PR != 12 || got[0].Text != "hi" {
		t.Errorf("comment entries = %+v, want one of \"hi\" on #12", got)
	}
	if got := gh.posted(); len(got) != 1 {
		t.Errorf("comments = %q, want the one comment", got)
	}
}

func TestCommentPR_SaysTheCommentIsNotPostedWhenTheGatewaysAnswerWasLostAndGitHubLacksIt(t *testing.T) {
	t.Parallel()

	// Given a station listing comment_pr whose open PR #12 never gets the comment, with the gateway's answer lost
	gh := &commentPRGitHub{state: "open"}
	f := lostCommentFixture(t, gh, true)

	// When the agent calls comment_pr
	answer := commentPRRun(t, f, textArgs(t, "hi"))

	// Then the answer is an error saying the comment is not on #12, and no comment entry is recorded
	want := "comment_pr: GitHub's answer was lost and the comment is not on pull request #12; call comment_pr again"
	if !answer.IsError || !strings.HasPrefix(answer.Content[0].Text, want) {
		t.Errorf("answer = %+v, want an error starting %q", answer, want)
	}
	if got := commentEntries(t, f); len(got) != 0 {
		t.Errorf("comment entries = %+v, want none", got)
	}
}

func TestCommentPR_SaysTheCommentMayBePostedWhenTheAnswerWasLostAndTheCommentsCannotBeRead(t *testing.T) {
	t.Parallel()

	// Given a station listing comment_pr whose open PR #12 takes the comment, with the gateway's answer to it lost
	// and the PR's comments unreadable
	gh := &commentPRGitHub{state: "open", listStatus: http.StatusInternalServerError}
	f := lostCommentFixture(t, gh, false)

	// When the agent calls comment_pr
	answer := commentPRRun(t, f, textArgs(t, "hi"))

	// Then the answer is an error saying the comment may be posted already, and no comment entry is recorded
	want := "comment_pr: GitHub's answer was lost, so the comment may be on pull request #12 already"
	if !answer.IsError || !strings.HasPrefix(answer.Content[0].Text, want) {
		t.Errorf("answer = %+v, want an error starting %q", answer, want)
	}
	if got := commentEntries(t, f); len(got) != 0 {
		t.Errorf("comment entries = %+v, want none", got)
	}
}

// lostReplyAnswer is Pulls whose review thread replies GitHub posts, but whose answer to each is lost on its way back
// from the gateway.
type lostReplyAnswer struct{ engine.Pulls }

func (l lostReplyAnswer) ReplyToReviewThread(ctx context.Context, threadID, body string) error {
	if err := l.Pulls.ReplyToReviewThread(ctx, threadID, body); err != nil {
		return err
	}
	return &gateway.OutcomeUnknownError{
		Method: http.MethodPost, Path: "/gateway/v1/review-threads/" + threadID + "/replies", Err: io.ErrUnexpectedEOF,
	}
}

func TestAnswerThread_SaysTheReplyMayBePostedWhenTheGatewaysAnswerWasLost(t *testing.T) {
	t.Parallel()

	// Given a station listing answer_thread whose PR #12 has the thread PRRT_1, with the gateway's answer to a reply lost
	gh := newAnswerThreadGitHub("open", false)
	f := answerThreadFixture(t, gh)
	f.engine.Pulls = lostReplyAnswer{f.engine.Pulls}
	setPR(t, f, 12)

	// When the agent answers PRRT_1
	answer := answerThreadRun(t, f, threadArgs(t, "PRRT_1", "Renamed it."))

	// Then the answer is an error saying the reply may be posted already or later, and to check the thread first
	want := "answer_thread: GitHub's answer was lost, so the reply may be posted already or still be posted; " +
		"check the thread with read_pr before calling answer_thread again"
	if !answer.IsError || !strings.HasPrefix(answer.Content[0].Text, want) {
		t.Errorf("answer = %+v, want an error starting %q", answer, want)
	}
}
