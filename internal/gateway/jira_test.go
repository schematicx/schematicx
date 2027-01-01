package gateway_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/gateway"
	"github.com/schematicx/schematicx/internal/jira"
	"github.com/schematicx/schematicx/internal/ticket"
)

const (
	jiraAccessEnv = "TEST_GATEWAY_JIRA_ACCESS"
	jiraAccess    = "amlyYUBleGFtcGxlLmNvbTpzZWNyZXQ="
)

// jiraStandIn is a Jira that answers ABC-1, labelled factory:g by acc-ann, to the gateway's access, and refuses
// ABC-404 with a message echoing the access.
func jiraStandIn(t *testing.T) string {
	t.Helper()
	issue := map[string]any{"id": "10001", "key": "ABC-1", "fields": map[string]any{
		"summary": "Add a widget", "labels": []string{"factory:g"},
		"description": map[string]any{"type": "doc", "content": []any{map[string]any{
			"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "Please."}},
		}}},
		"status":  map[string]any{"name": "To Do", "statusCategory": map[string]any{"key": "new"}},
		"created": "2026-12-01T10:00:00.000+0000",
	}}
	answer := func(w http.ResponseWriter, code int, v any) {
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Basic "+jiraAccess {
			answer(w, http.StatusUnauthorized, map[string]any{"errorMessages": []string{"not signed in"}})
			return
		}
		switch r.URL.Path {
		case "/rest/api/3/search/jql":
			answer(w, http.StatusOK, map[string]any{"issues": []any{issue}})
		case "/rest/api/3/issue/ABC-1":
			answer(w, http.StatusOK, issue)
		case "/rest/api/3/issue/ABC-1/changelog":
			answer(w, http.StatusOK, map[string]any{"isLast": true, "total": 1, "values": []any{map[string]any{
				"author": map[string]any{"accountId": "acc-ann"}, "created": "2026-12-01T10:00:00.000+0000",
				"items": []any{map[string]any{"field": "labels", "fromString": "", "toString": "factory:g"}},
			}}})
		case "/rest/api/3/myself":
			answer(w, http.StatusOK, map[string]any{"accountId": "acc-factory"})
		default:
			answer(w, http.StatusNotFound, map[string]any{"errorMessages": []string{"No issue for " + jiraAccess}})
		}
	}))
	t.Cleanup(server.Close)
	return server.URL
}

