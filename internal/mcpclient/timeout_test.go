package mcpclient_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/mcpclient"
)

const (
	shortLimit = 300 * time.Millisecond
	// margin is how much later than its time limit a failure may come, generous for the race detector.
	margin = 2 * time.Second
	// stderrWaitMargin is below the two seconds a failed write waits for a program's stop reason.
	stderrWaitMargin = time.Second
)

// hangingServers are servers, by program and by URL, that never answer a tools/call.
func hangingServers(t *testing.T) map[string]mcpclient.Server {
	t.Helper()
	program, _ := modeServer(t, "hanging", modeHang, "echo")
	remote := startHTTPServer(t, &httpServer{hang: true}, "echo")
	remote.Name = "hanging"
	return map[string]mcpclient.Server{"Program": program, "URL": remote}
}

func echo(t *testing.T, client *mcpclient.Client, server, text string) (string, error) {
	t.Helper()
	args, err := json.Marshal(map[string]string{"text": text})
	if err != nil {
		t.Fatal(err)
	}
	result, err := client.Call(t.Context(), server, "echo", args)
	if err != nil {
		return "", err
	}
	return texts(t, result)[0].Text, nil
}

func TestCall_AServerThatNeverAnswersFailsNamingItAndTheToolWithinTheLimit(t *testing.T) {
	for name, hanging := range hangingServers(t) {
		t.Run(name, func(t *testing.T) {
			// Given a server that never answers a call, with a short call limit
			hanging.CallTimeout = shortLimit
			client := connect(t, discard(), hanging)

			// When calling echo on it
			start := time.Now()
			_, err := echo(t, client, "hanging", "x")
			elapsed := time.Since(start)

			// Then the call fails within the limit and a margin, naming the server and tool, as a deadline error
			if err == nil {
				t.Fatal("call succeeded, want an error")
			}
			if elapsed > shortLimit+margin {
				t.Errorf("the call failed after %v, want at most %v", elapsed, shortLimit+margin)
			}
			if !strings.Contains(err.Error(), `"hanging"`) || !strings.Contains(err.Error(), `"echo"`) {
				t.Errorf("error = %v, want one naming server hanging and tool echo", err)
			}
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("error = %v, want one that is context.DeadlineExceeded", err)
			}
		})
	}
}

func TestCall_AnotherServerAnswersRightAfterOneTimedOut(t *testing.T) {
	for name, hanging := range hangingServers(t) {
		t.Run(name, func(t *testing.T) {
			// Given a server that never answers a call and another that does, in one client
			hanging.CallTimeout = shortLimit
			other, _ := modeServer(t, "other", "normal", "echo")
			client := connect(t, discard(), hanging, other)

			// When a call to the hanging server times out, and then echo is called on the other
			if _, err := echo(t, client, "hanging", "x"); err == nil {
				t.Fatal("call on the hanging server succeeded, want an error")
			}
			got, err := echo(t, client, "other", "hello")
			// Then the other server answers
			if err != nil {
				t.Fatalf("call on the other server: %v", err)
			}
			if got != "hello" {
				t.Errorf("echo = %q, want hello", got)
			}
		})
	}
}

func TestCall_AProgramThatTimedOutIsEndedAndLaterCallsSayItStopped(t *testing.T) {
	// Given a program that never answers a call, whose first call timed out
	hanging, _ := modeServer(t, "hanging", modeHang, "echo")
	hanging.CallTimeout = shortLimit
	client := connect(t, discard(), hanging)
	if _, err := echo(t, client, "hanging", "x"); err == nil {
		t.Fatal("first call succeeded, want an error")
	}

	// When calling it again
	_, err := echo(t, client, "hanging", "y")

	// Then the call fails at once saying the server stopped
	if !errors.Is(err, mcpclient.ErrServerStopped) {
		t.Errorf("error = %v, want one that is ErrServerStopped", err)
	}
}

func TestCall_AProgramThatExitsDuringACallFailsSayingItStopped(t *testing.T) {
	// Given a program that exits when it is called
	exiting, _ := modeServer(t, "exiting", modeExit, "echo")
	client := connect(t, discard(), exiting)

	// When calling echo on it, and once more
	_, first := echo(t, client, "exiting", "x")
	_, second := echo(t, client, "exiting", "y")

	// Then both calls fail naming the server and tool and saying it stopped
	for _, err := range []error{first, second} {
		if !errors.Is(err, mcpclient.ErrServerStopped) {
			t.Errorf("error = %v, want one that is ErrServerStopped", err)
		}
		if err == nil || !strings.Contains(err.Error(), `"exiting"`) || !strings.Contains(err.Error(), `"echo"`) {
			t.Errorf("error = %v, want one naming server exiting and tool echo", err)
		}
	}
}

