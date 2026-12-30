package github_test

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/github"
)

// numbered is lines from-to as "line <n>", each with an Actions timestamp.
func numbered(from, to int) []string {
	var lines []string
	for i := from; i <= to; i++ {
		lines = append(lines, fmt.Sprintf("2026-12-01T10:00:00.1234567Z line %d", i))
	}
	return lines
}

func TestExcerptLog_KeepsTheLinesAroundTheFirstErrorWithinTheCap(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("x", 4000)
	cases := []struct {
		name string
		log  []string
		want github.LogExcerpt
	}{
		{
			name: "an error mid-log keeps five lines before it and the rest after it",
			log: append(append(numbered(1, 10), "2026-12-01T10:00:00Z --- FAIL: TestFoo (0.01s)",
				"    foo_test.go:12: want 2, got 3"), numbered(11, 12)...),
			want: github.LogExcerpt{
				Text: "line 6\nline 7\nline 8\nline 9\nline 10\n--- FAIL: TestFoo (0.01s)\n" +
					"    foo_test.go:12: want 2, got 3\nline 11\nline 12",
				CutBefore: 5,
			},
		},
		{
			name: "no error line keeps the log's last lines",
			log:  numbered(1, 250),
			want: github.LogExcerpt{
				Text:      strings.Join(numberedPlain(51, 250), "\n"),
				CutBefore: 50,
			},
		},
		{
			name: "a log over the line cap cuts the clean-up at its end",
			log:  append([]string{"##[error]boom"}, numbered(1, 300)...),
			want: github.LogExcerpt{
				Text:     "##[error]boom\n" + strings.Join(numberedPlain(1, 199), "\n"),
				CutAfter: 101,
			},
		},
		{
			name: "an exit code as the first error keeps the lines that say what failed",
			log: append(append(numbered(1, 10), "2026-12-01T10:00:00Z ##[error]Process completed with exit code 1."),
				numbered(11, 12)...),
			want: github.LogExcerpt{
				Text:     strings.Join(numberedPlain(1, 10), "\n") + "\n##[error]Process completed with exit code 1.",
				CutAfter: 2,
			},
		},
		{
			name: "an oversized line before the failure is cut before the failure's message",
			log: []string{
				strings.Repeat("j", github.MaxExcerptChars), "--- FAIL: TestFoo (0.01s)",
				"    foo_test.go:12: want 2, got 3", "line 1",
			},
			want: github.LogExcerpt{
				Text:      "--- FAIL: TestFoo (0.01s)\n    foo_test.go:12: want 2, got 3\nline 1",
				CutBefore: 1,
			},
		},
		{
			name: "a log over the character cap keeps the line after the error before the lines before it",
			log:  []string{long, long, long, long, long, "panic: boom", long, long, long},
			want: github.LogExcerpt{
				Text:      strings.Join([]string{long, long, "panic: boom", long}, "\n"),
				CutBefore: 3, CutAfter: 2,
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			// Given a log of c.log's lines
			log := strings.Join(c.log, "\n") + "\n"

			// When excerpting it
			got := github.ExcerptLog(log)

			// Then the excerpt and its cut counts are the expected ones
			if diff := cmp.Diff(c.want, got); diff != "" {
				t.Errorf("excerpt (-want +got):\n%s", diff)
			}
			kept := len(strings.Split(got.Text, "\n"))
			if got.CutBefore+kept+got.CutAfter != len(c.log) {
				t.Errorf("cut %d + kept %d + cut %d lines, want the log's %d", got.CutBefore, kept, got.CutAfter,
					len(c.log))
			}
		})
	}
}

func numberedPlain(from, to int) []string {
	var lines []string
	for i := from; i <= to; i++ {
		lines = append(lines, fmt.Sprintf("line %d", i))
	}
	return lines
}

// checksGitHub is a fake GitHub with commit abc's check runs runs and statuses statuses, a GitHub Actions job 1 whose
// step "go test" failed, and whose log redirects to the logs server. jobCode and statusCode, when set, answer the job
// and the statuses that status.
type checksGitHub struct {
	runs, statuses      string
	jobCode, statusCode int
	logs                *httptest.Server
}

