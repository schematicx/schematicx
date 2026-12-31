package gateway_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/gateway"
)

// restartable is a gateway home folder and a stand-in GitHub, counting the requests reaching it, that gateways are
// started over.
type restartable struct {
	home    string
	standIn *httptest.Server
	calls   *atomic.Int64
}

func newRestartable(t *testing.T) restartable {
	t.Helper()
	var calls atomic.Int64
	standIn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"number":`+strconv.Itoa(openedPR)+`}`)
	}))
	t.Cleanup(standIn.Close)
	return restartable{home: t.TempDir(), standIn: standIn, calls: &calls}
}

// start starts a gateway over the home folder.
func (r restartable) start(t *testing.T) *gateway.Server {
	t.Helper()
	server, err := r.new()
	if err != nil {
		t.Fatal(err)
	}
	return server
}

func (r restartable) new() (*gateway.Server, error) { return r.newAt(nil) }

// newAt is new with the gateway's clock now, nil for time.Now.
func (r restartable) newAt(now func() time.Time) (*gateway.Server, error) {
	return gateway.New(gateway.Tokens{GitHubURL: r.standIn.URL, Main: staticTokenSource("ghp_main_secret")}, gateway.Settings{},
		gateway.CopiesConfig{
			Dir: r.home, URL: func(repo string) string { return r.standIn.URL + "/" + repo + ".git" }, Now: now,
		}, slog.New(slog.DiscardHandler))
}

// startAt is start with the gateway's clock now.
func (r restartable) startAt(t *testing.T, now func() time.Time) *gateway.Server {
	t.Helper()
	server, err := r.newAt(now)
	if err != nil {
		t.Fatal(err)
	}
	return server
}

// endedWithLimit grants run 7 with a time limit of until at a gateway over r's home folder, then ends it.
func endedWithLimit(t *testing.T, r restartable, until time.Time) {
	t.Helper()
	server := r.start(t)
	engine := engineClient(t, server)
	grant := commentGrant
	grant.Until = until
	if _, err := engine.GrantRun(t.Context(), grant); err != nil {
		t.Fatal(err)
	}
	if err := engine.EndRun(t.Context(), grantedRun); err != nil {
		t.Fatal(err)
	}
}

func (r restartable) grantsDir() string { return filepath.Join(r.home, ".run-grants") }

func (r restartable) secretFile() string { return filepath.Join(r.home, ".run-key-secret") }

// openedPR is the number of every PR the stand-in GitHub opens.
const openedPR = 12

var commentGrant = factory.RunGrant{RunID: grantedRun, Repo: widgets, PR: grantedPR, Tools: []string{"comment_pr"}}

func TestNew_KeepsTheRunAndEngineKeysOfTheGatewayBeforeItOverTheSameHome(t *testing.T) {
	t.Parallel()

	// Given a gateway over a home folder, its run 7's key and its engine's client
	r := newRestartable(t)
	before := r.start(t)
	key := before.Copies().RunAuthorization(grantedRun)

	// When a new gateway starts over the same home folder
	after := r.start(t)

	// Then it makes the same key for run 7, and takes the engine's client of the first one
	if got := after.Copies().RunAuthorization(grantedRun); got != key {
		t.Errorf("run 7's key after the restart = %q, want the one before it, %q", got, key)
	}
	if _, err := engineClient(t, before).GrantRun(t.Context(), commentGrant); err != nil {
		t.Errorf("GrantRun with the engine's client of the gateway before = %v, want it taken", err)
	}
}

func TestGateway_KeepsARunsGrantAndThePRItOpenedAcrossARestart(t *testing.T) {
	t.Parallel()

	// Given run 7, granted at a gateway with no PR, that opened PR #12 from its branch, and a new gateway over the same
	// home folder where the engine renewed the run's grant
	r := newRestartable(t)
	before := r.start(t)
	engine := engineClient(t, before)
	grant := factory.RunGrant{
		RunID: grantedRun, Repo: widgets, Branch: grantedBranch, Tools: []string{"open_pr", "comment_pr"},
	}
	if _, err := engine.GrantRun(t.Context(), grant); err != nil {
		t.Fatal(err)
	}
	opened, err := engine.ForRun(grantedRun).
		OpenPullRequest(t.Context(), widgets, "Add login", grantedBranch, "main", "")
	if err != nil || opened.Number != openedPR {
		t.Fatalf("OpenPullRequest = #%d, %v, want #%d", opened.Number, err, openedPR)
	}
	after := r.start(t)
	if _, err := engineClient(t, after).RenewRun(t.Context(), grant); err != nil {
		t.Fatal(err)
	}
	run := engineClient(t, after).ForRun(grantedRun)

	// When the run comments on the PR it opened through the new gateway
	err = run.CreateComment(t.Context(), widgets, openedPR, "Looks good")
	// Then the comment reaches GitHub
	if err != nil {
		t.Errorf("CreateComment = %v, want it done", err)
	}
	if n := r.calls.Load(); n != 2 {
		t.Errorf("the stand-in GitHub got %d requests, want 2", n)
	}
}

func TestGateway_AnswersAnUnknownRunToARunGrantedBeforeItsGrantsWereLost(t *testing.T) {
	t.Parallel()

	// Given run 7 granted at a gateway, and a new gateway over the same home folder whose file of grants is gone
	r := newRestartable(t)
	before := r.start(t)
	if _, err := engineClient(t, before).GrantRun(t.Context(), commentGrant); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(r.grantsDir()); err != nil {
		t.Fatal(err)
	}
	after := r.start(t)
	run := engineClient(t, after).ForRun(grantedRun)

	// When the run comments on its PR through the new gateway
	err := run.CreateComment(t.Context(), widgets, grantedPR, "Looks good")

	// Then the gateway answers that it knows no such run, and GitHub got nothing
	var unknown *factory.UnknownRunError
	if !errors.As(err, &unknown) || unknown.RunID != grantedRun {
		t.Errorf("err = %v, want an *factory.UnknownRunError of run %d", err, grantedRun)
	}
	if n := r.calls.Load(); n != 0 {
		t.Errorf("the stand-in GitHub got %d requests, want none", n)
	}
}

func TestGateway_RefusesAnEndedRunAfterARestart(t *testing.T) {
	t.Parallel()

	// Given run 7 granted and then ended at a gateway, and a new gateway over the same home folder
	r := newRestartable(t)
	before := r.start(t)
	engine := engineClient(t, before)
	if _, err := engine.GrantRun(t.Context(), commentGrant); err != nil {
		t.Fatal(err)
	}
	if err := engine.EndRun(t.Context(), grantedRun); err != nil {
		t.Fatal(err)
	}
	after := r.start(t)
	run := engineClient(t, after).ForRun(grantedRun)

	// When the run comments on its PR through the new gateway
	err := run.CreateComment(t.Context(), widgets, grantedPR, "Looks good")

	// Then the gateway refuses it as not granted, and GitHub got nothing
	var refused *gateway.NotGrantedError
	if !errors.As(err, &refused) {
		t.Errorf("err = %v, want a *gateway.NotGrantedError", err)
	}
	if n := r.calls.Load(); n != 0 {
		t.Errorf("the stand-in GitHub got %d requests, want none", n)
	}
}

func TestNew_RemovesTheEndOfARunWhoseTimeLimitHasPassed(t *testing.T) {
	t.Parallel()

	// Given run 7 granted with a time limit an hour from now and then ended at a gateway
	r := newRestartable(t)
	until := time.Now().Add(time.Hour)
	endedWithLimit(t, r, until)

	// When a new gateway starts over the same home folder after the time limit
	r.startAt(t, func() time.Time { return until.Add(time.Second) })

	// Then the run's file is gone
	if _, err := os.Stat(filepath.Join(r.grantsDir(), "7.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("stat run 7's file = %v, want it gone", err)
	}
}

func TestNew_KeepsTheEndOfARunWhoseTimeLimitHasNotPassed(t *testing.T) {
	t.Parallel()

	// Given run 7 granted with a time limit an hour from now and then ended at a gateway
	r := newRestartable(t)
	until := time.Now().Add(time.Hour)
	endedWithLimit(t, r, until)

	// When a new gateway starts over the same home folder before the time limit, and the run comments on its PR there
	after := r.startAt(t, func() time.Time { return until.Add(-time.Minute) })
	run := engineClient(t, after).ForRun(grantedRun)
	err := run.CreateComment(t.Context(), widgets, grantedPR, "Looks good")

	// Then the gateway refuses it as not granted rather than as a run it never heard of, and GitHub got nothing
	var refused *gateway.NotGrantedError
	if !errors.As(err, &refused) {
		t.Errorf("err = %v, want a *gateway.NotGrantedError", err)
	}
	if n := r.calls.Load(); n != 0 {
		t.Errorf("the stand-in GitHub got %d requests, want none", n)
	}
}

func TestGateway_AnswersPreconditionRequiredToARunsFetchAfterARestart(t *testing.T) {
	t.Parallel()

	// Given a gateway, and a new one over the same home folder
	r := newRestartable(t)
	before := r.start(t)
	after := r.start(t)

	// When run 7 starts a fetch with its key from before at the new gateway
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet,
		"http://localhost"+gateway.GitPrefix+widgets+".git/info/refs?service=git-upload-pack", nil)
	req.Header.Set("Authorization", before.Copies().RunAuthorization(grantedRun))
	rec := httptest.NewRecorder()
	after.ServeHTTP(rec, req)

	// Then it answers 428, which git reports apart from a refusal, and GitHub got nothing
	if rec.Code != http.StatusPreconditionRequired {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusPreconditionRequired)
	}
	if n := r.calls.Load(); n != 0 {
		t.Errorf("the stand-in GitHub got %d requests, want none", n)
	}
}

func TestGateway_RefusesARunWhoseGrantEndedAsNotGrantedRatherThanUnknown(t *testing.T) {
	t.Parallel()

	// Given run 7 granted and then ended at a gateway
	r := newRestartable(t)
	server := r.start(t)
	engine := engineClient(t, server)
	if _, err := engine.GrantRun(t.Context(), commentGrant); err != nil {
		t.Fatal(err)
	}
	if err := engine.EndRun(t.Context(), grantedRun); err != nil {
		t.Fatal(err)
	}
	run := engine.ForRun(grantedRun)

	// When the run comments on its PR
	err := run.CreateComment(t.Context(), widgets, grantedPR, "Looks good")

	// Then the gateway refuses it as not granted, not as a run it never heard of
	var refused *gateway.NotGrantedError
	var unknown *factory.UnknownRunError
	if !errors.As(err, &refused) || errors.As(err, &unknown) {
		t.Errorf("err = %v, want a *gateway.NotGrantedError and no *factory.UnknownRunError", err)
	}
}

func TestClient_GrantsTheRunAgainAndRetriesOnceOnAnUnknownRun(t *testing.T) {
	t.Parallel()

	// Given a run's client of a gateway that never heard of run 7, which grants the run again when asked
	r := newRestartable(t)
	server := r.start(t)
	engine := engineClient(t, server)
	var regrants atomic.Int64
	run := engine.ForRun(grantedRun).
		WithRegrant(func(ctx context.Context) error {
			regrants.Add(1)
			_, err := engine.GrantRun(ctx, commentGrant)
			return err
		})

	// When the run comments on its PR
	err := run.CreateComment(t.Context(), widgets, grantedPR, "Looks good")
	// Then the comment reaches GitHub once
	if err != nil {
		t.Errorf("CreateComment = %v, want it done", err)
	}
	if n := r.calls.Load(); n != 1 {
		t.Errorf("the stand-in GitHub got %d requests, want 1", n)
	}
}

func TestClient_AnswersTheUnknownRunWhenTheRunCannotBeGrantedAgain(t *testing.T) {
	t.Parallel()

	// Given a run's client of a gateway that never heard of run 7, whose engine no longer has the run
	r := newRestartable(t)
	server := r.start(t)
	run := engineClient(t, server).ForRun(grantedRun).
		WithRegrant(func(context.Context) error { return errors.New("the run has ended") })

	// When the run comments on its PR
	err := run.CreateComment(t.Context(), widgets, grantedPR, "Looks good")

	// Then the answer is the unknown run, and GitHub got nothing
	var unknown *factory.UnknownRunError
	if !errors.As(err, &unknown) {
		t.Errorf("err = %v, want an *factory.UnknownRunError", err)
	}
	if n := r.calls.Load(); n != 0 {
		t.Errorf("the stand-in GitHub got %d requests, want none", n)
	}
}

func TestNew_WritesTheRunKeySecretReadableByItsOwnerAlone(t *testing.T) {
	t.Parallel()

	// Given a home folder with no gateway started over it
	r := newRestartable(t)

	// When a gateway starts over it
	r.start(t)

	// Then the run-key secret is a file of mode 0600
	info, err := os.Stat(r.secretFile())
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Errorf("mode = %v, want 0600", mode)
	}
}

func TestNew_RefusesToStartWithAMalformedRunKeySecret(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		content []byte
		mode    os.FileMode
	}{
		{"of a wrong size", []byte("short"), 0o600},
		{"readable by others", make([]byte, 32), 0o644},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Given a home folder whose run-key secret is tc.name
			r := newRestartable(t)
			if err := os.WriteFile(r.secretFile(), tc.content, tc.mode); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(r.secretFile(), tc.mode); err != nil {
				t.Fatal(err)
			}

			// When a gateway starts over it
			_, err := r.new()

			// Then it refuses, naming the file
			if err == nil || !strings.Contains(err.Error(), r.secretFile()) {
				t.Errorf("err = %v, want a refusal naming %s", err, r.secretFile())
			}
		})
	}
}

func TestHandler_LetsARunsGitFetchInFirstAfterARestart(t *testing.T) {
	t.Parallel()

	// Given run 1 granted repo at copies over a home folder, and new copies over the same home folder
	gh, _ := newGitHub(t)
	config := gateway.CopiesConfig{Dir: t.TempDir(), URL: func(string) string { return gh.path(repo) }}
	before := newGateway(t, config)
	grantRun(t, before, 1)
	after := newGateway(t, config)

	// When run 1's git starts a fetch with its key at the new copies, before any other action of the run, and the
	// engine renews the run's grant while it waits
	rec := fetchStartRenewedMeanwhile(t, after, before.RunAuthorization(1), 1)

	// Then the fetch is served
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d %q, want 200", rec.Code, rec.Body.String())
	}
}

// fetchStartRenewedMeanwhile starts a fetch at g with authorization, and renews run's grant once the fetch waits for it.
func fetchStartRenewedMeanwhile(t *testing.T, g *gateway.Copies, authorization string, run int64) *httptest.ResponseRecorder {
	t.Helper()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- fetchStart(t, g, authorization) }()
	for gateway.WaitingOnRestored(g) == 0 {
		select {
		case rec := <-done:
			return rec
		case <-time.After(time.Millisecond):
		}
	}
	grant := factory.RunGrant{RunID: run, Repo: repo, Branch: branch, Tools: []string{"open_pr", "push_branch"}}
	if err := g.RenewRun(t.Context(), grant); err != nil {
		t.Fatalf("renew run %d: %v", run, err)
	}
	return <-done
}

// readOnly makes path read-only until the test ends, so nothing new can be written in it.
func readOnly(t *testing.T, path string) {
	t.Helper()
	if err := os.Chmod(path, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o700) })
}

func TestGateway_RefusesARunWhoseGrantCouldNotBeKept(t *testing.T) {
	t.Parallel()

	// Given a gateway whose home folder cannot be written, and the engine granting run 7 there
	r := newRestartable(t)
	server := r.start(t)
	engine := engineClient(t, server)
	readOnly(t, r.grantsDir())
	_, grantErr := engine.GrantRun(t.Context(), commentGrant)

	// When the run comments on its PR
	err := engine.ForRun(grantedRun).
		CreateComment(t.Context(), widgets, grantedPR, "Looks good")

	// Then the grant failed, and the comment is refused before reaching GitHub
	if grantErr == nil {
		t.Error("GrantRun = nil, want the failure to keep the grant")
	}
	if err == nil {
		t.Error("CreateComment = nil, want it refused")
	}
	if n := r.calls.Load(); n != 0 {
		t.Errorf("the stand-in GitHub got %d requests, want none", n)
	}
}

func TestGateway_RefusesAnEndedRunAfterARestartWhenItsGrantsFolderCouldNotBeWritten(t *testing.T) {
	t.Parallel()

	// Given run 7 granted at a gateway, ended there while its folder of grants could not be written, and a new gateway
	// over the same home folder once it can
	r := newRestartable(t)
	before := r.start(t)
	engine := engineClient(t, before)
	if _, err := engine.GrantRun(t.Context(), commentGrant); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(r.grantsDir(), 0o500); err != nil {
		t.Fatal(err)
	}
	endErr := engine.EndRun(t.Context(), grantedRun)
	if err := os.Chmod(r.grantsDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	after := r.start(t)

	// When the run comments on its PR through the new gateway
	err := engineClient(t, after).ForRun(grantedRun).
		CreateComment(t.Context(), widgets, grantedPR, "Looks good")

	// Then the end was kept, and the comment is refused as not granted before reaching GitHub
	if endErr != nil {
		t.Errorf("EndRun = %v, want nil", endErr)
	}
	var refused *gateway.NotGrantedError
	if !errors.As(err, &refused) {
		t.Errorf("err = %v, want a *gateway.NotGrantedError", err)
	}
	if n := r.calls.Load(); n != 0 {
		t.Errorf("the stand-in GitHub got %d requests, want none", n)
	}
}

func TestHandler_LetsAnotherRunsGitFetchInFirstAfterARestartThatFollowedAnEndThatCouldNotBeWritten(t *testing.T) {
	t.Parallel()

	// Given runs 1 and 2 granted repo at copies, run 1 ended while the folder of grants could not be written, and new
	// copies over the same home folder once it can
	gh, _ := newGitHub(t)
	config := gateway.CopiesConfig{Dir: t.TempDir(), URL: func(string) string { return gh.path(repo) }}
	before := newGateway(t, config)
	grantRun(t, before, 1)
	grantRun(t, before, 2)
	grants := filepath.Join(config.Dir, ".run-grants")
	if err := os.Chmod(grants, 0o500); err != nil {
		t.Fatal(err)
	}
	_ = before.EndRun(t.Context(), 1)
	if err := os.Chmod(grants, 0o700); err != nil {
		t.Fatal(err)
	}
	after := newGateway(t, config)

	// When run 2's git starts a fetch with its key at the new copies, before any other action of the run, and the
	// engine renews the run's grant while it waits
	rec := fetchStartRenewedMeanwhile(t, after, before.RunAuthorization(2), 2)

	// Then the fetch is served
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d %q, want 200", rec.Code, rec.Body.String())
	}
}

func TestGateway_RefusesARunWhoseEndCouldNotBeKept(t *testing.T) {
	t.Parallel()

	// Given run 7 granted at a gateway, and ended there while neither its file nor its folder of grants can be written
	r := newRestartable(t)
	server := r.start(t)
	engine := engineClient(t, server)
	if _, err := engine.GrantRun(t.Context(), commentGrant); err != nil {
		t.Fatal(err)
	}
	readOnly(t, filepath.Join(r.grantsDir(), strconv.FormatInt(grantedRun, 10)+".json"))
	readOnly(t, r.grantsDir())
	endErr := engine.EndRun(t.Context(), grantedRun)

	// When the run comments on its PR
	err := engine.ForRun(grantedRun).
		CreateComment(t.Context(), widgets, grantedPR, "Looks good")

	// Then the end failed to be kept, and the comment is refused as not granted before reaching GitHub
	if endErr == nil {
		t.Error("EndRun = nil, want the failure to keep the end")
	}
	var refused *gateway.NotGrantedError
	if !errors.As(err, &refused) {
		t.Errorf("err = %v, want a *gateway.NotGrantedError", err)
	}
	if n := r.calls.Load(); n != 0 {
		t.Errorf("the stand-in GitHub got %d requests, want none", n)
	}
}

func TestClient_EndAllRunsRefusesEveryRunTheGatewayKeptAcrossARestart(t *testing.T) {
	t.Parallel()

	// Given runs 7 and 8 granted at a gateway, and a new gateway over the same home folder
	r := newRestartable(t)
	before := r.start(t)
	for _, id := range []int64{grantedRun, grantedRun + 1} {
		grant := commentGrant
		grant.RunID = id
		if _, err := engineClient(t, before).GrantRun(t.Context(), grant); err != nil {
			t.Fatal(err)
		}
	}
	after := r.start(t)
	engine := engineClient(t, after)

	// When the engine ends every run at the new gateway
	endErr := engine.EndAllRuns(t.Context(), nil)

	// Then both runs' comments are refused as not granted before reaching GitHub
	if endErr != nil {
		t.Fatalf("EndAllRuns = %v", endErr)
	}
	for _, id := range []int64{grantedRun, grantedRun + 1} {
		err := engine.ForRun(id).
			CreateComment(t.Context(), widgets, grantedPR, "Looks good")
		var refused *gateway.NotGrantedError
		if !errors.As(err, &refused) {
			t.Errorf("run %d: err = %v, want a *gateway.NotGrantedError", id, err)
		}
	}
	if n := r.calls.Load(); n != 0 {
		t.Errorf("the stand-in GitHub got %d requests, want none", n)
	}
}

func TestClient_EndAllRunsKeepsTheGrantsOfTheRunsItIsToldToKeep(t *testing.T) {
	t.Parallel()

	// Given runs 7 and 8 granted at a gateway, and a new gateway over the same home folder
	r := newRestartable(t)
	before := r.start(t)
	for _, id := range []int64{grantedRun, grantedRun + 1} {
		grant := commentGrant
		grant.RunID = id
		if _, err := engineClient(t, before).GrantRun(t.Context(), grant); err != nil {
			t.Fatal(err)
		}
	}
	after := r.start(t)
	engine := engineClient(t, after)

	// When the engine ends every run at the new gateway but run 7, and renews run 7
	if err := engine.EndAllRuns(t.Context(), []int64{grantedRun}); err != nil {
		t.Fatalf("EndAllRuns = %v", err)
	}
	if _, err := engine.RenewRun(t.Context(), commentGrant); err != nil {
		t.Fatalf("RenewRun = %v", err)
	}

	// Then run 7's renewal holds and run 8's comment is refused as not granted
	err := engine.ForRun(grantedRun+1).CreateComment(t.Context(), widgets, grantedPR, "Looks good")
	var refused *gateway.NotGrantedError
	if !errors.As(err, &refused) {
		t.Errorf("run 8: err = %v, want a *gateway.NotGrantedError", err)
	}
}

func TestClient_RenewRunKeepsTheGrantTheGatewayHolds(t *testing.T) {
	t.Parallel()

	// Given run 7 granted PR #5 at a gateway
	r := newRestartable(t)
	server := r.start(t)
	engine := engineClient(t, server)
	if _, err := engine.GrantRun(t.Context(), commentGrant); err != nil {
		t.Fatal(err)
	}

	// When the engine renews run 7's grant with PR #9
	renewed := commentGrant
	renewed.PR = 9
	if _, err := engine.RenewRun(t.Context(), renewed); err != nil {
		t.Fatalf("RenewRun = %v, want it taken", err)
	}

	// Then a comment on PR #5 still reaches GitHub
	err := engine.ForRun(grantedRun).
		CreateComment(t.Context(), widgets, grantedPR, "Looks good")
	if err != nil {
		t.Errorf("CreateComment = %v, want it done", err)
	}
}

// endUnkept grants run 7 at a gateway over r and ends it there while neither its file nor its folder of grants can be
// written, then lets both be written again.
func endUnkept(t *testing.T, r restartable) *gateway.Server {
	t.Helper()
	server := r.start(t)
	engine := engineClient(t, server)
	if _, err := engine.GrantRun(t.Context(), commentGrant); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(r.grantsDir(), strconv.FormatInt(grantedRun, 10)+".json")
	for _, p := range []string{file, r.grantsDir()} {
		if err := os.Chmod(p, 0o500); err != nil {
			t.Fatal(err)
		}
	}
	if err := engine.EndRun(t.Context(), grantedRun); err == nil {
		t.Fatal("EndRun = nil, want the failure to keep the end")
	}
	for _, p := range []string{r.grantsDir(), file} {
		if err := os.Chmod(p, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return server
}

func TestGateway_RefusesTheFirstCommentOfARunWhoseEndCouldNotBeKeptAfterARestart(t *testing.T) {
	t.Parallel()

	// Given run 7 ended at a gateway that could write neither its file nor its folder of grants, and a new gateway over
	// the same home folder, before the engine sends the end again
	r := newRestartable(t)
	endUnkept(t, r)
	after := r.start(t)

	// When the run's old key comments on its PR, as the new gateway's first request
	err := engineClient(t, after).ForRun(grantedRun).
		CreateComment(t.Context(), widgets, grantedPR, "Looks good")

	// Then the comment is refused before reaching GitHub
	if err == nil {
		t.Error("CreateComment = nil, want it refused")
	}
	if n := r.calls.Load(); n != 0 {
		t.Errorf("the stand-in GitHub got %d requests, want none", n)
	}
}

func TestGateway_RefusesTheFirstFetchOfARunWhoseEndCouldNotBeKeptAfterARestart(t *testing.T) {
	t.Parallel()

	// Given run 7 ended at a gateway that could write neither its file nor its folder of grants, and new copies over
	// the same home folder that wait briefly for the engine's renewal, which does not come
	r := newRestartable(t)
	before := endUnkept(t, r)
	after, err := gateway.NewCopies(gateway.CopiesConfig{
		Dir: r.home, URL: func(repo string) string { return r.standIn.URL + "/" + repo + ".git" },
		RestoredWait: 10 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}

	// When the run's git starts a fetch with its old key, as the new copies' first request
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet,
		"http://localhost"+gateway.GitPrefix+widgets+".git/info/refs?service=git-upload-pack", nil)
	req.Header.Set("Authorization", before.Copies().RunAuthorization(grantedRun))
	rec := httptest.NewRecorder()
	gateway.ServerOf(after).ServeHTTP(rec, req)

	// Then it is not served, and GitHub got nothing
	if rec.Code == http.StatusOK {
		t.Errorf("status = %d, want a refusal", rec.Code)
	}
	if n := r.calls.Load(); n != 0 {
		t.Errorf("the stand-in GitHub got %d requests, want none", n)
	}
}

func TestNew_RemovesTheTemporaryFileOfAGrantWhoseWriteWasCutOff(t *testing.T) {
	t.Parallel()

	// Given a gateway's home folder holding the temporary file of a grant's write that a crash cut off
	r := newRestartable(t)
	r.start(t)
	leftover := filepath.Join(r.grantsDir(), ".grant-123")
	if err := os.WriteFile(leftover, []byte(`{"grant":`), 0o600); err != nil {
		t.Fatal(err)
	}

	// When a new gateway starts over the same home folder
	r.start(t)

	// Then the temporary file is gone
	if _, err := os.Stat(leftover); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("stat the leftover = %v, want it gone", err)
	}
}
