package engine

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/runner"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/mcpclient"
	"github.com/schematicx/schematicx/internal/ticket"
	"github.com/schematicx/schematicx/internal/usage"
	"github.com/schematicx/schematicx/internal/workitem"
)

// DefaultInterval is how often the engine looks for work items to start when nothing wakes it.
const DefaultInterval = 5 * time.Second

// alwaysAllowed are the tools every station's agent gets, as docs/definition.md says.
var alwaysAllowed = []string{"Read", "Grep", "Glob"}

// DefaultTimeLimit is how long a run may take when its station sets no time_limit.
const DefaultTimeLimit = time.Hour

var errTimeLimit = errors.New("time limit reached")

// DefaultFinishGrace is how long claude may take to exit after its agent called finish before it is stopped.
const DefaultFinishGrace = 10 * time.Second

var errFinished = errors.New("the agent called finish")

// Store keeps runs and their entries.
type Store interface {
	// TicketWrites keeps the writes to Jira tickets until Jira takes them.
	workitem.TicketWrites
	// PullRequestsMissingTicketWrites returns every PR work items from tracker's tickets ever had that lacks the
	// comment with the PR's link or, when the work item has ended and the PR's next read is due at now, the move to done.
	PullRequestsMissingTicketWrites(ctx context.Context, tracker string, now time.Time) ([]factory.TicketPullRequest,
		error)
	// SetPullRequestNextRead keeps that PR pr of the work item letter-number is read again at next, not before.
	SetPullRequestNextRead(ctx context.Context, letter string, number, pr int, next time.Time) error
	// WorkItem returns the work item letter-number.
	WorkItem(ctx context.Context, letter string, number int) (factory.WorkItem, error)
	// ListWaitingWorkItems returns the work items that have no run or whose latest run is queued, oldest first.
	ListWaitingWorkItems(ctx context.Context) ([]factory.WorkItem, error)
	// QueueRun adds a queued run to the work item letter-number when its latest run has status after, else answers
	// factory.ErrStatusDiffers. QueueRun, StartRun, AddRunEntry and EndRun return the work item's seq after their change.
	QueueRun(ctx context.Context, letter string, number int, after factory.Status, at time.Time) (int64, error)
	// QueueRetry adds a queued run to the work item letter-number when its latest main-line run is still the failed run
	// failedRunID, else answers factory.ErrStatusDiffers. The queued run keeps note, the person's note on the retry.
	// When text is not nil it also stores text as the work item's issue title and body and marks the queued run as
	// starting from updated issue text, in one change. The branch keeps its name.
	// history, when not nil, is added to the work item's history in the same change, as for the other stores below
	// that take one.
	QueueRetry(ctx context.Context, letter string, number int, failedRunID int64, at time.Time, text *factory.IssueText,
		note string, history *factory.HistoryEntry) (int64, error)
	// QueueGrantedRetry grants one more visit to station past its limit for the failed run failedRunID and queues a
	// retry as QueueRetry does, in one change; a latest main-line run other than failedRunID answers
	// factory.ErrStatusDiffers.
	QueueGrantedRetry(ctx context.Context, letter string, number int, failedRunID int64, station string, at time.Time,
		text *factory.IssueText, history *factory.HistoryEntry) (int64, error)
	// SetIssueText stores text as the work item's issue title and body for its next run.
	SetIssueText(ctx context.Context, letter string, number int, text factory.IssueText, history *factory.HistoryEntry) error
	// SetRunStationPrompt stores prompt as the station prompt run runID's agent was given or its session already held;
	// a nil prompt marks it as unknown.
	SetRunStationPrompt(ctx context.Context, runID int64, prompt *string) error
	// AddWorkItemHistory adds h to the history of the work item letter-number.
	AddWorkItemHistory(ctx context.Context, letter string, number int, h factory.HistoryEntry) error
	// StartRun starts the work item's queued run, or a new one when it has none, with first and more as its first
	// entries, each one seq above the one before; seq is the work item's seq after the last. A work item that has
	// ended answers factory.ErrWorkItemEnded.
	StartRun(ctx context.Context, letter string, number int, at time.Time, first factory.Entry, more ...factory.Entry) (runID,
		seq int64, err error)
	// EarlierAgents returns the work item's agents other than the one its latest run belongs to, in the order they
	// first started, each with its latest run.
	EarlierAgents(ctx context.Context, letter string, number int) ([]factory.Agent, error)
	AddRunEntry(ctx context.Context, runID int64, e factory.Entry) (int64, error)
	SetRunTokens(ctx context.Context, runID int64, usage factory.Usage) error
	// SetRunProvider stores the CLI run runID's agent runs on, factory.ProviderClaude or factory.ProviderCodex, and the
	// model it is given.
	SetRunProvider(ctx context.Context, runID int64, provider, model string) error
	// MoveReviewedHead replaces run runID's reviewed head oldHead with newHead; a run whose reviewed head is not
	// oldHead answers factory.ErrStatusDiffers, and one that is not factory.LatestReview of its work item's runs by
	// isReview answers a *factory.NewerReviewError, and nothing changes.
	MoveReviewedHead(ctx context.Context, runID int64, oldHead, newHead string, isReview func(r factory.Run) bool,
		history *factory.HistoryEntry) error
	// BranchMade reports whether an earlier run of run runID's work item made its branch; MarkBranchMade records it.
	BranchMade(ctx context.Context, runID int64) (bool, error)
	MarkBranchMade(ctx context.Context, runID int64) error
	// SetWorkItemRepo stores repo as the work item letter-number's repo, with history when not nil, and reports
	// whether it did: once the work item's branch is made or its pull request stored, the repo stays.
	SetWorkItemRepo(ctx context.Context, letter string, number int, repo string, history *factory.HistoryEntry) (bool,
		error)
	// CountedVisits is the number of done runs at station on run runID's work item that count toward its limit, and
	// the visits granted past it: those after the latest run that failed with limitReason and was retried without a
	// grant, which starts a fresh allowance.
	CountedVisits(ctx context.Context, runID int64, station, limitReason string) (visits, granted int, err error)
	// SetRunMCPTokenHash stores the SHA-256 hex of run runID's MCP token; LiveRunByMCPTokenHash finds the running or
	// waiting run with that hash, answering false when none has it.
	SetRunMCPTokenHash(ctx context.Context, runID int64, hash string) error
	LiveRunByMCPTokenHash(ctx context.Context, hash string) (factory.StationRun, bool, error)
	// SetPullRequest records the PR number at url as run runID's work item's pull request; PullRequest returns it,
	// number 0 when it has none.
	SetPullRequest(ctx context.Context, runID int64, number int, url string) error
	PullRequest(ctx context.Context, runID int64) (number int, url string, err error)
	// SetPullRequestDetails records the title and added and deleted lines of run runID's work item's pull request as
	// GitHub gave them; a nil count keeps the one recorded.
	SetPullRequestDetails(ctx context.Context, runID int64, title string, additions, deletions *int) error
	// SetPullRequestReviews records the reviewers of run runID's work item's pull request as GitHub gave them,
	// replacing the ones recorded, and reports whether it did: once recorded with final, or once the work
	// item has ended, they stay. SetMergedPullRequestReviews records them as final at a merge the factory made, also
	// after the work item has ended.
	SetPullRequestReviews(ctx context.Context, runID int64, reviews []factory.PullRequestReview, final bool) (bool, error)
	SetMergedPullRequestReviews(ctx context.Context, runID int64, reviews []factory.PullRequestReview) (bool, error)
	// UnwaitedPullRequests returns the PR of every work item not held for GitHub and not ended, whose reviewers may change.
	// PullRequestFollowed reports whether run runID's work item's PR is still one of them.
	UnwaitedPullRequests(ctx context.Context) ([]factory.UnwaitedPullRequest, error)
	PullRequestFollowed(ctx context.Context, runID int64) (bool, error)
	// WaitHeld reports whether a work item that has not ended is still held by run runID's wait.
	WaitHeld(ctx context.Context, runID int64) (bool, error)
	// AddFactoryEvent stores a pause or resume of the whole factory.
	AddFactoryEvent(ctx context.Context, e factory.PauseEvent) error
	// RecordPullRequestSize stores a merged pull request's size unless that pull request already has one.
	RecordPullRequestSize(ctx context.Context, size usage.PullRequestSize) error
	// UnmeasuredPullRequests lists the numbers of the work items' pull requests in repos that have no stored size.
	UnmeasuredPullRequests(ctx context.Context, repos []string) (map[string][]int, error)
	// LatestRunOfPullRequest returns the latest run of the work item whose pull request is repo's number, and the
	// work item's ref, or an error when it has none.
	LatestRunOfPullRequest(ctx context.Context, repo string, number int) (runID int64, ref string, err error)
	// Runs returns every run of the work item letter-number, oldest first.
	Runs(ctx context.Context, letter string, number int) ([]factory.Run, error)
	// RunEntries returns the entries of run runID in the order they were added.
	RunEntries(ctx context.Context, runID int64) ([]factory.Entry, error)
	// WorkItemEntries returns the entries of kind of every run of the work item letter-number, run by run oldest
	// first, each run's in the order they were added.
	WorkItemEntries(ctx context.Context, letter string, number int, kind string) ([]factory.Entry, error)
	// EndRunWithEntry appends last and ends the running run with status in one change, returning both seqs.
	// finish is what the agent handed in, zero for a failed run.
	EndRunWithEntry(ctx context.Context, runID int64, last factory.Entry, status factory.Status, reason string, finish factory.Finish,
		at time.Time) (entrySeq, endSeq int64, err error)
	// EndRunWithHistory ends the run as EndRunWithEntry does and adds history, when not nil, to its work item's history
	// in the same change.
	EndRunWithHistory(ctx context.Context, runID int64, last factory.Entry, status factory.Status, reason string, finish factory.Finish,
		at time.Time, history *factory.HistoryEntry) (entrySeq, endSeq int64, err error)
	// FinishRunAndMove appends the done entry last, then the skipped entries of to at the seqs following it, and ends
	// the running run done with finish in one change, and unless to.Station is End, moves the work item there with a queued
	// run of its next agent, returned as moved. When to.Station is a wait station, which to.Wait describes, no run is
	// queued: the work item is held there by this run, the move numbered 0 at seq endSeq-1 and the hold at endSeq. It
	// returns the done entry's seq and the seq after the whole change; a run already ended answers an error and
	// nothing changes.
	FinishRunAndMove(ctx context.Context, runID int64, last factory.Entry, finish factory.Finish, to factory.Arrival, at time.Time) (
		entrySeq, endSeq int64, moved *factory.Move, err error)
	// EndWorkItem ends the work item letter-number without an agent, as FinishRunAndMove does toward End: a new
	// main-line run at its station ends done with finish and last, the work item is ended and its wait cleared, in one
	// change. It returns the run's id, the entry's seq and the seq after the change. A work item with a queued,
	// running or waiting run answers factory.ErrStatusDiffers and nothing changes.
	EndWorkItem(ctx context.Context, letter string, number int, last factory.Entry, finish factory.Finish, at time.Time,
		history *factory.HistoryEntry) (runID, entrySeq, endSeq int64, err error)
	// FinishRunAndHold appends the done entry last and ends the running run done with finish in one change, holding
	// the work item at its station until waitFor happens, with finish's exit kept for SettleWait; nothing moves.
	FinishRunAndHold(ctx context.Context, runID int64, last factory.Entry, finish factory.Finish, waitFor string, at time.Time) (
		entrySeq, endSeq int64, err error)
	// ListGitHubWaits returns every held work item that is not settled yet.
	ListGitHubWaits(ctx context.Context) ([]factory.Wait, error)
	// AddReviewRequest records that request was posted, or tried, on the PR of the work item held by run waitRunID,
	// or answers factory.ErrHoldEnded when the hold that began at request.HeldAt has ended.
	AddReviewRequest(ctx context.Context, waitRunID int64, request factory.ReviewRequestPost) error
	// SetReviewLimits sets the tries and interval of the latest review request of run waitRunID's hold.
	SetReviewLimits(ctx context.Context, waitRunID int64, tries int, every time.Duration) error
	// ReviewAskings returns the ReviewAsking of each run in waitRunIDs whose hold got a review request.
	ReviewAskings(ctx context.Context, waitRunIDs []int64) (map[int64]factory.ReviewAsking, error)
	// AddReviewerVerdict records that reviewer was seen at at to have given a verdict on head of the PR of the work item
	// held by run waitRunID.
	AddReviewerVerdict(ctx context.Context, waitRunID int64, reviewer, head string, at time.Time) error
	// SetReviewHead records head as the head of the PR of the work item held by run waitRunID, the head a verdict
	// counts on.
	SetReviewHead(ctx context.Context, waitRunID int64, head string) error
	// LatestReviewRequest returns when the latest review request recorded in repo was posted, across every hold,
	// ended ones too; found is false when repo has none.
	LatestReviewRequest(ctx context.Context, repo string) (at time.Time, found bool, err error)
	// SettleWait appends event, then the skipped entries of to, to the held run runID, clears its work item's wait and
	// moves it to to.Station as FinishRunAndMove does, in one change. A work item no longer held by the run answers an
	// error and nothing changes.
	SettleWait(ctx context.Context, runID int64, event factory.Entry, to factory.Arrival, at time.Time) (eventSeq, endSeq int64,
		moved *factory.Move, err error)
	// ResumeHeldRun clears the wait of the work item held by run runID, queues a run of the same agent that resumes the
	// held run's claude session with prompt, appends event to that queued run and records the answered review comment
	// ids, in one change. A work item no longer held by the run answers an error and nothing changes.
	ResumeHeldRun(ctx context.Context, runID int64, event factory.Entry, prompt string, answered []string, at time.Time) (
		eventSeq, endSeq int64, err error)
	// HoldRunForSignIn queues the running run runID again, to resume its session with resumePrompt when it has one and
	// resumePrompt is not "", appends event to it and holds its work item, with its queued spawns, until a sign-in to
	// server, in one change. A work item already waiting keeps its wait, the run stays queued until that wait ends, and
	// held is false. A run no longer running answers an error and nothing changes.
	HoldRunForSignIn(ctx context.Context, runID int64, event factory.Entry, server, resumePrompt string, at time.Time) (
		eventSeq, endSeq int64, held bool, err error)
	// ReleaseSignInWait clears the sign-in wait of the work item held by run runID, so its queued run starts, and
	// appends event to the run, in one change. A work item no longer held by the run answers an error.
	ReleaseSignInWait(ctx context.Context, runID int64, event factory.Entry) (eventSeq, endSeq int64, err error)
	// QueuedResume returns how the work item's queued run resumes its agent's session, zero for a fresh start.
	QueuedResume(ctx context.Context, letter string, number int) (factory.QueuedResume, error)
	// EarlierSession returns the session of the work item's latest done main-line run at station, and the issue text of
	// its issue entry; false when there is none, when that run ran on another provider or stored no session, or when the
	// work item's latest started main-line run is a failed one at station, as on a Retry of a visit's failed run.
	EarlierSession(ctx context.Context, letter string, number int, station, provider string) (factory.EarlierSession, bool,
		error)
	// ListRunningRuns returns every running run, oldest first; ListWaitingRuns every waiting one.
	ListRunningRuns(ctx context.Context) ([]factory.RunningRun, error)
	ListWaitingRuns(ctx context.Context) ([]factory.RunningRun, error)
	// CreateJob stores an untaken job for a turn of run runID, request being the turn's request as JSON.
	CreateJob(ctx context.Context, runID int64, request []byte, at time.Time) (int64, error)
	// TakeJob gives the oldest untaken job of one of the runs runIDs to holder until leaseUntil, or answers false when
	// there is none.
	TakeJob(ctx context.Context, holder string, runIDs []int64, leaseUntil time.Time) (factory.Job, bool, error)
	// Job returns the job id.
	Job(ctx context.Context, id int64) (factory.Job, error)
	// UntakeJob gives back the job id that holder took and that has not ended, so the next take may get it.
	UntakeJob(ctx context.Context, id int64, holder string) error
	// EndJob marks the job id ended, so no runner takes it and no report is stored on it.
	EndJob(ctx context.Context, id int64) error
	// EndUnresumableJobs marks every job that has not ended as ended, but the turn jobs a runner took of running or
	// waiting runs; ResumableJobs returns those, oldest first.
	EndUnresumableJobs(ctx context.Context) error
	ResumableJobs(ctx context.Context) ([]factory.ResumableJob, error)
	// SetRunDeadline stores deadline as the end of run runID's time limit, the zero time for none; SetRunReminded stores
	// that its agent was reminded to call finish; SetRunFallback stores the prompt of the fresh session it falls back
	// to, "" for none; SetRunGrantBranch stores the branch its gateway grant names. RunResume returns what they stored,
	// with the run's MCP token hash, session and tokens, whether it is parked, and the finish box SetRunFinishBox
	// stored on it while it ran.
	SetRunDeadline(ctx context.Context, runID int64, deadline time.Time) error
	SetRunReminded(ctx context.Context, runID int64) error
	SetRunFallback(ctx context.Context, runID int64, prompt string) error
	SetRunGrantBranch(ctx context.Context, runID int64, branch string) error
	RunResume(ctx context.Context, runID int64) (factory.RunResume, error)
	SetRunFinishBox(ctx context.Context, runID int64, box factory.FinishBox) error
	// UnparkRun moves run runID, waiting for a reply or for its spawns, back to running, or answers an error wrapping
	// sqlite.ErrNotFound when it does not wait.
	UnparkRun(ctx context.Context, runID int64) error
	// CreateActionJob stores an untaken action of run runID on the work item ref, request being the action's request
	// as JSON, answered by deadline at the latest.
	CreateActionJob(ctx context.Context, runID int64, ref string, request []byte, deadline, at time.Time) (int64, error)
	// TakeActionJob gives holder the oldest untaken action of one of the work items refs, or answers false when there
	// is none.
	TakeActionJob(ctx context.Context, holder string, refs []string) (factory.Job, bool, error)
	// AnswerActionJob stores answer as the answer of the action jobID that holder holds and ends it, in one change; an
	// action held by another runner, one that has ended or one whose deadline is not after at answers
	// factory.ErrJobRefused.
	AnswerActionJob(ctx context.Context, jobID int64, holder string, answer []byte, at time.Time) error
	// RunEnded reports whether run runID is done or failed.
	RunEnded(ctx context.Context, runID int64) (bool, error)
	// AddCleanup stores the clean-up c, due at at, and returns its id.
	AddCleanup(ctx context.Context, c factory.Cleanup, at time.Time) (int64, error)
	// DueCleanups returns the clean-ups whose next try is at or before now, oldest first.
	DueCleanups(ctx context.Context, now time.Time) ([]factory.Cleanup, error)
	// DeleteCleanup removes the clean-up id; FailCleanup records a try of it that failed and makes it due at nextTry.
	DeleteCleanup(ctx context.Context, id int64) error
	FailCleanup(ctx context.Context, id int64, failure string, nextTry time.Time) error
	// CleanupSuperseded reports whether the folder the clean-up id would remove is in use again.
	CleanupSuperseded(ctx context.Context, id int64) (bool, error)
	// ExtendJobLease moves the lease of job jobID to until when holder holds it and it has not ended, and reports
	// whether it did.
	ExtendJobLease(ctx context.Context, jobID int64, holder string, until time.Time) (bool, error)
	// StoreJobReport stores report number of job jobID from its holder in one change: session unless "", entries in
	// order, an answer entry as the answer of its call in the run's latest tools entry holding it, and, when last, the
	// job's end. A number at or below the last stored is confirmed and stores nothing; one
	// past the next is refused with the next. A new report from another runner or on an ended job answers
	// factory.ErrJobRefused.
	StoreJobReport(ctx context.Context, jobID int64, holder string, number int64, entries []factory.Entry, session string,
		last bool) (factory.JobReceipt, error)
	// SetRunSession stores claude's session of run runID unless the run has one already.
	SetRunSession(ctx context.Context, runID int64, session string) error
	// ParkRun moves the running run to waiting with text as its question and appends the question entry in one
	// change, returning the entry's seq and the seq after the status change; a run not running answers an error.
	ParkRun(ctx context.Context, runID int64, question factory.Entry, text string) (entrySeq, waitSeq int64, err error)
	// ReplyToRun stores text as the pending reply to the waiting latest run of agent agentNumber at station of the work
	// item letter-number and appends reply in one change, returning the entry's seq and whether the agent is a spawned
	// one. A run not waiting, or with a reply pending already, answers factory.ErrStatusDiffers.
	ReplyToRun(ctx context.Context, letter string, number int, station string, agentNumber int, reply factory.Entry,
		text string, history *factory.HistoryEntry) (seq int64, spawned bool, err error)
	// ListRepliedRuns returns the waiting runs with a pending reply, oldest reply first.
	ListRepliedRuns(ctx context.Context) ([]factory.RepliedRun, error)
	// ResumeRun moves the waiting run with a pending reply back to running, clearing the reply's pending mark and the
	// run's MCP token, and returns the seq after the change.
	ResumeRun(ctx context.Context, runID int64) (int64, error)
	// SpawnRun stores a queued run at station spawned by run parentRunID on its work item, with the next agent number
	// there, title, message and the number of the sub-issue it builds, 0 for none, one level deeper than its spawner,
	// and returns its id and number.
	SpawnRun(ctx context.Context, parentRunID int64, station, title, message string, subissue int, at time.Time) (
		runID int64, number int, err error)
	// ListQueuedSpawns returns the queued spawned runs, oldest first; StartQueuedSpawn moves one of them to running.
	ListQueuedSpawns(ctx context.Context) ([]factory.QueuedSpawn, error)
	StartQueuedSpawn(ctx context.Context, runID int64, at time.Time) error
	// SpawnTally counts the spawns of every run of run runID's agent that are not collected, and all of them by station.
	SpawnTally(ctx context.Context, runID int64) (factory.SpawnTally, error)
	// CountUncollectedSpawns returns how many spawns of run runID's agent, made in any of its runs, are not collected.
	CountUncollectedSpawns(ctx context.Context, runID int64) (int, error)
	// ListSpawns returns the spawns of run runID's agent, made in any of its runs, oldest first.
	ListSpawns(ctx context.Context, runID int64) ([]factory.Spawn, error)
	// ParkRunOnSpawns moves the running run to waiting on its spawns and returns the seq after the change; a run not
	// running answers an error.
	ParkRunOnSpawns(ctx context.Context, runID int64) (int64, error)
	// ListCollectableSpawners returns the runs waiting on their spawns whose uncollected spawns, at least one, have all
	// ended, oldest first.
	ListCollectableSpawners(ctx context.Context) ([]factory.WaitingSpawner, error)
	// CollectSpawns marks the ended spawns of the waiting run runID's agent collected and moves the run back to
	// running, clearing its MCP token, in one change, returning their results, oldest first, its session and tokens,
	// and the seq after the change. A run not waiting on spawns that have all ended answers an error; nothing changes.
	CollectSpawns(ctx context.Context, runID int64) (factory.Collected, error)
	// SetSpawnBranch stores branch as the branch the spawned run runID works on.
	SetSpawnBranch(ctx context.Context, runID int64, branch string) error
	// SetReadHead stores head as the commit run runID last read: its checkout's HEAD or the PR head of a read_pr.
	SetReadHead(ctx context.Context, runID int64, head string) error
	// ReadHead returns the commit run runID last read, "" while it has read none.
	ReadHead(ctx context.Context, runID int64) (string, error)
	// SaveRunReview stores review as one run runID posted on its work item's PR, or is about to post when its ReviewID
	// is 0, replacing what the run stored on the same commit.
	SaveRunReview(ctx context.Context, runID int64, review factory.PostedReview) error
	// KeepRunReview stores review, which GitHub holds, as one run runID posted, and adds e to the run in one change,
	// returning e's seq; when it fails, neither is kept.
	KeepRunReview(ctx context.Context, runID int64, review factory.PostedReview, e factory.Entry) (int64, error)
	// RunReview returns the review run runID posted, or is posting, on commit, and false when it stored none there.
	RunReview(ctx context.Context, runID int64, commit string) (factory.PostedReview, bool, error)
	// DeleteRunReview forgets the review run runID stored on commit, if any.
	DeleteRunReview(ctx context.Context, runID int64, commit string) error
	// SaveCommentAttempt stores attempt as a comment run runID is about to post; it holds none for the text on the PR yet.
	SaveCommentAttempt(ctx context.Context, runID int64, attempt factory.CommentAttempt) error
	// CommentAttempt returns the attempt run runID stored for text on PR pr, and false when it stored none.
	CommentAttempt(ctx context.Context, runID int64, pr int, text string) (factory.CommentAttempt, bool, error)
	// RecordComment appends e, the entry of attempt's comment, to run runID, bumps its work item's seq and forgets the
	// attempt, in one transaction, and returns the new seq.
	RecordComment(ctx context.Context, runID int64, attempt factory.CommentAttempt, e factory.Entry) (int64, error)
	// DeleteCommentAttempt forgets the attempt run runID stored for text on PR pr, if any.
	DeleteCommentAttempt(ctx context.Context, runID int64, pr int, text string) error
	// SaveSubissueAttempt stores attempt as an issue the work item of run runID is about to create; it holds none for the
	// title yet.
	SaveSubissueAttempt(ctx context.Context, runID int64, attempt factory.SubissueAttempt) error
	// SubissueAttempt returns the attempt any run of run runID's work item stored for the task titled title, and false
	// when none did.
	SubissueAttempt(ctx context.Context, runID int64, title string) (factory.SubissueAttempt, bool, error)
	// DeleteSubissueAttempt forgets the attempt stored for the task titled title of run runID's work item, if any.
	DeleteSubissueAttempt(ctx context.Context, runID int64, title string) error
	// ReviewVerdicts returns, by identity, the latest approve or request_changes kept on the work item of run runID,
	// on any commit and from any of its runs; comments and reviews still being posted are left out.
	ReviewVerdicts(ctx context.Context, runID int64) (map[string]string, error)
}

