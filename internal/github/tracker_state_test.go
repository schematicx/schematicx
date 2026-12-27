package github_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/ticket"
)

// openIssue puts acme/widgets#7, open and carrying labels, into fake.
func openIssue(fake *issueGitHub, labels ...string) {
	issue := issueJSON(7, labels...)
	issue["state"] = "open"
	fake.put("acme/widgets#7", issue, nil)
}

func TestIssueTrackerSetState_AddsTheNewStationsLabelThenRemovesTheOldOne(t *testing.T) {
	// Given acme/widgets#7, open, labelled factory:g and factory:build
	tracker, fake := newIssueTracker(t)
	openIssue(fake, "factory:g", "factory:build")

	// When setting #7 in progress, moved from build to review
	err := tracker.SetState(t.Context(), "acme/widgets#7",
		ticket.StateChange{State: factory.InProgress, Factory: "g", From: "build", To: "review"})
	if err != nil {
		t.Fatal(err)
	}

	// Then factory:review is added and factory:build removed, in that order, and the issue stays open
	want := []string{"add factory:review to acme/widgets#7", "remove factory:build from acme/widgets#7"}
	if diff := cmp.Diff(want, fake.written()); diff != "" {
		t.Errorf("writes (-want +got):\n%s", diff)
	}
}

func TestIssueTrackerSetState_AnAdmissionOnlyAddsTheStartStationsLabel(t *testing.T) {
	// Given acme/widgets#7, open, labelled factory:g and ready
	tracker, fake := newIssueTracker(t)
	openIssue(fake, "factory:g", "ready")

	// When setting #7 in progress, admitted at build
	err := tracker.SetState(t.Context(), "acme/widgets#7", ticket.StateChange{State: factory.InProgress, Factory: "g", To: "build"})
	if err != nil {
		t.Fatal(err)
	}

	// Then only factory:build is added
	if diff := cmp.Diff([]string{"add factory:build to acme/widgets#7"}, fake.written()); diff != "" {
		t.Errorf("writes (-want +got):\n%s", diff)
	}
}

func TestIssueTrackerSetState_AMoveToEndAddsFactoryDone(t *testing.T) {
	// Given acme/widgets#7, open, labelled factory:g and factory:review
	tracker, fake := newIssueTracker(t)
	openIssue(fake, "factory:g", "factory:review")

	// When setting #7 in progress, moved from review to end
	err := tracker.SetState(t.Context(), "acme/widgets#7",
		ticket.StateChange{State: factory.InProgress, Factory: "g", From: "review", To: ticket.EndStation})
	if err != nil {
		t.Fatal(err)
	}

	// Then the issue carries factory:done and factory:g
	if diff := cmp.Diff([]string{github.DoneLabel, "factory:g"}, fake.labelsOn("acme/widgets#7")); diff != "" {
		t.Errorf("labels (-want +got):\n%s", diff)
	}
}

func TestIssueTrackerSetState_AMoveBackToTheSameStationKeepsItsLabel(t *testing.T) {
	// Given acme/widgets#7, open, labelled factory:build
	tracker, fake := newIssueTracker(t)
	openIssue(fake, "factory:build")

	// When setting #7 in progress, moved from build to build
	err := tracker.SetState(t.Context(), "acme/widgets#7",
		ticket.StateChange{State: factory.InProgress, Factory: "g", From: "build", To: "build"})
	if err != nil {
		t.Fatal(err)
	}

	// Then factory:build is added and not removed
	if diff := cmp.Diff([]string{"add factory:build to acme/widgets#7"}, fake.written()); diff != "" {
		t.Errorf("writes (-want +got):\n%s", diff)
	}
}

