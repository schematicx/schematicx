package engine_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
)

type postedReview struct {
	Auth     string
	CommitID string `json:"commit_id"`
	Event    string `json:"event"`
	Body     string `json:"body"`
	Comments []struct {
		Path string `json:"path"`
		Line int    `json:"line"`
		Side string `json:"side"`
		Body string `json:"body"`
	} `json:"comments"`
}

// reviewPRDiff changes only made.txt, whose new side has the context line 1 and the added lines 2 and 3.
const reviewPRDiff = "diff --git a/made.txt b/made.txt\nindex 1111111..2222222 100644\n--- a/made.txt\n" +
	"+++ b/made.txt\n@@ -1 +1,3 @@\n made\n+again\n+more\n"

// reviewPRGitHub is a fake GitHub whose PR #12 is at head, open unless closed or merged, with reviewPRDiff and no
// review threads. It answers the main token's viewer as schematicx-bot and altair's as altair-bot, and records each
// review posted on #12, answering it as review 80, or, with reject set, 422 with reject as GitHub's message, or, with
// loseAnswer set, an empty body. It lists the reviews posted as 80, 81 and on.
type reviewPRGitHub struct {
	mu         sync.Mutex
	head       string
	closed     bool
	merged     bool
	reject     string
	loseAnswer bool
	reviews    []postedReview
}

func reviewLogin(auth string) string {
	if auth == "Bearer altair-token" {
		return "altair-bot"
	}
	if auth == "Bearer vega-token" {
		return "vega-bot"
	}
	return "schematicx-bot"
}

func (g *reviewPRGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/widgets/pulls/12":
		state := "open"
		if g.closed || g.merged {
			state = "closed"
		}
		pr := ghPull(12, state, g.merged)
		pr["head"] = map[string]any{"sha": g.head}
		pr["base"] = map[string]any{"sha": readPRBase}
		_ = json.NewEncoder(w).Encode(pr)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/repos/acme/widgets/compare/"+readPRBase+"..."):
		_, _ = w.Write([]byte(reviewPRDiff))
	case r.Method == http.MethodPost && r.URL.Path == "/graphql":
		query, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(query), "viewer") {
			_, _ = w.Write([]byte(`{"data":{"repository":{"pullRequest":{"reviewThreads":{"pageInfo":` +
				`{"hasNextPage":false},"nodes":[]}}}}}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":{"viewer":{"login":"` + reviewLogin(r.Header.Get("Authorization")) + `"}}}`))
	case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/widgets/issues/12/comments":
		_, _ = w.Write([]byte(`[]`))
	case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/widgets/pulls/12/reviews":
		listed := make([]map[string]any, 0, len(g.reviews))
		for i, review := range g.reviews {
			id := 80 + i
			listed = append(listed, map[string]any{
				"id": id, "user": map[string]any{"login": reviewLogin(review.Auth)}, "body": review.Body,
				"commit_id": review.CommitID, "state": "COMMENTED",
				"html_url": "https://github.com/acme/widgets/pull/12#pullrequestreview-" + strconv.Itoa(id),
			})
		}
		_ = json.NewEncoder(w).Encode(listed)
	case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/widgets/pulls/12/reviews":
		var review postedReview
		_ = json.NewDecoder(r.Body).Decode(&review)
		review.Auth = r.Header.Get("Authorization")
		if g.reject != "" {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte(`{"message":"` + g.reject + `"}`))
			return
		}
		g.reviews = append(g.reviews, review)
		if g.loseAnswer {
			return
		}
		_, _ = w.Write([]byte(`{"id":80,"html_url":"https://github.com/acme/widgets/pull/12#pullrequestreview-80"}`))
	default:
		http.NotFound(w, r)
	}
}

func (g *reviewPRGitHub) setHead(head string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.head = head
}

func (g *reviewPRGitHub) posted() []postedReview {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.reviews)
}

// reviewPRFixture is a fixture whose implement station lists read_pr and review_pr and posts as postsAs, reading gh
// with main-token, with an identity altair reading gh with altair-token.
func reviewPRFixture(t *testing.T, gh *reviewPRGitHub, postsAs string) fixture {
	t.Helper()
	return withReviewPR(t, newFixture(t, ""), gh, postsAs)
}

