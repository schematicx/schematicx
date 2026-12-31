package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/httpapi"
	"github.com/schematicx/schematicx/internal/runner"
)

const runnerKey = "the-runner-key"

// runnerServer is the runner API a fixture's runner reaches its engine through.
type runnerServer struct {
	url string
}

// overHTTP starts a fixture's runner taking its engine's jobs through the runner API, set up by configure when it is
// set and served on a server of its own, with calls sent through wrap's transport around the server's when wrap is
// set.
func overHTTP(wrap func(http.RoundTripper) http.RoundTripper, configure func(*httpapi.RunnerAPI)) (*runnerServer,
	func(*testing.T, *engine.Engine, *runner.Work),
) {
	api := &runnerServer{}
	return api, func(t *testing.T, eng *engine.Engine, work *runner.Work) {
		t.Helper()
		runnerAPI := httpapi.NewRunner(eng, runnerKey, slog.New(slog.DiscardHandler))
		if configure != nil {
			configure(runnerAPI)
		}
		server := httptest.NewServer(runnerAPI)
		t.Cleanup(server.Close)
		api.url = server.URL
		transport := server.Client().Transport
		if wrap != nil {
			transport = wrap(transport)
		}
		runJobsOf(t, &runner.Client{
			BaseURL: server.URL, Key: runnerKey, HTTP: &http.Client{Transport: transport}, RetryWait: time.Millisecond,
		}, work)
	}
}

// newServerOverHTTP is newServer whose engine's runner takes its jobs through the runner API, as overHTTP starts it.
func newServerOverHTTP(t *testing.T, wrap func(http.RoundTripper) http.RoundTripper,
	configure func(*httpapi.RunnerAPI),
) (fixture, *runnerServer) {
	t.Helper()
	api, run := overHTTP(wrap, configure)
	server := httptest.NewUnstartedServer(nil)
	f := newRouterRunning(t, server.Listener.Addr().String(), testWorkItems, 0, run)
	server.Config.Handler = f.handler
	server.Start()
	t.Cleanup(server.Close)
	f.server = server
	return f, api
}

// postRunner posts body to path under the runner API at url with the authorization and protocol headers given, and
// answers the status and body.
func postRunner(t *testing.T, url, path, authorization, protocol, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url+runner.ProtocolPath+path,
		strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	if protocol != "" {
		req.Header.Set(runner.ProtocolHeader, protocol)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(data)
}

var currentProtocol = strconv.Itoa(runner.ProtocolVersion)

// firstJob waits for the first job of run 1, the first run of a fresh store, until ready says it is the one wanted.
func firstJob(t *testing.T, f fixture, ready func(factory.Job) bool) factory.Job {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		jobs, err := f.store.JobsOfRun(t.Context(), 1)
		if err != nil {
			t.Fatal(err)
		}
		for _, j := range jobs {
			if j.Kind == factory.JobTurn && ready(j) {
				return j
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("no such job of run 1 came; jobs %+v", jobs)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// runInBackground runs eng.RunOnce until it ends and answers its error on the channel.
func runInBackground(t *testing.T, eng *engine.Engine) <-chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- eng.RunOnce(t.Context()) }()
	return done
}

func TestRunnerAPI_RefusesACallWithoutTheRightKeyAndLogsItWithoutTheKey(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name          string
		authorization string
	}{
		{name: "missing", authorization: ""},
		{name: "wrong", authorization: "Bearer a-wrong-runner-key"},
		{name: "not a bearer", authorization: runnerKey},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			// Given the runner API of a real engine, logging to a buffer
			f := newRouter(t, "127.0.0.1:0")
			var logs syncBuffer
			logger := slog.New(slog.NewTextHandler(&logs, nil))
			server := httptest.NewServer(httpapi.NewRunner(f.engine, runnerKey, logger))
			t.Cleanup(server.Close)

			// When announcing with the key missing or wrong
			status, _ := postRunner(t, server.URL, "announce", c.authorization, currentProtocol,
				`{"holder":"r1","places":1,"protocol":1}`)

			// Then it answers 401 and the log names the refused call but neither key nor the header's value
			if status != http.StatusUnauthorized {
				t.Errorf("status = %d, want 401", status)
			}
			log := logs.String()
			if !strings.Contains(log, "refused a runner call") || !strings.Contains(log, "/runner/v1/announce") {
				t.Errorf("log %q does not name the refused call", log)
			}
			for _, secret := range []string{runnerKey, "a-wrong-runner-key", "Bearer"} {
				if strings.Contains(log, secret) {
					t.Errorf("log %q holds %q", log, secret)
				}
			}
		})
	}
}

