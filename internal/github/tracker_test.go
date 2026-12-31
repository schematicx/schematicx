package github_test

import (
	"context"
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

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/ticket"
	"github.com/schematicx/schematicx/internal/ticket/trackertest"
)

// issueGitHub serves issues kept in memory, keyed owner/repo#n: the issues list by state and one label, newest first
// when sorted by created, one issue, and an issue's labeled events. It adds and removes labels, comments, and closes
// and reopens an issue, logging each such write as "add <label> to <key>", "remove <label> from <key>", "comment on
// <key>", "close <key> as <reason>" or "reopen <key>"; with failWrites set it logs each write and answers it 422.
// Removing a label the issue does not carry is answered 404, as GitHub does.
type issueGitHub struct {
	mu         sync.Mutex
	issues     map[string]map[string]any
	events     map[string][]map[string]any
	writes     []string
	failWrites bool
	// subs are the keys of each issue's sub-issues in order; failBlockers answers each blocked_by 422.
	subs         map[string][]string
	failBlockers bool
	// blockers are the keys of the issues each issue is marked blocked by, in the order they were marked.
	blockers map[string][]string
	// comments are the bodies of the comments posted on each issue, oldest first.
	comments map[string][]string
}

func (f *issueGitHub) commentsOn(key string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.comments[key])
}

func (f *issueGitHub) written() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.writes)
}

// labelsOn answers the names of the labels on the issue with key, sorted.
func (f *issueGitHub) labelsOn(key string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	labels, _ := f.issues[key]["labels"].([]map[string]any)
	var names []string
	for _, l := range labels {
		names = append(names, fmt.Sprint(l["name"]))
	}
	slices.Sort(names)
	return names
}

// write logs entry and reports whether the write is to be done, answering 422 when writes fail or 404 when there is no
// issue with key.
func (f *issueGitHub) write(w http.ResponseWriter, r *http.Request, key, entry string) (map[string]any, bool) {
	f.writes = append(f.writes, entry)
	if f.failWrites {
		http.Error(w, `{"message":"Validation Failed"}`, http.StatusUnprocessableEntity)
		return nil, false
	}
	issue, ok := f.issues[key]
	if !ok {
		http.NotFound(w, r)
	}
	return issue, ok
}

