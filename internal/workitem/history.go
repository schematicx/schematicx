package workitem

import "github.com/schematicx/schematicx/internal/factory"

// The actions a history entry records.
const (
	ActionRetried        = factory.ActionRetried
	ActionRefreshedIssue = factory.ActionRefreshedIssue
	ActionReplied        = factory.ActionReplied
	ActionStoppedRun     = factory.ActionStoppedRun
	ActionEndedWorkItem  = factory.ActionEndedWorkItem
	ActionGrantedRound   = factory.ActionGrantedRound
	ActionAcceptedHead   = factory.ActionAcceptedHead
)

// HistoryEntry is one change a connection made to a work item through a factory write tool.
type HistoryEntry = factory.HistoryEntry
