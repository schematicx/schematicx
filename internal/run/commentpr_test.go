package run_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/run"
)

// commentPRGitHub is a fake GitHub that answers PR #12 in the state the test chooses, and records the body of each
// comment posted on #12, answering commentStatus to it when that is set.
type commentPRGitHub struct {
	state         string
	merged        bool
	commentStatus int

	mu       sync.Mutex
	comments []string
}

func (g *commentPRGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/widgets/pulls/12":
		_ = json.NewEncoder(w).Encode(ghPull(12, g.state, g.merged))
	case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/widgets/issues/12/comments":
		var in struct {
			Body string `json:"body"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		g.mu.Lock()
		g.comments = append(g.comments, in.Body)
		g.mu.Unlock()
		if g.commentStatus != 0 {
			http.Error(w, `{"message":"Server Error"}`, g.commentStatus)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":1}`))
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
	station := &f.runner.Definition.Current().Factories[0].Stations[0]
	station.Tools = append(station.Tools, definition.Tool{Name: "comment_pr"})
	server := httptest.NewServer(gh)
	t.Cleanup(server.Close)
	f.runner.Pulls = &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t")}
	return f
}

// commentPRRun runs G-1 with a claude that calls comment_pr with args and then finish, and answers comment_pr's answer.
func commentPRRun(t *testing.T, f fixture, args string) toolAnswer {
	t.Helper()
	out := filepath.Join(t.TempDir(), "answer")
	fakeClaude(t, "tool comment_pr '"+args+"' '"+out+"'")
	if err := f.runner.RunOnce(t.Context()); err != nil {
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

func commentEntries(t *testing.T, f fixture) []run.CommentData {
	t.Helper()
	var got []run.CommentData
	for _, e := range detail(t, f.store).Entries {
		if e.Kind != run.KindComment {
			continue
		}
		var data run.CommentData
		if err := json.Unmarshal(e.Data, &data); err != nil {
			t.Fatalf("entry data %s: %v", e.Data, err)
		}
		got = append(got, data)
	}
	return got
}

func TestCommentPR_RecordsACommentEntryWithTheFullText(t *testing.T) {
	// Given a station listing comment_pr whose work item's PR #12 is open, and a text of 3,000 characters
	gh := &commentPRGitHub{state: "open"}
	f := commentPRFixture(t, gh)
	setPR(t, f, 12)
	text := strings.Repeat("The agent says something long. ", 100)[:3000]

	// When the agent calls comment_pr with the text
	commentPRRun(t, f, textArgs(t, text))

	// Then the run holds one comment entry for #12 with the full text
	at := now.UTC().Format("2006-01-02T15:04:05Z07:00")
	want := []run.CommentData{{PR: 12, Text: text, At: at}}
	if diff := cmp.Diff(want, commentEntries(t, f)); diff != "" {
		t.Errorf("comment entries (-want +got):\n%s", diff)
	}
}

func TestCommentPR_RecordsNoCommentEntryWhenRefused(t *testing.T) {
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