func TestCall_AProgramThatStopsReadingFailsWithinTheLimitForArgumentsLargerThanAPipe(t *testing.T) {
	// Given a program that stops reading its input before a call, with a short call limit
	deaf, _ := modeServer(t, "deaf", modeDeaf, "echo")
	deaf.CallTimeout = shortLimit
	client := connect(t, discard(), deaf)

	// When calling echo on it with a text larger than a pipe holds
	calls := make(chan error, 1)
	go func() {
		_, err := echo(t, client, "deaf", strings.Repeat("x", 1024*1024))
		calls <- err
	}()

	// Then the call fails as a deadline error within the limit and a margin
	select {
	case err := <-calls:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("error = %v, want one that is context.DeadlineExceeded", err)
		}
	case <-time.After(shortLimit + margin):
		t.Fatalf("the call did not fail within %v", shortLimit+margin)
	}
}

func TestCall_AProgramThatClosedItsInputButKeepsItsOutputOpenFailsAsADeadlineWithinTheLimit(t *testing.T) {
	// Given a program that closes its stdin before a call and keeps its stdout open, with a short call limit
	closing, _ := modeServer(t, "closing", modeClosesStdin, "echo")
	closing.CallTimeout = shortLimit
	client := connect(t, discard(), closing)

	// When calling echo on it
	start := time.Now()
	_, err := echo(t, client, "closing", "x")
	elapsed := time.Since(start)

	// Then the call fails as a deadline error within the limit and a small margin
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error = %v, want one that is context.DeadlineExceeded", err)
	}
	if elapsed > shortLimit+stderrWaitMargin {
		t.Errorf("the call failed after %v, want at most %v", elapsed, shortLimit+stderrWaitMargin)
	}
}

func TestCall_ALateAnswerToACancelledCallIsNotTakenAsTheNextCallsAnswer(t *testing.T) {
	// Given a program that answers calls only after a delay, and a call to it the caller gave up on before its answer
	slow, _ := modeServer(t, "slow", modeSlow, "echo")
	client := connect(t, discard(), slow)
	ctx, cancel := context.WithTimeout(t.Context(), slowDelay/5)
	_, err := client.Call(ctx, "slow", "echo", json.RawMessage(`{"text":"first"}`))
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("first call error = %v, want a deadline error", err)
	}

	// When calling it again
	got, err := echo(t, client, "slow", "second")
	// Then the second call answers with its own text, not the first's
	if err != nil {
		t.Fatalf("second call: %v", err)
	}
	if got != "second" {
		t.Errorf("echo = %q, want second", got)
	}
}

func TestCall_ACallUnderItsLimitGetsTheAnswerOfASlowServer(t *testing.T) {
	// Given a program that answers calls after a delay below the call limit
	slow, _ := modeServer(t, "slow", modeSlow, "echo")
	slow.CallTimeout = slowDelay + margin
	client := connect(t, discard(), slow)

	// When calling echo on it twice
	first, err1 := echo(t, client, "slow", "first")
	second, err2 := echo(t, client, "slow", "second")

	// Then each call gets its own answer
	if err1 != nil || err2 != nil {
		t.Fatalf("calls: %v, %v", err1, err2)
	}
	if diff := cmp.Diff([]string{"first", "second"}, []string{first, second}); diff != "" {
		t.Errorf("answers (-want +got):\n%s", diff)
	}
}

func TestConnect_AURLWithNothingListeningGivesAnErrorNamingTheServer(t *testing.T) {
	// Given a server reached by a URL where nothing listens
	ts := httptest.NewServer(http.NotFoundHandler())
	addr := ts.Listener.Addr().String()
	ts.Close()
	server := mcpclient.Server{Name: "unreachable", Tools: []string{"*"}, URL: "http://" + addr + "/mcp"}

	// When connecting to it
	client, err := mcpclient.Connect(t.Context(), discard(), []mcpclient.Server{server})

	// Then connecting fails naming the server
	if err == nil {
		_ = client.Close()
		t.Fatal("connect succeeded, want an error")
	}
	if !strings.Contains(err.Error(), `"unreachable"`) {
		t.Errorf("error = %v, want one naming server unreachable", err)
	}
}

