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

// lostCommentAnswer is Pulls whose comments GitHub posts, but whose answer to each is lost on its way back from the
// gateway.
type lostCommentAnswer struct{ engine.Pulls }

func (l lostCommentAnswer) CreateComment(ctx context.Context, repo string, number int, body string) error {
	if err := l.Pulls.CreateComment(ctx, repo, number, body); err != nil {
		return err
	}
	return &gateway.OutcomeUnknownError{
		Method: http.MethodPost, Path: "/gateway/v1/repos/acme/widgets/issues/12/comments", Err: io.ErrUnexpectedEOF,
	}
}

func TestCommentPR_SaysTheCommentMayBePostedWhenTheGatewaysAnswerWasLost(t *testing.T) {
	t.Parallel()

	// Given a station listing comment_pr whose open PR #12 takes the comment, with the gateway's answer to it lost
	gh := &commentPRGitHub{state: "open"}
	f := commentPRFixture(t, gh)
	f.engine.Pulls = lostCommentAnswer{f.engine.Pulls}
	setPR(t, f, 12)

	// When the agent calls comment_pr
	answer := commentPRRun(t, f, textArgs(t, "hi"))

	// Then the answer is an error saying the comment may be posted already, not that GitHub could not be reached
	want := "comment_pr: GitHub's answer was lost, so the comment may be on pull request #12 already"
	if !answer.IsError || !strings.HasPrefix(answer.Content[0].Text, want) {
		t.Errorf("answer = %+v, want an error starting %q", answer, want)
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
