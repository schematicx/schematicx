package engine

import (
	"cmp"
	"context"
	"fmt"

	"github.com/schematicx/schematicx/internal/runner"
)

// runnerPlaces is what one runner announced and how many of its places runs hold.
type runnerPlaces struct {
	offered, held int
	// unavailable is, by provider, why the runner cannot start that provider's program.
	unavailable map[string]string
}

// heldPlace is the place one run holds on a runner, from its start to its end.
type heldPlace struct {
	holder string
}

// Announce records that the runner holder takes runs' turns as jobs, at most a.Places runs at once, and cannot start
// the programs of a.Unavailable's providers, and wakes the engine so waiting work can start on it. A later
// announcement of holder replaces the earlier one; runs already holding more places keep them until they end. Places
// below 1 are refused.
func (r *Engine) Announce(_ context.Context, holder string, a runner.Announcement) error {
	if a.Places < 1 {
		return fmt.Errorf("announce runner %s: %d places, want at least 1", holder, a.Places)
	}
	r.mu.Lock()
	if r.runners == nil {
		r.runners = map[string]*runnerPlaces{}
	}
	p := r.runners[holder]
	if p == nil {
		p = &runnerPlaces{}
		r.runners[holder] = p
	}
	p.offered = a.Places
	p.unavailable = a.Unavailable
	r.mu.Unlock()
	r.actions.notify()
	r.Wake()
	return nil
}

// placeFree reports whether some runner has a place no run holds.
func (r *Engine) placeFree() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range r.runners {
		if p.held < p.offered {
			return true
		}
	}
	return false
}

// placeFreeFor reports whether a run of the work item ref can take a place: on the announced runner that has ref's
// folders when there is one, which holds its checkouts, else on any runner.
func (r *Engine) placeFreeFor(ref string) bool {
	r.mu.Lock()
	if holder, ok := r.refHolders[ref]; ok {
		if p := r.runners[holder]; p != nil {
			defer r.mu.Unlock()
			return p.held < p.offered
		}
	}
	r.mu.Unlock()
	return r.placeFree()
}

// takePlace gives run runID of the work item ref a place on the announced runner that has ref's folders, or else on
// the runner with the most free places, the first by name among equal ones, and returns the function that frees it.
// Its turns' jobs go to that runner only, and so do ref's actions from now on. Without any runner announced the run
// holds no place and its jobs go to none.
func (r *Engine) takePlace(runID int64, ref string) (release func()) {
	defer r.actions.notify()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.working++
	r.started++
	holder := r.refHolders[ref]
	best := r.runners[holder]
	if best == nil {
		holder = ""
		for name, p := range r.runners {
			if best == nil {
				holder, best = name, p
				continue
			}
			if c := cmp.Compare(p.offered-p.held, best.offered-best.held); c > 0 || (c == 0 && name < holder) {
				holder, best = name, p
			}
		}
	}
	place := &heldPlace{holder: holder}
	if best != nil {
		best.held++
		if r.refHolders == nil {
			r.refHolders = map[string]string{}
		}
		r.refHolders[ref] = holder
	}
	if r.placesHeld == nil {
		r.placesHeld = map[int64]*heldPlace{}
	}
	r.placesHeld[runID] = place
	return func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.working--
		if best != nil {
			best.held--
		}
		// A run started again, as a spawner collecting its spawns, may hold a new place before this one is freed.
		if r.placesHeld[runID] == place {
			delete(r.placesHeld, runID)
		}
	}
}

// unavailable is why the runner where run runID holds its place cannot start provider's program, as it announced; ""
// when it can or the run holds no runner's place.
func (r *Engine) unavailable(runID int64, provider string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	place := r.placesHeld[runID]
	if place == nil {
		return ""
	}
	if p := r.runners[place.holder]; p != nil {
		return p.unavailable[provider]
	}
	return ""
}

// runsOn returns the ids of the runs holding a place on the runner holder.
func (r *Engine) runsOn(holder string) []int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	var ids []int64
	for id, p := range r.placesHeld {
		if p.holder == holder {
			ids = append(ids, id)
		}
	}
	return ids
}
