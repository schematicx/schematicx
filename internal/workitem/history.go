package workitem

import "github.com/schematicx/schematicx/internal/factory"

// ActionStoppedRun is the action of a history entry that records a stopped run.
const ActionStoppedRun = factory.ActionStoppedRun

// HistoryEntry is one change a connection made to a work item through a factory write tool.
type HistoryEntry = factory.HistoryEntry
