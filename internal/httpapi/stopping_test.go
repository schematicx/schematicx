package httpapi_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/httpapi"
	"github.com/schematicx/schematicx/internal/runner"
)

// gateOutcome is what a call behind a gate got, and whether its handler ran.
type gateOutcome struct {
	Status   int
	NotTaken string
	Ran      bool
}

// callGate sends one call through h and answers what it got and whether handler ran, reported by ran.
func callGate(t *testing.T, h http.Handler, header string, ran *bool) gateOutcome {
	t.Helper()
	*ran = false
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/runs/7/stop", nil)
	if header != "" {
		req.Header.Set("X-Through", header)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return gateOutcome{rec.Code, rec.Header().Get(factory.NotTakenHeader), *ran}
}

func TestGate_AnswersEachNewCallAtOnceThatTheEngineIsStoppingAndDidNotTakeIt(t *testing.T) {
	t.Parallel()

	// Given a handler behind a gate that is closed
	ran := false
	gate := &httpapi.Gate{}
	h := gate.Wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { ran = true }))
	gate.Close(t.Context())

	// When a call comes
	got := callGate(t, h, "", &ran)

	// Then it is answered 503 with the not-taken header, and the handler never ran
	want := gateOutcome{Status: http.StatusServiceUnavailable, NotTaken: "stopping"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("call (-want +got):\n%s", diff)
	}
}

func TestGate_LetsInACallThroughLetsInAfterItIsClosed(t *testing.T) {
	t.Parallel()

	// Given a handler behind a closed gate that lets in calls with the header X-Through: local
	ran := false
	gate := &httpapi.Gate{Through: func(r *http.Request) bool { return r.Header.Get("X-Through") == "local" }}
	h := gate.Wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { ran = true }))
	gate.Close(t.Context())

	// When such a call comes
	got := callGate(t, h, "local", &ran)

	// Then its handler carries it out
	if diff := cmp.Diff(gateOutcome{Status: http.StatusOK, Ran: true}, got); diff != "" {
		t.Errorf("call (-want +got):\n%s", diff)
	}
}

func TestGate_CloseWaitsForACallItTookBeforeToEnd(t *testing.T) {
	t.Parallel()

	// Given a handler behind a gate that is carrying out a call until it is released
	entered, release := make(chan struct{}), make(chan struct{})
	var ended atomic.Bool
	gate := &httpapi.Gate{}
	h := gate.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == probePath {
			return
		}
		close(entered)
		<-release
		_, _ = io.WriteString(w, "done")
		ended.Store(true)
	}))
	server := httptest.NewServer(h)
	t.Cleanup(server.Close)
	answered := make(chan string, 1)
	go func() { answered <- post(t, server.URL) }()
	<-entered

	// When the gate is closed, and the call is released once the gate refuses new calls
	endedAtClose := make(chan bool, 1)
	go func() {
		gate.Close(context.Background())
		endedAtClose <- ended.Load()
	}()
	waitUntilRefused(t, h)
	close(release)

	// Then Close returned only after the call had ended, and the call was carried out
	if !<-endedAtClose {
		t.Error("Close returned while the call it took was under way")
	}
	if got := <-answered; got != "done" {
		t.Errorf("call answered %q, want done", got)
	}
}

func TestGate_CloseEndsALongCallAtOnceWithoutWaitingForIt(t *testing.T) {
	t.Parallel()

	// Given a handler behind a gate whose calls are all long, carrying out a call until its context ends
	entered := make(chan struct{})
	gate := &httpapi.Gate{Long: func(*http.Request) bool { return true }}
	h := gate.Wrap(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(entered)
		<-r.Context().Done()
	}))
	server := httptest.NewServer(h)
	t.Cleanup(server.Close)
	answered := make(chan gateOutcome, 1)
	go func() { answered <- postOutcome(t, server.URL) }()
	<-entered

	// When the gate is closed with no time limit
	gate.Close(context.Background())

	// Then Close returned, and the call is answered that the engine is stopping and did not take it
	want := gateOutcome{Status: http.StatusServiceUnavailable, NotTaken: "stopping"}
	if diff := cmp.Diff(want, <-answered); diff != "" {
		t.Errorf("call (-want +got):\n%s", diff)
	}
}

