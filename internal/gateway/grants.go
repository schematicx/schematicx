package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
)

// runGrants are the grants of the runs that are running, by run id, with what each run learnt through the gateway
// since its grant, and the runs that ended. Each run is kept in a file of its own in dir, so a gateway that starts again
// over dir goes on with them, and what is written for one run never touches another's.
type runGrants struct {
	now func() time.Time
	dir string

	mu      sync.Mutex
	byRun   map[int64]factory.RunGrant
	reached map[int64]*runReach
	// ended are the runs whose grant ended and that were not granted again since.
	ended map[int64]bool
	// restored is what each run whose grant was read from dir learnt, until the engine renews or ends it. A file can
	// hold a grant whose end could not be written, so a read grant is used only once the engine says the run goes on.
	restored map[int64]*runReach
	// restoredUntil is the Until of each restored run's grant.
	restoredUntil map[int64]time.Time
	// owed are the runs whose end could not be written to their file, with their grant's Until, so a later end writes it.
	owed map[int64]time.Time
	// changed is closed and replaced each time a restored run is renewed or ended.
	changed chan struct{}
	// waiting counts the requests waiting on a restored run.
	waiting int
}

// runReach is what the gateway answered a run that its later actions may name: the PRs it opened or found on its
// branch, the review threads of its PR, the issues it created and those it listed as its ticket's sub-issues, by number
// and by GitHub's id.
type runReach struct {
	prs        map[int]bool
	threads    map[string]bool
	created    map[int]bool
	createdIDs map[int64]bool
	listed     map[int]bool
	listedIDs  map[int64]bool
}

func newRunReach() *runReach {
	return &runReach{
		prs: map[int]bool{}, threads: map[string]bool{}, created: map[int]bool{}, createdIDs: map[int64]bool{},
		listed: map[int]bool{}, listedIDs: map[int64]bool{},
	}
}

// keptGrant is how a run's grant is kept in its file. A file that is not JSON is a run whose grant ended: emptying a
// file needs no free space and no write access to its folder, so an end is kept where a new file could not be written.
// An end marker may then hold endedUntilPrefix and its grant's Until, after which the gateway's start removes it.
type keptGrant struct {
	Grant      factory.RunGrant `json:"grant"`
	PRs        []int            `json:"prs"`
	Threads    []string         `json:"threads"`
	Created    []int            `json:"created"`
	CreatedIDs []int64          `json:"createdIDs"`
	Listed     []int            `json:"listed"`
	ListedIDs  []int64          `json:"listedIDs"`
}

// endedUntilPrefix starts an end marker that names when its grant's time limit ended.
const endedUntilPrefix = "ended until "

// tempGrantPrefix starts the name of the file a grant is written to before it replaces the run's file.
const tempGrantPrefix = ".grant-"

// newRunGrants are the grants kept in dir, made when it is missing.
func newRunGrants(now func() time.Time, dir string) (*runGrants, error) {
	if now == nil {
		now = time.Now
	}
	g := &runGrants{
		now: now, dir: dir, byRun: map[int64]factory.RunGrant{}, reached: map[int64]*runReach{},
		ended: map[int64]bool{}, restored: map[int64]*runReach{}, restoredUntil: map[int64]time.Time{},
		owed: map[int64]time.Time{}, changed: make(chan struct{}),
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("read the runs' grants: %w", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read the runs' grants: %w", err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), tempGrantPrefix) {
			// No write is under way before the gateway starts, so the file is one a crash left.
			if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
				return nil, fmt.Errorf("remove a grant's unfinished write: %w", err)
			}
			continue
		}
		id, err := strconv.ParseInt(strings.TrimSuffix(e.Name(), ".json"), 10, 64)
		if err != nil || id <= 0 || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name())) //nolint:gosec // the gateway's own file in its home folder
		if err != nil {
			return nil, fmt.Errorf("read the runs' grants: %w", err)
		}
		if len(data) == 0 || data[0] != '{' {
			until, limited := endedUntil(data)
			if !limited || now().Before(until) {
				g.ended[id] = true
				continue
			}
			// A renewal of the run would carry the same Until, which has passed, so it could not bring the run back.
			if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
				return nil, fmt.Errorf("remove the end of run %d: %w", id, err)
			}
			continue
		}
		var k keptGrant
		if err := json.Unmarshal(data, &k); err != nil {
			return nil, fmt.Errorf("read the grant of run %d: %w", id, err)
		}
		g.restored[id] = &runReach{
			prs: setOf(k.PRs), threads: setOf(k.Threads), created: setOf(k.Created), createdIDs: setOf(k.CreatedIDs),
			listed: setOf(k.Listed), listedIDs: setOf(k.ListedIDs),
		}
		g.restoredUntil[id] = k.Grant.Until
	}
	return g, nil
}

