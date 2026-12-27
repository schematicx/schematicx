package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/httpapi"
	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/ticket"
	"github.com/schematicx/schematicx/internal/usage"
	"github.com/schematicx/schematicx/internal/workitem"
)

// Recreates UsageTest of the old engine at 723c29a5, with run tokens stored where it read transcripts.

// usageResponse mirrors the answer of GET /api/usage.
type usageResponse struct {
	Factories    []usageFactoryWire `json:"factories"`
	PullRequests []usagePRWire      `json:"pullRequests"`
}

type usageFactoryWire struct {
	Key      string   `json:"key"`
	Name     string   `json:"name"`
	Letter   string   `json:"letter"`
	Stations []string `json:"stations"`
}

type usagePRWire struct {
	Repo         string           `json:"repo"`
	Number       int              `json:"number"`
	Ref          *string          `json:"ref"`
	Title        string           `json:"title"`
	Factory      *string          `json:"factory"`
	MergedAt     string           `json:"mergedAt"`
	ChangedLines int              `json:"changedLines"`
	Tokens       map[string]int64 `json:"tokens"`
}

var usageSettings = httpapi.WorkItems{
	Repos: []string{"acme/widgets", "acme/gadgets"},
	Definition: definition.Fixed(factory.Definition{Factories: []factory.Factory{
		{Key: "zeta", Name: "Zeta", Letter: "Z", Stations: []factory.Station{
			{Name: "only", StartsOn: factory.StartsOn{Manual: true}, Next: factory.Next{Station: run.End}},
		}},
		{Key: "gizmo", Name: "Gizmo", Letter: "G", Stations: []factory.Station{
			{Name: "review", Next: factory.Next{Outcomes: map[string]string{"changes": "build", "approved": run.End}}},
			{Name: "build", StartsOn: factory.StartsOn{Label: "ready"}, Next: factory.Next{Station: "review"}},
		}},
	}}),
	GitHub: func() httpapi.GitHubStatus { return httpapi.GitHubStatus{OK: true} },
}

func getUsage(t *testing.T, f fixture, query url.Values) usageResponse {
	t.Helper()
	status, body := getAuthed(t, f, "/api/usage?"+query.Encode())
	if status != http.StatusOK {
		t.Fatalf("GET /api/usage?%s = %d %s, want 200", query.Encode(), status, body)
	}
	dec := json.NewDecoder(strings.NewReader(body))
	dec.DisallowUnknownFields()
	var got usageResponse
	if err := dec.Decode(&got); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	return got
}

func numbersOf(prs []usagePRWire) []int {
	numbers := []int{}
	for _, pr := range prs {
		numbers = append(numbers, pr.Number)
	}
	return numbers
}

func gitRun(t *testing.T, env []string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Env = append(os.Environ(), env...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// squashMergedRemote is a clone whose origin's main holds a base commit and the squash commit of PR #12, "Add the
// thing (#12)", committed at 2026-12-06T22:00:00Z, which changes two lines of App.kt and adds a lockfile.
func squashMergedRemote(t *testing.T) (clone string) {
	t.Helper()
	origin, work, clone := t.TempDir(), t.TempDir(), t.TempDir()
	identity := []string{
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com", "GIT_COMMITTER_NAME=test",
		"GIT_COMMITTER_EMAIL=test@example.com", "GIT_COMMITTER_DATE=2026-12-06T22:00:00Z",
	}
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(work, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	gitRun(t, nil, "-C", origin, "init", "--quiet", "--bare", "--initial-branch=main")
	gitRun(t, nil, "-C", work, "init", "--quiet", "--initial-branch=main")
	write("App.kt", "fun a() = 1\nfun b() = 2\nfun c() = 3\n")
	gitRun(t, nil, "-C", work, "add", "-A")
	gitRun(t, identity, "-C", work, "commit", "--quiet", "-m", "Base")
	write("App.kt", "fun a() = 10\nfun b() = 2\nfun c() = 3\nfun d() = 4\n")
	write("package-lock.json", "{\"lock\": true}\n")
	gitRun(t, nil, "-C", work, "add", "-A")
	gitRun(t, identity, "-C", work, "commit", "--quiet", "-m", "Add the thing (#12)")
	gitRun(t, nil, "-C", work, "push", "--quiet", origin, "main")
	gitRun(t, nil, "clone", "--quiet", origin, clone)
	return clone
}

// insertBuiltAndReviewed stores G-1 of gizmo on acme/widgets with PR #12: a failed build run that used 10 input and
// 2 output tokens, its retry that used 100 input and 1,000 cache read tokens, then a review run that used 1 input,
// 400 cache creation and 1 output token.
func insertBuiltAndReviewed(t *testing.T, f fixture) {
	t.Helper()
	at := start.Add(-time.Hour)
	insertWorkItem(t, f.store, workitem.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: 3, Author: "octocat", CreatedAt: at,
		}, ticket.InProgress),
		Title: "Work item 3", Body: "Do it.",
		Station: "build", CreatedAt: at,
	})
	startRun := func(text string, tokens run.Usage) int64 {
		runID, _, err := f.store.StartRun(t.Context(), "G", 1, at,
			entry(t, run.KindMessage, run.MessageData{Text: text}, at))
		if err != nil {
			t.Fatalf("start run: %v", err)
		}
		if err := f.store.SetRunTokens(t.Context(), runID, tokens); err != nil {
			t.Fatalf("set tokens: %v", err)
		}
		return runID
	}
	failed := startRun("Building.", run.Usage{InputTokens: 10, OutputTokens: 2})
	if _, err := f.store.EndRun(t.Context(), failed, run.Failed, "boom", at); err != nil {
		t.Fatalf("end run: %v", err)
	}
	if _, err := f.store.QueueRun(t.Context(), "G", 1, run.Failed, at); err != nil {
		t.Fatalf("queue retry: %v", err)
	}
	retry := startRun("Building again.", run.Usage{InputTokens: 100, CacheReadTokens: 1_000})
	if err := f.store.SetPullRequest(t.Context(), retry, 12, "https://github.com/acme/widgets/pull/12"); err != nil {
		t.Fatalf("set PR: %v", err)
	}
	built := run.Finish{Summary: "Built.", Short: "built it", Outcome: "built", Next: "review"}
	done := entry(t, run.KindDone, run.EndData{At: at.Format(time.RFC3339), Text: built.Short}, at)
	if _, _, _, err := f.store.FinishRunAndMove(t.Context(), retry, done, built, run.Arrival{Station: built.Next}, at); err != nil {
		t.Fatalf("finish build: %v", err)
	}
	review := startRun("Reviewing.", run.Usage{InputTokens: 1, CacheCreationTokens: 400, OutputTokens: 1})
	if _, err := f.store.EndRun(t.Context(), review, run.Done, "", at); err != nil {
		t.Fatalf("end review: %v", err)
	}
}

