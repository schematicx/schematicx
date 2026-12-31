package engine_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
)

// commentPRGitHub is a fake GitHub that answers PR #12 in the state the test chooses, and records the body of each
// comment posted on #12, answering commentStatus to it when that is set. It lists the comments it holds as posted by
// factory-bot at now.
type commentPRGitHub struct {
	state         string
	merged        bool
	commentStatus int
	// listStatus answers each list of comments after the first with that status when it is set.
	listStatus int
	// earlier are the texts of the comments factory-bot posted before the test's, and hidden is how many lists of
	// comments leave the posted ones out.
	earlier []string
	hidden  int
	// strangers are the texts of the comments someone else posts after the test's first list of comments.
	strangers []string
	// afterComment runs once a comment is recorded, before GitHub answers it.
	afterComment func()
	// beforePull runs before GitHub answers a read of PR #12.
	beforePull func()

	mu       sync.Mutex
	comments []string
	lists    int
}

func (g *commentPRGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/widgets/pulls/12":
		if g.beforePull != nil {
			g.beforePull()
		}
		_ = json.NewEncoder(w).Encode(ghPull(12, g.state, g.merged))
	case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/widgets/issues/12/comments":
		var in struct {
			Body string `json:"body"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		g.mu.Lock()
		g.comments = append(g.comments, in.Body)
		g.mu.Unlock()
		if g.afterComment != nil {
			g.afterComment()
		}
		if g.commentStatus != 0 {
			http.Error(w, `{"message":"Server Error"}`, g.commentStatus)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":1}`))
	case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/widgets/issues/12/comments":
		g.mu.Lock()
		g.lists++
		first := g.lists == 1
		texts := append([]string(nil), g.earlier...)
		if len(g.comments) > 0 && g.hidden > 0 {
			g.hidden--
		} else {
			texts = append(texts, g.comments...)
		}
		own := len(texts)
		if !first {
			texts = append(texts, g.strangers...)
		}
		g.mu.Unlock()
		if g.listStatus != 0 && !first {
			http.Error(w, `{"message":"Server Error"}`, g.listStatus)
			return
		}
		type user struct {
			Login string `json:"login"`
		}
		type comment struct {
			ID        int64  `json:"id"`
			User      user   `json:"user"`
			Body      string `json:"body"`
			CreatedAt string `json:"created_at"`
		}
		list := []comment{}
		for i, body := range texts {
			login := "factory-bot"
			if i >= own {
				login = "stranger"
			}
			list = append(list, comment{
				ID: int64(i + 1), User: user{Login: login}, Body: body, CreatedAt: now.Format(time.RFC3339),
			})
		}
		_ = json.NewEncoder(w).Encode(list)
	default:
		http.NotFound(w, r)
	}
}

func (g *commentPRGitHub) posted() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.comments...)
}

// commentPRFixture is a fixture whose implement station lists comment_pr, reading gh.
func commentPRFixture(t *testing.T, gh *commentPRGitHub) fixture {
	t.Helper()
	f := newFixture(t, "")
	station := &f.engine.Definition.Current().Factories[0].Stations[0]
	station.Tools = append(station.Tools, factory.Tool{Name: "comment_pr"})
	server := httptest.NewServer(gh)
	t.Cleanup(server.Close)
	f.engine.Pulls = &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t")}
	return f
}

// commentPRRun runs G-1 with a claude that calls comment_pr with args and then finish, and answers comment_pr's answer.
func commentPRRun(t *testing.T, f fixture, args string) toolAnswer {
	t.Helper()
	out := filepath.Join(t.TempDir(), "answer")
	fakeClaude(t, f.engine, "tool comment_pr '"+args+"' '"+out+"'")
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	return readToolAnswer(t, out)
}

func textArgs(t *testing.T, text string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]string{"text": text})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestCommentPR_PostsOneCommentWithTheTextOnTheOpenPR(t *testing.T) {
	t.Parallel()

	// Given a station listing comment_pr whose work item's PR #12 is open
	gh := &commentPRGitHub{state: "open"}
	f := commentPRFixture(t, gh)
	setPR(t, f, 12)

	// When the agent calls comment_pr with a text
	answer := commentPRRun(t, f, textArgs(t, "@coderabbitai review"))

	// Then exactly one comment with the text is posted on #12, and the answer names #12
	if answer.IsError || !strings.Contains(answer.Content[0].Text, "#12") {
		t.Errorf("answer = %+v, want a non-error naming #12", answer)
	}
	if got := gh.posted(); len(got) != 1 || got[0] != "@coderabbitai review" {
		t.Errorf("comments = %q, want one with the text", got)
	}
}

