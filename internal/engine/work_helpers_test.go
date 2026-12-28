package engine_test

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/gitremote"
	"github.com/schematicx/schematicx/internal/runner"
)

// localWork is the runner's Work on home and clones, reaching origin with git as the binary does.
func localWork(home string, logger *slog.Logger, now func() time.Time, clones ...runner.Clone) *runner.Work {
	return &runner.Work{
		Home: home, Clones: clones, Logger: logger, Now: now,
		Fetch:         gitremote.Git{}.Fetch,
		DefaultBranch: gitremote.Git{}.DefaultBranch,
	}
}

// runJobs runs the runner's Local on eng's Work as the binary does, with places places, taking eng's turns as jobs and
// extending their leases three times a JobLease, until the test ends or the returned stop is called, which waits for
// its turns to end. It returns once the runner has announced itself.
func runJobs(t *testing.T, eng *engine.Engine, places int) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	jobs := &announcing{Jobs: eng, announced: make(chan struct{})}
	local := &runner.Local{
		Jobs: jobs, Work: workOf(t, eng), Places: places, Logger: eng.Logger, ExtendEvery: eng.JobLease / 3,
	}
	done := make(chan error, 1)
	go func() { done <- local.Run(ctx) }()
	stop = sync.OnceFunc(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("run jobs: %v", err)
		}
	})
	t.Cleanup(stop)
	select {
	case <-jobs.announced:
	case err := <-done:
		t.Fatalf("the runner ended before it announced itself: %v", err)
	}
	return stop
}

// announcing are Jobs that close announced once an announcement was taken.
type announcing struct {
	runner.Jobs
	announced chan struct{}
	once      sync.Once
}

func (a *announcing) Announce(ctx context.Context, holder string, places int) error {
	err := a.Jobs.Announce(ctx, holder, places)
	if err == nil {
		a.once.Do(func() { close(a.announced) })
	}
	return err
}

// setPlaces runs f's runner again with places places, which replace those it announced, as max_working would.
func (f *fixture) setPlaces(t *testing.T, places int) {
	t.Helper()
	f.stopJobs()
	f.stopJobs = runJobs(t, f.engine, places)
}

// restartJobs stops the runner of f's engine, as a restart ends the process it ran in, and runs one of places places
// for restarted.
func restartJobs(t *testing.T, f fixture, restarted *engine.Engine, places int) {
	t.Helper()
	f.stopJobs()
	runJobs(t, restarted, places)
}

// localRemote is git reaching origin from the clones and worktrees of work.
func localRemote(work *runner.Work) engine.Remote {
	return runner.RepoRemote{Work: work, Remote: gitremote.Git{}}
}

// workOf is eng's Work, which the test fixtures set to a *runner.Work.
func workOf(t *testing.T, eng *engine.Engine) *runner.Work {
	t.Helper()
	w, ok := eng.Work.(*runner.Work)
	if !ok {
		t.Fatalf("engine's Work is %T, want a *runner.Work", eng.Work)
	}
	return w
}

// failTmpRemovalOf makes eng's removal of the folder name under <home>/tmp fail with err, as a filesystem refusing it
// would; other folders are removed as usual.
func failTmpRemovalOf(t *testing.T, eng *engine.Engine, name string, err error) {
	t.Helper()
	failTmpRemoval(t, eng, func(dir string) bool { return filepath.Base(dir) == name }, err)
}

// failEveryTmpRemoval makes eng's removal of any folder that exists under <home>/tmp fail with err, as a filesystem
// refusing it would; making a new folder there still works.
func failEveryTmpRemoval(t *testing.T, eng *engine.Engine, err error) {
	t.Helper()
	failTmpRemoval(t, eng, func(string) bool { return true }, err)
}

func failTmpRemoval(t *testing.T, eng *engine.Engine, refused func(dir string) bool, err error) {
	t.Helper()
	workOf(t, eng).RemoveTree = func(home, dir string) error {
		if _, statErr := os.Lstat(dir); statErr == nil && refused(dir) {
			return err
		}
		return runner.RemoveTmpDir(home, dir)
	}
}

// beforeTmpRemovalOf makes eng call before right before it removes the folder name under <home>/tmp.
func beforeTmpRemovalOf(t *testing.T, eng *engine.Engine, name string, before func()) {
	t.Helper()
	workOf(t, eng).RemoveTree = func(home, dir string) error {
		if filepath.Base(dir) == name {
			before()
		}
		return runner.RemoveTmpDir(home, dir)
	}
}