func (g checksGitHub) serve(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/widgets/commits/abc/check-runs", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, g.runs)
	})
	mux.HandleFunc("GET /repos/acme/widgets/commits/abc/status", func(w http.ResponseWriter, _ *http.Request) {
		if g.statusCode != 0 {
			http.Error(w, `{"message":"Resource not accessible by integration"}`, g.statusCode)
			return
		}
		_, _ = io.WriteString(w, `{"statuses":[`+g.statuses+`]}`)
	})
	mux.HandleFunc("GET /repos/acme/widgets/actions/jobs/1", func(w http.ResponseWriter, _ *http.Request) {
		if g.jobCode != 0 {
			http.Error(w, `{"message":"Resource not accessible by integration"}`, g.jobCode)
			return
		}
		_, _ = io.WriteString(w, `{"steps":[{"name":"Set up job","conclusion":"success"},`+
			`{"name":"go test","conclusion":"failure"},{"name":"Post Run","conclusion":"failure"}]}`)
	})
	mux.HandleFunc("GET /repos/acme/widgets/actions/jobs/1/logs", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, g.logs.URL+"/signed/job-1.txt?sig=s", http.StatusFound)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

const actionsRun = `{"check_runs":[{"id":1,"name":"test","head_sha":"abc","status":"completed",` +
	`"conclusion":"failure","app":{"slug":"github-actions"},"details_url":"https://github.com/acme/widgets/runs/1"}]}`

// logServer answers log at any path, recording each request's Authorization header.
func logServer(t *testing.T, log string) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var auth []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		auth = append(auth, r.Header.Get("Authorization"))
		mu.Unlock()
		_, _ = io.WriteString(w, log)
	}))
	t.Cleanup(server.Close)
	return server, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), auth...)
	}
}

func TestFailedChecks_SaysHowManyCharactersOfALongSummaryWereCut(t *testing.T) {
	t.Parallel()
	// Given a failed check of another app whose summary is 10 characters over the cap
	summary := strings.Repeat("s", github.MaxExcerptChars+10)
	api := checksGitHub{
		runs: `{"check_runs":[{"id":2,"name":"scan","head_sha":"abc","status":"completed","conclusion":"failure",` +
			`"app":{"slug":"scanner"},"output":{"summary":"` + summary + `"}}]}`,
	}.serve(t)
	client := &github.Client{BaseURL: api.URL, HTTP: api.Client(), Tokens: staticToken("t1")}

	// When reading the failed checks of abc
	failures, err := client.FailedChecks(t.Context(), "acme/widgets", "abc")
	// Then the summary keeps the cap's characters and says 10 were cut
	if err != nil {
		t.Fatal(err)
	}
	want := []github.CheckFailure{{
		Name: "scan", Summary: strings.Repeat("s", github.MaxExcerptChars) + "\n… (10 characters cut)",
	}}
	if diff := cmp.Diff(want, failures.Checks); diff != "" {
		t.Errorf("failures (-want +got):\n%s", diff)
	}
}

func TestFailedChecks_FollowsTheLogsRedirectWithoutTheToken(t *testing.T) {
	t.Parallel()
	// Given a failed GitHub Actions check whose log redirects to another server
	logs, auth := logServer(t, "2026-12-01T10:00:00Z --- FAIL: TestFoo (0.01s)\nfoo_test.go:12: want 2, got 3\n")
	api := checksGitHub{runs: actionsRun, logs: logs}.serve(t)
	client := &github.Client{BaseURL: api.URL, HTTP: api.Client(), Tokens: staticToken("t1")}

	// When reading the failed checks of abc
	failures, err := client.FailedChecks(t.Context(), "acme/widgets", "abc")
	// Then the check carries its failed step and its log, and the log's server got no token
	if err != nil {
		t.Fatal(err)
	}
	want := []github.CheckFailure{{
		Name: "test", URL: "https://github.com/acme/widgets/runs/1", Step: "go test",
		Log: "--- FAIL: TestFoo (0.01s)\nfoo_test.go:12: want 2, got 3",
	}}
	if diff := cmp.Diff(want, failures.Checks); diff != "" {
		t.Errorf("failures (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{""}, auth()); diff != "" {
		t.Errorf("Authorization headers at the log's server (-want +got):\n%s", diff)
	}
}

func TestFailedChecks_SaysTheLogCouldNotBeReadWhenItBreaksOff(t *testing.T) {
	t.Parallel()
	// Given a failed GitHub Actions check whose log's answer closes mid-body
	logs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "1000")
		_, _ = io.WriteString(w, "--- FAIL: TestFoo")
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		conn, _, err := http.NewResponseController(w).Hijack()
		if err == nil {
			_ = conn.Close()
		}
	}))
	t.Cleanup(logs.Close)
	api := checksGitHub{runs: actionsRun, logs: logs}.serve(t)
	client := &github.Client{BaseURL: api.URL, HTTP: api.Client(), Tokens: staticToken("t1")}

	// When reading the failed checks of abc
	failures, err := client.FailedChecks(t.Context(), "acme/widgets", "abc")
	// Then the check is still answered with its step, saying its log could not be read
	if err != nil {
		t.Fatal(err)
	}
	want := []github.CheckFailure{{
		Name: "test", URL: "https://github.com/acme/widgets/runs/1", Step: "go test",
		LogUnreadable: "the log could not be read",
	}}
	if diff := cmp.Diff(want, failures.Checks); diff != "" {
		t.Errorf("failures (-want +got):\n%s", diff)
	}
}

