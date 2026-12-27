// Package run runs a work item's agent at its station: a git worktree, `claude -p` in it, its output stream stored as
// entries, and the run's end state.
package run

import (
	"errors"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/ticket"
)

// Status is where a run stands.
type Status = factory.Status

// The statuses of a run, as factory names them.
const (
	Queued  = factory.RunQueued
	Running = factory.RunRunning
	Waiting = factory.RunWaiting
	Done    = factory.RunDone
	Failed  = factory.RunFailed
)

// ErrStatusDiffers is a store's answer when a work item's latest run does not have the status a change requires.
var ErrStatusDiffers = factory.ErrStatusDiffers

// ErrNotRetryable is Retry's answer for a work item whose latest run has not failed.
var ErrNotRetryable = errors.New("only a work item whose latest run failed can be retried")

// ErrNoIssue is RefreshIssue's answer for a work item that has no GitHub issue, such as a scheduled one.
var ErrNoIssue = errors.New("the work item has no GitHub issue")

// ErrIssueUnreadable is RefreshIssue's answer when GitHub cannot be read or answers an error.
var ErrIssueUnreadable = errors.New("the issue cannot be read from GitHub")

// ErrHoldEnded is a store's answer to a review request on a hold that has ended, so the request is not posted.
var ErrHoldEnded = factory.ErrHoldEnded

// The kinds of entry a run holds.
const (
	KindIssue    = factory.KindIssue
	KindHandoff  = factory.KindHandoff
	KindMessage  = factory.KindMessage
	KindTools    = factory.KindTools
	KindReport   = factory.KindReport
	KindQuestion = factory.KindQuestion
	KindReply    = factory.KindReply
	KindEvent    = factory.KindEvent
	KindSubissue = factory.KindSubissue
	KindComment  = factory.KindComment
	KindDone     = factory.KindDone
	KindFailed   = factory.KindFailed
)

// The states of a finished tool call.
const (
	ToolOK     = factory.ToolOK
	ToolFailed = factory.ToolFailed
)

// The kinds of event entry.
const (
	EventMerged            = factory.EventMerged
	EventApproved          = factory.EventApproved
	EventChangesRequested  = factory.EventChangesRequested
	EventThreadsOpen       = factory.EventThreadsOpen
	EventConflict          = factory.EventConflict
	EventReplied           = factory.EventReplied
	EventSettled           = factory.EventSettled
	EventClosed            = factory.EventClosed
	EventIssueUpdated      = factory.EventIssueUpdated
	EventSkipped           = factory.EventSkipped
	EventSessionNotResumed = factory.EventSessionNotResumed
	EventNoSubTasks        = factory.EventNoSubTasks
	EventBranchUpdated     = factory.EventBranchUpdated
)

// The actions a subissue entry records.
const (
	SubissuePlanned = factory.SubissuePlanned
	SubissueStarted = factory.SubissueStarted
	SubissueMerged  = factory.SubissueMerged
	SubissueFailed  = factory.SubissueFailed
	SubissueSkipped = factory.SubissueSkipped
)

// The waits_for values a work item can be held with.
const (
	WaitPRMerged        = factory.WaitPRMerged
	WaitPersonApproval  = factory.WaitPersonApproval
	WaitPRSettled       = factory.WaitPRSettled
	WaitGitHubApprovals = factory.WaitGitHubApprovals
	WaitPersonReply     = factory.WaitPersonReply
)

// End is the exit that ends a work item's way through its factory.
const End = factory.End

// Run is factory's Run.
type Run = factory.Run

// Finish is factory's Finish.
type Finish = factory.Finish

// Agent is factory's Agent.
type Agent = factory.Agent

// Move is factory's Move.
type Move = factory.Move

// WaitStation is factory's WaitStation.
type WaitStation = factory.WaitStation

// Arrival is factory's Arrival.
type Arrival = factory.Arrival

// RunningRun is factory's RunningRun.
type RunningRun = factory.RunningRun

// UnwaitedPullRequest is factory's UnwaitedPullRequest.
type UnwaitedPullRequest = factory.UnwaitedPullRequest

// StationRun is factory's StationRun.
type StationRun = factory.StationRun

// QueuedResume is factory's QueuedResume.
type QueuedResume = factory.QueuedResume

// EarlierSession is factory's EarlierSession.
type EarlierSession = factory.EarlierSession

// IssueText is factory's IssueText.
type IssueText = factory.IssueText

// Entry is factory's Entry.
type Entry = factory.Entry

// IssueData is factory's IssueData.
type IssueData = factory.IssueData

// HandoffData is factory's HandoffData.
type HandoffData = factory.HandoffData

// MessageData is factory's MessageData.
type MessageData = factory.MessageData

// ReportData is factory's ReportData.
type ReportData = factory.ReportData

// ToolsData is factory's ToolsData.
type ToolsData = factory.ToolsData

// ToolCall is factory's ToolCall.
type ToolCall = factory.ToolCall

// QuestionData is factory's QuestionData.
type QuestionData = factory.QuestionData

// ReplyData is factory's ReplyData.
type ReplyData = factory.ReplyData

// EventData is factory's EventData.
type EventData = factory.EventData

// SubissueData is factory's SubissueData.
type SubissueData = factory.SubissueData

// CommentData is factory's CommentData.
type CommentData = factory.CommentData

// EndData is factory's EndData.
type EndData = factory.EndData

// Wait is factory's Wait.
type Wait = factory.Wait

// ReviewRequestPost is factory's ReviewRequestPost.
type ReviewRequestPost = factory.ReviewRequestPost

// ReviewAsking is factory's ReviewAsking.
type ReviewAsking = factory.ReviewAsking

// SpawnedBy is factory's SpawnedBy.
type SpawnedBy = factory.SpawnedBy

// QueuedSpawn is factory's QueuedSpawn.
type QueuedSpawn = factory.QueuedSpawn

// SpawnTally is factory's SpawnTally.
type SpawnTally = factory.SpawnTally

// Spawn is factory's Spawn.
type Spawn = factory.Spawn

// WaitingSpawner is factory's WaitingSpawner.
type WaitingSpawner = factory.WaitingSpawner

// Collected is factory's Collected.
type Collected = factory.Collected

// SpawnResult is factory's SpawnResult.
type SpawnResult = factory.SpawnResult

// WaitingOn is who a work item waiting for waitFor waits on, as the web API names it: "github" for a PR wait, "" for a
// value it does not know.
func WaitingOn(waitFor string) string {
	return factory.WaitingOn(waitFor)
}

// NewEntry is an entry of kind with data encoded as JSON, made at at.
func NewEntry(kind string, data any, at time.Time) (Entry, error) {
	return factory.NewEntry(kind, data, at)
}

// ticketKey is t's key, "" when t is nil.
func ticketKey(t *ticket.Ticket) string {
	if t == nil {
		return ""
	}
	return t.Key
}

// stationRunAgent is sr's agent when the run is spawned, nil on the main line.
func stationRunAgent(sr StationRun) *AgentRef {
	if sr.Spawner == nil {
		return nil
	}
	return &AgentRef{Station: sr.RunStation, Number: sr.AgentNumber}
}

func formatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}
