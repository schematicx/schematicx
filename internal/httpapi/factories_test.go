package httpapi_test

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/factoryedit"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/ticket"
	"github.com/schematicx/schematicx/internal/workitem"
)

type factoryWire struct {
	Key          string               `json:"key"`
	Name         string               `json:"name"`
	Letter       string               `json:"letter"`
	Color        string               `json:"color"`
	Description  string               `json:"description,omitempty"`
	Stations     []factoryStationWire `json:"stations"`
	PendingEdits []pendingEditWire    `json:"pendingEdits"`
}

type factoryStationWire struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
}

type pendingEditWire struct {
	PullRequest int    `json:"pullRequest"`
	URL         string `json:"url"`
}

type startsOnWire struct {
	Label    string   `json:"label,omitempty"`
	Schedule string   `json:"schedule,omitempty"`
	Repos    []string `json:"repos,omitempty"`
	Manual   bool     `json:"manual,omitempty"`
}

type mapStationWire struct {
	Name     string        `json:"name"`
	Title    string        `json:"title"`
	Kind     string        `json:"kind"`
	WaitsFor string        `json:"waitsFor,omitempty"`
	StartsOn *startsOnWire `json:"startsOn,omitempty"`
	Spawned  int           `json:"spawned"`
}

type mapEdgeWire struct {
	From    string `json:"from"`
	To      string `json:"to"`
	Outcome string `json:"outcome,omitempty"`
	Kind    string `json:"kind"`
}

type factoryMapResponse struct {
	Key       string           `json:"key"`
	Name      string           `json:"name"`
	Letter    string           `json:"letter"`
	Color     string           `json:"color"`
	Stations  []mapStationWire `json:"stations"`
	Edges     []mapEdgeWire    `json:"edges"`
	WorkItems []workItemWire   `json:"workItems"`
}

// newFactoriesServer serves the real router with the full example's factory and a second factory, assembly, that has
// a description and sorts before it.
func newFactoriesServer(t *testing.T) fixture {
	t.Helper()
	def, err := definition.Read(filepath.Join("..", "..", "examples", "full"))
	if err != nil {
		t.Fatalf("read examples/full: %v", err)
	}
	assembly := factory.Factory{
		Key: "assembly", Name: "Assembly", Letter: "A", Color: "oklch(0.7 0.1 30)", Description: "Puts parts together.",
		Stations: []factory.Station{{Name: "fit", StartsOn: factory.StartsOn{Label: "ready"}, Next: factory.Next{Station: run.End}}},
	}
	workItems := testWorkItems
	workItems.Definition = definition.Fixed(factory.Definition{Factories: append(def.Factories, assembly)})
	workItems.Editor = factoryedit.New(copyFullExample(t), nil, nil, nil, "", nil)
	return newServerWith(t, workItems)
}

func decodeStrict(t *testing.T, body string, out any) {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
}