// withReviewPR offers f's station read_pr and review_pr, posting as postsAs, against the GitHub gh fakes.
func withReviewPR(t *testing.T, f fixture, gh *reviewPRGitHub, postsAs string) fixture {
	t.Helper()
	t.Setenv("ALTAIR_GITHUB_TOKEN", "altair-token")
	station := &f.engine.Definition.Current().Factories[0].Stations[0]
	station.Tools = append(station.Tools, factory.Tool{Name: "read_pr"}, factory.Tool{Name: "review_pr"})
	station.PostsAs = postsAs
	server := httptest.NewServer(gh)
	t.Cleanup(server.Close)
	f.engine.Pulls = &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("main-token")}
	f.engine.Trust = github.NewTrust("schematicx-bot", nil)
	f.engine.Posters = map[string]engine.Identity{"altair": &github.Client{
		BaseURL: server.URL, HTTP: server.Client(),
		Tokens: github.EnvToken{Name: "ALTAIR_GITHUB_TOKEN", LookupEnv: os.LookupEnv},
	}}
	return f
}

// runTools gives run runID the MCP token named after it and answers the tools it is offered.
func runTools(t *testing.T, f fixture, runID int64) engine.ToolSet {
	t.Helper()
	token := "token-" + strings.Repeat("r", int(runID))
	sum := sha256.Sum256([]byte(token))
	if err := f.store.SetRunMCPTokenHash(t.Context(), runID, hex.EncodeToString(sum[:])); err != nil {
		t.Fatal(err)
	}
	tools, ok, err := f.engine.MCPTools(t.Context(), token)
	if err != nil || !ok {
		t.Fatalf("MCPTools = %t, %v; want the run's tools", ok, err)
	}
	return tools
}

// startReviewRun starts a run of G-1, whose PR is #12, and answers its id and tools.
func startReviewRun(t *testing.T, f fixture) (int64, engine.ToolSet) {
	t.Helper()
	issue, err := factory.NewEntry(factory.KindIssue, factory.IssueData{Title: "Label the button"}, now)
	if err != nil {
		t.Fatal(err)
	}
	runID, _, err := f.store.StartRun(t.Context(), "G", 1, now.Add(-time.Minute), issue)
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	if err := f.store.SetPullRequest(t.Context(), runID, 12, "https://github.com/acme/widgets/pull/12"); err != nil {
		t.Fatal(err)
	}
	return runID, runTools(t, f, runID)
}

func call(t *testing.T, tools engine.ToolSet, name, args string) engine.ToolResult {
	t.Helper()
	answer, err := tools.Call(t.Context(), name, json.RawMessage(args))
	if err != nil {
		t.Fatalf("Call %s: %v", name, err)
	}
	return answer
}

func readPR(t *testing.T, tools engine.ToolSet) {
	t.Helper()
	if answer := call(t, tools, "read_pr", "{}"); answer.IsError {
		t.Fatalf("read_pr = %+v, want the PR's reading", answer)
	}
}

const requestChangesArgs = `{"verdict":"request_changes","text":"Two things to fix.","comments":[` +
	`{"path":"made.txt","line":1,"text":"Rename this."},{"path":"made.txt","line":2,"text":"And this."}]}`

func TestReviewPR_PostsOneReviewOnTheReadCommitAndStoresIt(t *testing.T) {
	// Given a run of G-1 that read PR #12 at commit aaa111
	gh := &reviewPRGitHub{head: "aaa111"}
	f := reviewPRFixture(t, gh, "")
	runID, tools := startReviewRun(t, f)
	readPR(t, tools)

	// When it calls review_pr requesting changes with two comments
	answer := call(t, tools, "review_pr", requestChangesArgs)

	// Then one review requesting changes is posted on aaa111 with both comments on the RIGHT side, and the store
	// holds it with GitHub's review id
	if answer.IsError || !strings.Contains(answer.Text, "pullrequestreview-80") {
		t.Fatalf("review_pr = %+v, want the review's URL", answer)
	}
	reviews := gh.posted()
	if len(reviews) != 1 {
		t.Fatalf("posted %d reviews, want 1", len(reviews))
	}
	got := reviews[0]
	if got.CommitID != "aaa111" || got.Event != "REQUEST_CHANGES" {
		t.Errorf("review on %q with %q, want on aaa111 with REQUEST_CHANGES", got.CommitID, got.Event)
	}
	var places []string
	for _, c := range got.Comments {
		places = append(places, c.Path+":"+c.Side+":"+c.Body)
	}
	if diff := cmp.Diff([]string{"made.txt:RIGHT:Rename this.", "made.txt:RIGHT:And this."}, places); diff != "" {
		t.Errorf("comments (-want +got):\n%s", diff)
	}
	stored, found, err := f.store.RunReview(t.Context(), runID, "aaa111")
	if err != nil || !found {
		t.Fatalf("stored review = %t, %v; want one", found, err)
	}
	want := factory.PostedReview{
		Login: "schematicx-bot", Verdict: "request_changes", Commit: "aaa111", ReviewID: 80,
		URL: "https://github.com/acme/widgets/pull/12#pullrequestreview-80", At: now.UTC(),
	}
	if diff := cmp.Diff(want, stored); diff != "" {
		t.Errorf("stored review (-want +got):\n%s", diff)
	}
}

