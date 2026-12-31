package engine_test

import (
	"context"
	"errors"
	"net/http/httptest"
	"path/filepath"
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
	f.engine.ForRun = func(runID int64, regrant func(context.Context) error) engine.RunClients {
		run := client.ForRun(runID).WithRegrant(regrant)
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
	if got := gh.posted(); len(got) != 1 || got[0] != "@coderabbitai review"+"\n\n<!-- schematicx kind=comment ref=G-1 -->" {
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
	f.engine.ForRun = func(runID int64, regrant func(context.Context) error) engine.RunClients {
		setPR(t, f, 12)
		return forRun(runID, regrant)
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

func (p pausingRemote) RenewRun(ctx context.Context, grant factory.RunGrant) (string, error) {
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
	if _, err := f.engine.Remote.GrantRun(t.Context(), grant); err != nil {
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
	run := f.gateway.engineClient().ForRun(1)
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

func (d downRemote) RenewRun(ctx context.Context, grant factory.RunGrant) (string, error) {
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
	if _, err := f.engine.Remote.GrantRun(t.Context(), grant); err != nil {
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
	run := f.gateway.engineClient().ForRun(1)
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
		if _, err := f.engine.Remote.GrantRun(t.Context(), grant); err != nil {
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
	run := f.gateway.engineClient().ForRun(2)
	err := run.CreateComment(t.Context(), "acme/widgets", 12, "late")
	var unknown *factory.UnknownRunError
	if !errors.As(err, &unknown) {
		t.Errorf("err = %v, want an *factory.UnknownRunError", err)
	}
	if got := gh.posted(); len(got) != 0 {
		t.Errorf("comments = %q, want none", got)
	}
}

// answeringGrants is a Remote whose grants and renewals answer authorization as the run's key for git.
type answeringGrants struct {
	engine.Remote
	authorization string
}

func (a answeringGrants) GrantRun(ctx context.Context, grant factory.RunGrant) (string, error) {
	if _, err := a.Remote.GrantRun(ctx, grant); err != nil {
		return "", err
	}
	return a.authorization, nil
}

func (a answeringGrants) RenewRun(ctx context.Context, grant factory.RunGrant) (string, error) {
	if _, err := a.Remote.RenewRun(ctx, grant); err != nil {
		return "", err
	}
	return a.authorization, nil
}

func TestRunOnce_GivesTheAgentsGitTheAuthorizationTheRunsGrantAnswered(t *testing.T) {
	t.Parallel()

	// Given G-1, a gateway whose grants answer the key of run 99, granted the repo too, and a claude that writes its
	// git's Authorization
	f := newFixture(t, "")
	if _, err := f.engine.Remote.GrantRun(t.Context(), factory.RunGrant{RunID: 99, Repo: "Acme/Widgets"}); err != nil {
		t.Fatal(err)
	}
	key := f.gateway.RunAuthorization(99)
	f.engine.Remote = answeringGrants{Remote: f.engine.Remote, authorization: key}
	seen := filepath.Join(t.TempDir(), "authorization")
	fakeClaude(t, f.engine, `printf '%s' "$GIT_CONFIG_VALUE_0" > '`+seen+`'`)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the agent's git sends the key the grant answered
	if got := readFileTrimmed(t, seen); got != "Authorization: "+key {
		t.Errorf("the agent's git sends %q, want the grant's Authorization", got)
	}
}

func TestRenewHeld_KeepsTheAuthorizationTheRenewalAnswered(t *testing.T) {
	t.Parallel()

	// Given run 1's grant held with no key, as before a renewal, and a gateway whose renewals answer a key
	f := newFixture(t, "")
	grant := factory.RunGrant{RunID: 1, Repo: "Acme/Widgets", PR: 12, Tools: []string{"comment_pr"}}
	f.engine.HoldGrant(grant)
	f.engine.Remote = answeringGrants{Remote: f.engine.Remote, authorization: "Basic cmVuZXdlZA=="}

	// When a pass renews the grants of the runs going on
	f.engine.RenewHeld(t.Context())

	// Then the engine keeps the key the renewal answered for run 1
	if got := f.engine.RunAuthorization(1); got != "Basic cmVuZXdlZA==" {
		t.Errorf("run 1's key = %q, want the renewal's", got)
	}
}

func TestEndGrant_ForgetsTheRunsAuthorization(t *testing.T) {
	t.Parallel()

	// Given run 1 granted with a key and its grant held
	f := newFixture(t, "")
	f.engine.Remote = answeringGrants{Remote: f.engine.Remote, authorization: "Basic cmVuZXdlZA=="}
	f.engine.HoldGrant(factory.RunGrant{RunID: 1, Repo: "Acme/Widgets"})
	f.engine.RenewHeld(t.Context())

	// When the run's grant ends
	f.engine.EndGrant(t.Context(), 1)

	// Then the engine keeps no key of the run
	if got := f.engine.RunAuthorization(1); got != "" {
		t.Errorf("run 1's key = %q, want none", got)
	}
}

// losingGrantAnswers is a Remote whose grants reach the gateway and whose answers are lost on the way back.
type losingGrantAnswers struct{ engine.Remote }

func (l losingGrantAnswers) GrantRun(ctx context.Context, grant factory.RunGrant) (string, error) {
	if _, err := l.Remote.GrantRun(ctx, grant); err != nil {
		return "", err
	}
	return "", errors.New("the grant's answer was lost")
}

func TestEndUnended_EndsAGrantWhoseAnswerWasLost(t *testing.T) {
	t.Parallel()

	// Given run 1's grant of PR #12 with comment_pr stored at the gateway, its answer lost on the way to the engine
	gh := &commentPRGitHub{state: "open"}
	f := grantedCommentFixture(t, gh)
	f.engine.Remote = losingGrantAnswers{Remote: f.engine.Remote}
	grant := factory.RunGrant{RunID: 1, Repo: "Acme/Widgets", PR: 12, Tools: []string{"comment_pr"}}
	if err := f.engine.GiveGrant(t.Context(), grant); err == nil {
		t.Fatal("GiveGrant = nil, want the lost answer's error")
	}

	// When a pass ends again the grants whose end failed
	f.engine.EndUnended(t.Context())

	// Then the run's grant is ended at the gateway, and a comment in its name is refused
	err := f.gateway.engineClient().ForRun(1).CreateComment(t.Context(), "acme/widgets", 12, "late")
	var notGranted *gateway.NotGrantedError
	if !errors.As(err, &notGranted) || len(gh.posted()) != 0 {
		t.Errorf("err = %v after comments %q, want a *gateway.NotGrantedError and none", err, gh.posted())
	}
}
