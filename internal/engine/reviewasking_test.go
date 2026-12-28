package engine_test

import (
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
)

func TestReviewAskingSilentReviewer_NamesTheReviewerOnlyOnceTheLastTryIsAnIntervalOldWithoutAVerdict(t *testing.T) {
	t.Parallel()

	last := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	tests := []struct {
		name   string
		asking factory.ReviewAsking
		at     time.Time
		want   string
	}{
		{"all tries, the last an interval old", factory.ReviewAsking{Asked: 2, Tries: 2}, last.Add(time.Hour), "alice"},
		{"all tries, the last less than an interval old", factory.ReviewAsking{Asked: 2, Tries: 2}, last.Add(59 * time.Minute), ""},
		{"a try left", factory.ReviewAsking{Asked: 1, Tries: 2}, last.Add(time.Hour), ""},
		{"all tries and a verdict since", factory.ReviewAsking{Asked: 2, Tries: 2, Reviewed: true}, last.Add(time.Hour), ""},
		{"requests without tries", factory.ReviewAsking{Asked: 2}, last.Add(time.Hour), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given the case's asking of alice an hour apart, the last at last
			asking := tt.asking
			asking.Reviewer, asking.Every, asking.LastAsked = "alice", time.Hour, last

			// When asking who is silent at the case's time
			got := asking.SilentReviewer(tt.at)

			// Then it is the case's reviewer
			if got != tt.want {
				t.Errorf("SilentReviewer = %q, want %q", got, tt.want)
			}
		})
	}
}
