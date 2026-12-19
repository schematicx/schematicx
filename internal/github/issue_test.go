package github_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/github"
)

func issueClient(t *testing.T, handler http.HandlerFunc) *github.Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}
}

func TestIssue_DecodesTheIssueGitHubAnswers(t *testing.T) {
	// Given a fake GitHub answering acme/widgets#7 with its title, body, state, author and labels
	var path string
	client := issueClient(t, func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		_, _ = w.Write([]byte(`{"number":7,"title":"Label the button","body":"Use Save.","state":"open",
			"created_at":"2026-12-16T08:00:00Z","user":{"login":"octocat"},"labels":[{"name":"ready"}]}`))
	})

	// When reading issue 7 of acme/widgets
	got, err := client.Issue(t.Context(), "acme/widgets", 7)
	// Then it asked for that issue and answers its fields
	if err != nil {
		t.Fatal(err)
	}
	if path != "/repos/acme/widgets/issues/7" {
		t.Errorf("path = %q, want /repos/acme/widgets/issues/7", path)
	}
	want := github.Issue{
		Number: 7, Title: "Label the button", Body: "Use Save.", State: "open", Author: "octocat",
		CreatedAt: time.Date(2026, 12, 16, 8, 0, 0, 0, time.UTC), Labels: []string{"ready"},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Issue (-want +got):\n%s", diff)
	}
}

func TestIssue_FailsWithTheStatusWhenGitHubAnswers500(t *testing.T) {
	// Given a fake GitHub answering 500
	client := issueClient(t, func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	})

	// When reading issue 7 of acme/widgets
	_, err := client.Issue(t.Context(), "acme/widgets", 7)

	// Then it fails with a status error carrying 500
	var status *github.StatusError
	if !errors.As(err, &status) || status.Code != http.StatusInternalServerError {
		t.Errorf("err = %v, want a *StatusError with 500", err)
	}
}