func TestListFactories_AnswersTheFactoriesInKeyOrderWithoutAnEmptyDescription(t *testing.T) {
	t.Parallel()

	// Given a session and the factories full, without a description, and assembly, with one, in a folder-saved definition
	f := newFactoriesServer(t)

	// When getting the factories
	code, body := getAuthed(t, f, "/api/factories")

	// Then it answers assembly then full, each with no pending edits, and full has no description key
	if code != http.StatusOK {
		t.Fatalf("GET /api/factories = %d %q, want 200", code, body)
	}
	var got []factoryWire
	decodeStrict(t, body, &got)
	want := []factoryWire{
		{
			Key: "assembly", Name: "Assembly", Letter: "A", Color: "oklch(0.7 0.1 30)", Description: "Puts parts together.",
			PendingEdits: []pendingEditWire{},
		},
		{Key: "full", Name: "Full", Letter: "F", Color: "oklch(0.66 0.08 160)", PendingEdits: []pendingEditWire{}},
	}
	if diff := cmp.Diff(want, got, cmpopts.IgnoreFields(factoryWire{}, "Stations")); diff != "" {
		t.Errorf("factories (-want +got):\n%s", diff)
	}
	var raw []map[string]any
	if err := json.Unmarshal([]byte(body), &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw[1]["description"]; ok {
		t.Errorf("full has a description key in %s, want none", body)
	}
}

func TestListFactories_NamesEachFactorysStationsWithTheirKindInDefinitionOrder(t *testing.T) {
	t.Parallel()

	// Given a session and a factory whose stations are the agent station review, the wait station sign_off, then build
	shop := factory.Factory{
		Key: "shop", Name: "Shop", Letter: "S", Color: "oklch(0.7 0.1 30)",
		Stations: []factory.Station{
			{Name: "review", Prompt: "Review it.", Next: factory.Next{Station: "sign_off"}},
			{Name: "sign_off", WaitsFor: "person_approval", Next: factory.Next{Station: run.End}},
			{Name: "build", Prompt: "Build it.", StartsOn: factory.StartsOn{Label: "ready"}, Next: factory.Next{Station: "review"}},
		},
	}
	workItems := testWorkItems
	workItems.Definition = definition.Fixed(factory.Definition{Factories: []factory.Factory{shop}})
	workItems.Editor = factoryedit.New(copyFullExample(t), nil, nil, nil, "", nil)
	f := newServerWith(t, workItems)

	// When getting the factories
	code, body := getAuthed(t, f, "/api/factories")

	// Then the factory names review as agent, sign_off as wait, then build as agent
	if code != http.StatusOK {
		t.Fatalf("GET /api/factories = %d %q, want 200", code, body)
	}
	var got []factoryWire
	decodeStrict(t, body, &got)
	if len(got) != 1 {
		t.Fatalf("factories = %d in %s, want 1", len(got), body)
	}
	want := []factoryStationWire{{Name: "review", Kind: "agent"}, {Name: "sign_off", Kind: "wait"}, {Name: "build", Kind: "agent"}}
	if diff := cmp.Diff(want, got[0].Stations); diff != "" {
		t.Errorf("stations (-want +got):\n%s", diff)
	}
}

func TestFactoryMap_AnswersTheFullExamplesStationsEdgesAndOpenWorkItems(t *testing.T) {
	t.Parallel()

	// Given a session, the full example, F-1 done, F-2 still running and A-1 of another factory
	f := newFactoriesServer(t)
	insertFinishedWorkItem(t, f, "F", "Shipped already", run.Done)
	admitted := start.Add(-5 * time.Minute)
	insertWorkItem(t, f.store, workitem.WorkItem{
		Factory: "full", Letter: "F", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: 8, Author: "octocat", CreatedAt: admitted.Add(-time.Hour),
		}, ticket.InProgress),
		Title: "Still building", Body: "b",
		Station: "build", CreatedAt: admitted,
	})
	insertWorkItem(t, f.store, workitem.WorkItem{
		Factory: "assembly", Letter: "A", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: 9, Author: "octocat", CreatedAt: admitted.Add(-time.Hour),
		}, ticket.InProgress),
		Title: "Other factory", Body: "b",
		Station: "fit", CreatedAt: admitted,
	})

	// When getting full's map
	code, body := getAuthed(t, f, "/api/factories/full/map")

	// Then it answers its five stations, the edges with implement's next left out, and only F-2
	if code != http.StatusOK {
		t.Fatalf("GET /api/factories/full/map = %d %q, want 200", code, body)
	}
	var got factoryMapResponse
	decodeStrict(t, body, &got)
	elapsed := 300
	want := factoryMapResponse{
		Key: "full", Name: "Full", Letter: "F", Color: "oklch(0.66 0.08 160)",
		Stations: []mapStationWire{
			{Name: "build", Title: "Build", Kind: "agent"},
			{Name: "implement", Title: "Implement", Kind: "agent"},
			{Name: "merge", Title: "Merge", Kind: "agent"},
			{Name: "review", Title: "Review", Kind: "agent"},
			{Name: "triage", Title: "Triage", Kind: "agent", StartsOn: &startsOnWire{Label: "factory:ready"}},
		},
		Edges: []mapEdgeWire{
			{From: "build", To: "review", Kind: "next"},
			{From: "build", To: "implement", Kind: "spawn"},
			{From: "merge", To: "build", Outcome: "check_failed", Kind: "next"},
			{From: "merge", To: "build", Outcome: "conflict", Kind: "next"},
			{From: "merge", To: "end", Outcome: "merged", Kind: "next"},
			{From: "merge", To: "build", Outcome: "threads_open", Kind: "next"},
			{From: "review", To: "build", Outcome: "changes", Kind: "next"},
			{From: "review", To: "merge", Outcome: "pass", Kind: "next"},
			{From: "triage", To: "build", Kind: "next"},
		},
		WorkItems: []workItemWire{{
			ID: "F-2", Issue: 8, OpenedBy: "octocat", OpenedAt: "2026-12-16T07:55:00Z", Title: "Still building", Repo: "acme/widgets", Factory: "full", Station: "build",
			Status:    "running",
			StartedAt: "2026-12-16T08:55:00Z", ElapsedSeconds: &elapsed,
		}},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("map (-want +got):\n%s", diff)
	}
}

