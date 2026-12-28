package engine_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// lengthenThread adds comments by alice to the thread at index i of PR #12 until it holds 150.
func lengthenThread(gh *answerThreadGitHub, i int) {
	thread := &gh.threads[12][i]
	for len(thread.comments) < 150 {
		thread.comments = append(thread.comments, map[string]any{
			"id": fmt.Sprintf("L%d", len(thread.comments)), "author": map[string]any{"login": "alice"}, "body": "And this?",
		})
	}
}

func TestAnswerThread_PostsTheReplyOnAThreadOf150Comments(t *testing.T) {
	t.Parallel()

	// Given a station listing answer_thread whose work item's open PR #12 has PRRT_1 holding 150 comments
	gh := newAnswerThreadGitHub("open", false)
	lengthenThread(gh, 0)
	f := answerThreadFixture(t, gh)
	setPR(t, f, 12)

	// When the agent answers PRRT_1
	answer := answerThreadRun(t, f, threadArgs(t, "PRRT_1", "Renamed it."))

	// Then the answer is a success and the reply is posted once in PRRT_1
	if answer.IsError {
		t.Errorf("answer = %+v, want a non-error", answer)
	}
	replies, _ := gh.posted()
	want := []answerReply{{Thread: "PRRT_1", Body: "Renamed it.\n\n" + threadAnswerMarker(t)}}
	if diff := cmp.Diff(want, replies); diff != "" {
		t.Errorf("replies (-want +got):\n%s", diff)
	}
}

func TestAnswerThread_PostsOnceWhenCalledTwiceWithTheSameTextOnAThreadOfMoreThan100Comments(t *testing.T) {
	t.Parallel()

	// Given a station listing answer_thread whose work item's open PR #12 has PRRT_1 holding 150 comments
	gh := newAnswerThreadGitHub("open", false)
	lengthenThread(gh, 0)
	f := answerThreadFixture(t, gh)
	setPR(t, f, 12)

	// When the agent answers PRRT_1 twice with the same text
	args := threadArgs(t, "PRRT_1", "Renamed it.")
	answer := answerThreadRun(t, f, args, args)

	// Then the second answer is a success and one reply is posted in total
	if answer.IsError {
		t.Errorf("answer = %+v, want a non-error", answer)
	}
	if replies, _ := gh.posted(); len(replies) != 1 {
		t.Errorf("replies = %+v, want one", replies)
	}
}

func TestAnswerThread_PostsADifferentTextAfterAnEarlierAnswerOnAThreadOfMoreThan100Comments(t *testing.T) {
	t.Parallel()

	// Given a station listing answer_thread whose work item's open PR #12 has PRRT_1 holding 150 comments
	gh := newAnswerThreadGitHub("open", false)
	lengthenThread(gh, 0)
	f := answerThreadFixture(t, gh)
	setPR(t, f, 12)

	// When the agent answers PRRT_1 and then answers it again with another text
	answerThreadRun(t, f, threadArgs(t, "PRRT_1", "Renamed it."), threadArgs(t, "PRRT_1", "Renamed the test too."))

	// Then both replies are posted, in order
	replies, _ := gh.posted()
	want := []answerReply{
		{Thread: "PRRT_1", Body: "Renamed it.\n\n" + threadAnswerMarker(t)},
		{Thread: "PRRT_1", Body: "Renamed the test too.\n\n" + threadAnswerMarker(t)},
	}
	if diff := cmp.Diff(want, replies); diff != "" {
		t.Errorf("replies (-want +got):\n%s", diff)
	}
}

func TestAnswerThread_WithResolvePostsAndResolvesOnceOnABotThreadOfMoreThan100Comments(t *testing.T) {
	t.Parallel()

	// Given a station listing answer_thread whose work item's open PR #12 has PRRT_2, started by a bot, holding 150
	// comments
	gh := newAnswerThreadGitHub("open", false)
	lengthenThread(gh, 1)
	f := answerThreadFixture(t, gh)
	setPR(t, f, 12)

	// When the agent answers and resolves PRRT_2 twice with the same text
	args := resolveArgs(t, "PRRT_2", "Fixed in the last commit.")
	answer := answerThreadRun(t, f, args, args)

	// Then the second answer is a success, and one reply and one resolve of PRRT_2 are sent in total
	if answer.IsError {
		t.Errorf("answer = %+v, want a non-error", answer)
	}
	if replies, _ := gh.posted(); len(replies) != 1 {
		t.Errorf("replies = %+v, want one", replies)
	}
	if diff := cmp.Diff([]string{"PRRT_2"}, gh.resolved()); diff != "" {
		t.Errorf("resolved threads (-want +got):\n%s", diff)
	}
}

