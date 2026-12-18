package activity_test

import (
	"testing"

	"github.com/schematicx/schematicx/internal/activity"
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
		{"failed without a reason", activity.Event{Kind: activity.Fail, Station: "build"}, "failed at build"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given an event of the kind
			e := tc.event

			// When telling it
			got := e.Text()

			// Then the sentence names its stations and reason
			if got != tc.want {
				t.Errorf("Text() = %q, want %q", got, tc.want)
			}
		})
	}
}