// endedUntil is the Until an end marker's data names, and false when it names none, as a marker whose write was cut off.
func endedUntil(data []byte) (time.Time, bool) {
	text, ok := strings.CutPrefix(string(data), endedUntilPrefix)
	if !ok {
		return time.Time{}, false
	}
	until, err := time.Parse(time.RFC3339Nano, text)
	return until, err == nil
}

func setOf[K comparable](list []K) map[K]bool {
	set := make(map[K]bool, len(list))
	for _, k := range list {
		set[k] = true
	}
	return set
}

func sortedKeys[K int | int64 | string](set map[K]bool) []K { return slices.Sorted(maps.Keys(set)) }

func (g *runGrants) path(runID int64) string {
	return filepath.Join(g.dir, strconv.FormatInt(runID, 10)+".json")
}

// write writes grant and reach to the file of run grant.RunID, replacing it whole.
func (g *runGrants) write(grant factory.RunGrant, reach *runReach) error {
	data, err := json.Marshal(keptGrant{
		Grant: grant, PRs: sortedKeys(reach.prs), Threads: sortedKeys(reach.threads),
		Created: sortedKeys(reach.created), CreatedIDs: sortedKeys(reach.createdIDs),
		Listed: sortedKeys(reach.listed), ListedIDs: sortedKeys(reach.listedIDs),
	})
	if err != nil {
		return fmt.Errorf("keep the grant of run %d: %w", grant.RunID, err)
	}
	f, err := os.CreateTemp(g.dir, tempGrantPrefix+"*")
	if err != nil {
		return fmt.Errorf("keep the grant of run %d: %w", grant.RunID, err)
	}
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(f.Name(), g.path(grant.RunID))
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return fmt.Errorf("keep the grant of run %d: %w", grant.RunID, err)
	}
	return nil
}

// errRunEnded is a renewal of a run whose grant ended.
var errRunEnded = errors.New("the run's grant ended, so it is not renewed")

// grant replaces run grant.RunID's grant with grant, forgetting what the run learnt under the earlier one, once it is
// kept in its file.
func (g *runGrants) grant(grant factory.RunGrant) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.publish(grant)
}

// renew grants run grant.RunID grant as grant does when g holds no grant of it and knows of no end of it, keeps a
// grant it holds, and fails with errRunEnded for a run whose grant ended. A run whose grant was read from dir gets
// grant with what it learnt before.
func (g *runGrants) renew(grant factory.RunGrant) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.ended[grant.RunID] {
		return errRunEnded
	}
	if _, ok := g.byRun[grant.RunID]; ok {
		return nil
	}
	reach, ok := g.restored[grant.RunID]
	if !ok {
		reach = newRunReach()
	}
	return g.publishWith(grant, reach)
}

// publish puts grant in g with nothing learnt, once it is kept in its file; g.mu is held.
func (g *runGrants) publish(grant factory.RunGrant) error {
	return g.publishWith(grant, newRunReach())
}

// publishWith puts grant in g with reach, once it is kept in its file; g.mu is held.
func (g *runGrants) publishWith(grant factory.RunGrant, reach *runReach) error {
	grant.Tools = append([]string(nil), grant.Tools...)
	grant.ReadRepos = append([]string(nil), grant.ReadRepos...)
	if err := g.write(grant, reach); err != nil {
		return err
	}
	g.byRun[grant.RunID] = grant
	g.reached[grant.RunID] = reach
	delete(g.ended, grant.RunID)
	delete(g.owed, grant.RunID)
	g.settle(grant.RunID)
	return nil
}

