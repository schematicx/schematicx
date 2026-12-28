package engine_test

import (
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
)

// conflictingPull is PR #5 as mergePull has it, but with GitHub's mergeable and mergeable_state set to the given values.
func conflictingPull(mergeable any, state string) map[string]any {
	pr := mergePull(branch, "open", false)
	pr["mergeable"], pr["mergeable_state"] = mergeable, state
	return pr
}

func TestCheckWaits_BringsAPRHeldForApprovalBackToTheMergeStationWhenItConflictsWithItsBase(t *testing.T) {
	t.Parallel()

	tests := map[string]map[string]any{
		"not mergeable":           conflictingPull(false, "dirty"),
		"a dirty mergeable state": conflictingPull(nil, "dirty"),
	}
	for name, pull := range tests {
		t.Run(name, func(t *testing.T) {
			// Given G-1 held at implement for a person's approval, and its PR #5 then conflicting with its base
			f, gh := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
			mergeRunOnce(t, f)
			gh.setPull(pull)

			// When the runner checks the waits and runs G-1's next agent, which calls merge_pr
			checkWaits(t, f.runner)
			data := heldEvent(t, f)
			answer := mergeRunOnce(t, f)

			// Then the held run ended with the conflict event of PR #5 and led back to implement under a second
			// agent, whose merge_pr is refused for the conflict and merges nothing
			want := map[string]any{"event": "conflict", "pr": 5.0, "at": now.UTC().Format(time.RFC3339)}
			if diff := cmp.Diff(want, data); diff != "" {
				t.Errorf("event data (-want +got):\n%s", diff)
			}
			if implement := implementVisits(t, f); len(implement) != 2 || implement[0].Next != "implement" ||
				implement[1].Number != 2 {
				t.Errorf("implement visits = %+v, want the held one leading back to implement and a second agent",
					implement)
			}
			if !answer.IsError || !strings.Contains(answer.Content[0].Text, "it has conflicts with its base") {
				t.Errorf("answer = %+v, want an error saying it has conflicts with its base", answer)
			}
			if asked := gh.mergesAsked(); len(asked) != 0 {
				t.Errorf("merges asked = %v, want none", asked)
			}
		})
	}
}

func TestCheckWaits_SettlesAConflictingPRHeldForApprovalAsConflictWhateverElseItsReviewsSay(t *testing.T) {
	t.Parallel()

	tests := map[string]func(f fixture, gh *mergeGitHub){
		"its head approved by a trusted login": func(_ fixture, gh *mergeGitHub) {
			gh.setReviews(ghReview("alice", "APPROVED", "abc"))
		},
		"the reviews read failing": func(_ fixture, gh *mergeGitHub) {
			gh.mu.Lock()
			gh.reviewsDown = true
			gh.mu.Unlock()
		},
		"the review threads read failing": func(_ fixture, gh *mergeGitHub) {
			gh.setReviews(ghReview("alice", "APPROVED", "abc"))
			gh.mu.Lock()
			gh.threadsDown = true
			gh.mu.Unlock()
		},
		"the token's login unknown": func(f fixture, gh *mergeGitHub) {
			f.runner.Trust = github.NewTrust("", []string{"alice"})
			gh.setReviews(ghReview("alice", "APPROVED", "abc"))
		},
	}
	for name, arrange := range tests {
		t.Run(name, func(t *testing.T) {
			// Given G-1 held at implement for a person's approval, its PR #5 then not mergeable, and the case's state
			f, gh := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
			mergeRunOnce(t, f)
			gh.setPull(conflictingPull(false, "dirty"))
			arrange(f, gh)

			// When the runner checks the waits
			checkWaits(t, f.runner)

			// Then the held run ended with the conflict event of PR #5
			want := map[string]any{"event": "conflict", "pr": 5.0, "at": now.UTC().Format(time.RFC3339)}
			if diff := cmp.Diff(want, heldEvent(t, f)); diff != "" {
				t.Errorf("event data (-want +got):\n%s", diff)
			}
		})
	}
}

func TestCheckWaits_KeepsAPRHeldWhileItsMergeabilityIsUnknownAndSettlesAsConflictOnceItIsNot(t *testing.T) {
	t.Parallel()

	// Given G-1 held at implement for a person's approval, and its PR #5 then of unknown mergeability
	f, gh := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
	mergeRunOnce(t, f)
	before := visitsOf(t, f, 1)
	gh.setPull(conflictingPull(nil, "unknown"))

	// When the runner checks the waits, then again once GitHub reports the PR as not mergeable
	checkWaits(t, f.runner)
	held, err := f.store.AgentRun(t.Context(), "G", 1, "implement", 1)
	if err != nil {
		t.Fatalf("read the held run: %v", err)
	}
	visitsWhileUnknown := visitsOf(t, f, 1)
	gh.setPull(conflictingPull(false, "dirty"))
	checkWaits(t, f.runner)

	// Then the first pass left G-1 held with no event entry and no new visit, and the second ended the hold as conflict
	if n := len(held.Entries); n > 0 && held.Entries[n-1].Kind == factory.KindEvent {
		t.Errorf("held run's last entry after the first pass = %+v, want no event entry", held.Entries[n-1])
	}
	if diff := cmp.Diff(before, visitsWhileUnknown); diff != "" {
		t.Errorf("visits after the first pass (-before +after):\n%s", diff)
	}
	want := map[string]any{"event": "conflict", "pr": 5.0, "at": now.UTC().Format(time.RFC3339)}
	if diff := cmp.Diff(want, heldEvent(t, f)); diff != "" {
		t.Errorf("event data (-want +got):\n%s", diff)
	}
}
