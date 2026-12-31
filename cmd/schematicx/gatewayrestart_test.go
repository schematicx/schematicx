package main

import (
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/engine/fakeclaude"
)

func TestEngineRestart_TheGatewayStartedOnceGoesOnAndTheTicketEndsMergedWithEachPostOnce(t *testing.T) {
	// Given the engine alone in a process of its own, a gateway started once beside it that may merge acme/widgets, and a
	// separate runner, on a home whose minimal factory builds issue 7 as M-1, opens its PR at build and merges it at
	// merge, and a claude that commits and opens the PR at build, and at merge merges once the engine has started again
	records := t.TempDir()
	began, restarted := filepath.Join(records, "began"), filepath.Join(records, "restarted")
	clone := gitClone(t)
	home := t.TempDir()
	token := tokenLine.FindString(mustInit(t, "--home", home, "--repo", clone, "--github", "acme/widgets", "--yes"))
	var stations string
	rewriteConfig(t, home, func(c *config.Config) {
		stations = filepath.Join(c.Definition, "factories", "minimal", "stations")
	})
	if err := os.Remove(filepath.Join(stations, "answer.md")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, stations, "build.md", "---\nstarts_on: { label: ready }\ntools: [Bash, open_pr]\nnext: merge\n---\n"+
		"Build the widget and open its pull request.\n")
	writeFile(t, stations, "merge.md", "---\ntools: [merge_pr]\nnext: { to: end, requires: {} }\n---\n"+
		"Merge the pull request.\n")
	fakeGitHub := &mergingGitHub{origin: cloneOrigin(config.Repo{Path: clone})}
	gitHubServer := httptest.NewServer(fakeGitHub)
	t.Cleanup(gitHubServer.Close)
	stream, err := filepath.Abs(filepath.Join("..", "..", "internal", "engine", "testdata", "success.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	fakeClaudeOnPath(t, fakeclaude.Header(t)+`case "$prompt" in
*"Build the widget and open its pull request."*)
  echo widget > widget.txt && git add widget.txt &&
    git -c user.name=test -c user.email=test commit --quiet -m "Add a widget" || exit 7
  tool open_pr '{}' ;;
*)
  touch '`+began+`'
  while [ ! -e '`+restarted+`' ]; do sleep 0.01; done
  tool merge_pr '{}' ;;
esac
finish_ok; cat '`+stream+"'")
	engine := childEngine{Home: home, Listen: freeAddress(t)}
	gw := startGatewayOn(t, gatewayFolder(t, "http://"+engine.Listen, "may_merge: [acme/widgets]\n"),
		gitHubServer.URL, map[string]string{"acme/widgets": fakeGitHub.origin})
	base, stopEngine := startChildEngine(t, engine)
	runnerDir := t.TempDir()
	placeClone(t, fakeGitHub.origin, runnerDir)
	runnerOpts, ok := parseRunnerStart([]string{"--dir", runnerDir, "--gateway", gw, "--name", "laptop"}, io.Discard)
	if !ok {
		t.Fatal("runner start's flags did not parse")
	}
	runnerCtx, stopRunner := context.WithCancel(t.Context())
	runnerDone := make(chan struct{})
	go func() {
		defer close(runnerDone)
		serveRunner(runnerCtx, nil, runnerOpts, io.Discard, slog.New(slog.NewTextHandler(io.Discard, nil)))
	}()
	t.Cleanup(func() {
		stopRunner()
		<-runnerDone
	})
	waitForFile(t, began)

	// When the engine's process stops with SIGTERM during merge's run and starts again on the same home and address,
	// with the gateway left as it is, and M-1 runs until it ends
	stopEngine()
	engine.Listen = strings.TrimPrefix(base, "http://")
	base, _ = startChildEngine(t, engine)
	if err := os.WriteFile(restarted, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	cookie := signInCookie(t, base, token)
	detail := waitDetail(t, base, cookie, "an end", func(d detailWire) bool {
		return d.Status == "done" || d.Status == "failed"
	})

	// Then M-1 ends done, and GitHub got PR #5 opened once and merged once, and only requests it knows
	if detail.Status != "done" {
		t.Errorf("M-1 = %+v, want done", detail)
	}
	merges, unknown := fakeGitHub.recorded()
	if opened := fakeGitHub.openedPulls(); opened != 1 || len(merges) != 1 {
		t.Errorf("PR #5 opened %d times and merged %d times (%v), want once each", opened, len(merges), merges)
	}
	if len(unknown) != 0 {
		t.Errorf("GitHub got requests it does not know: %v", unknown)
	}
}
