package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/sqlite/sqlitetest"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/definition"
	agentrun "github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/engine/fakeclaude"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/factoryedit"
	"github.com/schematicx/schematicx/internal/gateway"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/httpapi"
	"github.com/schematicx/schematicx/internal/ticket"
	"github.com/schematicx/schematicx/internal/workitem"
)

// readyIssue is issue 9 of every polled repository, labelled into the full factory's triage by factory-bot.
type readyIssue struct{}

func (readyIssue) Started(_ context.Context, repo, signal string) ([]factory.Ticket, error) {
	if signal != "factory:full" {
		return nil, nil
	}
	tk := *github.Ticket(repo, github.Issue{
		Number: 9, Title: "Probe it", State: "open", Author: "octo",
		CreatedAt: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC),
	}, factory.ToDo)
	tk.Labels = []string{"factory:full", "factory:ready"}
	return []factory.Ticket{tk}, nil
}

func (readyIssue) Read(context.Context, string) (factory.Ticket, error) {
	return factory.Ticket{}, ticket.ErrUnsupported
}

func (readyIssue) StartedBy(context.Context, string) (map[string]string, error) {
	return map[string]string{"factory:full": "factory-bot", "factory:ready": "factory-bot"}, nil
}

func (readyIssue) SetState(context.Context, string, ticket.StateChange) error {
	return ticket.ErrUnsupported
}

// savingServer serves the real router over a copy of examples/full, held by one holder that a poller shares, and
// answers the server, the folder, the poller and a signed-in session cookie.
func savingServer(t *testing.T) (*httptest.Server, string, *workitem.Poller, *http.Cookie) {
	t.Helper()
	parent := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(parent))
	dir := filepath.Join(parent, "definition")
	if err := os.CopyFS(dir, os.DirFS(filepath.Join("..", "..", "examples", "full"))); err != nil {
		t.Fatalf("copy examples/full: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	repos := []string{"acme/widgets"}
	def, err := definition.NewHolder(dir, repos, nil, nil, nil, nil, logger)
	if err != nil {
		t.Fatalf("NewHolder: %v", err)
	}
	s := sqlitetest.Open(t)
	const token = "save-test-token"
	sum := sha256.Sum256([]byte(token))
	if err := s.SetAccessTokenHash(t.Context(), hex.EncodeToString(sum[:]), time.Now()); err != nil {
		t.Fatal(err)
	}
	poller := &workitem.Poller{
		Tracker: readyIssue{}, Trust: github.NewTrust("factory-bot", nil), Store: s, Definition: def, Repos: repos,
		Logger: logger, Now: time.Now,
	}
	server := httptest.NewUnstartedServer(nil)
	listen := server.Listener.Addr().String()
	events := &agentrun.Events{}
	engine := &agentrun.Engine{Store: s, Definition: def, Logger: logger, Now: time.Now, Events: events, Listen: listen}
	workItems := workItemsSettings(config.Config{Definition: dir, Repos: []config.Repo{{GitHub: repos[0]}}}, def)
	workItems.Editor = factoryedit.New(dir, repos, nil, nil, nil, nil, t.TempDir(), nil)
	server.Config.Handler = httpapi.New(logger, s, events, listen, 90, time.Now, workItems, engine, engine, engine)
	server.Start()
	t.Cleanup(server.Close)
	return server, dir, poller, signInCookie(t, server.URL, token)
}

func authed(t *testing.T, method, url string, body io.Reader, cookie *http.Cookie) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, url, body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(cookie)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, strings.TrimSpace(string(data))
}

type stationsWire struct {
	Stations []struct {
		Name string `json:"name"`
		Path string `json:"path"`
		Raw  string `json:"raw"`
	} `json:"stations"`
	SaveBy string `json:"saveBy"`
}

func getStationNames(t *testing.T, base string, cookie *http.Cookie) (stationsWire, []string) {
	t.Helper()
	code, body := authed(t, http.MethodGet, base+"/api/factories/full/stations", nil, cookie)
	var got stationsWire
	if err := json.Unmarshal([]byte(body), &got); code != http.StatusOK || err != nil {
		t.Fatalf("GET stations = %d %s: %v", code, body, err)
	}
	names := []string{}
	for _, st := range got.Stations {
		names = append(names, st.Name)
	}
	return got, names
}

type edgeWire struct {
	From    string `json:"from"`
	To      string `json:"to"`
	Outcome string `json:"outcome"`
}

