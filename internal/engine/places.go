package engine

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/runner"
)

// runnerPlaces is what one runner announced and how many of its places runs hold.
type runnerPlaces struct {
	offered, held int
	// draining is that the runner takes no new run's place, while the runs holding its places keep them.
	draining bool
	// session is the runner's session that sent its last announcement taken.
	session string
	// unavailable is, by provider, why the runner cannot start that provider's program.
	unavailable map[string]string
}

// heldPlace is the place one run holds on a runner, from its start to its end.
type heldPlace struct {
	holder string
}

// Announce records that the runner holder takes runs' turns as jobs, at most a.Places runs at once, and cannot start
// the programs of a.Unavailable's providers, and wakes the engine so waiting work can start on it. A later
// announcement of holder replaces the earlier one; runs already holding more places keep them until they end. While
// a.Draining, holder takes no new run's place, also for a work item whose folders it has, which then waits; the runs
// holding its places keep them, and their turns' jobs and actions still go to it. Once a.Session announced itself
// draining, its announcements without draining are ignored: they were sent earlier and reached the engine late, and
// only a new session ends the drain. Places below 1 are refused.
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
		// A run Recover went on with may hold a place on holder before holder announces itself to this engine.
		p = &runnerPlaces{held: r.placesOnLocked(holder)}
		r.runners[holder] = p
	}
	if p.draining && !a.Draining && a.Session != "" && a.Session == p.session {
		r.mu.Unlock()
		return nil
	}
	p.session = a.Session
	p.offered = a.Places
	p.unavailable = a.Unavailable
	p.draining = a.Draining
	r.mu.Unlock()
	r.actions.notify()
	r.Wake()
	return nil
}

// HeldPlaces answers how many runs hold a place on the runner holder, counting as one each clean-up of a run's folders
// going there, so that a draining runner does not stop before the folders of its last runs are cleaned up; 0 for a
// holder that never announced itself.
func (r *Engine) HeldPlaces(_ context.Context, holder string) (int, error) {
	// r.mu is held through the clean-ups' read: a run's end marks its clean-ups going before it frees its place under
	// r.mu, so the count sees one or the other, never neither.
	r.mu.Lock()
	defer r.mu.Unlock()
	refs := r.cleanups.goingRefs()
	if r.afterHeldCleanupsRead != nil {
		r.afterHeldCleanupsRead()
	}
	p := r.runners[holder]
	if p == nil {
		return 0, nil
	}
	held := p.held
	for _, ref := range refs {
		if r.refHolders[ref] == holder {
			held++
		}
	}
	return held, nil
}

// placeFree reports whether some runner has a place a new run can take.
func (r *Engine) placeFree() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range r.runners {
		if p.free() > 0 {
			return true
		}
	}
	return false
}

// free is how many places a new run can take on the runner: none while it drains.
func (p *runnerPlaces) free() int {
	if p.draining {
		return 0
	}
	return max(p.offered-p.held, 0)
}

// someProviderUnrunnable reports whether some provider's program is announced unavailable by every announced runner.
func (r *Engine) someProviderUnrunnable() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range r.runners {
		for provider := range p.unavailable {
			if r.noRunnerCanRun(provider) {
				return true
			}
		}
	}
	return false
}

// noRunnerCanRun reports whether every announced runner announced provider's program unavailable; r.mu is held.
func (r *Engine) noRunnerCanRun(provider string) bool {
	for _, p := range r.runners {
		if p.canRun(provider) {
			return false
		}
	}
	return true
}

// placeFreeFor reports whether a run of the work item ref at a station running on provider can take a place: on the
// announced runner that has ref's folders when there is one and it can start provider's program, as it holds ref's
// checkouts, else on any runner that can. When runners are announced and none can start provider's program, it
// reports true too: the run then starts and fails with why, rather than waiting for a runner that may never come.
func (r *Engine) placeFreeFor(ref, provider string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if p := r.runners[r.refHolders[ref]]; p != nil && p.canRun(provider) {
		return p.free() > 0
	}
	capable := false
	for _, p := range r.runners {
		if !p.canRun(provider) {
			continue
		}
		capable = true
		if p.free() > 0 {
			return true
		}
	}
	return !capable && len(r.runners) > 0
}

// canRun reports whether the runner did not announce provider's program unavailable.
func (p *runnerPlaces) canRun(provider string) bool {
	_, ok := p.unavailable[provider]
	return !ok
}

// placeReservation is a place on a runner kept for a run from before its admission until takePlace gives it the place
// or cancel frees it, so a runner that begins draining meanwhile counts it held and does not stop under it.
type placeReservation struct {
	holder string
	// runner is nil when no announced runner can start the run's provider's program.
	runner *runnerPlaces
	done   bool
}

