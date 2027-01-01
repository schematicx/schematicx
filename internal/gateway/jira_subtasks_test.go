package gateway_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/gateway"
	"github.com/schematicx/schematicx/internal/jira"
	"github.com/schematicx/schematicx/internal/ticket"
)

// subTaskJira is a Jira holding ABC-1, a task, that creates sub-tasks of it and Blocks links to the gateway's access,
// acc-factory, and keeps each link as "<blocker> blocks <blocked>"; it counts every request it got.
func subTaskJira(t *testing.T) (site string, links func() []string, requests *atomic.Int64) {
	t.Helper()
	requests = &atomic.Int64{}
	var mu sync.Mutex
	issues := map[string]map[string]any{"ABC-1": {"id": "10001", "key": "ABC-1", "fields": map[string]any{
		"summary": "Plan", "status": map[string]any{"name": "To Do", "statusCategory": map[string]any{"key": "new"}},
		"issuetype": map[string]any{"id": "10001", "name": "Task"}, "project": map[string]any{"key": "ABC"},
	}}}
	var order []string
	var kept []string
	answer := func(w http.ResponseWriter, code int, v any) {
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Header.Get("Authorization") != "Basic "+jiraAccess {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch r.Method + " " + r.URL.Path {
		case "GET /rest/api/3/myself":
			answer(w, http.StatusOK, map[string]any{"accountId": "acc-factory"})
		case "GET /rest/api/3/issue/ABC-1":
			answer(w, http.StatusOK, issues["ABC-1"])
		case "GET /rest/api/3/issue/createmeta/ABC/issuetypes":
			answer(w, http.StatusOK, map[string]any{"total": 2, "issueTypes": []any{
				map[string]any{"id": "10001", "name": "Task"},
				map[string]any{"id": "10003", "name": "Sub-task", "subtask": true},
			}})
		case "GET /rest/api/3/search/jql":
			found := []any{}
			if r.URL.Query().Get("jql") == `parent = "ABC-1" ORDER BY created ASC` {
				for _, key := range order {
					found = append(found, issues[key])
				}
			}
			answer(w, http.StatusOK, map[string]any{"issues": found})
		case "POST /rest/api/3/issue":
			var body struct {
				Fields map[string]any `json:"fields"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			key := "ABC-" + strconv.Itoa(2+len(order))
			body.Fields["status"] = map[string]any{"name": "To Do", "statusCategory": map[string]any{"key": "new"}}
			body.Fields["creator"] = map[string]any{"accountId": "acc-factory"}
			issues[key] = map[string]any{"id": "2000" + key[4:], "key": key, "fields": body.Fields}
			order = append(order, key)
			answer(w, http.StatusCreated, map[string]any{"id": "2000" + key[4:], "key": key})
		case "POST /rest/api/3/issueLink":
			var body struct {
				Type         struct{ Name string }
				InwardIssue  struct{ Key string } `json:"inwardIssue"`
				OutwardIssue struct{ Key string } `json:"outwardIssue"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			kept = append(kept, body.OutwardIssue.Key+" "+strings.ToLower(body.Type.Name)+" "+body.InwardIssue.Key)
			w.WriteHeader(http.StatusCreated)
		default:
			answer(w, http.StatusNotFound, map[string]any{"errorMessages": []string{"not here"}})
		}
	}))
	t.Cleanup(server.Close)
	links = func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), kept...)
	}
	return server.URL, links, requests
}

