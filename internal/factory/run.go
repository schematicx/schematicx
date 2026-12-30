package factory

import (
	"errors"
	"time"
)

// Status is where a run stands.
type Status string

// A run is queued until the engine starts it, running until claude exits, then done or failed. A running run whose
// agent asked the person a question waits, holding no working slot, until the reply.
const (
	RunQueued  Status = "queued"
	RunRunning Status = "running"
	RunWaiting Status = "waiting"
	RunDone    Status = "done"
	RunFailed  Status = "failed"
)

// ErrStatusDiffers is a store's answer when a work item's latest run does not have the status a change requires.
var ErrStatusDiffers = errors.New("the latest run's status differs")

// ErrHoldEnded is a store's answer to a review request on a hold that has ended, so the request is not posted.
var ErrHoldEnded = errors.New("the hold has ended")

// ErrWorkItemEnded is a store's answer to starting a run of a work item that has ended, so no run starts.
var ErrWorkItemEnded = errors.New("the work item has ended")

// Run is one agent run of a work item at a station: one agent's visit, numbered 1, 2, … per station on the work item.
type Run struct {
	ID            int64
	Station       string
	Number        int
	Status        Status
	FailureReason string
	StartedAt     time.Time
	// EndedAt is zero while the run is running.
	EndedAt      time.Time
	InputTokens  int64
	OutputTokens int64
	// CacheReadTokens and CacheCreationTokens are the input read from and written to the provider's cache, apart from
	// InputTokens; claude's runs stored before migration 0025 have both folded into InputTokens.
	CacheReadTokens     int64
	CacheCreationTokens int64
	// Provider is the CLI the run's agent ran on, ProviderClaude or ProviderCodex; Model is the model it
	// was given, empty for the CLI's default.
	Provider string
	Model    string
	// Finish is zero unless the run ended done.
	Finish Finish
	// SessionID is claude's session of the run, empty until its stream names it.
	SessionID string
	// Question is what the agent asked the person through ask_person, empty unless it asked.
	Question string
	// WaitsOnSpawns is set while the run waits, through wait, for the runs it spawned rather than for the person.
	WaitsOnSpawns bool
	// Replied is set while the run waits with the person's reply that the engine has not resumed it on yet.
	Replied bool
	// SpawnedBy is the agent that spawned the run, nil on the work item's main line; SpawnTitle is the part of the
	// work it was given, and Depth is 0 on the main line and one above its spawner's for a spawned run.
	SpawnedBy  *SpawnedBy
	SpawnTitle string
	Depth      int
}

// Finish is what the agent handed in through the finish tool.
type Finish struct {
	// Summary ends in the line "Next: **<Station>**".
	Summary string
	Short   string
	// Outcome is empty at a station with one exit.
	Outcome string
	// Next is the name of the station the run's exit leads to, or "end".
	Next string
	// ReviewedHead is the PR's head commit a passing review approved, "" for any other finish.
	ReviewedHead string
	// HoldFor is a waits_for value that holds the work item at its station once the run ends, "" for none.
	HoldFor string
}

// Agent is one agent of a work item, its station and number, with its latest run's id, status, end, finish and
// provider.
type Agent struct {
	RunID    int64
	Station  string
	Number   int
	Status   Status
	EndedAt  time.Time
	Finish   Finish
	Provider string
}

// Move is where a done run sent its work item: the station and the number of the agent queued there, 0 at a wait
// station, where no agent runs.
type Move struct {
	Station string
	Number  int
}

// WaitStation is what a move's target station waits for and the station it leads to once that happens, when the
// target is a wait station; the zero value is a station with an agent.
type WaitStation struct {
	WaitFor string
	Next    string
}

// Arrival is where a finish moves its work item: Station, which may be End, with Wait describing it when it is a wait
// station, and an event entry for each station skipped on the way there, in order.
type Arrival struct {
	Station string
	Wait    WaitStation
	Skipped []Entry
}

// End is the exit that ends a work item's way through its factory.
const End = "end"

