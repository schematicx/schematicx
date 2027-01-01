package runner_test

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
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/runner"
)

// serveRunnerCalls serves handle as the engine's side of the runner protocol and answers a client of it holding key
// that waits a millisecond before it sends a failed call again.
func serveRunnerCalls(t *testing.T, key string, handle http.HandlerFunc) *runner.Client {
	t.Helper()
	server := httptest.NewServer(handle)
	t.Cleanup(server.Close)
	return &runner.Client{BaseURL: server.URL, Key: key, HTTP: server.Client(), RetryWait: time.Millisecond}
}

func writeJSON(t *testing.T, w http.ResponseWriter, v any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		t.Error(err)
	}
}

type seenCall struct {
	Method, Path, Authorization, Protocol string
}

func TestClient_SendsTheKeyAndTheProtocolVersionOnEveryCall(t *testing.T) {
	t.Parallel()

	// Given an engine's side that records each call and answers it
	var mu sync.Mutex
	var seen []seenCall
	client := serveRunnerCalls(t, "k3y", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, seenCall{
			Method: r.Method, Path: r.URL.Path, Authorization: r.Header.Get("Authorization"),
			Protocol: r.Header.Get(runner.ProtocolHeader),
		})
		mu.Unlock()
		switch r.URL.Path {
		case "/runner/v1/jobs/take":
			writeJSON(t, w, runner.TakenJob{Job: 4})
		case "/runner/v1/jobs/4/extend":
			writeJSON(t, w, runner.Extension{Extended: true})
		case "/runner/v1/jobs/4/reports":
			writeJSON(t, w, runner.ReportReceipt{Stored: true})
		case "/runner/v1/actions/take":
			writeJSON(t, w, runner.TakenAction{Job: 5})
		case "/runner/v1/places":
			writeJSON(t, w, runner.HeldPlaces{})
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	})

	// When calling each of Jobs' methods
	ctx := t.Context()
	errs := []error{client.Announce(ctx, "r1", runner.Announcement{Places: 1})}
	_, _, _, err := client.TakeJob(ctx, "r1")
	errs = append(errs, err)
	_, _, _, err = client.ExtendJob(ctx, "r1", 4)
	errs = append(errs, err)
	_, _, _, err = client.ReportJob(ctx, "r1", 4, 1, nil, "", nil)
	errs = append(errs, err)
	_, _, _, err = client.TakeAction(ctx, "r1")
	errs = append(errs, err)
	errs = append(errs, client.AnswerAction(ctx, "r1", 5, runner.ActionAnswer{}))
	_, err = client.HeldPlaces(ctx, "r1")
	errs = append(errs, err)

	// Then each call posted to its path with the key as a bearer token and the runner's protocol version
	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}
	version := strconv.Itoa(runner.ProtocolVersion)
	var want []seenCall
	for _, path := range []string{
		"announce", "jobs/take", "jobs/4/extend", "jobs/4/reports", "actions/take", "actions/5/answer", "places",
	} {
		want = append(want, seenCall{
			Method: http.MethodPost, Path: "/runner/v1/" + path, Authorization: "Bearer k3y", Protocol: version,
		})
	}
	if diff := cmp.Diff(want, seen); diff != "" {
		t.Errorf("calls (-want +got):\n%s", diff)
	}
}

