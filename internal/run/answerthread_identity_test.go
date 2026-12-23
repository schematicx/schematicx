package run_test

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/run"
)

// answerThreadAsAltairFixture is answerThreadFixture whose station posts as altair, an identity with altair-token, whose
// login GitHub answers as altair; the main token stays factory-bot's.
func answerThreadAsAltairFixture(t *testing.T, gh *answerThreadGitHub) fixture {
	t.Helper()
	f := answerThreadFixture(t, gh)
	f.runner.Definition.Current().Factories[0].Stations[0].PostsAs = "altair"
	if gh.viewers == nil {
		gh.viewers = map[string]string{"Bearer altair-token": "altair"}
	}
	server := httptest.NewServer(gh)
	t.Cleanup(server.Close)
	f.runner.Posters = map[string]run.Identity{
		"altair": &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("altair-token")},
	}
	return f
}

func TestAnswerThread_RepliesAndResolvesWithTheTokenOfTheIdentityTheStationPostsAs(t *testing.T) {
	// Given a station posting as altair whose work item's open PR #12 has the bot's review thread PRRT_2
	gh := newAnswerThreadGitHub("open", false)
	f := answerThreadAsAltairFixture(t, gh)
	setPR(t, f, 12)

	// When the agent answers and resolves PRRT_2
	answer := answerThreadRun(t, f, resolveArgs(t, "PRRT_2", "Fixed."))

	// Then the reply and the resolve are sent with altair's token, and the threads read with the main token
	if answer.IsError {
		t.Fatalf("answer = %+v, want it accepted", answer)
	}
	if diff := cmp.Diff([]string{"Bearer altair-token"}, gh.authsOf("reply")); diff != "" {
		t.Errorf("reply auth (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"Bearer altair-token"}, gh.authsOf("resolve")); diff != "" {
		t.Errorf("resolve auth (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"Bearer t", "Bearer t"}, gh.authsOf("threads")); diff != "" {
		t.Errorf("threads auth (-want +got):\n%s", diff)
	}
}

func TestAnswerThread_PostsNothingNewWhenTheThreadEndsWithTheIdentitysMarkedAnswer(t *testing.T) {
	// Given a station posting as altair whose PR #12's thread PRRT_2 already ends with the marked answer by altair
	gh := newAnswerThreadGitHub("open", false)
	gh.threads[12][1].comments = append(gh.threads[12][1].comments, map[string]any{
		"id": "R0", "author": map[string]any{"login": "altair"}, "body": "Fixed.\n\n" + threadAnswerMarker(t),
	})
	f := answerThreadAsAltairFixture(t, gh)
	setPR(t, f, 12)

	// When the agent answers PRRT_2 with the same text
	answer := answerThreadRun(t, f, threadArgs(t, "PRRT_2", "Fixed."))

	// Then it succeeds and no reply is posted
	if answer.IsError {
		t.Fatalf("answer = %+v, want it accepted", answer)
	}
	if replies, _ := gh.posted(); len(replies) != 0 {
		t.Errorf("replies = %+v, want none", replies)
	}
}

func TestAnswerThread_RefusesNamingTheIdentityWhenItsLoginCannotBeRead(t *testing.T) {
	// Given a station posting as altair, whose login GitHub does not answer, and PR #12's bot thread PRRT_2
	gh := newAnswerThreadGitHub("open", false)
	gh.viewers = map[string]string{"Bearer altair-token": ""}
	f := answerThreadAsAltairFixture(t, gh)
	setPR(t, f, 12)

	// When the agent answers and resolves PRRT_2
	answer := answerThreadRun(t, f, resolveArgs(t, "PRRT_2", "Fixed."))

	// Then it is refused naming altair's login, and nothing is posted
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "altair's login") {
		t.Errorf("answer = %+v, want a refusal naming altair's login", answer)
	}
	if replies, _ := gh.posted(); len(replies) != 0 {
		t.Errorf("replies = %+v, want none", replies)
	}
}

func TestAnswerThread_RefusesWhenTheIdentityTheStationPostsAsIsNotSetUp(t *testing.T) {
	// Given a station posting as vega, an identity that is not set up, whose PR #12 has the thread PRRT_1
	gh := newAnswerThreadGitHub("open", false)
	f := answerThreadAsAltairFixture(t, gh)
	f.runner.Definition.Current().Factories[0].Stations[0].PostsAs = "vega"
	setPR(t, f, 12)

	// When the agent answers PRRT_1
	answer := answerThreadRun(t, f, threadArgs(t, "PRRT_1", "Renamed it."))

	// Then it is refused naming vega, and nothing is posted
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "vega") {
		t.Errorf("answer = %+v, want a refusal naming vega", answer)
	}
	if replies, _ := gh.posted(); len(replies) != 0 {
		t.Errorf("replies = %+v, want none", replies)
	}
}

func TestAnswerThread_RefusesToPostAsAnIdentityBeforeTheIdentitiesLoginsAreChecked(t *testing.T) {
	// Given a station posting as altair whose PR #12 has the thread PRRT_1, while the identities' logins are not checked
	gh := newAnswerThreadGitHub("open", false)
	f := answerThreadAsAltairFixture(t, gh)
	f.runner.PostersChecked = func() bool { return false }
	setPR(t, f, 12)

	// When the agent answers PRRT_1
	answer := answerThreadRun(t, f, threadArgs(t, "PRRT_1", "Renamed it."))

	// Then it is refused naming altair, and nothing is posted
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "altair") {
		t.Errorf("answer = %+v, want a refusal naming altair", answer)
	}
	if replies, _ := gh.posted(); len(replies) != 0 {
		t.Errorf("replies = %+v, want none", replies)
	}
}
