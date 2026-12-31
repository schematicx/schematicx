package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/gateway"
	"github.com/schematicx/schematicx/internal/sqlite"
)

const (
	jiraAccessEnv = "TEST_SCHEMATICX_JIRA_ACCESS"
	jiraAccess    = "ZmFjdG9yeUBleGFtcGxlLmNvbTpqaXJhLXNlY3JldA=="
)

// stubJira is a Jira of project ABC whose access is acc-factory's. ABC-7, labelled factory:minimal and ready by acc-ann,
// is left out of the first search; ABC-8 has the same labels added by acc-bob, and ABC-9 by acc-factory. It counts
// each search.
type stubJira struct {
	mu       sync.Mutex
	searches int
}

func (j *stubJira) searched() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.searches
}

func stubJiraIssue(n, summary string) map[string]any {
	return map[string]any{"id": "1000" + n, "key": "ABC-" + n, "fields": map[string]any{
		"summary": summary, "labels": []string{"factory:minimal", "ready"},
		"description": map[string]any{"type": "doc", "version": 1, "content": []any{
			map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "Please add it."}}},
			map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "Soon."}}},
		}},
		"status":   map[string]any{"name": "To Do", "statusCategory": map[string]any{"key": "new"}},
		"reporter": map[string]any{"accountId": "acc-ann"}, "created": "2026-12-01T10:00:00.000+0000",
	}}
}

func (j *stubJira) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Header.Get("Authorization") != "Basic "+jiraAccess {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"errorMessages":["not signed in"]}`)
		return
	}
	adders := map[string]string{"ABC-7": "acc-ann", "ABC-8": "acc-bob", "ABC-9": "acc-factory"}
	var answer any
	switch path := r.URL.Path; {
	case path == "/rest/api/3/myself":
		answer = map[string]string{"accountId": "acc-factory"}
	case path == "/rest/api/3/search/jql":
		j.mu.Lock()
		j.searches++
		first := j.searches == 1
		j.mu.Unlock()
		want := `project = "ABC" AND statusCategory != Done AND labels = "factory:minimal"`
		if !strings.HasPrefix(r.URL.Query().Get("jql"), want) {
			answer = map[string]any{"issues": []any{}}
			break
		}
		issues := []any{stubJiraIssue("8", "Bob's widget"), stubJiraIssue("9", "The factory's widget")}
		if !first {
			issues = append(issues, stubJiraIssue("7", "Add a widget"))
		}
		answer = map[string]any{"issues": issues}
	case strings.HasSuffix(path, "/changelog"):
		key := strings.TrimSuffix(strings.TrimPrefix(path, "/rest/api/3/issue/"), "/changelog")
		answer = map[string]any{"isLast": true, "total": 1, "values": []any{map[string]any{
			"author": map[string]any{"accountId": adders[key]}, "created": "2026-12-01T10:00:00.000+0000",
			"items": []any{map[string]any{"field": "labels", "fromString": "", "toString": "factory:minimal ready"}},
		}}}
	case strings.HasPrefix(path, "/rest/api/3/issue/ABC-"):
		answer = stubJiraIssue(strings.TrimPrefix(path, "/rest/api/3/issue/ABC-"), "A widget")
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"errorMessages":["Issue does not exist"]}`)
		return
	}
	_ = json.NewEncoder(w).Encode(answer)
}

