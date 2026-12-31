package oversight_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/sqlite/sqlitetest"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/activity"
	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/oversight"
	"github.com/schematicx/schematicx/internal/sqlite"
)

type listed []sqlite.WorkItemRun

func (l listed) ListWorkItemsWithRuns(context.Context) ([]sqlite.WorkItemRun, error) { return l, nil }

func (listed) WorkItemDetail(context.Context, string, int) (sqlite.WorkItemDetail, error) {
	return sqlite.WorkItemDetail{}, sqlite.ErrNotFound
}

func (listed) Runs(context.Context, string, int) ([]factory.Run, error) {
	return nil, sqlite.ErrNotFound
}

func (listed) LatestAgentRun(context.Context, string, int, string, int) (factory.Run, error) {
	return factory.Run{}, sqlite.ErrNotFound
}

func (listed) AgentRunSteps(context.Context, string, int, string, int, int64, int) (sqlite.RunSteps, error) {
	return sqlite.RunSteps{}, sqlite.ErrNotFound
}

func (listed) AgentRunStep(context.Context, string, int, string, int, int64) (factory.Run, sqlite.RunStep, error) {
	return factory.Run{}, sqlite.RunStep{}, sqlite.ErrNotFound
}

func (listed) Activity(context.Context, *time.Time, int) ([]activity.Event, bool, error) {
	return nil, false, nil
}

func (listed) FactoryEvents(context.Context, *time.Time, int) ([]factory.PauseEvent, bool, error) {
	return nil, false, nil
}

func (listed) WorkItemHistory(context.Context, string, int) ([]factory.HistoryEntry, error) {
	return nil, nil
}

func (listed) RunningAgents(context.Context, []int64) (int, error) { return 0, nil }

func item(letter, station string, r *factory.Run, waitFor string) sqlite.WorkItemRun {
	return sqlite.WorkItemRun{Item: factory.WorkItem{Letter: letter, Station: station}, Run: r, WaitFor: waitFor}
}

func ended(w sqlite.WorkItemRun) sqlite.WorkItemRun {
	w.Item.Ended = true
	return w
}

func TestFactoryStatus_CountsEachFactorysWorkItemsByState(t *testing.T) {
	// Given factories gizmo (G) and widget (W) with work items in every state
	def := definition.Fixed(factory.Definition{Factories: []factory.Factory{
		{Key: "gizmo", Name: "Gizmo", Letter: "G"}, {Key: "widget", Name: "Widget", Letter: "W"},
	}})
	items := listed{
		item("G", "implement", nil, ""),
		item("G", "implement", &factory.Run{Status: factory.RunRunning}, ""),
		item("G", "implement", &factory.Run{Status: factory.RunQueued}, ""),
		item("G", "implement", &factory.Run{Status: factory.RunWaiting, WaitsOnSpawns: true}, ""),
		item("G", "implement", &factory.Run{Status: factory.RunWaiting}, ""),
		item("G", "merge", &factory.Run{Status: factory.RunDone}, "checks"),
		item("G", "implement", &factory.Run{Status: factory.RunFailed}, ""),
		item("G", "review", &factory.Run{Status: factory.RunDone}, ""),
		ended(item("G", "merge", &factory.Run{Status: factory.RunDone}, "")),
		item("w", "implement", &factory.Run{Status: factory.RunFailed}, ""),
		item("X", "implement", &factory.Run{Status: factory.RunFailed}, ""),
	}
	tools := oversight.New(items, def, nil, &engine.Engine{}, time.Now).For("My laptop", []string{"factory_status"})

	// When calling factory_status
	result, err := tools.Call(t.Context(), "factory_status", json.RawMessage(`{}`))
	if err != nil || result.IsError {
		t.Fatalf("factory_status = %+v, %v", result, err)
	}

	// Then each factory counts running, waiting on a person, failed and stalled work items
	var got struct {
		Factories []oversight.FactoryStatus `json:"factories"`
	}
	if err := json.Unmarshal([]byte(result.Text), &got); err != nil {
		t.Fatalf("decode %s: %v", result.Text, err)
	}
	want := []oversight.FactoryStatus{
		{Key: "gizmo", Name: "Gizmo", Running: 4, WaitingOnPerson: 2, Failed: 1, Stalled: 1},
		{Key: "widget", Name: "Widget", Failed: 1},
	}
	if diff := cmp.Diff(want, got.Factories); diff != "" {
		t.Errorf("factories (-want +got):\n%s", diff)
	}
}

// buildWaitingOnTwoReviews stores G-1 of gizmo whose build waits on its two spawned reviews, both running, and
// answers the store and the first review's run.
func buildWaitingOnTwoReviews(t *testing.T) (*sqlite.Store, int64) {
	t.Helper()
	s, review, build := buildWithTwoReviews(t)
	if _, err := s.ParkRunOnSpawns(t.Context(), build); err != nil {
		t.Fatalf("park on spawns: %v", err)
	}
	return s, review
}

