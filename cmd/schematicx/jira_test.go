package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/engine/fakeclaude"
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

// workflowJira is a Jira of project ABC whose access is acc-factory's, holding ABC-7, labelled factory:minimal and
// ready by acc-ann, whose workflow moves it to In Progress by 21 and to Done by 31. It keeps the status categories
// ABC-7 went through and the comments posted on it.
type workflowJira struct {
	mu         sync.Mutex
	category   string
	categories []string
	comments   []map[string]any
	// done is closed at the first move to Done.
	done chan struct{}
}

func (j *workflowJira) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Header.Get("Authorization") != "Basic "+jiraAccess {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"errorMessages":["not signed in"]}`)
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.category == "" {
		j.category = "new"
	}
	statuses := map[string]map[string]any{
		"new":           {"name": "To Do", "statusCategory": map[string]any{"key": "new"}},
		"indeterminate": {"name": "In Progress", "statusCategory": map[string]any{"key": "indeterminate"}},
		"done":          {"name": "Done", "statusCategory": map[string]any{"key": "done"}},
	}
	issue := stubJiraIssue("7", "Add a widget")
	if fields, ok := issue["fields"].(map[string]any); ok {
		fields["status"] = statuses[j.category]
	}
	var answer any
	switch r.Method + " " + r.URL.Path {
	case "GET /rest/api/3/myself":
		answer = map[string]string{"accountId": "acc-factory"}
	case "GET /rest/api/3/search/jql":
		issues := []any{}
		if strings.HasPrefix(r.URL.Query().Get("jql"), `project = "ABC" AND statusCategory != Done AND labels = "factory:minimal"`) &&
			j.category != "done" {
			issues = append(issues, issue)
		}
		answer = map[string]any{"issues": issues}
	case "GET /rest/api/3/issue/ABC-7":
		answer = issue
	case "GET /rest/api/3/issue/ABC-7/changelog":
		answer = map[string]any{"isLast": true, "total": 1, "values": []any{map[string]any{
			"author": map[string]any{"accountId": "acc-ann"}, "created": "2026-12-01T10:00:00.000+0000",
			"items": []any{map[string]any{"field": "labels", "fromString": "", "toString": "factory:minimal ready"}},
		}}}
	case "GET /rest/api/3/issue/ABC-7/transitions":
		answer = map[string]any{"transitions": []any{
			map[string]any{"id": "21", "to": statuses["indeterminate"]}, map[string]any{"id": "31", "to": statuses["done"]},
		}}
	case "POST /rest/api/3/issue/ABC-7/transitions":
		var body struct {
			Transition struct {
				ID string `json:"id"`
			} `json:"transition"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		j.category = map[string]string{"21": "indeterminate", "31": "done"}[body.Transition.ID]
		if j.category == "done" && !slices.Contains(j.categories, "done") {
			close(j.done)
		}
		j.categories = append(j.categories, j.category)
		w.WriteHeader(http.StatusNoContent)
		return
	case "POST /rest/api/3/issue/ABC-7/comment":
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		comment := map[string]any{
			"id": strconv.Itoa(10100 + len(j.comments)), "author": map[string]any{"accountId": "acc-factory"},
			"body": body["body"],
		}
		j.comments = append(j.comments, comment)
		w.WriteHeader(http.StatusCreated)
		answer = comment
	case "GET /rest/api/3/issue/ABC-7/comment":
		answer = map[string]any{"startAt": 0, "total": len(j.comments), "comments": j.comments}
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"errorMessages":["Issue does not exist"]}`)
		return
	}
	_ = json.NewEncoder(w).Encode(answer)
}

// passed answers the status categories ABC-7 was moved to, in order, and the links of each comment on it.
func (j *workflowJira) passed() (categories []string, links [][]string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, c := range j.comments {
		encoded, _ := json.Marshal(c["body"])
		links = append(links, linkMarks(encoded))
	}
	return slices.Clone(j.categories), links
}

// linkMarks are the hrefs of the link marks in doc, a document in Jira's format.
func linkMarks(doc []byte) []string {
	var node struct {
		Marks []struct {
			Type  string `json:"type"`
			Attrs struct {
				Href string `json:"href"`
			} `json:"attrs"`
		} `json:"marks"`
		Content []json.RawMessage `json:"content"`
	}
	if json.Unmarshal(doc, &node) != nil {
		return nil
	}
	var hrefs []string
	for _, m := range node.Marks {
		if m.Type == "link" {
			hrefs = append(hrefs, m.Attrs.Href)
		}
	}
	for _, child := range node.Content {
		hrefs = append(hrefs, linkMarks(child)...)
	}
	return hrefs
}

// jiraOnlyGitHub is a mergingGitHub that lists no issue, so that only Jira's tickets become work items.
type jiraOnlyGitHub struct{ *mergingGitHub }

func (g jiraOnlyGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet && r.URL.Path == "/repos/acme/widgets/issues" {
		_, _ = io.WriteString(w, "[]")
		return
	}
	g.mergingGitHub.ServeHTTP(w, r)
}

func TestThreePrograms_AJiraTicketGoesInProgressGetsItsPRsLinkOnceAndEndsDone(t *testing.T) {
	// Given the engine alone on a home whose minimal factory builds a ticket and opens its PR at build, then merges it
	// at merge, polling Jira project ABC, which names In Progress for build and Done for end, for acme/widgets and
	// trusting acc-ann; a gateway holding the access to that
	// Jira, whose ABC-7 acc-ann labelled, and that may merge acme/widgets in front of a fake GitHub listing no issue
	// that merges PR #5; a runner reaching only the gateway; and a claude that commits and calls open_pr twice at
	// build and merge_pr at merge
	clone := gitClone(t)
	home := t.TempDir()
	token := tokenLine.FindString(mustInit(t, "--home", home, "--repo", clone, "--github", "acme/widgets", "--yes"))
	jiraFake := &workflowJira{done: make(chan struct{})}
	jiraServer := httptest.NewServer(jiraFake)
	t.Cleanup(jiraServer.Close)
	site := jiraServer.URL
	var stations string
	rewriteConfig(t, home, func(c *config.Config) {
		stations = filepath.Join(c.Definition, "factories", "minimal", "stations")
		c.Jira = &config.Jira{
			Site: site, TokenEnv: jiraAccessEnv, Projects: []config.JiraProject{{
				Key: "ABC", Repo: "acme/widgets", Statuses: map[string]string{"build": "In Progress", "end": "Done"},
			}},
			TrustedAccountIDs: []string{"acc-ann"},
		}
	})
	if err := os.Remove(filepath.Join(stations, "answer.md")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, stations, "build.md", "---\nstarts_on: { label: ready }\ntools: [Bash, open_pr]\nnext: merge\n---\n"+
		"Build the widget and open its pull request.\n")
	writeFile(t, stations, "merge.md", "---\ntools: [merge_pr]\nnext: { to: end, requires: {} }\n---\n"+
		"Merge the pull request.\n")
	fakeGitHub := &mergingGitHub{origin: cloneOrigin(config.Repo{Path: clone})}
	gitHubServer := httptest.NewServer(jiraOnlyGitHub{fakeGitHub})
	t.Cleanup(gitHubServer.Close)
	stream, err := filepath.Abs(filepath.Join("..", "..", "internal", "engine", "testdata", "success.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	fakeClaudeOnPath(t, fakeclaude.Header(t)+`case "$prompt" in
