package gateway

import (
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

// keptGrant is how a run's grant is kept in its file. An empty file is a run whose grant ended: emptying a file needs
// no free space and no write access to its folder, so an end is kept where a new file could not be written.
type keptGrant struct {
	Grant      factory.RunGrant `json:"grant"`
	PRs        []int            `json:"prs"`
	Threads    []string         `json:"threads"`
	Created    []int            `json:"created"`
	CreatedIDs []int64          `json:"createdIDs"`
	Listed     []int            `json:"listed"`
	ListedIDs  []int64          `json:"listedIDs"`
}

// newRunGrants are the grants kept in dir, made when it is missing.
func newRunGrants(now func() time.Time, dir string) (*runGrants, error) {
	if now == nil {
		now = time.Now
	}
	g := &runGrants{
		now: now, dir: dir, byRun: map[int64]factory.RunGrant{}, reached: map[int64]*runReach{},
		ended: map[int64]bool{},
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("read the runs' grants: %w", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read the runs' grants: %w", err)
	}
	for _, e := range entries {
		id, err := strconv.ParseInt(strings.TrimSuffix(e.Name(), ".json"), 10, 64)
		if err != nil || id <= 0 || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name())) //nolint:gosec // the gateway's own file in its home folder
		if err != nil {
			return nil, fmt.Errorf("read the runs' grants: %w", err)
		}
		if len(data) == 0 {
			g.ended[id] = true
			continue
		}
		var k keptGrant
		if err := json.Unmarshal(data, &k); err != nil {
			return nil, fmt.Errorf("read the grant of run %d: %w", id, err)
		}
		g.byRun[id] = k.Grant
		g.reached[id] = &runReach{
			prs: setOf(k.PRs), threads: setOf(k.Threads), created: setOf(k.Created), createdIDs: setOf(k.CreatedIDs),
			listed: setOf(k.Listed), listedIDs: setOf(k.ListedIDs),
		}
	}
	return g, nil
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
	f, err := os.CreateTemp(g.dir, ".grant-*")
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
// grant it holds, and fails with errRunEnded for a run whose grant ended.
func (g *runGrants) renew(grant factory.RunGrant) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.ended[grant.RunID] {
		return errRunEnded
	}
	if _, ok := g.byRun[grant.RunID]; ok {
		return nil
	}
	return g.publish(grant)
}

// publish puts grant in g, once it is kept in its file; g.mu is held.
func (g *runGrants) publish(grant factory.RunGrant) error {
	grant.Tools = append([]string(nil), grant.Tools...)
	reach := newRunReach()
	if err := g.write(grant, reach); err != nil {
		return err
	}
	g.byRun[grant.RunID] = grant
	g.reached[grant.RunID] = reach
	delete(g.ended, grant.RunID)
	return nil
}

// end removes run runID's grant and notes that it ended, emptying the run's file; a run with no file gets an empty one.
// The run's grant is refused from then on also when its file cannot be emptied, until the gateway starts again.
func (g *runGrants) end(runID int64) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.endLocked(runID)
}

// endAll ends every grant g holds as end does.
func (g *runGrants) endAll() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	var errs []error
	for _, id := range slices.Sorted(maps.Keys(g.byRun)) {
		errs = append(errs, g.endLocked(id))
	}
	return errors.Join(errs...)
}

// endLocked is end with g.mu held.
func (g *runGrants) endLocked(runID int64) error {
	delete(g.byRun, runID)
	delete(g.reached, runID)
	g.ended[runID] = true
	err := os.Truncate(g.path(runID), 0)
	if errors.Is(err, fs.ErrNotExist) {
		err = os.WriteFile(g.path(runID), nil, 0o600)
	}
	if err != nil {
		return fmt.Errorf("keep the end of run %d: %w", runID, err)
	}
	return nil
}

// unknown reports whether run runID has no grant, ended or not, and no end, as a run granted before the gateway's file
// of grants was lost.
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
