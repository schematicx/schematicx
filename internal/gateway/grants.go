package gateway

import (
	"sync"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
)

// runGrants are the grants of the runs that are running, by run id, kept in memory only.
type runGrants struct {
	now func() time.Time

	mu    sync.Mutex
	byRun map[int64]factory.RunGrant
}

func newRunGrants(now func() time.Time) *runGrants {
	if now == nil {
		now = time.Now
	}
	return &runGrants{now: now, byRun: map[int64]factory.RunGrant{}}
}

// grant replaces run grant.RunID's grant with grant.
func (g *runGrants) grant(grant factory.RunGrant) {
	grant.Tools = append([]string(nil), grant.Tools...)
	g.mu.Lock()
	defer g.mu.Unlock()
	g.byRun[grant.RunID] = grant
}

// end removes run runID's grant; a run with none is left as it is.
func (g *runGrants) end(runID int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.byRun, runID)
}

// live is run runID's grant, unless it ended or its Until has passed.
func (g *runGrants) live(runID int64) (factory.RunGrant, bool) {
	g.mu.Lock()
	grant, ok := g.byRun[runID]
	g.mu.Unlock()
	if !ok || (!grant.Until.IsZero() && !g.now().Before(grant.Until)) {
		return factory.RunGrant{}, false
	}
	return grant, true
}