// reservePlace keeps a place for a run of the work item ref at a station running on provider where placeFreeFor finds
// one: on the runner that has ref's folders when it can start provider's program, else on the one that can with the
// most free places, the first by name among equal ones. When runners are announced and none can start provider's
// program it answers a reservation of no runner, as the run then starts and fails with why. It answers false when no
// place is free.
func (r *Engine) reservePlace(ref, provider string) (*placeReservation, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	holder := r.refHolders[ref]
	best := r.runners[holder]
	if best == nil || !best.canRun(provider) {
		holder, best = "", nil
		capable := false
		for name, p := range r.runners {
			if !p.canRun(provider) {
				continue
			}
			capable = true
			if p.free() == 0 {
				continue
			}
			if best == nil {
				holder, best = name, p
				continue
			}
			if c := cmp.Compare(p.free(), best.free()); c > 0 || (c == 0 && name < holder) {
				holder, best = name, p
			}
		}
		if best == nil {
			if !capable && len(r.runners) > 0 {
				return &placeReservation{}, true
			}
			return nil, false
		}
	}
	if best.free() == 0 {
		return nil, false
	}
	best.held++
	return &placeReservation{holder: holder, runner: best}, true
}

// cancelReservation frees the place res reserved unless takePlace took it.
func (r *Engine) cancelReservation(res *placeReservation) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !res.done && res.runner != nil {
		res.runner.held--
	}
	res.done = true
}

// takePlace gives run runID of the work item ref the place res reserved and returns the function that frees it. Its
// turns' jobs go to that runner only, and so do ref's actions from now on. A reservation of no runner holds no place,
// and the run's jobs go to none.
func (r *Engine) takePlace(runID int64, ref string, res *placeReservation) (release func()) {
	defer r.actions.notify()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.working++
	r.started++
	res.done = true
	best := res.runner
	place := &heldPlace{holder: res.holder}
	if best != nil {
		if r.refHolders == nil {
			r.refHolders = map[string]string{}
		}
		r.refHolders[ref] = res.holder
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

// cannotRun is why the announced runner holder cannot start provider's program, or "" when it can.
func (r *Engine) cannotRun(holder, provider string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	p := r.runners[holder]
	if p == nil || p.canRun(provider) {
		return ""
	}
	return fmt.Sprintf("runner %s cannot run %s: %s", holder, providerTitle(provider), p.unavailable[provider])
}

// unavailable is why run runID cannot start provider's program: when it holds no runner's place while runners are
// announced, that no runner can, with each runner's reason; when its runner announced provider unavailable after the
// run took its place, that runner's reason. "" when it can or no runner is announced.
func (r *Engine) unavailable(runID int64, provider string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	place := r.placesHeld[runID]
	if place != nil {
		if p := r.runners[place.holder]; p != nil {
			return p.unavailable[provider]
		}
	}
	if len(r.runners) == 0 {
		return ""
	}
	names := slices.Sorted(maps.Keys(r.runners))
	reasons := make([]string, 0, len(names))
	for _, name := range names {
		if reason := r.runners[name].unavailable[provider]; reason != "" {
			reasons = append(reasons, name+": "+reason)
		}
	}
	text := "no runner can run " + providerTitle(provider)
	if len(reasons) > 0 {
		text += "; " + strings.Join(reasons, "; ")
	}
	return text
}

// providerTitle is how messages name provider's CLI.
func providerTitle(provider string) string {
	switch provider {
	case factory.ProviderClaude:
		return "Claude"
	case factory.ProviderCodex:
		return "Codex"
	}
	return provider
}

// providerAt is the provider the station of the factory factoryKey runs on; Claude's for a station the definition no
// longer has.
func (r *Engine) providerAt(factoryKey, station string) string {
	_, st, _ := r.findStation(factoryKey, station)
	return st.RunsOn()
}

// placesOnLocked is how many runs hold a place on the runner holder; r.mu is held.
func (r *Engine) placesOnLocked(holder string) int {
	n := 0
	for _, p := range r.placesHeld {
		if p.holder == holder {
			n++
		}
	}
	return n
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

// holdReattachedPlace gives run runID of the work item ref, which Recover went on with, a place on the runner holder,
// which holds its job, and returns the function that frees it. The runner need not have announced itself: the place
// sends the run's later turns and ref's actions to it, counts as working, and takes one of its places once it
// announces itself.
func (r *Engine) holdReattachedPlace(runID int64, ref, holder string) (release func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.working++
	if p := r.runners[holder]; p != nil {
		p.held++
	}
	if r.refHolders == nil {
		r.refHolders = map[string]string{}
	}
	r.refHolders[ref] = holder
	if r.placesHeld == nil {
		r.placesHeld = map[int64]*heldPlace{}
	}
	place := &heldPlace{holder: holder}
	r.placesHeld[runID] = place
	return func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.working--
		if p := r.runners[holder]; p != nil {
			p.held--
		}
		if r.placesHeld[runID] == place {
			delete(r.placesHeld, runID)
		}
	}
}

// forgetRefHolder stops sending the work item ref's actions to holder, a runner that did not come back, so they go
// to whichever runner is announced.
func (r *Engine) forgetRefHolder(ref, holder string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.refHolders[ref] == holder {
		delete(r.refHolders, ref)
	}
}