func TestReviewPR_EndsTheBodyWithTheReviewMarker(t *testing.T) {
	// Given a run of G-1 that read PR #12
	gh := &reviewPRGitHub{head: "aaa111"}
	f := reviewPRFixture(t, gh, "")
	runID, tools := startReviewRun(t, f)
	readPR(t, tools)

	// When it calls review_pr
	call(t, tools, "review_pr", `{"verdict":"approve","text":"Looks right."}`)

	// Then the body is the text, a blank line, the run's line and the review marker of G-1, which ends it
	reviews := gh.posted()
	if len(reviews) != 1 {
		t.Fatalf("posted %d reviews, want 1", len(reviews))
	}
	want := fmt.Sprintf("Looks right.\n\n<!-- schematicx run=%d -->\n<!-- schematicx kind=review ref=G-1 -->", runID)
	if reviews[0].Body != want {
		t.Errorf("body = %q, want %q", reviews[0].Body, want)
	}
}

func TestReviewPR_RefusesWhenThePRMovedPastTheReadCommitUntilItIsReadAgain(t *testing.T) {
	// Given a run of G-1 that read PR #12 at aaa111, whose head is now bbb222
	gh := &reviewPRGitHub{head: "aaa111"}
	f := reviewPRFixture(t, gh, "")
	_, tools := startReviewRun(t, f)
	readPR(t, tools)
	gh.setHead("bbb222")

	// When it calls review_pr, then read_pr and review_pr again
	moved := call(t, tools, "review_pr", requestChangesArgs)
	postedBefore := gh.posted()
	readPR(t, tools)
	again := call(t, tools, "review_pr", requestChangesArgs)

	// Then the first call posts nothing and names both commits, and the second posts the review on bbb222
	if !moved.IsError || !strings.Contains(moved.Text, "aaa111") || !strings.Contains(moved.Text, "bbb222") ||
		!strings.Contains(moved.Text, "read_pr") {
		t.Errorf("first review_pr = %+v, want an error naming aaa111, bbb222 and read_pr", moved)
	}
	if len(postedBefore) != 0 {
		t.Errorf("first call posted %d reviews, want none", len(postedBefore))
	}
	if again.IsError {
		t.Fatalf("second review_pr = %+v, want it accepted", again)
	}
	if reviews := gh.posted(); len(reviews) != 1 || reviews[0].CommitID != "bbb222" {
		t.Errorf("reviews = %+v, want one on bbb222", reviews)
	}
}

func TestReviewPR_RefusesBeforeAnyReadPRAndPostsNothing(t *testing.T) {
	// Given a run of G-1 with PR #12 that has not called read_pr
	gh := &reviewPRGitHub{head: "aaa111"}
	f := reviewPRFixture(t, gh, "")
	runID, tools := startReviewRun(t, f)

	// When it calls review_pr
	answer := call(t, tools, "review_pr", requestChangesArgs)

	// Then the answer tells it to call read_pr, and nothing is posted or stored
	if !answer.IsError || !strings.Contains(answer.Text, "call read_pr") {
		t.Errorf("review_pr = %+v, want an error telling to call read_pr", answer)
	}
	if reviews := gh.posted(); len(reviews) != 0 {
		t.Errorf("posted %d reviews, want none", len(reviews))
	}
	if _, found, err := f.store.RunReview(t.Context(), runID, "aaa111"); err != nil || found {
		t.Errorf("stored review = %t, %v; want none", found, err)
	}
}