// buildWithTwoReviews stores G-1 of gizmo whose build runs on beside its two spawned reviews, both running, and
// answers the store, the first review's run and the build's run.
func buildWithTwoReviews(t *testing.T) (*sqlite.Store, int64, int64) {
	t.Helper()
	s := sqlitetest.Open(t)
	at := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	if _, err := s.InsertWorkItem(t.Context(), factory.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{Number: 7, CreatedAt: at}, factory.InProgress),
		Title:  "Label the button", Station: "build",
		CreatedAt: at,
	}); err != nil {
		t.Fatalf("insert work item: %v", err)
	}
	build, _, err := s.StartRun(t.Context(), "G", 1, at, newEntry(t, factory.KindMessage, factory.MessageData{Text: "Building."}))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	var reviews []int64
	for _, title := range []string{"Review the API", "Review the UI"} {
		id, _, err := s.SpawnRun(t.Context(), build, "review", title, "Check it.", 0, at)
		if err != nil {
			t.Fatalf("spawn %s: %v", title, err)
		}
		if err := s.StartQueuedSpawn(t.Context(), id, at); err != nil {
			t.Fatalf("start spawn %s: %v", title, err)
		}
		reviews = append(reviews, id)
	}
	return s, reviews[0], build
}

func newEntry(t *testing.T, kind string, data any) factory.Entry {
	t.Helper()
	e, err := factory.NewEntry(kind, data, time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func askThePerson(t *testing.T, s *sqlite.Store, runID int64) {
	t.Helper()
	question := newEntry(t, factory.KindQuestion, factory.QuestionData{Text: "Which label?", At: "2026-12-16T09:00:00Z"})
	if _, _, err := s.ParkRun(t.Context(), runID, question, "Which label?"); err != nil {
		t.Fatalf("park run: %v", err)
	}
}

var gizmo = definition.Fixed(factory.Definition{Factories: []factory.Factory{
	{Key: "gizmo", Name: "Gizmo", Letter: "G"},
}})

func callFactoryStatus(t *testing.T, s *sqlite.Store) []oversight.FactoryStatus {
	t.Helper()
	tools := oversight.New(s, gizmo, nil, &engine.Engine{}, time.Now).For("My laptop", []string{"factory_status"})
	result, err := tools.Call(t.Context(), "factory_status", json.RawMessage(`{}`))
	if err != nil || result.IsError {
		t.Fatalf("factory_status = %+v, %v", result, err)
	}
	var got struct {
		Factories []oversight.FactoryStatus `json:"factories"`
	}
	if err := json.Unmarshal([]byte(result.Text), &got); err != nil {
		t.Fatalf("decode %s: %v", result.Text, err)
	}
	return got.Factories
}

func TestFactoryStatus_CountsAWorkItemWhoseSpawnedAgentAsksThePersonAsWaitingOnThePerson(t *testing.T) {
	// Given G-1 whose build waits on its reviews, the first of which asks the person
	s, review := buildWaitingOnTwoReviews(t)
	askThePerson(t, s, review)

	// When calling factory_status
	got := callFactoryStatus(t, s)

	// Then gizmo counts G-1 as waiting on the person and not as running
	want := []oversight.FactoryStatus{{Key: "gizmo", Name: "Gizmo", WaitingOnPerson: 1}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("factories (-want +got):\n%s", diff)
	}
}

func TestFactoryStatus_CountsAWorkItemWhoseSpawnedAgentAsksWhileItsSpawnerRunsAsWaitingOnThePerson(t *testing.T) {
	// Given G-1 whose build runs on beside its reviews, the first of which asks the person
	s, review, _ := buildWithTwoReviews(t)
	askThePerson(t, s, review)

	// When calling factory_status
	got := callFactoryStatus(t, s)

	// Then gizmo counts G-1 as waiting on the person and not as running
	want := []oversight.FactoryStatus{{Key: "gizmo", Name: "Gizmo", WaitingOnPerson: 1}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("factories (-want +got):\n%s", diff)
	}
}

func TestGetWorkItem_ShowsAWorkItemWhoseSpawnedAgentAsksWhileItsSpawnerRunsAsWaiting(t *testing.T) {
	// Given G-1 whose build runs on beside its reviews, the first of which asks the person
	s, review, _ := buildWithTwoReviews(t)
	askThePerson(t, s, review)

	// When getting G-1
	got := getWorkItemState(t, s)

	// Then G-1 is shown as waiting
	if got != "waiting" {
		t.Errorf("state = %q, want waiting", got)
	}
}

func TestFactoryStatus_CountsAWorkItemWhoseSpawnedAgentsAllRunAsRunning(t *testing.T) {
	// Given G-1 whose build waits on its reviews, both running
	s, _ := buildWaitingOnTwoReviews(t)

	// When calling factory_status
	got := callFactoryStatus(t, s)

	// Then gizmo counts G-1 as running
	want := []oversight.FactoryStatus{{Key: "gizmo", Name: "Gizmo", Running: 1}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("factories (-want +got):\n%s", diff)
	}
}

func TestListWorkItems_ListsAWorkItemWhoseSpawnedAgentAsksThePersonAsWaiting(t *testing.T) {
	// Given G-1 whose build waits on its reviews, the first of which asks the person
	s, review := buildWaitingOnTwoReviews(t)
	askThePerson(t, s, review)
	tools := oversight.New(s, gizmo, nil, nil, time.Now).For("My laptop", []string{"list_work_items"})

	// When listing the work items
	result, err := tools.Call(t.Context(), "list_work_items", json.RawMessage(`{}`))
	if err != nil || result.IsError {
		t.Fatalf("list_work_items = %+v, %v", result, err)
	}

	// Then G-1 is listed as waiting
	var got struct {
		WorkItems []struct {
			Ref   string `json:"ref"`
			State string `json:"state"`
		} `json:"workItems"`
	}
	if err := json.Unmarshal([]byte(result.Text), &got); err != nil {
		t.Fatalf("decode %s: %v", result.Text, err)
	}
	if len(got.WorkItems) != 1 || got.WorkItems[0].Ref != "G-1" || got.WorkItems[0].State != "waiting" {
		t.Errorf("work items = %+v, want G-1 waiting", got.WorkItems)
	}
}

func TestGetWorkItem_ShowsAWorkItemWhoseSpawnedAgentAsksThePersonAsWaiting(t *testing.T) {
	// Given G-1 whose build waits on its reviews, the first of which asks the person
	s, review := buildWaitingOnTwoReviews(t)
	askThePerson(t, s, review)

	// When getting G-1
	got := getWorkItemState(t, s)

	// Then G-1 is shown as waiting
	if got != "waiting" {
		t.Errorf("state = %q, want waiting", got)
	}
}

func getWorkItemState(t *testing.T, s *sqlite.Store) string {
	t.Helper()
	tools := oversight.New(s, gizmo, nil, nil, time.Now).For("My laptop", []string{"get_work_item"})
	result, err := tools.Call(t.Context(), "get_work_item", json.RawMessage(`{"ref":"G-1"}`))
	if err != nil || result.IsError {
		t.Fatalf("get_work_item = %+v, %v", result, err)
	}
	var got struct {
		State string `json:"state"`
	}
	if err := json.Unmarshal([]byte(result.Text), &got); err != nil {
		t.Fatalf("decode %s: %v", result.Text, err)
	}
	return got.State
}

func TestToolSet_RefusesAToolTheConnectionWasNotGiven(t *testing.T) {
	for _, name := range []string{"factory_status", "retry", "no_such_tool"} {
		t.Run(name, func(t *testing.T) {
			// Given a connection given no factory_status
			def := definition.Fixed(factory.Definition{})
			tools := oversight.New(listed{}, def, nil, nil, time.Now).For("My laptop", []string{"list_work_items"})

			// When calling a tool it was not given
			result, err := tools.Call(t.Context(), name, nil)

			// Then the call answers a tool error saying so
			if err != nil || !result.IsError || !strings.Contains(result.Text, "not given") {
				t.Errorf("Call(%s) = %+v, %v; want a not-given error", name, result, err)
			}
		})
	}
}

func TestToolSet_ListsOnlyTheGivenTools(t *testing.T) {
	// Given a connection given factory_status
	tools := oversight.New(listed{}, definition.Fixed(factory.Definition{}), nil, nil, time.Now).For("My laptop",
		[]string{"factory_status"})

	// When listing its tools
	list := tools.List()

	// Then only factory_status is listed
	if len(list) != 1 || list[0].Name != "factory_status" {
		t.Errorf("List = %+v, want factory_status only", list)
	}
}

func TestGrantable_AcceptsOnlyToolsWithAHandler(t *testing.T) {
	// Given the factory tool catalogue

	// When asking which tools can be granted
	got := map[string]bool{}
	for _, name := range []string{"factory_status", "list_work_items", "retry", "reply", "accept_head", "no_such_tool"} {
		got[name] = oversight.Grantable(name)
	}

	// Then only the tools with a handler can
	want := map[string]bool{
		"factory_status": true, "list_work_items": true, "retry": true, "reply": true, "accept_head": true,
		"no_such_tool": false,
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("grantable (-want +got):\n%s", diff)
	}
}
