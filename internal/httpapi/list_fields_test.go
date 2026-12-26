package httpapi_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestListWorkItems_NamesTheFailureReason(t *testing.T) {
	t.Parallel()

	// Given a session and G-1 whose run ended failed with boom: bad credentials
	f := newServer(t)
	insertFailedRun(t, f)

	// When getting the work items
	code, body := getWorkItems(t, f)

	// Then G-1 answers failReason boom: bad credentials
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items = %d %q, want 200", code, body)
	}
	items := decodeWorkItems(t, body).Items
	if len(items) != 1 || items[0].FailReason != "boom: bad credentials" {
		t.Errorf("items = %+v, want G-1 with failReason boom: bad credentials", items)
	}
}

func TestListWorkItems_LeavesOutFailReasonForAWorkItemThatDidNotFail(t *testing.T) {
	t.Parallel()

	// Given a session and G-1 whose run is running
	f := newServer(t)
	insertRunningRun(t, f)

	// When getting the work items
	code, body := getWorkItems(t, f)

	// Then G-1 has no failReason key
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items = %d %q, want 200", code, body)
	}
	var raw struct {
		Items []map[string]json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal([]byte(body), &raw); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	if len(raw.Items) != 1 {
		t.Fatalf("items = %s, want G-1 alone", body)
	}
	if reason, ok := raw.Items[0]["failReason"]; ok {
		t.Errorf("failReason = %s, want no key", reason)
	}
}

func TestListWorkItems_NumbersTheSecondAgentAtTheCurrentStation2(t *testing.T) {
	t.Parallel()

	// Given a session and G-1 that went build → review → build, its second build agent running
	f := newServer(t)
	insertBuildReviewBuild(t, f)

	// When getting the work items
	code, body := getWorkItems(t, f)

	// Then G-1 is at build with agent number 2
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items = %d %q, want 200", code, body)
	}
	items := decodeWorkItems(t, body).Items
	if len(items) != 1 {
		t.Fatalf("items = %+v, want G-1 alone", items)
	}
	if diff := cmp.Diff([]any{"build", 2}, []any{items[0].Station, items[0].AgentNumber}); diff != "" {
		t.Errorf("station and agent number (-want +got):\n%s", diff)
	}
}

func TestListWorkItems_NamesTheStationOfEachSpawnThatHasNotEnded(t *testing.T) {
	t.Parallel()

	// Given a session and G-1 whose build 1 spawned two reviews, one running and one queued
	f := newServer(t)
	insertBuildWithTwoReviews(t, f)

	// When getting the work items
	code, body := getWorkItems(t, f)

	// Then G-1 waits on spawns at review and review
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items = %d %q, want 200", code, body)
	}
	items := decodeWorkItems(t, body).Items
	if len(items) != 1 {
		t.Fatalf("items = %+v, want G-1 alone", items)
	}
	if diff := cmp.Diff([]string{"review", "review"}, items[0].SpawnStations); diff != "" {
		t.Errorf("spawnStations (-want +got):\n%s", diff)
	}
}
