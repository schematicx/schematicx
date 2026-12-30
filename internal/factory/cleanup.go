package factory

import (
	"errors"
	"time"
)

// ErrCleanupGone is a store's answer about a clean-up that is no longer stored, as it was carried out.
var ErrCleanupGone = errors.New("the clean-up is no longer stored")

// CleanupKind names the folder removal a clean-up asks of the runner.
type CleanupKind string

// The kinds of clean-up, one per runner.Work method that removes folders.
const (
	// CleanupRelease ends a run's use of its worktree, removing it unless KeepWork.
	CleanupRelease CleanupKind = "release"
	// CleanupReleaseTmp kills what works in a run's temporary folder and removes it.
	CleanupReleaseTmp CleanupKind = "release_tmp"
	// CleanupRemove removes a run's worktree.
	CleanupRemove CleanupKind = "remove"
	// CleanupRemoveLeftovers removes every run's temporary folder; it names no work item or run.
	CleanupRemoveLeftovers CleanupKind = "remove_leftovers"
	// CleanupPrune prunes each clone's worktree list; it names no work item or run.
	CleanupPrune CleanupKind = "prune"
)

// Cleanup is a folder removal owed until it is carried out: of the work item ref WorkItem's folder in Repo, of run
// RunID, the worktree of the spawned run SpawnRunID or the main line's for 0. ClaimBranch has the main line's
// worktree read first for a branch run RunID may have made without recording it. Attempts counts the tries that failed
// or lost their answer, LastError holds the latest failure, and NextTry is when it is next due.
type Cleanup struct {
	ID          int64
	Kind        CleanupKind
	WorkItem    string
	Repo        string
	RunID       int64
	SpawnRunID  int64
	KeepWork    bool
	ClaimBranch bool
	Attempts    int
	NextTry     time.Time
	LastError   string
	CreatedAt   time.Time
}
