package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
)

// endGitHub is a fake GitHub for acme/widgets with PR #5 as pull (404 when nil) and issue #7 in issueState.
type endGitHub struct {
	pull       map[string]any
	issueState string
}

func (g endGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/repos/acme/widgets/pulls/5":
		if g.pull != nil {
			_ = json.NewEncoder(w).Encode(g.pull)
			return
		}
	case "/repos/acme/widgets/issues/7":
		_ = json.NewEncoder(w).Encode(map[string]any{"number": 7, "title": "Label the button", "state": g.issueState})
		return
	}
	http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
}

// endFixture is a fixture whose G-1 has failed its first run, with gh as its engine's GitHub for PRs and issues.
func endFixture(t *testing.T, gh endGitHub) fixture {
	t.Helper()
	f := newFixture(t, "")
	server := httptest.NewServer(gh)
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t")}
	f.engine.Pulls, f.engine.Tickets = client, github.IssueTracker{Client: client}
	fakeClaudeScript(t, f.engine, "exit 1")
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	return f
}

func TestEndWorkItem_RefusesNamingBothChecksWhenThePRAndTheIssueAreOpen(t *testing.T) {
	t.Parallel()

	// Given G-1 whose run failed, with its PR #5 open and its issue #7 open
	f := endFixture(t, endGitHub{pull: ghPull(5, "open", false), issueState: "open"})
	setPR(t, f, 5)

	// When ending G-1
	_, err := f.engine.EndWorkItem(t.Context(), "G", 1, "Ended via My laptop.", nil)

	// Then it is refused naming both checks, and G-1 stays at implement with its failed run as its latest
	var notEndable *engine.NotEndableError
	if !errors.As(err, &notEndable) || notEndable.Why != "PR #5 is open and issue #7 is open" {
		t.Fatalf("err = %v, want a NotEndableError saying PR #5 is open and issue #7 is open", err)
	}
	want := []visit{{Station: "implement", Number: 1, Status: factory.RunFailed}}
	if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
}

func TestEndWorkItem_EndsAWorkItemWhosePRIsMerged(t *testing.T) {
	t.Parallel()

	// Given G-1 whose run failed, with its PR #5 merged and its issue #7 still open
	f := endFixture(t, endGitHub{pull: ghPull(5, "closed", true), issueState: "open"})
	setPR(t, f, 5)

	// When ending G-1
	grounds, err := f.engine.EndWorkItem(t.Context(), "G", 1, "Ended via My laptop.", nil)
	if err != nil {
		t.Fatalf("EndWorkItem: %v", err)
	}

	// Then G-1 is at end, on the grounds that its PR is merged
	if grounds != "PR #5 is merged" {
		t.Errorf("grounds = %q, want PR #5 is merged", grounds)
	}
	assertDoneAtEnd(t, f)
}

func TestEndWorkItem_EndsAWorkItemWithoutAPRWhoseIssueIsClosed(t *testing.T) {
	t.Parallel()

	// Given G-1 whose run failed, with no PR and its issue #7 closed
	f := endFixture(t, endGitHub{issueState: "closed"})

	// When ending G-1
	grounds, err := f.engine.EndWorkItem(t.Context(), "G", 1, "Ended via My laptop.", nil)
	if err != nil {
		t.Fatalf("EndWorkItem: %v", err)
	}

	// Then G-1 is at end, on the grounds that its issue is closed
	if grounds != "issue #7 is closed" {
		t.Errorf("grounds = %q, want issue #7 is closed", grounds)
	}
	assertDoneAtEnd(t, f)
}

func TestEndWorkItem_PublishesTheDoneEntryAndTheDoneStatus(t *testing.T) {
	t.Parallel()

	// Given G-1 whose run failed and whose issue #7 is closed, and a subscriber to G-1
	f := endFixture(t, endGitHub{issueState: "closed"})
	f.engine.Events = &engine.Events{}
	events, unsubscribe := f.engine.Events.Subscribe("G-1")
	defer unsubscribe()

	// When ending G-1
	if _, err := f.engine.EndWorkItem(t.Context(), "G", 1, "Ended via My laptop.", nil); err != nil {
		t.Fatalf("EndWorkItem: %v", err)
	}

	// Then the subscriber got the done entry, then the done status
	var got []string
	for len(got) < 2 {
		select {
		case e := <-events:
			if e.Entry != nil {
				got = append(got, "entry "+e.Entry.Kind)
			} else {
				got = append(got, "status "+string(e.Status))
			}
		default:
			t.Fatalf("published %v, want the done entry and the done status", got)
		}
	}
	if diff := cmp.Diff([]string{"entry " + factory.KindDone, "status " + string(factory.RunDone)}, got); diff != "" {
		t.Errorf("published (-want +got):\n%s", diff)
	}
}

func TestEndWorkItem_RefusesWhileARunIsRunningNamingIt(t *testing.T) {
	t.Parallel()

	// Given G-1 with a running run of implement 1, and its issue #7 closed
	f := newFixture(t, "")
	server := httptest.NewServer(endGitHub{issueState: "closed"})
	t.Cleanup(server.Close)
	f.engine.Tickets = github.IssueTracker{Client: &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t")}}
	issue, err := factory.NewEntry(factory.KindIssue, factory.IssueData{Title: "Label the button"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.store.StartRun(t.Context(), "G", 1, now, issue); err != nil {
		t.Fatalf("start run: %v", err)
	}

	// When ending G-1
	_, err = f.engine.EndWorkItem(t.Context(), "G", 1, "Ended via My laptop.", nil)

	// Then it is refused naming the running run, which goes on
	var live *engine.LiveRunError
	if !errors.As(err, &live) || live.Station != "implement" || live.Number != 1 || live.Status != factory.RunRunning {
		t.Fatalf("err = %v, want a LiveRunError naming implement 1 running", err)
	}
	want := []visit{{Station: "implement", Number: 1, Status: factory.RunRunning}}
	if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
}

func TestRunOnce_StartsNoRunOfAWorkItemEndedAfterItWasListed(t *testing.T) {
	t.Parallel()

	// Given G-1 without a run, a store that ends G-1 right after first listing it as waiting, and a claude that leaves
	// a mark
	listed := false
	f := newFaultFixture(t, func(fs *faultStore) {
		fs.listWaitingWorkItems = func(ctx context.Context) ([]factory.WorkItem, error) {
			items, err := fs.Store.ListWaitingWorkItems(ctx)
			if err != nil || listed {
				return items, err
			}
			listed = true
			done, err := factory.NewEntry(factory.KindDone, factory.MessageData{Text: "Ended."}, now)
			if err != nil {
				return nil, err
			}
			if _, _, _, err := fs.EndWorkItem(ctx, "G", 1, done, factory.Finish{}, now, nil); err != nil {
				return nil, err
			}
			return items, nil
		}
	})
	mark := filepath.Join(t.TempDir(), "called")
	fakeClaude(t, f.engine, "touch '"+mark+"'")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then G-1 has only the done run of its end, and claude was never called
	want := []visit{{Station: "implement", Number: 1, Status: factory.RunDone}}
	if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
	if _, err := os.Stat(mark); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("claude's mark: %v, want none", err)
	}
}