*"Build the widget and open its pull request."*)
  echo widget > widget.txt && git add widget.txt &&
    git -c user.name=test -c user.email=test commit --quiet -m "Add a widget" || exit 7
  tool open_pr '{}'
  tool open_pr '{}' ;;
*) tool merge_pr '{}' ;;
esac
finish_ok; cat '`+stream+"'")
	t.Setenv(jiraAccessEnv, jiraAccess)
	engine, gw := startEngineAndGateway(t, startOptions{
		home: home, pollInterval: 10 * time.Millisecond, github: gateway.Tokens{GitHubURL: gitHubServer.URL},
	}, "may_merge: [acme/widgets]\njira:\n  site: "+site+"\n  token_env: "+jiraAccessEnv+"\n")
	runnerDir := t.TempDir()
	placeClone(t, fakeGitHub.origin, runnerDir)
	startRunner(t, "--dir", runnerDir, "--gateway", gw, "--name", "laptop")

	// When the engine admits ABC-7 as M-1 and runs it until it ends and ABC-7 is done
	cookie := signInCookie(t, engine, token)
	select {
	case <-jiraFake.done:
	case <-time.After(45 * time.Second):
		categories, _ := jiraFake.passed()
		_, unknown := fakeGitHub.recorded()
		t.Fatalf("ABC-7 went through %v and is not done; M-1 reads %+v; GitHub got unknown requests %v",
			categories, getDetail(t, engine, cookie), unknown)
	}

	// Then M-1 is done, ABC-7 went in progress and then done, and it has one comment, linking to PR #5
	if detail := getDetail(t, engine, cookie); detail.Status != "done" {
		t.Errorf("M-1 reads %+v, want it done", detail)
	}
	categories, links := jiraFake.passed()
	if diff := cmp.Diff([]string{"indeterminate", "done"}, categories); diff != "" {
		t.Errorf("ABC-7's status categories (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([][]string{{"https://github.com/acme/widgets/pull/5"}}, links); diff != "" {
		t.Errorf("links of ABC-7's comments (-want +got):\n%s", diff)
	}
}