func TestRunnerAPI_RefusesAnOlderProtocolWith426AndGivesThatRunnerNoWaitingJob(t *testing.T) {
	t.Parallel()

	// Given a run whose turn's job waits, with the fixture's runner's takes of jobs held back
	release := make(chan struct{})
	f, api := newServerOverHTTP(t, func(base http.RoundTripper) http.RoundTripper {
		return roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if strings.HasSuffix(req.URL.Path, "/jobs/take") {
				select {
				case <-release:
				case <-req.Context().Done():
					return nil, req.Context().Err()
				}
			}
			return base.RoundTrip(req)
		})
	}, nil)
	eng, gate := newStreamEngine(t, f)
	openGate(t, gate)
	ran := runInBackground(t, eng)
	waiting := firstJob(t, f, func(factory.Job) bool { return true })

	// When a runner of protocol 0 announces itself as the fixture's runner, then takes a job
	auth := "Bearer " + runnerKey
	announced, announceBody := postRunner(t, api.url, "announce", auth, "0", `{"holder":"local","places":1}`)
	took, _ := postRunner(t, api.url, "jobs/take", auth, "0", `{"holder":"local"}`)

	// Then both answer 426 naming the protocol needed, and the job still waits untaken until the fixture's runner
	// takes it and the run ends done
	if announced != http.StatusUpgradeRequired || took != http.StatusUpgradeRequired {
		t.Errorf("announce = %d, take = %d; want 426 and 426", announced, took)
	}
	var refusal runner.VersionRefusal
	if err := json.Unmarshal([]byte(announceBody), &refusal); err != nil || refusal.Needed != runner.OldestProtocolVersion {
		t.Errorf("426 body %q, want one needing protocol %d", announceBody, runner.OldestProtocolVersion)
	}
	job, err := f.store.Job(t.Context(), waiting.ID)
	if err != nil {
		t.Fatal(err)
	}
	if job.Holder != "" {
		t.Errorf("job %d held by %q after the refused take, want untaken", job.ID, job.Holder)
	}
	close(release)
	if err := <-ran; err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if d := detailOf(t, f); d.Status != "done" {
		t.Errorf("status = %s, want done", d.Status)
	}
}

func TestRunnerAPI_RefusesAnOversizedOrInvalidBodyWhileAnotherRunGoesOn(t *testing.T) {
	t.Parallel()

	// Given a run whose turn is under way, its program waiting on a gate
	f, api := newServerOverHTTP(t, nil, nil)
	eng, gate := newStreamEngine(t, f)
	ran := runInBackground(t, eng)
	taken := firstJob(t, f, func(j factory.Job) bool { return j.Holder != "" })
	auth := "Bearer " + runnerKey

	// When an announcement over the limit, one of no places, a report with an unknown field and one that is not JSON
	// come in
	huge := `{"holder":"local","places":1,"unavailable":{"claude":"` + strings.Repeat("x", 128<<10) + `"}}`
	tooLarge, _ := postRunner(t, api.url, "announce", auth, currentProtocol, huge)
	noPlaces, _ := postRunner(t, api.url, "announce", auth, currentProtocol, `{"holder":"other","places":0}`)
	reports := "jobs/" + strconv.FormatInt(taken.ID, 10) + "/reports"
	unknown, _ := postRunner(t, api.url, reports, auth, currentProtocol,
		`{"holder":"local","number":1,"end":{"StartFailure":"x"},"surprise":true}`)
	broken, _ := postRunner(t, api.url, reports, auth, currentProtocol, `{"holder":"local","number":1,`)
	openGate(t, gate)

	// Then they answer 413, 400, 400 and 400, and the run going on ends done
	if diff := cmp.Diff([]int{413, 400, 400, 400}, []int{tooLarge, noPlaces, unknown, broken}); diff != "" {
		t.Errorf("statuses (-want +got):\n%s", diff)
	}
	if err := <-ran; err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if d := detailOf(t, f); d.Status != "done" {
		t.Errorf("status = %s, want done", d.Status)
	}
}

