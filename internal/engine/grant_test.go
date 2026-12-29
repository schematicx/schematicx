package engine_test

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/gateway"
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

// pausingRemote is a Remote whose first RenewRun waits for release once it has told renewing that it began, and that
// sends landed what afterRenewal answers the moment the renewal reached the gateway.
type pausingRemote struct {
	engine.Remote
	renewing, release chan struct{}
	afterRenewal      func() error
	landed            chan error
	once              *sync.Once
}

func (p pausingRemote) RenewRun(ctx context.Context, grant factory.RunGrant) error {
	p.once.Do(func() {
		close(p.renewing)
		<-p.release
	})
	err := p.Remote.RenewRun(ctx, grant)
	p.landed <- p.afterRenewal()
	return err
}

func TestRegrant_LeavesARunThatEndedWhileItsGrantWasOnTheWayRefusedTheMomentTheRenewalLands(t *testing.T) {
	t.Parallel()

	// Given run 1 granted PR #12 with comment_pr, its grant held, and a renewal of it paused on its way to the gateway
	f := newFixture(t, "")
	grant := factory.RunGrant{RunID: 1, Repo: "Acme/Widgets", PR: 12, Tools: []string{"comment_pr"}}
	if err := f.engine.Remote.GrantRun(t.Context(), grant); err != nil {
		t.Fatal(err)
	}
	f.engine.HoldGrant(grant)
	run := f.gateway.engineClient().ForRun(1, f.gateway.RunAPIAuthorization(1))
	paused := pausingRemote{
		Remote: f.engine.Remote, renewing: make(chan struct{}), release: make(chan struct{}), once: &sync.Once{},
		afterRenewal: func() error { return run.CreateComment(context.Background(), "acme/widgets", 12, "late") },
		landed:       make(chan error, 1),
	}
	f.engine.Remote = paused
	go func() { _ = f.engine.Regrant(context.Background(), 1) }()
	<-paused.renewing

	// When the run ends, and then the renewal reaches the gateway
	f.engine.EndGrant(t.Context(), 1)
	close(paused.release)
	err := <-paused.landed

	// Then the run's key is refused at the gateway right after the renewal reached it
	var refused *gateway.NotGrantedError
	if !errors.As(err, &refused) {
		t.Errorf("err = %v, want a *gateway.NotGrantedError", err)
	}
}