type routeWire struct {
	Edges     []edgeWire `json:"edges"`
	WorkItems []struct {
		Station string `json:"station"`
	} `json:"workItems"`
}

func TestSaveEdit_WritesTheFolderAndTheRunningEngineTakesTheNewRoute(t *testing.T) {
	// Given a server over a copy of the full example, read through the editor's station files
	server, dir, poller, cookie := savingServer(t)
	stations, _ := getStationNames(t, server.URL, cookie)
	review := ""
	for _, st := range stations.Stations {
		if st.Name == "review" {
			review = strings.Replace(st.Raw, "pass: merge", "pass: probe", 1)
		}
	}

	// When saving an edit that sends review's pass to a new station probe, then polling once
	edit, err := json.Marshal(map[string]any{"changes": []map[string]string{
		{"path": "factories/full/stations/review.md", "content": review},
		{"path": "factories/full/stations/probe.md", "content": "---\ntools: [read_pr]\nnext: end\n---\nProbe it.\n"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	code, answer := authed(t, http.MethodPost, server.URL+"/api/factories/full/edits", bytes.NewReader(edit), cookie)
	if err := poller.PollOnce(t.Context()); err != nil {
		t.Fatalf("PollOnce: %v", err)
	}

	// Then the save answers 200 with no problems, the folder reads and checks ok, the editor lists probe, and the
	// engine admits the issue onto a route where review passes to probe
	if code != http.StatusOK || answer != `{"key":"full","problems":[]}` {
		t.Errorf("POST edits = %d %s, want 200 with no problems", code, answer)
	}
	if _, err := definition.Read(dir); err != nil {
		t.Errorf("definition.Read of the saved folder: %v", err)
	}
	var out, errOut bytes.Buffer
	if got := check(checkOptions{now: time.Now}, []string{dir}, &out, &errOut, slog.New(slog.DiscardHandler)); got != 0 ||
		!strings.Contains(out.String(), "ok "+dir) {
		t.Errorf("check = %d, stdout %q, stderr %q; want 0 and ok", got, out.String(), errOut.String())
	}
	if _, names := getStationNames(t, server.URL, cookie); !slices.Contains(names, "probe") {
		t.Errorf("GET stations names = %v, want probe among them", names)
	}
	code, body := authed(t, http.MethodGet, server.URL+"/api/factories/full/map", nil, cookie)
	var route routeWire
	if err := json.Unmarshal([]byte(body), &route); code != http.StatusOK || err != nil {
		t.Fatalf("GET map = %d %s: %v", code, body, err)
	}
	if !slices.Contains(route.Edges, edgeWire{From: "review", To: "probe", Outcome: "pass"}) {
		t.Errorf("map edges = %+v, want review to probe on pass", route.Edges)
	}
	if len(route.WorkItems) != 1 || route.WorkItems[0].Station != "triage" {
		t.Errorf("map work items = %+v, want one admitted at triage", route.WorkItems)
	}
}

// triagingHome is a running engine that polls only once, at start, admitting issue 7 into the minimal factory at
// triage, which goes on to review, which passes to done; it answers the engine's address, sign-in token, definition
// folder and log.
func triagingHome(t *testing.T) (string, string, *syncBuffer) {
	t.Helper()
	home, logs := t.TempDir(), &syncBuffer{}
	token := tokenLine.FindString(mustInit(t, "--home", home, "--repo", gitClone(t), "--github", "acme/widgets", "--yes"))
	var lc net.ListenConfig
	listener, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var dir string
	rewriteConfig(t, home, func(c *config.Config) {
		c.Listen = listener.Addr().String()
		dir = c.Definition
	})
	stations := filepath.Join(dir, "factories", "minimal", "stations")
	if err := os.Remove(filepath.Join(stations, "answer.md")); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"triage.md": "---\nstarts_on: { label: ready }\nnext: review\n---\nTriage it.\n",
		"review.md": "---\nnext: { pass: done, changes: done }\n---\nReview it.\n",
		"done.md":   "---\nnext: end\n---\nWrap it up.\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(stations, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	fakeGitHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if serveTokensLoginAndLabelEvents(w, r) {
			return
		}
		if r.URL.Query().Get("labels") != "factory:minimal" {
			_, _ = io.WriteString(w, "[]")
			return
		}
		_, _ = io.WriteString(w, `[{"number":7,"title":"Find notes","body":"Please","created_at":"2026-12-01T10:00:00Z",`+
			`"user":{"login":"octo"},"labels":[{"name":"factory:minimal"},{"name":"ready"}]}]`)
	}))
	t.Cleanup(fakeGitHub.Close)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	// No second poll, which would read the definition again on its own, comes within the test.
	opts := startOptions{
		gitHubGitURL: cloneOrigin, home: home, github: gateway.Tokens{GitHubURL: fakeGitHub.URL, Main: staticToken("t")},
		pollInterval: time.Hour,
	}
	logger := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	go func() {
		defer close(done)
		serveHome(ctx, opts, func(string) (net.Listener, error) { return listener, nil }, logs, logs, logger)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return "http://" + listener.Addr().String(), token, logs
}

func TestSaveEdit_AWorkItemThatPassesReviewAfterTheSaveGoesOnToTheNewStation(t *testing.T) {
	// Given a running engine whose review passes to done, with issue 7 admitted at triage, and a claude that notes
	// each station it runs at, holds triage until the test lets it go, passes review and finishes probe and done
	records := t.TempDir()
	record, release := filepath.Join(records, "stations"), filepath.Join(records, "release")
	stream, err := filepath.Abs(filepath.Join("..", "..", "internal", "engine", "testdata", "success.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	fakeClaudeOnPath(t, fakeclaude.Header(t)+`case "$prompt" in
  *"Triage it."*) echo triage >> '`+record+`'
    i=0; while [ ! -f '`+release+`' ] && [ $i -lt 2000 ]; do sleep 0.01; i=$((i+1)); done; finish_ok ;;
  *"Review it."*) echo review >> '`+record+`'; finish '{"outcome":"pass","summary":"Looks right.","short":"passed it"}' ;;
  *"Probe it."*) echo probe >> '`+record+`'; finish_ok ;;
  *"Wrap it up."*) echo done >> '`+record+`'; finish_ok ;;
  *) exit 0 ;;
