package gateway

import (
	"sync"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
)

// runGrants are the grants of the runs that are running, by run id, kept in memory only, with what each run learnt
// through the gateway since its grant.
type runGrants struct {
	now func() time.Time

	mu      sync.Mutex
	byRun   map[int64]factory.RunGrant
	reached map[int64]*runReach
	// ended are the runs whose grant ended since the gateway started and that were not granted again since.
	ended map[int64]bool
}

// runReach is what the gateway answered a run that its later actions may name: the PRs it opened or found on its
// branch, the review threads of its PR and the issues it created or listed as its ticket's sub-issues.
type runReach struct {
	prs     map[int]bool
	threads map[string]bool
	issues  map[int]bool
}

func newRunGrants(now func() time.Time) *runGrants {
	if now == nil {
		now = time.Now
	}
	return &runGrants{
		now: now, byRun: map[int64]factory.RunGrant{}, reached: map[int64]*runReach{},
		ended: map[int64]bool{},
	}
}

// grant replaces run grant.RunID's grant with grant, forgetting what the run learnt under the earlier one.
func (g *runGrants) grant(grant factory.RunGrant) {
	grant.Tools = append([]string(nil), grant.Tools...)
	g.mu.Lock()
	defer g.mu.Unlock()
	g.byRun[grant.RunID] = grant
	delete(g.ended, grant.RunID)
	g.reached[grant.RunID] = &runReach{prs: map[int]bool{}, threads: map[string]bool{}, issues: map[int]bool{}}
}

// end removes run runID's grant and notes that it ended.
func (g *runGrants) end(runID int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.byRun, runID)
	delete(g.reached, runID)
	g.ended[runID] = true
}

// unknown reports whether run runID has no grant, ended or not, and no end since the gateway started, as a run granted
// before the gateway started again.
func (g *runGrants) unknown(runID int64) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	_, granted := g.byRun[runID]
	return !granted && !g.ended[runID]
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

// knows reports what of run runID's reach answers; false for a run without a grant.
func (g *runGrants) knows(runID int64, what func(*runReach) bool) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	reach, ok := g.reached[runID]
	return ok && what(reach)
}

// learn adds to run runID's reach with add; a run without a grant learns nothing.
func (g *runGrants) learn(runID int64, add func(*runReach)) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if reach, ok := g.reached[runID]; ok {
		add(reach)
	}
}
