package usage_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/usage"
)

// Recreates the weighting case of TokenUsageTest of the old engine at 723c29a5.

func TestWeighted_WeighsEachKindByItsPriceRelativeToInput(t *testing.T) {
	// Given 100 input, 1,000 cache creation, 10,000 cache read and 10 output tokens
	input, cacheCreation, cacheRead, output := int64(100), int64(1_000), int64(10_000), int64(10)

	// When weighing them
	got := usage.Weighted(input, cacheCreation, cacheRead, output)

	// Then input counts once, cache creation 1.25 times, cache read 0.1 times and output 5 times
	if want := int64(100 + 1_250 + 1_000 + 50); got != want {
		t.Errorf("weighted = %d, want %d", got, want)
	}
}

func TestWeighted_RoundsAHalfUp(t *testing.T) {
	// Given 2 cache creation tokens and 5 cache read tokens, which weigh 2.5 and 0.5
	// When weighing each
	creation := usage.Weighted(0, 2, 0, 0)
	read := usage.Weighted(0, 0, 5, 0)

	// Then each half rounds up to the next whole token
	if creation != 3 || read != 1 {
		t.Errorf("weighted = %d and %d, want 3 and 1", creation, read)
	}
}

func TestWeighted_RoundsBelowAHalfDown(t *testing.T) {
	// Given 4 cache read tokens, which weigh 0.4
	// When weighing them
	got := usage.Weighted(0, 0, 4, 0)

	// Then they round down to 0
	if got != 0 {
		t.Errorf("weighted = %d, want 0", got)
	}
}

func TestWeightedByStation_WeighsEachStationsSumsAndLeavesOutStationsAtZero(t *testing.T) {
	// Given build with input and output, review with cache creation and a wait station without tokens
	tokens := map[string]usage.Tokens{
		"build":  {Input: 110, CacheRead: 1_000, Output: 2},
		"review": {Input: 1, CacheCreation: 400, Output: 1},
		"merged": {},
	}

	// When weighing them per station
	got := usage.WeightedByStation(tokens)

	// Then build and review hold their weighted sums and merged is left out
	want := map[string]int64{"build": 220, "review": 506}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("weighted (-want +got):\n%s", diff)
	}
}
