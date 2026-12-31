package gatewayjobs_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/schematicx/schematicx/internal/gatewayjobs"
)

const key = "the-key"

// served is a board served by its handler, holding takes for holdFor.
func served(t *testing.T, holdFor time.Duration) (*gatewayjobs.Board, *httptest.Server) {
	t.Helper()
	board := gatewayjobs.NewBoard()
	h := gatewayjobs.NewHandler(board, key, slog.New(slog.DiscardHandler))
	h.HoldFor = holdFor
	server := httptest.NewServer(h)
	t.Cleanup(func() {
		board.Close()
		server.Close()
	})
	return board, server
}

func takerOf(server *httptest.Server, url string) *gatewayjobs.Taker {
	return &gatewayjobs.Taker{BaseURL: url, Key: key, HTTP: server.Client(), RetryWait: time.Millisecond}
}

type sent struct {
	status int
	body   string
	err    error
}

// send sends a request through board under ctx and gives what it got once it ends.
func send(ctx context.Context, board *gatewayjobs.Board, method, path, body string) <-chan sent {
	done := make(chan sent, 1)
	go func() {
		req, err := http.NewRequestWithContext(ctx, method, "http://gateway.invalid"+path, strings.NewReader(body))
		if err != nil {
			done <- sent{err: err}
			return
		}
		req.Header.Set("Authorization", "Bearer gateway-key")
		resp, err := (&http.Client{Transport: board}).Do(req)
		if err != nil {
			done <- sent{err: err}
			return
		}
		defer func() { _ = resp.Body.Close() }()
		data, err := io.ReadAll(resp.Body)
		done <- sent{status: resp.StatusCode, body: string(data), err: err}
	}()
	return done
}

func TestHandler_AnswersAHeldTakeWithAJobAddedWhileItWaits(t *testing.T) {
	// Given one take held open for up to 10 s, waiting on an empty board
	board, server := served(t, 10*time.Second)
	foundNone := gatewayjobs.FoundNone(board)
	type answered struct {
		status int
		job    gatewayjobs.Job
		err    error
	}
	got := make(chan answered, 1)
	go func() {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL+gatewayjobs.ProtocolPath+"take",
			strings.NewReader(`{"session":"s","take":1}`))
		if err != nil {
			got <- answered{err: err}
			return
		}
		req.Header.Set("Authorization", "Bearer "+key)
		resp, err := server.Client().Do(req)
		if err != nil {
			got <- answered{err: err}
			return
		}
		defer func() { _ = resp.Body.Close() }()
		var j gatewayjobs.Job
		_ = json.NewDecoder(resp.Body).Decode(&j)
		got <- answered{status: resp.StatusCode, job: j}
	}()
	<-foundNone

	// When the engine sends a request through the board
	send(t.Context(), board, http.MethodPost, "/gateway/v1/repos/acme/widgets/issues/5/comments?x=1", `{"body":"hi"}`)

	// Then that same take is answered 200 with it, well inside its hold
	var result answered
	select {
	case result = <-got:
	case <-time.After(2 * time.Second):
		t.Fatal("the held take was not woken by the job added while it waited")
	}
	want := gatewayjobs.Job{
		ID: 1, Method: http.MethodPost, Path: "/gateway/v1/repos/acme/widgets/issues/5/comments?x=1",
		Header: http.Header{"Authorization": {"Bearer gateway-key"}}, Body: []byte(`{"body":"hi"}`),
	}
	if result.err != nil || result.status != http.StatusOK {
		t.Fatalf("the take answered %d, %v; want 200", result.status, result.err)
	}
	if diff := cmp.Diff(want, result.job, cmpopts.IgnoreFields(gatewayjobs.Job{}, "Board")); diff != "" {
		t.Errorf("taken job (-want +got):\n%s", diff)
	}
}