func TestConnect_AProgramThatNeverAnswersFailsWithinTheConnectLimit(t *testing.T) {
	// Given a program that never answers anything: a shell reading its input forever
	server := mcpclient.Server{Name: "silent", Tools: []string{"*"}, Command: []string{"sh", "-c", "cat >/dev/null"}}
	server.ConnectTimeout = shortLimit

	// When connecting to it
	start := time.Now()
	client, err := mcpclient.Connect(t.Context(), discard(), []mcpclient.Server{server})
	elapsed := time.Since(start)

	// Then connecting fails within the limit and a margin, naming the server
	if err == nil {
		_ = client.Close()
		t.Fatal("connect succeeded, want an error")
	}
	if elapsed > shortLimit+margin {
		t.Errorf("connect failed after %v, want at most %v", elapsed, shortLimit+margin)
	}
	if !strings.Contains(err.Error(), `"silent"`) || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error = %v, want a deadline error naming server silent", err)
	}
}

// envMarker is the value of leakVar in the tests that look for it: lines of a value that spans them, such as a key.
const envMarker = "env-m4rker-first\r\nenv-m4rker-second"

// markers are the parts of envMarker and testToken that no error or log line may hold.
var markers = []string{"env-m4rker-first", "env-m4rker-second", testToken}

// errorTree is err and every error under it, through Unwrap() error and Unwrap() []error.
func errorTree(err error) []error {
	if err == nil {
		return nil
	}
	tree := []error{err}
	switch e := err.(type) { //nolint:errorlint // walks the tree itself, as errors.Is and errors.As do
	case interface{ Unwrap() error }:
		tree = append(tree, errorTree(e.Unwrap())...)
	case interface{ Unwrap() []error }:
		for _, child := range e.Unwrap() {
			tree = append(tree, errorTree(child)...)
		}
	}
	return tree
}

// checkNoMarker fails t when the message of err or of any error under it, or the log, has a marker in any case.
func checkNoMarker(t *testing.T, err error, logged string) {
	t.Helper()
	for _, marker := range markers {
		marker = strings.ToLower(marker)
		for _, e := range errorTree(err) {
			if strings.Contains(strings.ToLower(e.Error()), marker) {
				t.Errorf("error %q in the tree of %v has the marker %q", e.Error(), err, marker)
			}
		}
		if strings.Contains(strings.ToLower(logged), marker) {
			t.Errorf("log = %q, has the marker %q", logged, marker)
		}
	}
}

func TestFailures_NeitherAnErrorNorTheLogHasAnAllowedVariableOrTheToken(t *testing.T) {
	// Given an allowed variable spanning lines and a token, servers that fail or echo them, and a logger to a buffer
	t.Setenv(leakVar, envMarker)
	var logged lockedBuffer
	log := slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug}))
	hanging, _ := modeServer(t, "hanging", modeHang, "echo")
	exiting, _ := modeServer(t, "exiting", modeExit, "echo")
	leaking, _ := modeServer(t, "leaking", modeLeak, "echo")
	remote := startHTTPServer(t, &httpServer{hang: true}, "echo")
	leakingRemote := startHTTPServer(t, &httpServer{leak: true}, "echo")
	leakingRemote.Name = "leaking-remote"
	for _, s := range []*mcpclient.Server{&hanging, &exiting, &leaking, &remote, &leakingRemote} {
		s.Env = []string{leakVar}
		s.CallTimeout = shortLimit
	}
	remote.Env, leakingRemote.Env = nil, nil
	client := connect(t, log, hanging, exiting, leaking, remote, leakingRemote)
	ts := httptest.NewServer(http.NotFoundHandler())
	addr := ts.Listener.Addr().String()
	ts.Close()
	unreachable := mcpclient.Server{Name: "unreachable", Tools: []string{"*"}, URL: "http://" + addr, TokenEnv: testTokenEnv}

	// When each of them fails, and the client is closed
	var errs []error
	for _, server := range []string{"hanging", "hanging", "exiting", "exiting", "leaking", "remote", "leaking-remote"} {
		_, err := echo(t, client, server, "x")
		errs = append(errs, err)
	}
	_, err := mcpclient.Connect(t.Context(), log, []mcpclient.Server{unreachable})
	errs = append(errs, err)
	if err := client.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// Then every one failed, and no error in any tree nor the log has a marker
	for i, err := range errs {
		if err == nil {
			t.Errorf("failure %d: no error", i)
			continue
		}
		checkNoMarker(t, err, logged.String())
	}
}