// RestartReason is the failure reason of a run that a restart found running.
const RestartReason = "stopped by a restart"

// Engine starts a run for each work item that has none or whose latest run is queued: a worktree of its repo's
// clone, `claude -p` in it, and the output stream stored as entries. A run starts only while a runner that announced
// itself has a free place, and holds that place until it ends.
type Engine struct {
	Store      Store
	Definition *definition.Holder
	// Repos are the owner/repo names of the repos runs may work on, in the config's order.
	Repos []string
	// Interval is the time between looks for work; zero means DefaultInterval.
	Interval time.Duration
	Logger   *slog.Logger
	Now      func() time.Time
	// Events gets each stored entry and status change; nil publishes nothing.
	Events *Events
	// Listen is the host:port the HTTP server listens on, where each run's claude reaches its MCP endpoint.
	Listen string
	// JobLease is how long a runner holds a job it took or extended; zero means DefaultJobLease.
	JobLease time.Duration
	// RunnerReturnWait is how long Recover waits for the runner of a run it goes on with to extend or report on the
	// run's job; zero means DefaultRunnerReturnWait.
	RunnerReturnWait time.Duration
	// ProcessHolder is the holder of a runner that ends with this process; Recover fails at once each run whose live
	// job it holds, as no runner of that name comes back. "" goes on with every run.
	ProcessHolder string
	// ActionLimit is how long a runner has to answer any action; zero means DefaultActionLimit, or DefaultTimeLimit for
	// the actions that may run a repo's hooks or a clone.
	ActionLimit time.Duration
	// FinishGrace is how long claude may take to exit after finish ended the run; zero means DefaultFinishGrace.
	FinishGrace time.Duration
	// DesignHosts are the hosts fetch_design may download from; DesignClient downloads, nil meaning a plain client.
	DesignHosts  []string
	DesignClient *http.Client
	// Issues lists the run's repo's tickets for list_issues; nil answers list_issues an error.
	Issues TicketLister
	// Tickets rereads the work item's ticket on Retry so the new run gets its title and text as the tracker has them
	// now, on RefreshIssue, and for the end check, sets the ticket's state on each move and closes it when its PR is
	// merged at end; nil keeps the stored text on Retry and sets no state.
	Tickets TicketTracker
	// TicketComments says whether each PR's link is kept as a comment for its work item's Jira ticket.
	TicketComments bool
	// Labels adds the done label to a merged sub-issue; nil adds none.
	Labels Labeler
	// Pulls finds and opens the work item's PR for open_pr and the finish check; nil answers both an error.
	Pulls Pulls
	// Remote pushes the work item's branch for open_pr and push_branch, fetches from origin and reads its default
	// branch; with nil, open_pr and push_branch are refused and every fetch and default-branch read fails with
	// ErrNoRemote.
	Remote Remote
	// ForRun turns run runID into the GitHub clients its tools act with, in its name, calling regrant to send the run's
	// grant again when the gateway answers a *factory.UnknownRunError, and then the call once more; nil acts with
	// Pulls, Posters, Tickets and Issues, in the engine's.
	ForRun func(runID int64, regrant func(context.Context) error) RunClients
	// Posters post as the config.yaml identity each is named after, for a station whose posts_as names it.
	Posters map[string]Identity
	// IdentityOrder are the names of Posters in config.yaml's order, which a PR's reviewers are listed in; names it
	// leaves out come after it, sorted.
	IdentityOrder []string
	// PostersChecked, when set, must report true before anything is posted as an identity: until then an identity's
	// login may still turn out to repeat the main login or another identity's, which refuses the start.
	PostersChecked func() bool
	// MCPServers gives the MCP servers a station's tools may name as <server>/<tool>, by name, read once per run; nil
	// means none. Work must keep the variables each names in env and token_env from every agent's program.
	MCPServers func() map[string]config.MCPServer
	// ToolServers connects a run to the MCP servers its station names; nil fails a run at a station naming any.
	ToolServers ToolServers
	// Trust tells whose review comments read_pr shows; nil trusts nobody.
	Trust Trust
	// OutsideReviewers are the GitHub logins of the reviewers outside the factory an exit's approved may name, by name.
	OutsideReviewers map[string]string
	// OutsideReviewerOrder are the names of OutsideReviewers in config.yaml's order, as IdentityOrder is for Posters.
	OutsideReviewerOrder []string
	// MayMerge are the repositories, as owner/repo, whose pull requests merge_pr may merge; nil lets it merge none.
	MayMerge []string
	// MergeRetryDelay is the wait before merge_pr retries a merge GitHub refused because the base branch moved; zero
	// means DefaultMergeRetryDelay.
	MergeRetryDelay time.Duration
	// LostAnswerDelay is the wait between two looks for what a write to GitHub whose answer was lost did; zero means
	// github.DefaultLookDelay, and github.LookFor's 30 seconds or more a single look.
	LostAnswerDelay time.Duration
	// MergePRLimit is how long one merge_pr call may take in all; zero means DefaultMergePRLimit.
	MergePRLimit time.Duration
	// GitHubRequestTimeout is how long each GitHub request merge_pr makes may take before it gives up; zero means
	// DefaultGitHubRequestTimeout.
	GitHubRequestTimeout time.Duration
	// PRSummaryLimit is how long claude may take to write a PR's summary; zero means DefaultPRSummaryLimit.
	PRSummaryLimit time.Duration
	// exchangeTimeout, when set, replaces merge_pr's per-request timeout so a test ends a wait itself, not with time.
	exchangeTimeout func(ctx context.Context, d time.Duration) context.Context
	// actionTimer, when set, makes the timer that ends the wait for an action of the kind, so a test can have it fire early.
	actionTimer func(kind runner.ActionKind, limit time.Duration) *time.Timer

	wakeOnce sync.Once
	wake     chan struct{}
	// startsStopped is set by StopStarting: no clean-up is sent and no run starts any more, while those going on go on.
	startsStopped atomic.Bool

	jobs     jobBoard
	actions  actionBoard
	cleanups cleanupBoard
	// reattached are the runs Recover went on with, going until they end.
	reattached sync.WaitGroup
	// afterRunsOn, when set, is called in TakeJob between reading the holder's runs and looking for their jobs.
	afterRunsOn func()
	// afterHeldCleanupsRead, when set, is called in HeldPlaces between reading the clean-ups going and the places held.
	afterHeldCleanupsRead func()
	// afterActionAsked, when set, is called in act with the work item's ref before it waits for the ref's queue.
	afterActionAsked func(ref string)
	// beforeCallsWait, when set, is called in agentEnded once the agent counts as ended, before it waits for its calls.
	beforeCallsWait func()
	// beforeDetach, when set, is called in waitForJob as the engine's shutdown is about to detach a job.
	beforeDetach func()

	mu      sync.Mutex
	working int
	started int
	// runners are the announced runners' places, by holder; placesHeld the place each going run holds, by run.
	runners    map[string]*runnerPlaces
	placesHeld map[int64]*heldPlace
	// refHolders are the runners where a run of each work item ref last took a place, which its actions go to.
	refHolders map[string]string
	finishes   map[int64]*finishBox
	// servers are the MCP servers each running run is connected to, by run ID.
	servers map[int64]*runServers
	stops   map[int64]*runStop
	// grants are the grants the gateway was given for the runs that are running, by run ID, to send again when it
	// answers that it holds none, as after it started again.
	grants map[int64]factory.RunGrant
	// authorizations are the Authorization headers for git the gateway answered the grants of the runs that are running
	// with, by run ID.
	authorizations map[int64]string
	// unended are the runs whose grant the gateway did not answer ended, to end again on each pass until it does.
	unended map[int64]bool
	// endAllOwed says that ending every grant at Recover failed, so it is sent again before any grant is given.
	endAllOwed bool
	// granting is held around giving a run its grant and around ending again grants that did not end, so an end sent
	// again never lands on the grant of the same run's next turn.
	granting sync.Mutex
	// grantLocks serializes, per run, sending its grant again with ending it, so a renewal never brings back a grant
	// that ended while the gateway could not be told.
	grantLocks map[int64]*grantLock
	// refLocks holds one lock per work item ref, taken around each store change and its publication so subscribers
	// see them in seq order. Never hold one while waiting on claude or git.
	refLocks map[string]*sync.Mutex
	// noSubTasks is held from reading a run's entries to adding its no_sub_tasks event, so the event is added once.
	noSubTasks sync.Mutex
	pause      *Pause
	// admit is held for writing by Pause and for reading by each admission of main-line work, so no admission that
	// read "not paused" is still writing once Pause returns. Take it before mu, and never twice in one goroutine.
	admit sync.RWMutex

	measures background
	// measuresStopped is closed by StopMeasures, which ends the measures going on in the background.
	measuresStopped chan struct{}
	stopMeasures    sync.Once
	measuringOnce   sync.Once
}