func TestBoard_GivesTheCallerTheAnswerTheGatewayHandsIn(t *testing.T) {
	// Given a request sent through the board and taken by the gateway
	board, server := served(t, time.Second)
	answered := send(t.Context(), board, http.MethodGet, "/gateway/v1/repos/acme/widgets/pulls/5", "")
	taker := takerOf(server, server.URL)
	j, _, err := taker.Take(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	// When the gateway hands in its answer
	stored, err := taker.Answer(t.Context(), j, gatewayjobs.Answer{Status: http.StatusOK, Body: []byte(`{"n":5}`)})

	// Then it is stored and the caller gets it as the response
	got := <-answered
	if err != nil || !stored || got != (sent{status: http.StatusOK, body: `{"n":5}`}) {
		t.Errorf("Answer = %v, %v and the caller got %+v, want stored and 200 {\"n\":5}", stored, err, got)
	}
}

func TestTaker_HearsThatATakenJobIsNotWantedOnceItsCallerGivesUp(t *testing.T) {
	// Given a request taken by the gateway, which asks, held for up to 10 s, whether its caller still waits
	board, server := served(t, 10*time.Second)
	ctx, cancel := context.WithCancel(t.Context())
	answered := send(ctx, board, http.MethodPost, "/gateway/v1/repos/acme/widgets/git/push", `{}`)
	taker := takerOf(server, server.URL)
	j, _, err := taker.Take(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	waits := gatewayjobs.WantedWaits(board)
	type heard struct {
		wanted bool
		err    error
	}
	asked := make(chan heard, 1)
	go func() {
		wanted, err := taker.Wanted(t.Context(), j)
		asked <- heard{wanted, err}
	}()
	<-waits

	// When the caller gives up
	cancel()
	<-answered

	// Then the gateway hears at once that the job is not wanted
	select {
	case got := <-asked:
		if got.wanted || got.err != nil {
			t.Errorf("Wanted = %v, %v; want false, nil", got.wanted, got.err)
		}
	case <-time.After(5 * time.Second):
		t.Error("Wanted still held 5s after the caller gave up")
	}
}

// losingFirstTake stands between the Taker and the board's server at target: it carries the first take with a job
// to the board and breaks the connection instead of passing its answer on.
func losingFirstTake(t *testing.T, target string) *httptest.Server {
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

func TestTaker_GetsTheJobAgainWhenItsTakesAnswerIsLost(t *testing.T) {
	// Given a request on the board, and a Taker whose first take that gets a job loses its answer on the way
	board, server := served(t, time.Second)
	answered := send(t.Context(), board, http.MethodPost, "/gateway/v1/repos/acme/widgets/issues", `{}`)
	proxy := losingFirstTake(t, server.URL)
	taker := takerOf(proxy, proxy.URL)

	// When the Taker takes a job and answers it
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	j, ok, err := taker.Take(ctx)
	if err != nil || !ok {
		t.Fatalf("Take = %v, %v, want a job", ok, err)
	}
	_, err = taker.Answer(t.Context(), j, gatewayjobs.Answer{Status: http.StatusOK, Body: []byte(`{"n":9}`)})

	// Then it got the request's job, and the caller its answer
	got := <-answered
	if err != nil || j.ID != 1 || got != (sent{status: http.StatusOK, body: `{"n":9}`}) {
		t.Errorf("took job %d, Answer = %v, caller got %+v; want job 1, nil and 200 {\"n\":9}", j.ID, err, got)
	}
}

func TestHandler_StoresTheFirstAnswerAndTakesASecondAsAlreadyStored(t *testing.T) {
	// Given a request taken by the gateway and answered once
	board, server := served(t, time.Second)
	answered := send(t.Context(), board, http.MethodPost, "/gateway/v1/repos/acme/widgets/issues", `{}`)
	taker := takerOf(server, server.URL)
	j, _, err := taker.Take(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	first, err := taker.Answer(t.Context(), j, gatewayjobs.Answer{Status: http.StatusOK, Body: []byte("first")})
	if err != nil {
		t.Fatal(err)
	}

	// When the answer is sent again
	again, err := taker.Answer(t.Context(), j, gatewayjobs.Answer{Status: http.StatusOK, Body: []byte("again")})

	// Then the first is stored and is what the caller got, and the second is accepted as already stored
	got := <-answered
	if !first || again || err != nil || got.body != "first" {
		t.Errorf("stored %v then %v, %v; caller got %q; want true then false, nil and \"first\"", first, again, err,
			got.body)
	}
}

func TestBoard_WithdrawsAJobNotTakenWhenItsCallerGivesUp(t *testing.T) {
	// Given a request sent through the board under a context
	board, server := served(t, 50*time.Millisecond)
	ctx, cancel := context.WithCancel(t.Context())
	answered := send(ctx, board, http.MethodPost, "/gateway/v1/repos/acme/widgets/issues", `{}`)

	// When its context ends before the gateway takes it
	cancel()
	got := <-answered

	// Then the caller is told nothing was sent, and a take gets nothing
	takeCtx, stop := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer stop()
	_, ok, err := takerOf(server, server.URL).Take(takeCtx)
	if !errors.Is(got.err, gatewayjobs.ErrNotSent) || ok || err != nil {
		t.Errorf("caller got %v and a take %v, %v; want gatewayjobs.ErrNotSent and no job", got.err, ok, err)
	}
}

func TestHandler_AnswersAStaleTake410(t *testing.T) {
	// Given a session that has sent its takes number 1 and 2
	_, server := served(t, 10*time.Millisecond)
	for _, take := range []string{"1", "2"} {
		if status := post(t, server, key, "take", `{"session":"s","take":`+take+`}`); status != http.StatusNoContent {
			t.Fatalf("take %s answered %d, want 204", take, status)
		}
	}

	// When a copy of its take number 1 comes late
	status := post(t, server, key, "take", `{"session":"s","take":1}`)

	// Then it is answered 410
	if status != http.StatusGone {
		t.Errorf("take 1 answered %d, want 410", status)
	}
}

func TestHandler_RefusesACallWithoutTheKeyBeforeItReachesTheBoard(t *testing.T) {
	for _, given := range []string{"", "wrong"} {
		t.Run("key "+given, func(t *testing.T) {
			// Given a request on the board, taken with the key
			board, server := served(t, time.Second)
			answered := send(t.Context(), board, http.MethodPost, "/gateway/v1/repos/acme/widgets/issues", `{}`)
			taker := takerOf(server, server.URL)
			j, _, err := taker.Take(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			send(t.Context(), board, http.MethodGet, "/gateway/v1/repos/acme/widgets/pulls", "")

			// When a take and an answer come without the key
			took := post(t, server, given, "take", `{"session":"other","take":1}`)
			answer := post(t, server, given, "jobs/1/answer", `{"answer":{"status":200,"body":"Zm9yZ2Vk"}}`)

			// Then both are answered 401, the second job is still there to take, and the first awaits its answer
			_, ok, takeErr := taker.Take(t.Context())
			stored, answerErr := taker.Answer(t.Context(), j, gatewayjobs.Answer{
				Status: http.StatusOK,
				Body:   []byte("real"),
			})
			got := <-answered
			if took != http.StatusUnauthorized || answer != http.StatusUnauthorized {
				t.Errorf("take answered %d and answer %d, want 401 and 401", took, answer)
			}
			if !ok || takeErr != nil || !stored || answerErr != nil || got.body != "real" {
				t.Errorf("then took %v, %v, stored %v, %v, caller got %q; want the second job, stored and \"real\"",
					ok, takeErr, stored, answerErr, got.body)
			}
		})
	}
}

// post posts body to path under the protocol with key as the bearer token, and gives the status.
func post(t *testing.T, server *httptest.Server, key, path, body string) int {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL+gatewayjobs.ProtocolPath+path,
		bytes.NewReader([]byte(body)))
	if err != nil {
		t.Fatal(err)
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var ignored json.RawMessage
	_ = json.NewDecoder(resp.Body).Decode(&ignored)
	return resp.StatusCode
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

// start serves a new board from now on, whose handler counts the settings announced to it, and gives the board.
func (e *engineStartingAgain) start(announced *atomic.Int32) *gatewayjobs.Board {
	board := gatewayjobs.NewBoard()
	h := gatewayjobs.NewHandler(board, key, slog.New(slog.DiscardHandler))
	h.HoldFor = 20 * time.Millisecond
	h.OnSettings = func(gatewayjobs.Settings) { announced.Add(1) }
	e.current.Store(h)
	e.t.Cleanup(board.Close)
	return board
}

func TestTaker_TakesTheJobOfANewBoardWithTheSameIDAfterAnnouncingItsSettingsAgain(t *testing.T) {
	// Given a Taker that announced its settings to an engine and took and answered its job 1, and the engine started
	// again with a new board holding a job of its own
	engine := newEngineStartingAgain(t)
	var before, after atomic.Int32
	first := engine.start(&before)
	taker := takerOf(engine.server, engine.server.URL)
	if err := taker.Announce(t.Context(), gatewayjobs.Settings{Repos: []string{"acme/widgets"}}); err != nil {
		t.Fatal(err)
	}
	send(t.Context(), first, http.MethodGet, "/gateway/v1/repos/acme/widgets/pulls/5", "")
	old, _, err := taker.Take(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := taker.Answer(t.Context(), old, gatewayjobs.Answer{Status: http.StatusOK}); err != nil {
		t.Fatal(err)
	}
	second := engine.start(&after)
	send(t.Context(), second, http.MethodGet, "/gateway/v1/repos/acme/widgets/pulls/6", "")

	// When the Taker takes a job
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	j, ok, err := taker.Take(ctx)

	// Then it gets the new board's job 1, once it has announced its settings to the new engine once
	if err != nil || !ok || j.ID != 1 || j.Path != "/gateway/v1/repos/acme/widgets/pulls/6" || j.Board == old.Board {
		t.Errorf("Take = %+v, %v, %v; want job 1 of pulls/6 on a board other than %q", j, ok, err, old.Board)
	}
	if after.Load() != 1 {
		t.Errorf("settings announced to the new engine %d times, want 1", after.Load())
	}
}

func TestTaker_NeverHandsAnAnswerMeantForTheOldBoardToTheNewBoardsJobOfTheSameID(t *testing.T) {
	// Given a Taker that took job 1 of an engine's board, and its job 1 of the engine's new board once it started again
	engine := newEngineStartingAgain(t)
	var announced atomic.Int32
	first := engine.start(&announced)
	taker := takerOf(engine.server, engine.server.URL)
	if err := taker.Announce(t.Context(), gatewayjobs.Settings{}); err != nil {
		t.Fatal(err)
	}
	send(t.Context(), first, http.MethodGet, "/gateway/v1/repos/acme/widgets/pulls/5", "")
	old, _, err := taker.Take(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	second := engine.start(&announced)
	answered := send(t.Context(), second, http.MethodGet, "/gateway/v1/repos/acme/widgets/pulls/6", "")
	current, _, err := taker.Take(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	// When the Taker hands in the old job's answer, then the new job's
	_, oldErr := taker.Answer(t.Context(), old, gatewayjobs.Answer{Status: http.StatusOK, Body: []byte("old")})
	stored, err := taker.Answer(t.Context(), current, gatewayjobs.Answer{Status: http.StatusOK, Body: []byte("new")})

	// Then the old answer is refused as of a job the board does not know, and the new job's caller gets its own
	got := <-answered
	if !errors.Is(oldErr, gatewayjobs.ErrJobUnknown) {
		t.Errorf("the old job's Answer = %v, want gatewayjobs.ErrJobUnknown", oldErr)
	}
	if err != nil || !stored || got.body != "new" {
		t.Errorf("the new job's Answer = %v, %v and its caller got %+v; want stored and \"new\"", stored, err, got)
	}
}

func TestTaker_TakeWithAWrongKeyIsAnErrorWrappingErrWrongKey(t *testing.T) {
	// Given a board served under a key, and a Taker holding another
	_, server := served(t, 10*time.Millisecond)
	taker := takerOf(server, server.URL)
	taker.Key = "wrong"

	// When the Taker takes a job
	_, ok, err := taker.Take(t.Context())

	// Then it is an error wrapping ErrWrongKey, not a take sent again
	if ok || !errors.Is(err, gatewayjobs.ErrWrongKey) {
		t.Errorf("Take = %v, %v; want gatewayjobs.ErrWrongKey", ok, err)
	}
}

func TestHandler_LeavesAJobOnTheBoardWhenTheHeldTakesGatewayIsGone(t *testing.T) {
	// Given a take held open for up to 10 s, whose gateway then goes away
	board, server := served(t, 10*time.Second)
	foundNone := gatewayjobs.FoundNone(board)
	ctx, gone := context.WithCancel(t.Context())
	first := takerOf(server, server.URL)
	left := make(chan struct{})
	go func() {
		defer close(left)
		_, _, _ = first.Take(ctx)
	}()
	<-foundNone
	gone()
	<-left

	// When another gateway takes, and the engine then sends a request
	foundNone = gatewayjobs.FoundNone(board)
	took := make(chan gatewayjobs.Job, 1)
	go func() {
		j, _, _ := takerOf(server, server.URL).Take(t.Context())
		took <- j
	}()
	select {
	case <-foundNone:
	case <-time.After(5 * time.Second):
		t.Fatal("the take of the gateway that is gone was still held 5s later")
	}
	send(t.Context(), board, http.MethodGet, "/gateway/v1/login", "")

	// Then the second gateway gets it
	if j := <-took; j.Path != "/gateway/v1/login" {
		t.Errorf("the second gateway took %+v, want the request", j)
	}
}
