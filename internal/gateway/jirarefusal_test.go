package gateway_test

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/schematicx/schematicx/internal/gateway"
)

func TestServer_RefusesEveryJiraEndpointWithARunsKeyBeforeAnythingReachesJira(t *testing.T) {
	// Given a gateway holding the access to a stand-in Jira that counts its requests, with run 1 granted, and the keys
	// a run has: its id and key, its git's key, and the engine's key in its name
	var requests atomic.Int64
	jiraSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(`{"accountId":"acc-factory","issues":[]}`))
	}))
	t.Cleanup(jiraSite.Close)
	t.Setenv(jiraAccessEnv, jiraAccess)
	s, err := gateway.New(gateway.Tokens{
		GitHubURL: "http://127.0.0.1:1", Main: staticTokenSource("t"), JiraSite: jiraSite.URL, JiraEnv: jiraAccessEnv,
	}, gateway.Settings{}, gateway.CopiesConfig{
		Dir: t.TempDir(), URL: func(r string) string { return "http://127.0.0.1:1/" + r + ".git" },
	}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	grantRun(t, s.Copies(), 1)
	runKeys := map[string]http.Header{
		"the run's id and key": {gateway.RunHeader: {"1"}, gateway.RunKeyHeader: {s.Copies().RunKey(1)}},
		"the run's git key":    {"Authorization": {s.Copies().RunAuthorization(1)}},
		"the engine's key in the run's name": {
			"Authorization": {gateway.EngineAuthorization(s)}, gateway.RunHeader: {"1"},
		},
	}
	var jiraEndpoints []gateway.Endpoint
	for _, e := range gateway.Endpoints() {
		if strings.HasPrefix(e.Path, "/gateway/v1/jira/") {
			jiraEndpoints = append(jiraEndpoints, e)
		}
	}
	if len(jiraEndpoints) < 4 {
		t.Fatalf("the gateway lists %d Jira endpoints, want its search, issue, changelog and myself", len(jiraEndpoints))
	}

	// When each Jira endpoint is called with each of them, as a job and on the gateway's listener
	refusals := map[string]int{}
	for _, e := range jiraEndpoints {
		for name, header := range runKeys {
			req := requestTo(t, e)
			for k, v := range header {
				req.Header[k] = v
			}
			call := e.Method + " " + e.Path + " with " + name
			refusals[call+" as a job"] = gateway.ServeJob(s, e.Method, req.URL.RequestURI(), req.Header).Status
			rec := httptest.NewRecorder()
			s.ServeHTTP(rec, req)
			refusals[call+" on the listener"] = rec.Code
		}
	}

	// Then each call is refused, and nothing reached Jira
	for call, status := range refusals {
		if status != http.StatusUnauthorized && status != http.StatusForbidden && status != http.StatusNotFound {
			t.Errorf("%s: status = %d, want it refused", call, status)
		}
	}
	if n := requests.Load(); n != 0 {
		t.Errorf("the stand-in Jira got %d requests, want none", n)
	}
}