func TestReviewPR_PostsAsTheIdentityTheStationPostsAs(t *testing.T) {
	// Given a run of G-1 at a station posting as altair that read PR #12
	gh := &reviewPRGitHub{head: "aaa111"}
	f := reviewPRFixture(t, gh, "altair")
	runID, tools := startReviewRun(t, f)
	readPR(t, tools)

	// When it calls review_pr
	call(t, tools, "review_pr", `{"verdict":"comment","text":"A note."}`)

	// Then the review is posted with altair's token, and the store names altair and its login
	if reviews := gh.posted(); len(reviews) != 1 || reviews[0].Auth != "Bearer altair-token" {
		t.Fatalf("reviews = %+v, want one posted with altair-token", reviews)
	}
	stored, found, err := f.store.RunReview(t.Context(), runID, "aaa111")
	if err != nil || !found {
		t.Fatalf("stored review = %t, %v; want one", found, err)
	}
	if stored.Identity != "altair" || stored.Login != "altair-bot" {
		t.Errorf("stored identity %q login %q, want altair and altair-bot", stored.Identity, stored.Login)
	}
}

func toolNames(tools engine.ToolSet) []string {
	var names []string
	for _, info := range tools.List() {
		names = append(names, info.Name)
	}
	return names
}

func TestReviewPR_IsOfferedToASpawnedAgentWhichReviewsTheCommitItRead(t *testing.T) {
	// Given a spawned run at the station listing review_pr, of G-1 whose PR #12 is at aaa111
	gh := &reviewPRGitHub{head: "aaa111"}
	f := reviewPRFixture(t, gh, "")
	parentID, _ := startReviewRun(t, f)
	spawnID, _, err := f.store.SpawnRun(t.Context(), parentID, "implement", "Review it", "Review the PR.", 0, now)
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	if err := f.store.StartQueuedSpawn(t.Context(), spawnID, now); err != nil {
		t.Fatalf("start spawn: %v", err)
	}
	tools := runTools(t, f, spawnID)

	// When the spawned agent lists its tools, reads the PR and calls review_pr
	names := toolNames(tools)
	readPR(t, tools)
	answer := call(t, tools, "review_pr", `{"verdict":"approve","text":"Good."}`)

	// Then it is offered review_pr and the review is posted on aaa111
	if !slices.Contains(names, "review_pr") {
		t.Errorf("tools = %q, want review_pr among them", names)
	}
	if answer.IsError {
		t.Fatalf("review_pr = %+v, want it accepted", answer)
	}
	if reviews := gh.posted(); len(reviews) != 1 || reviews[0].CommitID != "aaa111" {
		t.Errorf("reviews = %+v, want one on aaa111", reviews)
	}
}

func TestReviewPR_IsNotOfferedAtAStationThatDoesNotListIt(t *testing.T) {
	// Given a run of G-1 at a station listing read_pr but not review_pr
	gh := &reviewPRGitHub{head: "aaa111"}
	f := reviewPRFixture(t, gh, "")
	station := &f.engine.Definition.Current().Factories[0].Stations[0]
	station.Tools = slices.DeleteFunc(station.Tools, func(tool factory.Tool) bool { return tool.Name == "review_pr" })
	_, tools := startReviewRun(t, f)

	// When the agent lists its tools and calls review_pr
	names := toolNames(tools)
	answer := call(t, tools, "review_pr", `{"verdict":"approve","text":"Good."}`)

	// Then review_pr is neither listed nor callable, and nothing is posted
	if slices.Contains(names, "review_pr") {
		t.Errorf("tools = %q, want no review_pr", names)
	}
	if !answer.IsError || !strings.Contains(answer.Text, "not offered") {
		t.Errorf("review_pr = %+v, want it not offered", answer)
	}
	if reviews := gh.posted(); len(reviews) != 0 {
		t.Errorf("posted %d reviews, want none", len(reviews))
	}
}

