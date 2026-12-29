package engine_test

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
)

// grantedCommentFixture is a fixture whose implement station lists comment_pr and reaches gh through its gateway,
// each run's tools in the run's name as the binary wires them.
func grantedCommentFixture(t *testing.T, gh *commentPRGitHub) fixture {
	t.Helper()
	f := newFixture(t, "")
	station := &f.engine.Definition.Current().Factories[0].Stations[0]
	station.Tools = append(station.Tools, factory.Tool{Name: "comment_pr"})
	server := httptest.NewServer(gh)
	t.Cleanup(server.Close)
	f.gateway.setGitHub(server.URL)
	client := f.gateway.engineClient()
	f.engine.Pulls = client
	f.engine.ForRun = func(runID int64, authorization string, regrant func(context.Context) error) engine.RunClients {
		run := client.ForRun(runID, authorization).WithRegrant(regrant)
		tracker := github.NewIssueTracker(run)
		return engine.RunClients{Pulls: run, Tickets: tracker, Issues: tracker}
	}
	return f
}

func TestCommentPR_PostsOnTheWorkItemsPRThroughTheGatewayInTheRunsName(t *testing.T) {
	t.Parallel()

	// Given a station listing comment_pr whose work item's PR #12 is open, reached through the gateway in the run's
	// name
	gh := &commentPRGitHub{state: "open"}
	f := grantedCommentFixture(t, gh)
	setPR(t, f, 12)

	// When the agent calls comment_pr with a text
	answer := commentPRRun(t, f, textArgs(t, "@coderabbitai review"))

	// Then exactly one comment with the text is posted on #12, and the answer names #12
	if answer.IsError || !strings.Contains(answer.Content[0].Text, "#12") {
		t.Errorf("answer = %+v, want a non-error naming #12", answer)
	}
	if got := gh.posted(); len(got) != 1 || got[0] != "@coderabbitai review" {
		t.Errorf("comments = %q, want one with the text", got)
	}
}

func TestCommentPR_AnswersTheGatewaysRefusalWhenTheRunsGrantDoesNotCoverThePR(t *testing.T) {
	t.Parallel()

	// Given a station listing comment_pr whose work item has no PR at its start, and PR #12 is stored for it after
	// its grant is made
	gh := &commentPRGitHub{state: "open"}
	f := grantedCommentFixture(t, gh)
	forRun := f.engine.ForRun
	f.engine.ForRun = func(runID int64, authorization string, regrant func(context.Context) error) engine.RunClients {
		setPR(t, f, 12)
		return forRun(runID, authorization, regrant)
	}

	// When the agent calls comment_pr with a text
	answer := commentPRRun(t, f, textArgs(t, "@coderabbitai review"))

	// Then the answer is an error naming PR #12 as what the grant misses, and nothing is posted
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "PR #12") {
		t.Errorf("answer = %+v, want an error naming PR #12", answer)
	}
	if got := gh.posted(); len(got) != 0 {
		t.Errorf("comments = %q, want none", got)
	}
}