func recordSize(t *testing.T, f fixture, repo string, number int, mergedAt time.Time) {
	t.Helper()
	if err := f.store.RecordPullRequestSize(t.Context(), usage.PullRequestSize{
		Repo: repo, Number: number, MergeCommit: "abc123", Title: "Change", MergedAt: mergedAt, ChangedLines: 1,
	}); err != nil {
		t.Fatalf("record size: %v", err)
	}
}

func TestUsage_ListsAMeasuredPRWithItsChangedLinesAndWeightedTokensPerStation(t *testing.T) {
	t.Parallel()

	// Given G-1 of gizmo with a failed build, its retry and a review, whose PR #12 is squash-merged on origin's main
	// and measured there
	f := newServerWith(t, usageSettings)
	insertBuiltAndReviewed(t, f)
	f.runner.Repos = []config.Repo{{Path: squashMergedRemote(t), GitHub: "acme/widgets"}}
	if err := f.runner.MeasurePullRequest(t.Context(), "acme/widgets", 12); err != nil {
		t.Fatalf("measure #12: %v", err)
	}

	// When getting the usage
	got := getUsage(t, f, nil)

	// Then #12 carries G-1, its title without the number, its merge time, its two lines of code with the lockfile left
	// out, and the weighted sums of build's two runs and review's run
	ref, factoryKey := "G-1", "gizmo"
	want := []usagePRWire{{
		Repo: "acme/widgets", Number: 12, Ref: &ref, Title: "Add the thing", Factory: &factoryKey,
		MergedAt: "2026-12-06T22:00:00Z", ChangedLines: 2, Tokens: map[string]int64{"build": 220, "review": 506},
	}}
	if diff := cmp.Diff(want, got.PullRequests); diff != "" {
		t.Errorf("pull requests (-want +got):\n%s", diff)
	}
}

