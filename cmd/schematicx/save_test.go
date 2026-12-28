package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/factoryedit"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/httpapi"
	agentrun "github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/sqlite"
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
	def, err := definition.NewHolder(dir, repos, nil, nil, logger)
	if err != nil {
		t.Fatalf("NewHolder: %v", err)
	}
	s, err := sqlite.Open(t.Context(), filepath.Join(t.TempDir(), "schematicx.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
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
	runner := &agentrun.Runner{Store: s, Definition: def, Logger: logger, Now: time.Now, Events: events, Listen: listen}
	workItems := workItemsSettings(config.Config{Definition: dir, Repos: []config.Repo{{GitHub: repos[0]}}}, def)
	workItems.Editor = factoryedit.New(dir, repos, nil, nil, t.TempDir(), nil)
	server.Config.Handler = httpapi.New(logger, s, events, listen, 90, time.Now, workItems, runner, runner, runner)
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

func (readyIssue) CreateSubTask(context.Context, string, ticket.NewSubTask) (factory.Ticket, error) {
	return factory.Ticket{}, ticket.ErrUnsupported
}

func (readyIssue) SubTasks(context.Context, string) ([]factory.Ticket, error) { return nil, nil }
func (readyIssue) Blockers(context.Context, string) ([]factory.Ticket, error) { return nil, nil }

func (readyIssue) AddLabel(context.Context, string, string) error { return ticket.ErrUnsupported }

func (readyIssue) List(context.Context, string, ticket.ListQuery) ([]factory.Ticket, error) {
	return nil, ticket.ErrUnsupported
}

func (readyIssue) Comment(context.Context, string, string) error { return nil }
