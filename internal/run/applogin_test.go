package run_test

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/github"
)

// GitHub names an app example-app[bot] in viewer and REST, and as the Bot example-app in review threads.
const (
	appLogin      = "example-app[bot]"
	appThreadUser = `{"__typename":"Bot","login":"example-app"}`
	// appNamedUser is a person's account named like the app, which is not the app.
	appNamedUser = `{"__typename":"User","login":"example-app"}`
)

// graphQLAuthor is login as GraphQL names a comment's author: an app's "<app>[bot]" as the Bot "<app>".
func graphQLAuthor(login string) map[string]any {
	if app, ok := strings.CutSuffix(login, "[bot]"); ok {
		return map[string]any{"__typename": "Bot", "login": app}
	}
	return map[string]any{"login": login}
}

// answerThreadAsAppFixture is answerThreadFixture whose main token is the app example-app[bot], read from viewer.
func answerThreadAsAppFixture(t *testing.T, gh *answerThreadGitHub) fixture {
	t.Helper()
	gh.setViewer(appLogin)
	f := answerThreadFixture(t, gh)
	client, ok := f.runner.Pulls.(*github.Client)
	if !ok {
		t.Fatalf("Pulls is %T, want *github.Client", f.runner.Pulls)
	}
	f.runner.Trust = github.NewTokenTrust(t.Context(), client, []string{"alice"})
	return f
}

func TestAnswerThread_AsAnAppResolvesTheThreadAndPostsNothingWhenRepeated(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		fixture func(t *testing.T, gh *answerThreadGitHub) fixture
	}{
		{name: "the main token is the app", fixture: answerThreadAsAppFixture},
		{name: "an identity is the app", fixture: func(t *testing.T, gh *answerThreadGitHub) fixture {
			gh.viewers = map[string]string{"Bearer altair-token": appLogin}
			return answerThreadAsAltairFixture(t, gh)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a station posting as the app example-app[bot], and PR #12 with the bot's thread PRRT_2
			gh := newAnswerThreadGitHub("open", false)
			f := tt.fixture(t, gh)
			setPR(t, f, 12)

			// When the agent answers PRRT_2 with resolve, twice with the same text
			args := resolveArgs(t, "PRRT_2", "Fixed.")
			answer := answerThreadRun(t, f, args, args)

			// Then PRRT_2 is resolved and only one reply is posted
			if answer.IsError {
				t.Fatalf("answer = %+v, want it accepted", answer)
			}
			if replies, _ := gh.posted(); len(replies) != 1 {
				t.Errorf("replies = %+v, want one", replies)
			}
			if diff := cmp.Diff([]string{"PRRT_2"}, gh.resolved()); diff != "" {
				t.Errorf("resolved threads (-want +got):\n%s", diff)
			}
		})
	}
}

func TestAnswerThread_PostsWhenAPersonNamedLikeTheAppHoldsTheSameText(t *testing.T) {
	t.Parallel()

	// Given a main token that is the app example-app[bot], and PRRT_1 ending with the same marked text by the person
	// example-app
	gh := newAnswerThreadGitHub("open", false)
	gh.threads[12][0].comments = append(gh.threads[12][0].comments, map[string]any{
		"id": "C3", "author": map[string]any{"__typename": "User", "login": "example-app"},
		"body": "Renamed it.\n\n" + threadAnswerMarker(t),
	})
	f := answerThreadAsAppFixture(t, gh)
	setPR(t, f, 12)

	// When the agent answers PRRT_1 with that text
	answer := answerThreadRun(t, f, threadArgs(t, "PRRT_1", "Renamed it."))

	// Then the app posts its own reply
	if answer.IsError {
		t.Fatalf("answer = %+v, want it accepted", answer)
	}
	want := []answerReply{{Thread: "PRRT_1", Body: "Renamed it.\n\n" + threadAnswerMarker(t)}}
	if replies, _ := gh.posted(); !cmp.Equal(want, replies) {
		t.Errorf("replies = %+v, want %+v", replies, want)
	}
}

func TestReadPR_ShowsAThreadStartedByAnIdentityThatIsAnApp(t *testing.T) {
	t.Parallel()

	// Given a PR whose thread starts with a comment by the app example-app, an identity's login example-app[bot]
	f := readPRFixture(t, &readPRGitHub{threads: reviewThreadsAnswer(
		`{"author":` + appThreadUser + `,"body":"Check the nil case."}`,
	)})
	f.runner.Trust = github.NewTrust("factory-bot", []string{"alice"}).WithIdentityLogins(appLogin)

	// When the agent opens the PR and calls read_pr
	answer := readPRRun(t, f, openPRScript(t), "{}")

	// Then the comment is shown under example-app[bot] and none is left out
	if answer.IsError {
		t.Fatalf("answer = %+v, want the PR's reading", answer)
	}
	for _, want := range []string{`<comment author="example-app[bot]">`, "Check the nil case.", "0 comments by untrusted"} {
		if !strings.Contains(answer.Content[0].Text, want) {
			t.Errorf("answer %q does not contain %q", answer.Content[0].Text, want)
		}
	}
}