func TestFactoryMap_LeavesAMissingOutcomeOutOfTheJSON(t *testing.T) {
	t.Parallel()

	// Given a session and the full example, whose triage goes to build without an outcome
	f := newFactoriesServer(t)

	// When getting full's map
	code, body := getAuthed(t, f, "/api/factories/full/map")

	// Then the triage to build edge has no outcome key
	if code != http.StatusOK {
		t.Fatalf("GET /api/factories/full/map = %d %q, want 200", code, body)
	}
	var raw struct {
		Edges []map[string]any `json:"edges"`
	}
	if err := json.Unmarshal([]byte(body), &raw); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"from": "triage", "to": "build", "kind": "next"}
	for _, edge := range raw.Edges {
		if edge["from"] == "triage" {
			if diff := cmp.Diff(want, edge); diff != "" {
				t.Errorf("triage edge (-want +got):\n%s", diff)
			}
			return
		}
	}
	t.Errorf("no triage edge in %s", body)
}

func TestFactoryMap_AnswersNotFoundForAnUnknownKey(t *testing.T) {
	t.Parallel()

	// Given a session and no factory nope
	f := newFactoriesServer(t)

	// When getting nope's map
	code, body := getAuthed(t, f, "/api/factories/nope/map")

	// Then it answers 404 no such factory
	if code != http.StatusNotFound || body != `{"error":"no such factory"}`+"\n" {
		t.Errorf("GET /api/factories/nope/map = %d %q, want 404 no such factory", code, body)
	}
}

// insertFinishedWorkItem stores a work item of letter, admitted 10 minutes before now, whose one run ended with status.
func insertFinishedWorkItem(t *testing.T, f fixture, letter, title string, status run.Status) {
	t.Helper()
	admitted := start.Add(-10 * time.Minute)
	insertWorkItem(t, f.store, workitem.WorkItem{
		Factory: "full", Letter: letter, Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: 7, Author: "octocat", CreatedAt: admitted.Add(-time.Hour),
		}, ticket.InProgress),
		Title: title, Body: "b",
		Station: "merge", CreatedAt: admitted,
	})
	started := admitted.Add(time.Minute)
	runID, _, err := f.store.StartRun(t.Context(), letter, 1, started, entry(t, run.KindIssue, run.IssueData{
		Title: title, Body: "b", Label: "ready", At: "2026-12-16T08:51:00Z",
	}, started))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	if _, err := f.store.EndRun(t.Context(), runID, status, "", started.Add(time.Minute)); err != nil {
		t.Fatalf("end run: %v", err)
	}
}

