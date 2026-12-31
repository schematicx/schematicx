package github_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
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
		{
			name: "an error line over the cap keeps its marker and the line after it",
			log: []string{
				strings.Repeat("a", 20000) + "Error: boom" + strings.Repeat("z", 9000), "    foo_test.go:12: want 2",
			},
			want: github.LogExcerpt{
				Text: "(20000 characters cut) …Error: boom" + strings.Repeat("z", github.MaxExcerptChars/2-11) +
					"… (1011 characters cut)\n    foo_test.go:12: want 2",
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

func TestExcerptLog_CutsAnOversizedLineBeforeTheExitCodeFromItsStart(t *testing.T) {
	t.Parallel()
	// Given a log whose line before Actions' exit-code line is 20,000 characters long
	exit := "##[error]Process completed with exit code 1."
	log := "line 1\n" + strings.Repeat("j", 20000) + "\n" + exit + "\n"

	// When excerpting it
	got := github.ExcerptLog(log)

	// Then the excerpt keeps the end of the long line and the exit-code line, saying how many characters it cut
	cut := 20000 + 1 + len(exit) - github.MaxExcerptChars
	want := github.LogExcerpt{
		Text:      fmt.Sprintf("(%d characters cut) …\n", cut) + strings.Repeat("j", 20000-cut) + "\n" + exit,
		CutBefore: 1,
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("excerpt (-want +got):\n%s", diff)
	}
}

func numberedPlain(from, to int) []string {
	var lines []string
	for i := from; i <= to; i++ {
		lines = append(lines, fmt.Sprintf("line %d", i))
	}
	return lines
}

// checksGitHub is a fake GitHub with commit abc's check runs runs and statuses statuses, GitHub Actions jobs whose
// step "go test" failed, and whose log redirects to the logs server. jobCode and statusCode, when set, answer the jobs
// and the statuses that status, and jobBody, when set, is the jobs' answer.
type checksGitHub struct {
	runs, statuses, jobBody string
	jobCode, statusCode     int
	logs                    *httptest.Server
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
	mux.HandleFunc("GET /repos/acme/widgets/actions/jobs/{id}", func(w http.ResponseWriter, _ *http.Request) {
		if g.jobCode != 0 {
			http.Error(w, `{"message":"Resource not accessible by integration"}`, g.jobCode)
			return
		}
		if g.jobBody != "" {
			_, _ = io.WriteString(w, g.jobBody)
			return
		}
		_, _ = io.WriteString(w, `{"steps":[{"name":"Set up job","conclusion":"success"},`+
			`{"name":"go test","conclusion":"failure"},{"name":"Post Run","conclusion":"failure"}]}`)
	})
	mux.HandleFunc("GET /repos/acme/widgets/actions/jobs/{id}/logs", func(w http.ResponseWriter, r *http.Request) {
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

// actionsRuns is n failed GitHub Actions check runs of abc, named "test <id>" with ids 1 to n.
func actionsRuns(n int) string {
	var runs []string
	for id := 1; id <= n; id++ {
		runs = append(runs, fmt.Sprintf(`{"id":%d,"name":"test %d","head_sha":"abc","status":"completed",`+
			`"conclusion":"failure","app":{"slug":"github-actions"}}`, id, id))
	}
	return `{"check_runs":[` + strings.Join(runs, ",") + `]}`
}

func TestFailedChecks_ReadsTheLogsOfOnlyTheFirstFailedJobs(t *testing.T) {
	t.Parallel()
	// Given one more failed GitHub Actions check than FailedChecks reads the logs of
	logs, _ := logServer(t, "--- FAIL: TestFoo (0.01s)\n")
	api := checksGitHub{runs: actionsRuns(github.MaxLogReads + 1), logs: logs}.serve(t)
	client := &github.Client{BaseURL: api.URL, HTTP: api.Client(), Tokens: staticToken("t1")}

	// When reading the failed checks of abc
	failures, err := client.FailedChecks(t.Context(), "acme/widgets", "abc")
	// Then the first ones carry their logs and the last is named, saying its log was not read
	if err != nil {
		t.Fatal(err)
	}
	var want []github.CheckFailure
	for id := 1; id <= github.MaxLogReads; id++ {
		want = append(want, github.CheckFailure{
			Name: fmt.Sprintf("test %d", id), Step: "go test", Log: "--- FAIL: TestFoo (0.01s)",
		})
	}
	want = append(want, github.CheckFailure{
		Name:          fmt.Sprintf("test %d", github.MaxLogReads+1),
		LogUnreadable: fmt.Sprintf("not read: only the logs of the first %d failed jobs are read", github.MaxLogReads),
	})
	if diff := cmp.Diff(want, failures.Checks); diff != "" {
		t.Errorf("failures (-want +got):\n%s", diff)
	}
}

func TestFailedChecks_KeepsTheCheckWhenItsJobCannotBeDecoded(t *testing.T) {
	t.Parallel()
	// Given a failed GitHub Actions check whose job GitHub answers with text that is no JSON
	api := checksGitHub{runs: actionsRun, jobBody: "not json"}.serve(t)
	client := &github.Client{BaseURL: api.URL, HTTP: api.Client(), Tokens: staticToken("t1")}

	// When reading the failed checks of abc
	failures, err := client.FailedChecks(t.Context(), "acme/widgets", "abc")
	// Then the check is still answered, saying its log could not be read
	if err != nil {
		t.Fatal(err)
	}
	want := []github.CheckFailure{{
		Name: "test", URL: "https://github.com/acme/widgets/runs/1", LogUnreadable: "the log could not be read",
	}}
	if diff := cmp.Diff(want, failures.Checks); diff != "" {
		t.Errorf("failures (-want +got):\n%s", diff)
	}
}

// spentAfterFirstJob is a fake GitHub with failed GitHub Actions checks runs, and a next page of them, whose rate limit
// runs out on the first job read: that request and every later one is answered 403 with no requests remaining.
// requested lists the paths asked for.
func spentAfterFirstJob(t *testing.T, runs string) (server *httptest.Server, requested func() []string) {
	t.Helper()
	var mu sync.Mutex
	var paths []string
	spent := false
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		spent = spent || strings.Contains(r.URL.Path, "/actions/jobs/")
		limited := spent
		mu.Unlock()
		if limited {
			w.Header().Set("X-RateLimit-Remaining", "0")
			http.Error(w, `{"message":"API rate limit exceeded"}`, http.StatusForbidden)
			return
		}
		w.Header().Set("Link", "<http://"+r.Host+"/repos/acme/widgets/commits/abc/check-runs?page=2>; rel=\"next\"")
		_, _ = io.WriteString(w, runs)
	}))
	t.Cleanup(server.Close)
	return server, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), paths...)
	}
}

