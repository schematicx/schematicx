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

	"github.com/schematicx/schematicx/internal/gatewayjobs"
)

const key = "the-key"

// served is a board served by its handler, holding takes for holdFor, with every request to it passed to seen first.
func served(t *testing.T, holdFor time.Duration, seen func(*http.Request)) (*gatewayjobs.Board, *httptest.Server) {
	t.Helper()
	board := gatewayjobs.NewBoard()
	h := gatewayjobs.NewHandler(board, key, slog.New(slog.DiscardHandler))
	h.HoldFor = holdFor
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if seen != nil {
			seen(r)
		}
		h.ServeHTTP(w, r)
	}))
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
	// Given a take held open for up to 10 s on an empty board
	arrived := make(chan struct{}, 1)
	board, server := served(t, 10*time.Second, func(r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/take") {
			arrived <- struct{}{}
		}
	})
	type taken struct {
		job gatewayjobs.Job
		at  time.Time
	}
	got := make(chan taken, 1)
	go func() {
		j, _, _ := takerOf(server, server.URL).Take(t.Context())
		got <- taken{job: j, at: time.Now()}
	}()
	<-arrived

	// When the engine sends a request through the board
	added := time.Now()
	send(t.Context(), board, http.MethodPost, "/gateway/v1/repos/acme/widgets/issues/5/comments?x=1", `{"body":"hi"}`)

	// Then the held take is answered with it well inside the hold
	result := <-got
	if wait := result.at.Sub(added); wait > 100*time.Millisecond {
		t.Errorf("the take was answered %v after the job was added, want under 100ms", wait)
	}
	want := gatewayjobs.Job{
		ID: 1, Method: http.MethodPost, Path: "/gateway/v1/repos/acme/widgets/issues/5/comments?x=1",
		Header: http.Header{"Authorization": {"Bearer gateway-key"}}, Body: []byte(`{"body":"hi"}`),
	}
	if diff := cmp.Diff(want, result.job); diff != "" {
		t.Errorf("taken job (-want +got):\n%s", diff)
	}
}

func TestBoard_GivesTheCallerTheAnswerTheGatewayHandsIn(t *testing.T) {
	// Given a request sent through the board and taken by the gateway
	board, server := served(t, time.Second, nil)
	answered := send(t.Context(), board, http.MethodGet, "/gateway/v1/repos/acme/widgets/pulls/5", "")
	taker := takerOf(server, server.URL)
	j, _, err := taker.Take(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	// When the gateway hands in its answer
	stored, err := taker.Answer(t.Context(), j.ID, gatewayjobs.Answer{Status: http.StatusOK, Body: []byte(`{"n":5}`)})

	// Then it is stored and the caller gets it as the response
	got := <-answered
	if err != nil || !stored || got != (sent{status: http.StatusOK, body: `{"n":5}`}) {
		t.Errorf("Answer = %v, %v and the caller got %+v, want stored and 200 {\"n\":5}", stored, err, got)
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
	board, server := served(t, time.Second, nil)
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
	_, err = taker.Answer(t.Context(), j.ID, gatewayjobs.Answer{Status: http.StatusOK, Body: []byte(`{"n":9}`)})

	// Then it got the request's job, and the caller its answer
	got := <-answered
	if err != nil || j.ID != 1 || got != (sent{status: http.StatusOK, body: `{"n":9}`}) {
		t.Errorf("took job %d, Answer = %v, caller got %+v; want job 1, nil and 200 {\"n\":9}", j.ID, err, got)
	}
}

func TestHandler_StoresTheFirstAnswerAndTakesASecondAsAlreadyStored(t *testing.T) {
	// Given a request taken by the gateway and answered once
	board, server := served(t, time.Second, nil)
	answered := send(t.Context(), board, http.MethodPost, "/gateway/v1/repos/acme/widgets/issues", `{}`)
	taker := takerOf(server, server.URL)
	j, _, err := taker.Take(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	first, err := taker.Answer(t.Context(), j.ID, gatewayjobs.Answer{Status: http.StatusOK, Body: []byte("first")})
	if err != nil {
		t.Fatal(err)
	}

	// When the answer is sent again
	again, err := taker.Answer(t.Context(), j.ID, gatewayjobs.Answer{Status: http.StatusOK, Body: []byte("again")})

	// Then the first is stored and is what the caller got, and the second is accepted as already stored
	got := <-answered
	if !first || again || err != nil || got.body != "first" {
		t.Errorf("stored %v then %v, %v; caller got %q; want true then false, nil and \"first\"", first, again, err,
			got.body)
	}
}

func TestBoard_WithdrawsAJobNotTakenWhenItsCallerGivesUp(t *testing.T) {
	// Given a request sent through the board under a context
	board, server := served(t, 50*time.Millisecond, nil)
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
	// Given a session that has sent its take number 2
	_, server := served(t, 10*time.Millisecond, nil)
	if status := post(t, server, key, "take", `{"session":"s","take":2}`); status != http.StatusNoContent {
		t.Fatalf("take 2 answered %d, want 204", status)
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
			board, server := served(t, time.Second, nil)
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
			stored, answerErr := taker.Answer(t.Context(), j.ID, gatewayjobs.Answer{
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
