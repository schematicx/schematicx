package run_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/run"
)

// answerThreadGitHub is a fake GitHub with PR #12 in the state the test chooses, whose review thread PRRT_1 on
// made.txt:1 holds alice's question and PRRT_2 a finding by the bot coderabbitai, and PR #13 whose thread PRRT_9 holds
// alice's question. A reply mutation is added to its thread as a comment by factory-bot, a resolve mutation marks its
// thread resolved; comments on the PR's conversation are recorded apart.
type answerThreadGitHub struct {
	state       string
	merged      bool
	failResolve bool
	// viewer is the token's login GitHub answers, and the author of each reply; "" answers factory-bot.
	viewer string
	// viewers is the login answered, and authoring replies, for a request with that Authorization header, over viewer;
	// "" answers the viewer read with a GraphQL error.
	viewers map[string]string
	// afterReply is a comment added to a thread right after a reply to it, as a reviewer's reply arriving then.
	afterReply map[string]any
	// afterRead is a comment added to PRRT_2 once a read of the threads is answered, as a reviewer's reply then.
	afterRead map[string]any

	mu       sync.Mutex
	threads  map[float64][]answerThread
	replies  []answerReply
	resolves []string
	comments []string
	// auths is the Authorization header of each GraphQL request by its operation: reply, resolve, viewer or threads.
	auths map[string][]string
}

type answerThread struct {
	id       string
	comments []map[string]any
	resolved bool
}

type answerReply struct {
	Thread string
	Body   string
}

func newAnswerThreadGitHub(state string, merged bool) *answerThreadGitHub {
	question := func(id string) []map[string]any {
		return []map[string]any{{"id": id, "author": map[string]any{"login": "alice"}, "body": "Why this name?"}}
	}
	finding := []map[string]any{{
		"id": "C2", "author": map[string]any{"__typename": "Bot", "login": "coderabbitai"}, "body": "Check the error.",
	}}
	return &answerThreadGitHub{state: state, merged: merged, threads: map[float64][]answerThread{
		12: {{id: "PRRT_1", comments: question("C1")}, {id: "PRRT_2", comments: finding}},
		13: {{id: "PRRT_9", comments: question("C9")}},
	}}
}