func TestGate_AnswersACallStillUnderWayWhenCloseEndsThatItMayHaveBeenCarriedOut(t *testing.T) {
	t.Parallel()

	// Given a handler behind a gate carrying out a call until its context ends, then answering 500
	entered := make(chan struct{})
	gate := &httpapi.Gate{}
	h := gate.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-r.Context().Done()
		http.Error(w, "context canceled", http.StatusInternalServerError)
	}))
	server := httptest.NewServer(h)
	t.Cleanup(server.Close)
	answered := make(chan gateOutcome, 1)
	go func() { answered <- postOutcome(t, server.URL) }()
	<-entered

	// When the gate is closed with a time limit that has already ended
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	gate.Close(ended)

	// Then the call is answered 503 without the not-taken header, in place of the handler's 500
	if diff := cmp.Diff(gateOutcome{Status: http.StatusServiceUnavailable}, <-answered); diff != "" {
		t.Errorf("call (-want +got):\n%s", diff)
	}
}

// heldJobs holds each take and extension until its call's context ends; a take then gives job 7 when claimed is set, as
// one that claimed the job just before.
type heldJobs struct {
	httpapi.Jobs
	claimed bool
	entered chan struct{}
}

func (h *heldJobs) TakeJob(ctx context.Context, _ string) (int64, runner.TurnRequest, bool, error) {
	close(h.entered)
	<-ctx.Done()
	if !h.claimed {
		return 0, runner.TurnRequest{}, false, nil
	}
	return 7, runner.TurnRequest{}, true, nil
}

func (h *heldJobs) ExtendJob(ctx context.Context, _ string, _ int64) (time.Time, bool, *runner.TurnStop, error) {
	close(h.entered)
	<-ctx.Done()
	return time.Time{}, true, nil, nil
}

func TestGate_CloseEndsARunnersHeldCallAtOnceAndAnswersWhatItGot(t *testing.T) {
	t.Parallel()
	const take = `{"holder":"r1","session":"s1","take":1}`
	for _, tt := range []struct {
		name, path, body string
		claimed          bool
		status           int
		answer           string
	}{
		{
			name: "a take that claimed a job", path: "jobs/take", body: take, claimed: true,
			status: http.StatusOK, answer: `"job":7`,
		},
		{
			name: "a take that got nothing", path: "jobs/take", body: take,
			status: http.StatusServiceUnavailable, answer: httpapi.StoppingText,
		},
		{
			name: "a lease extension", path: "jobs/7/extend", body: `{"holder":"r1"}`,
			status: http.StatusOK, answer: `"extended":true`,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given a runner's call held by the runner API behind the engine's gate
			jobs := &heldJobs{claimed: tt.claimed, entered: make(chan struct{})}
			gate := &httpapi.Gate{Long: httpapi.LongCall}
			api := httpapi.NewRunner(jobs, runnerKey, slog.New(slog.DiscardHandler))
			api.HoldFor = time.Hour
			server := httptest.NewServer(gate.Wrap(api))
			t.Cleanup(server.Close)
			type answer struct {
				status int
				body   string
			}
			answered := make(chan answer, 1)
			go func() {
				status, body := postRunner(t, server.URL, tt.path, "Bearer "+runnerKey, currentProtocol, tt.body)
				answered <- answer{status, body}
			}()
			<-jobs.entered

			// When the gate is closed with 10 s for the calls it waits for
			limit, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			gate.Close(limit)

			// Then Close did not use up that time, and the call got its own answer, or that the engine is stopping
			if limit.Err() != nil {
				t.Error("Close waited for the held call")
			}
			if got := <-answered; got.status != tt.status || !strings.Contains(got.body, tt.answer) {
				t.Errorf("call = %d %q, want %d with %q", got.status, got.body, tt.status, tt.answer)
			}
		})
	}
}

// probePath is the path of the calls waitUntilRefused sends, which the handlers of the tests answer at once.
const probePath = "/probe"

// waitUntilRefused waits until a new call to probePath through h is answered that the engine is stopping.
func waitUntilRefused(t *testing.T, h http.Handler) {
	t.Helper()
	for {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, probePath, nil))
		if rec.Header().Get(factory.NotTakenHeader) != "" {
			return
		}
		runtime.Gosched()
	}
}

// postOutcome posts an empty body to url and answers the status and not-taken header of the answer.
func postOutcome(t *testing.T, url string) gateOutcome {
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url, nil)
	if err != nil {
		return gateOutcome{}
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return gateOutcome{}
	}
	_ = resp.Body.Close()
	return gateOutcome{Status: resp.StatusCode, NotTaken: resp.Header.Get(factory.NotTakenHeader)}
}

// post posts an empty body to url and answers the body of the answer, or the error.
func post(t *testing.T, url string) string {
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url, nil)
	if err != nil {
		return err.Error()
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err.Error()
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	return string(body)
}