esac
cat '`+stream+`'`)
	base, token, logs := triagingHome(t)
	cookie := signInCookie(t, base, token)
	for deadline := time.Now().Add(20 * time.Second); readOptional(t, record) == ""; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("triage did not start; logs %s", logs.String())
		}
	}

	// When saving an edit through the API that sends review's pass to a new station probe, then letting triage finish
	edit, err := json.Marshal(map[string]any{"changes": []map[string]string{
		{
			"path":    "factories/minimal/stations/review.md",
			"content": "---\nnext: { pass: probe, changes: done }\n---\nReview it.\n",
		},
		{"path": "factories/minimal/stations/probe.md", "content": "---\nnext: end\n---\nProbe it.\n"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	code, answer := authed(t, http.MethodPost, base+"/api/factories/minimal/edits", bytes.NewReader(edit), cookie)
	if code != http.StatusOK {
		t.Fatalf("POST edits = %d %s, want 200", code, answer)
	}
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	detail := getDetail(t, base, cookie)
	for deadline := time.Now().Add(20 * time.Second); detail.Status != "done"; detail = getDetail(t, base, cookie) {
		if time.Now().After(deadline) {
			t.Fatalf("M-1 did not end done; it reads %+v; logs %s", detail, logs.String())
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Then the work item ran at triage, at review and then at probe
	if got := readOptional(t, record); got != "triage\nreview\nprobe\n" {
		t.Errorf("stations run = %q, want triage, review, then probe", got)
	}
}

func (readyIssue) Newest(context.Context, string) (string, error) { return "", nil }

func (readyIssue) CreateSubTask(context.Context, string, ticket.NewSubTask) (factory.Ticket, error) {
	return factory.Ticket{}, ticket.ErrUnsupported
}

func (readyIssue) SubTasks(context.Context, string) ([]factory.Ticket, error) { return nil, nil }
func (readyIssue) Blockers(context.Context, string) ([]factory.Ticket, error) { return nil, nil }

func (readyIssue) LinkSubTask(context.Context, string, string, []string) error { return nil }

func (readyIssue) AddLabel(context.Context, string, string) error { return ticket.ErrUnsupported }

func (readyIssue) List(context.Context, string, ticket.ListQuery) ([]factory.Ticket, error) {
	return nil, ticket.ErrUnsupported
}

func (readyIssue) Comment(context.Context, string, string) error { return nil }