func TestCall_AJSONRPCErrorGivesItsCodeInTheErrorAndItsMessageAsTheDetail(t *testing.T) {
	// Given a program that answers a call with a JSON-RPC error whose message holds an allowed variable
	t.Setenv(leakVar, envMarker)
	leaking, _ := modeServer(t, "leaking", modeLeak, "echo")
	leaking.Env = []string{leakVar}
	client := connect(t, discard(), leaking)

	// When calling echo on it
	_, err := echo(t, client, "leaking", "x")

	// Then the error has the code, and its detail the server's message
	var serverErr *mcpclient.ServerError
	if !errors.As(err, &serverErr) {
		t.Fatalf("error = %v, want a ServerError", err)
	}
	if !strings.Contains(err.Error(), "-32000") {
		t.Errorf("error = %v, want one with the code -32000", err)
	}
	if want := "bad credentials " + envMarker; serverErr.Code != -32000 || serverErr.Detail != want {
		t.Errorf("code, detail = %d, %q, want -32000, %q", serverErr.Code, serverErr.Detail, want)
	}
}

func TestCall_AProgramThatExitsGivesItsLastStderrLineAsTheDetail(t *testing.T) {
	// Given a program that writes a line to stderr and exits when it is called
	exiting, _ := modeServer(t, "exiting", modeExit, "echo")
	client := connect(t, discard(), exiting)

	// When calling echo on it
	_, err := echo(t, client, "exiting", "x")

	// Then the error's detail ends with the stderr line, which its message does not have
	var serverErr *mcpclient.ServerError
	if !errors.As(err, &serverErr) {
		t.Fatalf("error = %v, want a ServerError", err)
	}
	if !strings.HasSuffix(serverErr.Detail, exitLine) {
		t.Errorf("detail = %q, want one ending with %q", serverErr.Detail, exitLine)
	}
	if strings.Contains(err.Error(), exitLine) {
		t.Errorf("error = %v, has the stderr line", err)
	}
}

func TestCall_PassesOnAToolResultMarkedAsAnErrorWithAllItsFields(t *testing.T) {
	// Given a program whose tool answers with an error result that has structured content and _meta
	failing, _ := modeServer(t, "failing", modeToolError, "echo")
	client := connect(t, discard(), failing)

	// When calling the tool
	result, err := client.Call(t.Context(), "failing", "echo", json.RawMessage(`{"text":"x"}`))
	if err != nil {
		t.Fatalf("call: %v", err)
	}

	// Then the result holds every field the server sent, unchanged
	got, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var gotFields, wantFields map[string]any
	if err := json.Unmarshal(got, &gotFields); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if err := json.Unmarshal([]byte(toolErrorResult), &wantFields); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if diff := cmp.Diff(wantFields, gotFields); diff != "" {
		t.Errorf("result (-want +got):\n%s", diff)
	}
}

func TestCall_AProgramThatExitsAfterALongStderrLineKeepsItsEndAsTheDetail(t *testing.T) {
	for _, tt := range []struct {
		name   string
		length int
	}{
		{"FillingTheDetail", 4*1024 - 1},
		{"LongerThanTheDetail", 8 * 1024},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// Given a program that writes one long stderr line ending in exitLine and exits when it is called
			var logged lockedBuffer
			exiting, _ := modeServer(t, "exiting", modeExitLong+strconv.Itoa(tt.length), "echo")
			client := connect(t, slog.New(slog.NewTextHandler(&logged, nil)), exiting)

			// When calling echo on it
			_, err := echo(t, client, "exiting", "x")

			// Then the error's detail ends with exitLine, which neither its message nor the log has
			var serverErr *mcpclient.ServerError
			if !errors.As(err, &serverErr) {
				t.Fatalf("error = %v, want a ServerError", err)
			}
			if !strings.HasSuffix(serverErr.Detail, exitLine) {
				t.Errorf("detail ends with %q, want %q", tail(serverErr.Detail), exitLine)
			}
			if strings.Contains(err.Error(), exitLine) || strings.Contains(logged.String(), exitLine) {
				t.Errorf("error = %v, log = %q, one has the stderr line", err, logged.String())
			}
		})
	}
}

func TestCall_HidesTheRestOfAValueThatTheCutOfAStoppedProgramsStderrFallsInside(t *testing.T) {
	// Given a program that, when called, writes a stderr line so long that only the second half of a variable's value
	// is in its kept end, and exits
	t.Setenv(leakVar, envMarker)
	exiting, _ := modeServer(t, "exiting", modeExitLeakLong, "echo")
	exiting.Env = []string{leakVar}
	client := connect(t, discard(), exiting)

	// When calling echo on it and hiding the value in the error's detail
	_, err := echo(t, client, "exiting", "x")
	serverErr, ok := errors.AsType[*mcpclient.ServerError](err)
	if !ok {
		t.Fatalf("error = %v, want a ServerError", err)
	}
	detail := serverErr.HiddenDetail(envMarker)

	// Then the cut part of the value is hidden
	if want := mcpclient.Hidden + strings.Repeat("z", exitLeakFiller(envMarker)) + exitLine; detail != want {
		t.Errorf("detail starts with %q, want %q", detail[:20], want[:20])
	}
}