func TestReviewPR_RefusesACallGitHubWouldRejectOrThatIsMalformedAndPostsNothing(t *testing.T) {
	tests := []struct {
		name   string
		closed bool
		merged bool
		reject string
		args   string
		want   []string
	}{
		{
			name: "a comment on a line outside the diff",
			args: `{"verdict":"comment","text":"Notes.","comments":[{"path":"made.txt","line":2,"text":"Fine."},` +
				`{"path":"made.txt","line":4,"text":"Not in the diff."}]}`,
			want: []string{"made.txt:4", "not a line on the new side"},
		},
		{
			name: "a comment on a file the PR does not change",
			args: `{"verdict":"comment","text":"Notes.","comments":[{"path":"other.txt","line":1,"text":"Hm."}]}`,
			want: []string{"other.txt:1", "does not change"},
		},
		{
			name:   "a closed pull request",
			closed: true,
			args:   `{"verdict":"approve","text":"Good."}`,
			want:   []string{"pull request #12 is closed."},
		},
		{
			name:   "a merged pull request",
			merged: true,
			args:   `{"verdict":"approve","text":"Good."}`,
			want:   []string{"pull request #12 is merged."},
		},
		{
			name: "an empty text",
			args: `{"verdict":"approve","text":""}`,
			want: []string{"the text is empty"},
		},
		{
			name: "a whitespace-only text",
			args: `{"verdict":"approve","text":" \n\t"}`,
			want: []string{"the text is empty"},
		},
		{
			name: "an unknown verdict",
			args: `{"verdict":"lgtm","text":"Good."}`,
			want: []string{`"lgtm"`, "approve", "request_changes", "comment"},
		},
		{
			name: "an unknown property",
			args: `{"verdict":"approve","text":"Good.","severity":"high"}`,
			want: []string{"malformed", `"severity"`},
		},
		{
			name: "an unknown property of a comment",
			args: `{"verdict":"comment","text":"Notes.","comments":[{"path":"made.txt","line":2,"text":"A.","side":"LEFT"}]}`,
			want: []string{"malformed", `"side"`},
		},
		{
			name: "a line given as a string",
			args: `{"verdict":"comment","text":"Notes.","comments":[{"path":"made.txt","line":"2","text":"A."}]}`,
			want: []string{"malformed", "line"},
		},
		{
			name: "a verdict that is not a string",
			args: `{"verdict":1,"text":"Good."}`,
			want: []string{"malformed", "verdict"},
		},
		{
			name: "a comment with no path",
			args: `{"verdict":"comment","text":"Notes.","comments":[{"path":"","line":2,"text":"A."}]}`,
			want: []string{"comment 1 (:2) has no path"},
		},
		{
			name: "a comment on line 0",
			args: `{"verdict":"comment","text":"Notes.","comments":[{"path":"made.txt","line":1,"text":"A."},` +
				`{"path":"made.txt","line":0,"text":"B."}]}`,
			want: []string{"comment 2 (made.txt:0) has a line less than 1"},
		},
		{
			name: "a comment with an empty text",
			args: `{"verdict":"comment","text":"Notes.","comments":[{"path":"made.txt","line":2,"text":" "}]}`,
			want: []string{"comment 1 (made.txt:2) has an empty text"},
		},
		{
			name: "comments given as null",
			args: `{"verdict":"comment","text":"Notes.","comments":null}`,
			want: []string{"malformed", "comments"},
		},
		{
			name:   "a review GitHub answers with 422",
			reject: "Unprocessable Entity: pull request review thread line must be part of the diff",
			args:   `{"verdict":"comment","text":"Notes.","comments":[{"path":"made.txt","line":2,"text":"A."}]}`,
			want:   []string{"line must be part of the diff"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a run of G-1 that read PR #12 at aaa111
			gh := &reviewPRGitHub{head: "aaa111", closed: tt.closed, merged: tt.merged, reject: tt.reject}
			f := reviewPRFixture(t, gh, "")
			runID, tools := startReviewRun(t, f)
			readPR(t, tools)

			// When it calls review_pr with the arguments
			answer := call(t, tools, "review_pr", tt.args)

			// Then the answer is an error saying why, GitHub saw no review posted, and no review is stored
			if !answer.IsError {
				t.Errorf("review_pr = %+v, want an error", answer)
			}
			for _, want := range tt.want {
				if !strings.Contains(answer.Text, want) {
					t.Errorf("review_pr = %q, want it to contain %q", answer.Text, want)
				}
			}
			if reviews := gh.posted(); len(reviews) != 0 {
				t.Errorf("posted %d reviews, want none", len(reviews))
			}
			if _, found, err := f.store.RunReview(t.Context(), runID, "aaa111"); err != nil || found {
				t.Errorf("stored review = %t, %v; want none", found, err)
			}
		})
	}
}

