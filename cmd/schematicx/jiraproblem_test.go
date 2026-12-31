package main

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/gateway"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/jira"
	"github.com/schematicx/schematicx/internal/sqlite/sqlitetest"
	"github.com/schematicx/schematicx/internal/ticket/trackertest"
	"github.com/schematicx/schematicx/internal/workitem"
)

func TestJiraPoller_ARefusedAccessIsItsOwnProblemWhileTheGitHubPollerAdmits(t *testing.T) {
	// Given a Jira refusing the access with 401, a Jira poller of project ABC through it with its access in
	// JIRA_AUTHORIZATION, and a GitHub poller of acme/widgets, whose #7 alice labelled factory:g and ready
	refusing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"errorMessages":["not signed in"]}`)
	}))
	t.Cleanup(refusing.Close)
	s := sqlitetest.Open(t)
	def := definition.Fixed(factory.Definition{Factories: []factory.Factory{{
		Key: "g", Letter: "G", Stations: []factory.Station{{Name: "build", StartsOn: factory.StartsOn{Label: "ready"}}},
	}}})
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	jiraPoller := &workitem.Poller{
		Tracker: jira.NewTracker(jira.NewClient(refusing.URL, "Basic wrong"), refusing.URL), Store: s,
		Definition: def, Repos: []string{"ABC"}, RepoOf: map[string]string{"ABC": "acme/widgets"}, Logger: logger,
		Now: time.Now, ProblemOf: jiraProblem("JIRA_AUTHORIZATION"),
	}
	issues := &trackertest.Memory{}
	err := issues.Put(factory.Ticket{
		Tracker: "github", Key: "acme/widgets#7", Title: "Issue 7", State: factory.ToDo,
		Labels: []string{"factory:g", "ready"},
	}, map[string]string{"factory:g": "alice", "ready": "alice"})
	if err != nil {
		t.Fatal(err)
	}
	gitHubPoller := &workitem.Poller{
		Tracker: issues, Trust: github.NewTrust("alice", nil), Store: s, Definition: def,
		Repos: []string{"acme/widgets"}, Logger: logger, Now: time.Now,
	}

	// When each polls once
	_ = jiraPoller.PollOnce(t.Context())
	if err := gitHubPoller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Then the Jira poller's problem names JIRA_AUTHORIZATION, the GitHub poller has none and admitted #7
	want := &workitem.GitHubProblem{
		Tool: "JIRA_AUTHORIZATION",
		Fix:  "set JIRA_AUTHORIZATION in the gateway's environment to a valid Jira access and restart the gateway",
	}
	if diff := cmp.Diff(want, jiraPoller.Problem()); diff != "" {
		t.Errorf("Jira problem (-want +got):\n%s", diff)
	}
	if got := gitHubPoller.Problem(); got != nil {
		t.Errorf("GitHub problem = %+v, want none", got)
	}
	items, err := s.ListWorkItems(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, w := range items {
		keys = append(keys, w.Ticket.Key)
	}
	if diff := cmp.Diff([]string{"acme/widgets#7"}, keys); diff != "" {
		t.Errorf("admitted (-want +got):\n%s", diff)
	}
}

func TestJiraProblem_NamesTheFixForEachWayJiraFails(t *testing.T) {
	refused := "set JIRA_AUTHORIZATION in the gateway's environment to a valid Jira access and restart the gateway"
	cases := []struct {
		name string
		err  error
		want *workitem.GitHubProblem
	}{
		{"forbidden", &jira.StatusError{Code: http.StatusForbidden}, &workitem.GitHubProblem{
			Tool: "JIRA_AUTHORIZATION", Fix: refused,
		}},
		{
			"unreachable", &url.Error{Op: "GET", URL: "/rest/api/3/myself", Err: errors.New("connection refused")},
			&workitem.GitHubProblem{Tool: "Jira", Fix: "check the gateway's network connection to Jira"},
		},
		{"rate limited", &jira.StatusError{Code: http.StatusTooManyRequests}, &workitem.GitHubProblem{
			Tool: "Jira", Fix: "wait for Jira to answer again; it answered 429 Too Many Requests",
		}},
		{"down", &jira.StatusError{Code: http.StatusBadGateway}, &workitem.GitHubProblem{
			Tool: "Jira", Fix: "wait for Jira to answer again; it answered 502 Bad Gateway",
		}},
		{"a gateway without Jira", fmt.Errorf("read Jira: %w", gateway.ErrNoJira), &workitem.GitHubProblem{
			Tool: "gateway.yaml", Fix: "give the gateway's gateway.yaml a jira block and restart the gateway",
		}},
		{
			"a gateway on another site", &gateway.OtherJiraSiteError{Site: "https://a.example.com", Asked: "https://b.example.com"},
			&workitem.GitHubProblem{
				Tool: "gateway.yaml",
				Fix: "name the same Jira site in config.yaml and the gateway's gateway.yaml and restart both; " +
					"the gateway reads https://a.example.com",
			},
		},
		{
			"no account read", &jiraAccountError{err: &jira.StatusError{Code: http.StatusNotFound}},
			&workitem.GitHubProblem{
				Tool: "Jira",
				Fix:  "check the Jira site in config.yaml and gateway.yaml; it did not name the access's account",
			},
		},
		{"one missing project", &jira.StatusError{Code: http.StatusNotFound}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Given an error from reading Jira
			err := c.err

			// When naming its problem
			got := jiraProblem("JIRA_AUTHORIZATION")(err)

			// Then it is the fix for that failure, or none for one project's 404
			if diff := cmp.Diff(c.want, got); diff != "" {
				t.Errorf("problem (-want +got):\n%s", diff)
			}
		})
	}
}

func TestJiraPoller_ASearchJiraRejectsIsAProblemNamingTheProject(t *testing.T) {
	for _, code := range []int{http.StatusBadRequest, http.StatusOK} {
		t.Run(strconv.Itoa(code), func(t *testing.T) {
			// Given a Jira answering every search code with an error in the body, and a poller of project ABC
			rejecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(code)
				_, _ = io.WriteString(w, `{"errorMessages":["The value 'ABC' does not exist for the field 'project'."]}`)
			}))
			t.Cleanup(rejecting.Close)
			poller := &workitem.Poller{
				Tracker: jira.NewTracker(jira.NewClient(rejecting.URL, "access"), rejecting.URL), Store: sqlitetest.Open(t),
				Definition: definition.Fixed(factory.Definition{Factories: []factory.Factory{{
					Key: "g", Letter: "G",
					Stations: []factory.Station{{Name: "build", StartsOn: factory.StartsOn{Label: "ready"}}},
				}}}),
				Repos: []string{"ABC"}, RepoOf: map[string]string{"ABC": "acme/widgets"}, Logger: slog.New(slog.DiscardHandler),
				Now: time.Now, ProblemOf: jiraProblem("JIRA_AUTHORIZATION"), ListProblemOf: jiraListProblem,
			}

			// When polling once
			_ = poller.PollOnce(t.Context())

			// Then the poller's problem names ABC
			if got := poller.Problem(); got == nil || got.Tool != "Jira project ABC" {
				t.Errorf("problem = %+v, want one naming Jira project ABC", got)
			}
		})
	}
}