// jiraGateway is a gateway reading site with the access in jiraAccessEnv, logging to logs, and its engine's client.
func jiraGateway(t *testing.T, site string, logs *bytes.Buffer) *gateway.Client {
	t.Helper()
	t.Setenv(jiraAccessEnv, jiraAccess)
	server, err := gateway.New(gateway.Tokens{
		GitHubURL: "http://127.0.0.1:1", Main: staticTokenSource("t"), JiraSite: site, JiraEnv: jiraAccessEnv,
	}, gateway.Settings{}, noCopies(t), slog.New(slog.NewTextHandler(logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return engineClient(t, server)
}

func TestJiraClient_ReadsJirasTicketsThroughTheGateway(t *testing.T) {
	// Given a gateway holding the access to a Jira with ABC-1, labelled factory:g by acc-ann
	site := jiraStandIn(t)
	var logs bytes.Buffer
	tracker := jira.NewTracker(jiraGateway(t, site, &logs).Jira(site), site)

	// When the engine's tracker lists ABC's tickets started with factory:g, and reads who started ABC-1
	started, err := tracker.Started(t.Context(), "ABC", "factory:g")
	if err != nil {
		t.Fatal(err)
	}
	adders, err := tracker.StartedBy(t.Context(), "ABC-1")
	if err != nil {
		t.Fatal(err)
	}

	// Then ABC-1 is listed with its fields, and acc-ann added factory:g
	var keys []string
	for _, tk := range started {
		keys = append(keys, tk.Tracker+" "+tk.Key+" "+tk.TrackerID+" "+tk.URL+" "+tk.Title+" "+tk.Text)
	}
	want := []string{"jira ABC-1 10001 " + site + "/browse/ABC-1 Add a widget Please."}
	if diff := cmp.Diff(want, keys); diff != "" {
		t.Errorf("started (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(map[string]string{"factory:g": "acc-ann"}, adders); diff != "" {
		t.Errorf("StartedBy (-want +got):\n%s", diff)
	}
}

func TestJiraClient_ReadsTheAccountOfTheGatewaysAccess(t *testing.T) {
	// Given a gateway holding the access of acc-factory to a Jira
	var logs bytes.Buffer
	site := jiraStandIn(t)
	client := jiraGateway(t, site, &logs)

	// When the engine reads the access's account
	got, err := client.Jira(site).Myself(t.Context())

	// Then it is acc-factory
	if err != nil || got != "acc-factory" {
		t.Errorf("Myself = %q, %v; want acc-factory", got, err)
	}
}

func TestJiraClient_KeepsJirasRefusalAcrossTheGatewayWithoutTheAccess(t *testing.T) {
	// Given a gateway holding the access to a Jira that refuses ABC-404 with a message echoing the access
	var logs bytes.Buffer
	site := jiraStandIn(t)
	client := jiraGateway(t, site, &logs)

	// When the engine reads ABC-404
	_, err := client.Jira(site).GetIssue(t.Context(), "ABC-404")

	// Then the error is Jira's 404 with its message, and neither it nor the gateway's log holds the access
	var status *jira.StatusError
	if !errors.As(err, &status) || status.Code != http.StatusNotFound || !strings.Contains(status.Messages, "No issue") {
		t.Fatalf("GetIssue = %v, want Jira's 404 with its message", err)
	}
	if strings.Contains(err.Error(), jiraAccess) || strings.Contains(logs.String(), jiraAccess) {
		t.Errorf("the access shows in the error %q or the log %q", err, logs.String())
	}
}

func TestJiraClient_AnswersErrNoJiraFromAGatewayWithoutJira(t *testing.T) {
	// Given a gateway whose settings name no Jira site
	server, err := gateway.New(gateway.Tokens{GitHubURL: "http://127.0.0.1:1", Main: staticTokenSource("t")},
		gateway.Settings{}, noCopies(t), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	client := engineClient(t, server)

	// When the engine searches Jira
	_, err = client.Jira("https://acme.atlassian.net").Search(t.Context(), `project = "ABC"`)

	// Then the gateway answers that it holds no Jira access
	if !errors.Is(err, gateway.ErrNoJira) {
		t.Errorf("Search = %v, want an error wrapping gateway.ErrNoJira", err)
	}
}

func TestNew_RefusesAJiraSiteWhoseAccessIsNotSetNamingTheVariable(t *testing.T) {
	// Given a Jira site whose access variable is empty
	t.Setenv(jiraAccessEnv, "")

	// When making the gateway
	_, err := gateway.New(gateway.Tokens{
		GitHubURL: "http://127.0.0.1:1", Main: staticTokenSource("t"), JiraSite: "https://acme.atlassian.net",
		JiraEnv: jiraAccessEnv,
	}, gateway.Settings{}, noCopies(t), slog.New(slog.DiscardHandler))

	// Then it is refused naming the variable
	if err == nil || !strings.Contains(err.Error(), jiraAccessEnv) {
		t.Errorf("New = %v, want an error naming %s", err, jiraAccessEnv)
	}
}

func TestJiraClient_IsRefusedByAGatewayReadingAnotherSiteBeforeAnythingReachesJira(t *testing.T) {
	// Given a gateway holding the access to a Jira that counts its requests, and an engine whose settings name another
	var requests atomic.Int64
	gatewaysJira := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(`{"issues":[]}`))
	}))
	t.Cleanup(gatewaysJira.Close)
	var logs bytes.Buffer
	client := jiraGateway(t, gatewaysJira.URL, &logs).Jira("https://other.atlassian.net")

	// When the engine searches Jira
	_, err := client.Search(t.Context(), `project = "ABC"`)

	// Then it is refused naming both sites, and Jira was asked nothing
	var other *gateway.OtherJiraSiteError
	if !errors.As(err, &other) || other.Site != gatewaysJira.URL || other.Asked != "https://other.atlassian.net" {
		t.Errorf("Search = %v, want an *OtherJiraSiteError naming both sites", err)
	}
	if n := requests.Load(); n != 0 {
		t.Errorf("Jira got %d requests, want none", n)
	}
}

func TestJiraClient_TellsSitesApartByTheirOriginAlone(t *testing.T) {
	tests := []struct {
		name, engines, gateways string
		same                    bool
	}{
		{"https port spelled out", "https://acme.atlassian.net", "https://acme.atlassian.net:443", true},
		{"http port spelled out", "http://127.0.0.1:80", "http://127.0.0.1", true},
		{"case and a closing slash", "https://ACME.atlassian.net/", "https://acme.atlassian.net", true},
		{"another port", "https://acme.atlassian.net", "https://acme.atlassian.net:8443", false},
		{"the other scheme's port", "https://localhost:80", "https://localhost", false},
		{"another scheme", "http://localhost", "https://localhost", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a gateway reading one spelling of a site and an engine whose settings name the other
			client := jiraGateway(t, tt.gateways, &bytes.Buffer{}).Jira(tt.engines)

			// When the engine reads an issue by a key the gateway refuses once the sites agree, before it asks Jira
			_, err := client.GetIssue(t.Context(), "no-key")

			// Then the gateway refuses the site only when it is another origin
			var other *gateway.OtherJiraSiteError
			if err == nil || errors.As(err, &other) == tt.same {
				t.Errorf("GetIssue = %v, want an *OtherJiraSiteError: %t", err, !tt.same)
			}
		})
	}
}