func TestUsage_ListsAPRWithoutAWorkItemWithNullRefAndFactoryAndNoTokens(t *testing.T) {
	t.Parallel()

	// Given a stored size of acme/widgets#12, which no work item has
	f := newServerWith(t, usageSettings)
	recordSize(t, f, "acme/widgets", 12, start)

	// When getting the usage
	status, body := getAuthed(t, f, "/api/usage")

	// Then #12 is listed with ref and factory null and tokens empty
	if status != http.StatusOK {
		t.Fatalf("GET /api/usage = %d %s, want 200", status, body)
	}
	var got struct {
		PullRequests []map[string]any `json:"pullRequests"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	want := []map[string]any{{
		"repo": "acme/widgets", "number": 12.0, "ref": nil, "title": "Change", "factory": nil,
		"mergedAt": "2026-12-16T09:00:00Z", "changedLines": 1.0, "tokens": map[string]any{},
	}}
	if diff := cmp.Diff(want, got.PullRequests); diff != "" {
		t.Errorf("pull requests (-want +got):\n%s", diff)
	}
}

func TestUsage_ListsThePRsMergedFromFromUpToButNotAtTo(t *testing.T) {
	t.Parallel()

	// Given PRs #1, #2 and #3 merged at 21:00, 22:00 and 23:00 UTC
	f := newServerWith(t, usageSettings)
	day := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	for i, hour := range []int{21, 22, 23} {
		recordSize(t, f, "acme/widgets", i+1, day.Add(time.Duration(hour)*time.Hour))
	}

	// When getting the usage from 22:00 UTC, written an hour east of UTC, to 23:00 UTC
	got := getUsage(t, f, url.Values{"from": {"2026-12-06T23:00:00+01:00"}, "to": {"2026-12-06T23:00:00Z"}})

	// Then only #2 is listed
	if diff := cmp.Diff([]int{2}, numbersOf(got.PullRequests)); diff != "" {
		t.Errorf("numbers (-want +got):\n%s", diff)
	}
}

func TestUsage_ListsNoneWhenFromEqualsTo(t *testing.T) {
	t.Parallel()

	// Given PR #1 merged at 22:00 UTC
	f := newServerWith(t, usageSettings)
	recordSize(t, f, "acme/widgets", 1, time.Date(2026, 12, 6, 22, 0, 0, 0, time.UTC))

	// When getting the usage from and to 22:00 UTC
	got := getUsage(t, f, url.Values{"from": {"2026-12-06T22:00:00Z"}, "to": {"2026-12-06T22:00:00Z"}})

	// Then none is listed
	if len(got.PullRequests) != 0 {
		t.Errorf("pull requests = %+v, want none", got.PullRequests)
	}
}

func TestUsage_ListsNoneWhenFromEqualsToAtTheZeroTime(t *testing.T) {
	t.Parallel()

	// Given PR #1 merged at 22:00 UTC
	f := newServerWith(t, usageSettings)
	recordSize(t, f, "acme/widgets", 1, time.Date(2026, 12, 6, 22, 0, 0, 0, time.UTC))

	// When getting the usage from and to 0001-01-01T00:00:00Z
	got := getUsage(t, f, url.Values{"from": {"0001-01-01T00:00:00Z"}, "to": {"0001-01-01T00:00:00Z"}})

	// Then none is listed
	if len(got.PullRequests) != 0 {
		t.Errorf("pull requests = %+v, want none", got.PullRequests)
	}
}

func TestUsage_ListsOnlyThePRsOfTheConfiguredReposInAnyLetterCase(t *testing.T) {
	t.Parallel()

	// Given PRs of ACME/Widgets, acme/gadgets and acme/other, merged in that order, the last not in the config
	f := newServerWith(t, usageSettings)
	recordSize(t, f, "ACME/Widgets", 1, start)
	recordSize(t, f, "acme/gadgets", 2, start.Add(time.Minute))
	recordSize(t, f, "acme/other", 3, start.Add(2*time.Minute))

	// When getting the usage
	got := getUsage(t, f, nil)

	// Then the PRs of the configured repos are listed by merge time
	if diff := cmp.Diff([]int{1, 2}, numbersOf(got.PullRequests)); diff != "" {
		t.Errorf("numbers (-want +got):\n%s", diff)
	}
}

func TestUsage_ListsTheFactoriesByKeyWithTheirStationsInRouteOrder(t *testing.T) {
	t.Parallel()

	// Given zeta and gizmo, gizmo's review listed before build, which starts and leads to review
	f := newServerWith(t, usageSettings)

	// When getting the usage
	got := getUsage(t, f, nil)

	// Then gizmo comes before zeta, with build before review
	want := []usageFactoryWire{
		{Key: "gizmo", Name: "Gizmo", Letter: "G", Stations: []string{"build", "review"}},
		{Key: "zeta", Name: "Zeta", Letter: "Z", Stations: []string{"only"}},
	}
	if diff := cmp.Diff(want, got.Factories); diff != "" {
		t.Errorf("factories (-want +got):\n%s", diff)
	}
}

func TestUsage_AnswersABadRangeWith400(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		query string
		want  string
	}{
		{name: "from not a time", query: "from=yesterday", want: "from is not an RFC 3339 time"},
		{name: "to not a time", query: "to=x", want: "to is not an RFC 3339 time"},
		{name: "from empty", query: "from=", want: "from is not an RFC 3339 time"},
		{
			name:  "from after to",
			query: "from=2026-12-06T22:00:01Z&to=2026-12-06T22:00:00Z",
			want:  "from is after to",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Given a session
			f := newServerWith(t, usageSettings)

			// When getting the usage with the query
			status, body := getAuthed(t, f, "/api/usage?"+tc.query)

			// Then it answers 400 with the error
			var got map[string]string
			if err := json.Unmarshal([]byte(body), &got); err != nil {
				t.Fatalf("decode %q: %v", body, err)
			}
			if status != http.StatusBadRequest || got["error"] != tc.want {
				t.Errorf("GET /api/usage?%s = %d %q, want 400 %q", tc.query, status, got["error"], tc.want)
			}
		})
	}
}
