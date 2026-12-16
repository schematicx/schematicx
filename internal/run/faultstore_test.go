package run_test

import (
	"context"
	"time"

	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/store"
)

// faultStore is the real store with hooks that replace single methods; a nil hook calls the real store. Set it up
// through newFaultFixture: hooks must not change once the runner's MCP server is serving.
type faultStore struct {
	*store.Store
	addRunEntry     func(ctx context.Context, runID int64, e run.Entry) (int64, error)
	endRunWithEntry func(ctx context.Context, runID int64, last run.Entry, status run.Status, reason string,
		finish run.Finish, at time.Time) (int64, int64, error)
	markBranchMade func(ctx context.Context, runID int64) error
}

func (f *faultStore) AddRunEntry(ctx context.Context, runID int64, e run.Entry) (int64, error) {
	if f.addRunEntry != nil {
		return f.addRunEntry(ctx, runID, e)
	}
	return f.Store.AddRunEntry(ctx, runID, e)
}

func (f *faultStore) EndRunWithEntry(ctx context.Context, runID int64, last run.Entry, status run.Status,
	reason string, finish run.Finish, at time.Time,
) (int64, int64, error) {
	if f.endRunWithEntry != nil {
		return f.endRunWithEntry(ctx, runID, last, status, reason, finish, at)
	}
	return f.Store.EndRunWithEntry(ctx, runID, last, status, reason, finish, at)
}

func (f *faultStore) MarkBranchMade(ctx context.Context, runID int64) error {
	if f.markBranchMade != nil {
		return f.markBranchMade(ctx, runID)
	}
	return f.Store.MarkBranchMade(ctx, runID)
}
