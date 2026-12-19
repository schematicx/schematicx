package run_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/run"
)

// issueGitHub answers GET of acme/widgets#7 with its current title and body, or with 500 when failing.
type issueGitHub struct {
	mu      sync.Mutex
	title   string
	body    string
	failing bool
	asked   int
}

func (g *issueGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.asked++
	if g.failing || r.Method != http.MethodGet || r.URL.Path != "/repos/acme/widgets/issues/7" {
		http.Error(w, "boom", http.StatusInternalServerError)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"number": 7, "title": g.title, "body": g.body, "state": "open"})
}

func (g *issueGitHub) edit(title, body string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.title, g.body = title, body
}

// failFirstRunThenRetry runs G-1 once with a claude that fails, calls between, retries G-1 and runs it once more with a
// claude that finishes.
func failFirstRunThenRetry(t *testing.T, f fixture, between func()) {
	t.Helper()
	fakeClaudeScript(t, "exit 1")
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("first RunOnce: %v", err)
	}
	between()
	fakeClaude(t, "")
	if err := f.runner.Retry(t.Context(), "G", 1); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("second RunOnce: %v", err)
	}
}

// latestIssueText is the title and body of the issue entry of G-1's latest run.
func latestIssueText(t *testing.T, f fixture) run.IssueData {
	t.Helper()
	d := detail(t, f.store)
	for _, e := range d.Entries {
		if e.Kind != run.KindIssue {
			continue
		}
		var data run.IssueData
		if err := json.Unmarshal(e.Data, &data); err != nil {
			t.Fatalf("issue entry %s: %v", e.Data, err)
		}
		return run.IssueData{Title: data.Title, Body: data.Body}
	}
	t.Fatalf("latest run %+v has no issue entry", d.Run)
	return run.IssueData{}
}

func TestRetry_GivesTheNextRunTheIssueBodyAsGitHubNowHasIt(t *testing.T) {
	// Given G-1 whose first run failed, and whose issue on GitHub was then edited to a new title and body
	f := newFixtureWithBody(t, "", "The save button has no label.")
	gh := &issueGitHub{title: "Label the button", body: "The save button has no label."}
	f.runner.IssueReader = githubClient(t, gh)

	// When G-1 is retried and the runner runs once more
	failFirstRunThenRetry(t, f, func() { gh.edit("Label the save button", "Use the label Save, as decided.") })

	// Then the second run's issue entry carries the new title and body
	want := run.IssueData{Title: "Label the save button", Body: "Use the label Save, as decided."}
	if diff := cmp.Diff(want, latestIssueText(t, f)); diff != "" {
		t.Errorf("second run's issue (-want +got):\n%s", diff)
	}
}

func TestRetry_KeepsTheStoredBodyAndStartsWhenGitHubFails(t *testing.T) {
	// Given G-1 whose first run failed, and a GitHub answering 500
	f := newFixtureWithBody(t, "", "The save button has no label.")
	f.runner.IssueReader = githubClient(t, &issueGitHub{failing: true})

	// When G-1 is retried and the runner runs once more
	failFirstRunThenRetry(t, f, func() {})

	// Then the second run started and its issue entry carries the text stored at pickup
	if d := detail(t, f.store); d.Run == nil || d.Run.Status != run.Done {
		t.Fatalf("second run = %+v, want done", d.Run)
	}
	want := run.IssueData{Title: "Label the button", Body: "The save button has no label."}
	if diff := cmp.Diff(want, latestIssueText(t, f)); diff != "" {
		t.Errorf("second run's issue (-want +got):\n%s", diff)
	}
}

func TestRetry_AsksGitHubNothingWhenTheWorkItemIsNotRetryable(t *testing.T) {
	// Given G-1 whose run ended done, and a GitHub that counts its requests
	f := newFixture(t, "")
	gh := &issueGitHub{title: "Label the button"}
	f.runner.IssueReader = githubClient(t, gh)
	fakeClaude(t, "")
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// When retrying G-1
	err := f.runner.Retry(t.Context(), "G", 1)

	// Then it answers ErrNotRetryable without a request to GitHub
	if !errors.Is(err, run.ErrNotRetryable) {
		t.Errorf("Retry = %v, want ErrNotRetryable", err)
	}
	gh.mu.Lock()
	defer gh.mu.Unlock()
	if gh.asked != 0 {
		t.Errorf("GitHub was asked %d times, want 0", gh.asked)
	}
}
