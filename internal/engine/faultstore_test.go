package engine_test

import (
	"context"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/sqlite"
)

// faultStore is the real store with hooks that replace single methods; a nil hook calls the real store. Set it up
// through newFaultFixture: hooks must not change once the engine's MCP server is serving.
type faultStore struct {
	*sqlite.Store
	addRunEntry     func(ctx context.Context, runID int64, e factory.Entry) (int64, error)
	endRunWithEntry func(ctx context.Context, runID int64, last factory.Entry, status factory.Status, reason string,
		finish factory.Finish, at time.Time) (int64, int64, error)
	endRunWithHistory func(ctx context.Context, runID int64, last factory.Entry, status factory.Status, reason string,
		finish factory.Finish, at time.Time, history *factory.HistoryEntry) (int64, int64, error)
	markBranchMade          func(ctx context.Context, runID int64) error
	setRunMCPTokenHash      func(ctx context.Context, runID int64, hash string) error
	parkRun                 func(ctx context.Context, runID int64, question factory.Entry, text string) (int64, int64, error)
	listCollectableSpawners func(ctx context.Context) ([]factory.WaitingSpawner, error)
	setReadHead             func(ctx context.Context, runID int64, head string) error
	keepRunReview           func(ctx context.Context, runID int64, review factory.PostedReview, e factory.Entry) (int64, error)
	addFactoryEvent         func(ctx context.Context, e factory.PauseEvent) error
	listWaitingWorkItems    func(ctx context.Context) ([]factory.WorkItem, error)
	createJob               func(ctx context.Context, runID int64, request []byte, at time.Time) (int64, error)
	storeJobReport          func(ctx context.Context, jobID int64, holder string, number int64, entries []factory.Entry,
		session string, last bool) (factory.JobReceipt, error)
	endJob            func(ctx context.Context, id int64) error
	queuedResume      func(ctx context.Context, letter string, number int) (factory.QueuedResume, error)
	dueCleanups       func(ctx context.Context, now time.Time) ([]factory.Cleanup, error)
	cleanupSuperseded func(ctx context.Context, id int64) (bool, error)
	createActionJob   func(ctx context.Context, runID int64, ref string, request []byte, deadline, at time.Time) (int64,
		error)
}

func (f *faultStore) QueuedResume(ctx context.Context, letter string, number int) (factory.QueuedResume, error) {
	if f.queuedResume != nil {
		return f.queuedResume(ctx, letter, number)
	}
	return f.Store.QueuedResume(ctx, letter, number)
}

func (f *faultStore) DueCleanups(ctx context.Context, now time.Time) ([]factory.Cleanup, error) {
	if f.dueCleanups != nil {
		return f.dueCleanups(ctx, now)
	}
	return f.Store.DueCleanups(ctx, now)
}

func (f *faultStore) CleanupSuperseded(ctx context.Context, id int64) (bool, error) {
	if f.cleanupSuperseded != nil {
		return f.cleanupSuperseded(ctx, id)
	}
	return f.Store.CleanupSuperseded(ctx, id)
}

func (f *faultStore) CreateActionJob(ctx context.Context, runID int64, ref string, request []byte, deadline,
	at time.Time,
) (int64, error) {
	if f.createActionJob != nil {
		return f.createActionJob(ctx, runID, ref, request, deadline, at)
	}
	return f.Store.CreateActionJob(ctx, runID, ref, request, deadline, at)
}

func (f *faultStore) EndJob(ctx context.Context, id int64) error {
	if f.endJob != nil {
		return f.endJob(ctx, id)
	}
	return f.Store.EndJob(ctx, id)
}

func (f *faultStore) CreateJob(ctx context.Context, runID int64, request []byte, at time.Time) (int64, error) {
	if f.createJob != nil {
		return f.createJob(ctx, runID, request, at)
	}
	return f.Store.CreateJob(ctx, runID, request, at)
}