func TestFailedChecks_KeepsEveryCheckWhenTheRateLimitRunsOutOnTheFirstJob(t *testing.T) {
	t.Parallel()
	// Given two failed GitHub Actions checks and a next page, and a rate limit that runs out on the first job read
	api, requested := spentAfterFirstJob(t, actionsRuns(2))
	client := &github.Client{BaseURL: api.URL, HTTP: api.Client(), Tokens: staticToken("t1")}

	// When reading the failed checks of abc
	failures, err := client.FailedChecks(t.Context(), "acme/widgets", "abc")
	// Then both checks are answered, saying the rate limit is spent, and neither the next page nor anything else is asked
	if err != nil {
		t.Fatal(err)
	}
	want := github.FailedCheckList{
		Checks: []github.CheckFailure{
			{Name: "test 1", LogUnreadable: "not read: GitHub's rate limit is spent"},
			{Name: "test 2", LogUnreadable: "not read: GitHub's rate limit is spent"},
		},
		RunsUnreadable:     "GitHub's rate limit is spent",
		StatusesUnreadable: "GitHub's rate limit is spent",
	}
	if diff := cmp.Diff(want, failures); diff != "" {
		t.Errorf("failures (-want +got):\n%s", diff)
	}
	wantPaths := []string{"/repos/acme/widgets/commits/abc/check-runs", "/repos/acme/widgets/actions/jobs/1"}
	if diff := cmp.Diff(wantPaths, requested()); diff != "" {
		t.Errorf("requested paths (-want +got):\n%s", diff)
	}
}