// lockRef locks the work item ref's state changes and returns the unlock.
func (r *Engine) lockRef(ref string) func() {
	r.mu.Lock()
	if r.refLocks == nil {
		r.refLocks = map[string]*sync.Mutex{}
	}
	l, ok := r.refLocks[ref]
	if !ok {
		l = &sync.Mutex{}
		r.refLocks[ref] = l
	}
	r.mu.Unlock()
	l.Lock()
	return l.Unlock
}

// StopStarting makes Run and RunOnce send no further clean-up and start no further run, while the runs they started and
// those Recover went on with go on until their context ends.
func (r *Engine) StopStarting() {
	r.startsStopped.Store(true)
}

// Wake makes a running Run look for work at once rather than at its next tick. It never blocks.
func (r *Engine) Wake() {
	select {
	case r.wakeChan() <- struct{}{}:
	default:
	}
}

func (r *Engine) wakeChan() chan struct{} {
	r.wakeOnce.Do(func() { r.wake = make(chan struct{}, 1) })
	return r.wake
}

// Run sends the due clean-ups and looks for work at once, then on every tick, Wake or end of a run, until ctx is done,
// logging each failure. It returns once the runs it started, those Recover went on with, the clean-ups it sent and the
// measuring of the PRs they ended have stopped.
func (r *Engine) Run(ctx context.Context) {
	interval := r.Interval
	if interval <= 0 {
		interval = DefaultInterval
	}
	wake := r.wakeChan()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	defer r.StopMeasures()
	defer r.cleanups.wait()
	defer r.reattached.Wait()
	var runs sync.WaitGroup
	defer runs.Wait()
	logFailure := func(err error) {
		if ctx.Err() == nil {
			r.Logger.Error("run work items", "err", err)
		}
	}
	for {
		if err := r.sendDueCleanups(ctx); err != nil {
			logFailure(err)
		}
		if _, err := r.startWaiting(ctx, &runs, logFailure); err != nil {
			logFailure(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-wake:
		}
	}
}

// RunOnce runs every work item that has never had a run or has a queued one, as the runners' places allow, highest
// station priority first and oldest work item first among equal ones, and returns when they have all ended, the due
// clean-ups it sent have been tried and the PRs they ended are measured. A run that cannot start or fails is stored as
// failed;
// only a failing store ends RunOnce early, after the runs already going have ended.
func (r *Engine) RunOnce(ctx context.Context) error {
	var runs sync.WaitGroup
	var mu sync.Mutex
	var failure error
	failed := func(err error) {
		mu.Lock()
		defer mu.Unlock()
		failure = errors.Join(failure, err)
	}
	failedErr := func() error {
		mu.Lock()
		defer mu.Unlock()
		return failure
	}
	wake := r.wakeChan()
	for {
		// A run that ends while startWaiting reads the store is missed by those reads; its Wake brings another pass. A run
		// startWaiting starts can end before it returns, so idle alone does not prove that no such Wake is pending.
		idle, started := r.workingCount() == 0, r.startedCount()
		if err := r.sendDueCleanups(ctx); err != nil {
			failed(err)
		}
		left, err := r.startWaiting(ctx, &runs, failed)
		if err != nil || failedErr() != nil || (!left && idle && r.startedCount() == started && r.workingCount() == 0) {
			runs.Wait()
			r.reattached.Wait()
			r.cleanups.wait()
			r.measures.Wait()
			return errors.Join(err, failedErr())
		}
		select {
		case <-ctx.Done():
			runs.Wait()
			r.reattached.Wait()
			r.cleanups.wait()
			r.measures.Wait()
			return errors.Join(ctx.Err(), failedErr())
		case <-wake:
		}
	}
}

// startWaiting starts runs for replied agents, spawners whose spawns have all ended, queued spawns and work items
// without a run or with a queued one, while a runner has a free place. They start highest station priority first,
// a spawned run with its own station's priority; equal ones in that order of kinds, replies by reply time, spawners and
// queued spawns by run, visits by work item age. A running agent is never stopped for a higher priority. Each run goes
// on in runs, reports a failing store to failed and wakes the engine when it ends. left says whether work may be
// waiting for a free place; the error is only a failing store or ctx ending. A start that fails does not keep the
// others from starting; its error is returned after them. While paused, only the work of agents still running starts:
// their replied spawned runs, collectable spawners and queued spawns; each main-line start goes through Admit, and one
// it holds does not keep the others from starting. Work held by the pause is not left, as only Resume, which wakes the
// engine, can start it. First it ends again the grants whose end the gateway failed, with endUnended, and renews those
// of the runs going on, with renewHeld. While ending every grant of the earlier process still fails, nothing starts, as
// no grant could be given; a later pass tries again.
func (r *Engine) startWaiting(ctx context.Context, runs *sync.WaitGroup, failed func(error)) (left bool, startErr error) {
	r.endUnended(ctx)
	r.renewHeld(ctx)
	if r.startsStopped.Load() {
		return false, nil
	}
	if r.endAllStillOwed() {
		return false, nil
	}
	// Removing every temporary folder would remove a new run's TMPDIR; its end wakes the engine.
	if r.cleanups.clearingTmp() {
		return true, nil
	}
	// Without a free place only a run that no runner can run starts, to fail with why.
	if !r.placeFree() && !r.someProviderUnrunnable() {
		return true, nil
	}
	starts, err := r.waitingStarts(ctx, runs, failed)
	if err != nil {
		return false, err
	}
	priority := stationPriorities(*r.Definition.Current())
	slices.SortStableFunc(starts, func(a, b waitingStart) int {
		return cmp.Compare(priority(b.factory, b.station), priority(a.factory, a.station))
	})
	for _, w := range starts {
		if err := ctx.Err(); err != nil {
			return true, errors.Join(startErr, err)
		}
		if r.startsStopped.Load() {
			return false, startErr
		}
		res, ok := r.reservePlace(w.ref, w.provider)
		if !ok {
			left = true
			continue
		}
		outcome, err := w.start(res)
		r.cancelReservation(res)
		if err != nil {
			startErr = errors.Join(startErr, err)
			continue
		}
		if outcome == turnGoing {
			left = true
		}
	}
	return left, startErr
}

// startOutcome is what trying a waitingStart gave.
type startOutcome int

const (
	started startOutcome = iota
	// turnGoing is a run whose turn has not ended yet; its end wakes the engine.
	turnGoing
	// heldByPause is main-line work the pause keeps from starting until Resume.
	heldByPause
	// endedBeforeStart is a work item that ended after it was listed as waiting, so nothing starts.
	endedBeforeStart
)

// waitingStart is one run waiting for a free place: the station whose priority it starts with, the provider that
// station runs on, which a runner it takes a place on must be able to start, and how it starts.
type waitingStart struct {
	factory, station, ref, provider string
	start                           func(*placeReservation) (startOutcome, error)
}

// waitingStarts lists every run waiting for a free place in the order equal priorities start in: replied runs,
// collectable spawners, queued spawns and then waiting work items, each in the store's order.
func (r *Engine) waitingStarts(ctx context.Context, runs *sync.WaitGroup, failed func(error)) ([]waitingStart, error) {
	replied, err := r.Store.ListRepliedRuns(ctx)
	if err != nil {
		return nil, err
	}
	spawners, err := r.Store.ListCollectableSpawners(ctx)
	if err != nil {
		return nil, err
	}
	spawns, err := r.Store.ListQueuedSpawns(ctx)
	if err != nil {
		return nil, err
	}
	items, err := r.Store.ListWaitingWorkItems(ctx)
	if err != nil {
		return nil, err
	}
	starts := make([]waitingStart, 0, len(replied)+len(spawners)+len(spawns)+len(items))
	add := func(factoryKey, station, ref string, start func(res *placeReservation) (startOutcome, error)) {
		provider := r.providerAt(factoryKey, station)
		starts = append(starts, waitingStart{factoryKey, station, ref, provider, start})
	}
	for _, rr := range replied {
		add(rr.Item.Factory, runStation(rr.Item, rr.Spawn), rr.Item.Ref(), func(res *placeReservation) (startOutcome, error) {
			return r.startReplied(ctx, rr, res, runs, failed)
		})
	}
	for _, ws := range spawners {
		add(ws.Item.Factory, runStation(ws.Item, ws.Spawn), ws.Item.Ref(), func(res *placeReservation) (startOutcome, error) {
			return r.startCollecting(ctx, ws, res, runs, failed)
		})
	}
	for _, sp := range spawns {
		add(sp.Item.Factory, sp.Station, sp.Item.Ref(), func(res *placeReservation) (startOutcome, error) {
			return r.startQueuedSpawn(ctx, sp, res, runs, failed)
		})
	}
	for _, w := range items {
		add(w.Factory, w.Station, w.Ref(), func(res *placeReservation) (startOutcome, error) {
			return r.startVisit(ctx, w, res, runs, failed)
		})
	}
	return starts, nil
}

// runStation is the station a run of item works at: its spawn's when it is a spawned run, else the work item's.
func runStation(item factory.WorkItem, spawn *factory.QueuedSpawn) string {
	if spawn != nil {
		return spawn.Station
	}
	return item.Station
}

func (r *Engine) startReplied(ctx context.Context, rr factory.RepliedRun, res *placeReservation, runs *sync.WaitGroup, failed func(error),
) (startOutcome, error) {
	if _, going := r.finishBox(rr.ID); going {
		return turnGoing, nil
	}
	admitted, err := r.admitUnlessSpawned(rr.Spawn, func() error {
		return r.resumeRun(ctx, rr.ID, rr.Item.Ref(), spawnAgent(rr.Spawn))
	})
	if err != nil || !admitted {
		return heldByPause, err
	}
	release := r.takePlace(rr.ID, rr.Item.Ref(), res)
	runs.Go(func() {
		defer r.Wake()
		defer release()
		start := agentStart{spawn: rr.Spawn, resume: &resumeTurn{
			session: rr.Session, prompt: replyPrompt(rr.Reply), usage: rr.Usage, inPlace: true,
		}}
		if err := r.runStarted(ctx, rr.ID, rr.Item, start); err != nil {
			failed(err)
		}
	})
	return started, nil
}

func (r *Engine) startCollecting(ctx context.Context, ws factory.WaitingSpawner, res *placeReservation, runs *sync.WaitGroup, failed func(error),
) (startOutcome, error) {
	if _, going := r.finishBox(ws.ID); going {
		return turnGoing, nil
	}
	c, err := r.collect(ctx, ws)
	if err != nil {
		return started, err
	}
	release := r.takePlace(ws.ID, ws.Item.Ref(), res)
	runs.Go(func() {
		defer r.Wake()
		defer release()
		start := agentStart{spawn: ws.Spawn, resume: &resumeTurn{
			session: c.Session, prompt: spawnResultsPrompt(c.Results), usage: c.Usage, inPlace: true,
		}}
		if err := r.runStarted(ctx, ws.ID, ws.Item, start); err != nil {
			failed(err)
		}
	})
	return started, nil
}

func (r *Engine) startQueuedSpawn(ctx context.Context, sp factory.QueuedSpawn, res *placeReservation, runs *sync.WaitGroup, failed func(error),
) (startOutcome, error) {
	if err := r.startSpawn(ctx, sp.ID, sp.Item.Ref()); err != nil {
		return started, err
	}
	release := r.takePlace(sp.ID, sp.Item.Ref(), res)
	runs.Go(func() {
		defer r.Wake()
		defer release()
		start := agentStart{spawn: &sp}
		if sp.Resume.Prompt != "" {
			start.resume = &resumeTurn{
				session: sp.Resume.Session, prompt: sp.Resume.Prompt, usage: sp.Resume.Usage, inPlace: true,
			}
		}
		if err := r.runStarted(ctx, sp.ID, sp.Item, start); err != nil {
			failed(err)
		}
	})
	return started, nil
}

func (r *Engine) startVisit(ctx context.Context, w factory.WorkItem, res *placeReservation, runs *sync.WaitGroup, failed func(error),
) (startOutcome, error) {
	var runID int64
	var start agentStart
	admitted, err := r.Admit(func() (err error) {
		if w, err = r.onlyServedRepo(ctx, w); err != nil {
			return err
		}
		runID, start, err = r.startRun(ctx, w)
		return err
	})
	if errors.Is(err, factory.ErrWorkItemEnded) {
		r.Logger.Info("not starting a run of a work item that has ended", "work_item", w.Ref())
		return endedBeforeStart, nil
	}
	if err != nil || !admitted {
		return heldByPause, err
	}
	release := r.takePlace(runID, w.Ref(), res)
	runs.Go(func() {
		defer r.Wake()
		defer release()
		if err := r.runStarted(ctx, runID, w, start); err != nil {
			failed(err)
		}
	})
	return started, nil
}

// stationPriorities returns the priority of a station of the factory with a key in def; a station or factory def no
// longer has counts as 0.
func stationPriorities(def factory.Definition) func(factoryKey, station string) int {
	type place struct{ factory, station string }
	priorities := map[place]int{}
	for _, f := range def.Factories {
		for _, st := range f.Stations {
			priorities[place{f.Key, st.Name}] = st.Priority
		}
	}
	return func(factoryKey, station string) int {
		return priorities[place{factoryKey, station}]
	}
}

// resumeRun moves the replied waiting run runID of the work item ref back to running and publishes its status, for
// agent when the run is spawned.
func (r *Engine) resumeRun(ctx context.Context, runID int64, ref string, agent *AgentRef) error {
	unlock := r.lockRef(ref)
	defer unlock()
	seq, err := r.Store.ResumeRun(ctx, runID)
	if err != nil {
		return err
	}
	r.Events.Publish(Event{WorkItem: ref, Seq: seq, Status: factory.RunRunning, Agent: agent})
	return nil
}

// Retry queues a new run of the work item letter-number, which the engine starts as it would a new work item, and
// publishes its running status. Only a work item whose latest run failed can be retried; any other answers
// ErrNotRetryable. The old runs and their entries stay stored. The issue's title and body are first reread from
// GitHub and stored with the queued run, so the run never starts from the text they replace. A non-empty note is
// stored with the queued run, whose prompt gives it to the agent. history, when not nil, is added to the work item's
// history with the queued run, in one change, as for the other methods that take one.
func (r *Engine) Retry(ctx context.Context, letter string, number int, note string, history *factory.HistoryEntry,
) error {
	ref := factory.Ref(letter, number)
	failedRunID, err := r.latestFailedRun(ctx, letter, number)
	if err != nil {
		return fmt.Errorf("retry %s: %w", ref, err)
	}
	text, err := r.changedIssueText(ctx, letter, number, ref)
	if err != nil {
		return err
	}
	if err := r.queueRetry(ctx, letter, number, ref, failedRunID, text, note, history); err != nil {
		return err
	}
	r.Wake()
	return nil
}

// latestFailedRun returns the ID of the work item's latest main-line run when it failed, else ErrNotRetryable.
func (r *Engine) latestFailedRun(ctx context.Context, letter string, number int) (int64, error) {
	runs, err := r.Store.Runs(ctx, letter, number)
	if err != nil {
		return 0, err
	}
	for i := len(runs) - 1; i >= 0; i-- {
		if runs[i].SpawnedBy != nil {
			continue
		}
		if runs[i].Status != factory.RunFailed {
			return 0, ErrNotRetryable
		}
		return runs[i].ID, nil
	}
	return 0, ErrNotRetryable
}

// changedIssueText returns the work item's ticket title and text as its tracker has them now when they differ from
// the stored ones, else nil. The tracker failing keeps the stored text, so a retry never waits on it; only a failing
// store is an error.
func (r *Engine) changedIssueText(ctx context.Context, letter string, number int, ref string) (*factory.IssueText, error) {
	if r.Tickets == nil {
		return nil, nil
	}
	w, err := r.Store.WorkItem(ctx, letter, number)
	if err != nil {
		return nil, fmt.Errorf("retry %s: read work item: %w", ref, err)
	}
	if w.Ticket == nil {
		return nil, nil
	}
	tk, err := r.Tickets.Read(ctx, w.Ticket.Key)
	if err != nil {
		r.Logger.Warn("reread ticket on retry", "workItem", ref, "err", err)
		return nil, nil
	}
	if tk.Title == w.Title && tk.Text == w.Body {
		return nil, nil
	}
	return &factory.IssueText{Title: tk.Title, Body: tk.Text}, nil
}

func (r *Engine) queueRetry(ctx context.Context, letter string, number int, ref string, failedRunID int64,
	text *factory.IssueText, note string, history *factory.HistoryEntry,
) error {
	unlock := r.lockRef(ref)
	defer unlock()
	seq, err := r.Store.QueueRetry(ctx, letter, number, failedRunID, r.now(), text, note, history)
	if errors.Is(err, factory.ErrStatusDiffers) {
		return fmt.Errorf("retry %s: %w", ref, ErrNotRetryable)
	}
	if err != nil {
		return fmt.Errorf("retry %s: %w", ref, err)
	}
	r.Events.Publish(Event{WorkItem: ref, Seq: seq, Status: factory.RunRunning})
	return nil
}

// RefreshIssue rereads the work item letter-number's ticket title and text from its tracker and, when they changed,
// stores them for its next run without queueing one; it reports whether they changed. A work item without a ticket
// answers ErrNoIssue, and the tracker failing, or no tracker, an error wrapping ErrIssueUnreadable. history, when not
// nil, is added with the text, or alone when it did not change, with Detail saying whether it changed.
func (r *Engine) RefreshIssue(ctx context.Context, letter string, number int, history *factory.HistoryEntry) (bool,
	error,
) {
	ref := factory.Ref(letter, number)
	w, err := r.Store.WorkItem(ctx, letter, number)
	if err != nil {
		return false, fmt.Errorf("refresh issue of %s: %w", ref, err)
	}
	if w.Ticket == nil {
		return false, fmt.Errorf("refresh issue of %s: %w", ref, ErrNoIssue)
	}
	if r.Tickets == nil {
		return false, fmt.Errorf("refresh issue of %s: %w: no tracker client", ref, ErrIssueUnreadable)
	}
	tk, err := r.Tickets.Read(ctx, w.Ticket.Key)
	if err != nil {
		return false, fmt.Errorf("refresh issue of %s: %w: %w", ref, ErrIssueUnreadable, err)
	}
	changed := tk.Title != w.Title || tk.Text != w.Body
	history, err = withDetail(history, struct {
		Changed bool `json:"changed"`
	}{Changed: changed})
	if err != nil {
		return false, fmt.Errorf("refresh issue of %s: %w", ref, err)
	}
	switch {
	case changed:
		err = r.Store.SetIssueText(ctx, letter, number, factory.IssueText{Title: tk.Title, Body: tk.Text}, history)
	case history != nil:
		err = r.Store.AddWorkItemHistory(ctx, letter, number, *history)
	}
	if err != nil {
		return false, fmt.Errorf("refresh issue of %s: %w", ref, err)
	}
	if changed {
		r.Events.Changed(ref)
	}
	return changed, nil
}

// Recover goes on with each run left running by an earlier process whose turn's job a runner took and has not ended:
// the run keeps its grant at the gateway, which is renewed, and its MCP token, and waits up to RunnerReturnWait for
// that runner to extend or report on the job, after which it goes on as it would have without the restart, or fails
// with RunnerLostReason; a job ProcessHolder holds is ended as if no runner had taken it. Recover ends every other
// job left by an earlier process, taken or not, so no runner takes one and no report is stored on one, and every
// other grant the gateway holds. It ends every other run left running as
// failed with RestartReason and a failed entry saying it, and stores the removal of those runs' worktrees and a prune
// of each clone's worktree list as clean-ups. It also stores the removal of everything under <home>/tmp when it goes
// on with no run, whether or not any run was left running, and else the removal of each failed run's temporary folder.
// Waiting runs, and their worktrees, are left as they are: a reply or their spawns' ends resume them from the stored
// session with a new TMPDIR. Recover goes on with the turn that parked a waiting run, whose job a runner took and has
// not ended, as with a running run's, and leaves the run waiting once it ends. It then sends the due clean-ups, those
// left from before the restart too, without waiting for them: with no runner announced yet, they go once one is. Call
// it before Run or RunOnce, with the context the runs it goes on with run under: a run they started would be failed
// too. Its error is only a failing store.
func (r *Engine) Recover(ctx context.Context) error {
	if err := r.Store.EndUnresumableJobs(ctx); err != nil {
		return fmt.Errorf("recover jobs: %w", err)
	}
	resumable, err := r.Store.ResumableJobs(ctx)
	if err != nil {
		return fmt.Errorf("recover jobs: %w", err)
	}
	running, err := r.Store.ListRunningRuns(ctx)
	if err != nil {
		return fmt.Errorf("recover running runs: %w", err)
	}
	waiting, err := r.Store.ListWaitingRuns(ctx)
	if err != nil {
		return fmt.Errorf("recover waiting runs: %w", err)
	}
	live := map[int64]factory.ResumableJob{}
	for _, job := range resumable {
		if r.ProcessHolder != "" && job.Holder == r.ProcessHolder {
			if err := r.Store.EndJob(ctx, job.ID); err != nil {
				return fmt.Errorf("recover jobs: %w", err)
			}
			continue
		}
		if older, ok := live[job.RunID]; ok {
			if err := r.Store.EndJob(ctx, older.ID); err != nil {
				return fmt.Errorf("recover jobs: %w", err)
			}
		}
		live[job.RunID] = job
	}
	// No other run of an earlier process goes on, so every other grant the gateway kept is ended, also one whose end it
	// could not keep.
	if err := r.remote().EndAllRuns(ctx, slices.Sorted(maps.Keys(live))); err != nil {
		r.Logger.Error("end every run's grant at the gateway", "err", err)
		r.mu.Lock()
		r.endAllOwed = true
		r.mu.Unlock()
	}
	var failing []factory.RunningRun
	wentOn := false
	for _, rr := range running {
		job, ok := live[rr.ID]
		if !ok {
			failing = append(failing, rr)
			continue
		}
		went, err := r.reattach(ctx, rr, job)
		if err != nil {
			return fmt.Errorf("recover run %d of %s: %w", rr.ID, factory.Ref(rr.Letter, rr.Number), err)
		}
		if went {
			wentOn = true
			continue
		}
		if err := r.Store.EndJob(ctx, job.ID); err != nil {
			return fmt.Errorf("recover run %d of %s: %w", rr.ID, factory.Ref(rr.Letter, rr.Number), err)
		}
		r.endGrant(ctx, rr.ID, r.Logger)
		failing = append(failing, rr)
	}
	for _, rr := range waiting {
		job, ok := live[rr.ID]
		if !ok {
			continue
		}
		went, err := r.reattach(ctx, rr, job)
		if err != nil {
			return fmt.Errorf("recover waiting run %d of %s: %w", rr.ID, factory.Ref(rr.Letter, rr.Number), err)
		}
		if went {
			wentOn = true
			continue
		}
		// The run waits as it would have once its parking turn ended.
		if err := r.Store.EndJob(ctx, job.ID); err != nil {
			return fmt.Errorf("recover waiting run %d of %s: %w", rr.ID, factory.Ref(rr.Letter, rr.Number), err)
		}
		r.endGrant(ctx, rr.ID, r.Logger)
	}
	for _, rr := range failing {
		if err := r.failRecovered(ctx, rr, wentOn); err != nil {
			return err
		}
	}
	// The removal of every temporary folder would end the processes of the runs that go on.
	if !wentOn {
		if err := r.cleanUp(ctx, factory.Cleanup{Kind: factory.CleanupRemoveLeftovers}); err != nil {
			return fmt.Errorf("recover temporary folders: %w", err)
		}
	}
	if len(running) > 0 {
		if err := r.cleanUp(ctx, factory.Cleanup{Kind: factory.CleanupPrune}); err != nil {
			return fmt.Errorf("recover worktree lists: %w", err)
		}
	}
	if err := r.sendDueCleanups(ctx); err != nil {
		return fmt.Errorf("recover clean-ups: %w", err)
	}
	return nil
}

// failRecovered stores the removal of the worktree of rr, a run left running by an earlier process, and, when
// releaseTmp, of its temporary folder as clean-ups, and ends it failed with RestartReason.
func (r *Engine) failRecovered(ctx context.Context, rr factory.RunningRun, releaseTmp bool) error {
	ref := factory.Ref(rr.Letter, rr.Number)
	spawnRunID := int64(0)
	if rr.ParentRunID != 0 {
		spawnRunID = rr.ID
	}
	cleanups := lostRunCleanups(ref, rr.Repo, rr.ID, spawnRunID)
	if releaseTmp {
		cleanups = append(cleanups, factory.Cleanup{Kind: factory.CleanupReleaseTmp, WorkItem: ref, RunID: rr.ID})
	}
	for _, c := range cleanups {
		if err := r.cleanUp(ctx, c); err != nil {
			return fmt.Errorf("recover run %d of %s: %w", rr.ID, ref, err)
		}
	}
	if rr.ParentRunID != 0 {
		// Nothing subscribes before the engine starts, so the ended run's agent need not be named.
		if err := r.endSpawned(ctx, rr.ID, ref, nil, RestartReason, nil); err != nil {
			return fmt.Errorf("recover spawned run %d of %s: %w", rr.ID, ref, err)
		}
		return nil
	}
	w := factory.WorkItem{Letter: rr.Letter, Number: rr.Number, Repo: rr.Repo}
	if err := r.end(ctx, rr.ID, w, RestartReason, nil); err != nil {
		return fmt.Errorf("recover run %d of %s: %w", rr.ID, ref, err)
	}
	return nil
}

func (r *Engine) workingCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.working
}