func commentEntries(t *testing.T, f fixture) []factory.CommentData {
	t.Helper()
	var got []factory.CommentData
	for _, e := range detail(t, f.store).Entries {
		if e.Kind != factory.KindComment {
			continue
		}
		var data factory.CommentData
		if err := json.Unmarshal(e.Data, &data); err != nil {
			t.Fatalf("entry data %s: %v", e.Data, err)
		}
		got = append(got, data)
	}
	return got
}

func TestCommentPR_RecordsACommentEntryWithTheFullText(t *testing.T) {
	t.Parallel()

	// Given a station listing comment_pr whose work item's PR #12 is open, and a text of 3,000 characters
	gh := &commentPRGitHub{state: "open"}
	f := commentPRFixture(t, gh)
	setPR(t, f, 12)
	text := strings.Repeat("The agent says something long. ", 100)[:3000]

	// When the agent calls comment_pr with the text
	commentPRRun(t, f, textArgs(t, text))

	// Then the run holds one comment entry for #12 with the full text
	at := now.UTC().Format("2006-01-02T15:04:05Z07:00")
	want := []factory.CommentData{{PR: 12, Text: text, At: at}}
	if diff := cmp.Diff(want, commentEntries(t, f)); diff != "" {
		t.Errorf("comment entries (-want +got):\n%s", diff)
	}
}

func TestCommentPR_RecordsNoCommentEntryWhenRefused(t *testing.T) {
	t.Parallel()

	// Given a station listing comment_pr whose work item's PR #12 is closed
	gh := &commentPRGitHub{state: "closed"}
	f := commentPRFixture(t, gh)
	setPR(t, f, 12)

	// When the agent calls comment_pr
	commentPRRun(t, f, textArgs(t, "hi"))

	// Then the run holds no comment entry
	if got := commentEntries(t, f); len(got) != 0 {
		t.Errorf("comment entries = %+v, want none", got)
	}
}

func TestCommentPR_PostsATextOfExactly4000Characters(t *testing.T) {
	t.Parallel()

	// Given a station listing comment_pr whose work item's PR #12 is open, and a text of 4,000 characters
	gh := &commentPRGitHub{state: "open"}
	f := commentPRFixture(t, gh)
	setPR(t, f, 12)
	text := strings.Repeat("é", 4000)

	// When the agent calls comment_pr with the text
	answer := commentPRRun(t, f, textArgs(t, text))

	// Then the comment is posted
	if answer.IsError {
		t.Errorf("answer = %+v, want a non-error", answer)
	}
	if got := gh.posted(); len(got) != 1 || got[0] != text {
		t.Errorf("posted %d comments, want one with the text", len(got))
	}
}

func TestCommentPR_IsRefusedAndPostsNoComment(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		state  string
		merged bool
		hasPR  bool
		text   string
		want   string
	}{
		{name: "without a PR", state: "open", text: "hi", want: "no pull request yet"},
		{name: "on a closed PR", state: "closed", hasPR: true, text: "hi", want: "is closed"},
		{
			name: "on a merged PR", state: "closed", merged: true, hasPR: true, text: "hi",
			want: "is merged",
		},
		{name: "with an empty text", state: "open", hasPR: true, text: "", want: "empty"},
		{name: "with a blank text", state: "open", hasPR: true, text: " \n\t ", want: "empty"},
		{
			name: "with a text of 4001 characters", state: "open", hasPR: true,
			text: strings.Repeat("a", 4001), want: "more than 4000",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a station listing comment_pr and the case's PR
			gh := &commentPRGitHub{state: tt.state, merged: tt.merged}
			f := commentPRFixture(t, gh)
			if tt.hasPR {
				setPR(t, f, 12)
			}

			// When the agent calls comment_pr with the case's text
			answer := commentPRRun(t, f, textArgs(t, tt.text))

			// Then the answer is an error naming the reason, and no comment is posted
			if !answer.IsError || !strings.Contains(answer.Content[0].Text, tt.want) {
				t.Errorf("answer = %+v, want an error containing %q", answer, tt.want)
			}
			if got := gh.posted(); len(got) != 0 {
				t.Errorf("comments = %q, want none", got)
			}
		})
	}
}

