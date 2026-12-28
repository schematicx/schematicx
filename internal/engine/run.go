// Package engine runs a work item's agent at its station: a git worktree, `claude -p` in it, its output stream stored
// as entries, and the run's end state.
package engine

import (
	"errors"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
)

// ErrNotRetryable is Retry's answer for a work item whose latest run has not failed.
var ErrNotRetryable = errors.New("only a work item whose latest run failed can be retried")

// ErrNoIssue is RefreshIssue's answer for a work item that has no GitHub issue, such as a scheduled one.
var ErrNoIssue = errors.New("the work item has no GitHub issue")

// ErrIssueUnreadable is RefreshIssue's answer when GitHub cannot be read or answers an error.
var ErrIssueUnreadable = errors.New("the issue cannot be read from GitHub")

// ticketKey is t's key, "" when t is nil.
func ticketKey(t *factory.Ticket) string {
	if t == nil {
		return ""
	}
	return t.Key
}

// stationRunAgent is sr's agent when the run is spawned, nil on the main line.
func stationRunAgent(sr factory.StationRun) *AgentRef {
	if sr.Spawner == nil {
		return nil
	}
	return &AgentRef{Station: sr.RunStation, Number: sr.AgentNumber}
}

func formatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}
