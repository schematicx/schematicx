package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
)

// issueGitHub answers GET of acme/widgets#7 with its current title and body, or with 500 when failing.
type issueGitHub struct {
	mu      sync.Mutex
	title   string
	body    string
	failing bool
	asked   int
	// onAsk, when set, runs while a request is being answered.
	onAsk func()
}

func (g *issueGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.asked++
	if g.onAsk != nil {
		g.onAsk()
	}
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
	fakeClaudeScript(t, f.runner, "exit 1")
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("first RunOnce: %v", err)
	}
	between()
	fakeClaude(t, f.runner, "")
	if err := f.runner.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("second RunOnce: %v", err)
	}
}

// latestIssueText is the title and body of the issue entry of G-1's latest run.
func latestIssueText(t *testing.T, f fixture) factory.IssueData {
	t.Helper()
	d := detail(t, f.store)
	for _, e := range d.Entries {
		if e.Kind != factory.KindIssue {
			continue
		}
		var data factory.IssueData
		if err := json.Unmarshal(e.Data, &data); err != nil {
			t.Fatalf("issue entry %s: %v", e.Data, err)
		}
		return factory.IssueData{Title: data.Title, Body: data.Body}
	}
	t.Fatalf("latest run %+v has no issue entry", d.Run)
	return factory.IssueData{}
}

func TestRetry_GivesTheNextRunTheIssueBodyAsGitHubNowHasIt(t *testing.T) {
	t.Parallel()

	// Given G-1 whose first run failed, and whose issue on GitHub was then edited to a new title and body
	f := newFixtureWithBody(t, "", "The save button has no label.")
	gh := &issueGitHub{title: "Label the button", body: "The save button has no label."}
	f.runner.Tickets = github.IssueTracker{Client: githubClient(t, gh)}

	// When G-1 is retried and the runner runs once more
	failFirstRunThenRetry(t, f, func() { gh.edit("Label the save button", "Use the label Save, as decided.") })

	// Then the second run's issue entry carries the new title and body
	want := factory.IssueData{Title: "Label the save button", Body: "Use the label Save, as decided."}
	if diff := cmp.Diff(want, latestIssueText(t, f)); diff != "" {
		t.Errorf("second run's issue (-want +got):\n%s", diff)
	}
}

func TestRetry_KeepsTheStoredBodyAndStartsWhenGitHubFails(t *testing.T) {
	t.Parallel()

	// Given G-1 whose first run failed, and a GitHub answering 500
	f := newFixtureWithBody(t, "", "The save button has no label.")
	f.runner.Tickets = github.IssueTracker{Client: githubClient(t, &issueGitHub{failing: true})}

	// When G-1 is retried and the runner runs once more
	failFirstRunThenRetry(t, f, func() {})

	// Then the second run started and its issue entry carries the text stored at pickup
	if d := detail(t, f.store); d.Run == nil || d.Run.Status != factory.RunDone {
		t.Fatalf("second run = %+v, want done", d.Run)
	}
	want := factory.IssueData{Title: "Label the button", Body: "The save button has no label."}
	if diff := cmp.Diff(want, latestIssueText(t, f)); diff != "" {
		t.Errorf("second run's issue (-want +got):\n%s", diff)
	}
}

func TestRetry_LeavesNoRunToStartWhileGitHubIsAsked(t *testing.T) {
	t.Parallel()

	// Given G-1 whose first run failed, and a GitHub that notes the waiting work items while it answers
	f := newFixtureWithBody(t, "", "The save button has no label.")
	waiting := -1
	gh := &issueGitHub{title: "Label the save button", body: "Use the label Save, as decided."}
	gh.onAsk = func() {
		items, err := f.store.ListWaitingWorkItems(context.Background())
		if err != nil {
			t.Errorf("ListWaitingWorkItems: %v", err)
		}
		waiting = len(items)
	}
	f.runner.Tickets = github.IssueTracker{Client: githubClient(t, gh)}
	fakeClaudeScript(t, f.runner, "exit 1")
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// When G-1 is retried
	if err := f.runner.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}

	// Then no work item was waiting to start while GitHub was asked, so no run could start from the old text
	if waiting != 0 {
		t.Errorf("waiting work items while GitHub was asked = %d, want 0", waiting)
	}
}

// heldIssueGitHub answers acme/widgets#7 with the title and body it has when asked; it holds its first answer until
// release is closed, after saying on asked that the request came in.
type heldIssueGitHub struct {
	mu      sync.Mutex
	body    string
	served  int
	asked   chan struct{}
	release chan struct{}
}

func (g *heldIssueGitHub) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	g.mu.Lock()
	first := g.served == 0
	g.served++
	body := g.body
	g.mu.Unlock()
	if first {
		close(g.asked)
		<-g.release
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"number": 7, "title": "Label the button", "body": body, "state": "open"})
}

func (g *heldIssueGitHub) edit(body string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.body = body
}