func TestNew_KeepsTheJiraAccessFromTheProgramsTheGatewayStarts(t *testing.T) {
	for _, tc := range []struct {
		program string
		start   func(t *testing.T, s *gateway.Server)
	}{
		{"git", func(t *testing.T, s *gateway.Server) { _, _ = s.Copies().DefaultBranch(t.Context(), "acme/widgets") }},
		{"gh", func(t *testing.T, s *gateway.Server) { _, _ = engineClient(t, s).Login(t.Context()) }},
		{"token-command", func(t *testing.T, s *gateway.Server) { _, _ = engineClient(t, s).As("altair").Login(t.Context()) }},
	} {
		t.Run(tc.program, func(t *testing.T) {
			// Given a gateway with a Jira access, and a program in place of git, gh or a token_command that records its
			// environment
			bin := t.TempDir()
			recorded := filepath.Join(bin, "environment")
			program := filepath.Join(bin, tc.program)
			script := "#!/bin/sh\nenv > '" + recorded + "'\nexit 1\n"
			if err := os.WriteFile(program, []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("GITHUB_TOKEN", "")
			t.Setenv(jiraAccessEnv, jiraAccess)
			tokens := gateway.Tokens{
				GitHubURL: "http://127.0.0.1:1", JiraSite: "https://acme.atlassian.net", JiraEnv: jiraAccessEnv,
			}
			if tc.program == "git" {
				tokens.Main = staticTokenSource("t")
			}
			s, err := gateway.New(tokens, gateway.Settings{
				Identities: map[string]config.Identity{"altair": {TokenCommand: []string{program}}},
			}, gateway.CopiesConfig{
				Dir: t.TempDir(), URL: func(r string) string { return "http://127.0.0.1:1/" + r + ".git" },
			}, slog.New(slog.DiscardHandler))
			if err != nil {
				t.Fatal(err)
			}

			// When the gateway starts the program
			tc.start(t, s)

			// Then the program's environment lacks the access
			environment, err := os.ReadFile(recorded)
			if err != nil || len(environment) == 0 {
				t.Fatalf("the program recorded no environment: %v", err)
			}
			if strings.Contains(string(environment), jiraAccess) {
				t.Error("the program's environment holds the Jira access")
			}
		})
	}
}

// movableJira is a Jira offering ABC-1, to do, one move, 21 to In Progress, to the gateway's access, and the bodies of
// the moves POSTed to it and the count of every request it got.
func movableJira(t *testing.T) (site string, moves func() []string, requests *atomic.Int64) {
	t.Helper()
	requests = &atomic.Int64{}
	var mu sync.Mutex
	var posted []string
	status := map[string]any{"name": "To Do", "statusCategory": map[string]any{"key": "new"}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Header.Get("Authorization") != "Basic "+jiraAccess {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /rest/api/3/issue/ABC-1":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "10001", "key": "ABC-1", "fields": map[string]any{
				"summary": "Add a widget", "status": status,
			}})
		case "GET /rest/api/3/issue/ABC-1/transitions":
			_ = json.NewEncoder(w).Encode(map[string]any{"transitions": []any{map[string]any{
				"id": "21", "to": map[string]any{"name": "In Progress", "statusCategory": map[string]any{"key": "indeterminate"}},
			}}})
		case "POST /rest/api/3/issue/ABC-1/transitions":
			body, _ := io.ReadAll(r.Body)
			mu.Lock()
			posted = append(posted, strings.TrimSpace(string(body)))
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	return server.URL, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(posted)
	}, requests
}

