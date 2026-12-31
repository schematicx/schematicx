package github_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/github"
)

func TestPullRequestComments_JoinsEveryPageOldestFirst(t *testing.T) {
	// Given a fake GitHub with one comment on PR #12's first page and one by a bot on its second
	mux := http.NewServeMux()
	var queries []string
	mux.HandleFunc("GET /repos/acme/widgets/issues/12/comments", func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.RawQuery)
		if r.URL.Query().Get("page") == "" {
			w.Header().Set("Link", `<http://`+r.Host+r.URL.Path+`?per_page=100&page=2>; rel="next"`)
			_, _ = w.Write([]byte(`[{"id":7,"user":{"login":"alice"},"body":"Please rename it.",` +
				`"html_url":"https://github.com/acme/widgets/pull/12#issuecomment-7","created_at":"2026-12-01T10:00:00Z"}]`))
			return
		}
		_, _ = w.Write([]byte(`[{"id":8,"user":{"login":"ci[bot]","type":"Bot"},"body":"Done.",` +
			`"html_url":"https://github.com/acme/widgets/pull/12#issuecomment-8","created_at":"2026-12-02T10:00:00Z"}]`))
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

	// When reading the conversation comments of PR #12
	comments, err := client.PullRequestComments(t.Context(), "acme/widgets", 12)
	// Then both pages were asked for 100 comments each and both comments are answered in order
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]string{"per_page=100", "per_page=100&page=2"}, queries); diff != "" {
		t.Errorf("queries (-want +got):\n%s", diff)
	}
	want := []github.IssueComment{
		{
			ID: 7, Author: "alice", Body: "Please rename it.",
			URL: "https://github.com/acme/widgets/pull/12#issuecomment-7", CreatedAt: "2026-12-01T10:00:00Z",
		},
		{
			ID: 8, Author: "ci[bot]", AuthorIsBot: true, Body: "Done.",
			URL: "https://github.com/acme/widgets/pull/12#issuecomment-8", CreatedAt: "2026-12-02T10:00:00Z",
		},
	}
	if diff := cmp.Diff(want, comments); diff != "" {
		t.Errorf("comments (-want +got):\n%s", diff)
	}
}

func TestPullRequestComments_FailsWhenAPageCannotBeRead(t *testing.T) {
	// Given a fake GitHub whose second page of PR #12's comments answers 500
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/widgets/issues/12/comments", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") == "" {
			w.Header().Set("Link", `<http://`+r.Host+r.URL.Path+`?per_page=100&page=2>; rel="next"`)
			_, _ = w.Write([]byte(`[{"id":7,"user":{"login":"alice"},"body":"Hi."}]`))
			return
		}
		http.Error(w, "boom", http.StatusInternalServerError)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

	// When reading the conversation comments of PR #12
	comments, err := client.PullRequestComments(t.Context(), "acme/widgets", 12)

	// Then the answer is an error naming the conversation's comments, and no comments
	if err == nil || !strings.Contains(err.Error(), "read conversation comments of PR #12 in acme/widgets") {
		t.Errorf("err = %v, want an error naming the conversation comments of PR #12", err)
	}
	if comments != nil {
		t.Errorf("comments = %v, want none", comments)
	}
}