func (f *issueGitHub) writeHandlers(mux *http.ServeMux) {
	mux.HandleFunc("POST /repos/{owner}/{repo}/issues/{number}/labels", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Labels []string `json:"labels"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		key := pathKey(r)
		issue, ok := f.write(w, r, key, "add "+strings.Join(in.Labels, ",")+" to "+key)
		if !ok {
			return
		}
		labels, _ := issue["labels"].([]map[string]any)
		for _, l := range in.Labels {
			if !hasLabel(issue, l) {
				labels = append(labels, map[string]any{"name": l})
			}
		}
		issue["labels"] = labels
		_, _ = w.Write([]byte(`[]`))
	})
	mux.HandleFunc("DELETE /repos/{owner}/{repo}/issues/{number}/labels/{label}", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		key, label := pathKey(r), r.PathValue("label")
		issue, ok := f.write(w, r, key, "remove "+label+" from "+key)
		if !ok {
			return
		}
		if !hasLabel(issue, label) {
			http.Error(w, `{"message":"Label does not exist"}`, http.StatusNotFound)
			return
		}
		labels, _ := issue["labels"].([]map[string]any)
		issue["labels"] = slices.DeleteFunc(slices.Clone(labels), func(l map[string]any) bool { return l["name"] == label })
		_, _ = w.Write([]byte(`[]`))
	})
	mux.HandleFunc("POST /repos/{owner}/{repo}/issues/{number}/comments", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Body string `json:"body"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		key := pathKey(r)
		if _, ok := f.write(w, r, key, "comment on "+key); !ok {
			return
		}
		f.comments[key] = append(f.comments[key], in.Body)
		_, _ = w.Write([]byte(`{}`))
	})
	mux.HandleFunc("PATCH /repos/{owner}/{repo}/issues/{number}", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			State       string `json:"state"`
			StateReason string `json:"state_reason"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		key := pathKey(r)
		entry := "reopen " + key
		if in.State == "closed" {
			entry = "close " + key + " as " + in.StateReason
		}
		issue, ok := f.write(w, r, key, entry)
		if !ok {
			return
		}
		issue["state"] = in.State
		_ = json.NewEncoder(w).Encode(issue)
	})
}

func newIssueGitHub() *issueGitHub {
	return &issueGitHub{
		issues: map[string]map[string]any{}, events: map[string][]map[string]any{}, subs: map[string][]string{},
		comments: map[string][]string{},
	}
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
		query := r.URL.Query()
		label, state := query.Get("labels"), query.Get("state")
		if state == "" {
			state = "open"
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		list := []map[string]any{}
		for key, issue := range f.issues {
			if strings.HasPrefix(key, repo+"#") && (state == "all" || issue["state"] == state) &&
				(label == "" || hasLabel(issue, label)) {
				list = append(list, issue)
			}
		}
		if query.Get("sort") == "created" {
			slices.SortFunc(list, func(a, b map[string]any) int {
				return strings.Compare(fmt.Sprint(b["created_at"]), fmt.Sprint(a["created_at"]))
			})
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
	f.writeHandlers(mux)
	f.subIssueHandlers(mux)
	return mux
}

// subIssueHandlers serve creating an issue, numbered from 100, listing and adding sub-issues, and marking and listing
// blocked_by, a mark logged as "block <key> by <id>".
func (f *issueGitHub) subIssueHandlers(mux *http.ServeMux) {
	mux.HandleFunc("POST /repos/{owner}/{repo}/issues", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Title, Body string }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		number := 100 + len(f.issues)
		issue := map[string]any{
			"id": 1000 + number, "number": number, "title": in.Title, "body": in.Body, "state": "open",
			"user":           map[string]any{"login": "factory-bot"},
			"created_at":     "2026-01-01T00:00:00Z",
			"repository_url": "https://api.github.com/repos/" + r.PathValue("owner") + "/" + r.PathValue("repo"),
			"labels":         []map[string]any{},
		}
		f.issues[r.PathValue("owner")+"/"+r.PathValue("repo")+"#"+strconv.Itoa(number)] = issue
		_ = json.NewEncoder(w).Encode(issue)
	})
	mux.HandleFunc("GET /repos/{owner}/{repo}/issues/{number}/sub_issues", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		list := []map[string]any{}
		for _, key := range f.subs[pathKey(r)] {
			list = append(list, f.issues[key])
		}
		_ = json.NewEncoder(w).Encode(list)
	})
	mux.HandleFunc("POST /repos/{owner}/{repo}/issues/{number}/sub_issues", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			SubIssueID int `json:"sub_issue_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		for key, issue := range f.issues {
			if issue["id"] == in.SubIssueID {
				f.subs[pathKey(r)] = append(f.subs[pathKey(r)], key)
				_, _ = w.Write([]byte(`{}`))
				return
			}
		}
		http.NotFound(w, r)
	})
	mux.HandleFunc("POST /repos/{owner}/{repo}/issues/{number}/dependencies/blocked_by",
		func(w http.ResponseWriter, r *http.Request) {
			var in struct {
				IssueID int `json:"issue_id"`
			}
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			f.writes = append(f.writes, "block "+pathKey(r)+" by "+strconv.Itoa(in.IssueID))
			if f.failBlockers {
				http.Error(w, `{"message":"Validation Failed"}`, http.StatusUnprocessableEntity)
				return
			}
			for key, issue := range f.issues {
				if issue["id"] == in.IssueID {
					if f.blockers == nil {
						f.blockers = map[string][]string{}
					}
					f.blockers[pathKey(r)] = append(f.blockers[pathKey(r)], key)
				}
			}
			_, _ = w.Write([]byte(`{}`))
		})
	mux.HandleFunc("GET /repos/{owner}/{repo}/issues/{number}/dependencies/blocked_by",
		func(w http.ResponseWriter, r *http.Request) {
			f.mu.Lock()
			defer f.mu.Unlock()
			list := []map[string]any{}
			for _, key := range f.blockers[pathKey(r)] {
				list = append(list, f.issues[key])
			}
			_ = json.NewEncoder(w).Encode(list)
		})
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
func wireIssue(tk factory.Ticket) (map[string]any, error) {
	number, err := strconv.Atoi(tk.Key[strings.LastIndexByte(tk.Key, '#')+1:])
	if err != nil {
		return nil, err
	}
	states := map[factory.State]string{factory.ToDo: "open", factory.Done: "closed"}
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
	return github.IssueTracker{Client: client, Login: factoryLogin}, fake
}

// factoryLogin is the login the fake shows as the author of each issue created on it.
func factoryLogin(context.Context) string { return "factory-bot" }

func TestIssueTracker_PassesTheSharedTrackerTests(t *testing.T) {
	trackertest.Run(t, func(t *testing.T) trackertest.Harness {
		tracker, fake := newIssueTracker(t)
		return trackertest.Harness{
			Tracker: tracker,
			Repo:    "acme/widgets",
			Put: func(tk factory.Ticket, startedBy map[string]string) error {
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
			Comments:    fake.commentsOn,
			Unsupported: []trackertest.Operation{trackertest.PutInProgress},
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