func (g *answerThreadGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/widgets/pulls/12":
		_ = json.NewEncoder(w).Encode(ghPull(12, g.state, g.merged))
	case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/widgets/issues/12/comments":
		var in struct {
			Body string `json:"body"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		g.comments = append(g.comments, in.Body)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":1}`))
	case r.Method == http.MethodPost && r.URL.Path == "/graphql":
		var in struct {
			Query     string `json:"query"`
			Variables struct {
				Thread string  `json:"thread"`
				Body   string  `json:"body"`
				Number float64 `json:"number"`
			} `json:"variables"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		auth := r.Header.Get("Authorization")
		if strings.Contains(in.Query, "addPullRequestReviewThreadReply") {
			g.recordAuth("reply", auth)
			g.reply(w, in.Variables.Thread, in.Variables.Body, g.author(auth))
			return
		}
		if strings.Contains(in.Query, "viewer") {
			g.recordAuth("viewer", auth)
			if login := g.author(auth); login != "" {
				_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"viewer": map[string]any{
					"login": login,
				}}})
				return
			}
			_, _ = w.Write([]byte(`{"data":null,"errors":[{"message":"Something went wrong"}]}`))
			return
		}
		if strings.Contains(in.Query, "resolveReviewThread") {
			g.recordAuth("resolve", auth)
			g.resolve(w, in.Variables.Thread)
			return
		}
		g.recordAuth("threads", auth)
		g.writeThreads(w, in.Variables.Number)
	default:
		http.NotFound(w, r)
	}
}

func (g *answerThreadGitHub) recordAuth(operation, auth string) {
	if g.auths == nil {
		g.auths = map[string][]string{}
	}
	g.auths[operation] = append(g.auths[operation], auth)
}

// authsOf is the Authorization header of each GraphQL request for operation, in order.
func (g *answerThreadGitHub) authsOf(operation string) []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.auths[operation]...)
}

func (g *answerThreadGitHub) reply(w http.ResponseWriter, threadID, body, author string) {
	for number, threads := range g.threads {
		for i, t := range threads {
			if t.id == threadID {
				thread := &g.threads[number][i]
				thread.comments = append(thread.comments, map[string]any{
					"id": "R", "author": map[string]any{"login": author}, "body": body,
				})
				g.replies = append(g.replies, answerReply{Thread: threadID, Body: body})
				if g.afterReply != nil {
					thread.comments = append(thread.comments, g.afterReply)
					g.afterReply = nil
				}
				_, _ = w.Write([]byte(`{"data":{"addPullRequestReviewThreadReply":{"comment":{"id":"R"}}}}`))
				return
			}
		}
	}
	_, _ = w.Write([]byte(`{"data":null,"errors":[{"message":"Could not resolve to a node"}]}`))
}

func (g *answerThreadGitHub) author(auth string) string {
	if login, ok := g.viewers[auth]; ok {
		return login
	}
	if g.viewer == "" {
		return "factory-bot"
	}
	return g.viewer
}

func (g *answerThreadGitHub) setViewer(login string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.viewer = login
}

func (g *answerThreadGitHub) resolve(w http.ResponseWriter, threadID string) {
	if g.failResolve {
		_, _ = w.Write([]byte(`{"data":null,"errors":[{"message":"Resource not accessible by integration"}]}`))
		return
	}
	for number, threads := range g.threads {
		for i, t := range threads {
			if t.id == threadID {
				g.threads[number][i].resolved = true
				g.resolves = append(g.resolves, threadID)
				_, _ = w.Write([]byte(`{"data":{"resolveReviewThread":{"thread":{"id":"` + threadID + `"}}}}`))
				return
			}
		}
	}
	_, _ = w.Write([]byte(`{"data":null,"errors":[{"message":"Could not resolve to a node"}]}`))
}

func (g *answerThreadGitHub) writeThreads(w http.ResponseWriter, number float64) {
	nodes := []map[string]any{}
	for _, t := range g.threads[number] {
		nodes = append(nodes, map[string]any{
			"id": t.id, "path": "made.txt", "line": 1, "isResolved": t.resolved,
			"comments": map[string]any{"nodes": t.comments},
		})
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"repository": map[string]any{
		"pullRequest": map[string]any{"reviewThreads": map[string]any{"nodes": nodes}},
	}}})
	if g.afterRead != nil {
		g.threads[12][1].comments = append(g.threads[12][1].comments, g.afterRead)
		g.afterRead = nil
	}
}

func (g *answerThreadGitHub) resolved() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.resolves...)
}

func (g *answerThreadGitHub) posted() (replies []answerReply, comments []string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]answerReply(nil), g.replies...), append([]string(nil), g.comments...)
}

// answerThreadFixture is a fixture whose implement station lists answer_thread, reading gh, with factory-bot as the
// token's login and alice trusted.
func answerThreadFixture(t *testing.T, gh *answerThreadGitHub) fixture {
	t.Helper()
	f := newFixture(t, "")
	station := &f.runner.Definition.Current().Factories[0].Stations[0]
	station.Tools = append(station.Tools, definition.Tool{Name: "answer_thread"})
	server := httptest.NewServer(gh)
	t.Cleanup(server.Close)
	f.runner.Pulls = &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t")}
	f.runner.Trust = github.NewTrust("factory-bot", []string{"alice"})
	return f
}

// answerThreadRun runs G-1 with a claude that calls answer_thread with each of args in turn and then finish, and
// answers the last answer.
func answerThreadRun(t *testing.T, f fixture, args ...string) toolAnswer {
	t.Helper()
	out := filepath.Join(t.TempDir(), "answer")
	calls := make([]string, 0, len(args))
	for _, a := range args {
		calls = append(calls, "tool answer_thread '"+a+"' '"+out+"'")
	}
	fakeClaude(t, strings.Join(calls, "\n"))
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	return readToolAnswer(t, out)
}

func threadArgs(t *testing.T, thread, text string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]string{"thread": thread, "text": text})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func resolveArgs(t *testing.T, thread, text string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"thread": thread, "text": text, "resolve": true})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func threadAnswerMarker(t *testing.T) string {
	t.Helper()
	marker, err := github.CommentMarker("thread-answer", "G-1")
	if err != nil {
		t.Fatal(err)
	}
	return marker
}

func TestAnswerThread_RepliesInsideTheThreadAndNotInThePRsConversation(t *testing.T) {
	// Given a station listing answer_thread whose work item's open PR #12 has the review thread PRRT_1
	gh := newAnswerThreadGitHub("open", false)
	f := answerThreadFixture(t, gh)
	setPR(t, f, 12)

	// When the agent answers PRRT_1
	answer := answerThreadRun(t, f, threadArgs(t, "PRRT_1", "Renamed it."))

	// Then one reply with the text and the factory's marker lands in PRRT_1, and nothing is posted on #12's conversation
	if answer.IsError || !strings.Contains(answer.Content[0].Text, "#12") {
		t.Errorf("answer = %+v, want a non-error naming #12", answer)
	}
	replies, comments := gh.posted()
	want := []answerReply{{Thread: "PRRT_1", Body: "Renamed it.\n\n" + threadAnswerMarker(t)}}
	if diff := cmp.Diff(want, replies); diff != "" {
		t.Errorf("replies (-want +got):\n%s", diff)
	}
	if len(comments) != 0 {
		t.Errorf("PR comments = %q, want none", comments)
	}
}

func TestAnswerThread_RecordsACommentEntryWithTheTextAndTheThreadsPlace(t *testing.T) {
	// Given a station listing answer_thread whose work item's open PR #12 has the review thread PRRT_1 on made.txt:1
	gh := newAnswerThreadGitHub("open", false)
	f := answerThreadFixture(t, gh)
	setPR(t, f, 12)

	// When the agent answers PRRT_1
	answerThreadRun(t, f, threadArgs(t, "PRRT_1", "Renamed it."))

	// Then the run holds one comment entry for #12 with the text and made.txt:1
	want := []run.CommentData{{PR: 12, Text: "Renamed it.", At: now.UTC().Format(time.RFC3339), Thread: "made.txt:1", ThreadID: "PRRT_1"}}
	if diff := cmp.Diff(want, commentEntries(t, f)); diff != "" {
		t.Errorf("comment entries (-want +got):\n%s", diff)
	}
}

func TestAnswerThread_PostsOnceWhenCalledTwiceWithTheSameThreadAndText(t *testing.T) {
	// Given a station listing answer_thread whose work item's open PR #12 has the review thread PRRT_1
	gh := newAnswerThreadGitHub("open", false)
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

func TestAnswerThread_IsRefusedAndPostsNothing(t *testing.T) {
	tests := []struct {
		name   string
		state  string
		merged bool
		hasPR  bool
		thread string
		text   string
		want   string
	}{
		{name: "without a PR", state: "open", thread: "PRRT_1", text: "hi", want: "no pull request yet"},
		{name: "on a closed PR", state: "closed", hasPR: true, thread: "PRRT_1", text: "hi", want: "is closed"},
		{
			name: "on a merged PR", state: "closed", merged: true, hasPR: true, thread: "PRRT_1", text: "hi",
			want: "is merged",
		},
		{name: "with an empty text", state: "open", hasPR: true, thread: "PRRT_1", text: "", want: "empty"},
		{name: "with a blank text", state: "open", hasPR: true, thread: "PRRT_1", text: " \n\t ", want: "empty"},
		{
			name: "with a text of 4001 characters", state: "open", hasPR: true, thread: "PRRT_1",
			text: strings.Repeat("a", 4001), want: "more than 4000",
		},
		{
			name: "with an unknown thread", state: "open", hasPR: true, thread: "PRRT_404", text: "hi",
			want: "is not a review thread of pull request #12",
		},
		{
			name: "with a thread of another PR", state: "open", hasPR: true, thread: "PRRT_9", text: "hi",
			want: "is not a review thread of pull request #12",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a station listing answer_thread and the case's PR
			gh := newAnswerThreadGitHub(tt.state, tt.merged)
			f := answerThreadFixture(t, gh)
			if tt.hasPR {
				setPR(t, f, 12)
			}

			// When the agent calls answer_thread with the case's thread and text
			answer := answerThreadRun(t, f, threadArgs(t, tt.thread, tt.text))

			// Then the answer is an error naming the reason, and nothing is posted
			if !answer.IsError || !strings.Contains(answer.Content[0].Text, tt.want) {
				t.Errorf("answer = %+v, want an error containing %q", answer, tt.want)
			}
			if replies, comments := gh.posted(); len(replies) != 0 || len(comments) != 0 {
				t.Errorf("replies = %+v, comments = %q, want none", replies, comments)
			}
		})
	}
}

func TestAnswerThread_IsRefusedWithoutAGitHubClient(t *testing.T) {
	// Given a station listing answer_thread with no GitHub client
	f := answerThreadFixture(t, newAnswerThreadGitHub("open", false))
	setPR(t, f, 12)
	f.runner.Pulls = nil

	// When the agent calls answer_thread
	answer := answerThreadRun(t, f, threadArgs(t, "PRRT_1", "hi"))

	// Then the answer is an error saying no GitHub client is set up
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "no GitHub client") {
		t.Errorf("answer = %+v, want an error saying no GitHub client is set up", answer)
	}
}

// answerThreadBody is the body answer_thread posts in a thread of G-1's PR for text.
func answerThreadBody(t *testing.T, text string) string {
	t.Helper()
	gh := newAnswerThreadGitHub("open", false)
	f := answerThreadFixture(t, gh)
	setPR(t, f, 12)
	answerThreadRun(t, f, threadArgs(t, "PRRT_1", text))
	replies, _ := gh.posted()
	if len(replies) != 1 {
		t.Fatalf("replies = %+v, want one", replies)
	}
	return replies[0].Body
}

func TestAnswerThread_WithResolveRepliesAndResolvesAThreadABotStarted(t *testing.T) {
	// Given a station listing answer_thread whose work item's open PR #12 has PRRT_2, started by a bot
	gh := newAnswerThreadGitHub("open", false)
	f := answerThreadFixture(t, gh)
	setPR(t, f, 12)

	// When the agent answers PRRT_2 with resolve
	answer := answerThreadRun(t, f, resolveArgs(t, "PRRT_2", "Fixed in the last commit."))

	// Then the reply lands in PRRT_2 and PRRT_2 is resolved
	if answer.IsError {
		t.Errorf("answer = %+v, want a non-error", answer)
	}
	replies, _ := gh.posted()
	want := []answerReply{{Thread: "PRRT_2", Body: "Fixed in the last commit.\n\n" + threadAnswerMarker(t)}}
	if diff := cmp.Diff(want, replies); diff != "" {
		t.Errorf("replies (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"PRRT_2"}, gh.resolved()); diff != "" {
		t.Errorf("resolved threads (-want +got):\n%s", diff)
	}
}

func TestAnswerThread_WithResolveIsRefusedOnAThreadAPersonStarted(t *testing.T) {
	// Given a station listing answer_thread whose work item's open PR #12 has PRRT_1, started by alice
	gh := newAnswerThreadGitHub("open", false)
	f := answerThreadFixture(t, gh)
	setPR(t, f, 12)

	// When the agent answers PRRT_1 with resolve
	answer := answerThreadRun(t, f, resolveArgs(t, "PRRT_1", "Renamed it."))

	// Then the answer is an error saying a person started the thread, and neither a reply nor a resolve is sent
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "a person started") {
		t.Errorf("answer = %+v, want an error saying a person started the thread", answer)
	}
	if replies, comments := gh.posted(); len(replies) != 0 || len(comments) != 0 {
		t.Errorf("replies = %+v, comments = %q, want none", replies, comments)
	}
	if resolved := gh.resolved(); len(resolved) != 0 {
		t.Errorf("resolved threads = %q, want none", resolved)
	}
}

func TestAnswerThread_WithResolveSendsNothingMoreWhenRepeated(t *testing.T) {
	// Given a station listing answer_thread whose work item's open PR #12 has PRRT_2, started by a bot
	gh := newAnswerThreadGitHub("open", false)
	f := answerThreadFixture(t, gh)
	setPR(t, f, 12)

	// When the agent answers and resolves PRRT_2 twice with the same text
	args := resolveArgs(t, "PRRT_2", "Fixed in the last commit.")
	answer := answerThreadRun(t, f, args, args)

	// Then the second answer is a success, and one reply and one resolve are sent in total
	if answer.IsError {
		t.Errorf("answer = %+v, want a non-error", answer)
	}
	if replies, _ := gh.posted(); len(replies) != 1 {
		t.Errorf("replies = %+v, want one", replies)
	}
	if resolved := gh.resolved(); len(resolved) != 1 {
		t.Errorf("resolved threads = %q, want one", resolved)
	}
}

func TestAnswerThread_WithResolveSaysTheAnswerWasPostedWhenTheResolveFails(t *testing.T) {
	// Given a station listing answer_thread whose PR #12 has PRRT_2, started by a bot, and a GitHub that fails resolves
	gh := newAnswerThreadGitHub("open", false)
	gh.failResolve = true
	f := answerThreadFixture(t, gh)
	setPR(t, f, 12)

	// When the agent answers PRRT_2 with resolve
	answer := answerThreadRun(t, f, resolveArgs(t, "PRRT_2", "Fixed in the last commit."))

	// Then the reply lands in PRRT_2, and the answer is an error saying it was posted and the resolve failed
	if replies, _ := gh.posted(); len(replies) != 1 {
		t.Errorf("replies = %+v, want one", replies)
	}
	text := answer.Content[0].Text
	if !answer.IsError || !strings.Contains(text, "posted the answer") ||
		!strings.Contains(text, "Resource not accessible by integration") {
		t.Errorf("answer = %+v, want an error saying the answer was posted and naming GitHub's message", answer)
	}
}

// staleLoginTrust is a trust whose kept read of the token's login failed, so it names none, and whose fresh read
// answers fresh.
type staleLoginTrust struct {
	fresh string
}

func (s staleLoginTrust) Trusted(login string) bool { return strings.EqualFold(login, "alice") }

func (s staleLoginTrust) TokenLogin() string { return "" }

func (s staleLoginTrust) IsOwnComment(_, _ string) bool { return false }

func (s staleLoginTrust) Resolved(context.Context) *github.Trust {
	return github.NewTrust(s.fresh, []string{"alice"})
}

func (s staleLoginTrust) CurrentLogin(context.Context) string { return s.fresh }

func TestAnswerThread_PostsOnceWhenTheKeptLoginReadFailedAndAFreshReadNamesIt(t *testing.T) {
	// Given an open PR #12 with the review thread PRRT_1, and a token login whose kept read failed but reads again
	gh := newAnswerThreadGitHub("open", false)
	f := answerThreadFixture(t, gh)
	f.runner.Trust = staleLoginTrust{fresh: "factory-bot"}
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

func TestAnswerThread_IsRefusedWithoutPostingAgainWhileTheTokensLoginStaysUnknown(t *testing.T) {
	// Given an open PR #12 with the review thread PRRT_1, and a token login GitHub cannot name
	gh := newAnswerThreadGitHub("open", false)
	f := answerThreadFixture(t, gh)
	f.runner.Trust = staleLoginTrust{}
	setPR(t, f, 12)

	// When the agent answers PRRT_1 twice with the same text
	args := threadArgs(t, "PRRT_1", "Renamed it.")
	answer := answerThreadRun(t, f, args, args)

	// Then the second answer is refused naming the login, and one reply is posted in total
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "login") {
		t.Errorf("answer = %+v, want an error naming the login", answer)
	}
	if replies, _ := gh.posted(); len(replies) != 1 {
		t.Errorf("replies = %+v, want one", replies)
	}
}

func TestAnswerThread_IsRefusedAndPostsNothingOnArgumentsOutsideItsSchema(t *testing.T) {
	cases := []struct {
		name string
		args string
	}{
		{"resolve as a string", `{"thread":"PRRT_2","text":"Fixed.","resolve":"true"}`},
		{"resolve as null", `{"thread":"PRRT_2","text":"Fixed.","resolve":null}`},
		{"a property it does not take", `{"thread":"PRRT_2","text":"Fixed.","close":true}`},
		{"resolve with a capital letter", `{"thread":"PRRT_2","text":"Fixed.","Resolve":true}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Given a station listing answer_thread whose work item's open PR #12 has the bot's review thread PRRT_2
			gh := newAnswerThreadGitHub("open", false)
			f := answerThreadFixture(t, gh)
			setPR(t, f, 12)

			// When the agent answers PRRT_2 with arguments its schema does not allow
			answer := answerThreadRun(t, f, c.args)

			// Then the answer is an error about the malformed arguments, and nothing is posted or resolved
			if !answer.IsError || !strings.Contains(answer.Content[0].Text, "malformed") {
				t.Errorf("answer = %+v, want an error about malformed arguments", answer)
			}
			if replies, comments := gh.posted(); len(replies) != 0 || len(comments) != 0 {
				t.Errorf("replies = %+v, comments = %q, want none", replies, comments)
			}
			if resolved := gh.resolved(); len(resolved) != 0 {
				t.Errorf("resolved = %v, want none", resolved)
			}
		})
	}
}