func TestFailedChecks_KeepsTheChecksReadWhenTheRateLimitRunsOutOnALaterPageOfRuns(t *testing.T) {
	t.Parallel()
	// Given a failed check on the first page of check runs, and a rate limit that runs out on the second page
	var api *httptest.Server
	api = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") == "" && strings.HasSuffix(r.URL.Path, "/check-runs") {
			w.Header().Set("Link", "<"+api.URL+r.URL.Path+"?page=2>; rel=\"next\"")
			_, _ = io.WriteString(w, `{"check_runs":[{"id":1,"name":"lint","head_sha":"abc","status":"completed",`+
				`"conclusion":"failure","app":{"slug":"other"}}]}`)
			return
		}
		w.Header().Set("X-RateLimit-Remaining", "0")
		http.Error(w, `{"message":"API rate limit exceeded"}`, http.StatusForbidden)
	}))
	t.Cleanup(api.Close)
	client := &github.Client{BaseURL: api.URL, HTTP: api.Client(), Tokens: staticToken("t1")}

	// When reading the failed checks of abc
	failures, err := client.FailedChecks(t.Context(), "acme/widgets", "abc")
	// Then the check of the first page is answered, saying the later runs and the statuses were not read
	if err != nil {
		t.Fatal(err)
	}
	want := github.FailedCheckList{
		Checks:             []github.CheckFailure{{Name: "lint"}},
		RunsUnreadable:     "GitHub's rate limit is spent",
		StatusesUnreadable: "GitHub's rate limit is spent",
	}
	if diff := cmp.Diff(want, failures); diff != "" {
		t.Errorf("failures (-want +got):\n%s", diff)
	}
}

func TestFailedChecks_KeepsTheChecksReadWhenTheCommitStatusesAnswer502(t *testing.T) {
	t.Parallel()
	// Given a failed GitHub Actions check whose log is read, and a GitHub that answers the commit statuses 502
	logs, _ := logServer(t, "--- FAIL: TestFoo (0.01s)\n")
	api := checksGitHub{runs: actionsRun, logs: logs, statusCode: http.StatusBadGateway}.serve(t)
	client := &github.Client{BaseURL: api.URL, HTTP: api.Client(), Tokens: staticToken("t1")}

	// When reading the failed checks of abc
	failures, err := client.FailedChecks(t.Context(), "acme/widgets", "abc")
	// Then the check is answered, and the statuses are said to be unreadable
	if err != nil {
		t.Fatal(err)
	}
	want := github.FailedCheckList{
		Checks: []github.CheckFailure{{
			Name: "test", URL: "https://github.com/acme/widgets/runs/1", Step: "go test", Log: "--- FAIL: TestFoo (0.01s)",
		}},
		StatusesUnreadable: "they could not be read",
	}
	if diff := cmp.Diff(want, failures); diff != "" {
		t.Errorf("failures (-want +got):\n%s", diff)
	}
}

func TestFailedChecks_KeepsTheChecksReadWhenALaterPageOfRunsAnswers502(t *testing.T) {
	t.Parallel()
	// Given a failed check on the first page of check runs, and a GitHub that answers the second page 502
	var api *httptest.Server
	api = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") == "" && strings.HasSuffix(r.URL.Path, "/check-runs") {
			w.Header().Set("Link", "<"+api.URL+r.URL.Path+"?page=2>; rel=\"next\"")
			_, _ = io.WriteString(w, `{"check_runs":[{"id":1,"name":"lint","head_sha":"abc","status":"completed",`+
				`"conclusion":"failure","app":{"slug":"other"}}]}`)
			return
		}
		http.Error(w, "bad gateway", http.StatusBadGateway)
	}))
	t.Cleanup(api.Close)
	client := &github.Client{BaseURL: api.URL, HTTP: api.Client(), Tokens: staticToken("t1")}

	// When reading the failed checks of abc
	failures, err := client.FailedChecks(t.Context(), "acme/widgets", "abc")
	// Then the check of the first page is answered, saying the later runs and the statuses could not be read
	if err != nil {
		t.Fatal(err)
	}
	want := github.FailedCheckList{
		Checks:             []github.CheckFailure{{Name: "lint"}},
		RunsUnreadable:     "they could not be read",
		StatusesUnreadable: "they could not be read",
	}
	if diff := cmp.Diff(want, failures); diff != "" {
		t.Errorf("failures (-want +got):\n%s", diff)
	}
}