func TestClient_ReportsToolCallsAsTheEnginesProtocolVersionReadsThem(t *testing.T) {
	t.Parallel()
	const start = `{"holder":"r1","number":1,"outputs":[{"Kind":3,"Text":"","Tools":[`
	tests := []struct {
		name, protocol, want string
	}{
		{
			name: "an engine from before the header gets the call without its new fields, and no answer", protocol: "",
			want: start + `{"Name":"Bash","Arg":"go test","Detail":"","State":"ok"}],"At":"2026-12-31T10:00:00Z"}]}`,
		},
		{
			name: "an engine of version 2 gets the whole call and its answer", protocol: "2",
			want: start + `{"ID":"t1","Name":"Bash","Arg":"go test","Detail":"","State":"ok","Input":"go test ./...",` +
				`"Waiting":true}],"At":"2026-12-31T10:00:00Z"},{"Kind":5,"Text":"","Tools":[{"ID":"t1","Name":"","Arg":"",` +
				`"Detail":"FAIL","State":"failed","Output":"FAIL"}],"At":"2026-12-31T10:00:00Z"}]}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given an engine whose answers name tt.protocol, and a job taken from it
			var reported string
			client := serveRunnerCalls(t, "k", func(w http.ResponseWriter, r *http.Request) {
				if tt.protocol != "" {
					w.Header().Set(runner.ProtocolHeader, tt.protocol)
				}
				if r.URL.Path == "/runner/v1/jobs/take" {
					writeJSON(t, w, runner.TakenJob{Job: 4})
					return
				}
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
				}
				reported = string(body)
				writeJSON(t, w, runner.ReportReceipt{Stored: true})
			})
			if _, _, _, err := client.TakeJob(t.Context(), "r1"); err != nil {
				t.Fatal(err)
			}

			// When reporting a started call and its answer
			at := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
			_, _, _, err := client.ReportJob(t.Context(), "r1", 4, 1, []runner.Output{
				{Kind: runner.Tools, At: at, Tools: []runner.ToolCall{
					{ID: "t1", Name: "Bash", Arg: "go test", State: "ok", Input: "go test ./...", Waiting: true},
				}},
				{Kind: runner.Answer, At: at, Tools: []runner.ToolCall{
					{ID: "t1", Detail: "FAIL", State: "failed", Output: "FAIL"},
				}},
			}, "", nil)
			if err != nil {
				t.Fatal(err)
			}

			// Then the report holds what that engine reads
			if diff := cmp.Diff(tt.want, reported); diff != "" {
				t.Errorf("report (-want +got):\n%s", diff)
			}
		})
	}
}

func TestClient_AnnouncesDrainingAndReadsHowManyRunsHoldItsPlaces(t *testing.T) {
	t.Parallel()

	// Given an engine's side that records the bodies it is sent and answers that 2 runs hold r1's places
	var mu sync.Mutex
	var bodies []string
	client := serveRunnerCalls(t, "k", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		mu.Lock()
		bodies = append(bodies, strings.TrimSpace(string(body)))
		mu.Unlock()
		if r.URL.Path == "/runner/v1/places" {
			writeJSON(t, w, runner.HeldPlaces{Held: 2})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	// When r1 announces itself draining, then asks how many runs hold its places
	err := client.Announce(t.Context(), "r1", runner.Announcement{Places: 3, Draining: true, Session: "s1"})
	held, heldErr := client.HeldPlaces(t.Context(), "r1")

	// Then the announcement carried draining, the question named r1, and it read 2 places held
	if err := errors.Join(err, heldErr); err != nil {
		t.Fatal(err)
	}
	want := []string{
		`{"holder":"r1","places":3,"draining":true,"session":"s1","protocol":` + strconv.Itoa(runner.ProtocolVersion) + `}`,
		`{"holder":"r1"}`,
	}
	if diff := cmp.Diff(want, bodies); diff != "" {
		t.Errorf("bodies (-want +got):\n%s", diff)
	}
	if held != 2 {
		t.Errorf("held = %d, want 2", held)
	}
}

func TestClient_SendsAReportAgainWithItsNumberUntilItIsAnswered(t *testing.T) {
	t.Parallel()

	// Given an engine's side that drops the connection on the first try of a call and fails the second with 503
	var mu sync.Mutex
	var numbers []int64
	client := serveRunnerCalls(t, "k", func(w http.ResponseWriter, r *http.Request) {
		var body runner.ReportBody
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		mu.Lock()
		numbers = append(numbers, body.Number)
		try := len(numbers)
		mu.Unlock()
		switch try {
		case 1:
			conn, _, err := http.NewResponseController(w).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			_ = conn.Close()
		case 2:
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			writeJSON(t, w, runner.ReportReceipt{Stop: &runner.TurnStop{Cause: runner.StopTimeLimit}})
		}
	})

	// When sending report 3 of job 9
	stored, expected, stop, err := client.ReportJob(t.Context(), "r1", 9, 3, nil, "s", nil)

	// Then it was sent three times as report 3, and the third answer is the call's
	if diff := cmp.Diff([]int64{3, 3, 3}, numbers); diff != "" {
		t.Errorf("numbers sent (-want +got):\n%s", diff)
	}
	if err != nil {
		t.Fatal(err)
	}
	if stored || expected != 0 || stop == nil || stop.Cause != runner.StopTimeLimit {
		t.Errorf("answer = %v, %d, %+v; want not stored, 0 and the time limit's stop", stored, expected, stop)
	}
}

func TestClient_LogsEachFailedTryWithItsPathAndStatusButNotTheKey(t *testing.T) {
	t.Parallel()

	// Given an engine's side that fails the first two tries of a call with 500, and a client that logs
	var tries atomic.Int32
	client := serveRunnerCalls(t, "s3cret-k3y", func(w http.ResponseWriter, _ *http.Request) {
		if tries.Add(1) <= 2 {
			http.Error(w, `{"error":"store failed"}`, http.StatusInternalServerError)
			return
		}
		writeJSON(t, w, runner.ReportReceipt{Stored: true})
	})
	var logged strings.Builder
	client.Logger = slog.New(slog.NewTextHandler(&logged, nil))

	// When sending report 1 of job 9
	if _, _, _, err := client.ReportJob(t.Context(), "r1", 9, 1, nil, "s", nil); err != nil {
		t.Fatal(err)
	}

	// Then each failed try is logged with the path, the status and its try number, and the key is nowhere
	got := logged.String()
	for _, want := range []string{"jobs/9/report", "status=500", "try=1", "try=2"} {
		if !strings.Contains(got, want) {
			t.Errorf("log = %q, want it to hold %q", got, want)
		}
	}
	if strings.Contains(got, "s3cret-k3y") {
		t.Errorf("log = %q, holds the key", got)
	}
}

func TestClient_TurnsAConflictIntoAJobRefusalWithoutSendingAgain(t *testing.T) {
	t.Parallel()

	// Given an engine's side that answers 409 with its reason
	var tries atomic.Int32
	client := serveRunnerCalls(t, "k", func(w http.ResponseWriter, _ *http.Request) {
		tries.Add(1)
		w.WriteHeader(http.StatusConflict)
		writeJSON(t, w, runner.ProtocolError{Error: "held by \"other\""})
	})

	// When answering an action
	err := client.AnswerAction(t.Context(), "r1", 2, runner.ActionAnswer{})

	// Then the error is a job refusal naming the reason, sent once
	if !errors.Is(err, factory.ErrJobRefused) {
		t.Errorf("err = %v, want factory.ErrJobRefused", err)
	}
	if err != nil && !strings.Contains(err.Error(), `held by "other"`) {
		t.Errorf("err = %v, want the reason", err)
	}
	if got := tries.Load(); got != 1 {
		t.Errorf("tries = %d, want 1", got)
	}
}

func TestClient_RefusesAtOnceWhenTheEngineNeedsANewerProtocol(t *testing.T) {
	t.Parallel()

	// Given an engine's side that answers 426
	var tries atomic.Int32
	client := serveRunnerCalls(t, "k", func(w http.ResponseWriter, _ *http.Request) {
		tries.Add(1)
		w.WriteHeader(http.StatusUpgradeRequired)
		writeJSON(t, w, runner.VersionRefusal{Error: "runner protocol 2 or newer is needed", Needed: 2})
	})

	// When announcing
	err := client.Announce(t.Context(), "r1", runner.Announcement{Places: 1})

	// Then the error names the refusal and is no job refusal, after one try
	if err == nil || errors.Is(err, factory.ErrJobRefused) || !strings.Contains(err.Error(), "426") {
		t.Errorf("err = %v, want a 426 refusal", err)
	}
	if got := tries.Load(); got != 1 {
		t.Errorf("tries = %d, want 1", got)
	}
}

func TestClient_TakeAsksAgainWhenNoJobCame(t *testing.T) {
	t.Parallel()

	// Given an engine's side that answers no job twice, then job 7
	var tries atomic.Int32
	client := serveRunnerCalls(t, "k", func(w http.ResponseWriter, _ *http.Request) {
		if tries.Add(1) <= 2 {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		writeJSON(t, w, runner.TakenJob{Job: 7, Request: runner.TurnRequest{RunID: 3, Prompt: "Build it."}})
	})

	// When taking a job
	id, req, ok, err := client.TakeJob(t.Context(), "r1")

	// Then it gets job 7 with its request
	if err != nil || !ok || id != 7 {
		t.Fatalf("TakeJob = %d, %v, %v; want job 7", id, ok, err)
	}
	if diff := cmp.Diff(runner.TurnRequest{RunID: 3, Prompt: "Build it."}, req); diff != "" {
		t.Errorf("request (-want +got):\n%s", diff)
	}
}

func TestClient_TakeAnswersNoJobWithoutAnErrorOnceItsContextEnds(t *testing.T) {
	t.Parallel()

	// Given an engine's side that holds every take until the call goes away
	held := make(chan struct{}, 1)
	client := serveRunnerCalls(t, "k", func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		held <- struct{}{}
		<-r.Context().Done()
	})
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		<-held
		cancel()
	}()

	// When the take's context ends while it is held
	_, _, ok, err := client.TakeAction(ctx, "r1")

	// Then it answers no action and no error
	if ok || err != nil {
		t.Errorf("TakeAction = %v, %v; want no action and no error", ok, err)
	}
}

func TestClient_GivesUpSendingAgainWhenTheCallsContextEnds(t *testing.T) {
	t.Parallel()

	// Given an engine's side that fails every call with 500
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var tries atomic.Int32
	client := serveRunnerCalls(t, "k", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if tries.Add(1) == 3 {
			cancel()
		}
		w.WriteHeader(http.StatusInternalServerError)
	})

	// When extending a job until the context ends after a few tries
	_, _, _, err := client.ExtendJob(ctx, "r1", 4)

	// Then the call ends with the context's error
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}

func TestClient_SendsAnExtensionAgainOnceOneTryOutlastsTheHeldTimeout(t *testing.T) {
	t.Parallel()

	// Given an engine's side whose first answer to an extension never comes and which answers the next at once, and a
	// client whose extensions may take 50 ms a try while its other calls may take a minute
	var calls atomic.Int64
	client := serveRunnerCalls(t, "k3y", func(w http.ResponseWriter, r *http.Request) {
		// The server sees the try's connection close only once the body was read.
		_, _ = io.Copy(io.Discard, r.Body)
		if calls.Add(1) == 1 {
			<-r.Context().Done()
			return
		}
		writeJSON(t, w, runner.Extension{Extended: true})
	})
	client.CallTimeout = time.Minute
	client.HeldTimeout = 50 * time.Millisecond

	// When extending job 4 within 10 s, as a lease
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	_, extended, _, err := client.ExtendJob(ctx, "r1", 4)

	// Then the extension is answered extended
	if !extended || err != nil {
		t.Errorf("extend = %t, %v; want extended", extended, err)
	}
}

func TestClient_SendsAStalledTakeAgainWithTheSameSessionAndNumberOnceOneTryOutlastsTheHeldTimeout(t *testing.T) {
	t.Parallel()

	// Given an engine's side that gives job 7 to every take but whose first answer never comes, and a client whose
	// takes may take 500 ms a try while its other calls may take a minute
	var mu sync.Mutex
	var bodies []runner.TakeBody
	client := serveRunnerCalls(t, "k3y", func(w http.ResponseWriter, r *http.Request) {
		var body runner.TakeBody
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		mu.Lock()
		bodies = append(bodies, body)
		first := len(bodies) == 1
		mu.Unlock()
		if first {
			<-r.Context().Done()
			return
		}
		writeJSON(t, w, runner.TakenJob{Job: 7})
	})
	client.CallTimeout = time.Minute
	client.HeldTimeout = 500 * time.Millisecond

	// When taking a job within 10 s, as a lease
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	id, _, ok, err := client.TakeJob(ctx, "r1")

	// Then job 7 is taken by a second try carrying the first one's session and take number
	if id != 7 || !ok || err != nil {
		t.Fatalf("take = %d, %t, %v; want job 7", id, ok, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 2 || bodies[0].Session == "" || bodies[0] != bodies[1] {
		t.Errorf("takes = %+v, want two with the same session and number", bodies)
	}
}

func TestClient_NumbersEachNewTakeAboveTheOneBeforeInOneSession(t *testing.T) {
	t.Parallel()

	// Given an engine's side that gives a job to every take
	var mu sync.Mutex
	var bodies []runner.TakeBody
	client := serveRunnerCalls(t, "k3y", func(w http.ResponseWriter, r *http.Request) {
		var body runner.TakeBody
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		mu.Lock()
		bodies = append(bodies, body)
		mu.Unlock()
		writeJSON(t, w, runner.TakenJob{Job: 1})
	})

	// When taking a job, an action and a job
	for _, take := range []func() error{
		func() error { _, _, _, err := client.TakeJob(t.Context(), "r1"); return err },
		func() error { _, _, _, err := client.TakeAction(t.Context(), "r1"); return err },
		func() error { _, _, _, err := client.TakeJob(t.Context(), "r1"); return err },
	} {
		if err := take(); err != nil {
			t.Fatal(err)
		}
	}

	// Then the three takes carry one session and growing numbers
	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 3 || bodies[0].Session == "" || bodies[1].Session != bodies[0].Session ||
		bodies[2].Session != bodies[0].Session || bodies[0].Take >= bodies[1].Take || bodies[1].Take >= bodies[2].Take {
		t.Errorf("takes = %+v, want one session and growing numbers", bodies)
	}
}

func TestClient_SendsATakeThatEndedAgainUnderANewNumber(t *testing.T) {
	t.Parallel()

	// Given an engine's side that answers the first take that it has ended and gives job 7 to the next
	var mu sync.Mutex
	var bodies []runner.TakeBody
	client := serveRunnerCalls(t, "k", func(w http.ResponseWriter, r *http.Request) {
		var body runner.TakeBody
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		mu.Lock()
		bodies = append(bodies, body)
		first := len(bodies) == 1
		mu.Unlock()
		if first {
			w.WriteHeader(http.StatusGone)
			return
		}
		writeJSON(t, w, runner.TakenJob{Job: 7})
	})

	// When taking a job
	id, _, ok, err := client.TakeJob(t.Context(), "r1")

	// Then job 7 is taken by a second take of the same session numbered one above the first
	if id != 7 || !ok || err != nil {
		t.Fatalf("take = %d, %t, %v; want job 7", id, ok, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 2 || bodies[1].Session != bodies[0].Session || bodies[1].Take != bodies[0].Take+1 {
		t.Errorf("takes = %+v, want two of one session, the second numbered one above the first", bodies)
	}
}

func TestClient_LogsATakeThatEndedBeforeSendingANewOne(t *testing.T) {
	t.Parallel()

	// Given an engine's side that answers the first take that it has ended and gives job 7 to the next, and a client
	// that logs
	var tries atomic.Int32
	client := serveRunnerCalls(t, "k", func(w http.ResponseWriter, _ *http.Request) {
		if tries.Add(1) == 1 {
			http.Error(w, `{"error":"session ended"}`, http.StatusGone)
			return
		}
		writeJSON(t, w, runner.TakenJob{Job: 7})
	})
	var logged strings.Builder
	client.Logger = slog.New(slog.NewTextHandler(&logged, nil))

	// When taking a job
	if _, _, _, err := client.TakeJob(t.Context(), "r1"); err != nil {
		t.Fatal(err)
	}

	// Then the ended take is logged with the path and its status
	got := logged.String()
	for _, want := range []string{"jobs/take", "status=410"} {
		if !strings.Contains(got, want) {
			t.Errorf("log = %q, want it to hold %q", got, want)
		}
	}
}

func TestClient_WaitsBeforeSendingATakeThatEndedAgain(t *testing.T) {
	t.Parallel()

	// Given an engine's side that answers every take that it has ended, and a client that waits an hour before it
	// sends a call again
	var tries atomic.Int32
	client := serveRunnerCalls(t, "k", func(w http.ResponseWriter, _ *http.Request) {
		tries.Add(1)
		w.WriteHeader(http.StatusGone)
	})
	client.RetryWait = time.Hour

	// When taking an action for 200 ms
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	_, _, ok, err := client.TakeAction(ctx, "r1")

	// Then it answers no action and no error, having sent one take
	if ok || err != nil {
		t.Errorf("TakeAction = %v, %v; want no action and no error", ok, err)
	}
	if n := tries.Load(); n != 1 {
		t.Errorf("takes sent = %d, want 1", n)
	}
}

func TestClient_TakesTheJobAnsweredAsItsContextEnds(t *testing.T) {
	t.Parallel()

	// Given an engine's side that answers job 7 to a take whose context ends as the answer comes
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	client := &runner.Client{BaseURL: "http://engine.example.com", Key: "k", HTTP: &http.Client{
		Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			cancel()
			return &http.Response{
				StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"job":7}`)),
			}, nil
		}),
	}}

	// When taking a job
	id, _, ok, err := client.TakeJob(ctx, "r1")

	// Then it takes job 7
	if id != 7 || !ok || err != nil {
		t.Errorf("take = %d, %t, %v; want job 7", id, ok, err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestClient_TellsARefusalOfItsKeyFromOtherRefusals(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		status int
		text   string
		wrong  bool
	}{
		{"the engine's 401", http.StatusUnauthorized, "the runner key is missing or wrong", true},
		{"a proxy's 401", http.StatusUnauthorized, "sign in to the proxy", false},
		{"403", http.StatusForbidden, "the runner key is missing or wrong", false},
		{"400", http.StatusBadRequest, "the runner key is missing or wrong", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			// Given an engine's side that answers every call with the status and text
			var tries atomic.Int32
			client := serveRunnerCalls(t, "k", func(w http.ResponseWriter, _ *http.Request) {
				tries.Add(1)
				w.WriteHeader(c.status)
				writeJSON(t, w, runner.ProtocolError{Error: c.text})
			})

			// When announcing, for at most 10 seconds
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			err := client.Announce(ctx, "r1", runner.Announcement{Places: 1})

			// Then the error is a refusal, one of the key only for the engine's 401, after one try
			if !errors.Is(err, runner.ErrCallRefused) {
				t.Errorf("Announce: %v, want runner.ErrCallRefused", err)
			}
			if got := errors.Is(err, runner.ErrWrongKey); got != c.wrong {
				t.Errorf("errors.Is(%v, ErrWrongKey) = %v, want %v", err, got, c.wrong)
			}
			if got := tries.Load(); got != 1 {
				t.Errorf("tries = %d, want 1", got)
			}
		})
	}
}