func TestAnswerThread_IsRefusedAndPostsNothingOnAThreadOf100Comments(t *testing.T) {
	// Given a station listing answer_thread whose work item's open PR #12 has PRRT_1 holding 100 comments
	gh := newAnswerThreadGitHub("open", false)
	comments := make([]map[string]any, 0, 100)
	for range 100 {
		comments = append(comments, map[string]any{"id": "C", "author": map[string]any{"login": "alice"}, "body": "?"})
	}
	gh.threads[12][0].comments = comments
	f := answerThreadFixture(t, gh)
	setPR(t, f, 12)

	// When the agent answers PRRT_1
	answer := answerThreadRun(t, f, threadArgs(t, "PRRT_1", "Renamed it."))

	// Then the answer is an error naming the limit, and nothing is posted
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "100 comments") {
		t.Errorf("answer = %+v, want an error naming 100 comments", answer)
	}
	if replies, comments := gh.posted(); len(replies) != 0 || len(comments) != 0 {
		t.Errorf("replies = %+v, comments = %q, want none", replies, comments)
	}
}

func TestAnswerThread_RecordsTheAnswerOnceWhenCalledTwiceWithTheSameThreadAndText(t *testing.T) {
	// Given a station listing answer_thread whose work item's open PR #12 has the review thread PRRT_1
	gh := newAnswerThreadGitHub("open", false)
	f := answerThreadFixture(t, gh)
	setPR(t, f, 12)

	// When the agent answers PRRT_1 twice with the same text
	args := threadArgs(t, "PRRT_1", "Renamed it.")
	answerThreadRun(t, f, args, args)

	// Then the run holds one comment entry for the answer
	want := []run.CommentData{{PR: 12, Text: "Renamed it.", At: now.UTC().Format(time.RFC3339), Thread: "made.txt:1", ThreadID: "PRRT_1"}}
	if diff := cmp.Diff(want, commentEntries(t, f)); diff != "" {
		t.Errorf("comment entries (-want +got):\n%s", diff)
	}
}