func TestIssueTrackerSetState_TriesEveryCallAndNamesEachFailingLabel(t *testing.T) {
	// Given acme/widgets#7 and a GitHub failing every write
	tracker, fake := newIssueTracker(t)
	openIssue(fake, "factory:build")
	fake.failWrites = true

	// When setting #7 in progress, moved from build to review
	err := tracker.SetState(t.Context(), "acme/widgets#7",
		ticket.StateChange{State: factory.InProgress, Factory: "g", From: "build", To: "review"})

	// Then both calls were tried and the error names each label
	if len(fake.written()) != 2 {
		t.Errorf("writes = %q, want an add and a remove", fake.written())
	}
	for _, label := range []string{"factory:review", "factory:build"} {
		if err == nil || !strings.Contains(err.Error(), label) {
			t.Errorf("SetState = %v, want an error naming %s", err, label)
		}
	}
}

func TestIssueTrackerSetState_ARemovalGitHubAnswers404IsNoError(t *testing.T) {
	// Given acme/widgets#7, open, without the label factory:build
	tracker, fake := newIssueTracker(t)
	openIssue(fake, "factory:g")

	// When setting #7 in progress, moved from build to review
	err := tracker.SetState(t.Context(), "acme/widgets#7",
		ticket.StateChange{State: factory.InProgress, Factory: "g", From: "build", To: "review"})
	// Then it answers no error
	if err != nil {
		t.Errorf("SetState = %v, want nil", err)
	}
}

func TestIssueTrackerSetState_RemovesTheTriggerLabel(t *testing.T) {
	// Given acme/widgets#7, open, labelled factory:g, factory:ready and factory:b
	tracker, fake := newIssueTracker(t)
	openIssue(fake, "factory:g", "factory:ready", "factory:b")

	// When setting #7 in progress, moved from b to end, with trigger factory:ready
	err := tracker.SetState(t.Context(), "acme/widgets#7", ticket.StateChange{
		State: factory.InProgress, Factory: "g", From: "b", To: ticket.EndStation, Trigger: "factory:ready",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Then the issue carries factory:done and factory:g only
	if diff := cmp.Diff([]string{github.DoneLabel, "factory:g"}, fake.labelsOn("acme/widgets#7")); diff != "" {
		t.Errorf("labels (-want +got):\n%s", diff)
	}
}

func TestIssueTrackerSetState_KeepsATriggerThatIsAlsoTheDoneOrFactoryLabel(t *testing.T) {
	for _, trigger := range []string{github.DoneLabel, "factory:g"} {
		t.Run(trigger, func(t *testing.T) {
			// Given acme/widgets#7, open, labelled factory:g, factory:a and the trigger
			tracker, fake := newIssueTracker(t)
			labels := []string{"factory:g", "factory:a"}
			if !slices.Contains(labels, trigger) {
				labels = append(labels, trigger)
			}
			openIssue(fake, labels...)

			// When setting #7 in progress, moved from a to end, with the trigger
			err := tracker.SetState(t.Context(), "acme/widgets#7", ticket.StateChange{
				State: factory.InProgress, Factory: "g", From: "a", To: ticket.EndStation, Trigger: trigger,
			})
			if err != nil {
				t.Fatal(err)
			}

			// Then the issue still carries factory:done and factory:g
			if diff := cmp.Diff([]string{github.DoneLabel, "factory:g"}, fake.labelsOn("acme/widgets#7")); diff != "" {
				t.Errorf("labels (-want +got):\n%s", diff)
			}
		})
	}
}

func TestIssueTrackerSetState_DoneClosesTheIssueWithItsReason(t *testing.T) {
	for _, reason := range []ticket.DoneReason{ticket.Completed, ticket.NotPlanned} {
		t.Run(string(reason), func(t *testing.T) {
			// Given acme/widgets#7, open
			tracker, fake := newIssueTracker(t)
			openIssue(fake, "factory:g")

			// When setting #7 done for the reason
			err := tracker.SetState(t.Context(), "acme/widgets#7", ticket.StateChange{State: factory.Done, Reason: reason})
			if err != nil {
				t.Fatal(err)
			}

			// Then #7 was closed with that reason and no label was written
			want := []string{"close acme/widgets#7 as " + string(reason)}
			if diff := cmp.Diff(want, fake.written()); diff != "" {
				t.Errorf("writes (-want +got):\n%s", diff)
			}
		})
	}
}
