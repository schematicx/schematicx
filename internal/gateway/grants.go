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
	"sync"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
)

// runGrants are the grants of the runs that are running, by run id, with what each run learnt through the gateway
// since its grant, and the runs that ended. They are kept in a file of the gateway's home folder, so a gateway that
// starts again over it goes on with them.
type runGrants struct {
	now  func() time.Time
	path string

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

// grantsFile is how runGrants are kept on disk.
type grantsFile struct {
	Grants []keptGrant `json:"grants"`
	Ended  []int64     `json:"ended"`
}

type keptGrant struct {
	Grant      factory.RunGrant `json:"grant"`
	PRs        []int            `json:"prs"`
	Threads    []string         `json:"threads"`
	Created    []int            `json:"created"`
	CreatedIDs []int64          `json:"createdIDs"`
	Listed     []int            `json:"listed"`
	ListedIDs  []int64          `json:"listedIDs"`
}

// newRunGrants are the grants kept at path, none when it is missing.
func newRunGrants(now func() time.Time, path string) (*runGrants, error) {
	if now == nil {
		now = time.Now
	}
	g := &runGrants{
		now: now, path: path, byRun: map[int64]factory.RunGrant{}, reached: map[int64]*runReach{},
		ended: map[int64]bool{},
	}
	data, err := os.ReadFile(path) //nolint:gosec // the path is the gateway's own file in its home folder
	if errors.Is(err, fs.ErrNotExist) || (err == nil && len(data) == 0) {
		return g, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the runs' grants: %w", err)
	}
	var kept grantsFile
	if err := json.Unmarshal(data, &kept); err != nil {
		return nil, fmt.Errorf("read the runs' grants %s: %w", path, err)
	}
	for _, id := range kept.Ended {
		g.ended[id] = true
	}
	for _, k := range kept.Grants {
		g.byRun[k.Grant.RunID] = k.Grant
		g.reached[k.Grant.RunID] = &runReach{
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

// save writes g to its file, replacing it whole; g.mu is held.
func (g *runGrants) save() error { return g.write(g.byRun, g.reached, g.ended) }

// write writes byRun, reached and ended to g's file, replacing it whole; g.mu is held.
func (g *runGrants) write(byRun map[int64]factory.RunGrant, reached map[int64]*runReach, ended map[int64]bool) error {
	kept := grantsFile{Grants: []keptGrant{}, Ended: sortedKeys(ended)}
	for _, id := range slices.Sorted(maps.Keys(byRun)) {
		reach := reached[id]
		kept.Grants = append(kept.Grants, keptGrant{
			Grant: byRun[id], PRs: sortedKeys(reach.prs), Threads: sortedKeys(reach.threads),
			Created: sortedKeys(reach.created), CreatedIDs: sortedKeys(reach.createdIDs),
			Listed: sortedKeys(reach.listed), ListedIDs: sortedKeys(reach.listedIDs),
		})
	}
	data, err := json.Marshal(kept)
	if err != nil {
		return fmt.Errorf("keep the runs' grants: %w", err)
	}
	f, err := os.CreateTemp(filepath.Dir(g.path), ".grants-*")
	if err != nil {
		return fmt.Errorf("keep the runs' grants: %w", err)
	}
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(f.Name(), g.path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return fmt.Errorf("keep the runs' grants: %w", err)
	}
	return nil
}

// errRunEnded is a renewal of a run whose grant ended.
var errRunEnded = errors.New("the run's grant ended, so it is not renewed")

// grant replaces run grant.RunID's grant with grant, forgetting what the run learnt under the earlier one, once it is
// kept in g's file.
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

// publish puts grant in g, once it is kept in g's file; g.mu is held.
func (g *runGrants) publish(grant factory.RunGrant) error {
	grant.Tools = append([]string(nil), grant.Tools...)
	byRun, reached, ended := maps.Clone(g.byRun), maps.Clone(g.reached), maps.Clone(g.ended)
	byRun[grant.RunID] = grant
	reached[grant.RunID] = newRunReach()
	delete(ended, grant.RunID)
	if err := g.write(byRun, reached, ended); err != nil {
		return err
	}
	g.byRun, g.reached, g.ended = byRun, reached, ended
	return nil
}

// end removes run runID's grant and notes that it ended. When that cannot be kept in g's file, the file is emptied,
// so a gateway that starts over it knows no grant at all rather than the ended one.
func (g *runGrants) end(runID int64) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.byRun, runID)
	delete(g.reached, runID)
	g.ended[runID] = true
	err := g.save()
	if err == nil {
		return nil
	}
	// Truncating needs no free space and no write access to the folder, unlike replacing the file.
	if truncErr := os.Truncate(g.path, 0); truncErr != nil && !errors.Is(truncErr, fs.ErrNotExist) {
		return errors.Join(err, fmt.Errorf("forget the runs' grants: %w", truncErr))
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
	return g.save()
}
