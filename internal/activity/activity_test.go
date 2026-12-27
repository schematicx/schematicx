package activity_test

import (
	"testing"

	"github.com/schematicx/schematicx/internal/activity"
	"github.com/schematicx/schematicx/internal/factory"
)

func TestEventText_TellsEachKindInASentence(t *testing.T) {
	for _, tc := range []struct {
		name  string
		event activity.Event
		want  string
	}{
		{"moved", activity.Event{Kind: activity.Moved, Station: "build", To: "review"}, "moved from build to review"},
		{
			"failed with a reason",
			activity.Event{Kind: activity.Fail, Station: "build", Reason: "timed out"},
			"failed at build: timed out",
		},
		{
			"failed with a reason over several lines, on one line",
			activity.Event{Kind: activity.Fail, Station: "build", Reason: "codex exited 1: broken\n  trace\n"},
			"failed at build: codex exited 1: broken trace",
		},
		{"failed without a reason", activity.Event{Kind: activity.Fail, Station: "build"}, "failed at build"},
		{"merged", activity.Event{Kind: activity.Merged, PR: 42}, "merged PR #42"},
		{
			"a question, by its first line",
			activity.Event{Kind: activity.Need, Station: "build", Question: "Which label?\nThe issue names two."},
			"Which label?",
		},
		{
			"a hold for a merge",
			activity.Event{Kind: activity.Need, Station: "merge", WaitFor: factory.WaitPRMerged},
			"waits at merge for its PR to be merged",
		},
		{
			"a hold for an approval",
			activity.Event{Kind: activity.Need, Station: "review", WaitFor: factory.WaitPersonApproval},
			"waits at review for your approval of its PR",
		},
		{
			"a hold for a reply",
			activity.Event{Kind: activity.Need, Station: "review", WaitFor: factory.WaitPersonReply},
			"waits at review for your reply on its PR",
		},
		{
			"a hold for approvals on GitHub",
			activity.Event{Kind: activity.Need, Station: "check", WaitFor: factory.WaitGitHubApprovals},
			"waits at check for the approvals its PR needs on GitHub",
		},
		{
			"a hold for an unknown value",
			activity.Event{Kind: activity.Need, Station: "ship", WaitFor: "launch"},
			"waits at ship for launch",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given an event of the kind
			e := tc.event

			// When telling it
			got := e.Text()

			// Then the sentence tells what happened
			if got != tc.want {
				t.Errorf("Text() = %q, want %q", got, tc.want)
			}
		})
	}
}
