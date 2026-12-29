package engine

import (
	"cmp"
	"context"
	"fmt"
)

// runnerPlaces is what one runner announced and how many of its places runs hold.
type runnerPlaces struct {
	offered, held int
}

// heldPlace is the place one run holds on a runner, from its start to its end.
type heldPlace struct {
	holder string
}

// Announce records that the runner holder takes runs' turns as jobs, at most places runs at once, and wakes the engine
// so waiting work can start on them. A later announcement of holder replaces its places; runs already holding more
// keep them until they end. Places below 1 are refused.
func (r *Engine) Announce(_ context.Context, holder string, places int) error {
	if places < 1 {
		return fmt.Errorf("announce runner %s: %d places, want at least 1", holder, places)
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
	p.offered = places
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

// takePlace gives run runID of the work item ref a place on the runner with the most free places, the first by name
// among equal ones, and returns the function that frees it. Its turns' jobs go to that runner only, and so do ref's
// actions from now on. Without any runner announced the run holds no place and its jobs go to none.
func (r *Engine) takePlace(runID int64, ref string) (release func()) {
	defer r.actions.notify()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.working++
	r.started++
	var holder string
	var best *runnerPlaces
	for name, p := range r.runners {
		if best == nil {
			holder, best = name, p
			continue
		}
		if c := cmp.Compare(p.offered-p.held, best.offered-best.held); c > 0 || (c == 0 && name < holder) {
			holder, best = name, p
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