func TestReviewPR_AnswersASecondCallOnTheSameCommitWithTheFirstReviewAndPostsNothing(t *testing.T) {
	// Given a run of G-1 that read PR #12 at aaa111 and reviewed it
	gh := &reviewPRGitHub{head: "aaa111"}
	f := reviewPRFixture(t, gh, "")
	runID, tools := startReviewRun(t, f)
	readPR(t, tools)
	call(t, tools, "review_pr", requestChangesArgs)

	// When it calls review_pr again on the same commit
	again := call(t, tools, "review_pr", `{"verdict":"approve","text":"Fine after all."}`)

	// Then nothing more is posted, the store keeps the first review, and the answer links it
	if again.IsError || !strings.Contains(again.Text, "pullrequestreview-80") ||
		!strings.Contains(again.Text, "request_changes") {
		t.Errorf("second review_pr = %+v, want the first review's verdict and URL", again)
	}
	if reviews := gh.posted(); len(reviews) != 1 {
		t.Errorf("posted %d reviews, want 1", len(reviews))
	}
	stored, found, err := f.store.RunReview(t.Context(), runID, "aaa111")
	if err != nil || !found || stored.Verdict != "request_changes" {
		t.Errorf("stored review = %+v, %t, %v; want the first, requesting changes", stored, found, err)
	}
}

func TestReviewPR_PostsOnceWhenOneRunCallsItTwiceAtTheSameTime(t *testing.T) {
	// Given a run of G-1 that read PR #12 at aaa111
	gh := &reviewPRGitHub{head: "aaa111"}
	f := reviewPRFixture(t, gh, "")
	_, tools := startReviewRun(t, f)
	readPR(t, tools)

	// When it calls review_pr twice concurrently
	var wg sync.WaitGroup
	answers := make([]engine.ToolResult, 2)
	errs := make([]error, 2)
	for i := range answers {
		wg.Go(func() {
			answers[i], errs[i] = tools.Call(t.Context(), "review_pr", json.RawMessage(requestChangesArgs))
		})
	}
	wg.Wait()

	// Then exactly one review is posted and both answers link it
	for i := range answers {
		if errs[i] != nil || answers[i].IsError || !strings.Contains(answers[i].Text, "pullrequestreview-80") {
			t.Errorf("review_pr %d = %+v, %v; want the review's URL", i+1, answers[i], errs[i])
		}
	}
	if reviews := gh.posted(); len(reviews) != 1 {
		t.Errorf("posted %d reviews, want 1", len(reviews))
	}
}

func TestReviewPR_PostsANewReviewAfterTheHeadMovedAndWasReadAgain(t *testing.T) {
	// Given a run of G-1 that reviewed PR #12 at aaa111, whose head then moved to bbb222
	gh := &reviewPRGitHub{head: "aaa111"}
	f := reviewPRFixture(t, gh, "")
	runID, tools := startReviewRun(t, f)
	readPR(t, tools)
	call(t, tools, "review_pr", requestChangesArgs)
	gh.setHead("bbb222")

	// When it calls read_pr and review_pr again
	readPR(t, tools)
	answer := call(t, tools, "review_pr", `{"verdict":"approve","text":"Fixed."}`)

	// Then a review is posted on bbb222 and the store holds both reviews
	if answer.IsError {
		t.Fatalf("review_pr = %+v, want it accepted", answer)
	}
	var commits []string
	for _, r := range gh.posted() {
		commits = append(commits, r.CommitID)
	}
	if diff := cmp.Diff([]string{"aaa111", "bbb222"}, commits); diff != "" {
		t.Errorf("posted commits (-want +got):\n%s", diff)
	}
	for _, commit := range []string{"aaa111", "bbb222"} {
		if _, found, err := f.store.RunReview(t.Context(), runID, commit); err != nil || !found {
			t.Errorf("stored review on %s = %t, %v; want one", commit, found, err)
		}
	}
}

