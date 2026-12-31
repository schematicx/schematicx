package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/gateway"
	"github.com/schematicx/schematicx/internal/runner"
)

func TestEngineStart_RefusesWithoutTheRunnerKeyVariableAndDoesNotListen(t *testing.T) {
	// Given an initialised home and no SCHEMATICX_RUNNER_KEY
	home, _, _, opts := runHome(t)
	opts.engineOnly = true
	t.Setenv(runnerKeyEnv, "")

	// When serving it as the engine alone
	var out, errOut bytes.Buffer
	listened := false
	// An engine that wrongly serves returns at this deadline instead of hanging the test.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	code := serveHome(ctx, opts, func(string) (net.Listener, error) {
		listened = true
		var lc net.ListenConfig
		return lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	}, &out, &errOut, slog.New(slog.NewTextHandler(io.Discard, nil)))

	// Then it returns 1 naming the variable, without listening
	if code != 1 || !strings.Contains(errOut.String(), runnerKeyEnv) {
		t.Errorf("serveHome on %s = %d, stderr %q; want 1 naming %s", filepath.Base(home), code, errOut.String(),
			runnerKeyEnv)
	}
	if listened {
		t.Error("serveHome listened, want it to refuse before listening")
	}
}

func TestRun_EngineStartRefusesWithoutTheRunnerKeyVariable(t *testing.T) {
	// Given an initialised home and no SCHEMATICX_RUNNER_KEY
	home, _, _, _ := runHome(t)
	t.Setenv(runnerKeyEnv, "")

	// When running schematicx engine start on it
	var out, errOut bytes.Buffer
	code := run([]string{"engine", "start", "--home", home}, strings.NewReader(""), &out, &errOut,
		slog.New(slog.NewTextHandler(io.Discard, nil)))

	// Then it exits 1 naming the variable and prints no address
	if code != 1 || !strings.Contains(errOut.String(), runnerKeyEnv) || out.Len() != 0 {
		t.Errorf("engine start = %d, stdout %q, stderr %q; want 1 naming %s", code, out.String(), errOut.String(),
			runnerKeyEnv)
	}
}

// waitRecovered waits until the engine at base serves the app, which it holds until its recovery at start has ended.
func waitRecovered(t *testing.T, base string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, base+"/", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
}

func announce(t *testing.T, base, key string) int {
	t.Helper()
	body, err := json.Marshal(runner.AnnounceBody{Holder: "visitor", Places: 1, Protocol: runner.ProtocolVersion})
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, base+runner.ProtocolPath+"announce",
		bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set(runner.ProtocolHeader, strconv.Itoa(runner.ProtocolVersion))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func TestEngineStart_AnswersTheRunnerAPIOnlyWithTheKeyFromTheVariable(t *testing.T) {
	// Given the engine alone serving a home with SCHEMATICX_RUNNER_KEY set
	home, _, _, opts := runHome(t)
	opts.engineOnly = true
	t.Setenv(runnerKeyEnv, "the-runners-key")
	base, stop := startWithOptions(t, opts)

	// When a runner announces with another key and with the variable's
	wrong := announce(t, base, "another-key")
	right := announce(t, base, "the-runners-key")
	waitRecovered(t, base)

	// Then the first answers 401, the second 204, and the engine printed its address
	if wrong != http.StatusUnauthorized || right != http.StatusNoContent {
		t.Errorf("announce on %s = %d with another key and %d with the variable's, want 401 and 204",
			filepath.Base(home), wrong, right)
	}
	if result := stop(); result.code != 0 || !strings.HasPrefix(result.stdout, "http://") {
		t.Errorf("stop = %d, stdout %q; want 0 and the address", result.code, result.stdout)
	}
}

func TestEngineStart_LeavesALabelledTicketsWorkForARunnerThatAnnounces(t *testing.T) {
	// Given the engine alone serving a home whose fake GitHub admits issue 7 as M-1, and M-1 admitted
	_, _, token, opts := runHome(t)
	opts.engineOnly = true
	t.Setenv(runnerKeyEnv, "the-runners-key")
	base, _ := startWithOptions(t, opts)
	cookie := signInCookie(t, base, token)
	for deadline := time.Now().Add(10 * time.Second); !strings.Contains(getWithCookie(t, base+"/api/work-items", cookie),
		`"id":"M-1"`); {
		if time.Now().After(deadline) {
			t.Fatal("M-1 was not admitted")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// When a runner with one place announces and takes a job or an action
	// A runner of the program's own would be "local" with max_working places, so it would get M-1's work before this one.
	jobs := &runner.Client{BaseURL: base, Key: "the-runners-key"}
	if err := jobs.Announce(t.Context(), "visitor", runner.Announcement{Places: 1}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	took := make(chan string, 1)
	tookM1 := func(ref string) bool {
		if ref != "M-1" {
			return false
		}
		select {
		case took <- ref:
		default:
		}
		return true
	}
	go func() {
		for ctx.Err() == nil {
			if _, req, ok, err := jobs.TakeJob(ctx, "visitor"); ok && err == nil && tookM1(req.Ref) {
				return
			}
		}
	}()
	go func() {
		for ctx.Err() == nil {
			id, req, ok, err := jobs.TakeAction(ctx, "visitor")
			if !ok || err != nil {
				continue
			}
			if tookM1(req.Ref) {
				return
			}
			// The engine starts no run while its clean-up of the temporary folders is unanswered.
			_ = jobs.AnswerAction(ctx, "visitor", id, runner.ActionAnswer{})
		}
	}()

	// Then it is given M-1's work
	select {
	case <-took:
	case <-ctx.Done():
		t.Error("the announced runner was given none of M-1's work, want it to be")
	}
}

func gitInfoRefs(t *testing.T, base string) int {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet,
		base+gateway.GitPrefix+"acme/widgets.git/info/refs?service=git-upload-pack", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func TestEngineStart_RefusesAGitFetchWithoutARunsKeyOnItsAddress(t *testing.T) {
	// Given the engine alone serving a home on acme/widgets
	_, _, _, opts := runHome(t)
	opts.engineOnly = true
	t.Setenv(runnerKeyEnv, "the-runners-key")
	base, _ := startWithOptions(t, opts)

	// When git asks for acme/widgets' refs at the engine's address without a key
	status := gitInfoRefs(t, base)

	// Then the gateway refuses it with 403
	if status != http.StatusForbidden {
		t.Errorf("GET %sacme/widgets.git/info/refs = %d, want the gateway's 403", gateway.GitPrefix, status)
	}
}

func TestStart_RefusesAGitFetchWithoutARunsKeyOnItsAddress(t *testing.T) {
	// Given start serving a home on acme/widgets
	_, _, _, opts := runHome(t)
	base, _ := startWithOptions(t, opts)

	// When git asks for acme/widgets' refs at its address without a key
	status := gitInfoRefs(t, base)

	// Then the gateway refuses it with 403
	if status != http.StatusForbidden {
		t.Errorf("GET %sacme/widgets.git/info/refs = %d, want the gateway's 403", gateway.GitPrefix, status)
	}
}