func TestFailedChecks_KeepsEveryCheckAndLeavesOutTheURLWhenTheLogsHostCannotBeReached(t *testing.T) {
	t.Parallel()
	// Given a failed GitHub Actions check whose log redirects to a closed server, and a failed check of another app
	logs := httptest.NewServer(http.NotFoundHandler())
	logs.Close()
	api := checksGitHub{
		runs: `{"check_runs":[{"id":1,"name":"test","head_sha":"abc","status":"completed","conclusion":"failure",` +
			`"app":{"slug":"github-actions"}},{"id":2,"name":"lint","head_sha":"abc","status":"completed",` +
			`"conclusion":"failure","app":{"slug":"linter"},"output":{"title":"1 finding"}}]}`,
		logs: logs,
	}.serve(t)
	client := &github.Client{BaseURL: api.URL, HTTP: api.Client(), Tokens: staticToken("t1")}

	// When reading the failed checks of abc
	failures, err := client.FailedChecks(t.Context(), "acme/widgets", "abc")
	// Then both checks are answered, the first saying its log could not be read, without the signed URL
	if err != nil {
		t.Fatal(err)
	}
	want := []github.CheckFailure{
		{Name: "test", Step: "go test", LogUnreadable: "the log could not be read"},
		{Name: "lint", Summary: "1 finding"},
	}
	if diff := cmp.Diff(want, failures.Checks); diff != "" {
		t.Errorf("failures (-want +got):\n%s", diff)
	}
}

func TestFailedChecks_SaysTheLogsHostRefusedWhenARedirectedLogAnswers403(t *testing.T) {
	t.Parallel()
	// Given a failed GitHub Actions check whose log redirects to a server that answers 403
	logs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "signature expired", http.StatusForbidden)
	}))
	t.Cleanup(logs.Close)
	api := checksGitHub{runs: actionsRun, logs: logs}.serve(t)
	client := &github.Client{BaseURL: api.URL, HTTP: api.Client(), Tokens: staticToken("t1")}

	// When reading the failed checks of abc
	failures, err := client.FailedChecks(t.Context(), "acme/widgets", "abc")
	// Then the check says the log's host refused it, and names no permission
	if err != nil {
		t.Fatal(err)
	}
	want := []github.CheckFailure{{
		Name: "test", URL: "https://github.com/acme/widgets/runs/1", Step: "go test",
		LogUnreadable: "the log's host answered 403 Forbidden; the gateway must reach it",
	}}
	if diff := cmp.Diff(want, failures.Checks); diff != "" {
		t.Errorf("failures (-want +got):\n%s", diff)
	}
}

func TestFailedChecks_KeepsTheFailedRunsWhenTheCommitStatusesAreRefused(t *testing.T) {
	t.Parallel()
	// Given a failed check of another app, and a GitHub that answers the commit statuses 403
	api := checksGitHub{
		runs: `{"check_runs":[{"id":2,"name":"scan","head_sha":"abc","status":"completed","conclusion":"failure",` +
			`"app":{"slug":"scanner"},"output":{"title":"2 issues"}}]}`,
		statusCode: http.StatusForbidden,
	}.serve(t)
	client := &github.Client{BaseURL: api.URL, HTTP: api.Client(), Tokens: staticToken("t1")}

	// When reading the failed checks of abc
	failures, err := client.FailedChecks(t.Context(), "acme/widgets", "abc")
	// Then the failed run is answered, and the statuses are said to need Commit statuses: read
	if err != nil {
		t.Fatal(err)
	}
	want := github.FailedCheckList{
		Checks:             []github.CheckFailure{{Name: "scan", Summary: "2 issues"}},
		StatusesUnreadable: "the token needs the Commit statuses: read permission",
	}
	if diff := cmp.Diff(want, failures); diff != "" {
		t.Errorf("failures (-want +got):\n%s", diff)
	}
}

