package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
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

// disallowedMerge is Pulls whose gateway refuses each merge, as one started again without the repo in its may_merge.
type disallowedMerge struct{ engine.Pulls }

func (disallowedMerge) MergePullRequest(_ context.Context, repo string, _ int, _ string) (github.MergeAnswer, error) {
	return github.MergeAnswer{}, &gateway.MergeNotAllowedError{Repo: repo}
}

func TestMergePR_SaysTheGatewayMayNotMergeWhenItsMayMergeDoesNotListTheRepo(t *testing.T) {
	t.Parallel()

	// Given a mergeable pull request #5 in a repo the engine may merge in and the gateway may not
	f := checksFixture(t, &mergeGitHub{})
	f.engine.Pulls = disallowedMerge{f.engine.Pulls}

	// When the agent calls merge_pr
	answer := callMergePR(t, f, 5, "{}")

	// Then the refusal names the gateway's may_merge and does not blame GitHub
	want := "pull request #5 was not merged: the gateway may not merge pull requests of acme/widgets: " +
		"its may_merge does not list it. Do not work around this."
	if !answer.IsError || answer.Text != want {
		t.Errorf("answer = %+v, want an error %q", answer, want)
	}
}

// lateDisallowedMerge is disallowedMerge whose refusal of a merge arrives only once merge_pr's budget has run out.
type lateDisallowedMerge struct {
	disallowedMerge
	budget time.Duration
}

func (l lateDisallowedMerge) MergePullRequest(ctx context.Context, repo string, number int, sha string,
) (github.MergeAnswer, error) {
	// The budget began before this call, so it has run out once its whole length passed from here.
	time.Sleep(l.budget)
	return l.disallowedMerge.MergePullRequest(ctx, repo, number, sha)
}

