package github_test

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/schematicx/schematicx/internal/github"
)

func TestLookFor_FindsWhatGitHubShowsLateInTheThirtySeconds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Given a GitHub that shows the write 25 seconds after its answer was lost
		start := time.Now()
		look := func(context.Context) (bool, error) { return time.Since(start) >= 25*time.Second, nil }

		// When looking for it
		found, err := github.LookFor(t.Context(), 0, look)

		// Then it is found
		if !found || err != nil {
			t.Errorf("LookFor = %t, %v; want it found", found, err)
		}
	})
}

func TestLookFor_EndsWithinThirtySecondsWhenEachLookIsSlow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Given a GitHub that takes 4 seconds to answer each look and never shows the write
		start := time.Now()
		look := func(ctx context.Context) (bool, error) {
			select {
			case <-ctx.Done():
				return false, ctx.Err()
			case <-time.After(4 * time.Second):
				return false, nil
			}
		}

		// When looking for it
		found, err := github.LookFor(t.Context(), 0, look)

		// Then it ends after 30 seconds without it, and without the error of the look cut short
		if took := time.Since(start); found || err != nil || took != 30*time.Second {
			t.Errorf("LookFor = %t, %v after %s; want not found, no error, after 30s", found, err, took)
		}
	})
}

func TestLookFor_AnswersATimeoutWhenItsOnlyLookNeverAnswers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Given a GitHub that never answers a look
		start := time.Now()
		look := func(ctx context.Context) (bool, error) {
			<-ctx.Done()
			return false, ctx.Err()
		}

		// When looking for a write
		found, err := github.LookFor(t.Context(), 0, look)

		// Then it ends after 30 seconds with a timeout, so the write is not taken for missing
		if took := time.Since(start); found || !errors.Is(err, context.DeadlineExceeded) || took != 30*time.Second {
			t.Errorf("LookFor = %t, %v after %s; want a timeout after 30s", found, err, took)
		}
	})
}
