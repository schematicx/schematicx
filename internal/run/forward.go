// Package run forwards to internal/engine so that the tests still in internal/run keep compiling until part 2 of the
// move takes them to internal/engine.
package run

import "github.com/schematicx/schematicx/internal/engine"

// Types forwarded to internal/engine.
type (
	// AcceptedHead is engine.AcceptedHead.
	AcceptedHead = engine.AcceptedHead
	// AgentRef is engine.AgentRef.
	AgentRef = engine.AgentRef
	// ConfiguredReviewers is engine.ConfiguredReviewers.
	ConfiguredReviewers = engine.ConfiguredReviewers
	// Event is engine.Event.
	Event = engine.Event
	// Events is engine.Events.
	Events = engine.Events
	// Identity is engine.Identity.
	Identity = engine.Identity
	// KnownReviewer is engine.KnownReviewer.
	KnownReviewer = engine.KnownReviewer
	// LiveRunError is engine.LiveRunError.
	LiveRunError = engine.LiveRunError
	// NotAcceptedError is engine.NotAcceptedError.
	NotAcceptedError = engine.NotAcceptedError
	// NotAtLimitError is engine.NotAtLimitError.
	NotAtLimitError = engine.NotAtLimitError
	// NotEndableError is engine.NotEndableError.
	NotEndableError = engine.NotEndableError
	// Pause is engine.Pause.
	Pause = engine.Pause
	// Poster is engine.Poster.
	Poster = engine.Poster
	// Pulls is engine.Pulls.
	Pulls = engine.Pulls
	// Runner is engine.Runner.
	Runner = engine.Runner
	// Store is engine.Store.
	Store = engine.Store
	// ToolResult is engine.ToolResult.
	ToolResult = engine.ToolResult
	// ToolSet is engine.ToolSet.
	ToolSet = engine.ToolSet
)

// EventBuffer is engine.EventBuffer.
const EventBuffer = engine.EventBuffer

// Error sentinels of internal/engine; each is the same value, so errors.Is matches either name.
var (
	// ErrAlreadyPaused is engine.ErrAlreadyPaused.
	ErrAlreadyPaused = engine.ErrAlreadyPaused
	// ErrEndedFirst is engine.ErrEndedFirst.
	ErrEndedFirst = engine.ErrEndedFirst
	// ErrIssueUnreadable is engine.ErrIssueUnreadable.
	ErrIssueUnreadable = engine.ErrIssueUnreadable
	// ErrNoIssue is engine.ErrNoIssue.
	ErrNoIssue = engine.ErrNoIssue
	// ErrNoRemote is engine.ErrNoRemote.
	ErrNoRemote = engine.ErrNoRemote
	// ErrNotPaused is engine.ErrNotPaused.
	ErrNotPaused = engine.ErrNotPaused
	// ErrNotRetryable is engine.ErrNotRetryable.
	ErrNotRetryable = engine.ErrNotRetryable
	// ErrNotWaiting is engine.ErrNotWaiting.
	ErrNotWaiting = engine.ErrNotWaiting
)

// Functions forwarded to internal/engine.
var (
	// OutputEntry is engine.OutputEntry.
	OutputEntry = engine.OutputEntry
	// PullRequestReviews is engine.PullRequestReviews.
	PullRequestReviews = engine.PullRequestReviews
)