func TestRetry_RefusesAnOverlappingRetryWhoseFailedRunWasRetriedMeanwhile(t *testing.T) {
	t.Parallel()

	// Given G-1 whose first run failed, a first Retry whose GitHub answer with the first edit is held back, and a
	// second Retry with a later edit whose run then failed too
	f := newFixtureWithBody(t, "", "The save button has no label.")
	gh := &heldIssueGitHub{body: "First edit.", asked: make(chan struct{}), release: make(chan struct{})}
	f.runner.Tickets = github.IssueTracker{Client: githubClient(t, gh)}
	fakeClaudeScript(t, f.runner, "exit 1")
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("first RunOnce: %v", err)
	}
	firstRetry := make(chan error, 1)
	go func() { firstRetry <- f.runner.Retry(context.Background(), "G", 1, "", nil) }()
	<-gh.asked
	gh.edit("Second edit.")
	if err := f.runner.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("second Retry: %v", err)
	}
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("second RunOnce: %v", err)
	}

	// When the first Retry's GitHub answer arrives
	close(gh.release)
	err := <-firstRetry

	// Then the first Retry answers ErrNotRetryable and the work item keeps the later edit
	if !errors.Is(err, engine.ErrNotRetryable) {
		t.Errorf("first Retry = %v, want ErrNotRetryable", err)
	}
	w, err := f.store.WorkItem(t.Context(), "G", 1)
	if err != nil {
		t.Fatal(err)
	}
	if w.Body != "Second edit." {
		t.Errorf("body = %q, want %q", w.Body, "Second edit.")
	}
}

func TestRetry_AsksGitHubNothingWhenTheWorkItemIsNotRetryable(t *testing.T) {
	t.Parallel()

	// Given G-1 whose run ended done, and a GitHub that counts its requests from then on
	f := newFixture(t, "")
	gh := &issueGitHub{title: "Label the button"}
	f.runner.Tickets = github.IssueTracker{Client: githubClient(t, gh)}
	fakeClaude(t, f.runner, "")
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	gh.mu.Lock()
	gh.asked = 0
	gh.mu.Unlock()

	// When retrying G-1
	err := f.runner.Retry(t.Context(), "G", 1, "", nil)

	// Then it answers ErrNotRetryable without a request to GitHub
	if !errors.Is(err, engine.ErrNotRetryable) {
		t.Errorf("Retry = %v, want ErrNotRetryable", err)
	}
	gh.mu.Lock()
	defer gh.mu.Unlock()
	if gh.asked != 0 {
		t.Errorf("GitHub was asked %d times, want 0", gh.asked)
	}
}

// latestEvents is the event names of G-1's latest run's event entries, each with the kind of the entry before it.
func latestEvents(t *testing.T, f fixture) []string {
	t.Helper()
	d := detail(t, f.store)
	var events []string
	for i, e := range d.Entries {
		if e.Kind != factory.KindEvent {
			continue
		}
		var data factory.EventData
		if err := json.Unmarshal(e.Data, &data); err != nil {
			t.Fatalf("event entry %s: %v", e.Data, err)
		}
		before := "none"
		if i > 0 {
			before = string(d.Entries[i-1].Kind)
		}
		events = append(events, before+" -> "+data.Event)
	}
	return events
}

func TestRetry_OpensTheNextRunWithIssueUpdatedAfterItsIssueWhenGitHubChangedTheBody(t *testing.T) {
	t.Parallel()

	// Given G-1 whose first run failed, and whose issue body on GitHub was then edited
	f := newFixtureWithBody(t, "", "The save button has no label.")
	gh := &issueGitHub{title: "Label the button", body: "The save button has no label."}
	f.runner.Tickets = github.IssueTracker{Client: githubClient(t, gh)}

	// When G-1 is retried and the runner runs once more
	failFirstRunThenRetry(t, f, func() { gh.edit("Label the button", "Use the label Save, as decided.") })

	// Then the second run's first entries are its issue, then an issue_updated event
	d := detail(t, f.store)
	if len(d.Entries) < 2 || d.Entries[0].Kind != factory.KindIssue {
		t.Fatalf("second run's entries = %+v, want the issue first", d.Entries)
	}
	if diff := cmp.Diff([]string{"issue -> issue_updated"}, latestEvents(t, f)); diff != "" {
		t.Errorf("second run's events (-want +got):\n%s", diff)
	}
}

func TestRetry_AddsNoIssueUpdatedEventWhenTheIssueIsUnchanged(t *testing.T) {
	t.Parallel()

	// Given G-1 whose first run failed, and whose issue on GitHub has the text stored at pickup
	f := newFixtureWithBody(t, "", "The save button has no label.")
	f.runner.Tickets = github.IssueTracker{Client: githubClient(t, &issueGitHub{title: "Label the button", body: "The save button has no label."})}

	// When G-1 is retried and the runner runs once more
	failFirstRunThenRetry(t, f, func() {})

	// Then the second run has no event entry
	if events := latestEvents(t, f); len(events) != 0 {
		t.Errorf("second run's events = %v, want none", events)
	}
}

func TestRetry_AddsNoIssueUpdatedEventWhenGitHubFails(t *testing.T) {
	t.Parallel()

	// Given G-1 whose first run failed, and a GitHub answering 500
	f := newFixtureWithBody(t, "", "The save button has no label.")
	f.runner.Tickets = github.IssueTracker{Client: githubClient(t, &issueGitHub{failing: true})}

	// When G-1 is retried and the runner runs once more
	failFirstRunThenRetry(t, f, func() {})

	// Then the second run has no event entry
	if events := latestEvents(t, f); len(events) != 0 {
		t.Errorf("second run's events = %v, want none", events)
	}
}
