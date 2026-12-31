package gateway_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/gateway"
)

// jobGateway serves a gateway in front of the GitHub api, keeping copies of the repos placeOf names, and answers the
// engine's client of it, which sends through a board of gateway jobs the gateway pulls, and its URL for git.
func jobGateway(t *testing.T, api http.Handler, placeOf func(string) string) (*gateway.Client, string) {
	t.Helper()
	standIn := httptest.NewServer(api)
	t.Cleanup(standIn.Close)
	gw, err := gateway.New(gateway.Tokens{GitHubURL: standIn.URL, Main: staticTokenSource("key")}, gateway.Settings{},
		gateway.CopiesConfig{Dir: t.TempDir(), URL: placeOf}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	served := httptest.NewServer(gw)
	t.Cleanup(served.Close)
	client, jobs, _ := jobBoard(t, gw)
	pull(t, gw, takerAt(jobs, jobs.URL))
	return client, served.URL
}

func anyPlace(repo string) string { return "https://github.invalid/" + repo + ".git" }

// commentGrantOf grants run PR #5 of acme/widgets with comment_pr.
func commentGrantOf(run int64) factory.RunGrant {
	return factory.RunGrant{RunID: run, Repo: widgets, PR: grantedPR, Tools: []string{"comment_pr"}}
}

// event is what happened in a run's name, in the order of a shared log.
type event struct {
	what string
	run  int64
}

type eventLog struct {
	mu     sync.Mutex
	events []event
}

func (l *eventLog) add(what string, run int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.events = append(l.events, event{what: what, run: run})
}

// at is the place in l of the first event what of run, -1 when none.
func (l *eventLog) at(what string, run int64) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i, e := range l.events {
		if e == (event{what: what, run: run}) {
			return i
		}
	}
	return -1
}