// settle forgets run runID's restored grant and wakes the requests waiting on it; g.mu is held.
func (g *runGrants) settle(runID int64) {
	if _, ok := g.restored[runID]; !ok {
		return
	}
	delete(g.restored, runID)
	delete(g.restoredUntil, runID)
	close(g.changed)
	g.changed = make(chan struct{})
}

// awaitRestored waits, up to limit or until ctx ends, while run runID's grant was read from dir and the engine has
// neither renewed nor ended it.
func (g *runGrants) awaitRestored(ctx context.Context, runID int64, limit time.Duration) {
	timer := time.NewTimer(limit)
	defer timer.Stop()
	g.mu.Lock()
	g.waiting++
	defer func() {
		g.mu.Lock()
		g.waiting--
		g.mu.Unlock()
	}()
	for {
		_, restored := g.restored[runID]
		changed := g.changed
		g.mu.Unlock()
		if !restored {
			return
		}
		select {
		case <-changed:
		case <-timer.C:
			return
		case <-ctx.Done():
			return
		}
		g.mu.Lock()
	}
}

// waitingOnRestored is the number of requests waiting in awaitRestored.
func (g *runGrants) waitingOnRestored() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.waiting
}

// end removes run runID's grant and notes that it ended, emptying the run's file; a run with no file gets an empty one.
// The run's grant is refused from then on also when its file cannot be emptied, until the gateway starts again.
func (g *runGrants) end(runID int64) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.endLocked(runID)
}

// endAll ends every grant g holds but those of the runs keep, as end does.
func (g *runGrants) endAll(keep []int64) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	var errs []error
	ids := slices.Collect(maps.Keys(g.byRun))
	ids = append(ids, slices.Collect(maps.Keys(g.restored))...)
	ids = append(ids, slices.Collect(maps.Keys(g.owed))...)
	for _, id := range slices.Compact(slices.Sorted(slices.Values(ids))) {
		if slices.Contains(keep, id) {
			continue
		}
		errs = append(errs, g.endLocked(id))
	}
	return errors.Join(errs...)
}

// endLocked is end with g.mu held.
func (g *runGrants) endLocked(runID int64) error {
	until := g.byRun[runID].Until
	if restored, ok := g.restoredUntil[runID]; ok {
		until = restored
	}
	if owed, ok := g.owed[runID]; ok && until.IsZero() {
		until = owed
	}
	delete(g.byRun, runID)
	delete(g.reached, runID)
	g.ended[runID] = true
	g.settle(runID)
	err := os.Truncate(g.path(runID), 0)
	if errors.Is(err, fs.ErrNotExist) {
		err = os.WriteFile(g.path(runID), nil, 0o600)
	}
	if err != nil {
		g.owed[runID] = until
		return fmt.Errorf("keep the end of run %d: %w", runID, err)
	}
	delete(g.owed, runID)
	if !until.IsZero() {
		// Best effort: an empty marker, or one cut off in its write, is kept for good, which refuses no less.
		_ = g.writeEndedUntil(runID, until)
	}
	return nil
}

// writeEndedUntil writes until into run runID's emptied end marker.
func (g *runGrants) writeEndedUntil(runID int64, until time.Time) error {
	f, err := os.OpenFile(g.path(runID), os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	_, err = f.WriteString(endedUntilPrefix + until.UTC().Format(time.RFC3339Nano))
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return err
}

// unknown reports whether run runID has no grant, ended or not, and no end, as a run granted before the gateway's file
// of grants was lost.
func (g *runGrants) unknown(runID int64) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	_, granted := g.byRun[runID]
	return !granted && !g.ended[runID]
}

// kept reports whether g holds a grant of run runID whose Until has not passed, also one read from dir that the engine
// has not renewed yet.
func (g *runGrants) kept(runID int64) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	until := g.byRun[runID].Until
	_, held := g.byRun[runID]
	if _, restored := g.restored[runID]; restored {
		until, held = g.restoredUntil[runID], true
	}
	return held && (until.IsZero() || g.now().Before(until))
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
func (g *runGrants) learn(runID int64, add func(*runReach)) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	reach, ok := g.reached[runID]
	if !ok {
		return nil
	}
	add(reach)
	return g.write(g.byRun[runID], reach)
}
