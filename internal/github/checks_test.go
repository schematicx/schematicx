package github_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/github"
)

func TestChecks_AnswersEachCheckRunAcrossPagesAndEachCommitStatus(t *testing.T) {
	// Given a fake GitHub with check runs of abc on two pages and three commit statuses
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/widgets/commits/abc/check-runs", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") == "" {
			w.Header().Set("Link", `<http://`+r.Host+r.URL.Path+`?per_page=100&page=2>; rel="next"`)
			_, _ = w.Write([]byte(`{"total_count":5,"check_runs":[` +
				`{"name":"build","status":"completed","conclusion":"success"},` +
				`{"name":"lint","status":"queued","conclusion":null},` +
				`{"name":"test","status":"in_progress","conclusion":null}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"total_count":5,"check_runs":[` +
			`{"name":"e2e","status":"completed","conclusion":"timed_out"},` +
			`{"name":"docs","status":"completed","conclusion":"skipped"}]}`))
	})
	mux.HandleFunc("GET /repos/acme/widgets/commits/abc/status", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"state":"failure","statuses":[` +
			`{"context":"ci/old","state":"success"},` +
			`{"context":"ci/deploy","state":"pending"},` +
			`{"context":"ci/scan","state":"error"}]}`))
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

	// When reading the checks of abc
	checks, err := client.Checks(t.Context(), "acme/widgets", "abc")
	// Then each check run and status is answered with whether it is pending or failed
	if err != nil {
		t.Fatal(err)
	}
	want := []github.Check{
		{Name: "build"},
		{Name: "lint", Pending: true},
		{Name: "test", Pending: true},
		{Name: "e2e", Failed: true},
		{Name: "docs"},
		{Name: "ci/old"},
		{Name: "ci/deploy", Pending: true},
		{Name: "ci/scan", Failed: true},
	}
	if diff := cmp.Diff(want, checks); diff != "" {
		t.Errorf("checks (-want +got):\n%s", diff)
	}
}

func TestChecks_CountsEachConclusionButSuccessNeutralAndSkippedAsFailed(t *testing.T) {
	for _, conclusion := range []string{"failure", "cancelled", "timed_out", "action_required", "startup_failure", "stale"} {
		t.Run(conclusion, func(t *testing.T) {
			// Given a fake GitHub with one completed check run of abc concluded so, and no statuses
			mux := http.NewServeMux()
			mux.HandleFunc("GET /repos/acme/widgets/commits/abc/check-runs", func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"check_runs":[{"name":"ci","status":"completed","conclusion":"` + conclusion +
					`"}]}`))
			})
			mux.HandleFunc("GET /repos/acme/widgets/commits/abc/status", func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"state":"pending","statuses":[]}`))
			})
			server := httptest.NewServer(mux)
			t.Cleanup(server.Close)
			client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

			// When reading the checks of abc
			checks, err := client.Checks(t.Context(), "acme/widgets", "abc")
			// Then the one check is failed
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff([]github.Check{{Name: "ci", Failed: true}}, checks); diff != "" {
				t.Errorf("checks (-want +got):\n%s", diff)
			}
		})
	}
}

func TestChecks_FailsWhenGitHubRefuses(t *testing.T) {
	// Given a fake GitHub that answers every request 500
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"message":"boom"}`, http.StatusInternalServerError)
	}))
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

	// When reading the checks of abc
	_, err := client.Checks(t.Context(), "acme/widgets", "abc")

	// Then it is an error
	if err == nil {
		t.Fatal("err = nil, want GitHub's refusal")
	}
}