// commentsByRun is a GitHub taking comments whose body is a run's id, logging when each reaches it and when it answers.
func commentsByRun(log *eventLog) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Body string `json:"body"`
		}
		data, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(data, &body)
		run, _ := strconv.ParseInt(body.Body, 10, 64)
		log.add("reached", run)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"id":1}`)
		log.add("answered", run)
	})
}

func TestClient_EndRunLetsNoActionInTheRunsNameReachGitHubAfterItReturns(t *testing.T) {
	// Given a gateway pulling jobs in front of a GitHub that logs each run's comment
	log := &eventLog{}
	client, _ := jobGateway(t, commentsByRun(log), anyPlace)

	for run := int64(1); run <= 200; run++ {
		// Given run granted to comment on PR #5
		if _, err := client.GrantRun(t.Context(), commentGrantOf(run)); err != nil {
			t.Fatal(err)
		}

		// When the engine ends the run and comments in its name at the same moment
		commented := make(chan error, 1)
		start := make(chan struct{})
		go func() {
			<-start
			commented <- client.ForRun(run).CreateComment(t.Context(), widgets, grantedPR, strconv.FormatInt(run, 10))
		}()
		close(start)
		if err := client.EndRun(t.Context(), run); err != nil {
			t.Fatalf("EndRun(%d) = %v", run, err)
		}
		log.add("ended", run)
		err := <-commented

		// Then the comment was answered by GitHub before EndRun returned, or refused as not granted without reaching it
		var refused *gateway.NotGrantedError
		reached, answered, ended := log.at("reached", run), log.at("answered", run), log.at("ended", run)
		switch {
		case err == nil && (answered < 0 || answered > ended):
			t.Errorf("run %d: the comment was answered at %d, after EndRun returned at %d", run, answered, ended)
		case err != nil && (!errors.As(err, &refused) || refused.Run != run):
			t.Errorf("run %d: CreateComment = %v, want nil or a *gateway.NotGrantedError of the run", run, err)
		case err != nil && reached >= 0:
			t.Errorf("run %d: the refused comment reached GitHub", run)
		case reached > ended:
			t.Errorf("run %d: the comment reached GitHub at %d, after EndRun returned at %d", run, reached, ended)
		}
	}
}

func TestClient_CarriesOutAnotherRunsGrantAndActionWhileARunsActionIsHeldAtGitHub(t *testing.T) {
	// Given a gateway pulling jobs in front of a GitHub that holds run 1's comment on issue 5
	arrived := make(chan string, 2)
	hold := make(chan struct{})
	standIn, _ := comments(t, arrived, hold)
	client, _ := jobGateway(t, standIn.Config.Handler, anyPlace)
	if _, err := client.GrantRun(t.Context(), commentGrantOf(1)); err != nil {
		t.Fatal(err)
	}
	slow := make(chan error, 1)
	go func() { slow <- client.ForRun(1).CreateComment(t.Context(), widgets, grantedPR, "slow") }()
	if number := <-arrived; number != "5" {
		t.Fatalf("GitHub got a comment on %s first, want 5", number)
	}
	defer close(hold)

	// When the engine grants run 2 PR #6 and comments on it in run 2's name
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	grant := factory.RunGrant{RunID: 2, Repo: widgets, PR: 6, Tools: []string{"comment_pr"}}
	_, grantErr := client.GrantRun(ctx, grant)
	err := client.ForRun(2).CreateComment(ctx, widgets, 6, "quick")

	// Then both are answered while run 1's comment is still held
	select {
	case err := <-slow:
		t.Fatalf("run 1's comment was answered (%v) before it was let go", err)
	default:
	}
	if grantErr != nil || err != nil {
		t.Errorf("GrantRun = %v and CreateComment = %v, want nil and nil", grantErr, err)
	}
}

func TestClient_PushRefusesACommitTheRunDidNotHandIn(t *testing.T) {
	// Given a gateway pulling jobs whose GitHub is a folder of bare repos, with run 1 granted acme/widget's branch
	gh, clone := newGitHub(t)
	client, _ := jobGateway(t, http.NotFoundHandler(), gh.path)
	grant := factory.RunGrant{RunID: 1, Repo: repo, Branch: branch, Tools: []string{"push_branch"}}
	if _, err := client.GrantRun(t.Context(), grant); err != nil {
		t.Fatal(err)
	}
	sha := commit(t, clone, "never handed in")

	// When the engine pushes a commit the run never handed in
	err := client.Push(t.Context(), repo, 1, ref, branch, sha)

	// Then it is refused as not the run's, and GitHub's branch is not made
	var notRun *factory.NotRunCommitError
	if !errors.As(err, &notRun) || notRun.RunID != 1 || notRun.Commit != sha {
		t.Errorf("Push = %v, want a *factory.NotRunCommitError of run 1 and %s", err, sha)
	}
	if strings.Contains(gh.refs(t), "refs/heads/"+branch) {
		t.Errorf("GitHub has %s, want it not pushed", branch)
	}
}

func TestClient_PushesACommitTheRunHandedInWithTheAuthorizationItsGrantAnswered(t *testing.T) {
	// Given a gateway pulling jobs whose GitHub is a folder of bare repos, and run 1's commit handed in to its copy
	// with the Authorization its grant answered
	gh, clone := newGitHub(t)
	client, served := jobGateway(t, http.NotFoundHandler(), gh.path)
	grant := factory.RunGrant{RunID: 1, Repo: repo, Branch: branch, Tools: []string{"push_branch"}}
	authorization, err := client.GrantRun(t.Context(), grant)
	if err != nil {
		t.Fatal(err)
	}
	sha := commit(t, clone, "the run's work")
	url := served + strings.TrimSuffix(gateway.GitPrefix, "/") + "/" + repo + ".git"
	gitIn(t, clone, "-c", "http.extraHeader=Authorization: "+authorization, "push", "--quiet", url,
		sha+":"+gateway.RunPlace(1)+"work")

	// When the engine pushes it
	err = client.Push(t.Context(), repo, 1, ref, branch, sha)

	// Then GitHub's branch is at the commit
	if err != nil || !strings.Contains(gh.refs(t), "refs/heads/"+branch+" "+sha) {
		t.Errorf("Push = %v with GitHub's refs\n%s\nwant nil and %s at %s", err, gh.refs(t), branch, sha)
	}
}

func TestClient_PushRefusesABranchThatIsNotTheWorkItemsOwn(t *testing.T) {
	// Given a gateway pulling jobs, with run 1 granted acme/widget's branch
	gh, _ := newGitHub(t)
	client, _ := jobGateway(t, http.NotFoundHandler(), gh.path)
	grant := factory.RunGrant{RunID: 1, Repo: repo, Branch: branch, Tools: []string{"push_branch"}}
	if _, err := client.GrantRun(t.Context(), grant); err != nil {
		t.Fatal(err)
	}

	// When the engine pushes main as G-1's branch
	err := client.Push(t.Context(), repo, 1, ref, "main", "abc123")

	// Then it is refused as not the work item's branch
	var notOwn *factory.NotWorkItemBranchError
	if !errors.As(err, &notOwn) || notOwn.Branch != "main" || notOwn.Ref != ref {
		t.Errorf("Push = %v, want a *factory.NotWorkItemBranchError of main and %s", err, ref)
	}
}

func TestClient_AllowsToolFollowsTheRunsGrantThroughTheJob(t *testing.T) {
	// Given a gateway pulling jobs, with run 7 granted srv/read
	client, _ := jobGateway(t, http.NotFoundHandler(), anyPlace)
	grant := factory.RunGrant{RunID: grantedRun, Repo: widgets, Tools: []string{"srv/read"}}
	if _, err := client.GrantRun(t.Context(), grant); err != nil {
		t.Fatal(err)
	}

	// When the engine checks the granted tool and another of the server
	allowed := client.AllowsTool(t.Context(), grantedRun, "srv", "read")
	other := client.AllowsTool(t.Context(), grantedRun, "srv", "write")

	// Then the granted one is allowed and the other refused, naming the run and the tool
	var refused *gateway.NotGrantedError
	if allowed != nil || !errors.As(other, &refused) || refused.Run != grantedRun ||
		!strings.Contains(other.Error(), "srv/write") {
		t.Errorf("AllowsTool = %v and %v, want nil and a *gateway.NotGrantedError of run 7 naming srv/write", allowed,
			other)
	}
}

func TestClient_AllowsToolRefusesARunThatEnded(t *testing.T) {
	// Given a gateway pulling jobs, with run 7 granted srv/read and then ended
	client, _ := jobGateway(t, http.NotFoundHandler(), anyPlace)
	grant := factory.RunGrant{RunID: grantedRun, Repo: widgets, Tools: []string{"srv/read"}}
	if _, err := client.GrantRun(t.Context(), grant); err != nil {
		t.Fatal(err)
	}
	if err := client.EndRun(t.Context(), grantedRun); err != nil {
		t.Fatal(err)
	}

	// When the engine checks srv/read
	err := client.AllowsTool(t.Context(), grantedRun, "srv", "read")

	// Then it is refused as not granted
	var refused *gateway.NotGrantedError
	if !errors.As(err, &refused) || refused.Run != grantedRun {
		t.Errorf("AllowsTool = %v, want a *gateway.NotGrantedError of run 7", err)
	}
}

func TestClient_ReadsOriginsDefaultBranchThroughTheCopy(t *testing.T) {
	// Given a gateway pulling jobs whose GitHub is a folder of bare repos, acme/widget's HEAD at main
	gh, _ := newGitHub(t)
	client, _ := jobGateway(t, http.NotFoundHandler(), gh.path)

	// When the engine reads origin's default branch
	got, err := client.OriginDefaultBranch(t.Context(), repo)

	// Then it is main
	if err != nil || got != "main" {
		t.Errorf("OriginDefaultBranch = %q, %v, want main", got, err)
	}
}
