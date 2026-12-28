package sqlite

import (
	"context"
	"fmt"
)

// RunningAgents counts the agents still running, main-line and spawned: running runs, spawned runs with a reply,
// spawners whose spawns have all ended and wait to be collected, and runs waiting on their spawns while one of these or
// a queued spawn is below them, and queued spawns whose spawner is not counted. A spawner whose live spawns all wait
// on a person without a reply is not counted. Each run in active counts too, whatever its status, once.
func (s *Store) RunningAgents(ctx context.Context, active []int64) (int, error) {
	n, err := New(s.reader).CountRunningAgents(ctx, active)
	if err != nil {
		return 0, fmt.Errorf("count running agents: %w", err)
	}
	return int(n), nil
}
