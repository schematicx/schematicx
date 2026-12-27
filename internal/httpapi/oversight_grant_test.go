package httpapi_test

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/run"
)

// newLimitServer serves G-1 at implement, whose max_visits is 1 in the runner's definition.
func newLimitServer(t *testing.T) oauthClient {
	t.Helper()
	c := newOAuthServer(t)
	c.f.runner.Definition = definition.Fixed(factory.Definition{Factories: []factory.Factory{{
		Key: "gizmo", Name: "Gizmo", Letter: "G",
		Stations: []factory.Station{{Name: "implement", MaxVisits: 1, Next: factory.Next{Station: run.End}}},
	}}})
	return c
}

// newGrantServer serves G-1 at implement (max_visits 1), whose run there ended failed with failureReason.
func newGrantServer(t *testing.T, failureReason string) oauthClient {
	t.Helper()
	c := newLimitServer(t)
	runID := startActivityRun(t, c.f, "G", start)
	if _, err := c.f.store.EndRun(t.Context(), runID, factory.RunFailed, failureReason, start); err != nil {
		t.Fatalf("end run: %v", err)
	}
	return c
}

// grantedAtImplement is the visits to implement granted past its limit as G-1's latest run counts them.
func grantedAtImplement(t *testing.T, c oauthClient) int {
	t.Helper()
	_, granted, err := c.f.store.CountedVisits(t.Context(), latestRun(t, c.f).ID, "implement", "Implement limit reached")
	if err != nil {
		t.Fatalf("counted visits: %v", err)
	}
	return granted
}

func TestGrantReviewRoundTool_RetriesAWorkItemFailedAtItsLimitAndRecordsIt(t *testing.T) {
	t.Parallel()

	// Given G-1 whose run failed with "Implement limit reached", and a connection named "My laptop" given
	// grant_review_round
	c := newGrantServer(t, "Implement limit reached")
	token := c.connectWith([]string{"grant_review_round"})

	// When it grants G-1 a review round
	result := c.callWith(token, "grant_review_round", `{"ref":"G-1","reason":"One more round finishes it"}`)

	// Then the answer names implement, G-1 has a queued run with one more visit granted at implement, and its history
	// holds one entry with the connection's name and reason
	var answer struct {
		Station string `json:"station"`
	}
	answerOf(t, "grant_review_round", result, &answer)
	if answer.Station != "implement" {
		t.Errorf("station = %q, want implement", answer.Station)
	}
	if r := latestRun(t, c.f); r.Status != factory.RunQueued {
		t.Errorf("latest run %+v, want queued", r)
	}
	if granted := grantedAtImplement(t, c); granted != 1 {
		t.Errorf("granted = %d, want 1", granted)
	}
	want := []string{"via My laptop: granted review round — One more round finishes it"}
	if diff := cmp.Diff(want, historyTexts(t, c.f)); diff != "" {
		t.Errorf("history (-want +got):\n%s", diff)
	}
}

func TestGrantReviewRoundTool_RefusesAWorkItemThatFailedForAnotherReasonAndRecordsNothing(t *testing.T) {
	t.Parallel()

	// Given G-1 whose run failed because claude exited 1, and a connection given grant_review_round
	c := newGrantServer(t, "claude exited 1")
	token := c.connectWith([]string{"grant_review_round"})

	// When it grants G-1 a review round
	result := c.callWith(token, "grant_review_round", `{"ref":"G-1","reason":"One more round finishes it"}`)

	// Then the call answers a tool error saying G-1 is not at a review limit, its run stays failed with no grant, and
	// it has no history
	if !result.IsError || !strings.Contains(result.Content[0].Text, "G-1 is not at a review limit") {
		t.Errorf("grant_review_round = %+v, want a tool error saying G-1 is not at a review limit", result)
	}
	if r := latestRun(t, c.f); r.Status != factory.RunFailed {
		t.Errorf("latest run %+v, want still failed", r)
	}
	if granted := grantedAtImplement(t, c); granted != 0 {
		t.Errorf("granted = %d, want 0", granted)
	}
	if history := historyOfG1(t, c.f); len(history) != 0 {
		t.Errorf("history = %+v, want none", history)
	}
}

func TestGrantReviewRoundTool_RefusesAWorkItemWhoseRunIsRunningAndRecordsNothing(t *testing.T) {
	t.Parallel()

	// Given G-1 at implement (max_visits 1) with a running run, and a connection given grant_review_round
	c := newLimitServer(t)
	startActivityRun(t, c.f, "G", start)
	token := c.connectWith([]string{"grant_review_round"})

	// When it grants G-1 a review round
	result := c.callWith(token, "grant_review_round", `{"ref":"G-1","reason":"One more round finishes it"}`)

	// Then the call answers a tool error saying its latest run is running, which goes on with no grant, and G-1 has no
	// history
	if !result.IsError || !strings.Contains(result.Content[0].Text, "its latest run is running") {
		t.Errorf("grant_review_round = %+v, want a tool error saying its latest run is running", result)
	}
	if r := latestRun(t, c.f); r.Status != factory.RunRunning {
		t.Errorf("latest run %+v, want still running", r)
	}
	if granted := grantedAtImplement(t, c); granted != 0 {
		t.Errorf("granted = %d, want 0", granted)
	}
	if history := historyOfG1(t, c.f); len(history) != 0 {
		t.Errorf("history = %+v, want none", history)
	}
}