func TestFactoryMap_CountsTheRunningAndQueuedSpawnedAgentsAtEachStation(t *testing.T) {
	t.Parallel()

	// Given a session and F-1 whose build run spawned implement agents: one running, one queued and one done
	f := newFactoriesServer(t)
	admitted := start.Add(-5 * time.Minute)
	insertWorkItem(t, f.store, workitem.WorkItem{
		Factory: "full", Letter: "F", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: 8, Author: "octocat", CreatedAt: admitted.Add(-time.Hour),
		}, ticket.InProgress),
		Title: "Still building", Body: "b",
		Station: "build", CreatedAt: admitted,
	})
	build, _, err := f.store.StartRun(t.Context(), "F", 1, admitted,
		entry(t, run.KindMessage, run.MessageData{Text: "Building."}, admitted))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	spawns := make([]int64, 3)
	for i := range spawns {
		if spawns[i], _, err = f.store.SpawnRun(t.Context(), build, "implement", "Implement a part", "Do it.", admitted); err != nil {
			t.Fatalf("spawn implement %d: %v", i+1, err)
		}
	}
	startSpawn(t, f, spawns[0], admitted, "Implementing.")
	startSpawn(t, f, spawns[2], admitted, "Implementing.")
	if _, err := f.store.EndRun(t.Context(), spawns[2], run.Done, "", admitted); err != nil {
		t.Fatalf("end implement 3: %v", err)
	}

	// When getting full's map
	code, body := getAuthed(t, f, "/api/factories/full/map")

	// Then implement has 2 spawned and every other station 0
	if code != http.StatusOK {
		t.Fatalf("GET /api/factories/full/map = %d %q, want 200", code, body)
	}
	var got factoryMapResponse
	decodeStrict(t, body, &got)
	spawned := map[string]int{}
	for _, st := range got.Stations {
		spawned[st.Name] = st.Spawned
	}
	want := map[string]int{"build": 0, "implement": 2, "merge": 0, "review": 0, "triage": 0}
	if diff := cmp.Diff(want, spawned); diff != "" {
		t.Errorf("spawned by station (-want +got):\n%s", diff)
	}
}

func TestFactoryMap_AnswersAWorkItemsPRAsTheWorkItemsListDoes(t *testing.T) {
	t.Parallel()

	// Given a session and F-1 of the full example, running, with PR #7 stored
	f := newFactoriesServer(t)
	admitted := start.Add(-5 * time.Minute)
	insertWorkItem(t, f.store, workitem.WorkItem{
		Factory: "full", Letter: "F", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: 8, Author: "octocat", CreatedAt: admitted.Add(-time.Hour),
		}, ticket.InProgress),
		Title: "Still building", Body: "b",
		Station: "build", CreatedAt: admitted,
	})
	runID, _, err := f.store.StartRun(t.Context(), "F", 1, admitted,
		entry(t, run.KindIssue, run.IssueData{Title: "Still building"}, admitted))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	if err := f.store.SetPullRequest(t.Context(), runID, 7, "https://github.com/acme/widgets/pull/7"); err != nil {
		t.Fatalf("set PR: %v", err)
	}

	// When getting full's map
	code, body := getAuthed(t, f, "/api/factories/full/map")

	// Then F-1's row answers pr #7 with its URL
	if code != http.StatusOK {
		t.Fatalf("GET /api/factories/full/map = %d %q, want 200", code, body)
	}
	var got factoryMapResponse
	decodeStrict(t, body, &got)
	if len(got.WorkItems) != 1 {
		t.Fatalf("workItems = %+v, want F-1 only", got.WorkItems)
	}
	want := &prWire{Number: 7, URL: "https://github.com/acme/widgets/pull/7"}
	if diff := cmp.Diff(want, got.WorkItems[0].PR); diff != "" {
		t.Errorf("pr (-want +got):\n%s", diff)
	}
}