func TestAnswerThread_RecordsAnAnswerGitHubAlreadyHoldsThatTheRunDidNotRecord(t *testing.T) {
	// Given PR #12 whose thread PRRT_1 already ends with factory-bot's answer, which the run has no entry for
	gh := newAnswerThreadGitHub("open", false)
	gh.threads[12][0].comments = append(gh.threads[12][0].comments, map[string]any{
		"id": "R", "author": map[string]any{"login": "factory-bot"}, "body": "Renamed it.\n\n" + threadAnswerMarker(t),
	})
	f := answerThreadFixture(t, gh)
	setPR(t, f, 12)

	// When the agent answers PRRT_1 with that text
	answer := answerThreadRun(t, f, threadArgs(t, "PRRT_1", "Renamed it."))

	// Then nothing more is posted, and the run holds one comment entry for the answer
	if answer.IsError {
		t.Errorf("answer = %+v, want a non-error", answer)
	}
	if replies, _ := gh.posted(); len(replies) != 0 {
		t.Errorf("replies = %+v, want none", replies)
	}
	want := []run.CommentData{{PR: 12, Text: "Renamed it.", At: now.UTC().Format(time.RFC3339), Thread: "made.txt:1", ThreadID: "PRRT_1"}}
	if diff := cmp.Diff(want, commentEntries(t, f)); diff != "" {
		t.Errorf("comment entries (-want +got):\n%s", diff)
	}
}