// startedCount is how many times a run has taken a place.
func (r *Engine) startedCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.started
}

// startRun stores a new running run of w that opens with its issue entry and, when w had an earlier agent, the
// handoff from them, which it returns.
func (r *Engine) startRun(ctx context.Context, w factory.WorkItem) (int64, agentStart, error) {
	started := r.now()
	resume, err := r.Store.QueuedResume(ctx, w.Letter, w.Number)
	if err != nil {
		return 0, agentStart{}, err
	}
	earlier, err := r.Store.EarlierAgents(ctx, w.Letter, w.Number)
	if err != nil {
		return 0, agentStart{}, err
	}
	// The work item entered its factory at its first agent's station, so that station's label is the one it carries.
	entry := w.Station
	if len(earlier) > 0 {
		entry = earlier[0].Station
	}
	label := ""
	if github.IssueNumber(w.Ticket) != 0 {
		_, entered, _ := r.findStation(w.Factory, entry)
		label = entered.StartsOn.Label
	}
	issue, err := factory.NewEntry(factory.KindIssue, factory.IssueData{Title: w.Title, Body: w.Body, Label: label, At: formatTime(started)},
		started)
	if err != nil {
		return 0, agentStart{}, fmt.Errorf("start run of %s: %w", w.Ref(), err)
	}
	entries := []factory.Entry{issue}
	if resume.IssueUpdated {
		updated, err := factory.NewEntry(factory.KindEvent, factory.EventData{Event: factory.EventIssueUpdated, At: formatTime(started)}, started)
		if err != nil {
			return 0, agentStart{}, fmt.Errorf("start run of %s: %w", w.Ref(), err)
		}
		entries = append(entries, updated)
	}
	data, hasHandoff := newHandoff(earlier)
	// A resumed session already holds its earlier agents' handoff.
	hasHandoff = hasHandoff && resume.Prompt == ""
	if hasHandoff {
		if data.Conflict, err = r.heldConflict(ctx, w, earlier); err != nil {
			return 0, agentStart{}, err
		}
		handoff, err := factory.NewEntry(factory.KindHandoff, data, started)
		if err != nil {
			return 0, agentStart{}, fmt.Errorf("start run of %s: %w", w.Ref(), err)
		}
		entries = append(entries, handoff)
	}
	returning, err := r.returningSession(ctx, w, resume)
	if err != nil {
		return 0, agentStart{}, err
	}
	unlock := r.lockRef(w.Ref())
	runID, seq, err := r.Store.StartRun(ctx, w.Letter, w.Number, started, entries[0], entries[1:]...)
	if err != nil {
		unlock()
		return 0, agentStart{}, err
	}
	first := seq - int64(len(entries)) + 1
	for i := range entries {
		entries[i].Seq = first + int64(i)
		r.Events.Publish(Event{WorkItem: w.Ref(), Seq: entries[i].Seq, Entry: &entries[i]})
	}
	unlock()
	switch {
	case resume.Prompt != "":
		// In place: a run held mid-run for a sign-in left its worktree; any other's is gone, so it gets a fresh one.
		return runID, agentStart{resume: &resumeTurn{
			session: resume.Session, prompt: resume.Prompt, usage: resume.Usage, inPlace: true,
		}}, nil
	case returning != nil:
		var handoff *factory.HandoffData
		if hasHandoff {
			handoff = &data
		}
		return runID, agentStart{returning: &returnVisit{earlier: *returning, handoff: handoff}}, nil
	case hasHandoff:
		return runID, agentStart{handoff: &data, thread: resume.Session, note: resume.Note}, nil
	}
	return runID, agentStart{thread: resume.Session, note: resume.Note}, nil
}