func TestServer_CreatesJiraSubTasksForTheEngineAndRefusesARunsKeyBeforeJiraIsCalled(t *testing.T) {
	// Given a gateway holding the access to a Jira holding ABC-1, with run 1 granted
	site, links, requests := subTaskJira(t)
	t.Setenv(jiraAccessEnv, jiraAccess)
	s, err := gateway.New(gateway.Tokens{
		GitHubURL: "http://127.0.0.1:1", Main: staticTokenSource("t"), JiraSite: site, JiraEnv: jiraAccessEnv,
	}, gateway.Settings{}, gateway.CopiesConfig{
		Dir: t.TempDir(), URL: func(r string) string { return "http://127.0.0.1:1/" + r + ".git" },
	}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	grantRun(t, s.Copies(), 1)
	runKey := http.Header{gateway.RunHeader: {"1"}, gateway.RunKeyHeader: {s.Copies().RunKey(1)}}
	query := "?site=" + url.QueryEscape(site)
	calls := []struct{ method, target, body string }{
		{http.MethodGet, "/gateway/v1/jira/projects/ABC/issuetypes" + query, ""},
		{
			http.MethodPost, "/gateway/v1/jira/issues" + query,
			`{"project":"ABC","issueType":"10003","parent":"ABC-1","summary":"Sub"}`,
		},
		{http.MethodPost, "/gateway/v1/jira/issues/ABC-2/blockers" + query, `{"blocker":"ABC-1"}`},
	}

	// When run 1's key calls each, as a job and on the gateway's listener
	for _, c := range calls {
		asJob := gateway.ServeJob(s, c.method, c.target, runKey).Status
		req := httptest.NewRequestWithContext(t.Context(), c.method, "http://localhost"+c.target, strings.NewReader(c.body))
		maps.Copy(req.Header, runKey)
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)

		// Then each is refused
		for name, status := range map[string]int{"as a job": asJob, "on the listener": rec.Code} {
			if status != http.StatusUnauthorized && status != http.StatusForbidden && status != http.StatusNotFound {
				t.Errorf("the run's %s %s %s: status = %d, want it refused", c.method, c.target, name, status)
			}
		}
	}
	// And Jira got no request
	if n := requests.Load(); n != 0 {
		t.Fatalf("Jira got %d requests from the run's calls, want none", n)
	}

	// When the engine's tracker creates two sub-tasks of ABC-1 through the gateway, the second blocked by the first
	tracker := jira.NewTracker(engineClient(t, s).Jira(site), site)
	first, err := tracker.CreateSubTask(t.Context(), "ABC-1", ticket.NewSubTask{Title: "First", Text: "Do it."})
	if err != nil {
		t.Fatalf("CreateSubTask = %v, want nil", err)
	}
	second, err := tracker.CreateSubTask(t.Context(), "ABC-1",
		ticket.NewSubTask{Title: "Second", Text: "Then this.", BlockedBy: []string{first.Key}})
	if err != nil {
		t.Fatalf("CreateSubTask = %v, want nil", err)
	}

	// Then Jira created ABC-2 and ABC-3, and ABC-2 blocks ABC-3
	if first.Key != "ABC-2" || second.Key != "ABC-3" {
		t.Errorf("created %s and %s, want ABC-2 and ABC-3", first.Key, second.Key)
	}
	if diff := cmp.Diff([]string{"ABC-2 blocks ABC-3"}, links()); diff != "" {
		t.Errorf("links (-want +got):\n%s", diff)
	}
}

func TestServer_RefusesAJiraIssueToCreateThatIsNotWellFormed(t *testing.T) {
	// Given a gateway to a Jira that creates issues
	site, _, requests := subTaskJira(t)
	client := jiraGateway(t, site, &bytes.Buffer{}).Jira(site)
	good := jira.NewIssue{Project: "ABC", IssueType: "10003", Parent: "ABC-1", Summary: "Sub"}
	tests := []struct {
		name string
		edit func(in *jira.NewIssue)
	}{
		{"a project that is no key", func(in *jira.NewIssue) { in.Project = "abc/def" }},
		{"a parent that is no key", func(in *jira.NewIssue) { in.Parent = "ABC" }},
		{"an issue type that is no id", func(in *jira.NewIssue) { in.IssueType = "Sub-task" }},
		{"an empty summary", func(in *jira.NewIssue) { in.Summary = " " }},
		{"a summary too long", func(in *jira.NewIssue) { in.Summary = strings.Repeat("a", 256) }},
		{"a description that is no document", func(in *jira.NewIssue) { in.Description = json.RawMessage(`"Hello"`) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := good
			tt.edit(&in)

			// When the engine asks to create it
			_, err := client.CreateJiraIssue(t.Context(), in)

			// Then it is refused, and Jira got no request
			if err == nil {
				t.Error("CreateJiraIssue = nil, want it refused")
			}
			if n := requests.Load(); n != 0 {
				t.Errorf("Jira got %d requests, want none", n)
			}
		})
	}
}
