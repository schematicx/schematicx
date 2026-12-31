package engine_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/gateway"
	"github.com/schematicx/schematicx/internal/github"
)

// lostUpdateAnswer is Pulls whose answer to each branch update is lost on its way back from the gateway; GitHub
// carries the update out only when reached is set.
type lostUpdateAnswer struct {
	engine.Pulls
	reached bool
}

func (l lostUpdateAnswer) UpdatePullRequestBranch(ctx context.Context, repo string, number int,
	expectedHeadSHA string,
) (github.UpdateAnswer, error) {
	if l.reached {
		if _, err := l.Pulls.UpdatePullRequestBranch(ctx, repo, number, expectedHeadSHA); err != nil {
			return github.UpdateAnswer{}, err
		}
	}
	return github.UpdateAnswer{}, &gateway.OutcomeUnknownError{
		Method: http.MethodPut, Path: "/gateway/v1/repos/acme/widgets/pulls/5/update-branch", Err: io.ErrUnexpectedEOF,
	}
}

func branchUpdatedEvents(t *testing.T, f fixture, runID int64) []factory.EventData {
	t.Helper()
	entries, err := f.store.RunEntries(t.Context(), runID)
	if err != nil {
		t.Fatalf("entries of run %d: %v", runID, err)
	}
	var events []factory.EventData
	for _, e := range entries {
		if e.Kind != factory.KindEvent {
			continue
		}
		var data factory.EventData
		if err := json.Unmarshal(e.Data, &data); err != nil {
			t.Fatalf("event entry %s: %v", e.Data, err)
		}
		if data.Event == factory.EventBranchUpdated {
			events = append(events, data)
		}
	}
	return events
}

func TestMergePR_HoldsTheWorkItemWhenGitHubUpdatedTheBranchButTheGatewaysAnswerWasLost(t *testing.T) {
	t.Parallel()

	// Given PR #5 at head abc, behind its base, and GitHub updating its branch while the gateway's answer is lost
	gh := &mergeGitHub{}
	f := behindFixture(t, gh)
	f.engine.Pulls = lostUpdateAnswer{Pulls: f.engine.Pulls, reached: true}

	// When the agent calls merge_pr and ends its turn
	answer := mergeRunOnce(t, f)

	// Then G-1 is held for the checks after the update, with the update recorded for head abc
	if !answer.IsError || answer.Content[0].Text != updateHold {
		t.Errorf("answer = %+v, want the error %q", answer, updateHold)
	}
	assertHeldForSettled(t, f)
	d := detail(t, f.store)
	if d.Run == nil || d.Run.Finish.Short != "waits for checks after update" {
		t.Fatalf("run = %+v, want one done with the short %q", d.Run, "waits for checks after update")
	}
	events := branchUpdatedEvents(t, f, d.Run.ID)
	if diff := cmp.Diff([]string{"abc"}, heads(events)); diff != "" {
		t.Errorf("heads of branch updates recorded (-want +got):\n%s", diff)
	}
}

func TestMergePR_RefusesWithoutAHoldWhenALostUpdateNeverReachedGitHub(t *testing.T) {
	t.Parallel()

	// Given PR #5 at head abc, behind its base, and an update that never reaches GitHub, its answer lost
	gh := &mergeGitHub{}
	f := behindFixture(t, gh)
	f.engine.Pulls = lostUpdateAnswer{Pulls: f.engine.Pulls}

	// When the agent calls merge_pr
	answer := mergeRunOnce(t, f)

	// Then it is refused saying the branch was not updated, G-1 is not held, and no update is recorded
	want := "pull request #5 was not updated: GitHub's answer to the update of its branch was lost, and its branch " +
		"was not updated when read after it; nothing was merged. Call merge_pr again, which reads the PR first. " +
		"Do not work around this."
	if !answer.IsError || answer.Content[0].Text != want {
		t.Errorf("answer = %+v, want the error %q", answer, want)
	}
	d := detail(t, f.store)
	if d.WaitFor != "" {
		t.Errorf("G-1 waits for %q, want no wait", d.WaitFor)
	}
	if d.Run == nil {
		t.Fatal("G-1 has no run")
	}
	if events := branchUpdatedEvents(t, f, d.Run.ID); len(events) != 0 {
		t.Errorf("branch updates recorded = %+v, want none", events)
	}
	if len(gh.mergesAsked()) != 0 {
		t.Errorf("merges asked = %v, want none", gh.mergesAsked())
	}
}

func heads(events []factory.EventData) []string {
	var hs []string
	for _, e := range events {
		hs = append(hs, e.Head)
	}
	return hs
}
