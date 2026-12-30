package engine

import (
	"time"

	"github.com/schematicx/schematicx/internal/runner"
)

// ActionTimersFireEarly has the wait for each action of the kind end by before its deadline, as the deadline's cut to
// the millisecond can make it end a moment before the run's own time limit.
func (r *Engine) ActionTimersFireEarly(kind runner.ActionKind, by time.Duration) {
	r.actionTimer = func(k runner.ActionKind, limit time.Duration) *time.Timer {
		if k == kind {
			limit = max(limit-by, 0)
		}
		return time.NewTimer(limit)
	}
}