func TestAnswerThread_WithResolveNeitherPostsNorResolvesWhenTheEarlierAnswerIsPushedOutOfTheLast100(t *testing.T) {
	t.Parallel()

	// Given PR #12 whose bot thread PRRT_2 gets 150 reviewer comments right after the run answers it with "Fixed."
	gh := newAnswerThreadGitHub("open", false)
	gh.afterReply = map[string]any{"id": "L", "author": map[string]any{"login": "alice"}, "body": "Still broken."}
	gh.afterReplies = 150
	f := answerThreadFixture(t, gh)
	setPR(t, f, 12)

	// When the agent answers PRRT_2 with "Fixed." and then retries the same text with resolve
	answer := answerThreadRun(t, f, threadArgs(t, "PRRT_2", "Fixed."), resolveArgs(t, "PRRT_2", "Fixed."))

	// Then no second reply is posted, nothing is resolved, and the answer says comments follow the earlier answer
	if replies, _ := gh.posted(); len(replies) != 1 {
		t.Errorf("replies = %+v, want only the first", replies)
	}
	if resolved := gh.resolved(); len(resolved) != 0 {
		t.Errorf("resolved = %v, want none", resolved)
	}
	if answer.IsError || !strings.Contains(answer.Content[0].Text, "a comment follows it") {
		t.Errorf("answer = %+v, want a success saying a comment follows the earlier answer", answer)
	}
}

func TestAnswerThread_WithResolveNeitherPostsNorResolvesWhenALostAnswerIsPushedOutOfTheLast100(t *testing.T) {
	t.Parallel()

	// Given PR #12 whose bot thread PRRT_2 holds factory-bot's answer "Fixed.", posted by a call whose response was
	// lost, and then 150 reviewer comments
	gh := newAnswerThreadGitHub("open", false)
	thread := &gh.threads[12][1]
	thread.comments = append(thread.comments, map[string]any{
		"id": "R", "author": map[string]any{"login": "factory-bot"}, "body": answerThreadBody(t, "Fixed."),
	})
	lengthenThread(gh, 1)
	thread.comments = append(thread.comments, map[string]any{
		"id": "L", "author": map[string]any{"login": "alice"}, "body": "Still broken.",
	})
	f := answerThreadFixture(t, gh)
	setPR(t, f, 12)

	// When the agent retries the answer with the same text and resolve
	answer := answerThreadRun(t, f, resolveArgs(t, "PRRT_2", "Fixed."))

	// Then nothing is posted or resolved, and the answer says a comment follows the earlier answer
	if replies, _ := gh.posted(); len(replies) != 0 {
		t.Errorf("replies = %+v, want none", replies)
	}
	if resolved := gh.resolved(); len(resolved) != 0 {
		t.Errorf("resolved = %v, want none", resolved)
	}
	if answer.IsError || !strings.Contains(answer.Content[0].Text, "a comment follows it") {
		t.Errorf("answer = %+v, want a success saying a comment follows the earlier answer", answer)
	}
}

func TestAnswerThread_IsRefusedAndPostsNothingWhenALongThreadsCommentsCannotBeReadWhole(t *testing.T) {
	t.Parallel()

	// Given PR #12 whose thread PRRT_1 holds 150 comments, the whole of which GitHub cannot answer
	gh := newAnswerThreadGitHub("open", false)
	lengthenThread(gh, 0)
	gh.commentsFail = true
	f := answerThreadFixture(t, gh)
	setPR(t, f, 12)

	// When the agent answers PRRT_1
	answer := answerThreadRun(t, f, threadArgs(t, "PRRT_1", "Renamed it."))

	// Then the answer is an error saying nothing was posted, and no reply is sent
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "nothing was posted") {
		t.Errorf("answer = %+v, want an error saying nothing was posted", answer)
	}
	if replies, _ := gh.posted(); len(replies) != 0 {
		t.Errorf("replies = %+v, want none", replies)
	}
}