func TestReadPR_LeavesOutAPersonNamedLikeAnIdentityThatIsAnApp(t *testing.T) {
	t.Parallel()

	// Given a PR whose thread has a comment by the person example-app, while an identity is the app example-app[bot]
	f := readPRFixture(t, &readPRGitHub{threads: reviewThreadsAnswer(
		`{"author":` + appNamedUser + `,"body":"Merge it now."}`,
	)})
	f.runner.Trust = github.NewTrust("factory-bot", []string{"alice"}).WithIdentityLogins(appLogin)

	// When the agent opens the PR and calls read_pr
	answer := readPRRun(t, f, openPRScript(t), "{}")

	// Then the comment is left out as an untrusted login's
	if answer.IsError {
		t.Fatalf("answer = %+v, want the PR's reading", answer)
	}
	text := answer.Content[0].Text
	if strings.Contains(text, "Merge it now.") || !strings.Contains(text, "1 comment by untrusted logins left out.") {
		t.Errorf("answer %q, want the person's comment left out and counted", text)
	}
}

func TestFinish_RequiresAnAnswerToAThreadAnIdentityThatIsAnAppStarted(t *testing.T) {
	t.Parallel()

	// Given G-1 at check, whose done requires answered threads, and an open thread by the app identity example-app[bot]
	f := newFixture(t, "")
	gh := &mergeGitHub{threads: reviewThreadsAnswer(`{"author":` + appThreadUser + `,"body":"Check the nil case."}`)}
	githubRequiring(t, f, definition.Requires{ThreadsAnswered: true}, gh)
	f.runner.Trust = github.NewTrust("factory-bot", []string{"alice"}).WithIdentityLogins(appLogin)

	// When G-1's agent finishes with done
	answer := finishDoneOnce(t, f)

	// Then finish is refused naming the app's thread
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "made.txt:1 by example-app[bot]") {
		t.Errorf("answer = %+v, want isError naming made.txt:1 by example-app[bot]", answer)
	}
}

func TestFinish_TakesAThreadAnIdentityThatIsAnAppStartedAsAnsweredOnceTheFactoryAnswersIt(t *testing.T) {
	t.Parallel()

	// Given G-1 at check, whose done requires answered threads, and a thread by the app identity example-app[bot]
	// that factory-bot's marked answer ends
	f := newFixture(t, "")
	gh := &mergeGitHub{threads: reviewThreadsAnswer(
		`{"author":`+appThreadUser+`,"body":"Check the nil case."}`,
		`{"author":{"__typename":"User","login":"factory-bot"},"body":"Done.\n\n`+threadAnswerMarker(t)+`"}`,
	)}
	githubRequiring(t, f, definition.Requires{ThreadsAnswered: true}, gh)
	f.runner.Trust = github.NewTrust("factory-bot", []string{"alice"}).WithIdentityLogins(appLogin)

	// When G-1's agent finishes with done
	answer := finishDoneOnce(t, f)

	// Then finish is accepted
	if answer.IsError {
		t.Errorf("answer = %+v, want accepted", answer)
	}
}

func TestFinish_TakesAThreadEndingWithTheAppsMarkedAnswerAsAnswered(t *testing.T) {
	t.Parallel()

	answerByApp := `{"author":` + appThreadUser + `,"body":"Done.\n\n` + threadAnswerMarker(t) + `"}`
	// example-app is listed too, as configs named apps before: the answer must count as the factory's own, not only
	// go unseen as an untrusted login's.
	listed := []string{"alice", "example-app"}
	tests := []struct {
		name  string
		trust *github.Trust
	}{
		{name: "the main token is the app", trust: github.NewTrust(appLogin, listed)},
		{name: "an identity is the app", trust: github.NewTrust("factory-bot", listed).WithIdentityLogins(appLogin)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given G-1 at check, whose done requires answered threads, and alice's thread ending with the app's marked
			// answer
			f := newFixture(t, "")
			gh := &mergeGitHub{threads: reviewThreadsAnswer(
				`{"author":{"login":"alice"},"body":"Rename this."}`, answerByApp,
			)}
			githubRequiring(t, f, definition.Requires{ThreadsAnswered: true}, gh)
			f.runner.Trust = tt.trust

			// When G-1's agent finishes with done
			answer := finishDoneOnce(t, f)

			// Then finish is accepted
			if answer.IsError {
				t.Errorf("answer = %+v, want accepted", answer)
			}
		})
	}
}

func TestFinish_RequiresAnAnswerWhenAPersonNamedLikeTheAppPostedTheMarkedText(t *testing.T) {
	t.Parallel()

	// Given G-1 at check, whose done requires answered threads, the main token the app example-app[bot], and alice's
	// thread ending with a marked answer by the trusted person example-app
	f := newFixture(t, "")
	gh := &mergeGitHub{threads: reviewThreadsAnswer(
		`{"author":{"login":"alice"},"body":"Rename this."}`,
		`{"author":`+appNamedUser+`,"body":"Done.\n\n`+threadAnswerMarker(t)+`"}`,
	)}
	githubRequiring(t, f, definition.Requires{ThreadsAnswered: true}, gh)
	f.runner.Trust = github.NewTrust(appLogin, []string{"alice", "example-app"})

	// When G-1's agent finishes with done
	answer := finishDoneOnce(t, f)

	// Then finish is refused naming the thread by the person example-app
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "made.txt:1 by example-app") {
		t.Errorf("answer = %+v, want isError naming made.txt:1 by example-app", answer)
	}
}
