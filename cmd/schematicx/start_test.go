package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

type startResult struct {
	code           int
	stdout, stderr string
}

// startOnFreePort runs start's server for home on a listener at 127.0.0.1:0 and returns its base URL, a function that
// cancels it and waits for it to return, and that result.
func startOnFreePort(t *testing.T, home string) (string, func() startResult) {
	t.Helper()
	var lc net.ListenConfig
	listener, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	var out, errOut bytes.Buffer
	done := make(chan int, 1)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	go func() {
		done <- serveHome(ctx, startOptions{home: home}, func(string) (net.Listener, error) { return listener, nil },
			&out, &errOut, logger)
	}()
	stop := sync.OnceValue(func() startResult {
		cancel()
		code := <-done
		_ = listener.Close()
		return startResult{code: code, stdout: out.String(), stderr: errOut.String()}
	})
	t.Cleanup(func() { stop() })
	return "http://" + listener.Addr().String(), stop
}

func httpGet(t *testing.T, url string) (int, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read GET %s: %v", url, err)
	}
	return resp.StatusCode, string(body)
}

var indexAsset = regexp.MustCompile(`(?:src|href)="(/assets/[^"]+)"`)

func TestStart_ServesTheClientFromAFreshInitHome(t *testing.T) {
	// Given a home that init has just set up
	home := t.TempDir()
	mustInit(t, "--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes")

	// When starting and getting / and an asset the index references
	base, _ := startOnFreePort(t, home)
	indexCode, index := httpGet(t, base+"/")
	asset := indexAsset.FindStringSubmatch(index)

	// Then both answer 200 and the index is the client's index.html
	if indexCode != http.StatusOK || !strings.Contains(index, "<title>Schematicx</title>") {
		t.Fatalf("GET / = %d %q, want 200 with the client's index.html", indexCode, index)
	}
	if asset == nil {
		t.Fatalf("index %q references no asset", index)
	}
	if code, _ := httpGet(t, base+asset[1]); code != http.StatusOK {
		t.Errorf("GET %s = %d, want 200", asset[1], code)
	}
}

func TestStart_PrintsOnlyTheAddressAndNeverTheToken(t *testing.T) {
	// Given a home that init has just set up, printing the access token
	home := t.TempDir()
	initOut := mustInit(t, "--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes")
	token := tokenLine.FindString(initOut)
	if token == "" {
		t.Fatalf("init stdout %q holds no token line", initOut)
	}

	// When starting, serving one request and stopping
	base, stop := startOnFreePort(t, home)
	httpGet(t, base+"/")
	result := stop()

	// Then it exits 0, stdout is exactly the address line, and neither stream holds the token
	if result.code != 0 {
		t.Errorf("start = %d, stderr %q; want 0", result.code, result.stderr)
	}
	if want := base + "/\n"; result.stdout != want {
		t.Errorf("stdout = %q, want %q", result.stdout, want)
	}
	if strings.Contains(result.stdout, token) || strings.Contains(result.stderr, token) {
		t.Errorf("start printed the access token")
	}
}

func TestStart_AnswersTheAPIWith401(t *testing.T) {
	// Given a started server on a fresh init home
	home := t.TempDir()
	mustInit(t, "--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes")
	base, _ := startOnFreePort(t, home)

	// When getting the session
	code, _ := httpGet(t, base+"/api/session")

	// Then it answers 401
	if code != http.StatusUnauthorized {
		t.Errorf("GET /api/session = %d, want 401", code)
	}
}

func TestStart_FailsNamingInitWhenTheHomeHasNoConfig(t *testing.T) {
	// Given a home with no config.yaml
	home := t.TempDir()

	// When running start
	code, stdout, stderr := runCommand("start", "--home", home)

	// Then it exits 1 naming schematicx init, without serving or creating the database
	if code != 1 {
		t.Errorf("start = %d, want 1", code)
	}
	if !strings.Contains(stderr, "schematicx init") {
		t.Errorf("stderr %q does not name schematicx init", stderr)
	}
	if stdout != "" {
		t.Errorf("stdout = %q, want no address", stdout)
	}
	if _, err := os.Stat(filepath.Join(home, "schematicx.db")); err == nil {
		t.Errorf("start created the database in a home without config")
	}
}