// syncLog is a log the engine writes while the test reads it.
type syncLog struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (l *syncLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *syncLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

func TestThreePrograms_ALabelledJiraTicketBecomesAWorkItemOnlyWhenAListedAccountLabelledIt(t *testing.T) {
	// Given a home on acme/widgets whose config.yaml polls Jira project ABC for acme/widgets, trusting acc-ann and
	// acc-factory, the access's own account; a gateway whose gateway.yaml holds the access to that Jira; and a Jira
	// whose ABC-7, labelled by acc-ann, is missing from the first search, ABC-8 labelled by acc-bob and ABC-9 by
	// acc-factory
	clone := gitClone(t)
	home := t.TempDir()
	mustInit(t, "--home", home, "--repo", clone, "--github", "acme/widgets", "--yes")
	stub := &stubJira{}
	jiraServer := httptest.NewServer(stub)
	t.Cleanup(jiraServer.Close)
	site := jiraServer.URL
	rewriteConfig(t, home, func(c *config.Config) {
		c.Jira = &config.Jira{
			Site: site, TokenEnv: jiraAccessEnv, Projects: []config.JiraProject{{Key: "ABC", Repo: "acme/widgets"}},
			TrustedAccountIDs: []string{"acc-ann", "acc-factory"},
		}
	})
	gitHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !serveTokensLoginAndLabelEvents(w, r) {
			_, _ = io.WriteString(w, "[]")
		}
	}))
	t.Cleanup(gitHub.Close)
	t.Setenv(runnerKeyEnv, "the-runners-key")
	t.Setenv(jiraAccessEnv, jiraAccess)
	opts := startOptions{
		home: home, pollInterval: 10 * time.Millisecond, github: gateway.Tokens{GitHubURL: gitHub.URL}, engineOnly: true,
	}
	var lc net.ListenConfig
	listener, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	logs := &syncLog{}
	ctx, cancel := context.WithCancel(t.Context())
	served := make(chan struct{})
	go func() {
		defer close(served)
		serveHome(ctx, opts, func(string) (net.Listener, error) { return listener, nil }, io.Discard, io.Discard,
			slog.New(slog.NewTextHandler(logs, nil)))
	}()
	engine := "http://" + listener.Addr().String()
	startGatewayOn(t, gatewayFolder(t, engine, "jira:\n  site: "+site+"\n  token_env: "+jiraAccessEnv+"\n"), gitHub.URL,
		homeOrigins(t, home))
	// Registered after the gateway's, so the engine stops first: its last calls at its stop need the gateway.
	t.Cleanup(func() {
		cancel()
		<-served
	})

	// When the engine polls Jira until ABC-7 is admitted and three more searches have run
	s, err := sqlite.Open(t.Context(), filepath.Join(home, "schematicx.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	var items []factory.WorkItem
	searchesAtAdmission := 0
	for deadline := time.Now().Add(30 * time.Second); searchesAtAdmission == 0 || stub.searched() < searchesAtAdmission+3; {
		if time.Now().After(deadline) {
			t.Fatalf("after 30s: %d searches, work items %+v; log:\n%s", stub.searched(), items, logs.String())
		}
		if searchesAtAdmission == 0 {
			if items, err = s.ListWorkItems(t.Context()); err != nil {
				t.Fatal(err)
			}
			if len(items) > 0 {
				searchesAtAdmission = stub.searched()
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if items, err = s.ListWorkItems(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Then only ABC-7 is a work item, of acme/widgets, whose ticket is Jira's with its key, id, title, text and URL
	type admitted struct{ Repo, Tracker, Key, TrackerID, Title, Text, URL string }
	var got []admitted
	for _, w := range items {
		got = append(got, admitted{
			w.Repo, w.Ticket.Tracker, w.Ticket.Key, w.Ticket.TrackerID, w.Ticket.Title,
			w.Ticket.Text, w.Ticket.URL,
		})
	}
	want := []admitted{{
		"acme/widgets", "jira", "ABC-7", "10007", "Add a widget", "Please add it.\n\nSoon.", site + "/browse/ABC-7",
	}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("work items (-want +got):\n%s", diff)
	}

	// And ABC-8 and ABC-9 were each logged once as labelled by an account that is not trusted, over several polls
	for _, key := range []string{"ABC-8", "ABC-9"} {
		lines := 0
		for line := range strings.Lines(logs.String()) {
			if strings.Contains(line, "not trusted") && strings.Contains(line, "issue="+key) {
				lines++
			}
		}
		if lines != 1 {
			t.Errorf("%s was logged as untrusted %d times, want once; log:\n%s", key, lines, logs.String())
		}
	}

	// And no log line holds the Jira access
	if strings.Contains(logs.String(), jiraAccess) {
		t.Errorf("the log holds the Jira access:\n%s", logs.String())
	}
}