func TestMergePR_SaysTheGatewayMayNotMergeWhenItsRefusalArrivesAfterTheBudgetRanOut(t *testing.T) {
	t.Parallel()

	// Given a mergeable pull request #5 whose merge the gateway refuses, unasked of GitHub, as merge_pr's budget runs out
	f := checksFixture(t, &mergeGitHub{})
	f.engine.GitHubRequestTimeout = time.Second
	f.engine.MergePRLimit = 5 * time.Second
	f.engine.Pulls = lateDisallowedMerge{disallowedMerge{f.engine.Pulls}, f.engine.MergePRLimit}

	// When the agent calls merge_pr
	answer := callMergePR(t, f, 5, "{}")

	// Then the refusal names the gateway's may_merge instead of a merge GitHub may have been asked
	want := "pull request #5 was not merged: the gateway may not merge pull requests of acme/widgets: " +
		"its may_merge does not list it. Do not work around this."
	if !answer.IsError || answer.Text != want {
		t.Errorf("answer = %+v, want an error %q", answer, want)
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

// commentNotFound starts comment_pr's answer to a comment on PR #12 whose answer was lost and that was not found.
const commentNotFound = "comment_pr: GitHub's answer was lost and the comment could not be found on pull request #12, " +
	"where it may still appear; call comment_pr again with the same text, which looks for it before posting"

// commentUnread starts comment_pr's answer to a comment on PR #12 whose answer was lost and that could not be looked for.
const commentUnread = "comment_pr: GitHub's answer was lost, so the comment may be on pull request #12 already"

// lostCommentFixture is a comment_pr fixture on PR #12 whose token's login is factory-bot and whose gateway loses
// the answer to each comment, posting it unless unsent.
func lostCommentFixture(t *testing.T, gh *commentPRGitHub, unsent bool) fixture {
	t.Helper()
	f := commentPRFixture(t, gh)
	f.engine.Pulls = lostCommentAnswer{Pulls: f.engine.Pulls, unsent: unsent}
	f.engine.Trust = github.NewTrust("factory-bot", nil)
	f.engine.LostAnswerDelay = time.Minute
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

func TestCommentPR_RecordsNothingWhenTheGatewaysAnswerWasLostAndGitHubHoldsOnlyAnEarlierCommentOfTheSameText(t *testing.T) {
	t.Parallel()

	// Given a station listing comment_pr whose open PR #12 holds the bot's earlier comment "hi" and never gets the new
	// one, with the gateway's answer lost
	gh := &commentPRGitHub{state: "open", earlier: []string{"hi"}}
	f := lostCommentFixture(t, gh, true)

	// When the agent calls comment_pr
	answer := commentPRRun(t, f, textArgs(t, "hi"))

	// Then the answer is an error saying the comment could not be found, and no comment entry is recorded
	want := commentNotFound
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

	// Then the answer is an error saying the comment may be on the PR already, and no comment entry is recorded
	want := commentUnread
	if !answer.IsError || !strings.HasPrefix(answer.Content[0].Text, want) {
		t.Errorf("answer = %+v, want an error starting %q", answer, want)
	}
	if got := commentEntries(t, f); len(got) != 0 {
		t.Errorf("comment entries = %+v, want none", got)
	}
}

func TestCommentPR_SaysTheCommentMayBePostedWhenTheLoginItPostsAsIsUnknown(t *testing.T) {
	t.Parallel()

	// Given a run whose comment on PR #12 is posted with its answer lost, and whose token's login is unknown
	gh := &commentPRGitHub{state: "open"}
	f := lostCommentFixture(t, gh, false)
	f.engine.Trust = github.NewTrust("", nil)

	// When the agent calls comment_pr
	answer := commentPRRun(t, f, textArgs(t, "hi"))

	// Then the answer is an error saying the comment may be on the PR already
	if !answer.IsError || !strings.HasPrefix(answer.Content[0].Text, commentUnread) {
		t.Errorf("answer = %+v, want an error starting %q", answer, commentUnread)
	}
}

func TestCommentPR_SaysTheLostCommentMayBePostedWhenTheNextCallCannotReadTheComments(t *testing.T) {
	t.Parallel()

	// Given a run whose comment on PR #12 lost its answer and was not found, and a GitHub whose comments are unreadable
	// since
	gh := &commentPRGitHub{state: "open"}
	f := lostCommentFixture(t, gh, true)
	tools, _ := commentPRTools(t, f)
	args := json.RawMessage(textArgs(t, "hi"))
	if answer, err := tools.Call(t.Context(), "comment_pr", args); err != nil || !answer.IsError {
		t.Fatalf("first call = %+v, %v; want an error answer", answer, err)
	}
	f.engine.Pulls = unreadableComments{f.engine.Pulls}

	// When the agent calls comment_pr again
	answer, err := tools.Call(t.Context(), "comment_pr", args)

	// Then the error says that the first comment may be on the PR already
	if err != nil || !answer.IsError || !strings.Contains(answer.Text, "may be on pull request #12 already") {
		t.Errorf("second call = %+v, %v; want an error saying the comment may be on the PR already", answer, err)
	}
}

// unreadableComments is Pulls whose PR comments cannot be read.
type unreadableComments struct{ engine.Pulls }

func (unreadableComments) PullRequestComments(context.Context, string, int) ([]github.IssueComment, error) {
	return nil, errors.New("GitHub answered 502")
}

func TestCommentPR_PostsNothingMoreWhenTheNextCallFindsTheCommentWhoseAnswerWasLost(t *testing.T) {
	t.Parallel()

	// Given a run that may only use comment_pr, whose gateway posts the comment on PR #12 and loses the answer, and a
	// GitHub that does not show the comment to the first call
	gh := &commentPRGitHub{state: "open", hidden: 1}
	f := grantedCommentFixture(t, gh)
	forRun := f.engine.ForRun
	f.engine.ForRun = func(runID int64, regrant func(context.Context) error) engine.RunClients {
		clients := forRun(runID, regrant)
		clients.Pulls = lostCommentAnswer{Pulls: clients.Pulls}
		return clients
	}
	f.engine.Trust = github.NewTrust("factory-bot", nil)
	f.engine.LostAnswerDelay = time.Minute
	setPR(t, f, 12)
	out := filepath.Join(t.TempDir(), "second")
	args := textArgs(t, "hi")

	// When the agent calls comment_pr twice with the same text
	fakeClaude(t, f.engine, "tool comment_pr '"+args+"' /dev/null\ntool comment_pr '"+args+"' '"+out+"'")
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the second call says the comment is there already, GitHub got it once, and the history holds one entry
	answer := readToolAnswer(t, out)
	if answer.IsError || !strings.Contains(answer.Content[0].Text, "nothing was posted again") {
		t.Errorf("second answer = %+v, want a non-error saying nothing was posted again", answer)
	}
	if got := gh.posted(); len(got) != 1 {
		t.Errorf("comments posted = %q, want one", got)
	}
	if got := commentEntries(t, f); len(got) != 1 || got[0].Text != "hi" {
		t.Errorf("comment entries = %+v, want one of \"hi\"", got)
	}
}

func TestCommentPR_DoesNotTakeAStrangersCommentOfTheSameTextForTheLostOne(t *testing.T) {
	t.Parallel()

	// Given a run whose comment "hi" on PR #12 never reaches GitHub, its answer lost, while a stranger posts "hi"
	gh := &commentPRGitHub{state: "open", strangers: []string{"hi"}}
	f := lostCommentFixture(t, gh, true)

	// When the agent calls comment_pr
	answer := commentPRRun(t, f, textArgs(t, "hi"))

	// Then the answer is an error saying the comment could not be found, and no comment entry is recorded
	if !answer.IsError || !strings.HasPrefix(answer.Content[0].Text, commentNotFound) {
		t.Errorf("answer = %+v, want an error starting %q", answer, commentNotFound)
	}
	if got := commentEntries(t, f); len(got) != 0 {
		t.Errorf("comment entries = %+v, want none", got)
	}
}

// failingRecord is a Store that fails to record a comment.
type failingRecord struct{ engine.Store }

func (failingRecord) RecordComment(context.Context, int64, factory.CommentAttempt, factory.Entry) (int64, error) {
	return 0, errors.New("disk full")
}

func TestCommentPR_PostsNothingMoreWhenCalledAgainAfterAPostedCommentCouldNotBeRecorded(t *testing.T) {
	t.Parallel()

	// Given a run whose comment on PR #12 was posted and answered, but could not be recorded in the history
	gh := &commentPRGitHub{state: "open"}
	f := commentPRFixture(t, gh)
	f.engine.Trust = github.NewTrust("factory-bot", nil)
	f.engine.LostAnswerDelay = time.Minute
	tools, _ := commentPRTools(t, f)
	args := json.RawMessage(textArgs(t, "hi"))
	recording := f.engine.Store
	f.engine.Store = failingRecord{recording}
	if answer, err := tools.Call(t.Context(), "comment_pr", args); err == nil {
		t.Fatalf("first call = %+v, want an error", answer)
	}
	f.engine.Store = recording

	// When the agent calls comment_pr again
	answer, err := tools.Call(t.Context(), "comment_pr", args)

	// Then it succeeds, with one comment posted and one entry recorded
	if err != nil || answer.IsError {
		t.Errorf("second call = %+v, %v; want a non-error", answer, err)
	}
	if posted, entries := gh.posted(), commentEntries(t, f); len(posted) != 1 || len(entries) != 1 {
		t.Errorf("%d comments posted with %d entries, want one each", len(posted), len(entries))
	}
}

func TestCommentPR_PostsTheCommentOnTheNextCallWhenTheLostOneNeverReachedGitHub(t *testing.T) {
	t.Parallel()

	// Given a run whose comment on PR #12 never reached GitHub, its answer lost
	gh := &commentPRGitHub{state: "open"}
	f := commentPRFixture(t, gh)
	answering := f.engine.Pulls
	f.engine.Pulls = lostCommentAnswer{Pulls: answering, unsent: true}
	f.engine.Trust = github.NewTrust("factory-bot", nil)
	f.engine.LostAnswerDelay = time.Minute
	tools, _ := commentPRTools(t, f)
	args := json.RawMessage(textArgs(t, "hi"))
	if answer, err := tools.Call(t.Context(), "comment_pr", args); err != nil || !answer.IsError {
		t.Fatalf("first call = %+v, %v; want an error answer", answer, err)
	}
	f.engine.Pulls = answering

	// When the agent calls comment_pr again, now answered
	answer, err := tools.Call(t.Context(), "comment_pr", args)

	// Then the comment is posted once and recorded once
	if err != nil || answer.IsError {
		t.Errorf("second call = %+v, %v; want a non-error", answer, err)
	}
	if posted, entries := gh.posted(), commentEntries(t, f); len(posted) != 1 || len(entries) != 1 {
		t.Errorf("%d comments posted with %d entries, want one each", len(posted), len(entries))
	}
}

func TestCommentPR_PostsANewCommentWhenCalledAgainAfterTheLostOneWasFound(t *testing.T) {
	t.Parallel()

	// Given a run whose comment "hi" on PR #12 lost its answer, was found and was answered as posted
	gh := &commentPRGitHub{state: "open"}
	f := lostCommentFixture(t, gh, false)
	tools, _ := commentPRTools(t, f)
	args := json.RawMessage(textArgs(t, "hi"))
	if answer, err := tools.Call(t.Context(), "comment_pr", args); err != nil || answer.IsError {
		t.Fatalf("first call = %+v, %v; want a non-error", answer, err)
	}

	// When the agent calls comment_pr again with "hi"
	answer, err := tools.Call(t.Context(), "comment_pr", args)

	// Then it is posted and recorded a second time
	if err != nil || answer.IsError {
		t.Errorf("second call = %+v, %v; want a non-error", answer, err)
	}
	if posted, entries := gh.posted(), commentEntries(t, f); len(posted) != 2 || len(entries) != 2 {
		t.Errorf("%d comments posted with %d entries, want two each", len(posted), len(entries))
	}
}

func TestCommentPR_SaysTheLostCommentMayStillAppearWhenGitHubRefusesTheNextOne(t *testing.T) {
	t.Parallel()

	// Given a run whose comment on PR #12 lost its answer and was not found, and a GitHub that refuses the next one
	gh := &commentPRGitHub{state: "open"}
	f := lostCommentFixture(t, gh, true)
	tools, _ := commentPRTools(t, f)
	args := json.RawMessage(textArgs(t, "hi"))
	if answer, err := tools.Call(t.Context(), "comment_pr", args); err != nil || !answer.IsError {
		t.Fatalf("first call = %+v, %v; want an error answer", answer, err)
	}
	f.engine.Pulls = refusedComment{f.engine.Pulls}

	// When the agent calls comment_pr again
	answer, err := tools.Call(t.Context(), "comment_pr", args)

	// Then the error says that the first comment may still appear
	if err != nil || !answer.IsError || !strings.Contains(answer.Text, "may still appear on pull request #12") {
		t.Errorf("second call = %+v, %v; want an error saying the first comment may still appear", answer, err)
	}
}

// refusedComment is Pulls whose comments GitHub refuses.
type refusedComment struct{ engine.Pulls }

func (refusedComment) CreateComment(context.Context, string, int, string) error {
	return errors.New("GitHub answered 403")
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
