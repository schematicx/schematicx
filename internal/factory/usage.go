package factory

// Usage is the tokens a run's result reports, each kind apart: InputTokens holds neither the cache read nor the cache
// creation. codex reports no cache creation.
type Usage struct {
	InputTokens         int64
	OutputTokens        int64
	CacheReadTokens     int64
	CacheCreationTokens int64
}