func TestFailedChecks_AnswersAFailedCheckWithoutALogWithItsOutput(t *testing.T) {
	t.Parallel()
	// Given a failed check of another app, a failed and a passed commit status
	api := checksGitHub{
		runs: `{"check_runs":[{"id":2,"name":"scan","head_sha":"abc","status":"completed","conclusion":"failure",` +
			`"app":{"slug":"scanner"},"output":{"title":"2 issues","summary":"Secret in a.go"}}]}`,
		statuses: `{"context":"ci/deploy","state":"error","description":"Deploy failed",` +
			`"target_url":"https://ci.example.com/1"},{"context":"ci/old","state":"success"}`,
	}.serve(t)
	client := &github.Client{BaseURL: api.URL, HTTP: api.Client(), Tokens: staticToken("t1")}

	// When reading the failed checks of abc
	failures, err := client.FailedChecks(t.Context(), "acme/widgets", "abc")
	// Then the check carries its output's title and summary and the failed status its description
	if err != nil {
		t.Fatal(err)
	}
	want := []github.CheckFailure{
		{Name: "scan", Summary: "2 issues\n\nSecret in a.go"},
		{Name: "ci/deploy", URL: "https://ci.example.com/1", Summary: "Deploy failed"},
	}
	if diff := cmp.Diff(want, failures.Checks); diff != "" {
		t.Errorf("failures (-want +got):\n%s", diff)
	}
}

func TestFailedChecks_LeavesOutPassedRunsAndRunsOfAnotherCommit(t *testing.T) {
	t.Parallel()
	// Given a passed and a pending run of abc and a failed run of the older commit old
	api := checksGitHub{
		runs: `{"check_runs":[{"id":3,"name":"lint","head_sha":"abc","status":"completed","conclusion":"success"},` +
			`{"id":4,"name":"e2e","head_sha":"abc","status":"in_progress","conclusion":null},` +
			`{"id":5,"name":"test","head_sha":"old","status":"completed","conclusion":"failure"}]}`,
	}.serve(t)
	client := &github.Client{BaseURL: api.URL, HTTP: api.Client(), Tokens: staticToken("t1")}

	// When reading the failed checks of abc
	failures, err := client.FailedChecks(t.Context(), "acme/widgets", "abc")
	// Then there are none
	if err != nil {
		t.Fatal(err)
	}
	if len(failures.Checks) != 0 {
		t.Errorf("failures = %+v, want none", failures)
	}
}

func TestFailedChecks_SaysALogNeedsTheActionsPermissionWhenTheJobIsRefused(t *testing.T) {
	t.Parallel()
	// Given a failed GitHub Actions check whose job GitHub answers 403
	api := checksGitHub{runs: actionsRun, jobCode: http.StatusForbidden}.serve(t)
	client := &github.Client{BaseURL: api.URL, HTTP: api.Client(), Tokens: staticToken("t1")}

	// When reading the failed checks of abc
	failures, err := client.FailedChecks(t.Context(), "acme/widgets", "abc")
	// Then the check is still answered, saying its log needs Actions: read
	if err != nil {
		t.Fatal(err)
	}
	want := []github.CheckFailure{{
		Name: "test", URL: "https://github.com/acme/widgets/runs/1",
		LogUnreadable: "needs the Actions: read permission",
	}}
	if diff := cmp.Diff(want, failures.Checks); diff != "" {
		t.Errorf("failures (-want +got):\n%s", diff)
	}
}

func TestFailedChecks_IsAPermissionErrorWhenTheCheckRunsAreRefused(t *testing.T) {
	t.Parallel()
	// Given a GitHub that answers the check runs 403
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"message":"Resource not accessible by personal access token"}`, http.StatusForbidden)
	}))
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

	// When reading the failed checks of abc
	_, err := client.FailedChecks(t.Context(), "acme/widgets", "abc")

	// Then the error is a *PermissionError naming Checks: read
	var permission *github.PermissionError
	if !errors.As(err, &permission) || permission.Permission != "Checks: read" {
		t.Errorf("err = %v, want a *github.PermissionError naming Checks: read", err)
	}
}