func TestReviewPR_IsNotBlockedByAnotherRunsReviewOfTheSameCommit(t *testing.T) {
	// Given a run of G-1 that reviewed PR #12 at aaa111, and a run spawned from it that read the PR
	gh := &reviewPRGitHub{head: "aaa111"}
	f := reviewPRFixture(t, gh, "")
	parentID, parentTools := startReviewRun(t, f)
	readPR(t, parentTools)
	call(t, parentTools, "review_pr", requestChangesArgs)
	spawnID, _, err := f.store.SpawnRun(t.Context(), parentID, "implement", "Review it", "Review the PR.", 0, now)
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	if err := f.store.StartQueuedSpawn(t.Context(), spawnID, now); err != nil {
		t.Fatalf("start spawn: %v", err)
	}
	tools := runTools(t, f, spawnID)
	readPR(t, tools)

	// When the spawned run calls review_pr on aaa111
	answer := call(t, tools, "review_pr", `{"verdict":"approve","text":"Good."}`)

	// Then its review is posted too
	if answer.IsError {
		t.Fatalf("review_pr = %+v, want it accepted", answer)
	}
	if reviews := gh.posted(); len(reviews) != 2 {
		t.Errorf("posted %d reviews, want 2", len(reviews))
	}
}

func TestReviewPR_LinksAReviewWhoseAnswerWasLostInsteadOfPostingAgain(t *testing.T) {
	// Given a run of G-1 that read PR #12 at aaa111 and posted a review GitHub took as 80 but answered with no body
	gh := &reviewPRGitHub{head: "aaa111", loseAnswer: true}
	f := reviewPRFixture(t, gh, "")
	runID, tools := startReviewRun(t, f)
	readPR(t, tools)
	if lost := call(t, tools, "review_pr", requestChangesArgs); !lost.IsError {
		t.Fatalf("review_pr = %+v, want an error for the lost answer", lost)
	}

	// When it calls review_pr again
	again := call(t, tools, "review_pr", requestChangesArgs)

	// Then GitHub saw one review, the answer links review 80, and the store holds it
	if again.IsError || !strings.Contains(again.Text, "pullrequestreview-80") {
		t.Errorf("second review_pr = %+v, want review 80's URL", again)
	}
	if reviews := gh.posted(); len(reviews) != 1 {
		t.Errorf("posted %d reviews, want 1", len(reviews))
	}
	stored, found, err := f.store.RunReview(t.Context(), runID, "aaa111")
	if err != nil || !found || stored.ReviewID != 80 || stored.Verdict != "request_changes" {
		t.Errorf("stored review = %+v, %t, %v; want review 80 requesting changes", stored, found, err)
	}
}

func TestReviewPR_LinksEachRunsOwnLostReviewWhenTwoRunsRetryInReverse(t *testing.T) {
	// Given two runs of G-1 that read PR #12 at aaa111 and posted as the same login, an approval GitHub took as 80 and
	// a change request it took as 81, both answered with no body
	gh := &reviewPRGitHub{head: "aaa111", loseAnswer: true}
	f := reviewPRFixture(t, gh, "")
	firstID, first := startReviewRun(t, f)
	readPR(t, first)
	call(t, first, "review_pr", `{"verdict":"approve","text":"Fine."}`)
	secondID, second := startReviewRun(t, f)
	readPR(t, second)
	call(t, second, "review_pr", requestChangesArgs)

	// When the second run retries first, then the first run
	secondAgain := call(t, second, "review_pr", requestChangesArgs)
	firstAgain := call(t, first, "review_pr", `{"verdict":"approve","text":"Fine."}`)

	// Then each links and stores its own review, and GitHub saw no more posts
	if !strings.Contains(secondAgain.Text, "pullrequestreview-81") {
		t.Errorf("second run's retry = %+v, want review 81", secondAgain)
	}
	if !strings.Contains(firstAgain.Text, "pullrequestreview-80") {
		t.Errorf("first run's retry = %+v, want review 80", firstAgain)
	}
	if reviews := gh.posted(); len(reviews) != 2 {
		t.Errorf("posted %d reviews, want 2", len(reviews))
	}
	for runID, want := range map[int64]int64{firstID: 80, secondID: 81} {
		stored, found, err := f.store.RunReview(t.Context(), runID, "aaa111")
		if err != nil || !found || stored.ReviewID != want {
			t.Errorf("run %d stored %+v, %t, %v; want review %d", runID, stored, found, err, want)
		}
	}
}