func TestClient_KeepsARefusalOfItsKeyThatCameAsItsContextEnded(t *testing.T) {
	t.Parallel()

	// Given an engine whose refusal of the key arrives just as the call's context ends
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	client := &runner.Client{BaseURL: "http://engine.example.com", Key: "k", HTTP: &http.Client{
		Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			cancel()
			return &http.Response{
				StatusCode: http.StatusUnauthorized, Header: http.Header{},
				Body: io.NopCloser(strings.NewReader(`{"error":"the runner key is missing or wrong"}`)),
			}, nil
		}),
	}}

	// When announcing
	err := client.Announce(ctx, "r1", runner.Announcement{Places: 1})

	// Then the error is the refusal of the key
	if !errors.Is(err, runner.ErrWrongKey) {
		t.Errorf("Announce: %v, want runner.ErrWrongKey", err)
	}
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

func TestClient_KeepsARefusalOfItsKeyWhoseBodyComesAfterItsContextEnded(t *testing.T) {
	t.Parallel()

	// Given an engine whose refusal of the key has arrived up to its body, which comes 100 ms after the call's
	// context ended
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	body := strings.NewReader(`{"error":"the runner key is missing or wrong"}`)
	client := &runner.Client{BaseURL: "http://engine.example.com", Key: "k", HTTP: &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusUnauthorized, Header: http.Header{},
				Body: io.NopCloser(readerFunc(func(p []byte) (int, error) {
					if ctx.Err() == nil {
						cancel()
						select {
						case <-req.Context().Done():
							return 0, req.Context().Err()
						case <-time.After(100 * time.Millisecond):
						}
					}
					return body.Read(p)
				})),
			}, nil
		}),
	}}

	// When announcing
	err := client.Announce(ctx, "r1", runner.Announcement{Places: 1})

	// Then the error is the refusal of the key
	if !errors.Is(err, runner.ErrWrongKey) {
		t.Errorf("Announce: %v, want runner.ErrWrongKey", err)
	}
}