// returningSession is the earlier visit's session or thread a new visit of w to a context: resume station goes on with,
// nil when the visit starts fresh: at another station, a first visit, an earlier visit on another provider, a Retry of
// the visit's own run, or a queued run that resumes a session of its own.
func (r *Engine) returningSession(ctx context.Context, w factory.WorkItem, resume factory.QueuedResume) (*returningSession,
	error,
) {
	_, station, found := r.findStation(w.Factory, w.Station)
	if !found || station.Context != "resume" || resume.Session != "" || resume.Prompt != "" {
		return nil, nil
	}
	provider := station.RunsOn()
	earlier, ok, err := r.Store.EarlierSession(ctx, w.Letter, w.Number, w.Station, provider)
	if err != nil || !ok {
		return nil, err
	}
	return &returningSession{EarlierSession: earlier, Provider: provider}, nil
}

// returningSession is an earlier session a return visit goes on with, and the provider it was chosen for.
type returningSession struct {
	factory.EarlierSession
	Provider string
}

// returnStart is how the return visit v of w to station starts: resuming v's session, or as a fresh start when a reload
// since v was chosen made station context: fresh or moved it to another provider. Its prompts are built from station,
// the same snapshot the run executes with.
func returnStart(station factory.Station, w factory.WorkItem, v returnVisit) agentStart {
	if station.Context != "resume" || station.RunsOn() != v.earlier.Provider {
		return agentStart{handoff: v.handoff}
	}
	return agentStart{resume: &resumeTurn{
		session: v.earlier.Session, prompt: returnPrompt(station, w, v.earlier.EarlierSession, v.handoff),
		fallback: freshPrompt(station, w, v.handoff, ""),
	}}
}

// runStarted runs the agent of the started run runID of w as start says, and ends the run. Its error is only a failing
// store or a shutdown. A shutdown leaves the run running for the restart to pick up; a store failure ends it failed
// when the store still accepts that, else leaves it running too.
func (r *Engine) runStarted(ctx context.Context, runID int64, w factory.WorkItem, start agentStart) error {
	stationName := w.Station
	if start.spawn != nil {
		stationName = start.spawn.Station
	}
	// Read first: a change of the servers' names reloads the definition, and the station must be read after it.
	configured := r.configuredServers()
	fac, station, found := r.findStation(w.Factory, stationName)
	if start.spawn != nil {
		station = spawnedStation(station)
	}
	if start.returning != nil {
		start = returnStart(station, w, *start.returning)
	}
	end := func(ctx context.Context, reason string, finish *factory.Finish) error {
		if start.spawn != nil {
			return r.endSpawned(ctx, runID, w.Ref(), spawnAgent(start.spawn), reason, finish)
		}
		return r.end(ctx, runID, w, reason, finish)
	}
	log := r.Logger.With("work_item", w.Ref(), "run", runID)
	box := r.openFinishBox(ctx, runID, w)
	// The box stays open until the run has ended, so a finish call in between answers that the run has ended.
	defer r.closeFinishBox(runID)
	var failedWith string
	var endErr error
	endFailed := func(reason string) error { return end(context.WithoutCancel(ctx), reason, nil) }
	defer func() { r.forgetStop(runID, failedWith, endErr, endFailed) }()
	if found {
		reason, finish, err := r.runAgent(ctx, runID, w, start, fac, station, configured, box, log)
		var runErr error
		failedWith, endErr, runErr = r.settleRun(ctx, runID, w, spawnAgent(start.spawn), box, reason, finish, err, end)
		return runErr
	}
	reason := fmt.Sprintf("Station %s of factory %s is not in the definition.", stationName, w.Factory)
	if endErr = end(context.WithoutCancel(ctx), reason, nil); endErr != nil {
		return endErr
	}
	failedWith = reason
	return nil
}

// settleRun ends run runID of w, whose agent ended with reason, finish and err as runAgent returns them, through end,
// or leaves it to wait: for the person's reply when its agent asked, for a sign-in when box holds it for one, or for
// the restart when ctx ended. It returns the reason the run was stored failed with, "" when it was not, the store's
// error when the run's end could not be stored, and the error the run's goroutine returns.
func (r *Engine) settleRun(ctx context.Context, runID int64, w factory.WorkItem, agent *AgentRef, box *finishBox,
	reason string, finish *factory.Finish, err error, end func(context.Context, string, *factory.Finish) error,
) (failedWith string, endErr, runErr error) {
	if errors.Is(err, errDetached) {
		return "", nil, nil
	}
	if box.hasAsked() {
		// The run waits for the person's reply; returning frees its working slot.
		return "", nil, err
	}
	if server, resume := box.signInHold(); server != "" && err == nil {
		endErr = r.holdForSignIn(context.WithoutCancel(ctx), runID, w, agent, server, resume)
		return "", endErr, endErr
	}
	if err != nil {
		if ctx.Err() != nil {
			return "", nil, err
		}
		endErr = end(context.WithoutCancel(ctx), "Could not store the run's output: "+err.Error(), nil)
		return "", endErr, errors.Join(err, endErr)
	}
	if reason != "" && ctx.Err() != nil {
		return "", nil, ctx.Err()
	}
	if endErr = end(context.WithoutCancel(ctx), reason, finish); endErr != nil {
		return "", endErr, endErr
	}
	if finish == nil {
		failedWith = reason
	}
	return failedWith, nil, nil
}

// end stores the run of w as done with a done entry holding finish's summary when reason is empty, moving w to
// finish's exit and its issue's station label with it, else as failed with a failed entry saying reason. It publishes
// the entry, then the move, or the status when the run failed or its exit is End. At a station that waits_for something
// a done run whose exit leaves the station holds w there instead, waiting, until CheckWaits settles it, as does a finish
// with HoldFor.
func (r *Engine) end(ctx context.Context, runID int64, w factory.WorkItem, reason string, finish *factory.Finish) error {
	at := r.now()
	if reason == "" && finish != nil {
		if finish.HoldFor != "" {
			return r.endHeld(ctx, runID, w.Ref(), *finish, finish.HoldFor, at)
		}
		if _, st, _ := r.station(w); st.WaitsFor != "" && finish.Next != w.Station {
			return r.endHeld(ctx, runID, w.Ref(), *finish, st.WaitsFor, at)
		}
		// Outside lockRef: GitHub may be slow, and a failed GitHub call must not hold up or fail the move.
		to, ok := r.finishedArrival(runID, finish.Next)
		if !ok {
			var err error
			if to, _, err = r.moveToolSet(w, runID).arrival(ctx, finish.Next); err != nil {
				return err
			}
		}
		if err := r.endDone(ctx, runID, w.Ref(), *finish, to, at); err != nil {
			return err
		}
		r.moveTicket(ctx, w, to.Station)
		r.closeOutOnEnd(ctx, w, runID, to.Station)
		r.measureOnEnd(ctx, w, runID, to.Station)
		return nil
	}
	ref := w.Ref()
	if reason == "" {
		reason = "claude exited without a result"
	}
	entry, err := factory.NewEntry(factory.KindFailed, factory.EndData{At: formatTime(at), Text: reason}, at)
	if err != nil {
		return fmt.Errorf("end run %d: %w", runID, err)
	}
	unlock := r.lockRef(ref)
	defer unlock()
	entrySeq, endSeq, err := r.Store.EndRunWithHistory(ctx, runID, entry, factory.RunFailed, reason, factory.Finish{}, at,
		r.stopHistory(runID, factory.RunFailed, reason))
	if err != nil {
		return err
	}
	entry.Seq = entrySeq
	r.Events.Publish(Event{WorkItem: ref, Seq: entrySeq, Entry: &entry})
	r.Events.Publish(Event{WorkItem: ref, Seq: endSeq, Status: factory.RunFailed})
	return nil
}

func doneEntry(runID int64, finish factory.Finish, at time.Time) (factory.Entry, error) {
	entry, err := factory.NewEntry(factory.KindDone, factory.EndData{
		At: formatTime(at), Text: finish.Summary, Outcome: finish.Outcome, Next: finish.Next,
	}, at)
	if err != nil {
		return factory.Entry{}, fmt.Errorf("end run %d: %w", runID, err)
	}
	return entry, nil
}

// endHeld stores the run done and holds its work item ref at its station waiting for waitFor, then publishes the done
// entry and the waiting status.
func (r *Engine) endHeld(ctx context.Context, runID int64, ref string, finish factory.Finish, waitFor string,
	at time.Time,
) error {
	entry, err := doneEntry(runID, finish, at)
	if err != nil {
		return err
	}
	unlock := r.lockRef(ref)
	defer unlock()
	entrySeq, endSeq, err := r.Store.FinishRunAndHold(ctx, runID, entry, finish, waitFor, at)
	if err != nil {
		return err
	}
	entry.Seq = entrySeq
	r.Events.Publish(Event{WorkItem: ref, Seq: entrySeq, Entry: &entry})
	r.Events.Publish(Event{WorkItem: ref, Seq: endSeq, Status: factory.RunWaiting})
	return nil
}

func (r *Engine) endDone(ctx context.Context, runID int64, ref string, finish factory.Finish, to factory.Arrival, at time.Time) error {
	entry, err := doneEntry(runID, finish, at)
	if err != nil {
		return err
	}
	unlock := r.lockRef(ref)
	defer unlock()
	entrySeq, endSeq, moved, err := r.Store.FinishRunAndMove(ctx, runID, entry, finish, to, at)
	if err != nil {
		return err
	}
	entry.Seq = entrySeq
	r.Events.Publish(Event{WorkItem: ref, Seq: entrySeq, Entry: &entry})
	for i := range to.Skipped {
		to.Skipped[i].Seq = entrySeq + 1 + int64(i)
		r.Events.Publish(Event{WorkItem: ref, Seq: to.Skipped[i].Seq, Entry: &to.Skipped[i]})
	}
	r.publishMove(ref, endSeq, moved)
	return nil
}

// publishMove publishes where a change ending at endSeq sent the work item ref: the move, then the waiting status at a
// wait station, or the done status when moved is nil.
func (r *Engine) publishMove(ref string, endSeq int64, moved *factory.Move) {
	switch {
	case moved == nil:
		r.Events.Publish(Event{WorkItem: ref, Seq: endSeq, Status: factory.RunDone})
	case moved.Number == 0:
		r.Events.Publish(Event{WorkItem: ref, Seq: endSeq - 1, Moved: moved})
		r.Events.Publish(Event{WorkItem: ref, Seq: endSeq, Status: factory.RunWaiting})
	default:
		r.Events.Publish(Event{WorkItem: ref, Seq: endSeq, Moved: moved})
	}
}

// waitStation describes station of factory when it is a wait station, and is zero otherwise or when it is unknown.
func (r *Engine) waitStation(factoryKey, station string) factory.WaitStation {
	_, st, found := r.findStation(factoryKey, station)
	if !found || !st.IsWaitStation() {
		return factory.WaitStation{}
	}
	return factory.WaitStation{WaitFor: st.WaitsFor, Next: st.Next.Station}
}

// addRunEntry stores e in run runID of the work item ref and publishes it, for agent when the run is spawned.
func (r *Engine) addRunEntry(ctx context.Context, runID int64, ref string, e factory.Entry, agent *AgentRef) error {
	return r.publishRunEntry(ref, e, agent, func() (int64, error) { return r.Store.AddRunEntry(ctx, runID, e) })
}

// publishRunEntry stores e, an entry of a run of work item ref, with store, which answers its seq, and publishes it.
func (r *Engine) publishRunEntry(ref string, e factory.Entry, agent *AgentRef, store func() (int64, error)) error {
	unlock := r.lockRef(ref)
	defer unlock()
	seq, err := store()
	if err != nil {
		return err
	}
	e.Seq = seq
	r.Events.Publish(Event{WorkItem: ref, Seq: seq, Entry: &e, Agent: agent})
	return nil
}