// switchedToken is t1 until switched is set, and t2 after.
type switchedToken struct{ switched *atomic.Bool }

func (s switchedToken) Token(context.Context) (string, error) {
	if s.switched.Load() {
		return "t2", nil
	}
	return "t1", nil
}

func TestFailedChecks_ReadsTheLogWhenAnIdentitysTokenChangesAfterTheJobRead(t *testing.T) {
	t.Parallel()
	// Given an identity's failed GitHub Actions check, and a token that changes once its job is read
	logs, _ := logServer(t, "--- FAIL: TestFoo (0.01s)\n")
	var switched atomic.Bool
	mux := http.NewServeMux()
	mux.HandleFunc("POST /graphql", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"data":{"viewer":{"login":"altair"}}}`)
	})
	mux.HandleFunc("GET /repos/acme/widgets/commits/abc/check-runs", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, actionsRun)
	})
	mux.HandleFunc("GET /repos/acme/widgets/commits/abc/status", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"statuses":[]}`)
	})
	mux.HandleFunc("GET /repos/acme/widgets/actions/jobs/1", func(w http.ResponseWriter, _ *http.Request) {
		switched.Store(true)
		_, _ = io.WriteString(w, `{"steps":[{"name":"go test","conclusion":"failure"}]}`)
	})
	mux.HandleFunc("GET /repos/acme/widgets/actions/jobs/1/logs", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, logs.URL+"/signed/job-1.txt?sig=s", http.StatusFound)
	})
	api := httptest.NewServer(mux)
	t.Cleanup(api.Close)
	client := &github.Client{
		BaseURL: api.URL, HTTP: api.Client(), Tokens: switchedToken{switched: &switched}, Identity: "altair",
	}

	// When reading the failed checks of abc
	failures, err := client.FailedChecks(t.Context(), "acme/widgets", "abc")
	// Then the check carries its log, read after the new token's login
	if err != nil {
		t.Fatal(err)
	}
	want := []github.CheckFailure{{
		Name: "test", URL: "https://github.com/acme/widgets/runs/1", Step: "go test", Log: "--- FAIL: TestFoo (0.01s)",
	}}
	if diff := cmp.Diff(want, failures.Checks); diff != "" {
		t.Errorf("failures (-want +got):\n%s", diff)
	}
}

func TestFailedChecks_KeepsTheFirstFailedTestInTheMiddleOfAHugeLog(t *testing.T) {
	t.Parallel()
	// Given a failed GitHub Actions check whose 10 MiB log has a failed test mid-way, and another error near its end
	filler := strings.Repeat(strings.Repeat("o", 99)+"\n", 5<<20/100)
	log := filler + "--- FAIL: TestMiddle (0.01s)\n    foo_test.go:12: want 2\n" + filler + "Error: late\nafter\n"
	logs, _ := logServer(t, log)
	api := checksGitHub{runs: actionsRun, logs: logs}.serve(t)
	client := &github.Client{BaseURL: api.URL, HTTP: api.Client(), Tokens: staticToken("t1")}

	// When reading the failed checks of abc
	failures, err := client.FailedChecks(t.Context(), "acme/widgets", "abc")
	// Then the excerpt holds the failed test's name and message, and counts the left-out lines of the whole log
	if err != nil {
		t.Fatal(err)
	}
	if len(failures.Checks) != 1 {
		t.Fatalf("checks = %d, want 1", len(failures.Checks))
	}
	got := failures.Checks[0]
	if !strings.Contains(got.Log, "--- FAIL: TestMiddle (0.01s)\n    foo_test.go:12: want 2") {
		t.Errorf("log excerpt %q..., want the failed test and its message", got.Log[:min(len(got.Log), 200)])
	}
	fillerLines := 5 << 20 / 100
	excerptLines := strings.Count(got.Log, "\n") + 1
	if got.CutBefore != fillerLines-5 || got.CutBefore+excerptLines+got.CutAfter != 2*fillerLines+4 {
		t.Errorf("cut before %d and after %d around %d lines, want %d before and %d lines in all",
			got.CutBefore, got.CutAfter, excerptLines, fillerLines-5, 2*fillerLines+4)
	}
}

