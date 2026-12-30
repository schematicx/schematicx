package engine_test

import (
	"context"
	"errors"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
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

// pausingRemote is a Remote whose renewal of run pause waits for release once it has told renewing that it began, and
// whose ends of run fail without reaching the gateway, as while it is down.
type pausingRemote struct {
	engine.Remote
	pause, fail       int64
	renewing, release chan struct{}
}

func (p pausingRemote) RenewRun(ctx context.Context, grant factory.RunGrant) error {
	if grant.RunID == p.pause {
		close(p.renewing)
		<-p.release
	}
	return p.Remote.RenewRun(ctx, grant)
}

func (p pausingRemote) EndRun(ctx context.Context, runID int64) error {
	if runID == p.fail {
		return errors.New("the gateway is down")
	}
	return p.Remote.EndRun(ctx, runID)
}

func TestRegrant_LeavesARunThatEndedWhileItsGrantWasOnTheWayRefused(t *testing.T) {
	t.Parallel()

	// Given run 1 granted PR #12 with comment_pr, its grant held, and a renewal of it paused on its way to the gateway
	f := newFixture(t, "")
	grant := factory.RunGrant{RunID: 1, Repo: "Acme/Widgets", PR: 12, Tools: []string{"comment_pr"}}
	if err := f.engine.Remote.GrantRun(t.Context(), grant); err != nil {
		t.Fatal(err)
	}
	f.engine.HoldGrant(grant)
	paused := pausingRemote{Remote: f.engine.Remote, pause: 1, renewing: make(chan struct{}), release: make(chan struct{})}
	f.engine.Remote = paused
	renewed := make(chan struct{})
	go func() {
		_ = f.engine.Regrant(context.Background(), 1)
		close(renewed)
	}()
	<-paused.renewing

	// When the run ends, and the renewal reaches the gateway
	ended := make(chan struct{})
	go func() {
		f.engine.EndGrant(context.Background(), 1)
		close(ended)
	}()
	close(paused.release)
	<-renewed
	<-ended

	// Then the run's key is refused at the gateway
	run := f.gateway.engineClient().ForRun(1, f.gateway.RunAPIAuthorization(1))
	err := run.CreateComment(t.Context(), "acme/widgets", 12, "late")
	var refused *gateway.NotGrantedError
	if !errors.As(err, &refused) {
		t.Errorf("err = %v, want a *gateway.NotGrantedError", err)
	}
}

// downRemote is a Remote whose renewal of run pause waits for release once it has told renewing that it began, and
// whose ends fail while down is set, closing ending at the first one.
type downRemote struct {
	engine.Remote
	pause             int64
	down              *atomic.Bool
	renewing, release chan struct{}
	ending            chan struct{}
	endOnce           *sync.Once
}

func (d downRemote) RenewRun(ctx context.Context, grant factory.RunGrant) error {
	if grant.RunID == d.pause {
		close(d.renewing)
		<-d.release
	}
	return d.Remote.RenewRun(ctx, grant)
}

func (d downRemote) EndRun(ctx context.Context, runID int64) error {
	d.endOnce.Do(func() { close(d.ending) })
	if d.down.Load() {
		return errors.New("the gateway is down")
	}
	return d.Remote.EndRun(ctx, runID)
}

func TestRegrant_EndOfTheRunWaitsForARenewalAlreadyOnItsWay(t *testing.T) {
	t.Parallel()

	// Given run 1 granted PR #12 with comment_pr and held, a renewal of it paused on its way after reading the grant,
	// and the gateway down
	gh := &commentPRGitHub{state: "open"}
	f := grantedCommentFixture(t, gh)
	grant := factory.RunGrant{RunID: 1, Repo: "Acme/Widgets", PR: 12, Tools: []string{"comment_pr"}}
	if err := f.engine.Remote.GrantRun(t.Context(), grant); err != nil {
		t.Fatal(err)
	}
	f.engine.HoldGrant(grant)
	down := &atomic.Bool{}
	down.Store(true)
	remote := downRemote{
		Remote: f.engine.Remote, pause: 1, down: down, renewing: make(chan struct{}), release: make(chan struct{}),
		ending: make(chan struct{}), endOnce: &sync.Once{},
	}
	f.engine.Remote = remote
	renewed := make(chan struct{})
	go func() {
		_ = f.engine.Regrant(context.Background(), 1)
		close(renewed)
	}()
	<-remote.renewing

	// When the run ends, and once that end has either tried the gateway or waits for the renewal, the gateway starts
	// again and the renewal lands
	ended := make(chan struct{})
	go func() {
		f.engine.EndGrant(context.Background(), 1)
		close(ended)
	}()
	waitForEndOrWaiter(t, f.engine, 1, remote.ending)
	f.gateway.restart(t)
	down.Store(false)
	close(remote.release)
	<-renewed
	<-ended

	// Then the run's key is refused at the gateway, and nothing is posted
	run := f.gateway.engineClient().ForRun(1, f.gateway.RunAPIAuthorization(1))
	if err := run.CreateComment(t.Context(), "acme/widgets", 12, "late"); err == nil {
		t.Error("err = nil, want the ended run's comment refused")
	}
	if got := gh.posted(); len(got) != 0 {
		t.Errorf("comments = %q, want none", got)
	}
}

// waitForEndOrWaiter returns once ending is closed or someone waits for run runID's grant lock.
func waitForEndOrWaiter(t *testing.T, e *engine.Engine, runID int64, ending <-chan struct{}) {
	t.Helper()
	for {
		select {
		case <-ending:
			return
		case <-t.Context().Done():
			t.Fatal("the end neither reached the gateway nor waited for the renewal")
		default:
		}
		if e.GrantLockWaiters(runID) > 0 {
			return
		}
		runtime.Gosched()
	}
}

func TestRenewHeld_DoesNotBringBackARunThatEndedWhileTheGatewayWasDown(t *testing.T) {
	t.Parallel()

	// Given runs 1 and 2 granted PR #12 with comment_pr and held, and a pass's renewal of run 1 paused on its way to
	// the gateway
	gh := &commentPRGitHub{state: "open"}
	f := grantedCommentFixture(t, gh)
	for _, id := range []int64{1, 2} {
		grant := factory.RunGrant{RunID: id, Repo: "Acme/Widgets", PR: 12, Tools: []string{"comment_pr"}}
		if err := f.engine.Remote.GrantRun(t.Context(), grant); err != nil {
			t.Fatal(err)
		}
		f.engine.HoldGrant(grant)
	}
	paused := pausingRemote{
		Remote: f.engine.Remote, pause: 1, fail: 2, renewing: make(chan struct{}), release: make(chan struct{}),
	}
	f.engine.Remote = paused
	renewed := make(chan struct{})
	go func() {
		f.engine.RenewHeld(context.Background())
		close(renewed)
	}()
	<-paused.renewing

	// When run 2 ends while the gateway is down, the gateway starts again, and the pass goes on
	f.engine.EndGrant(t.Context(), 2)
	f.gateway.restart(t)
	close(paused.release)
	<-renewed

	// Then run 2's key is refused as an unknown run, and nothing is posted
	run := f.gateway.engineClient().ForRun(2, f.gateway.RunAPIAuthorization(2))
	err := run.CreateComment(t.Context(), "acme/widgets", 12, "late")
	var unknown *factory.UnknownRunError
	if !errors.As(err, &unknown) {
		t.Errorf("err = %v, want an *factory.UnknownRunError", err)
	}
	if got := gh.posted(); len(got) != 0 {
		t.Errorf("comments = %q, want none", got)
	}
}