func TestCommentPR_IsAnErrorWhenGitHubFailsTheComment(t *testing.T) {
	t.Parallel()

	// Given a station listing comment_pr whose open PR #12 GitHub answers 500 to a comment on
	gh := &commentPRGitHub{state: "open", commentStatus: http.StatusInternalServerError}
	f := commentPRFixture(t, gh)
	setPR(t, f, 12)

	// When the agent calls comment_pr
	answer := commentPRRun(t, f, textArgs(t, "hi"))

	// Then the answer is an error saying GitHub could not be reached
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "comment_pr could not reach GitHub") {
		t.Errorf("answer = %+v, want an error saying GitHub could not be reached", answer)
	}
}

func TestCommentPR_RecordsThePostedCommentWhenTheCallIsCanceledAfterGitHubTookIt(t *testing.T) {
	t.Parallel()

	// Given a run of G-1 at a station listing comment_pr whose PR #12 is open, and a call canceled once GitHub took it
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	gh := &commentPRGitHub{state: "open", afterComment: cancel}
	f := commentPRFixture(t, gh)
	tools, _ := commentPRTools(t, f)

	// When the agent calls comment_pr
	answer, err := tools.Call(ctx, "comment_pr", json.RawMessage(textArgs(t, "@coderabbitai review")))

	// Then the call succeeds, one comment is posted, and the run holds its entry with the full text
	if err != nil || answer.IsError {
		t.Fatalf("Call comment_pr = %+v, %v; want a non-error", answer, err)
	}
	if got := gh.posted(); len(got) != 1 {
		t.Errorf("posted %d comments, want one", len(got))
	}
	want := []factory.CommentData{{PR: 12, Text: "@coderabbitai review", At: now.UTC().Format(time.RFC3339)}}
	if diff := cmp.Diff(want, commentEntries(t, f)); diff != "" {
		t.Errorf("comment entries (-want +got):\n%s", diff)
	}
}

// commentPRTools starts a run of G-1 on PR #12 in f and answers its tools and its id.
func commentPRTools(t *testing.T, f fixture) (engine.ToolSet, int64) {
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
	const token = "comment-token"
	sum := sha256.Sum256([]byte(token))
	if err := f.store.SetRunMCPTokenHash(t.Context(), runID, hex.EncodeToString(sum[:])); err != nil {
		t.Fatal(err)
	}
	tools, ok, err := f.engine.MCPTools(t.Context(), token)
	if err != nil || !ok {
		t.Fatalf("MCPTools = %t, %v; want the run's tools", ok, err)
	}
	return tools, runID
}

func TestCommentPR_FinishesACallAdmittedBeforeTheAgentEndedBeforeTheEndGoesOn(t *testing.T) {
	t.Parallel()

	// Given a running agent of G-1 whose call of comment_pr on its open PR #12 is held at GitHub's read of the PR
	reached := make(chan struct{})
	release := make(chan struct{})
	gh := &commentPRGitHub{state: "open", beforePull: func() {
		close(reached)
		<-release
	}}
	f := commentPRFixture(t, gh)
	f.engine.BeforeCallsWait(func() { close(release) })
	tools, runID := commentPRTools(t, f)
	f.engine.RunsAgent(runID)
	called := make(chan error, 1)
	go func() {
		_, err := tools.Call(t.Context(), "comment_pr", json.RawMessage(textArgs(t, "@coderabbitai review")))
		called <- err
	}()
	receive(t, reached, "read of the PR")

	// When the agent ends and the read is answered once the end counts it as ended
	f.engine.AgentEnded(runID)

	// Then the comment is posted and recorded by the time the end goes on
	posted, entries := gh.posted(), commentEntries(t, f)
	if err := receive(t, called, "comment_pr's answer"); err != nil {
		t.Fatalf("Call comment_pr: %v", err)
	}
	if len(posted) != 1 || len(entries) != 1 {
		t.Errorf("posted %d comments with %d entries when the agent's end returned, want one each", len(posted),
			len(entries))
	}
}
