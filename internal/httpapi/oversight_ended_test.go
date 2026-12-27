package httpapi_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/run"
)

func TestListWorkItemsTool_AnswersAWorkItemFinishedTowardEndAsDone(t *testing.T) {
	t.Parallel()

	// Given G-1 whose merge run finished toward end, which leaves it at merge, and a client granted the read tools
	c := newReadToolsServer(t, fakeGitHub{})
	merge := startActivityRun(t, c.f, "G", start)
	moveRun(t, c.f, merge, factory.Finish{Summary: "Merged.", Short: "merged", Outcome: "merged", Next: run.End}, start)
	bearer := c.connectWith(readTools)

	// When it calls list_work_items for the done work items
	got := listWorkItems(c, bearer, `{"state":"done"}`)

	// Then G-1 is answered as done
	want := []listedWorkItem{{
		Ref: "G-1", Floor: "gizmo", Station: "merge", State: "done", Title: "Label the button", Issue: 7, PRNumber: 12,
	}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("work items (-want +got):\n%s", diff)
	}
}

func TestFactoryStatusTool_DoesNotCountAWorkItemFinishedTowardEndAsStalled(t *testing.T) {
	t.Parallel()

	// Given G-1 whose merge run finished toward end, and a client granted factory_status
	c := newReadToolsServer(t, fakeGitHub{})
	merge := startActivityRun(t, c.f, "G", start)
	moveRun(t, c.f, merge, factory.Finish{Summary: "Merged.", Short: "merged", Outcome: "merged", Next: run.End}, start)
	bearer := c.connectWith([]string{"factory_status"})

	// When it calls factory_status
	var answer struct {
		Factories []struct {
			Key     string `json:"key"`
			Running int    `json:"running"`
			Stalled int    `json:"stalled"`
		} `json:"factories"`
	}
	answerOf(t, "factory_status", c.callWith(bearer, "factory_status", `{}`), &answer)

	// Then gizmo counts G-1 neither as running nor as stalled
	if g := answer.Factories[0]; g.Key != "gizmo" || g.Running != 0 || g.Stalled != 0 {
		t.Errorf("gizmo = %+v, want 0 running and 0 stalled", g)
	}
}

func TestEndWorkItemTool_LeavesTheWorkItemListedAsDone(t *testing.T) {
	t.Parallel()

	// Given G-1 whose run failed with its PR #12 merged, and a connection given end_work_item and list_work_items
	c := newEndServer(t, endGitHub{prState: "closed", prMerged: true, issueState: "open"}, true)
	token := c.connectWith([]string{"end_work_item", "list_work_items"})

	// When it ends G-1
	if result := c.callWith(token, "end_work_item", `{"ref":"G-1","reason":"It was merged by hand"}`); result.IsError {
		t.Fatalf("end_work_item = error %q", result.Content[0].Text)
	}

	// Then list_work_items answers G-1 as done
	got := listWorkItems(c, token, `{"state":"done"}`)
	if len(got) != 1 || got[0].Ref != "G-1" {
		t.Errorf("work items = %+v, want G-1 done", got)
	}
}