// Elapsed is how long the run has taken: up to now while running, else up to its end.
func (r Run) Elapsed(now time.Time) time.Duration {
	if r.EndedAt.IsZero() {
		return now.Sub(r.StartedAt)
	}
	return r.EndedAt.Sub(r.StartedAt)
}

// RunningRun is a running run with its work item letter-number and the work item's GitHub repository.
type RunningRun struct {
	ID     int64
	Letter string
	Number int
	Repo   string
	// ParentRunID is the run that spawned this one, 0 for a run on the work item's main line.
	ParentRunID int64
}

// UnwaitedPullRequest is the pull request PR in Repo of the work item Letter-Number, which no wait holds, with RunID
// the work item's latest run.
type UnwaitedPullRequest struct {
	RunID  int64
	Letter string
	Number int
	Repo   string
	PR     int
}

// StationRun is a running run with the factory and station its work item is at, and the station the run is an agent
// of, which differs from Station once the work item has moved on, or for a spawned run.
type StationRun struct {
	RunningRun
	Factory     string
	Station     string
	RunStation  string
	AgentNumber int
	// Depth is 0 on the work item's main line and one above its spawner's for a spawned run.
	Depth int
	// Spawner is the agent that spawned the run, nil on the main line.
	Spawner *SpawnedBy
	// Waiting is set when the run's agent has asked the person and the run waits for the reply.
	Waiting bool
	// Issue is the work item's GitHub issue number, 0 when it has none.
	Issue int
	// TicketKey is the key of the work item's ticket, "" when it has none.
	TicketKey string
}

// QueuedResume is how a queued run resumes its agent's session instead of starting fresh: the session and the prompt
// of the resuming turn, both "" for a fresh start. A codex retry has the failed run's thread and no prompt: it resumes
// the thread with the prompt a fresh start gets.
type QueuedResume struct {
	Session string
	Prompt  string
	// IssueUpdated is set when the Retry that queued the run found the issue text changed on GitHub.
	IssueUpdated bool
	// Note is the person's note on the Retry that queued the run, "" without one.
	Note string
	// Usage is the tokens the run used before it was queued again, which a resumed session adds to.
	Usage Usage
}

// EarlierSession is the claude session of a work item's latest done main-line run at a station on an earlier visit, the
// issue text that run started with, and the station prompt the session held then, when PromptKnown.
type EarlierSession struct {
	Session     string
	Issue       IssueText
	Prompt      string
	PromptKnown bool
}

// IssueText is an issue's title and body.
type IssueText struct {
	Title string
	Body  string
}

// RepliedRun is a waiting run whose reply is pending: its work item, claude's session, the person's reply, the
// tokens its turns so far used and, when it is a spawned run, its own spawn.
type RepliedRun struct {
	ID      int64
	Item    WorkItem
	Session string
	Reply   string
	Usage   Usage
	Spawn   *QueuedSpawn
}

// RunResume is what a running run's turns keep, stored so a restarted engine can go on with them: the end of its time
// limit, zero while it waits outside it, whether its agent was reminded to call finish, the prompt of the fresh session
// it falls back to, the branch its gateway grant names, the SHA-256 hex of its MCP token, its stored session and the
// tokens it used so far, whether its agent parked it to wait on the person or its spawns, and its finish box.
type RunResume struct {
	Deadline     time.Time
	Reminded     bool
	Fallback     string
	Branch       string
	MCPTokenHash string
	Session      string
	Usage        Usage
	Parked       bool
	Box          FinishBox
}

// FinishBox is what a running run's agent handed in or ran into before its turn ended: its finish and where that
// finish's move takes the work item (nil when none was judged), the failure finish gave the run, how many finish calls
// were refused for their outcome, and the MCP server whose sign-in holds the run with the prompt it resumes with.
type FinishBox struct {
	Finish       *Finish
	Arrival      *Arrival
	Failure      string
	Refusals     int
	SignIn       string
	SignInResume string
}
