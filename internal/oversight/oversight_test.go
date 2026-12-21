package oversight_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/activity"
	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/oversight"
	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/store"
	"github.com/schematicx/schematicx/internal/workitem"
)

type listed []store.WorkItemRun

func (l listed) ListWorkItemsWithRuns(context.Context) ([]store.WorkItemRun, error) { return l, nil }

func (listed) WorkItemDetail(context.Context, string, int) (store.WorkItemDetail, error) {
	return store.WorkItemDetail{}, store.ErrNotFound
}

func (listed) Runs(context.Context, string, int) ([]run.Run, error) { return nil, store.ErrNotFound }

func (listed) AgentRun(context.Context, string, int, string, int) (store.AgentRun, error) {
	return store.AgentRun{}, store.ErrNotFound
}

func (listed) Activity(context.Context, *time.Time, int) ([]activity.Event, bool, error) {
	return nil, false, nil
}

func (listed) WorkItemHistory(context.Context, string, int) ([]workitem.HistoryEntry, error) {
	return nil, nil
}

func (listed) AddWorkItemHistory(context.Context, string, int, workitem.HistoryEntry) error {
	return nil
}

func item(letter, station string, r *run.Run, waitFor string) store.WorkItemRun {
	return store.WorkItemRun{Item: workitem.WorkItem{Letter: letter, Station: station}, Run: r, WaitFor: waitFor}
}

func ended(w store.WorkItemRun) store.WorkItemRun {
	w.Item.Ended = true
	return w
}

func TestFactoryStatus_CountsEachFactorysWorkItemsByState(t *testing.T) {
	// Given factories gizmo (G) and widget (W) with work items in every state
	def := definition.Fixed(definition.Definition{Factories: []definition.Factory{
		{Key: "gizmo", Name: "Gizmo", Letter: "G"}, {Key: "widget", Name: "Widget", Letter: "W"},
	}})
	items := listed{
		item("G", "implement", nil, ""),
		item("G", "implement", &run.Run{Status: run.Running}, ""),
		item("G", "implement", &run.Run{Status: run.Queued}, ""),
		item("G", "implement", &run.Run{Status: run.Waiting, WaitsOnSpawns: true}, ""),
		item("G", "implement", &run.Run{Status: run.Waiting}, ""),
		item("G", "merge", &run.Run{Status: run.Done}, "checks"),
		item("G", "implement", &run.Run{Status: run.Failed}, ""),
		item("G", "review", &run.Run{Status: run.Done}, ""),
		ended(item("G", "merge", &run.Run{Status: run.Done}, "")),
		item("w", "implement", &run.Run{Status: run.Failed}, ""),
		item("X", "implement", &run.Run{Status: run.Failed}, ""),
	}
	tools := oversight.New(items, def, nil, nil, time.Now).For("My laptop", []string{"factory_status"})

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

func TestToolSet_RefusesAToolTheConnectionWasNotGiven(t *testing.T) {
	for _, name := range []string{"factory_status", "retry", "no_such_tool"} {
		t.Run(name, func(t *testing.T) {
			// Given a connection given no factory_status
			def := definition.Fixed(definition.Definition{})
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
	tools := oversight.New(listed{}, definition.Fixed(definition.Definition{}), nil, nil, time.Now).For("My laptop",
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
