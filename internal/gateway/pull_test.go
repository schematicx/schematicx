package gateway_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/gateway"
	"github.com/schematicx/schematicx/internal/gatewayjobs"
)

const jobsKey = "jobs-key"

// jobBoard is a client of gw that sends through a board of gateway jobs, the board's server, and the board.
func jobBoard(t *testing.T, gw *gateway.Server) (*gateway.Client, *httptest.Server, *gatewayjobs.Board) {
	t.Helper()
	board := gatewayjobs.NewBoard()
	served := httptest.NewServer(gatewayjobs.NewHandler(board, jobsKey, slog.New(slog.DiscardHandler)))
	t.Cleanup(func() {
		board.Close()
		served.Close()
	})
	return gw.Client(board), served, board
}

func takerAt(server *httptest.Server, url string) *gatewayjobs.Taker {
	return &gatewayjobs.Taker{BaseURL: url, Key: jobsKey, HTTP: server.Client(), RetryWait: time.Millisecond}
}

// pull runs gw.Pull with taker until the test ends, or until the stop it gives is called, which waits for Pull to
// return.
func pull(t *testing.T, gw *gateway.Server, taker gateway.JobTaker) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	pulled := make(chan error, 1)
	go func() { pulled <- gw.Pull(ctx, taker) }()
	stop = sync.OnceFunc(func() {
		cancel()
		if err := <-pulled; err != nil {
			t.Errorf("Pull = %v", err)
		}
	})
	t.Cleanup(stop)
	return stop
}

