package engine_test

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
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
		Fetch: func(ctx context.Context, clone string) (string, error) {
			return gitremote.Git{}.Fetch(ctx, clone, 0)
		},
		DefaultBranch: gitremote.Git{}.DefaultBranch,
	}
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