func TestAnswerThread_RecordsAnAnswerAnotherThreadAtTheSamePlaceHoldsTooWhenGitHubAlreadyHoldsIt(t *testing.T) {
	// Given PR #12 whose PRRT_1 and PRRT_2 are both on made.txt:1, and PRRT_2 already ends with factory-bot's "Fixed."
	gh := newAnswerThreadGitHub("open", false)
	gh.threads[12][1].comments = append(gh.threads[12][1].comments, map[string]any{
		"id": "R", "author": map[string]any{"login": "factory-bot"}, "body": "Fixed.\n\n" + threadAnswerMarker(t),
	})
	f := answerThreadFixture(t, gh)
	setPR(t, f, 12)

	// When the agent answers PRRT_1 and then PRRT_2 with "Fixed."
	answerThreadRun(t, f, threadArgs(t, "PRRT_1", "Fixed."), threadArgs(t, "PRRT_2", "Fixed."))

	// Then only PRRT_1's answer is posted, and the run holds a comment entry for each thread
	if replies, _ := gh.posted(); len(replies) != 1 || replies[0].Thread != "PRRT_1" {
		t.Errorf("replies = %+v, want only PRRT_1's", replies)
	}
	at := now.UTC().Format(time.RFC3339)
	want := []run.CommentData{
		{PR: 12, Text: "Fixed.", At: at, Thread: "made.txt:1", ThreadID: "PRRT_1"},
		{PR: 12, Text: "Fixed.", At: at, Thread: "made.txt:1", ThreadID: "PRRT_2"},
	}
	if diff := cmp.Diff(want, commentEntries(t, f)); diff != "" {
		t.Errorf("comment entries (-want +got):\n%s", diff)
	}
}