func TestServer_MovesAJiraIssueForTheEngineAndRefusesARunsKeyBeforeJiraIsCalled(t *testing.T) {
	// Given a gateway holding the access to a Jira offering ABC-1 a move to In Progress, with run 1 granted
	site, moves, requests := movableJira(t)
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
	target := "/gateway/v1/jira/issues/ABC-1/transitions?site=" + url.QueryEscape(site)
	runKey := http.Header{gateway.RunHeader: {"1"}, gateway.RunKeyHeader: {s.Copies().RunKey(1)}}

	// When run 1's key asks to move ABC-1 by 21, as a job and on the gateway's listener
	asJob := gateway.ServeJob(s, http.MethodPost, target, runKey).Status
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "http://localhost"+target, strings.NewReader(`{"id":"21"}`))
	maps.Copy(req.Header, runKey)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)

	// Then both are refused, and Jira got no request
	for name, status := range map[string]int{"as a job": asJob, "on the listener": rec.Code} {
		if status != http.StatusUnauthorized && status != http.StatusForbidden && status != http.StatusNotFound {
			t.Errorf("the run's move %s: status = %d, want it refused", name, status)
		}
	}
	if n := requests.Load(); n != 0 {
		t.Fatalf("Jira got %d requests from the run's moves, want none", n)
	}

	// When the engine's tracker sets ABC-1 in progress through the gateway
	tracker := jira.NewTracker(engineClient(t, s).Jira(site), site).
		WithStatuses(map[string]map[string]string{"ABC": {"build": "In Progress"}})
	err = tracker.SetState(t.Context(), "ABC-1", ticket.StateChange{State: factory.InProgress, To: "build"})
	// Then Jira got the move by 21
	if err != nil {
		t.Fatalf("SetState = %v, want nil", err)
	}
	if diff := cmp.Diff([]string{`{"transition":{"id":"21"}}`}, moves()); diff != "" {
		t.Errorf("moves (-want +got):\n%s", diff)
	}
}

func TestServer_RefusesAJiraMoveWhoseIdIsNotDigits(t *testing.T) {
	// Given a gateway holding the access to a Jira offering ABC-1 a move to In Progress
	site, moves, _ := movableJira(t)
	var logs bytes.Buffer
	client := jiraGateway(t, site, &logs).Jira(site)

	// When the engine asks to move ABC-1 by an id that is not digits
	err := client.Transition(t.Context(), "ABC-1", "21&x=1")

	// Then it is refused, and Jira got no move
	if err == nil {
		t.Error("Transition = nil, want it refused")
	}
	if got := moves(); len(got) != 0 {
		t.Errorf("moves = %v, want none", got)
	}
}