// agentStart is how a run's claude starts: fresh, handed handoff when it is not nil, resuming a session when resume
// is not nil, or as the spawned run spawn when that is not nil; with both, the spawned run resumes its own session.
type agentStart struct {
	handoff *factory.HandoffData
	resume  *resumeTurn
	spawn   *factory.QueuedSpawn
	// returning is a return visit to a context: resume station, which runStarted turns into a resume or a fresh start.
	returning *returnVisit
	// thread is the codex thread a fresh start resumes with its prompt: a codex retry's, the failed run's thread.
	thread string
	// note is the person's note on the retry that queued a fresh start.
	note string
}

// returnVisit is the earlier session a return visit chose and the visit's handoff.
type returnVisit struct {
	earlier returningSession
	handoff *factory.HandoffData
}

// storeStationPrompt stores what station prompt the session of main-line run runID holds once its turn starts as
// resume says. A fresh start, a return visit's prompt and its fallback give it prompt; a plain resume of a session
// keeps what the run stored; one without a session to resume begins a session that never got the station prompt.
func (r *Engine) storeStationPrompt(ctx context.Context, runID int64, resume *resumeTurn, prompt string) error {
	switch {
	case resume == nil || resume.fallback != "":
		return r.Store.SetRunStationPrompt(ctx, runID, &prompt)
	case resume.session == "":
		return r.Store.SetRunStationPrompt(ctx, runID, nil)
	}
	return nil
}

// turnPrompt is the prompt start resumes a session with, "" when it starts one afresh: a turn held before its agent
// starts keeps it, so the reply or spawn results it carries reach the agent after the hold.
func turnPrompt(start agentStart) string {
	if start.resume == nil || start.resume.fallback != "" {
		return ""
	}
	return start.resume.prompt
}

// resumeTurn resumes claude's session with prompt, adding to usage, the tokens the run used so far. inPlace goes on
// in the worktree the run's earlier turn left, as a waiting run does; else the turn gets a fresh worktree. A fallback
// other than "" is the prompt of a fresh session the run starts instead when claude cannot resume session.
type resumeTurn struct {
	session  string
	prompt   string
	usage    factory.Usage
	inPlace  bool
	fallback string
}

// runAgent runs claude for w in a fresh worktree, or in the waiting run's own one when resuming it, and stores its
// output; it returns why the run failed, or "" and what the agent handed in through finish, which box receives. Its
// error is only a failing store, which the caller turns into a failed run when the store still accepts it.
func (r *Engine) runAgent(ctx context.Context, runID int64, w factory.WorkItem, start agentStart,
	fac factory.Factory, station factory.Station, configured map[string]config.MCPServer, box *finishBox,
	log *slog.Logger,
) (string, *factory.Finish, error) {
	if station.IsWaitStation() {
		return fmt.Sprintf("station %s is a wait station: no agent runs there", station.Name), nil, nil
	}
	if tool, ok := firstDeferredTool(station); ok {
		return fmt.Sprintf("station %s uses %s, which this engine does not implement yet", station.Name, tool), nil, nil
	}
	provider, model := station.RunsOn(), modelOf(fac, station)
	if err := r.Store.SetRunProvider(context.WithoutCancel(ctx), runID, provider, model); err != nil {
		return "", nil, err
	}
	if _, ok := r.repo(w.Repo); !ok && w.Repo != "" {
		return fmt.Sprintf("No clone of %s is in the config.", w.Repo), nil, nil
	}
	if reason := r.unavailable(runID, provider); reason != "" {
		return reason, nil, nil
	}
	ref := w.Ref()
	// Every visit of the main line uses the same worktree: claude keeps sessions per working directory, so a return
	// visit to a context: resume station finds its earlier session only there.
	var spawnRunID int64
	if start.spawn != nil {
		spawnRunID = runID
	}
	storeCtx := context.WithoutCancel(ctx)
	limit := station.TimeLimit
	if limit <= 0 {
		limit = DefaultTimeLimit
	}
	stopCtx, stopRun := context.WithCancelCause(ctx)
	defer stopRun(nil)
	runCtx, cancel := context.WithTimeoutCause(stopCtx, limit, errTimeLimit)
	cancels := []context.CancelFunc{cancel}
	defer func() {
		for _, cancel := range cancels {
			cancel()
		}
	}()
	runDeadline, _ := runCtx.Deadline()
	r.stoppable(runID, stopRun, runDeadline)
	defer r.agentEnded(runID)
	if err := r.Store.SetRunDeadline(storeCtx, runID, runDeadline); err != nil {
		return "", nil, err
	}
	// A recovered run's clean-up may record the branch as made (claimBranch) before it removes the worktree.
	if err := r.cleanups.waitRef(runCtx, ref); err != nil {
		if errors.Is(context.Cause(runCtx), errTimeLimit) {
			return "stopped at the time limit of " + formatLimit(limit), nil, nil
		}
		return orStopped(runCtx, fmt.Sprintf("Could not find the branch of %s: %v", ref, err)), nil, nil
	}
	branchMade, err := r.Store.BranchMade(storeCtx, runID)
	if err != nil {
		return "", nil, err
	}
	var branch string
	if err := r.outsideCloneWaits(stopCtx, &runCtx, &cancels, runID, w, nil, func(ctx context.Context) {
		branch, err = r.branchOf(ctx, runID, w, branchMade)
	}); err != nil {
		return limitOrStopped(runCtx, limit, "Could not grant the run its repo at the gateway: "+err.Error()), nil, nil
	}
	if err != nil {
		log.Error("find branch", "err", err)
		if errors.Is(context.Cause(runCtx), errTimeLimit) {
			return "stopped at the time limit of " + formatLimit(limit), nil, nil
		}
		return orStopped(runCtx, fmt.Sprintf("Could not find the branch of %s: %v", ref, err)), nil, nil
	}
	grant, err := r.runGrant(storeCtx, runID, w, branch, station, limit)
	if err != nil {
		return "", nil, err
	}
	if err := r.Store.SetRunGrantBranch(storeCtx, runID, branch); err != nil {
		return "", nil, err
	}
	if err := r.giveGrant(runCtx, grant); err != nil {
		return orStopped(runCtx, "Could not grant the run its repo at the gateway: "+err.Error()), nil, nil
	}
	// A turn left to its runner at the engine's shutdown keeps its grant and folders, for the restarted engine.
	detached := false
	defer func() {
		if !detached {
			r.endGrant(storeCtx, runID, log)
		}
	}()
	reason, signIn := r.connectServers(runCtx, runID, station, configured)
	if signIn != "" && box.holdForSignIn(signIn, turnPrompt(start)) {
		return "", nil, nil
	}
	if reason != "" {
		return orStopped(runCtx, reason), nil, nil
	}
	defer r.releaseServers(runID)
	// A codex run without a thread starts a fresh exec with the resume prompt; claude cannot go on without its session.
	if start.resume != nil && start.resume.session == "" && provider != factory.ProviderCodex {
		return orStopped(runCtx, "the run has no claude session to resume"), nil, nil
	}
	// A waiting run's resumed turn goes on in the worktree the parking turn left, re-added when it is gone.
	inPlace := false
	if start.resume != nil && start.resume.inPlace && w.Repo != "" {
		answer, err := r.act(runCtx, ref, runID, runner.ActionRequest{
			Kind: runner.ActionExists, Ref: ref, SpawnRunID: spawnRunID,
		})
		if err != nil {
			return orStopped(runCtx, fmt.Sprintf("Could not look for the run's worktree: %v", err)), nil, nil
		}
		inPlace = answer.Bool
	}
	if !inPlace {
		var err error
		runCtx, cancel, err = r.afterCloneWait(stopCtx, runID, w, time.Until(deadlineOf(runCtx)), &grant)
		cancels = append(cancels, cancel)
		if err != nil {
			return limitOrStopped(runCtx, limit, "Could not grant the run its repo at the gateway: "+err.Error()), nil, nil
		}
		var reason string
		addWorktree := func(runCtx context.Context) {
			if w.Repo == "" {
				reason, err = r.addReadFolder(ctx, runCtx, runID, w, limit)
				return
			}
			if start.spawn != nil {
				reason, err = r.addSpawnWorktree(ctx, runCtx, runID, w, *start.spawn, writesCode(station), limit)
				return
			}
			// A try stopped at the time limit may have left a clean-up that records the branch as made.
			if err = r.cleanups.waitRef(runCtx, ref); err != nil {
				reason, err = "Could not add a git worktree for "+ref+": "+err.Error(), nil
				return
			}
			if branchMade, err = r.Store.BranchMade(storeCtx, runID); err == nil {
				reason, err = r.addRunWorktree(ctx, runCtx, runID, w, branch, branchMade, limit, log)
			}
		}
		if grantErr := r.outsideCloneWaits(stopCtx, &runCtx, &cancels, runID, w, &grant, addWorktree); grantErr != nil {
			return limitOrStopped(runCtx, limit, "Could not grant the run its repo at the gateway: "+grantErr.Error()), nil, nil
		}
		if reason != "" || err != nil {
			return orStopped(runCtx, reason), nil, err
		}
	}
	defer func() {
		if !detached {
			// A resumed turn on a repo may follow one that made a read folder and called set_repo.
			r.releaseFolders(ctx, runID, w, station, spawnRunID, box, start.resume != nil && w.Repo != "", log)
		}
	}()
	answer, err := r.act(runCtx, ref, runID, runner.ActionRequest{Kind: runner.ActionPrepareTmp, Ref: ref, RunID: runID})
	if err := failed(answer, err); err != nil {
		if errors.Is(context.Cause(runCtx), errTimeLimit) {
			return "stopped at the time limit of " + formatLimit(limit), nil, nil
		}
		return orStopped(runCtx, fmt.Sprintf("Could not make the run's temporary folder: %v", err)), nil, nil
	}
	// A codex resume without a thread is a fresh exec, which holds no earlier reading but its checkout's; a return
	// visit's session read an older head, which is no reading of this run's.
	freshReading := start.resume == nil || start.resume.session == "" || start.resume.fallback != ""
	if station.IsReviewStation() && freshReading {
		if err := r.storeCheckoutHead(storeCtx, runID, ref, spawnRunID, log); err != nil {
			return "", nil, err
		}
	}

	token, err := newMCPToken()
	if err != nil {
		return orStopped(runCtx, fmt.Sprintf("Could not make the run's MCP token: %v", err)), nil, nil
	}
	if err := r.Store.SetRunMCPTokenHash(storeCtx, runID, hashToken(token)); err != nil {
		return "", nil, err
	}
	r.bindServers(runID, hashToken(token))
	procCtx, stop := context.WithCancelCause(runCtx)
	defer stop(nil)
	go r.stopAfterFinish(procCtx, box, stop)
	t := turn{runID: runID, ref: ref, session: &sessionStore{}, agent: spawnAgent(start.spawn)}
	var prompt, session string
	switch {
	case start.resume != nil:
		prompt, session = start.resume.prompt, start.resume.session
		// A return visit is a new run: the session its stream names is stored on it, for a reply or a later visit.
		t.session.stored = session != "" && start.resume.fallback == ""
	case start.spawn != nil:
		prompt = spawnedPrompt(station, *start.spawn)
	default:
		prompt = freshPrompt(station, w, start.handoff, start.note)
		if provider == factory.ProviderCodex {
			session = start.thread
			t.session.stored = session != ""
		}
	}
	if start.spawn == nil {
		if err := r.storeStationPrompt(storeCtx, runID, start.resume, station.Prompt); err != nil {
			return "", nil, err
		}
	}
	req := runner.TurnRequest{
		RunID: runID, Ref: ref, SpawnRunID: spawnRunID, Provider: provider, Model: model, Prompt: prompt,
		Session: session, AllowedTools: allowedTools(station, r.serverTools(runID)), MCPURL: r.mcpURL(token), TimeLimit: limit,
		Authorization: r.runAuthorization(runID), Read: w.Repo == "",
	}
	turns := &agentTurns{
		t: t, req: req, prompt: prompt, session: session, station: station, spawnRunID: spawnRunID, box: box, log: log,
	}
	if start.resume != nil {
		turns.total, turns.fallback = start.resume.usage, start.resume.fallback
		if turns.fallback != "" {
			if err := r.Store.SetRunFallback(storeCtx, runID, turns.fallback); err != nil {
				return "", nil, err
			}
		}
	}
	reason, finish, err := r.runTurns(ctx, runCtx, procCtx, turns, nil)
	detached = errors.Is(err, errDetached)
	return reason, finish, err
}

// agentTurns is what the turns of one run carry from one to the next: the next turn's request, the prompt the run's
// session started with, its session, the prompt of the fresh session it falls back to while that is not "", whether
// its agent was reminded to call finish and the tokens it used so far.
type agentTurns struct {
	t          turn
	req        runner.TurnRequest
	prompt     string
	session    string
	fallback   string
	reminded   bool
	total      factory.Usage
	station    factory.Station
	spawnRunID int64
	box        *finishBox
	log        *slog.Logger
}

// runTurns runs a's turns under procCtx, within the run's runCtx, until one ends the run, and returns as runAgent
// does. When job is not nil, the first turn is that job, which a runner already took, else a new turn of a.req.
func (r *Engine) runTurns(ctx, runCtx, procCtx context.Context, a *agentTurns, job *jobWait) (string, *factory.Finish,
	error,
) {
	storeCtx := context.WithoutCancel(ctx)
	for {
		var end runner.TurnEnd
		var err error
		if job != nil {
			end, err = r.awaitTurn(ctx, procCtx, a.t, job, &a.total)
			job = nil
		} else {
			if a.req.MCPURL == "" {
				if err := r.giveTurnAccess(storeCtx, a); err != nil {
					return "", nil, err
				}
			}
			end, err = r.runTurn(ctx, procCtx, a.t, a.req, &a.total)
		}
		if err != nil {
			return "", nil, err
		}
		reason, finish, again, err := r.afterTurn(storeCtx, runCtx, a, end)
		if !again || err != nil {
			return reason, finish, err
		}
	}
}

// giveTurnAccess gives a.req, whose MCP URL and authorization a stored job left out, a fresh MCP token bound to a's
// run and the run's current grant authorization. A reattached run's earlier turn kept them only in its runner.
func (r *Engine) giveTurnAccess(storeCtx context.Context, a *agentTurns) error {
	runID := a.t.runID
	token, err := newMCPToken()
	if err != nil {
		return fmt.Errorf("make an MCP token for run %d: %w", runID, err)
	}
	if err := r.Store.SetRunMCPTokenHash(storeCtx, runID, hashToken(token)); err != nil {
		return err
	}
	r.bindServers(runID, hashToken(token))
	a.req.MCPURL, a.req.Authorization = r.mcpURL(token), r.runAuthorization(runID)
	return nil
}

