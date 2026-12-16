package github_test

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/github"
)

type labelRequest struct {
	Method string
	Path   string
	Body   string
}

// labelGitHub records each request and answers it with status, or 200 and an empty label list when status is zero.
type labelGitHub struct {
	status   int
	requests []labelRequest
}

func (f *labelGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.requests = append(f.requests, labelRequest{Method: r.Method, Path: r.URL.EscapedPath(), Body: string(body)})
	if f.status != 0 {
		http.Error(w, `{"message":"Label does not exist"}`, f.status)
		return
	}
	_, _ = w.Write([]byte(`[]`))
}

func newLabelClient(t *testing.T, fake *labelGitHub) *github.Client {
	t.Helper()
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	return &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}
}

func TestAddLabels_PostsTheLabelsToTheIssue(t *testing.T) {
	// Given a fake GitHub
	fake := &labelGitHub{}
	client := newLabelClient(t, fake)

	// When adding factory:build to acme/widgets#7
	err := client.AddLabels(t.Context(), "acme/widgets", 7, "factory:build")
	// Then it succeeds with one POST to the issue's labels carrying the label
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.requests) != 1 {
		t.Fatalf("requests = %v, want one", fake.requests)
	}
	got := fake.requests[0]
	var body map[string][]string
	if err := json.Unmarshal([]byte(got.Body), &body); err != nil {
		t.Fatalf("body %q: %v", got.Body, err)
	}
	if got.Method != http.MethodPost || got.Path != "/repos/acme/widgets/issues/7/labels" {
		t.Errorf("request = %s %s, want POST /repos/acme/widgets/issues/7/labels", got.Method, got.Path)
	}
	if diff := cmp.Diff(map[string][]string{"labels": {"factory:build"}}, body); diff != "" {
		t.Errorf("body (-want +got):\n%s", diff)
	}
}

func TestRemoveLabel_DeletesTheEscapedLabelFromTheIssue(t *testing.T) {
	// Given a fake GitHub
	fake := &labelGitHub{}
	client := newLabelClient(t, fake)

	// When removing "factory:needs review" from acme/widgets#7
	err := client.RemoveLabel(t.Context(), "acme/widgets", 7, "factory:needs review")
	// Then it succeeds with one DELETE of the escaped label
	if err != nil {
		t.Fatal(err)
	}
	want := []labelRequest{{Method: http.MethodDelete, Path: "/repos/acme/widgets/issues/7/labels/factory:needs%20review"}}
	if diff := cmp.Diff(want, fake.requests); diff != "" {
		t.Errorf("requests (-want +got):\n%s", diff)
	}
}

func TestRemoveLabel_AnswersNilWhenGitHubAnswers404(t *testing.T) {
	// Given a fake GitHub answering 404, as it does for a label the issue does not carry
	client := newLabelClient(t, &labelGitHub{status: http.StatusNotFound})

	// When removing factory:build from acme/widgets#7
	err := client.RemoveLabel(t.Context(), "acme/widgets", 7, "factory:build")
	// Then it answers nil
	if err != nil {
		t.Errorf("RemoveLabel = %v, want nil", err)
	}
}

func TestAddLabels_AFailureNamesThePOST(t *testing.T) {
	// Given a fake GitHub answering 422
	client := newLabelClient(t, &labelGitHub{status: http.StatusUnprocessableEntity})

	// When adding factory:build to acme/widgets#7
	err := client.AddLabels(t.Context(), "acme/widgets", 7, "factory:build")

	// Then the error is a StatusError whose text names the POST
	var status *github.StatusError
	if !errors.As(err, &status) || status.Code != http.StatusUnprocessableEntity {
		t.Fatalf("AddLabels = %v, want a 422 StatusError", err)
	}
	if !strings.Contains(err.Error(), "POST /repos/acme/widgets/issues/7/labels") {
		t.Errorf("error %q does not name POST /repos/acme/widgets/issues/7/labels", err)
	}
}
