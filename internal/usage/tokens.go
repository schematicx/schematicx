package usage

import (
	"time"
)

// Tokens is the four kinds of tokens one or more agent runs used.
type Tokens struct {
	Input         int64
	CacheCreation int64
	CacheRead     int64
	Output        int64
}

// Weighted is t's tokens weighed by Weighted.
func (t Tokens) Weighted() int64 {
	return Weighted(t.Input, t.CacheCreation, t.CacheRead, t.Output)
}

// Weighted is the tokens as they count against the plan: each kind weighed by its price relative to plain input
// (Anthropic's list prices: cache writes 1.25×, cache reads 0.1×, output 5×), rounded to the nearest whole token, a
// half up. The one place tokens are weighed. Recreates TokenUsage.weighted of the old engine at 723c29a5.
func Weighted(input, cacheCreation, cacheRead, output int64) int64 {
	// In twentieths, every weight is whole, so the sum and its rounding are exact.
	twentieths := 20*input + 25*cacheCreation + 2*cacheRead + 100*output
	return (twentieths + 10) / 20
}

// WeightedByStation is each station's tokens weighed once, its kinds summed first; a station weighing 0 is left out.
func WeightedByStation(tokens map[string]Tokens) map[string]int64 {
	weighted := map[string]int64{}
	for station, t := range tokens {
		if w := t.Weighted(); w > 0 {
			weighted[station] = w
		}
	}
	return weighted
}

// WorkItemRef is the work item a merged pull request came from: its factory, letter and number.
type WorkItemRef struct {
	Factory string
	Letter  string
	Number  int
}

// PullRequestUsage is a measured merged pull request with what its work item's agents spent per station. WorkItem is
// nil, and Tokens empty, when no stored work item has the pull request.
type PullRequestUsage struct {
	Size     PullRequestSize
	WorkItem *WorkItemRef
	Tokens   map[string]Tokens
}

// Range is the half-open span of merge times [From, To); a nil end leaves that side open.
type Range struct {
	From *time.Time
	To   *time.Time
}