// afterTurn decides what follows the turn of a that ended with end: the run's end, why it failed or what its agent
// handed in through finish, or with again a next turn, which it sets up in a.req: a fresh session when claude could
// not resume a's, or one reminder to call finish. Its error is only a failing store.
func (r *Engine) afterTurn(storeCtx, runCtx context.Context, a *agentTurns, end runner.TurnEnd) (
	reason string, finish *factory.Finish, again bool, err error,
) {
	runID, ref, provider, limit := a.t.runID, a.t.ref, a.req.Provider, a.req.TimeLimit
	timedOut := end.TimedOut || errors.Is(context.Cause(runCtx), errTimeLimit)
	if end.StartFailure != "" {
		if timedOut {
			return "stopped at the time limit of " + formatLimit(limit), nil, false, nil
		}
		return orStopped(runCtx, end.StartFailure), nil, false, nil
	}
	if a.box.hasAsked() || a.box.signInServer() != "" {
		return "", nil, false, nil
	}
	if reason := a.box.failed(); reason != "" {
		return reason, nil, false, nil
	}
	if finish, ok := a.box.result(); ok {
		return "", &finish, false, nil
	}
	if why, ok := stopReason(runCtx); ok {
		return why, nil, false, nil
	}
	if a.fallback != "" && end.ResumeRefused && !timedOut {
		a.log.Warn("could not resume the station's last session; starting a fresh one", "session", a.session,
			"reason", end.RefusalReason)
		at := r.now()
		event, err := factory.NewEntry(factory.KindEvent, factory.EventData{Event: factory.EventSessionNotResumed, At: formatTime(at)}, at)
		if err != nil {
			return "", nil, false, fmt.Errorf("fall back from session %s: %w", a.session, err)
		}
		if err := r.addRunEntry(storeCtx, runID, ref, event, a.t.agent); err != nil {
			return "", nil, false, err
		}
		if err := r.Store.SetRunFallback(storeCtx, runID, ""); err != nil {
			return "", nil, false, err
		}
		a.prompt, a.session, a.fallback = a.fallback, "", ""
		a.t.session.stored = false
		a.req.Prompt, a.req.Session = a.prompt, ""
		return "", nil, true, nil
	}
	if a.fallback != "" {
		if err := r.Store.SetRunFallback(storeCtx, runID, ""); err != nil {
			return "", nil, false, err
		}
		a.fallback = ""
	}
	switch {
	case timedOut:
		return "stopped at the time limit of " + formatLimit(limit), nil, false, nil
	case end.ResultError != "":
		return end.ResultError, nil, false, nil
	case end.ExitFailed:
		return end.ExitReason, nil, false, nil
	case !end.SawResult:
		return provider + " exited without a result", nil, false, nil
	}
	last := strings.TrimSpace(end.LastMessage)
	if strings.HasPrefix(last, "I stopped:") {
		return last, nil, false, nil
	}
	if named := end.Session; named != "" {
		a.session = named
	}
	if a.reminded || (a.session == "" && provider != factory.ProviderCodex) {
		return "the agent ended its turn without calling finish", nil, false, nil
	}
	switch {
	case provider == factory.ProviderCodex && a.session == "":
		// A fresh thread holds none of the turn's work, so it gets the turn's prompt before the reminder.
		a.req.Prompt, a.req.Session = a.prompt+"\n\n"+finishReminder, ""
		if a.station.IsReviewStation() {
			if err := r.storeCheckoutHead(storeCtx, runID, ref, a.spawnRunID, a.log); err != nil {
				return "", nil, false, err
			}
		}
	default:
		a.req.Prompt, a.req.Session = finishReminder, a.session
	}
	if err := r.Store.SetRunReminded(storeCtx, runID); err != nil {
		return "", nil, false, err
	}
	a.reminded = true
	return "", nil, true, nil
}

// releaseFolders ends run runID's agent and stores the release of its worktree and temporary folder as clean-ups sent at
// once, keeping the agent's work in the worktree where a later turn goes on with it. spawnRunID is the run's id when it
// is spawned, else 0. readFolder also removes a read folder the run may have made before its work item had a repo.
func (r *Engine) releaseFolders(ctx context.Context, runID int64, w factory.WorkItem, station factory.Station,
	spawnRunID int64, box *finishBox, readFolder bool, log *slog.Logger,
) {
	r.agentEnded(runID)
	ref := w.Ref()
	// A waiting run's resumed turn goes on with the agent's uncommitted work in the same worktree, and a writing
	// spawn's uncommitted work stays for merge_subissue to commit onto its branch, as does a checkout git cannot read.
	keepsWork := false
	if spawnRunID != 0 && writesCode(station) {
		// Asked under ctx, so a shutdown, after which no runner takes it, never waits for its answer: a failure keeps
		// the work.
		answer, err := r.act(ctx, ref, runID, runner.ActionRequest{
			Kind: runner.ActionHasChanges, Ref: ref, SpawnRunID: spawnRunID,
		})
		keepsWork = answer.Bool || failed(answer, err) != nil
	}
	// A run held mid-run for a sign-in resumes its session in the same worktree once signed in.
	heldInPlace := box.signInServer() != ""
	// Not asked through act, so a removal that fails is tried again later and never holds the run's end up.
	cleanups := []factory.Cleanup{
		{
			Kind: factory.CleanupRelease, WorkItem: ref, Repo: w.Repo, RunID: runID, SpawnRunID: spawnRunID,
			KeepWork: box.hasAsked() || keepsWork || heldInPlace,
		},
		{Kind: factory.CleanupReleaseTmp, WorkItem: ref, RunID: runID},
	}
	if readFolder {
		cleanups = append(cleanups, readFolderCleanup(ref, runID))
	}
	for _, c := range cleanups {
		if err := r.cleanUpNow(ctx, context.WithoutCancel(ctx), c); err != nil {
			log.Error("store a clean-up of the run's folders", "kind", c.Kind, "err", err)
		}
	}
}

// runGrant is what run runID of w at station may reach at the gateway for limit from now: w's repo, branch and PR, or,
// for a w with no repo yet, a read of every served repo, the station's tools and the identity it posts as. Its error
// is only a failing store.
func (r *Engine) runGrant(ctx context.Context, runID int64, w factory.WorkItem, branch string, station factory.Station,
	limit time.Duration,
) (factory.RunGrant, error) {
	pr, _, err := r.Store.PullRequest(ctx, runID)
	if err != nil {
		return factory.RunGrant{}, err
	}
	tools := make([]string, 0, len(station.Tools))
	for _, tool := range station.Tools {
		tools = append(tools, tool.Name)
	}
	if len(station.Spawns) > 0 {
		for _, tool := range offeredTools {
			if tool.spawning {
				tools = append(tools, tool.name)
			}
		}
	}
	grant := factory.RunGrant{
		// The gateway ends the grant by its own clock, so Until is read from it and not from r.now.
		RunID: runID, Repo: w.Repo, Branch: branch, PR: pr, Issue: github.IssueNumber(w.Ticket), Tools: tools,
		Identity: station.PostsAs,
		Until:    time.Now().Add(limit),
	}
	if w.Repo == "" {
		grant.ReadRepos, grant.Branch, grant.PR = slices.Clone(r.Repos), "", 0
	}
	return grant, nil
}

// giveGrant grants grant at the gateway and keeps it until endGrant, so regrant can send it again.
func (r *Engine) giveGrant(ctx context.Context, grant factory.RunGrant) error {
	r.granting.Lock()
	defer r.granting.Unlock()
	if err := r.endAllIfOwed(ctx); err != nil {
		return fmt.Errorf("end every grant of the earlier process first: %w", err)
	}
	authorization, err := r.remote().GrantRun(ctx, grant)
	if err != nil {
		// The gateway may have stored the grant though its answer did not come back.
		r.noteUnended(grant.RunID)
		return err
	}
	r.holdGrant(grant, authorization)
	return nil
}

// holdGrant keeps grant, given to the gateway, and the run's authorization it answered until endGrant, so regrant can
// send it again.
func (r *Engine) holdGrant(grant factory.RunGrant, authorization string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.grants == nil {
		r.grants = map[int64]factory.RunGrant{}
		r.authorizations = map[int64]string{}
	}
	r.grants[grant.RunID] = grant
	r.authorizations[grant.RunID] = authorization
	delete(r.unended, grant.RunID)
}

// runAuthorization is the Authorization header for git that run runID's live grant answered, "" for a run with none.
func (r *Engine) runAuthorization(runID int64) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.authorizations[runID]
}

// endGrant ends run runID's grant at the gateway. A failure is logged and the end is sent again by endUnended.
func (r *Engine) endGrant(ctx context.Context, runID int64, log *slog.Logger) {
	defer r.lockGrant(runID)()
	r.mu.Lock()
	delete(r.grants, runID)
	delete(r.authorizations, runID)
	r.mu.Unlock()
	if err := r.remote().EndRun(ctx, runID); err != nil {
		log.Error("end the run's grant at the gateway", "err", err)
		r.noteUnended(runID)
	}
}

// noteUnended keeps run runID for endUnended to end its grant again.
func (r *Engine) noteUnended(runID int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.unended == nil {
		r.unended = map[int64]bool{}
	}
	r.unended[runID] = true
}

// endUnended ends every grant again when Recover could not, and ends again at the gateway the grants of runs whose end
// failed, keeping those that fail again for the next pass: a gateway that could not keep an end, and started again
// since, would otherwise hold the grant until its Until.
func (r *Engine) endUnended(ctx context.Context) {
	r.granting.Lock()
	defer r.granting.Unlock()
	if err := r.endAllIfOwed(ctx); err != nil {
		r.Logger.Error("end every run's grant at the gateway again", "err", err)
	}
	r.mu.Lock()
	ids := slices.Sorted(maps.Keys(r.unended))
	r.mu.Unlock()
	for _, id := range ids {
		if err := r.remote().EndRun(ctx, id); err != nil {
			r.Logger.Error("end the run's grant at the gateway again", "run", id, "err", err)
			continue
		}
		r.mu.Lock()
		delete(r.unended, id)
		r.mu.Unlock()
	}
}

// endAllStillOwed says that ending every grant at Recover failed and has not worked since.
func (r *Engine) endAllStillOwed() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.endAllOwed
}

// endAllIfOwed ends every grant at the gateway again, but those of the runs Recover went on with, when ending them at
// Recover failed. Hold granting around it: once a grant of this process is given, ending every grant would end that one
// too, so none is given while it is owed.
func (r *Engine) endAllIfOwed(ctx context.Context) error {
	if !r.endAllStillOwed() {
		return nil
	}
	r.mu.Lock()
	keep := slices.Sorted(maps.Keys(r.grants))
	r.mu.Unlock()
	if err := r.remote().EndAllRuns(ctx, keep); err != nil {
		return err
	}
	r.mu.Lock()
	r.endAllOwed = false
	r.mu.Unlock()
	return nil
}

// renewHeld renews at the gateway the grant of each run going on. A gateway that started again uses a grant it read
// from its files only once renewed, as the file may hold a grant whose end it could not write, and a run's git cannot
// send its grant again itself.
func (r *Engine) renewHeld(ctx context.Context) {
	r.granting.Lock()
	defer r.granting.Unlock()
	r.mu.Lock()
	ids := slices.Sorted(maps.Keys(r.grants))
	r.mu.Unlock()
	for _, id := range ids {
		if err := r.renewGrant(ctx, id); err != nil && !errors.Is(err, errNotRunning) {
			r.Logger.Error("renew the run's grant at the gateway", "run", id, "err", err)
		}
	}
}

// renewGrant renews run runID's grant at the gateway, as it was given at the start of the run's turn, and fails with
// errNotRunning when the engine keeps no grant of the run. An end of the run waits for it, and it for an end.
func (r *Engine) renewGrant(ctx context.Context, runID int64) error {
	defer r.lockGrant(runID)()
	r.mu.Lock()
	grant, ok := r.grants[runID]
	r.mu.Unlock()
	if !ok {
		return errNotRunning
	}
	authorization, err := r.remote().RenewRun(ctx, grant)
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, held := r.grants[runID]; held {
		r.authorizations[runID] = authorization
	}
	return nil
}

type grantLock struct {
	sync.Mutex
	users int
}

// lockGrant locks run runID's grant lock and returns its unlock, which drops the lock once nobody waits for it.
func (r *Engine) lockGrant(runID int64) (unlock func()) {
	r.mu.Lock()
	if r.grantLocks == nil {
		r.grantLocks = map[int64]*grantLock{}
	}
	l := r.grantLocks[runID]
	if l == nil {
		l = &grantLock{}
		r.grantLocks[runID] = l
	}
	l.users++
	r.mu.Unlock()
	l.Lock()
	return func() {
		l.Unlock()
		r.mu.Lock()
		defer r.mu.Unlock()
		if l.users--; l.users == 0 {
			delete(r.grantLocks, runID)
		}
	}
}

// errNotRunning is a grant not sent again because its run is not running.
var errNotRunning = errors.New("the run is not running, so its grant is not sent again")

// regrant renews run runID's grant at the gateway, as renewGrant does. The gateway refuses the renewal of a run it saw
// end.
func (r *Engine) regrant(runID int64) func(context.Context) error {
	return func(ctx context.Context) error { return r.renewGrant(ctx, runID) }
}

// addRunWorktree checks the work item w's branch out at its worktree in its repo's clone under runCtx, making the
// branch when no earlier run did and recording it, and returns why it could not. Its error is only a failing store.
func (r *Engine) addRunWorktree(ctx, runCtx context.Context, runID int64, w factory.WorkItem, branch string,
	branchMade bool, limit time.Duration, log *slog.Logger,
) (string, error) {
	storeCtx := context.WithoutCancel(ctx)
	req := runner.FolderRequest{
		Repo: w.Repo, Ref: w.Ref(), RunID: runID, Branch: branch, BranchMade: branchMade,
		Authorization: r.runAuthorization(runID),
	}
	prepared, err := r.prepare(runCtx, req)
	if errors.Is(err, ErrOutcomeUnknown) {
		// The worktree and the branch may have been made, and an unrecorded branch would refuse every retry.
		if err := r.cleanUpNow(ctx, storeCtx, factory.Cleanup{
			Kind: factory.CleanupRemove, WorkItem: w.Ref(), Repo: w.Repo, RunID: runID, ClaimBranch: !branchMade,
		}); err != nil {
			return "", err
		}
	}
	if err != nil || prepared.Failure != nil {
		if errors.Is(context.Cause(runCtx), errTimeLimit) {
			return "stopped at the time limit of " + formatLimit(limit), nil
		}
		if err != nil {
			return fmt.Sprintf("Could not add a git worktree for %s: %v", w.Ref(), err), nil
		}
		return fmt.Sprintf("Could not add a git worktree for %s: %s", w.Ref(), prepared.Failure.FirstLine), nil
	}
	if !branchMade {
		if err := r.Store.MarkBranchMade(storeCtx, runID); err != nil {
			// An unrecorded branch would refuse every retry, so it goes with its worktree.
			if answer, actErr := r.act(storeCtx, req.Ref, runID, runner.ActionRequest{
				Kind: runner.ActionDiscard, Folder: req, Prepared: prepared,
			}); failed(answer, actErr) != nil {
				log.Error("discard the worktree", "err", failed(answer, actErr))
			}
			return "", err
		}
	}
	return "", nil
}

// lostRunCleanups removes the folders of run runID of ref on repo, whose agent's process was lost: its read folder and,
// when it has one, its worktree, claiming the branch for a run that was not spawned (spawnRunID 0).
func lostRunCleanups(ref, repo string, runID, spawnRunID int64) []factory.Cleanup {
	// The work item's repo may have been set after the run made its read folder, so it is removed whatever the repo.
	cleanups := []factory.Cleanup{readFolderCleanup(ref, runID)}
	if spawnRunID != 0 || repo != "" {
		cleanups = append(cleanups, factory.Cleanup{
			Kind: factory.CleanupRemove, WorkItem: ref, Repo: repo, RunID: runID, SpawnRunID: spawnRunID,
			ClaimBranch: spawnRunID == 0,
		})
	}
	return cleanups
}

