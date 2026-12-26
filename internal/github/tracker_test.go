package github_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/ticket"
	"github.com/schematicx/schematicx/internal/ticket/trackertest"
)

// issueGitHub serves issues kept in memory, keyed owner/repo#n: the open issues list filtered by one label, one issue,
// and an issue's labeled events.
type issueGitHub struct {
	mu     sync.Mutex
	issues map[string]map[string]any
	events map[string][]map[string]any
}

func newIssueGitHub() *issueGitHub {
	return &issueGitHub{issues: map[string]map[string]any{}, events: map[string][]map[string]any{}}
}

func (f *issueGitHub) put(key string, issue map[string]any, events []map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.issues[key] = issue
	f.events[key] = events
}

func (f *issueGitHub) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/{owner}/{repo}/issues", func(w http.ResponseWriter, r *http.Request) {
		repo := r.PathValue("owner") + "/" + r.PathValue("repo")
		label := r.URL.Query().Get("labels")
		f.mu.Lock()
		defer f.mu.Unlock()
		list := []map[string]any{}
		for key, issue := range f.issues {
			if strings.HasPrefix(key, repo+"#") && issue["state"] == "open" && hasLabel(issue, label) {
				list = append(list, issue)
			}
		}
		_ = json.NewEncoder(w).Encode(list)
	})
	mux.HandleFunc("GET /repos/{owner}/{repo}/issues/{number}", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		issue, ok := f.issues[pathKey(r)]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(issue)
	})
	mux.HandleFunc("GET /repos/{owner}/{repo}/issues/{number}/events", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		events, ok := f.events[pathKey(r)]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(append([]map[string]any{}, events...))
	})
	return mux
}

func pathKey(r *http.Request) string {
	return r.PathValue("owner") + "/" + r.PathValue("repo") + "#" + r.PathValue("number")
}

func hasLabel(issue map[string]any, label string) bool {
	labels, _ := issue["labels"].([]map[string]any)
	for _, l := range labels {
		if l["name"] == label {
			return true
		}
	}
	return false
}

// wireIssue is tk as GitHub's issue JSON, with id 1000+n; a ticket in progress has no GitHub state.
func wireIssue(tk ticket.Ticket) (map[string]any, error) {
	number, err := strconv.Atoi(tk.Key[strings.LastIndexByte(tk.Key, '#')+1:])
	if err != nil {
		return nil, err
	}
	states := map[ticket.State]string{ticket.ToDo: "open", ticket.Done: "closed"}
	state, ok := states[tk.State]
	if !ok {
		return nil, fmt.Errorf("put %s %s: %w", tk.Key, tk.State, ticket.ErrUnsupported)
	}
	labels := []map[string]any{}
	for _, l := range tk.Labels {
		labels = append(labels, map[string]any{"name": l})
	}
	return map[string]any{
		"id": 1000 + number, "number": number, "title": tk.Title, "body": tk.Text, "state": state,
		"created_at": tk.CreatedAt.Format(time.RFC3339), "user": map[string]any{"login": tk.Author}, "labels": labels,
	}, nil
}

func newIssueTracker(t *testing.T) (github.IssueTracker, *issueGitHub) {
	fake := newIssueGitHub()
	server := httptest.NewServer(fake.handler())
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}
	return github.IssueTracker{Client: client}, fake
}

func TestIssueTracker_PassesTheSharedTrackerTests(t *testing.T) {
	trackertest.Run(t, func(t *testing.T) trackertest.Harness {
		tracker, fake := newIssueTracker(t)
		return trackertest.Harness{
			Tracker: tracker,
			Repo:    "acme/widgets",
			Put: func(tk ticket.Ticket, startedBy map[string]string) error {
				issue, err := wireIssue(tk)
				if err != nil {
					return err
				}
				var events []map[string]any
				for _, label := range slices.Sorted(maps.Keys(startedBy)) {
					events = append(events, labelEvent("labeled", label, startedBy[label], "2026-12-01T10:00:00Z"))
				}
				fake.put(tk.Key, issue, events)
				return nil
			},
		}
	})
}

func TestIssueTracker_StartedFillsTheIssuesIdAndURLAndLeavesPullRequestsOut(t *testing.T) {
	// Given acme/widgets#7, an open issue labelled factory:g, and pull request #8 with the same label
	tracker, fake := newIssueTracker(t)
	issue := issueJSON(7, "factory:g")
	issue["id"], issue["state"] = 4007, "open"
	fake.put("acme/widgets#7", issue, nil)
	pr := issueJSON(8, "factory:g")
	pr["state"] = "open"
	pr["pull_request"] = map[string]any{"url": "https://api.github.com/repos/acme/widgets/pulls/8"}
	fake.put("acme/widgets#8", pr, nil)

	// When listing the issues started with factory:g
	got, err := tracker.Started(t.Context(), "acme/widgets", "factory:g")
	if err != nil {
		t.Fatal(err)
	}

	// Then only #7 is listed, as a GitHub ticket with its id and URL
	var keys []string
	for _, tk := range got {
		keys = append(keys, tk.Tracker+" "+tk.Key+" "+tk.TrackerID+" "+tk.URL)
	}
	want := []string{"github acme/widgets#7 4007 https://github.com/acme/widgets/issues/7"}
	if diff := cmp.Diff(want, keys); diff != "" {
		t.Errorf("started tickets (-want +got):\n%s", diff)
	}
}

func TestIssueTracker_ReadRefusesAKeyThatIsNotAnIssue(t *testing.T) {
	// Given a GitHub issue tracker
	tracker, _ := newIssueTracker(t)

	// When reading the key widgets-7
	_, err := tracker.Read(t.Context(), "widgets-7")

	// Then it fails without asking GitHub for an issue
	if err == nil || !strings.Contains(err.Error(), "not owner/repo#number") {
		t.Errorf("Read = %v, want a key error", err)
	}
}