func TestClient_GivesUpSoonOnARefusalWhoseBodyDoesNotComeAfterItsContextEnded(t *testing.T) {
	t.Parallel()

	// Given a 401 whose body never comes, and a call allowed an hour whose context ends while it waits for the body
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	client := &runner.Client{
		BaseURL: "http://engine.example.com", Key: "k", CallTimeout: time.Hour,
		HTTP: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusUnauthorized, Header: http.Header{},
				Body: io.NopCloser(readerFunc(func([]byte) (int, error) {
					cancel()
					<-req.Context().Done()
					return 0, req.Context().Err()
				})),
			}, nil
		})},
	}
	returned := make(chan error, 1)

	// When announcing
	go func() { returned <- client.Announce(ctx, "r1", runner.Announcement{Places: 1}) }()

	// Then it fails as cancelled long before the hour passed
	select {
	case err := <-returned:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Announce: %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("Announce still waits for the body 5 seconds after its context ended")
	}
}

func TestClient_SendsNothingOnceItsContextEnded(t *testing.T) {
	t.Parallel()

	// Given a call's context that has ended
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var sent atomic.Int32
	client := &runner.Client{BaseURL: "http://engine.example.com", Key: "k", HTTP: &http.Client{
		Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			sent.Add(1)
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: http.NoBody}, nil
		}),
	}}

	// When announcing
	err := client.Announce(ctx, "r1", runner.Announcement{Places: 1})

	// Then it fails as cancelled and no request was sent
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Announce: %v, want context.Canceled", err)
	}
	if n := sent.Load(); n != 0 {
		t.Errorf("requests sent = %d, want 0", n)
	}
}

func TestClient_SendsACallAgainAfterA5xxAnswerWithoutCallingItARefusal(t *testing.T) {
	t.Parallel()

	// Given an engine's side that answers 503 twice, then takes the call
	var tries atomic.Int32
	client := serveRunnerCalls(t, "k", func(w http.ResponseWriter, _ *http.Request) {
		if tries.Add(1) <= 2 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	})

	// When announcing
	err := client.Announce(t.Context(), "r1", runner.Announcement{Places: 1})

	// Then the announcement was taken on the third try
	if got := tries.Load(); got != 3 {
		t.Errorf("tries = %d, want 3", got)
	}
	if err != nil {
		t.Errorf("Announce: %v", err)
	}
}