func TestFailedChecks_ExcerptsALargeLogAsExcerptLogDoesTheWholeLog(t *testing.T) {
	t.Parallel()
	many := strings.Join(numbered(1, 20000), "\n") + "\n"
	tests := []struct {
		name string
		log  string
	}{
		{name: "no error line", log: many},
		{name: "Actions' exit code", log: many + "##[error]Process completed with exit code 1.\n" + many},
		{name: "many lines after the error", log: many + "--- FAIL: TestFoo (0.01s)\n    foo_test.go:3: want 1\n" + many},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			// Given a failed GitHub Actions check whose large log is the case's
			logs, _ := logServer(t, tt.log)
			api := checksGitHub{runs: actionsRun, logs: logs}.serve(t)
			client := &github.Client{BaseURL: api.URL, HTTP: api.Client(), Tokens: staticToken("t1")}

			// When reading the failed checks of abc
			failures, err := client.FailedChecks(t.Context(), "acme/widgets", "abc")
			// Then the check's excerpt and cut counts are ExcerptLog's of the whole log
			if err != nil {
				t.Fatal(err)
			}
			got := failures.Checks[0]
			if diff := cmp.Diff(github.ExcerptLog(tt.log), github.LogExcerpt{
				Text: got.Log, CutBefore: got.CutBefore, CutAfter: got.CutAfter,
			}); diff != "" {
				t.Errorf("excerpt (-want +got):\n%s", diff)
			}
		})
	}
}

func TestFailedChecks_CutsAHugeLogLineAfterAWholeMultiByteSeparator(t *testing.T) {
	t.Parallel()
	// Given a failed GitHub Actions check whose log has a line of 1 MiB of words each ended by a no-break space
	line := strings.Repeat("secretword\u00a0", 1<<20/12)
	logs, _ := logServer(t, line+"\n")
	api := checksGitHub{runs: actionsRun, logs: logs}.serve(t)
	client := &github.Client{BaseURL: api.URL, HTTP: api.Client(), Tokens: staticToken("t1")}

	// When reading the failed checks of abc
	failures, err := client.FailedChecks(t.Context(), "acme/widgets", "abc")
	// Then the kept part ends with the whole no-break space after a whole word
	if err != nil {
		t.Fatal(err)
	}
	got := failures.Checks[0].Log
	cut := strings.Index(got, "… (")
	if cut < 0 {
		t.Fatalf("log excerpt %q has no cut", got[:min(len(got), 200)])
	}
	if kept := got[:cut]; !strings.HasSuffix(kept, "secretword\u00a0") {
		t.Errorf("kept part ends %q, want it to end after a whole word and its no-break space", kept[max(0, len(kept)-30):])
	}
}

func TestFailedChecks_CutsAHugeLogLineWithoutKeepingPartOfAWordCutThrough(t *testing.T) {
	t.Parallel()
	// Given a failed GitHub Actions check whose log, with no error line, has a line of 1 MiB of words
	line := strings.Repeat("secretword ", 1<<20/11)
	logs, _ := logServer(t, line+"\nnext\n")
	api := checksGitHub{runs: actionsRun, logs: logs}.serve(t)
	client := &github.Client{BaseURL: api.URL, HTTP: api.Client(), Tokens: staticToken("t1")}

	// When reading the failed checks of abc
	failures, err := client.FailedChecks(t.Context(), "acme/widgets", "abc")
	// Then the line keeps only whole words before its cut, says how many bytes were cut, and the next line follows
	if err != nil {
		t.Fatal(err)
	}
	got := failures.Checks[0].Log
	cut := strings.Index(got, "… (")
	if cut < 0 {
		t.Fatalf("log excerpt %q has no cut", got[:min(len(got), 200)])
	}
	if kept := got[:cut]; !strings.HasSuffix(kept, "secretword ") {
		t.Errorf("kept part ends %q, want it to end after a whole word", kept[max(0, len(kept)-30):])
	}
	if !strings.HasSuffix(got, " bytes of the line cut)\nnext") {
		t.Errorf("log excerpt ends %q, want the line's cut and then the next line", got[max(0, len(got)-60):])
	}
}