// commentableJira is a Jira keeping the comments POSTed on ABC-1 by the gateway's access, acc-factory, answering them in
// pages of two, and counting every request it got.
func commentableJira(t *testing.T) (site string, requests *atomic.Int64) {
	t.Helper()
	requests = &atomic.Int64{}
	var mu sync.Mutex
	var comments []map[string]any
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
			_ = json.NewEncoder(w).Encode(map[string]any{"accountId": "acc-factory"})
		case "POST /rest/api/3/issue/ABC-1/comment":
			var body struct {
				Body json.RawMessage `json:"body"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			comment := map[string]any{
				"id": strconv.Itoa(1000 + len(comments)), "author": map[string]any{"accountId": "acc-factory"},
				"body": body.Body,
			}
			comments = append(comments, comment)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(comment)
		case "GET /rest/api/3/issue/ABC-1/comment":
			start, _ := strconv.Atoi(r.URL.Query().Get("startAt"))
			page := comments[start:min(start+2, len(comments))]
			_ = json.NewEncoder(w).Encode(map[string]any{"startAt": start, "total": len(comments), "comments": page})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	return server.URL, requests
}

func TestServer_CommentsOnAJiraIssueForTheEngineAndRefusesARunsKeyBeforeJiraIsCalled(t *testing.T) {
	// Given a gateway holding the access to a Jira keeping ABC-1's comments, with run 1 granted
	site, requests := commentableJira(t)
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
	target := "/gateway/v1/jira/issues/ABC-1/comments?site=" + url.QueryEscape(site)
	runKey := http.Header{gateway.RunHeader: {"1"}, gateway.RunKeyHeader: {s.Copies().RunKey(1)}}
	body := `{"body":{"type":"doc","version":1,"content":[]}}`

	// When run 1's key asks to comment on ABC-1, as a job and on the gateway's listener
	asJob := gateway.ServeJob(s, http.MethodPost, target, runKey).Status
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "http://localhost"+target, strings.NewReader(body))
	maps.Copy(req.Header, runKey)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)

	// Then both are refused, and Jira got no request
	for name, status := range map[string]int{"as a job": asJob, "on the listener": rec.Code} {
		if status != http.StatusUnauthorized && status != http.StatusForbidden && status != http.StatusNotFound {
			t.Errorf("the run's comment %s: status = %d, want it refused", name, status)
		}
	}
	if n := requests.Load(); n != 0 {
		t.Fatalf("Jira got %d requests from the run's comments, want none", n)
	}

	// When the engine's tracker comments a link on ABC-1 through the gateway and looks for its own comment
	tracker := jira.NewTracker(engineClient(t, s).Jira(site), site).
		WithStatuses(map[string]map[string]string{"ABC": {"build": "In Progress"}})
	link := "https://github.com/acme/widgets/pull/5"
	posted, err := tracker.PostComment(t.Context(), "ABC-1", "Pull request: [acme/widgets#5]("+link+")")
	if err != nil {
		t.Fatalf("PostComment = %v, want nil", err)
	}
	found, err := tracker.OwnComment(t.Context(), "ABC-1", link)

	// Then the comment Jira kept is the one found
	if err != nil || posted == "" || found != posted {
		t.Errorf("OwnComment = %q, %v; want the posted comment %q", found, err, posted)
	}
}

func TestServer_RefusesAJiraCommentThatIsNoDocument(t *testing.T) {
	// Given a gateway holding the access to a Jira keeping ABC-1's comments
	site, requests := commentableJira(t)
	var logs bytes.Buffer
	client := jiraGateway(t, site, &logs).Jira(site)

	// When the engine asks to comment a JSON string, and a document larger than the bound
	_, asText := client.AddComment(t.Context(), "ABC-1", json.RawMessage(`"Hello"`))
	large := `{"type":"doc","version":1,"content":[{"type":"paragraph","content":[{"type":"text","text":"` +
		strings.Repeat("a", 300<<10) + `"}]}]}`
	_, asLarge := client.AddComment(t.Context(), "ABC-1", json.RawMessage(large))

	// Then both are refused, and Jira got no request
	if asText == nil || asLarge == nil {
		t.Errorf("AddComment = %v and %v, want both refused", asText, asLarge)
	}
	if n := requests.Load(); n != 0 {
		t.Errorf("Jira got %d requests, want none", n)
	}
}

func TestJiraClient_ReadsOnePageOfCommentsACall(t *testing.T) {
	// Given a gateway to a Jira answering comments in pages of two, with three on ABC-1
	site, _ := commentableJira(t)
	client := jiraGateway(t, site, &bytes.Buffer{}).Jira(site)
	var want []string
	for range 3 {
		id, err := client.AddComment(t.Context(), "ABC-1", jira.ADF("Hello"))
		if err != nil {
			t.Fatal(err)
		}
		want = append(want, id)
	}

	// When reading the comments from the first and from the third on
	var got [][]string
	for _, startAt := range []int{0, 2} {
		page, err := client.Comments(t.Context(), "ABC-1", startAt)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, c := range page.Comments {
			ids = append(ids, c.ID)
		}
		got = append(got, ids)
	}

	// Then the first call answers two and the second the third
	if diff := cmp.Diff([][]string{want[:2], want[2:]}, got); diff != "" {
		t.Errorf("pages (-want +got):\n%s", diff)
	}
}