func TestRunnerAPI_NamesItsProtocolVersionOnAnAnswer(t *testing.T) {
	t.Parallel()

	// Given a runner API that holds a take for a millisecond
	_, api := newServerOverHTTP(t, nil, func(a *httpapi.RunnerAPI) { a.HoldFor = time.Millisecond })

	// When a runner of protocol 1 takes a job
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, api.url+runner.ProtocolPath+"jobs/take",
		strings.NewReader(`{"holder":"old","session":"s1","take":1}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+runnerKey)
	req.Header.Set(runner.ProtocolHeader, "1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()

	// Then it is answered, naming the engine's version 2
	if got := resp.Header.Get(runner.ProtocolHeader); resp.StatusCode != http.StatusNoContent || got != "2" {
		t.Errorf("answer = %d with protocol %q, want 204 with 2", resp.StatusCode, got)
	}
}

func TestRunnerAPI_TakeAnswersNoJobOnceItHasHeldTheCall(t *testing.T) {
	t.Parallel()

	// Given the runner API of a real engine with no job, holding takes for 20 ms
	f := newRouter(t, "127.0.0.1:0")
	api := httpapi.NewRunner(f.engine, runnerKey, slog.New(slog.DiscardHandler))
	api.HoldFor = 20 * time.Millisecond
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)

	// When a runner takes a job
	status, body := postRunner(t, server.URL, "jobs/take", "Bearer "+runnerKey, currentProtocol, `{"holder":"r1","session":"s1","take":1}`)

	// Then it answers 204, no job
	if status != http.StatusNoContent || body != "" {
		t.Errorf("take = %d %q, want 204 without a body", status, body)
	}
}

func TestRunnerAPI_TakeHeldOpenGetsAJobThatComesDuringTheHold(t *testing.T) {
	t.Parallel()

	// Given the fixture's runner, local, whose own takes of jobs are held back, and a second runner API of the same
	// engine that holds takes for up to 20 s and tells when one reached the engine
	release := make(chan struct{})
	f, _ := newServerOverHTTP(t, func(base http.RoundTripper) http.RoundTripper {
		return roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if strings.HasSuffix(req.URL.Path, "/jobs/take") {
				select {
				case <-release:
				case <-req.Context().Done():
					return nil, req.Context().Err()
				}
			}
			return base.RoundTrip(req)
		})
	}, nil)
	defer close(release)
	eng, _ := newStreamEngine(t, f)
	entered := make(chan struct{})
	api := httpapi.NewRunner(&enteringJobs{Jobs: eng, entered: entered}, runnerKey, slog.New(slog.DiscardHandler))
	api.HoldFor = 20 * time.Second
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	auth := "Bearer " + runnerKey

	// When a take as local reaches the engine before the run that makes a job starts
	type answer struct {
		status int
		body   string
	}
	took := make(chan answer, 1)
	go func() {
		status, body := postRunner(t, server.URL, "jobs/take", auth, currentProtocol,
			`{"holder":"local","session":"s1","take":1}`)
		took <- answer{status, body}
	}()
	select {
	case <-entered:
	case got := <-took:
		t.Fatalf("take = %d %q before it reached the engine, want it held", got.status, got.body)
	}
	ran := runInBackground(t, eng)
	got := <-took

	// Then that same take answers 200 with the run's job
	var job runner.TakenJob
	if err := json.Unmarshal([]byte(got.body), &job); got.status != http.StatusOK || err != nil || job.Request.Ref != "G-1" {
		t.Fatalf("take = %d %q, want 200 with G-1's job", got.status, got.body)
	}
	reports := "jobs/" + strconv.FormatInt(job.Job, 10) + "/reports"
	if status, body := postRunner(t, server.URL, reports, auth, currentProtocol,
		`{"holder":"local","number":1,"end":{"StartFailure":"ended by the test"}}`); status != http.StatusOK {
		t.Fatalf("report the end = %d %q", status, body)
	}
	if err := <-ran; err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
}

// enteringJobs closes entered once a take of a job reached its Jobs.
type enteringJobs struct {
	httpapi.Jobs
	entered chan struct{}
	once    sync.Once
}

func (e *enteringJobs) TakeJob(ctx context.Context, holder string) (int64, runner.TurnRequest, bool, error) {
	e.once.Do(func() { close(e.entered) })
	return e.Jobs.TakeJob(ctx, holder)
}

func TestRunnerAPI_RefusesAReportNumberedBelow1AndStillStoresReport1(t *testing.T) {
	t.Parallel()

	// Given a run whose runner's first report is held until reports numbered 0 and without a number were sent for
	// its job
	var refused []int
	var once sync.Once
	f, _ := newServerOverHTTP(t, func(base http.RoundTripper) http.RoundTripper {
		return roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if strings.HasSuffix(req.URL.Path, "/reports") {
				once.Do(func() {
					refused = sendInstead(t, base, req, `{"holder":"local","number":0}`, `{"holder":"local"}`)
				})
			}
			return base.RoundTrip(req)
		})
	}, nil)
	eng, gate := newStreamEngine(t, f)
	openGate(t, gate)

	// When the run goes to its end
	if err := eng.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then both answer 400, and the run stored its reports from 1 and ended done
	if diff := cmp.Diff([]int{400, 400}, refused); diff != "" {
		t.Errorf("statuses (-want +got):\n%s", diff)
	}
	if status, entries := entriesOf(t, f); status != "done" || len(entries) == 0 {
		t.Errorf("status = %s with %d entries, want done with entries", status, len(entries))
	}
}

func TestRunnerAPI_RefusesAnActionsAnswerThatIsMissingOrNullAndTakesTheAnswerAfter(t *testing.T) {
	t.Parallel()

	// Given a run whose runner's first answer to an action is held until answers without one and with null were
	// sent for the action
	var refused []int
	var once sync.Once
	f, _ := newServerOverHTTP(t, func(base http.RoundTripper) http.RoundTripper {
		return roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if strings.HasSuffix(req.URL.Path, "/answer") {
				once.Do(func() {
					refused = sendInstead(t, base, req, `{"holder":"local"}`, `{"holder":"local","answer":null}`)
				})
			}
			return base.RoundTrip(req)
		})
	}, nil)
	eng, gate := newStreamEngine(t, f)
	openGate(t, gate)

	// When the run goes to its end; one that took a missing answer as an empty one would wait on its action
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	if err := eng.RunOnce(ctx); err != nil {
		t.Errorf("RunOnce: %v", err)
	}

	// Then both answer 400, and the run ended done
	if diff := cmp.Diff([]int{400, 400}, refused); diff != "" {
		t.Errorf("statuses (-want +got):\n%s", diff)
	}
	if d := detailOf(t, f); d.Status != "done" {
		t.Errorf("status = %s, want done", d.Status)
	}
}

func TestRunner_FailsTheRunAtOnceWithTheRefusalWhenAReportIsOverTheBodyLimit(t *testing.T) {
	t.Parallel()

	// Given a run whose runner's first report is sent padded with whitespace past the runner API's body limit of
	// 64 KiB
	var once sync.Once
	f, _ := newServerOverHTTP(t, func(base http.RoundTripper) http.RoundTripper {
		return roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if strings.HasSuffix(req.URL.Path, "/reports") {
				once.Do(func() {
					body, err := io.ReadAll(req.Body)
					if err != nil {
						t.Error(err)
					}
					padded := slices.Concat(body, bytes.Repeat([]byte(" "), 128<<10))
					req = req.Clone(req.Context())
					req.Body, req.ContentLength = io.NopCloser(bytes.NewReader(padded)), int64(len(padded))
				})
			}
			return base.RoundTrip(req)
		})
	}, func(a *httpapi.RunnerAPI) { a.MaxBody = 64 << 10 })
	eng, gate := newStreamEngine(t, f)
	openGate(t, gate)

	// When the run goes to its end
	if err := eng.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then it failed with the 413 refusal of report 1, not for a lease that was not extended
	if d := detailOf(t, f); d.Status == "done" ||
		!strings.Contains(d.Run.FailureReason, "refused report 1") || !strings.Contains(d.Run.FailureReason, "413") {
		t.Errorf("status = %s, run = %+v; want failed with the 413 refusal of report 1", d.Status, d.Run)
	}
}

func TestRunnerAPI_AnswersARefusedJobWith409AndItsReason(t *testing.T) {
	t.Parallel()

	// Given the runner API of a real engine on which no action waits
	f := newRouter(t, "127.0.0.1:0")
	server := httptest.NewServer(httpapi.NewRunner(f.engine, runnerKey, slog.New(slog.DiscardHandler)))
	t.Cleanup(server.Close)

	// When a runner answers action 99
	status, body := postRunner(t, server.URL, "actions/99/answer", "Bearer "+runnerKey, currentProtocol,
		`{"holder":"r1","answer":{"Bool":true}}`)

	// Then it answers 409 with the refusal's reason
	var e runner.ProtocolError
	if err := json.Unmarshal([]byte(body), &e); err != nil {
		t.Fatalf("body %q: %v", body, err)
	}
	if status != http.StatusConflict || !strings.Contains(e.Error, factory.ErrJobRefused.Error()) {
		t.Errorf("answer = %d %q, want 409 naming the refusal", status, body)
	}
}

func TestRunnerAPI_AnswersADetachedJobWith503(t *testing.T) {
	t.Parallel()

	// Given the runner API of an engine that has left job 7 to its runner as it shuts down
	f := newRouter(t, "127.0.0.1:0")
	jobs := detachedJobs{Jobs: f.engine}
	server := httptest.NewServer(httpapi.NewRunner(jobs, runnerKey, slog.New(slog.DiscardHandler)))
	t.Cleanup(server.Close)

	// When the runner extends job 7
	status, body := postRunner(t, server.URL, "jobs/7/extend", "Bearer "+runnerKey, currentProtocol, `{"holder":"r1"}`)

	// Then it answers that the engine is stopping and did not take the call, which the runner's client sends again
	if status != http.StatusServiceUnavailable || !strings.Contains(body, httpapi.StoppingText) {
		t.Errorf("extend = %d %q, want 503 with %q", status, body, httpapi.StoppingText)
	}
}

// detachedJobs answers every extension as the engine does for a job it left to its runner as it shut down.
type detachedJobs struct {
	httpapi.Jobs
}

func (detachedJobs) ExtendJob(context.Context, string, int64) (time.Time, bool, *runner.TurnStop, error) {
	return time.Time{}, false, nil, factory.ErrJobDetached
}

// entriesOf is the run's entries of the work item G-1 without the times they were stored at.
func entriesOf(t *testing.T, f fixture) (string, []map[string]any) {
	t.Helper()
	d := detailOf(t, f)
	for _, e := range d.Run.Entries {
		delete(e, "at")
		delete(e, "ts")
	}
	return d.Status, d.Run.Entries
}

func TestRunner_OverAConnectionThatDropsDelaysAndRepeatsStoresWhatACleanOneDoes(t *testing.T) {
	t.Parallel()

	// Given one run whose runner reaches the engine over a clean connection, and one over a connection that drops
	// the answers of announcements, extensions and reports after sending them, sends them twice, and delays the rest,
	// and sends every take twice, dropping the first answer of each kind that gives a job or an action
	clean, _ := newServerOverHTTP(t, nil, nil)
	faults := newUnreliable()
	faulty, _ := newServerOverHTTP(t, func(base http.RoundTripper) http.RoundTripper {
		faults.base = base
		return faults
	}, nil)

	// When each run goes to its end
	var want, got []map[string]any
	var wantStatus, gotStatus string
	for _, run := range []struct {
		f       fixture
		status  *string
		entries *[]map[string]any
	}{{clean, &wantStatus, &want}, {faulty, &gotStatus, &got}} {
		eng, gate := newStreamEngine(t, run.f)
		openGate(t, gate)
		if err := eng.RunOnce(t.Context()); err != nil {
			t.Fatalf("RunOnce: %v", err)
		}
		*run.status, *run.entries = entriesOf(t, run.f)
	}

	// Then the faulty run stored the same entries and ended as the clean one, after faults of each kind, a job and an
	// action among the takes whose answers were dropped and sent twice
	if wantStatus != "done" || gotStatus != wantStatus {
		t.Errorf("status %q over the faulty connection, %q over the clean one; want both done", gotStatus, wantStatus)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("entries (-clean +faulty):\n%s", diff)
	}
	if dropped, repeated := faults.dropped.Load(), faults.repeated.Load(); dropped == 0 || repeated == 0 {
		t.Errorf("%d calls dropped and %d repeated, want some of each", dropped, repeated)
	}
	for _, kind := range []string{"jobs", "actions"} {
		if !faults.takeDropped[kind].Load() || faults.takeRepeated[kind].Load() == 0 {
			t.Errorf("%s: a given take dropped %t, given takes sent twice %d; want both", kind,
				faults.takeDropped[kind].Load(), faults.takeRepeated[kind].Load())
		}
	}
}

// unreliable sends announcements, extensions and reports in turn so that the answer is dropped after the call was
// served, the call is sent twice, or it is delayed. It sends every take twice and drops the first answer of each kind
// of take that gives something. An action's answer is only delayed: the engine refuses a second answer to an action.
type unreliable struct {
	base              http.RoundTripper
	calls             atomic.Int64
	dropped, repeated atomic.Int64
	// takeDropped and takeRepeated are, by kind of take, whether an answer giving something was dropped and how many
	// takes giving something were sent twice.
	takeDropped  map[string]*atomic.Bool
	takeRepeated map[string]*atomic.Int64
}

func newUnreliable() *unreliable {
	return &unreliable{
		takeDropped:  map[string]*atomic.Bool{"jobs": {}, "actions": {}},
		takeRepeated: map[string]*atomic.Int64{"jobs": {}, "actions": {}},
	}
}

func (u *unreliable) RoundTrip(req *http.Request) (*http.Response, error) {
	path := req.URL.Path
	if kind, ok := strings.CutSuffix(path, "/take"); ok {
		return u.take(req, kind[strings.LastIndex(kind, "/")+1:])
	}
	idempotent := strings.HasSuffix(path, "/announce") || strings.HasSuffix(path, "/extend") ||
		strings.HasSuffix(path, "/reports")
	n := u.calls.Add(1)
	if !idempotent || n%3 == 2 {
		select {
		case <-time.After(20 * time.Millisecond):
		case <-req.Context().Done():
			return nil, req.Context().Err()
		}
		return u.base.RoundTrip(req)
	}
	resp, err := u.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if n%3 == 0 {
		u.dropped.Add(1)
		return nil, errors.New("connection dropped after the call was served")
	}
	again := req.Clone(req.Context())
	body, err := req.GetBody()
	if err != nil {
		return nil, err
	}
	again.Body = body
	u.repeated.Add(1)
	return u.base.RoundTrip(again)
}

func (u *unreliable) take(req *http.Request, kind string) (*http.Response, error) {
	first, err := u.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	_, _ = io.Copy(io.Discard, first.Body)
	_ = first.Body.Close()
	again := req.Clone(req.Context())
	body, err := req.GetBody()
	if err != nil {
		return nil, err
	}
	again.Body = body
	resp, err := u.base.RoundTrip(again)
	if err != nil || first.StatusCode != http.StatusOK {
		return resp, err
	}
	u.takeRepeated[kind].Add(1)
	if u.takeDropped[kind].CompareAndSwap(false, true) {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		return nil, errors.New("connection dropped after the take was served")
	}
	return resp, nil
}

// sendInstead sends req through base once with each of bodies in its place and answers their statuses.
func sendInstead(t *testing.T, base http.RoundTripper, req *http.Request, bodies ...string) []int {
	t.Helper()
	statuses := make([]int, 0, len(bodies))
	for _, body := range bodies {
		other := req.Clone(req.Context())
		other.Body, other.ContentLength = io.NopCloser(strings.NewReader(body)), int64(len(body))
		resp, err := base.RoundTrip(other)
		if err != nil {
			t.Errorf("send %s: %v", body, err)
			continue
		}
		_ = resp.Body.Close()
		statuses = append(statuses, resp.StatusCode)
	}
	return statuses
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// syncBuffer is a bytes.Buffer safe for a logger's writes and a test's read at once.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// announcementRecorder is the engine's jobs, recording each announcement that reached them and answering held for
// the places held on every holder.
type announcementRecorder struct {
	httpapi.Jobs
	held int

	mu        sync.Mutex
	announced []runner.Announcement
}

func (a *announcementRecorder) Announce(ctx context.Context, holder string, an runner.Announcement) error {
	a.mu.Lock()
	a.announced = append(a.announced, an)
	a.mu.Unlock()
	return a.Jobs.Announce(ctx, holder, an)
}

func (a *announcementRecorder) HeldPlaces(context.Context, string) (int, error) { return a.held, nil }

func (a *announcementRecorder) announcements() []runner.Announcement {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.announced)
}

// serveRecordedRunnerAPI serves the runner API of a real engine through jobs that record its announcements and
// answer held places held.
func serveRecordedRunnerAPI(t *testing.T, held int) (*announcementRecorder, string) {
	t.Helper()
	f := newRouter(t, "127.0.0.1:0")
	jobs := &announcementRecorder{Jobs: f.engine, held: held}
	server := httptest.NewServer(httpapi.NewRunner(jobs, runnerKey, slog.New(slog.DiscardHandler)))
	t.Cleanup(server.Close)
	return jobs, server.URL
}

func TestRunnerAPI_AnnouncesADrainingRunnerAndAnswersHowManyRunsHoldItsPlaces(t *testing.T) {
	t.Parallel()

	// Given the runner API of a real engine whose jobs answer that 2 runs hold a runner's places
	jobs, url := serveRecordedRunnerAPI(t, 2)
	auth := "Bearer " + runnerKey

	// When r1 announces itself draining, then asks how many runs hold its places
	announced, _ := postRunner(t, url, "announce", auth, currentProtocol, `{"holder":"r1","places":1,"draining":true,"session":"s1"}`)
	asked, body := postRunner(t, url, "places", auth, currentProtocol, `{"holder":"r1"}`)

	// Then the announcement reached the engine draining, and the question answers 200 with 2 held
	if announced != http.StatusNoContent || asked != http.StatusOK {
		t.Fatalf("announce = %d, places = %d %q; want 204 and 200", announced, asked, body)
	}
	if diff := cmp.Diff([]runner.Announcement{{Places: 1, Draining: true, Session: "s1"}}, jobs.announcements()); diff != "" {
		t.Errorf("announcements (-want +got):\n%s", diff)
	}
	if strings.TrimSpace(body) != `{"held":2}` {
		t.Errorf("places answer = %q, want {\"held\":2}", body)
	}
}

func TestRunnerAPI_RefusesAnAnnouncementWithAnUnknownOrWronglyTypedDrainingAndChangesNothing(t *testing.T) {
	t.Parallel()

	// Given the runner API of a real engine
	jobs, url := serveRecordedRunnerAPI(t, 0)
	auth := "Bearer " + runnerKey

	// When announcements with a draining that is a string, a number, null, and a misspelled draining come in
	var statuses []int
	for _, body := range []string{
		`{"holder":"r1","places":1,"draining":"yes"}`,
		`{"holder":"r1","places":1,"draining":null}`,
		`{"holder":"r1","places":1,"draining":1}`,
		`{"holder":"r1","places":1,"drain":true}`,
	} {
		status, _ := postRunner(t, url, "announce", auth, currentProtocol, body)
		statuses = append(statuses, status)
	}

	// Then each answers 400, and no announcement reached the engine
	if diff := cmp.Diff([]int{400, 400, 400, 400}, statuses); diff != "" {
		t.Errorf("statuses (-want +got):\n%s", diff)
	}
	if got := jobs.announcements(); len(got) != 0 {
		t.Errorf("announcements = %+v, want none", got)
	}
}

func TestRunnerAPI_RefusesAQuestionOfThePlacesHeldThatNamesNoHolder(t *testing.T) {
	t.Parallel()

	// Given the runner API of a real engine
	_, url := serveRecordedRunnerAPI(t, 0)

	// When the places held are asked for without a holder
	status, _ := postRunner(t, url, "places", "Bearer "+runnerKey, currentProtocol, `{}`)

	// Then it answers 400
	if status != http.StatusBadRequest {
		t.Errorf("places = %d, want 400", status)
	}
}