// readFolderCleanup removes run runID's read folder, if it has one.
func readFolderCleanup(ref string, runID int64) factory.Cleanup {
	return factory.Cleanup{Kind: factory.CleanupRelease, WorkItem: ref, RunID: runID}
}

// addReadFolder has the runner check origin's default branch of every served repo out in run runID's read folder, for
// the work item w with no repo yet, and returns why it could not. No branch is made. Its error is only a failing store.
func (r *Engine) addReadFolder(ctx, runCtx context.Context, runID int64, w factory.WorkItem, limit time.Duration,
) (string, error) {
	req := runner.FolderRequest{
		Ref: w.Ref(), RunID: runID, Repos: slices.Clone(r.Repos), Authorization: r.runAuthorization(runID),
	}
	// Asked without a clone try: a read folder takes several clones' locks, and none is the one afterCloneWait waits for.
	answer, err := r.act(runCtx, req.Ref, runID, runner.ActionRequest{Kind: runner.ActionPrepare, Folder: req})
	err = failed(answer, err)
	if errors.Is(err, ErrOutcomeUnknown) {
		if err := r.cleanUpNow(ctx, context.WithoutCancel(ctx), factory.Cleanup{
			Kind: factory.CleanupRelease, WorkItem: req.Ref, RunID: runID,
		}); err != nil {
			return "", err
		}
	}
	if err == nil && answer.Prepared.Failure == nil {
		return "", nil
	}
	if errors.Is(context.Cause(runCtx), errTimeLimit) {
		return "stopped at the time limit of " + formatLimit(limit), nil
	}
	if err != nil {
		return fmt.Sprintf("Could not check the served repos out for %s: %v", req.Ref, err), nil
	}
	return fmt.Sprintf("Could not check the served repos out for %s: %s", req.Ref, answer.Prepared.Failure.FirstLine), nil
}

// afterCloneWait has the runner wait until no other git call holds w's clone, such as another work item's clean-up,
// outside run runID's time limit, and answers the run's context under stopCtx with left of its time limit from then
// on, and grant, when not nil, given again until then. A wait that fails leaves the next git call to wait for the
// clone itself.
func (r *Engine) afterCloneWait(stopCtx context.Context, runID int64, w factory.WorkItem, left time.Duration,
	grant *factory.RunGrant,
) (context.Context, context.CancelFunc, error) {
	r.setRunDeadline(runID, time.Time{})
	r.Logger.Debug("the run waits for the clone outside its time limit", "run", runID, "work_item", w.Ref())
	answer, err := r.act(stopCtx, w.Ref(), runID, runner.ActionRequest{Kind: runner.ActionWaitClone, Repo: w.Repo})
	if waitErr := failed(answer, err); waitErr != nil {
		r.Logger.Warn("wait for the clone before preparing the run's folder", "run", runID, "err", waitErr)
	}
	deadline := time.Now().Add(left)
	r.setRunDeadline(runID, deadline)
	if err := r.Store.SetRunDeadline(context.WithoutCancel(stopCtx), runID, deadline); err != nil {
		// Only a restart reads it; the run then keeps the deadline stored before, which is earlier, as a restart's limit.
		r.Logger.Error("store the run's moved deadline", "run", runID, "err", err)
	}
	moved, cancel := context.WithDeadlineCause(stopCtx, deadline, errTimeLimit)
	if grant == nil {
		return moved, cancel, nil
	}
	grant.Until = deadline
	return moved, cancel, r.giveGrant(moved, *grant)
}

// outsideCloneWaits runs step under *runCtx, the context of run runID, and again for as long as a try of it finds w's
// clone held by another git call: the clone's lock is tried, never waited for, inside the try, so the run waits for the
// clone outside its time limit, as afterCloneWait does, and tries again with the time it had left when it found the
// clone held. *runCtx is the context of the last try, whose cancel is added to cancels. Its error is a failed grant.
func (r *Engine) outsideCloneWaits(stopCtx context.Context, runCtx *context.Context, cancels *[]context.CancelFunc,
	runID int64, w factory.WorkItem, grant *factory.RunGrant, step func(ctx context.Context),
) error {
	for {
		try := &cloneTry{}
		step(context.WithValue(*runCtx, cloneTryKey{}, try))
		left := time.Until(deadlineOf(*runCtx))
		if !try.busy || left <= 0 {
			return nil
		}
		select {
		case <-(*runCtx).Done():
			return nil
		default:
		}
		r.Logger.Info("another git call held the clone; the run waits for it outside its time limit and tries again",
			"run", runID, "work_item", w.Ref())
		ctx, cancel, err := r.afterCloneWait(stopCtx, runID, w, left, grant)
		*cancels = append(*cancels, cancel)
		*runCtx = ctx
		if err != nil {
			return err
		}
	}
}

type cloneTryKey struct{}

// cloneTry is one try of an outsideCloneWaits step: busy is set when one of its actions found the clone held.
type cloneTry struct{ busy bool }

// withCloneTry is req asked under ctx: inside an outsideCloneWaits step, it fails at once where it finds the clone held,
// and answer records that on the try.
func withCloneTry(ctx context.Context, req runner.ActionRequest) (runner.ActionRequest, func(runner.ActionAnswer)) {
	try, ok := ctx.Value(cloneTryKey{}).(*cloneTry)
	if !ok {
		return req, func(runner.ActionAnswer) {}
	}
	req.NoCloneWait = true
	return req, func(answer runner.ActionAnswer) { try.busy = try.busy || answer.CloneBusy }
}

// deadlineOf is the deadline of ctx, which has one.
func deadlineOf(ctx context.Context) time.Time {
	deadline, _ := ctx.Deadline()
	return deadline
}

// prepare has the runner holding req's folder check req's branch out there, as an action of req's run.
func (r *Engine) prepare(ctx context.Context, req runner.FolderRequest) (runner.Prepared, error) {
	action, answered := withCloneTry(ctx, runner.ActionRequest{Kind: runner.ActionPrepare, Folder: req})
	answer, err := r.act(ctx, req.Ref, req.RunID, action)
	answered(answer)
	return answer.Prepared, failed(answer, err)
}

// findBranch is the branch of the work item ref in repo's clone, or "" when it has none, asked as an action of run
// runID.
func (r *Engine) findBranch(ctx context.Context, runID int64, repo, ref string) (string, error) {
	action, answered := withCloneTry(ctx, runner.ActionRequest{Kind: runner.ActionFindBranch, Repo: repo, Ref: ref})
	answer, err := r.act(ctx, ref, runID, action)
	answered(answer)
	return answer.Text, failed(answer, err)
}

// storeCheckoutHead stores the HEAD of the run's worktree as run runID's read head, so a review that reads its checkout and never
// calls read_pr passes for that commit; a read_pr later overwrites it. A HEAD git cannot read clears the read head, which
// leaves the pass to ask for read_pr. Its error is only a failing store.
func (r *Engine) storeCheckoutHead(ctx context.Context, runID int64, ref string, spawnRunID int64,
	log *slog.Logger,
) error {
	answer, err := r.act(ctx, ref, runID, runner.ActionRequest{Kind: runner.ActionHead, Ref: ref, SpawnRunID: spawnRunID})
	head, gitErr := answer.Text, failed(answer, err)
	if gitErr == nil {
		return r.Store.SetReadHead(ctx, runID, head)
	}
	log.Error("read checkout head", "err", gitErr)
	return r.Store.SetReadHead(ctx, runID, "")
}

// finishReminder is the prompt of the one extra turn an agent gets when it ends its turn without calling finish.
// Recreates FINISH_REMINDER of the old engine's StationLauncher at 723c29a5.
const finishReminder = "You ended your turn without calling `finish`, so your work has not been handed on. " +
	"If the work is done, call `finish` now, as the How to finish section says. " +
	"If you cannot do it, end your turn with one message that starts with \"I stopped:\" and gives the reason."

// turn is what storing the outputs of every agent process of one run shares.
type turn struct {
	runID int64
	ref   string
	// agent is the spawned agent the run's published entries are about, nil on the work item's main line.
	agent *AgentRef
	// session records whether claude's session of the run is stored, which happens once per run.
	session *sessionStore
}

type sessionStore struct {
	stored bool
}

// runTurn hands the agent's turn req to a runner as a job under procCtx and waits for the job's last report, whose
// entries ReportJob stores, then adds its result's tokens to total, storing the sum. Once procCtx ends, its cause
// reaches the runner as the job's stop. The result's own done entry is not stored: a run's done entry holds the
// summary finish handed in. Its error is only a failing store, which stops
// the program.
func (r *Engine) runTurn(ctx, procCtx context.Context, t turn, req runner.TurnRequest, total *factory.Usage,
) (runner.TurnEnd, error) {
	job, err := r.addJob(context.WithoutCancel(ctx), t, req)
	if err != nil {
		return runner.TurnEnd{}, err
	}
	return r.awaitTurn(ctx, procCtx, t, job, total)
}

// awaitTurn waits under procCtx for the last report of job, t's turn, and goes on as runTurn does. When ctx, the
// engine's, ends while a runner other than ProcessHolder holds the job, it answers errDetached.
func (r *Engine) awaitTurn(ctx, procCtx context.Context, t turn, job *jobWait, total *factory.Usage,
) (runner.TurnEnd, error) {
	storeCtx := context.WithoutCancel(ctx)
	turnCtx, stopTurn := context.WithCancelCause(procCtx)
	defer stopTurn(nil)
	got, failure, err := r.waitForJob(ctx, turnCtx, job)
	// A detached job stays on the board, so its runner's calls until the server stops are answered as detached.
	if !errors.Is(err, errDetached) {
		r.jobs.remove(job.id)
	}
	if err != nil {
		return runner.TurnEnd{}, err
	}
	if failure != "" {
		return runner.TurnEnd{StartFailure: failure}, nil
	}
	if got.err != nil {
		return runner.TurnEnd{}, got.err
	}
	end := got.end
	if end.SawResult {
		total.InputTokens += end.Usage.InputTokens
		total.OutputTokens += end.Usage.OutputTokens
		total.CacheReadTokens += end.Usage.CacheReadTokens
		total.CacheCreationTokens += end.Usage.CacheCreationTokens
		if err := r.Store.SetRunTokens(storeCtx, t.runID, *total); err != nil {
			return runner.TurnEnd{}, err
		}
	}
	return end, nil
}

// stopAfterFinish stops claude, as the time limit does, once FinishGrace has passed after finish ended the run.
func (r *Engine) stopAfterFinish(ctx context.Context, box *finishBox, stop context.CancelCauseFunc) {
	select {
	case <-box.done:
	case <-ctx.Done():
		return
	}
	grace := r.FinishGrace
	if grace <= 0 {
		grace = DefaultFinishGrace
	}
	timer := time.NewTimer(grace)
	defer timer.Stop()
	select {
	case <-timer.C:
		stop(errFinished)
	case <-ctx.Done():
	}
}

// formatLimit is d without the zero units time.Duration's String adds, such as 1h for 1h0m0s.
func formatLimit(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

// newMCPToken is a random token of 32 bytes, hex encoded, that names one run's MCP endpoint.
func newMCPToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// mcpURL is the URL of the run's MCP endpoint named by token, at Listen as a local client dials it.
func (r *Engine) mcpURL(token string) string {
	return "http://" + dialAddress(r.Listen) + "/mcp/" + token
}

// dialAddress is listen with a wildcard host (empty, 0.0.0.0 or ::) replaced by 127.0.0.1, so a local client can
// connect to it.
func dialAddress(listen string) string {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return listen
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		return net.JoinHostPort("127.0.0.1", port)
	}
	return listen
}

// allowedTools are the tools claude may use at station.
func allowedTools(station factory.Station, serverTools []mcpclient.Tool) []string {
	tools := append([]string{}, alwaysAllowed...)
	tools = append(tools, builtinTools(station)...)
	for _, t := range offeredAt(station) {
		tools = append(tools, mcpToolPrefix+t.name)
	}
	for _, t := range serverTools {
		tools = append(tools, mcpToolPrefix+serverToolName(t))
	}
	return tools
}

// modelOf is the model station's agent runs on: the station's own, else its factory's, "" for the CLI's default.
func modelOf(fac factory.Factory, station factory.Station) string {
	if station.Model != "" {
		return station.Model
	}
	return fac.Model
}

func (r *Engine) station(w factory.WorkItem) (factory.Factory, factory.Station, bool) {
	return r.findStation(w.Factory, w.Station)
}

// moveTicket sets w's ticket in progress, moved from its station to station to; at End it also hands on the trigger
// that admitted w at its start station, to be taken off the ticket. The ticket is closed only by closeOutOnEnd. A Jira
// ticket's move is kept by the store with the work item's.
func (r *Engine) moveTicket(ctx context.Context, w factory.WorkItem, to string) {
	if w.Ticket.JiraKey() != "" {
		return
	}
	change := ticket.StateChange{State: factory.InProgress, Factory: w.Factory, From: w.Station, To: to}
	if to == factory.End && w.StartStation != "" {
		if _, st, found := r.findStation(w.Factory, w.StartStation); found {
			change.Trigger = st.StartsOn.Label
		}
	}
	workitem.SetTicketState(ctx, r.Tickets, r.Store, r.Logger, w, change, r.now())
}

func (r *Engine) findStation(factoryKey, station string) (factory.Factory, factory.Station, bool) {
	for _, f := range r.Definition.Current().Factories {
		if f.Key != factoryKey {
			continue
		}
		for _, st := range f.Stations {
			if st.Name == station {
				return f, st, true
			}
		}
	}
	return factory.Factory{}, factory.Station{}, false
}

// branchOf is the branch the work item w's run works on: the one an earlier run made, kept after a title edit, or
// else a new name from w's title, or from its key for a Jira ticket; a w with no repo yet has none.
func (r *Engine) branchOf(ctx context.Context, runID int64, w factory.WorkItem, branchMade bool) (string, error) {
	if w.Repo == "" {
		return "", nil
	}
	if branchMade {
		found, err := r.findBranch(ctx, runID, w.Repo, w.Ref())
		if err != nil {
			return "", err
		}
		if found != "" {
			return found, nil
		}
	}
	if key := w.Ticket.JiraKey(); key != "" {
		return factory.BranchFor(w.Ref(), key), nil
	}
	return factory.BranchFor(w.Ref(), w.Title), nil
}

func (r *Engine) now() time.Time {
	if r.Now == nil {
		return time.Now()
	}
	return r.Now()
}

// issueBlock is the part of the first prompt about w's ticket; a scheduled item has none, so an <issue> block holds
// only its title.
func issueBlock(w factory.WorkItem) string {
	if w.Ticket == nil {
		return "<issue>\n" + w.Title + "\n</issue>\n\n"
	}
	block := "# " + w.Title + "\n\n"
	if w.Body != "" {
		block += w.Body + "\n\n"
	}
	return block
}
