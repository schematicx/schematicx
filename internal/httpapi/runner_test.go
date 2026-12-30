package httpapi_test

import (
	"bytes"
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

// overHTTP starts a fixture's runner taking its engine's jobs through the runner API, served on a server of its own,
// with calls sent through wrap's transport around the server's when wrap is set.
func overHTTP(wrap func(http.RoundTripper) http.RoundTripper) (*runnerServer, func(*testing.T, *engine.Engine,
	*runner.Work),
) {
	api := &runnerServer{}
	return api, func(t *testing.T, eng *engine.Engine, work *runner.Work) {
		t.Helper()
		server := httptest.NewServer(httpapi.NewRunner(eng, runnerKey, slog.New(slog.DiscardHandler)))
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
func newServerOverHTTP(t *testing.T, wrap func(http.RoundTripper) http.RoundTripper) (fixture, *runnerServer) {
	t.Helper()
	api, run := overHTTP(wrap)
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
	})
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
	f, api := newServerOverHTTP(t, nil)
	eng, gate := newStreamEngine(t, f)
	ran := runInBackground(t, eng)
	taken := firstJob(t, f, func(j factory.Job) bool { return j.Holder != "" })
	auth := "Bearer " + runnerKey

	// When an announcement over the limit, a report with an unknown field and one that is not JSON come in
	huge := `{"holder":"local","places":1,"unavailable":{"claude":"` + strings.Repeat("x", 128<<10) + `"}}`
	tooLarge, _ := postRunner(t, api.url, "announce", auth, currentProtocol, huge)
	reports := "jobs/" + strconv.FormatInt(taken.ID, 10) + "/reports"
	unknown, _ := postRunner(t, api.url, reports, auth, currentProtocol,
		`{"holder":"local","number":1,"end":{"StartFailure":"x"},"surprise":true}`)
	broken, _ := postRunner(t, api.url, reports, auth, currentProtocol, `{"holder":"local","number":1,`)
	openGate(t, gate)

	// Then they answer 413, 400 and 400, and the run going on ends done
	if diff := cmp.Diff([]int{413, 400, 400}, []int{tooLarge, unknown, broken}); diff != "" {
		t.Errorf("statuses (-want +got):\n%s", diff)
	}
	if err := <-ran; err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if d := detailOf(t, f); d.Status != "done" {
		t.Errorf("status = %s, want done", d.Status)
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
	status, body := postRunner(t, server.URL, "jobs/take", "Bearer "+runnerKey, currentProtocol, `{"holder":"r1"}`)

	// Then it answers 204, no job
	if status != http.StatusNoContent || body != "" {
		t.Errorf("take = %d %q, want 204 without a body", status, body)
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
	// the answers of announcements, extensions and reports after sending them, sends them twice, and delays the rest
	clean, _ := newServerOverHTTP(t, nil)
	var faults unreliable
	faulty, _ := newServerOverHTTP(t, func(base http.RoundTripper) http.RoundTripper {
		faults.base = base
		return &faults
	})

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

	// Then the faulty run stored the same entries and ended as the clean one, after faults of each kind
	if wantStatus != "done" || gotStatus != wantStatus {
		t.Errorf("status %q over the faulty connection, %q over the clean one; want both done", gotStatus, wantStatus)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("entries (-clean +faulty):\n%s", diff)
	}
	if dropped, repeated := faults.dropped.Load(), faults.repeated.Load(); dropped == 0 || repeated == 0 {
		t.Errorf("%d calls dropped and %d repeated, want some of each", dropped, repeated)
	}
}

// unreliable sends announcements, extensions and reports in turn so that the answer is dropped after the call was
// served, the call is sent twice, or it is delayed; every other call is delayed. A take or an answer is never sent
// twice or lost: the engine gives a taken job or action to no one else.
type unreliable struct {
	base              http.RoundTripper
	calls             atomic.Int64
	dropped, repeated atomic.Int64
}

func (u *unreliable) RoundTrip(req *http.Request) (*http.Response, error) {
	path := req.URL.Path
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