func TestCall_ConcurrentCallsToAProgramThatStopsEachGiveItsStderrAsTheDetail(t *testing.T) {
	// Given a program that writes a line to stderr and exits when it is called
	exiting, _ := modeServer(t, "exiting", modeExit, "echo")
	client := connect(t, discard(), exiting)

	// When calling echo on it twice at once
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() { _, errs[i] = client.Call(t.Context(), "exiting", "echo", json.RawMessage(`{"text":"x"}`)) })
	}
	wg.Wait()

	// Then each call's error has the stderr line as the end of its detail
	for i, err := range errs {
		serverErr, ok := errors.AsType[*mcpclient.ServerError](err)
		if !ok {
			t.Errorf("call %d error = %v, want a ServerError", i, err)
			continue
		}
		if !strings.HasSuffix(serverErr.Detail, exitLine) {
			t.Errorf("call %d detail = %q, want one ending with %q", i, serverErr.Detail, exitLine)
		}
	}
}

func tail(s string) string {
	return s[max(0, len(s)-40):]
}

func TestConnect_NeitherTheErrorNorTheLogHasASecretInTheServersAnswerToInitialize(t *testing.T) {
	leakingVersion, _ := modeServer(t, "leaking", modeLeakVersion, "echo")
	leakingVersion.Env = []string{leakVar}
	for _, tt := range []struct {
		name   string
		server func(t *testing.T) mcpclient.Server
	}{
		{"ProgramVersion", func(*testing.T) mcpclient.Server { return leakingVersion }},
		{"RemoteVersion", func(t *testing.T) mcpclient.Server {
			return startHTTPServer(t, &httpServer{version: testToken}, "echo")
		}},
		{"RemoteReasonPhrase", func(t *testing.T) mcpclient.Server {
			return startHTTPServer(t, &httpServer{reason: "bad " + testToken}, "echo")
		}},
		{"RemoteContentType", func(t *testing.T) mcpclient.Server {
			return startHTTPServer(t, &httpServer{contentType: "text/" + testToken}, "echo")
		}},
		{"RemoteMalformedRedirect", func(t *testing.T) mcpclient.Server {
			return startHTTPServer(t, &httpServer{redirect: "/" + testToken + "%zz"}, "echo")
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// Given a server that puts a variable's value or the token into its answer to initialize, and a logger to a buffer
			t.Setenv(leakVar, envMarker)
			var logged lockedBuffer
			log := slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug}))

			// When connecting to it
			client, err := mcpclient.Connect(t.Context(), log, []mcpclient.Server{tt.server(t)})

			// Then connecting fails, and no error in its tree nor the log has a marker in any case
			if err == nil {
				_ = client.Close()
				t.Fatal("connect succeeded, want an error")
			}
			checkNoMarker(t, err, logged.String())
		})
	}
}

func TestCall_TheLogHasNoSecretAsTheMethodOfARequestOfTheServerItCouldNotAnswer(t *testing.T) {
	for _, tt := range []struct {
		name   string
		server func(t *testing.T) mcpclient.Server
	}{
		{"Program", func(t *testing.T) mcpclient.Server {
			s, _ := modeServer(t, "leaking", modeLeakMethod, "echo")
			s.Env = []string{leakVar}
			return s
		}},
		{"Remote", func(t *testing.T) mcpclient.Server {
			return startHTTPServer(t, &httpServer{request: testToken}, "echo")
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// Given a server that, during a call, sends a request named after a variable's value or the token, whose
			// answer fails
			t.Setenv(leakVar, envMarker)
			var logged lockedBuffer
			log := slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug}))
			server := tt.server(t)
			client := connect(t, log, server)

			// When calling echo, and the failed answer is logged
			_, _ = echo(t, client, server.Name, "x")
			deadline := time.Now().Add(margin)
			for !strings.Contains(logged.String(), "level=WARN") && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
			}

			// Then the failed answer is logged, and the log has no marker
			if !strings.Contains(logged.String(), "level=WARN") {
				t.Errorf("log = %q, want a warning about the failed answer", logged.String())
			}
			checkNoMarker(t, nil, logged.String())
		})
	}
}