func (f *faultStore) StoreJobReport(ctx context.Context, jobID int64, holder string, number int64,
	entries []factory.Entry, session string, last bool,
) (factory.JobReceipt, error) {
	if f.storeJobReport != nil {
		return f.storeJobReport(ctx, jobID, holder, number, entries, session, last)
	}
	return f.Store.StoreJobReport(ctx, jobID, holder, number, entries, session, last)
}

func (f *faultStore) ListWaitingWorkItems(ctx context.Context) ([]factory.WorkItem, error) {
	if f.listWaitingWorkItems != nil {
		return f.listWaitingWorkItems(ctx)
	}
	return f.Store.ListWaitingWorkItems(ctx)
}

func (f *faultStore) AddFactoryEvent(ctx context.Context, e factory.PauseEvent) error {
	if f.addFactoryEvent != nil {
		return f.addFactoryEvent(ctx, e)
	}
	return f.Store.AddFactoryEvent(ctx, e)
}

func (f *faultStore) KeepRunReview(ctx context.Context, runID int64, review factory.PostedReview, e factory.Entry) (int64,
	error,
) {
	if f.keepRunReview != nil {
		return f.keepRunReview(ctx, runID, review, e)
	}
	return f.Store.KeepRunReview(ctx, runID, review, e)
}

func (f *faultStore) SetReadHead(ctx context.Context, runID int64, head string) error {
	if f.setReadHead != nil {
		return f.setReadHead(ctx, runID, head)
	}
	return f.Store.SetReadHead(ctx, runID, head)
}

func (f *faultStore) SetRunMCPTokenHash(ctx context.Context, runID int64, hash string) error {
	if f.setRunMCPTokenHash != nil {
		return f.setRunMCPTokenHash(ctx, runID, hash)
	}
	return f.Store.SetRunMCPTokenHash(ctx, runID, hash)
}

func (f *faultStore) ParkRun(ctx context.Context, runID int64, question factory.Entry, text string) (int64, int64, error) {
	if f.parkRun != nil {
		return f.parkRun(ctx, runID, question, text)
	}
	return f.Store.ParkRun(ctx, runID, question, text)
}

func (f *faultStore) AddRunEntry(ctx context.Context, runID int64, e factory.Entry) (int64, error) {
	if f.addRunEntry != nil {
		return f.addRunEntry(ctx, runID, e)
	}
	return f.Store.AddRunEntry(ctx, runID, e)
}

func (f *faultStore) EndRunWithEntry(ctx context.Context, runID int64, last factory.Entry, status factory.Status,
	reason string, finish factory.Finish, at time.Time,
) (int64, int64, error) {
	if f.endRunWithEntry != nil {
		return f.endRunWithEntry(ctx, runID, last, status, reason, finish, at)
	}
	return f.Store.EndRunWithEntry(ctx, runID, last, status, reason, finish, at)
}

// EndRunWithHistory goes through its own hook when set, else through the endRunWithEntry hook when there is no history
// to add.
func (f *faultStore) EndRunWithHistory(ctx context.Context, runID int64, last factory.Entry, status factory.Status,
	reason string, finish factory.Finish, at time.Time, history *factory.HistoryEntry,
) (int64, int64, error) {
	if f.endRunWithHistory != nil {
		return f.endRunWithHistory(ctx, runID, last, status, reason, finish, at, history)
	}
	if history == nil {
		return f.EndRunWithEntry(ctx, runID, last, status, reason, finish, at)
	}
	return f.Store.EndRunWithHistory(ctx, runID, last, status, reason, finish, at, history)
}

func (f *faultStore) MarkBranchMade(ctx context.Context, runID int64) error {
	if f.markBranchMade != nil {
		return f.markBranchMade(ctx, runID)
	}
	return f.Store.MarkBranchMade(ctx, runID)
}

func (f *faultStore) ListCollectableSpawners(ctx context.Context) ([]factory.WaitingSpawner, error) {
	if f.listCollectableSpawners != nil {
		return f.listCollectableSpawners(ctx)
	}
	return f.Store.ListCollectableSpawners(ctx)
}