func newPullServer(t *testing.T, gh *httptest.Server) *gateway.Server {
	t.Helper()
	gw, err := gateway.NewServer(githubClient(gh), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return gw
}

// comments is a GitHub taking comments on any issue, counting them, that first sends each comment's issue number
// to arrived and then waits for hold to answer when the comment is on issue 5.
func comments(t *testing.T, arrived chan<- string, hold <-chan struct{}) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var posted atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		number, ok := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, "/repos/acme/widgets/issues/"), "/comments")
		if r.Method != http.MethodPost || !ok {
			http.NotFound(w, r)
			return
		}
		posted.Add(1)
		if arrived != nil {
			arrived <- number
		}
		if number == "5" {
			<-hold
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"id":1}`)
	}))
	t.Cleanup(server.Close)
	return server, &posted
}

func TestPull_AnswersASecondJobWhileGitHubStillHoldsTheFirst(t *testing.T) {
	// Given a gateway pulling jobs, in front of a GitHub that holds a comment on issue 5 and the engine waiting on one
	arrived := make(chan string, 2)
	hold := make(chan struct{})
	standin, _ := comments(t, arrived, hold)
	gw := newPullServer(t, standin)
	client, served, _ := jobBoard(t, gw)
	pull(t, gw, takerAt(served, served.URL))
	first := make(chan error, 1)
	go func() { first <- client.CreateComment(t.Context(), "acme/widgets", 5, "slow") }()
	if number := <-arrived; number != "5" {
		t.Fatalf("GitHub got a comment on %s first, want 5", number)
	}
	defer close(hold)

	// When the engine comments on issue 6
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	err := client.CreateComment(ctx, "acme/widgets", 6, "quick")

	// Then that comment is answered while the first is still held
	select {
	case err := <-first:
		t.Fatalf("the first comment was answered (%v) before it was let go", err)
	default:
	}
	if err != nil {
		t.Errorf("CreateComment on 6 = %v, want nil", err)
	}
}

// losingFirstJob stands between the gateway's Taker and the board at target: it carries the first take that gets a
// job to the board and breaks the connection instead of passing its answer on.
func losingFirstJob(t *testing.T, target string) *httptest.Server {
	t.Helper()
	to, err := url.Parse(target)
	if err != nil {
		t.Fatal(err)
	}
	var lost atomic.Bool
	errCut := errors.New("answer cut off")
	proxy := httputil.NewSingleHostReverseProxy(to)
	proxy.ModifyResponse = func(resp *http.Response) error {
		if resp.StatusCode == http.StatusOK && strings.HasSuffix(resp.Request.URL.Path, "/take") &&
			lost.CompareAndSwap(false, true) {
			_, _ = io.Copy(io.Discard, resp.Body)
			return errCut
		}
		return nil
	}
	proxy.ErrorHandler = func(http.ResponseWriter, *http.Request, error) { panic(http.ErrAbortHandler) }
	server := httptest.NewServer(proxy)
	t.Cleanup(server.Close)
	return server
}

func TestPull_CarriesOutAWriteOnceWhenItsTakesAnswerIsLost(t *testing.T) {
	// Given a gateway pulling jobs through a proxy that loses the answer to the first take that gets a job
	standin, posted := comments(t, nil, nil)
	gw := newPullServer(t, standin)
	client, served, _ := jobBoard(t, gw)
	proxy := losingFirstJob(t, served.URL)
	pull(t, gw, takerAt(proxy, proxy.URL))

	// When the engine comments on issue 6
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	err := client.CreateComment(ctx, "acme/widgets", 6, "once")

	// Then the comment is posted once and the engine gets its answer
	if err != nil || posted.Load() != 1 {
		t.Errorf("CreateComment = %v after %d posts, want nil after 1", err, posted.Load())
	}
}

// twice gives each job its taker gives two times over, and closes gaveAgain once Pull asks for a take after the second.
type twice struct {
	*gatewayjobs.Taker
	again     *gatewayjobs.Job
	gaveAgain chan struct{}
	given     bool
}

func (tw *twice) Take(ctx context.Context) (gatewayjobs.Job, bool, error) {
	if tw.again != nil {
		j := *tw.again
		tw.again = nil
		return j, true, nil
	}
	if tw.given && tw.gaveAgain != nil {
		close(tw.gaveAgain)
		tw.gaveAgain = nil
	}
	j, ok, err := tw.Taker.Take(ctx)
	if ok {
		tw.again = &j
		tw.given = true
	}
	return j, ok, err
}

func TestPull_CarriesOutAJobGivenAgainOnce(t *testing.T) {
	// Given a gateway pulling jobs from a taker that gives each job two times, in front of a GitHub that holds a comment
	// on issue 5 until both are given
	hold := make(chan struct{})
	standin, posted := comments(t, nil, hold)
	gw := newPullServer(t, standin)
	client, served, _ := jobBoard(t, gw)
	tw := &twice{Taker: takerAt(served, served.URL), gaveAgain: make(chan struct{})}
	gaveAgain := tw.gaveAgain
	stop := pull(t, gw, tw)
	go func() {
		<-gaveAgain
		close(hold)
	}()

	// When the engine comments on issue 5, and the gateway has stopped and every job it started has ended
	err := client.CreateComment(t.Context(), "acme/widgets", 5, "once")
	stop()

	// Then the comment is posted once and the engine gets its answer
	if err != nil || posted.Load() != 1 {
		t.Errorf("CreateComment = %v after %d posts, want nil after 1", err, posted.Load())
	}
}

// refusingFirstAnswer refuses the first answer Pull hands in, as the engine does one over its size limit.
type refusingFirstAnswer struct {
	*gatewayjobs.Taker
	refused atomic.Bool
}

func (r *refusingFirstAnswer) Answer(ctx context.Context, job gatewayjobs.Job, a gatewayjobs.Answer) (bool, error) {
	if r.refused.CompareAndSwap(false, true) {
		return false, fmt.Errorf("%w: answered 413", gatewayjobs.ErrCallRefused)
	}
	return r.Taker.Answer(ctx, job, a)
}

func TestPull_AnswersAJobWhoseAnswerTheEngineRefusedAsAnUnknownOutcome(t *testing.T) {
	// Given a gateway pulling jobs from a taker whose engine refuses the first answer
	standin, _ := comments(t, nil, nil)
	gw := newPullServer(t, standin)
	client, served, _ := jobBoard(t, gw)
	pull(t, gw, &refusingFirstAnswer{Taker: takerAt(served, served.URL)})

	// When the engine comments on issue 6, waiting without a limit
	done := make(chan error, 1)
	go func() { done <- client.CreateComment(context.WithoutCancel(t.Context()), "acme/widgets", 6, "big") }()

	// Then it is answered that the comment's outcome is unknown
	var err error
	select {
	case err = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the comment was never answered")
	}
	var unknown *gateway.OutcomeUnknownError
	if !errors.As(err, &unknown) {
		t.Errorf("CreateComment = %v, want *gateway.OutcomeUnknownError", err)
	}
}

func TestPull_EndsAJobAtGitHubOnceItsCallerStopsWaiting(t *testing.T) {
	// Given a gateway pulling jobs in front of a GitHub that never answers, telling when a request's context ends
	cancelled := make(chan struct{})
	var once sync.Once
	standin := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		// The server notices a client gone only once the request's body is read.
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
		once.Do(func() { close(cancelled) })
	}))
	t.Cleanup(standin.Close)
	gw := newPullServer(t, standin)
	client, served, _ := jobBoard(t, gw)
	pull(t, gw, takerAt(served, served.URL))

	// When the engine comments on issue 6 under a context that ends after 200ms
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	_ = client.CreateComment(ctx, "acme/widgets", 6, "slow")

	// Then GitHub's request is ended too
	select {
	case <-cancelled:
	case <-time.After(5 * time.Second):
		t.Error("GitHub's request was still open 5s after its caller stopped waiting")
	}
}

// stalling is a GitHub that never answers, closing arrived once a request comes and ended once its context ends.
func stalling(t *testing.T) (gh *httptest.Server, arrived, ended <-chan struct{}) {
	t.Helper()
	came, gone := make(chan struct{}), make(chan struct{})
	var cameOnce, goneOnce sync.Once
	gh = httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		// The server notices a client gone only once the request's body is read.
		_, _ = io.Copy(io.Discard, r.Body)
		cameOnce.Do(func() { close(came) })
		<-r.Context().Done()
		goneOnce.Do(func() { close(gone) })
	}))
	t.Cleanup(gh.Close)
	return gh, came, gone
}

func TestPull_EndsAJobAtGitHubOnceItsCallerWithoutATimeLimitStopsWaiting(t *testing.T) {
	// Given a gateway pulling jobs in front of a GitHub that never answers, holding a comment the engine sent with no
	// time limit
	standin, arrived, ended := stalling(t)
	gw := newPullServer(t, standin)
	client, served, _ := jobBoard(t, gw)
	pull(t, gw, takerAt(served, served.URL))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	sent := make(chan struct{})
	go func() {
		defer close(sent)
		_ = client.CreateComment(ctx, "acme/widgets", 6, "slow")
	}()
	<-arrived

	// When the engine stops waiting for it
	cancel()
	<-sent

	// Then GitHub's request is ended too
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Error("GitHub's request was still open 5s after its caller stopped waiting")
	}
}

func TestPull_EndsTheJobsItStartedWhenItStops(t *testing.T) {
	// Given a gateway pulling jobs in front of a GitHub that never answers, holding a comment the engine waits for
	standin, arrived, ended := stalling(t)
	gw := newPullServer(t, standin)
	client, served, _ := jobBoard(t, gw)
	stop := pull(t, gw, takerAt(served, served.URL))
	go func() { _ = client.CreateComment(t.Context(), "acme/widgets", 6, "slow") }()
	<-arrived

	// When the gateway stops pulling
	stopped := make(chan struct{})
	go func() {
		stop()
		close(stopped)
	}()

	// Then GitHub's request is ended, and Pull returns
	for _, c := range []struct {
		name string
		done <-chan struct{}
	}{{"GitHub's request", ended}, {"Pull", stopped}} {
		select {
		case <-c.done:
		case <-time.After(5 * time.Second):
			t.Errorf("%s had not ended 5s after the gateway stopped pulling", c.name)
		}
	}
}

func TestClient_AnswersAWriteTheGatewayTookAndDidNotAnswerAsAnUnknownOutcome(t *testing.T) {
	// Given a gateway that takes the engine's jobs and answers none
	standin, _ := comments(t, nil, nil)
	client, served, _ := jobBoard(t, newPullServer(t, standin))
	taken := make(chan struct{})
	go func() {
		defer close(taken)
		_, _, _ = takerAt(served, served.URL).Take(t.Context())
	}()

	// When the engine comments under a context that ends after the comment was taken
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		<-taken
		cancel()
	}()
	err := client.CreateComment(ctx, "acme/widgets", 6, "lost")

	// Then the outcome is unknown
	var unknown *gateway.OutcomeUnknownError
	if !errors.As(err, &unknown) {
		t.Errorf("CreateComment = %v, want *gateway.OutcomeUnknownError", err)
	}
}

func TestClient_AnswersAWriteTheGatewayNeverTookAsNotSent(t *testing.T) {
	// Given a board no gateway takes jobs from
	standin, _ := comments(t, nil, nil)
	client, _, _ := jobBoard(t, newPullServer(t, standin))

	// When the engine comments under a context that ends
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	err := client.CreateComment(ctx, "acme/widgets", 6, "never")

	// Then nothing was sent, and the outcome is not unknown
	var unknown *gateway.OutcomeUnknownError
	if errors.As(err, &unknown) || !errors.Is(err, gatewayjobs.ErrNotSent) {
		t.Errorf("CreateComment = %v, want gatewayjobs.ErrNotSent and no *gateway.OutcomeUnknownError", err)
	}
}

func TestPull_RefusesAJobWithoutTheGatewaysKey(t *testing.T) {
	// Given a gateway pulling jobs in front of GitHub, and a client of its board holding no key of the gateway
	standin, posted := comments(t, nil, nil)
	gw := newPullServer(t, standin)
	_, served, board := jobBoard(t, gw)
	pull(t, gw, takerAt(served, served.URL))
	forged := gateway.KeylessClient(board)

	// When that client comments on issue 6
	err := forged.CreateComment(t.Context(), "acme/widgets", 6, "forged")

	// Then the gateway refuses the key, and nothing reaches GitHub
	if !errors.Is(err, gateway.ErrKeyRefused) || posted.Load() != 0 {
		t.Errorf("CreateComment = %v after %d posts, want gateway.ErrKeyRefused after none", err, posted.Load())
	}
}

// givingOne gives job once, then waits for ctx to end, and sends each answer handed in to answers.
type givingOne struct {
	job     gatewayjobs.Job
	given   atomic.Bool
	answers chan gatewayjobs.Answer
}

func (g *givingOne) Announce(context.Context, gatewayjobs.Settings) error { return nil }

func (g *givingOne) Take(ctx context.Context) (gatewayjobs.Job, bool, error) {
	if g.given.CompareAndSwap(false, true) {
		return g.job, true, nil
	}
	<-ctx.Done()
	return gatewayjobs.Job{}, false, nil
}

func (g *givingOne) Wanted(ctx context.Context, _ gatewayjobs.Job) (bool, error) {
	<-ctx.Done()
	return true, ctx.Err()
}

func (g *givingOne) Answer(_ context.Context, _ gatewayjobs.Job, a gatewayjobs.Answer) (bool, error) {
	g.answers <- a
	return true, nil
}

func TestPull_AnswersAJobWhoseHandlerPanicsAsAnUnknownOutcome(t *testing.T) {
	// Given a gateway whose handler of GET /gateway/v1/panic panics
	gw, err := gateway.NewServerPanicking()
	if err != nil {
		t.Fatal(err)
	}
	taker := &givingOne{
		job:     gateway.EngineJob(gw, 1, http.MethodGet, "/gateway/v1/panic"),
		answers: make(chan gatewayjobs.Answer, 1),
	}

	// When it pulls a job of that endpoint
	pull(t, gw, taker)

	// Then the job is answered that its outcome is unknown
	select {
	case a := <-taker.answers:
		if !strings.Contains(string(a.Body), `"kind":"outcome_unknown"`) {
			t.Errorf("answer = %d %s, want an outcome_unknown error", a.Status, a.Body)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the job was never answered")
	}
}

func TestPull_AnnouncesTheGatewaysIdentitiesInTheirOrderMayMergeAndReposBeforeTakingJobs(t *testing.T) {
	// Given a gateway holding identities zeta and alpha, written in that order, that may merge acme/widgets and serves
	// acme/widgets and acme/gadgets, and a board whose handler sends what is announced to it to a channel
	t.Setenv("ZETA_TOKEN", "ghp_zeta")
	t.Setenv("ALPHA_TOKEN", "ghp_alpha")
	gw, err := gateway.New(gateway.Tokens{GitHubURL: "http://127.0.0.1:1", Main: staticTokenSource("t")},
		gateway.Settings{
			Identities: map[string]config.Identity{
				"alpha": {TokenEnv: "ALPHA_TOKEN"}, "zeta": {TokenEnv: "ZETA_TOKEN"},
			},
			IdentityOrder: []string{"zeta", "alpha"}, MayMerge: []string{"acme/widgets"},
			Repos: []string{"acme/widgets", "acme/gadgets"},
		}, noCopies(t), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	board := gatewayjobs.NewBoard()
	handler := gatewayjobs.NewHandler(board, jobsKey, slog.New(slog.DiscardHandler))
	announced := make(chan gatewayjobs.Settings, 1)
	handler.OnSettings = func(s gatewayjobs.Settings) { announced <- s }
	served := httptest.NewServer(handler)
	t.Cleanup(func() {
		board.Close()
		served.Close()
	})

	// When the gateway pulls the board's jobs
	pull(t, gw, takerAt(served, served.URL))

	// Then the board's handler got its identities in their order, its may_merge and its repos
	want := gatewayjobs.Settings{
		Identities: []string{"zeta", "alpha"}, MayMerge: []string{"acme/widgets"},
		Repos: []string{"acme/widgets", "acme/gadgets"},
	}
	select {
	case got := <-announced:
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("announced settings (-want +got):\n%s", diff)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the gateway announced no settings")
	}
}

// engineStartingAgain serves the board of the engine started last, as the engine's address does across its restarts.
type engineStartingAgain struct {
	t       *testing.T
	server  *httptest.Server
	current atomic.Pointer[gatewayjobs.Handler]
}

func newEngineStartingAgain(t *testing.T) *engineStartingAgain {
	t.Helper()
	e := &engineStartingAgain{t: t}
	e.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.current.Load().ServeHTTP(w, r)
	}))
	t.Cleanup(e.server.Close)
	return e
}

// start serves a new board from now on and gives it.
func (e *engineStartingAgain) start() *gatewayjobs.Board {
	board := gatewayjobs.NewBoard()
	h := gatewayjobs.NewHandler(board, jobsKey, slog.New(slog.DiscardHandler))
	h.HoldFor = 20 * time.Millisecond
	e.current.Store(h)
	e.t.Cleanup(board.Close)
	return board
}

func TestPull_CarriesOutTheJobsOfTwoBoardsThatShareAnIDEachOnce(t *testing.T) {
	// Given a gateway pulling the jobs of an engine, in front of a GitHub that holds a comment on issue 5, whose job 1
	// comments on issue 5, and the engine started again with a new board, whose job 1 comments on issue 6
	arrived := make(chan string, 2)
	hold := make(chan struct{})
	standin, posted := comments(t, arrived, hold)
	release := sync.OnceFunc(func() { close(hold) })
	t.Cleanup(release)
	gw := newPullServer(t, standin)
	engine := newEngineStartingAgain(t)
	first := engine.start()
	stop := pull(t, gw, takerAt(engine.server, engine.server.URL))
	go func() { _ = gw.Client(first).CreateComment(t.Context(), "acme/widgets", 5, "before") }()
	if got := <-arrived; got != "5" {
		t.Fatalf("GitHub got a comment on issue %s first, want 5", got)
	}
	second := engine.start()

	// When the new engine comments on issue 6, then GitHub answers the comment on issue 5 and the gateway stops
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	err := gw.Client(second).CreateComment(ctx, "acme/widgets", 6, "after")
	release()
	stop()

	// Then the comment on issue 6 is posted and answered, and each comment was posted once
	if err != nil {
		t.Errorf("CreateComment on issue 6 = %v, want nil", err)
	}
	select {
	case got := <-arrived:
		if got != "6" || posted.Load() != 2 {
			t.Errorf("GitHub then got a comment on issue %s, %d in all; want 6, 2 in all", got, posted.Load())
		}
	default:
		t.Errorf("GitHub got no comment on issue 6, %d in all; want 2 in all", posted.Load())
	}
}

// refusedAfterOne gives one job, and refuses the next take once refuse is closed.
type refusedAfterOne struct {
	givingOne
	refuse <-chan struct{}
}

func (r *refusedAfterOne) Take(ctx context.Context) (gatewayjobs.Job, bool, error) {
	if r.given.CompareAndSwap(false, true) {
		return r.job, true, nil
	}
	select {
	case <-r.refuse:
		return gatewayjobs.Job{}, false, gatewayjobs.ErrWrongKey
	case <-ctx.Done():
		return gatewayjobs.Job{}, false, nil
	}
}

func TestPull_EndsTheJobsUnderWayAndReturnsWhenATakeIsRefused(t *testing.T) {
	// Given a gateway carrying out a job at a GitHub that never answers
	standin, arrived, _ := stalling(t)
	gw := newPullServer(t, standin)
	taker := &refusedAfterOne{refuse: arrived, givingOne: givingOne{
		job:     gateway.EngineJob(gw, 1, http.MethodGet, "/gateway/v1/repos/acme/widgets/pulls/5"),
		answers: make(chan gatewayjobs.Answer, 1),
	}}
	pulled := make(chan error, 1)

	// When the engine refuses its next take for the key
	go func() { pulled <- gw.Pull(t.Context(), taker) }()

	// Then Pull returns the refusal without waiting for GitHub
	select {
	case err := <-pulled:
		if !errors.Is(err, gatewayjobs.ErrWrongKey) {
			t.Errorf("Pull = %v, want gatewayjobs.ErrWrongKey", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("Pull had not returned 5s after the refused take")
	}
}