func TestReviewPR_LinksALostReviewByTheLoginItWasPostedAsAfterPostsAsChanged(t *testing.T) {
	// Given a run of G-1 at a station posting as altair whose review GitHub took as 80 but answered with no body, and a
	// reload that makes the station post as vega
	t.Setenv("VEGA_GITHUB_TOKEN", "vega-token")
	gh := &reviewPRGitHub{head: "aaa111", loseAnswer: true}
	f := reviewPRFixture(t, gh, "altair")
	runID, tools := startReviewRun(t, f)
	readPR(t, tools)
	call(t, tools, "review_pr", requestChangesArgs)
	altair, ok := f.engine.Posters["altair"].(*github.Client)
	if !ok {
		t.Fatal("altair is not a *github.Client")
	}
	f.engine.Posters["vega"] = &github.Client{
		BaseURL: altair.BaseURL, HTTP: altair.HTTP,
		Tokens: github.EnvToken{Name: "VEGA_GITHUB_TOKEN", LookupEnv: os.LookupEnv},
	}
	f.engine.Definition.Current().Factories[0].Stations[0].PostsAs = "vega"

	// When the run, with its tools looked up again, calls review_pr again
	again := call(t, runTools(t, f, runID), "review_pr", requestChangesArgs)

	// Then it links and stores review 80, and GitHub saw one post
	if again.IsError || !strings.Contains(again.Text, "pullrequestreview-80") {
		t.Errorf("review_pr again = %+v, want review 80's URL", again)
	}
	if reviews := gh.posted(); len(reviews) != 1 {
		t.Errorf("posted %d reviews, want 1", len(reviews))
	}
	stored, found, err := f.store.RunReview(t.Context(), runID, "aaa111")
	if err != nil || !found || stored.ReviewID != 80 || stored.Login != "altair-bot" {
		t.Errorf("stored review = %+v, %t, %v; want review 80 by altair-bot", stored, found, err)
	}
}

func TestReviewPR_RecordsAReviewWhoseRecordingFailedOnTheNextCallWithoutPostingAgain(t *testing.T) {
	// Given a run of G-1 whose review of PR #12 at aaa111 reached GitHub but failed to be recorded once
	gh := &reviewPRGitHub{head: "aaa111"}
	failed := false
	f := withReviewPR(t, newFaultFixture(t, func(fs *faultStore) {
		fs.keepRunReview = func(ctx context.Context, runID int64, review factory.PostedReview, e factory.Entry) (int64, error) {
			if !failed {
				failed = true
				return 0, errors.New("disk full")
			}
			return fs.Store.KeepRunReview(ctx, runID, review, e)
		}
	}), gh, "")
	runID, tools := startReviewRun(t, f)
	readPR(t, tools)
	if _, err := tools.Call(t.Context(), "review_pr", json.RawMessage(requestChangesArgs)); err == nil {
		t.Fatal("first review_pr succeeded, want the recording's error")
	}

	// When it calls review_pr again
	again := call(t, tools, "review_pr", requestChangesArgs)

	// Then GitHub saw one review, the store holds it, and the run's history holds its text once
	if reviews := gh.posted(); len(reviews) != 1 {
		t.Errorf("posted %d reviews, want 1", len(reviews))
	}
	stored, found, err := f.store.RunReview(t.Context(), runID, "aaa111")
	if err != nil || !found || stored.ReviewID == 0 {
		t.Errorf("stored review = %+v, %t, %v; want the posted review; answer %+v", stored, found, err, again)
	}
	entries, err := f.store.RunEntries(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, e := range entries {
		if e.Kind == factory.KindComment {
			var data factory.CommentData
			if err := json.Unmarshal(e.Data, &data); err != nil {
				t.Fatal(err)
			}
			texts = append(texts, data.Text)
		}
	}
	if diff := cmp.Diff([]string{"Two things to fix."}, texts); diff != "" {
		t.Errorf("comment entries (-want +got):\n%s", diff)
	}
}