func TestAnswerThread_PostsOnceWhenTheTokensAccountChangedSinceItsLoginWasRead(t *testing.T) {
	// Given a token trust that read the login bot-a, and the token's account then switched to bot-b without a 401
	gh := newAnswerThreadGitHub("open", false)
	gh.setViewer("bot-a")
	f := answerThreadFixture(t, gh)
	client, ok := f.runner.Pulls.(*github.Client)
	if !ok {
		t.Fatalf("Pulls is %T, want *github.Client", f.runner.Pulls)
	}
	f.runner.Trust = github.NewTokenTrust(t.Context(), client, []string{"alice"})
	if login := f.runner.Trust.TokenLogin(); login != "bot-a" {
		t.Fatalf("token login = %q, want bot-a", login)
	}
	gh.setViewer("bot-b")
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

func TestAnswerThread_FirstAnswerCountsAsTheFactorysOwnAfterTheTokensAccountChanged(t *testing.T) {
	// Given a token trust that read the login bot-a, and the token's account then switched to bot-b without a 401
	gh := newAnswerThreadGitHub("open", false)
	gh.setViewer("bot-a")
	f := answerThreadFixture(t, gh)
	client, ok := f.runner.Pulls.(*github.Client)
	if !ok {
		t.Fatalf("Pulls is %T, want *github.Client", f.runner.Pulls)
	}
	f.runner.Trust = github.NewTokenTrust(t.Context(), client, []string{"alice"})
	if login := f.runner.Trust.TokenLogin(); login != "bot-a" {
		t.Fatalf("token login = %q, want bot-a", login)
	}
	gh.setViewer("bot-b")
	setPR(t, f, 12)

	// When the agent answers PRRT_1 once, which GitHub posts as bot-b
	answer := answerThreadRun(t, f, threadArgs(t, "PRRT_1", "Renamed it."))

	// Then the reply counts as the factory's own comment, as merge_pr and the hold for approval tell it apart
	replies, _ := gh.posted()
	if answer.IsError || len(replies) != 1 {
		t.Fatalf("answer = %+v, replies = %+v; want a non-error and one reply", answer, replies)
	}
	if !f.runner.Trust.IsOwnComment("bot-b", replies[0].Body) {
		t.Errorf("IsOwnComment(bot-b, reply) = false, want true")
	}
}

func TestAnswerThread_PostsNothingAgainWhenAReviewerCommentedAfterTheEarlierAnswer(t *testing.T) {
	// Given PR #12 whose thread PRRT_1 holds factory-bot's answer, posted by a call whose response was lost, and then
	// alice's reply
	gh := newAnswerThreadGitHub("open", false)
	gh.threads[12][0].comments = append(gh.threads[12][0].comments,
		map[string]any{
			"id": "R", "author": map[string]any{"login": "factory-bot"},
			"body": "Renamed it.\n\n" + threadAnswerMarker(t),
		},
		map[string]any{"id": "C3", "author": map[string]any{"login": "alice"}, "body": "Not yet."},
	)
	f := answerThreadFixture(t, gh)
	setPR(t, f, 12)

	// When the agent retries the answer with the same text
	answer := answerThreadRun(t, f, threadArgs(t, "PRRT_1", "Renamed it."))

	// Then nothing is posted, and the answer says a comment follows the earlier answer
	if replies, _ := gh.posted(); len(replies) != 0 {
		t.Errorf("replies = %+v, want none", replies)
	}
	if answer.IsError || !strings.Contains(answer.Content[0].Text, "a comment follows it") {
		t.Errorf("answer = %+v, want a success saying a comment follows the earlier answer", answer)
	}
}

func TestAnswerThread_PostsTheAnswerWhenOnlyAnotherLoginHoldsTheSameText(t *testing.T) {
	// Given PR #12 whose thread PRRT_1 holds alice's copy of the factory's answer, marker and all
	gh := newAnswerThreadGitHub("open", false)
	gh.threads[12][0].comments = append(gh.threads[12][0].comments, map[string]any{
		"id": "C3", "author": map[string]any{"login": "alice"}, "body": "Renamed it.\n\n" + threadAnswerMarker(t),
	})
	f := answerThreadFixture(t, gh)
	setPR(t, f, 12)

	// When the agent answers PRRT_1 with that text
	answerThreadRun(t, f, threadArgs(t, "PRRT_1", "Renamed it."))

	// Then the answer is posted
	if replies, _ := gh.posted(); len(replies) != 1 {
		t.Errorf("replies = %+v, want one", replies)
	}
}

func TestAnswerThread_WithResolveNeitherPostsNorResolvesWhenTheBotCommentedAfterTheEarlierAnswer(t *testing.T) {
	// Given PR #12 whose bot thread PRRT_2 holds factory-bot's answer, posted by a call whose response was lost, and
	// then the bot's reply that the finding still stands
	gh := newAnswerThreadGitHub("open", false)
	gh.threads[12][1].comments = append(gh.threads[12][1].comments,
		map[string]any{
			"id": "R", "author": map[string]any{"login": "factory-bot"},
			"body": answerThreadBody(t, "Fixed."),
		},
		map[string]any{
			"id": "C3", "author": map[string]any{"__typename": "Bot", "login": "coderabbitai"}, "body": "Still broken.",
		},
	)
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

func TestAnswerThread_WithResolveResolvesWhenTheThreadEndsWithTheSameAnswerPostedAgainAfterAReply(t *testing.T) {
	// Given PR #12 whose bot thread PRRT_2 holds factory-bot's answer, the bot's reply, and the same answer again
	answer := answerThreadBody(t, "Fixed.")
	gh := newAnswerThreadGitHub("open", false)
	gh.threads[12][1].comments = append(gh.threads[12][1].comments,
		map[string]any{"id": "R1", "author": map[string]any{"login": "factory-bot"}, "body": answer},
		map[string]any{
			"id": "C3", "author": map[string]any{"__typename": "Bot", "login": "coderabbitai"}, "body": "Still broken.",
		},
		map[string]any{"id": "R2", "author": map[string]any{"login": "factory-bot"}, "body": answer},
	)
	f := answerThreadFixture(t, gh)
	setPR(t, f, 12)

	// When the agent retries the answer with the same text and resolve
	answerThreadRun(t, f, resolveArgs(t, "PRRT_2", "Fixed."))

	// Then nothing is posted again and PRRT_2 is resolved
	if replies, _ := gh.posted(); len(replies) != 0 {
		t.Errorf("replies = %+v, want none", replies)
	}
	if diff := cmp.Diff([]string{"PRRT_2"}, gh.resolved()); diff != "" {
		t.Errorf("resolved threads (-want +got):\n%s", diff)
	}
}

func TestAnswerThread_WithResolveDoesNotResolveOverAReplyThatFollowsTheNewAnswer(t *testing.T) {
	// Given PR #12 whose bot thread PRRT_2 gets the bot's reply right after the factory's answer lands
	gh := newAnswerThreadGitHub("open", false)
	gh.afterReply = map[string]any{
		"id": "C3", "author": map[string]any{"__typename": "Bot", "login": "coderabbitai"}, "body": "Still broken.",
	}
	f := answerThreadFixture(t, gh)
	setPR(t, f, 12)

	// When the agent answers PRRT_2 with resolve
	answer := answerThreadRun(t, f, resolveArgs(t, "PRRT_2", "Fixed."))

	// Then the answer is posted, PRRT_2 is not resolved, and the answer says so
	if replies, _ := gh.posted(); len(replies) != 1 {
		t.Errorf("replies = %+v, want one", replies)
	}
	if resolved := gh.resolved(); len(resolved) != 0 {
		t.Errorf("resolved = %v, want none", resolved)
	}
	if answer.IsError || !strings.Contains(answer.Content[0].Text, "did not resolve it") {
		t.Errorf("answer = %+v, want a success saying the thread was not resolved", answer)
	}
}

func TestAnswerThread_WithResolveDoesNotResolveOverAReplyThatArrivesDuringARetry(t *testing.T) {
	// Given PR #12 whose bot thread PRRT_2 ends with factory-bot's answer, and the bot's reply arriving once the
	// threads are read
	gh := newAnswerThreadGitHub("open", false)
	gh.threads[12][1].comments = append(gh.threads[12][1].comments,
		map[string]any{"id": "R", "author": map[string]any{"login": "factory-bot"}, "body": answerThreadBody(t, "Fixed.")})
	gh.afterRead = map[string]any{
		"id": "C3", "author": map[string]any{"__typename": "Bot", "login": "coderabbitai"}, "body": "Still broken.",
	}
	f := answerThreadFixture(t, gh)
	setPR(t, f, 12)

	// When the agent retries the answer with the same text and resolve
	answer := answerThreadRun(t, f, resolveArgs(t, "PRRT_2", "Fixed."))

	// Then nothing is posted or resolved, and the answer says the thread was not resolved
	if replies, _ := gh.posted(); len(replies) != 0 {
		t.Errorf("replies = %+v, want none", replies)
	}
	if resolved := gh.resolved(); len(resolved) != 0 {
		t.Errorf("resolved = %v, want none", resolved)
	}
	if answer.IsError || !strings.Contains(answer.Content[0].Text, "did not resolve it") {
		t.Errorf("answer = %+v, want a success saying the thread was not resolved", answer)
	}
}

func TestAnswerThread_WithResolveIsRefusedBeforePostingWhileTheTokensLoginIsUnknown(t *testing.T) {
	// Given an open PR #12 with the bot thread PRRT_2, and a token login GitHub cannot name
	gh := newAnswerThreadGitHub("open", false)
	f := answerThreadFixture(t, gh)
	f.runner.Trust = staleLoginTrust{}
	setPR(t, f, 12)

	// When the agent answers PRRT_2 with resolve
	answer := answerThreadRun(t, f, resolveArgs(t, "PRRT_2", "Fixed."))

	// Then the answer is refused naming the login, and nothing is posted or resolved
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "login") {
		t.Errorf("answer = %+v, want an error naming the login", answer)
	}
	if replies, _ := gh.posted(); len(replies) != 0 {
		t.Errorf("replies = %+v, want none", replies)
	}
	if resolved := gh.resolved(); len(resolved) != 0 {
		t.Errorf("resolved = %v, want none", resolved)
	}
}

// recoveringLoginTrust is a trust whose first fresh read of the token's login names none and later ones factory-bot.
type recoveringLoginTrust struct {
	reads *atomic.Int32
}

func (r recoveringLoginTrust) Trusted(login string) bool { return strings.EqualFold(login, "alice") }

func (r recoveringLoginTrust) TokenLogin() string { return "" }

func (r recoveringLoginTrust) IsOwnComment(_, _ string) bool { return false }

func (r recoveringLoginTrust) Resolved(context.Context) *github.Trust {
	return github.NewTrust("factory-bot", []string{"alice"})
}

func (r recoveringLoginTrust) CurrentLogin(context.Context) string {
	if r.reads.Add(1) == 1 {
		return ""
	}
	return "factory-bot"
}

func TestAnswerThread_WithResolvePostsAndResolvesOnceWhenRetriedAfterTheTokensLoginReadsAgain(t *testing.T) {
	// Given an open PR #12 with the bot thread PRRT_2, and a token login GitHub names only from its second read on
	gh := newAnswerThreadGitHub("open", false)
	f := answerThreadFixture(t, gh)
	f.runner.Trust = recoveringLoginTrust{reads: &atomic.Int32{}}
	setPR(t, f, 12)

	// When the agent answers PRRT_2 with resolve twice with the same text
	args := resolveArgs(t, "PRRT_2", "Fixed.")
	answer := answerThreadRun(t, f, args, args)

	// Then the retry is a success, and one reply and one resolve are sent in total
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
