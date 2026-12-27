package run

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/ticket"
	"github.com/schematicx/schematicx/internal/usage"
	"github.com/schematicx/schematicx/internal/workitem"
)

// DefaultInterval is how often the runner looks for work items to start when nothing wakes it.
const DefaultInterval = 5 * time.Second

// alwaysAllowed are the tools every station's agent gets, as docs/definition.md says.
var alwaysAllowed = []string{"Read", "Grep", "Glob"}

// DefaultTimeLimit is how long a run may take when its station sets no time_limit.
const DefaultTimeLimit = time.Hour

// maxStderrBytes is how much of the end of claude's stderr is kept for the failure reason.
const maxStderrBytes = 16 << 10

var errTimeLimit = errors.New("time limit reached")

// DefaultFinishGrace is how long claude may take to exit after its agent called finish before it is stopped.
const DefaultFinishGrace = 10 * time.Second

var errFinished = errors.New("the agent called finish")

// DefaultWorktreeRemoveLimit is how long removing a run's worktree may take before git is stopped.
const DefaultWorktreeRemoveLimit = time.Minute

// claude's stream-json lines can carry whole files, far beyond bufio's 64 KiB default.
const maxLineBytes = 10 << 20

// Store keeps runs and their entries.
type Store interface {
	// WorkItem returns the work item letter-number.
	WorkItem(ctx context.Context, letter string, number int) (workitem.WorkItem, error)
	// ListWaitingWorkItems returns the work items that have no run or whose latest run is queued, oldest first.
	ListWaitingWorkItems(ctx context.Context) ([]workitem.WorkItem, error)
	// QueueRun adds a queued run to the work item letter-number when its latest run has status after, else answers
	// ErrStatusDiffers. QueueRun, StartRun, AddRunEntry and EndRun return the work item's seq after their change.
	QueueRun(ctx context.Context, letter string, number int, after Status, at time.Time) (int64, error)
	// QueueRetry adds a queued run to the work item letter-number when its latest main-line run is still the failed run
	// failedRunID, else answers ErrStatusDiffers. The queued run keeps note, the person's note on the retry. When text
	// is not nil it also stores text as the work item's issue title and body and marks the queued run as starting from
	// updated issue text, in one change. The branch keeps its name.
	// history, when not nil, is added to the work item's history in the same change, as for the other stores below
	// that take one.
	QueueRetry(ctx context.Context, letter string, number int, failedRunID int64, at time.Time, text *IssueText,
		note string, history *workitem.HistoryEntry) (int64, error)
	// QueueGrantedRetry grants one more visit to station past its limit for the failed run failedRunID and queues a
	// retry as QueueRetry does, in one change; a latest main-line run other than failedRunID answers ErrStatusDiffers.
	QueueGrantedRetry(ctx context.Context, letter string, number int, failedRunID int64, station string, at time.Time,
		text *IssueText, history *workitem.HistoryEntry) (int64, error)
	// SetIssueText stores text as the work item's issue title and body for its next run.
	SetIssueText(ctx context.Context, letter string, number int, text IssueText, history *workitem.HistoryEntry) error
	// SetRunStationPrompt stores prompt as the station prompt run runID's agent was given or its session already held;
	// a nil prompt marks it as unknown.
	SetRunStationPrompt(ctx context.Context, runID int64, prompt *string) error
	// AddWorkItemHistory adds h to the history of the work item letter-number.
	AddWorkItemHistory(ctx context.Context, letter string, number int, h workitem.HistoryEntry) error
	// StartRun starts the work item's queued run, or a new one when it has none, with first and more as its first
	// entries, each one seq above the one before; seq is the work item's seq after the last.
	StartRun(ctx context.Context, letter string, number int, at time.Time, first Entry, more ...Entry) (runID,
		seq int64, err error)
	// EarlierAgents returns the work item's agents other than the one its latest run belongs to, in the order they
	// first started, each with its latest run.
	EarlierAgents(ctx context.Context, letter string, number int) ([]Agent, error)
	AddRunEntry(ctx context.Context, runID int64, e Entry) (int64, error)
	SetRunTokens(ctx context.Context, runID int64, usage Usage) error
	// SetRunProvider stores the CLI run runID's agent runs on, a definition.Provider value, and the model it is given.
	SetRunProvider(ctx context.Context, runID int64, provider, model string) error
	// MoveReviewedHead replaces run runID's reviewed head oldHead with newHead; a run whose reviewed head is not
	// oldHead answers ErrStatusDiffers, and one that is not LatestReview of its work item's runs by isReview answers a
	// *NewerReviewError, and nothing changes.
	MoveReviewedHead(ctx context.Context, runID int64, oldHead, newHead string, isReview func(r Run) bool,
		history *workitem.HistoryEntry) error
	// BranchMade reports whether an earlier run of run runID's work item made its branch; MarkBranchMade records it.
	BranchMade(ctx context.Context, runID int64) (bool, error)
	MarkBranchMade(ctx context.Context, runID int64) error
	// CountedVisits is the number of done runs at station on run runID's work item that count toward its limit, and
	// the visits granted past it: those after the latest run that failed with limitReason and was retried without a
	// grant, which starts a fresh allowance.
	CountedVisits(ctx context.Context, runID int64, station, limitReason string) (visits, granted int, err error)
	// SetRunMCPTokenHash stores the SHA-256 hex of run runID's MCP token; LiveRunByMCPTokenHash finds the running or
	// waiting run with that hash, answering false when none has it.
	SetRunMCPTokenHash(ctx context.Context, runID int64, hash string) error
	LiveRunByMCPTokenHash(ctx context.Context, hash string) (StationRun, bool, error)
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
	SetPullRequestReviews(ctx context.Context, runID int64, reviews []PullRequestReview, final bool) (bool, error)
	SetMergedPullRequestReviews(ctx context.Context, runID int64, reviews []PullRequestReview) (bool, error)
	// UnwaitedPullRequests returns the PR of every work item not held for GitHub and not ended, whose reviewers may change.
	// PullRequestFollowed reports whether run runID's work item's PR is still one of them.
	UnwaitedPullRequests(ctx context.Context) ([]UnwaitedPullRequest, error)
	PullRequestFollowed(ctx context.Context, runID int64) (bool, error)
	// AddFactoryEvent stores a pause or resume of the whole factory.
	AddFactoryEvent(ctx context.Context, e FactoryEvent) error
	// TicketCommentPosted reports whether the comment of kind with markdown on the ticket with key is recorded and not
	// settled for run runID's work item, another markdown being another comment; RecordTicketComment records one, posted
	// at at, keeping one already recorded; SettleTicketComment settles it at at, so the same comment again is a new post.
	TicketCommentPosted(ctx context.Context, runID int64, key, kind, markdown string) (bool, error)
	RecordTicketComment(ctx context.Context, runID int64, key, kind, markdown string, at time.Time) error
	SettleTicketComment(ctx context.Context, runID int64, key, kind, markdown string, at time.Time) error
	// RecordPullRequestSize stores a merged pull request's size unless that pull request already has one.
	RecordPullRequestSize(ctx context.Context, size usage.PullRequestSize) error
	// UnmeasuredPullRequests lists the numbers of the work items' pull requests in repos that have no stored size.
	UnmeasuredPullRequests(ctx context.Context, repos []string) (map[string][]int, error)
	// Runs returns every run of the work item letter-number, oldest first.
	Runs(ctx context.Context, letter string, number int) ([]Run, error)
	// RunEntries returns the entries of run runID in the order they were added.
	RunEntries(ctx context.Context, runID int64) ([]Entry, error)
	// EndRunWithEntry appends last and ends the running run with status in one change, returning both seqs.
	// finish is what the agent handed in, zero for a failed run.
	EndRunWithEntry(ctx context.Context, runID int64, last Entry, status Status, reason string, finish Finish,
		at time.Time) (entrySeq, endSeq int64, err error)
	// EndRunWithHistory ends the run as EndRunWithEntry does and adds history, when not nil, to its work item's history
	// in the same change.
	EndRunWithHistory(ctx context.Context, runID int64, last Entry, status Status, reason string, finish Finish,
		at time.Time, history *workitem.HistoryEntry) (entrySeq, endSeq int64, err error)
	// FinishRunAndMove appends the done entry last, then the skipped entries of to at the seqs following it, and ends
	// the running run done with finish in one change, and unless to.Station is End, moves the work item there with a queued
	// run of its next agent, returned as moved. When to.Station is a wait station, which to.Wait describes, no run is
	// queued: the work item is held there by this run, the move numbered 0 at seq endSeq-1 and the hold at endSeq. It
	// returns the done entry's seq and the seq after the whole change; a run already ended answers an error and
	// nothing changes.
	FinishRunAndMove(ctx context.Context, runID int64, last Entry, finish Finish, to Arrival, at time.Time) (
		entrySeq, endSeq int64, moved *Move, err error)
	// EndWorkItem ends the work item letter-number without an agent, as FinishRunAndMove does toward End: a new
	// main-line run at its station ends done with finish and last, the work item is ended and its wait cleared, in one
	// change. It returns the run's id, the entry's seq and the seq after the change. A work item with a queued,
	// running or waiting run answers ErrStatusDiffers and nothing changes.
	EndWorkItem(ctx context.Context, letter string, number int, last Entry, finish Finish, at time.Time,
		history *workitem.HistoryEntry) (runID, entrySeq, endSeq int64, err error)
	// FinishRunAndHold appends the done entry last and ends the running run done with finish in one change, holding
	// the work item at its station until waitFor happens, with finish's exit kept for SettleWait; nothing moves.
	FinishRunAndHold(ctx context.Context, runID int64, last Entry, finish Finish, waitFor string, at time.Time) (
		entrySeq, endSeq int64, err error)
	// ListGitHubWaits returns every held work item that is not settled yet.
	ListGitHubWaits(ctx context.Context) ([]Wait, error)
	// AddReviewRequest records that request was posted, or tried, on the PR of the work item held by run waitRunID,
	// or answers ErrHoldEnded when the hold that began at request.HeldAt has ended.
	AddReviewRequest(ctx context.Context, waitRunID int64, request ReviewRequestPost) error
	// SetReviewLimits sets the tries and interval of the latest review request of run waitRunID's hold.
	SetReviewLimits(ctx context.Context, waitRunID int64, tries int, every time.Duration) error
	// ReviewAskings returns the ReviewAsking of each run in waitRunIDs whose hold got a review request.
	ReviewAskings(ctx context.Context, waitRunIDs []int64) (map[int64]ReviewAsking, error)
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
	SettleWait(ctx context.Context, runID int64, event Entry, to Arrival, at time.Time) (eventSeq, endSeq int64,
		moved *Move, err error)
	// ResumeHeldRun clears the wait of the work item held by run runID, queues a run of the same agent that resumes the
	// held run's claude session with prompt, appends event to that queued run and records the answered review comment
	// ids, in one change. A work item no longer held by the run answers an error and nothing changes.
	ResumeHeldRun(ctx context.Context, runID int64, event Entry, prompt string, answered []string, at time.Time) (
		eventSeq, endSeq int64, err error)
	// QueuedResume returns how the work item's queued run resumes its agent's session, zero for a fresh start.
	QueuedResume(ctx context.Context, letter string, number int) (QueuedResume, error)
	// EarlierSession returns the session of the work item's latest done main-line run at station, and the issue text of
	// its issue entry; false when there is none, when that run ran on another provider or stored no session, or when the
	// work item's latest started main-line run is a failed one at station, as on a Retry of a visit's failed run.
	EarlierSession(ctx context.Context, letter string, number int, station, provider string) (EarlierSession, bool,
		error)
	// ListRunningRuns returns every running run, oldest first.
	ListRunningRuns(ctx context.Context) ([]RunningRun, error)
	// SetRunSession stores claude's session of run runID unless the run has one already.
	SetRunSession(ctx context.Context, runID int64, session string) error
	// ParkRun moves the running run to waiting with text as its question and appends the question entry in one
	// change, returning the entry's seq and the seq after the status change; a run not running answers an error.
	ParkRun(ctx context.Context, runID int64, question Entry, text string) (entrySeq, waitSeq int64, err error)
	// ReplyToRun stores text as the pending reply to the waiting latest run of agent agentNumber at station of the work
	// item letter-number and appends reply in one change, returning the entry's seq and whether the agent is a spawned
	// one. A run not waiting, or with a reply pending already, answers ErrStatusDiffers.
	ReplyToRun(ctx context.Context, letter string, number int, station string, agentNumber int, reply Entry,
		text string, history *workitem.HistoryEntry) (seq int64, spawned bool, err error)
	// ListRepliedRuns returns the waiting runs with a pending reply, oldest reply first.
	ListRepliedRuns(ctx context.Context) ([]RepliedRun, error)
	// ResumeRun moves the waiting run with a pending reply back to running, clearing the reply's pending mark and the
	// run's MCP token, and returns the seq after the change.
	ResumeRun(ctx context.Context, runID int64) (int64, error)
	// SpawnRun stores a queued run at station spawned by run parentRunID on its work item, with the next agent number
	// there, title and message, one level deeper than its spawner, and returns its id and number.
	SpawnRun(ctx context.Context, parentRunID int64, station, title, message string, at time.Time) (runID int64,
		number int, err error)
	// ListQueuedSpawns returns the queued spawned runs, oldest first; StartQueuedSpawn moves one of them to running.
	ListQueuedSpawns(ctx context.Context) ([]QueuedSpawn, error)
	StartQueuedSpawn(ctx context.Context, runID int64, at time.Time) error
	// SpawnTally counts the spawns of every run of run runID's agent that are not collected, and all of them by station.
	SpawnTally(ctx context.Context, runID int64) (SpawnTally, error)
	// CountUncollectedSpawns returns how many spawns of run runID's agent, made in any of its runs, are not collected.
	CountUncollectedSpawns(ctx context.Context, runID int64) (int, error)
	// ListSpawns returns the spawns of run runID's agent, made in any of its runs, oldest first.
	ListSpawns(ctx context.Context, runID int64) ([]Spawn, error)
	// ParkRunOnSpawns moves the running run to waiting on its spawns and returns the seq after the change; a run not
	// running answers an error.
	ParkRunOnSpawns(ctx context.Context, runID int64) (int64, error)
	// ListCollectableSpawners returns the runs waiting on their spawns whose uncollected spawns, at least one, have all
	// ended, oldest first.
	ListCollectableSpawners(ctx context.Context) ([]WaitingSpawner, error)
	// CollectSpawns marks the ended spawns of the waiting run runID's agent collected and moves the run back to
	// running, clearing its MCP token, in one change, returning their results, oldest first, its session and tokens,
	// and the seq after the change. A run not waiting on spawns that have all ended answers an error; nothing changes.
	CollectSpawns(ctx context.Context, runID int64) (Collected, error)
	// SetSpawnBranch stores branch as the branch the spawned run runID works on.
	SetSpawnBranch(ctx context.Context, runID int64, branch string) error
	// SetReadHead stores head as the commit run runID last read: its checkout's HEAD or the PR head of a read_pr.
	SetReadHead(ctx context.Context, runID int64, head string) error
	// ReadHead returns the commit run runID last read, "" while it has read none.
	ReadHead(ctx context.Context, runID int64) (string, error)
	// SaveRunReview stores review as one run runID posted on its work item's PR, or is about to post when its ReviewID
	// is 0, replacing what the run stored on the same commit.
	SaveRunReview(ctx context.Context, runID int64, review PostedReview) error
	// KeepRunReview stores review, which GitHub holds, as one run runID posted, and adds e to the run in one change,
	// returning e's seq; when it fails, neither is kept.
	KeepRunReview(ctx context.Context, runID int64, review PostedReview, e Entry) (int64, error)
	// RunReview returns the review run runID posted, or is posting, on commit, and false when it stored none there.
	RunReview(ctx context.Context, runID int64, commit string) (PostedReview, bool, error)
	// DeleteRunReview forgets the review run runID stored on commit, if any.
	DeleteRunReview(ctx context.Context, runID int64, commit string) error
	// ReviewVerdicts returns, by identity, the latest approve or request_changes kept on the work item of run runID,
	// on any commit and from any of its runs; comments and reviews still being posted are left out.
	ReviewVerdicts(ctx context.Context, runID int64) (map[string]string, error)
}

// RestartReason is the failure reason of a run that a restart found running.
const RestartReason = "stopped by a restart"

// Runner starts a run for each work item that has none or whose latest run is queued: a worktree of its repo's
// clone, `claude -p` in it, and the output stream stored as entries. At most MaxWorking runs go at once.
type Runner struct {
	Store      Store
	Definition *definition.Holder
	Repos      []config.Repo
	// Home is the schematicx home; worktrees go under its worktrees folder.
	Home string
	// Interval is the time between looks for work; zero means DefaultInterval.
	Interval time.Duration
	// MaxWorking is how many runs may go at once; zero means config.DefaultMaxWorking.
	MaxWorking int
	Logger     *slog.Logger
	Now        func() time.Time
	// Events gets each stored entry and status change; nil publishes nothing.
	Events *Events
	// Listen is the host:port the HTTP server listens on, where each run's claude reaches its MCP endpoint.
	Listen string
	// FinishGrace is how long claude may take to exit after finish ended the run; zero means DefaultFinishGrace.
	FinishGrace time.Duration
	// WorktreeRemoveLimit is how long removing a run's worktree may take; zero means DefaultWorktreeRemoveLimit.
	WorktreeRemoveLimit time.Duration
	// DesignHosts are the hosts fetch_design may download from; DesignClient downloads, nil meaning a plain client.
	DesignHosts  []string
	DesignClient *http.Client
	// Issues lists the run's repo's tickets for list_issues; nil answers list_issues an error.
	Issues TicketLister
	// Tickets rereads the work item's ticket on Retry so the new run gets its title and text as the tracker has them
	// now, on RefreshIssue, and for the end check, sets the ticket's state on each move and closes it when its PR is
	// merged at end; nil keeps the stored text on Retry and sets no state.
	Tickets TicketTracker
	// Labels adds the done label to a merged sub-issue; nil adds none.
	Labels Labeler
	// Pulls finds and opens the work item's PR for open_pr and the finish check; nil answers both an error.
	Pulls Pulls
	// Posters post as the config.yaml identity each is named after, for a station whose posts_as names it.
	Posters map[string]Identity
	// IdentityOrder are the names of Posters in config.yaml's order, which a PR's reviewers are listed in; names it
	// leaves out come after it, sorted.
	IdentityOrder []string
	// PostersChecked, when set, must report true before anything is posted as an identity: until then an identity's
	// login may still turn out to repeat the main login or another identity's, which refuses the start.
	PostersChecked func() bool
	// TokenEnvs are the environment variables holding the identities' tokens; no agent's process gets them, as the
	// engine posts for it.
	TokenEnvs []string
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
	// MergePRLimit is how long one merge_pr call may take in all; zero means DefaultMergePRLimit.
	MergePRLimit time.Duration
	// GitHubRequestTimeout is how long each GitHub request merge_pr makes may take before it gives up; zero means
	// DefaultGitHubRequestTimeout.
	GitHubRequestTimeout time.Duration
	// PRSummaryLimit is how long claude may take to write a PR's summary; zero means DefaultPRSummaryLimit.
	PRSummaryLimit time.Duration
	// ClaudeCommand is the claude program a claude station and a PR summary run; empty means claude on PATH.
	ClaudeCommand string
	// CodexCommand is the codex program a codex station runs; empty means codex on PATH.
	CodexCommand string

	wakeOnce sync.Once
	wake     chan struct{}

	mu       sync.Mutex
	working  int
	started  int
	finishes map[int64]*finishBox
	stops    map[int64]*runStop
	// refLocks holds one lock per work item ref, taken around each store change and its publication so subscribers
	// see them in seq order. Never hold one while waiting on claude or git.
	refLocks map[string]*sync.Mutex
	// noSubTasks is held from reading a run's entries to adding its no_sub_tasks event, so the event is added once.
	noSubTasks sync.Mutex
	pause      *Pause
	// admit is held for writing by Pause and for reading by each admission of main-line work, so no admission that
	// read "not paused" is still writing once Pause returns. Take it before mu, and never twice in one goroutine.
	admit sync.RWMutex
	// removeTree removes a folder directly under <home>/tmp; nil means removeRunTmpDir.
	removeTree func(home, dir string) error

	measures background
}

// lockRef locks the work item ref's state changes and returns the unlock.
func (r *Runner) lockRef(ref string) func() {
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

// Wake makes a running Run look for work at once rather than at its next tick. It never blocks.
func (r *Runner) Wake() {
	select {
	case r.wakeChan() <- struct{}{}:
	default:
	}
}

func (r *Runner) wakeChan() chan struct{} {
	r.wakeOnce.Do(func() { r.wake = make(chan struct{}, 1) })
	return r.wake
}

// Run looks for work at once, then on every tick, Wake or end of a run, until ctx is done, logging each failure. It
// returns once the runs it started and the measuring of the PRs they ended have stopped.
func (r *Runner) Run(ctx context.Context) {
	interval := r.Interval
	if interval <= 0 {
		interval = DefaultInterval
	}
	wake := r.wakeChan()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	defer r.measures.Wait()
	var runs sync.WaitGroup
	defer runs.Wait()
	logFailure := func(err error) {
		if ctx.Err() == nil {
			r.Logger.Error("run work items", "err", err)
		}
	}
	for {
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

// RunOnce runs every work item that has never had a run or has a queued one, oldest first and at most MaxWorking at
// once, and returns when they have all ended and the PRs they ended are measured. A run that cannot start or fails is
// stored as failed; only a failing store ends RunOnce early, after the runs already going have ended.
func (r *Runner) RunOnce(ctx context.Context) error {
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
		left, err := r.startWaiting(ctx, &runs, failed)
		if err != nil || failedErr() != nil || (!left && idle && r.startedCount() == started && r.workingCount() == 0) {
			runs.Wait()
			r.measures.Wait()
			return errors.Join(err, failedErr())
		}
		select {
		case <-ctx.Done():
			runs.Wait()
			r.measures.Wait()
			return errors.Join(ctx.Err(), failedErr())
		case <-wake:
		}
	}
}

// startWaiting starts runs for work items without one or with a queued one, oldest first, while fewer than MaxWorking
// are going. Each run goes on in runs, reports a failing store to failed and wakes the runner when it ends. left says
// whether work items may be waiting for a free place; the error is only a failing store or ctx ending. While paused,
// only the work of agents still running starts: their replied spawned runs, collectable spawners and queued spawns;
// each main-line start goes through Admit. Work held by the pause is not left, as only Resume, which wakes the runner,
// can start it.
func (r *Runner) startWaiting(ctx context.Context, runs *sync.WaitGroup, failed func(error)) (left bool, err error) {
	if r.workingCount() >= r.maxWorking() {
		return true, nil
	}
	replied, err := r.Store.ListRepliedRuns(ctx)
	if err != nil {
		return false, err
	}
	for _, rr := range replied {
		if r.workingCount() >= r.maxWorking() {
			return true, nil
		}
		if err := ctx.Err(); err != nil {
			return true, err
		}
		if _, going := r.finishBox(rr.ID); going {
			// The turn that asked has not ended yet; its end wakes the runner.
			left = true
			continue
		}
		admitted, err := r.admitUnlessSpawned(rr.Spawn, func() error {
			return r.resumeRun(ctx, rr.ID, rr.Item.Ref(), spawnAgent(rr.Spawn))
		})
		if err != nil {
			return true, err
		}
		if !admitted {
			continue
		}
		r.addWorking(1)
		runs.Go(func() {
			defer r.Wake()
			defer r.addWorking(-1)
			start := agentStart{spawn: rr.Spawn, resume: &resumeTurn{
				session: rr.Session, prompt: replyPrompt(rr.Reply), usage: rr.Usage, inPlace: true,
			}}
			if err := r.runStarted(ctx, rr.ID, rr.Item, start); err != nil {
				failed(err)
			}
		})
	}
	spawners, err := r.Store.ListCollectableSpawners(ctx)
	if err != nil {
		return false, err
	}
	for _, ws := range spawners {
		if r.workingCount() >= r.maxWorking() {
			return true, nil
		}
		if err := ctx.Err(); err != nil {
			return true, err
		}
		if _, going := r.finishBox(ws.ID); going {
			// The turn that called wait has not ended yet; its end wakes the runner.
			left = true
			continue
		}
		c, err := r.collect(ctx, ws)
		if err != nil {
			return true, err
		}
		r.addWorking(1)
		runs.Go(func() {
			defer r.Wake()
			defer r.addWorking(-1)
			start := agentStart{spawn: ws.Spawn, resume: &resumeTurn{
				session: c.Session, prompt: spawnResultsPrompt(c.Results), usage: c.Usage, inPlace: true,
			}}
			if err := r.runStarted(ctx, ws.ID, ws.Item, start); err != nil {
				failed(err)
			}
		})
	}
	spawns, err := r.Store.ListQueuedSpawns(ctx)
	if err != nil {
		return false, err
	}
	for _, sp := range spawns {
		if r.workingCount() >= r.maxWorking() {
			return true, nil
		}
		if err := ctx.Err(); err != nil {
			return true, err
		}
		if err := r.startSpawn(ctx, sp.ID, sp.Item.Ref()); err != nil {
			return true, err
		}
		r.addWorking(1)
		runs.Go(func() {
			defer r.Wake()
			defer r.addWorking(-1)
			if err := r.runStarted(ctx, sp.ID, sp.Item, agentStart{spawn: &sp}); err != nil {
				failed(err)
			}
		})
	}
	items, err := r.Store.ListWaitingWorkItems(ctx)
	if err != nil {
		return false, err
	}
	for i, w := range items {
		if r.workingCount() >= r.maxWorking() {
			return i < len(items), nil
		}
		if err := ctx.Err(); err != nil {
			return true, err
		}
		var runID int64
		var start agentStart
		admitted, err := r.Admit(func() (err error) {
			runID, start, err = r.startRun(ctx, w)
			return err
		})
		if err != nil {
			return true, err
		}
		if !admitted {
			return left, nil
		}
		r.addWorking(1)
		runs.Go(func() {
			defer r.Wake()
			defer r.addWorking(-1)
			if err := r.runStarted(ctx, runID, w, start); err != nil {
				failed(err)
			}
		})
	}
	return left, nil
}

// resumeRun moves the replied waiting run runID of the work item ref back to running and publishes its status, for
// agent when the run is spawned.
func (r *Runner) resumeRun(ctx context.Context, runID int64, ref string, agent *AgentRef) error {
	unlock := r.lockRef(ref)
	defer unlock()
	seq, err := r.Store.ResumeRun(ctx, runID)
	if err != nil {
		return err
	}
	r.Events.Publish(Event{WorkItem: ref, Seq: seq, Status: Running, Agent: agent})
	return nil
}

// Retry queues a new run of the work item letter-number, which the runner starts as it would a new work item, and
// publishes its running status. Only a work item whose latest run failed can be retried; any other answers
// ErrNotRetryable. The old runs and their entries stay stored. The issue's title and body are first reread from
// GitHub and stored with the queued run, so the run never starts from the text they replace. A non-empty note is
// stored with the queued run, whose prompt gives it to the agent. history, when not nil, is added to the work item's
// history with the queued run, in one change, as for the other methods that take one.
func (r *Runner) Retry(ctx context.Context, letter string, number int, note string, history *workitem.HistoryEntry,
) error {
	ref := workitem.Ref(letter, number)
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
func (r *Runner) latestFailedRun(ctx context.Context, letter string, number int) (int64, error) {
	runs, err := r.Store.Runs(ctx, letter, number)
	if err != nil {
		return 0, err
	}
	for i := len(runs) - 1; i >= 0; i-- {
		if runs[i].SpawnedBy != nil {
			continue
		}
		if runs[i].Status != Failed {
			return 0, ErrNotRetryable
		}
		return runs[i].ID, nil
	}
	return 0, ErrNotRetryable
}

// changedIssueText returns the work item's ticket title and text as its tracker has them now when they differ from
// the stored ones, else nil. The tracker failing keeps the stored text, so a retry never waits on it; only a failing
// store is an error.
func (r *Runner) changedIssueText(ctx context.Context, letter string, number int, ref string) (*IssueText, error) {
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
	return &IssueText{Title: tk.Title, Body: tk.Text}, nil
}

func (r *Runner) queueRetry(ctx context.Context, letter string, number int, ref string, failedRunID int64,
	text *IssueText, note string, history *workitem.HistoryEntry,
) error {
	unlock := r.lockRef(ref)
	defer unlock()
	seq, err := r.Store.QueueRetry(ctx, letter, number, failedRunID, r.now(), text, note, history)
	if errors.Is(err, ErrStatusDiffers) {
		return fmt.Errorf("retry %s: %w", ref, ErrNotRetryable)
	}
	if err != nil {
		return fmt.Errorf("retry %s: %w", ref, err)
	}
	r.Events.Publish(Event{WorkItem: ref, Seq: seq, Status: Running})
	return nil
}

// RefreshIssue rereads the work item letter-number's ticket title and text from its tracker and, when they changed,
// stores them for its next run without queueing one; it reports whether they changed. A work item without a ticket
// answers ErrNoIssue, and the tracker failing, or no tracker, an error wrapping ErrIssueUnreadable. history, when not
// nil, is added with the text, or alone when it did not change, with Detail saying whether it changed.
func (r *Runner) RefreshIssue(ctx context.Context, letter string, number int, history *workitem.HistoryEntry) (bool,
	error,
) {
	ref := workitem.Ref(letter, number)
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
		err = r.Store.SetIssueText(ctx, letter, number, IssueText{Title: tk.Title, Body: tk.Text}, history)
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

// Recover ends every run left running by an earlier process as failed with RestartReason and a failed entry saying
// it, then removes those runs' worktrees and prunes each clone's worktree list. It then removes everything under
// <home>/tmp, whether or not any run was left running: no turn runs yet, and no waiting run keeps anything there. Waiting
// runs, and their worktrees, are left as they are: no process of theirs was lost, and a reply resumes them from the
// stored session with a new TMPDIR. Call it before Run or RunOnce: a run they started would be failed too. Its error is
// only a failing store; a worktree or temporary folder that will not go is logged.
func (r *Runner) Recover(ctx context.Context) error {
	running, err := r.Store.ListRunningRuns(ctx)
	if err != nil {
		return fmt.Errorf("recover running runs: %w", err)
	}
	for _, rr := range running {
		ref := workitem.Ref(rr.Letter, rr.Number)
		if rr.ParentRunID != 0 {
			r.removeWorktree(ctx, rr.Repo, ref, r.worktreePath(ref, rr.ID))
			// Nothing subscribes before the runner starts, so the ended run's agent need not be named.
			if err := r.endSpawned(ctx, rr.ID, ref, nil, RestartReason, nil); err != nil {
				return fmt.Errorf("recover spawned run %d of %s: %w", rr.ID, ref, err)
			}
			continue
		}
		if err := r.claimBranch(ctx, rr.ID, ref); err != nil {
			return fmt.Errorf("recover run %d of %s: %w", rr.ID, ref, err)
		}
		r.removeWorktree(ctx, rr.Repo, ref, r.worktreePath(ref, 0))
		w := workitem.WorkItem{Letter: rr.Letter, Number: rr.Number, Repo: rr.Repo}
		if err := r.end(ctx, rr.ID, w, RestartReason, nil); err != nil {
			return fmt.Errorf("recover run %d of %s: %w", rr.ID, ref, err)
		}
	}
	r.removeLeftoverTmpDirs()
	if len(running) == 0 {
		return nil
	}
	for _, repo := range r.Repos {
		if out, err := git(ctx, repo.Path, "worktree", "prune"); err != nil {
			r.Logger.Error("prune worktrees", "clone", repo.Path, "err", err, "output", out)
		}
	}
	return nil
}

// claimBranch records the work item ref's branch as made when its leftover worktree has a branch with ref's prefix
// checked out: a run stopped between making the branch and recording it would otherwise leave every retry refusing it.
func (r *Runner) claimBranch(ctx context.Context, runID int64, ref string) error {
	if !onBranchWithPrefix(ctx, r.worktreePath(ref, 0), branchPrefix(ref)) {
		return nil
	}
	return r.Store.MarkBranchMade(ctx, runID)
}

// onBranchWithPrefix reports whether worktree is there with a branch whose name starts with prefix checked out.
func onBranchWithPrefix(ctx context.Context, worktree, prefix string) bool {
	if _, err := os.Stat(worktree); err != nil {
		return false
	}
	// Not --short: git prints heads/<branch> for it when a tag shares the branch's name.
	out, err := git(ctx, worktree, "symbolic-ref", "HEAD")
	return err == nil && strings.HasPrefix(strings.TrimSpace(out), "refs/heads/"+prefix)
}

// worktreePath is where a run of the work item ref works: the work item's own worktree on its main line, or, for the
// spawned run spawnRunID, a checkout of the spawned run's own.
func (r *Runner) worktreePath(ref string, spawnRunID int64) string {
	if spawnRunID == 0 {
		return filepath.Join(r.Home, "worktrees", ref)
	}
	return filepath.Join(r.Home, "worktrees", fmt.Sprintf("%s-spawn-%d", ref, spawnRunID))
}

// tmpPath is the run runID's TMPDIR. It stays short: a socket path under it, such as Chromium's SingletonSocket, has
// a limit of about 100 characters.
func (r *Runner) tmpPath(runID int64) string {
	return filepath.Join(r.Home, "tmp", strconv.FormatInt(runID, 10))
}

// makeTmpDir makes dir empty, readable by the engine's user only; a folder an earlier turn left there is removed first.
func (r *Runner) makeTmpDir(dir string) error {
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return err
	}
	if err := r.removeRunTmp(dir); err != nil {
		return err
	}
	root, err := openTmpRoot(r.Home)
	if err != nil {
		return err
	}
	if root == nil {
		return fmt.Errorf("%s is missing", filepath.Dir(dir))
	}
	defer func() { _ = root.Close() }()
	return root.Mkdir(filepath.Base(dir), 0o700)
}

// removeTmpDir kills the processes working inside dir, then removes it, logging a failure. A <home>/tmp that is a link
// or no folder is refused before any process is killed.
func (r *Runner) removeTmpDir(dir string, log *slog.Logger) {
	root, err := openTmpRoot(r.Home)
	if err != nil {
		log.Error("remove run temporary folder", "path", dir, "err", err)
		return
	}
	if root == nil {
		return
	}
	_ = root.Close()
	killProcessesInTmp(r.Home, filepath.Base(dir), log)
	if err := r.removeRunTmp(dir); err != nil {
		log.Error("remove run temporary folder", "path", dir, "err", err)
	}
}

// removeWorktree removes worktree, a run's worktree of the work item ref, from the clone of repo, when it is still
// there.
func (r *Runner) removeWorktree(ctx context.Context, repo, ref, worktree string) {
	if _, err := os.Stat(worktree); errors.Is(err, fs.ErrNotExist) {
		return
	}
	clone, ok := r.repo(repo)
	if !ok {
		r.Logger.Error("remove worktree", "work_item", ref, "err", "no clone of "+repo+" is in the config")
		return
	}
	r.gitRemoveWorktree(ctx, clone.Path, worktree, r.Logger.With("work_item", ref))
}

// removeRunWorktree is gitRemoveWorktree holding the clone's lock, so a spawn never reads its source commit from the
// worktree while git removes it.
func (r *Runner) removeRunWorktree(ctx context.Context, clone, worktree string, log *slog.Logger) {
	r.underCloneLock(ctx, clone, log, func() { r.gitRemoveWorktree(ctx, clone, worktree, log) })
}

// killRunProcesses is killProcessesIn holding the clone's lock, so a spawn's git read in the worktree is never killed.
func (r *Runner) killRunProcesses(ctx context.Context, clone, worktree string, log *slog.Logger) {
	r.underCloneLock(ctx, clone, log, func() { killProcessesIn(worktree, log) })
}

// underCloneLock runs cleanup holding the clone's lock. When the lock stays held past WorktreeRemoveLimit, it runs
// cleanup without it: a leftover worktree or processes are worse than a spawn's read failing. So cleanup can take up to
// WorktreeRemoveLimit before it starts, on top of its own time.
func (r *Runner) underCloneLock(ctx context.Context, clone string, log *slog.Logger, cleanup func()) {
	lockCtx, cancel := r.removeLimitContext(ctx)
	defer cancel()
	unlock, err := lockClone(lockCtx, clone)
	if err != nil {
		log.Warn("clean up the worktree without the clone's lock", "err", err)
		cleanup()
		return
	}
	defer unlock()
	cleanup()
}

// gitRemoveWorktree kills the processes working inside worktree, then force-removes it from clone within
// WorktreeRemoveLimit, even after ctx is done, logging a failure.
func (r *Runner) gitRemoveWorktree(ctx context.Context, clone, worktree string, log *slog.Logger) {
	killProcessesIn(worktree, log)
	limit := r.worktreeRemoveLimit()
	ctx, cancel := r.removeLimitContext(ctx)
	defer cancel()
	out, err := git(ctx, clone, "worktree", "remove", "--force", worktree)
	if err == nil {
		return
	}
	if ctx.Err() != nil {
		log.Error("remove worktree: stopped at its time limit", "limit", limit, "err", err, "output", out)
		return
	}
	log.Error("remove worktree", "err", err, "output", out)
}

func (r *Runner) maxWorking() int {
	if r.MaxWorking <= 0 {
		return config.DefaultMaxWorking
	}
	return r.MaxWorking
}

func (r *Runner) workingCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.working
}

// startedCount is how many times addWorking has counted a run starting.
func (r *Runner) startedCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.started
}

func (r *Runner) addWorking(n int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.working += n
	if n > 0 {
		r.started += n
	}
}

// startRun stores a new running run of w that opens with its issue entry and, when w had an earlier agent, the
// handoff from them, which it returns.
func (r *Runner) startRun(ctx context.Context, w workitem.WorkItem) (int64, agentStart, error) {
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
	issue, err := NewEntry(KindIssue, IssueData{Title: w.Title, Body: w.Body, Label: label, At: formatTime(started)},
		started)
	if err != nil {
		return 0, agentStart{}, fmt.Errorf("start run of %s: %w", w.Ref(), err)
	}
	entries := []Entry{issue}
	if resume.IssueUpdated {
		updated, err := NewEntry(KindEvent, EventData{Event: EventIssueUpdated, At: formatTime(started)}, started)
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
		handoff, err := NewEntry(KindHandoff, data, started)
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
		return runID, agentStart{resume: &resumeTurn{session: resume.Session, prompt: resume.Prompt}}, nil
	case returning != nil:
		var handoff *HandoffData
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
func (r *Runner) returningSession(ctx context.Context, w workitem.WorkItem, resume QueuedResume) (*returningSession,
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
	EarlierSession
	Provider string
}

// returnStart is how the return visit v of w to station starts: resuming v's session, or as a fresh start when a reload
// since v was chosen made station context: fresh or moved it to another provider. Its prompts are built from station,
// the same snapshot the run executes with.
func returnStart(station definition.Station, w workitem.WorkItem, v returnVisit) agentStart {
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
func (r *Runner) runStarted(ctx context.Context, runID int64, w workitem.WorkItem, start agentStart) error {
	stationName := w.Station
	if start.spawn != nil {
		stationName = start.spawn.Station
	}
	factory, station, found := r.findStation(w.Factory, stationName)
	if start.spawn != nil {
		station = spawnedStation(station)
	}
	if start.returning != nil {
		start = returnStart(station, w, *start.returning)
	}
	end := func(ctx context.Context, reason string, finish *Finish) error {
		if start.spawn != nil {
			return r.endSpawned(ctx, runID, w.Ref(), spawnAgent(start.spawn), reason, finish)
		}
		return r.end(ctx, runID, w, reason, finish)
	}
	log := r.Logger.With("work_item", w.Ref(), "run", runID)
	box := r.openFinishBox(runID, w)
	// The box stays open until the run has ended, so a finish call in between answers that the run has ended.
	defer r.closeFinishBox(runID)
	var failedWith string
	var endErr error
	endFailed := func(reason string) error { return end(context.WithoutCancel(ctx), reason, nil) }
	defer func() { r.forgetStop(runID, failedWith, endErr, endFailed) }()
	var reason string
	var finish *Finish
	if !found {
		reason = fmt.Sprintf("Station %s of factory %s is not in the definition.", stationName, w.Factory)
	} else {
		var err error
		reason, finish, err = r.runAgent(ctx, runID, w, start, factory, station, box, log)
		if box.hasAsked() {
			// The run waits for the person's reply; returning frees its working slot.
			return err
		}
		if err != nil {
			if ctx.Err() != nil {
				return err
			}
			endErr = endFailed("Could not store the run's output: " + err.Error())
			return errors.Join(err, endErr)
		}
		if reason != "" && ctx.Err() != nil {
			return ctx.Err()
		}
	}
	if endErr = end(context.WithoutCancel(ctx), reason, finish); endErr != nil {
		return endErr
	}
	if finish == nil {
		failedWith = reason
	}
	return nil
}

// end stores the run of w as done with a done entry holding finish's summary when reason is empty, moving w to
// finish's exit and its issue's station label with it, else as failed with a failed entry saying reason. It publishes
// the entry, then the move, or the status when the run failed or its exit is End. At a station that waits_for something
// a done run whose exit leaves the station holds w there instead, waiting, until CheckWaits settles it, as does a finish
// with HoldFor.
func (r *Runner) end(ctx context.Context, runID int64, w workitem.WorkItem, reason string, finish *Finish) error {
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
	entry, err := NewEntry(KindFailed, EndData{At: formatTime(at), Text: reason}, at)
	if err != nil {
		return fmt.Errorf("end run %d: %w", runID, err)
	}
	unlock := r.lockRef(ref)
	defer unlock()
	entrySeq, endSeq, err := r.Store.EndRunWithHistory(ctx, runID, entry, Failed, reason, Finish{}, at,
		r.stopHistory(runID, Failed, reason))
	if err != nil {
		return err
	}
	entry.Seq = entrySeq
	r.Events.Publish(Event{WorkItem: ref, Seq: entrySeq, Entry: &entry})
	r.Events.Publish(Event{WorkItem: ref, Seq: endSeq, Status: Failed})
	return nil
}

func doneEntry(runID int64, finish Finish, at time.Time) (Entry, error) {
	entry, err := NewEntry(KindDone, EndData{
		At: formatTime(at), Text: finish.Summary, Outcome: finish.Outcome, Next: finish.Next,
	}, at)
	if err != nil {
		return Entry{}, fmt.Errorf("end run %d: %w", runID, err)
	}
	return entry, nil
}

// endHeld stores the run done and holds its work item ref at its station waiting for waitFor, then publishes the done
// entry and the waiting status.
func (r *Runner) endHeld(ctx context.Context, runID int64, ref string, finish Finish, waitFor string,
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
	r.Events.Publish(Event{WorkItem: ref, Seq: endSeq, Status: Waiting})
	return nil
}

func (r *Runner) endDone(ctx context.Context, runID int64, ref string, finish Finish, to Arrival, at time.Time) error {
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
func (r *Runner) publishMove(ref string, endSeq int64, moved *Move) {
	switch {
	case moved == nil:
		r.Events.Publish(Event{WorkItem: ref, Seq: endSeq, Status: Done})
	case moved.Number == 0:
		r.Events.Publish(Event{WorkItem: ref, Seq: endSeq - 1, Moved: moved})
		r.Events.Publish(Event{WorkItem: ref, Seq: endSeq, Status: Waiting})
	default:
		r.Events.Publish(Event{WorkItem: ref, Seq: endSeq, Moved: moved})
	}
}

// waitStation describes station of factory when it is a wait station, and is zero otherwise or when it is unknown.
func (r *Runner) waitStation(factory, station string) WaitStation {
	_, st, found := r.findStation(factory, station)
	if !found || !st.IsWaitStation() {
		return WaitStation{}
	}
	return WaitStation{WaitFor: st.WaitsFor, Next: st.Next.Station}
}

// addRunEntry stores e in run runID of the work item ref and publishes it, for agent when the run is spawned.
func (r *Runner) addRunEntry(ctx context.Context, runID int64, ref string, e Entry, agent *AgentRef) error {
	unlock := r.lockRef(ref)
	defer unlock()
	seq, err := r.Store.AddRunEntry(ctx, runID, e)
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
	handoff *HandoffData
	resume  *resumeTurn
	spawn   *QueuedSpawn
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
	handoff *HandoffData
}

// storeStationPrompt stores what station prompt the session of main-line run runID holds once its turn starts as
// resume says. A fresh start, a return visit's prompt and its fallback give it prompt; a plain resume of a session
// keeps what the run stored; one without a session to resume begins a session that never got the station prompt.
func (r *Runner) storeStationPrompt(ctx context.Context, runID int64, resume *resumeTurn, prompt string) error {
	switch {
	case resume == nil || resume.fallback != "":
		return r.Store.SetRunStationPrompt(ctx, runID, &prompt)
	case resume.session == "":
		return r.Store.SetRunStationPrompt(ctx, runID, nil)
	}
	return nil
}

// resumeTurn resumes claude's session with prompt, adding to usage, the tokens the run used so far. inPlace goes on
// in the worktree the run's earlier turn left, as a waiting run does; else the turn gets a fresh worktree. A fallback
// other than "" is the prompt of a fresh session the run starts instead when claude cannot resume session.
type resumeTurn struct {
	session  string
	prompt   string
	usage    Usage
	inPlace  bool
	fallback string
}

// runAgent runs claude for w in a fresh worktree, or in the waiting run's own one when resuming it, and stores its
// output; it returns why the run failed, or "" and what the agent handed in through finish, which box receives. Its
// error is only a failing store, which the caller turns into a failed run when the store still accepts it.
func (r *Runner) runAgent(ctx context.Context, runID int64, w workitem.WorkItem, start agentStart,
	factory definition.Factory, station definition.Station, box *finishBox, log *slog.Logger,
) (string, *Finish, error) {
	if station.IsWaitStation() {
		return fmt.Sprintf("station %s is a wait station: no agent runs there", station.Name), nil, nil
	}
	if tool, ok := firstDeferredTool(station); ok {
		return fmt.Sprintf("station %s uses %s, which this engine does not implement yet", station.Name, tool), nil, nil
	}
	provider, model := station.RunsOn(), modelOf(factory, station)
	if err := r.Store.SetRunProvider(context.WithoutCancel(ctx), runID, provider, model); err != nil {
		return "", nil, err
	}
	repo, ok := r.repo(w.Repo)
	if !ok {
		return fmt.Sprintf("No clone of %s is in the config.", w.Repo), nil, nil
	}
	program, reason := r.agentProgram(provider)
	if reason != "" {
		return reason, nil, nil
	}
	ref := w.Ref()
	var spawnRunID int64
	if start.spawn != nil {
		spawnRunID = runID
	}
	// Every visit of the main line uses the same path: claude keeps sessions per working directory, so a return visit
	// to a context: resume station finds its earlier session only there.
	worktree := r.worktreePath(ref, spawnRunID)
	storeCtx := context.WithoutCancel(ctx)
	limit := station.TimeLimit
	if limit <= 0 {
		limit = DefaultTimeLimit
	}
	stopCtx, stopRun := context.WithCancelCause(ctx)
	defer stopRun(nil)
	r.stoppable(runID, stopRun)
	runCtx, cancel := context.WithTimeoutCause(stopCtx, limit, errTimeLimit)
	defer cancel()
	// A codex run without a thread starts a fresh exec with the resume prompt; claude cannot go on without its session.
	if start.resume != nil && start.resume.session == "" && provider != definition.ProviderCodex {
		return orStopped(runCtx, "the run has no claude session to resume"), nil, nil
	}
	// A waiting run's resumed turn goes on in the worktree the parking turn left, re-added when it is gone.
	switch {
	case start.resume != nil && start.resume.inPlace && occupied(worktree):
	case start.spawn != nil:
		if reason, err := r.addSpawnWorktree(ctx, runCtx, repo.Path, ref, worktree, *start.spawn, writesCode(station),
			limit, log); reason != "" || err != nil {
			return orStopped(runCtx, reason), nil, err
		}
	default:
		if reason, err := r.addRunWorktree(ctx, runCtx, runID, w, repo.Path, worktree, limit, log); reason != "" ||
			err != nil {
			return orStopped(runCtx, reason), nil, err
		}
	}
	tmpDir := r.tmpPath(runID)
	defer func() {
		// A waiting run's resumed turn goes on with the agent's uncommitted work in the same worktree, and a writing
		// spawn's uncommitted work stays for merge_subissue to commit onto its branch, as does a checkout git cannot read.
		keepsWork := false
		if start.spawn != nil && writesCode(station) {
			changed, err := hasChanges(storeCtx, worktree)
			keepsWork = changed || err != nil
		}
		if !box.hasAsked() && !keepsWork {
			r.removeRunWorktree(ctx, repo.Path, worktree, log)
		} else {
			r.killRunProcesses(ctx, repo.Path, worktree, log)
		}
		r.removeTmpDir(tmpDir, log)
	}()
	if err := r.makeTmpDir(tmpDir); err != nil {
		return orStopped(runCtx, fmt.Sprintf("Could not make the run's temporary folder: %v", err)), nil, nil
	}
	// A codex resume without a thread is a fresh exec, which holds no earlier reading but its checkout's; a return
	// visit's session read an older head, which is no reading of this run's.
	freshReading := start.resume == nil || start.resume.session == "" || start.resume.fallback != ""
	if station.IsReviewStation() && freshReading {
		if err := r.storeCheckoutHead(storeCtx, runID, worktree, log); err != nil {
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
	mcpConfig, err := r.mcpConfig(token)
	if err != nil {
		return orStopped(runCtx, fmt.Sprintf("Could not write the MCP config: %v", err)), nil, nil
	}
	procCtx, stop := context.WithCancelCause(runCtx)
	defer stop(nil)
	go r.stopAfterFinish(procCtx, box, stop)
	t := turn{
		program: program, provider: provider, dir: worktree, runID: runID, ref: ref, log: log,
		session: &sessionStore{}, agent: spawnAgent(start.spawn),
		// claude's own MCP call timeout would otherwise end a long tool call before the run's time limit does.
		env: append(withoutEnv(os.Environ(), append([]string{"TMPDIR"}, r.TokenEnvs...)...),
			fmt.Sprintf("MCP_TOOL_TIMEOUT=%d", limit.Milliseconds()), "TMPDIR="+tmpDir),
	}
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
		if provider == definition.ProviderCodex {
			session = start.thread
			t.session.stored = session != ""
		}
	}
	if start.spawn == nil {
		if err := r.storeStationPrompt(storeCtx, runID, start.resume, station.Prompt); err != nil {
			return "", nil, err
		}
	}
	var args []string
	if provider == definition.ProviderCodex {
		// codex prefers an API key in its environment over the login of `codex login`, which a codex station runs on.
		t.env = append(withoutEnv(os.Environ(), append([]string{"OPENAI_API_KEY", "TMPDIR"}, r.TokenEnvs...)...),
			"TMPDIR="+tmpDir)
		t.stdin = prompt
		args = codexArgs(r.mcpURL(token), limit, model, session)
	} else {
		args = claudeArgs(prompt, factory, station, mcpConfig)
		if session != "" {
			args = append(args, "--resume", session)
		}
	}
	var total Usage
	var fallback string
	if start.resume != nil {
		total, fallback = start.resume.usage, start.resume.fallback
	}
	for reminded := false; ; {
		end, err := r.runTurn(ctx, procCtx, t, args, &total)
		if err != nil {
			return "", nil, err
		}
		if end.startFailure != "" {
			return orStopped(runCtx, end.startFailure), nil, nil
		}
		if box.hasAsked() {
			return "", nil, nil
		}
		if reason := box.failed(); reason != "" {
			return reason, nil, nil
		}
		if finish, ok := box.result(); ok {
			return "", &finish, nil
		}
		if why, ok := stopReason(runCtx); ok {
			return why, nil, nil
		}
		_, sawResult := end.parser.Result()
		if fallback != "" && resumeRefused(provider, end) && !errors.Is(context.Cause(runCtx), errTimeLimit) {
			log.Warn("could not resume the station's last session; starting a fresh one", "session", session,
				"reason", refusalReason(provider, end))
			at := r.now()
			event, err := NewEntry(KindEvent, EventData{Event: EventSessionNotResumed, At: formatTime(at)}, at)
			if err != nil {
				return "", nil, fmt.Errorf("fall back from session %s: %w", session, err)
			}
			if err := r.addRunEntry(storeCtx, runID, ref, event, t.agent); err != nil {
				return "", nil, err
			}
			prompt, session, fallback = fallback, "", ""
			t.session.stored = false
			if provider == definition.ProviderCodex {
				t.stdin = prompt
				args = codexArgs(r.mcpURL(token), limit, model, "")
			} else {
				args = claudeArgs(prompt, factory, station, mcpConfig)
			}
			continue
		}
		fallback = ""
		switch {
		case errors.Is(context.Cause(runCtx), errTimeLimit):
			return "stopped at the time limit of " + formatLimit(limit), nil, nil
		case end.parser.ResultError() != "":
			return end.parser.ResultError(), nil, nil
		case end.waitErr != nil && provider == definition.ProviderCodex:
			return codexExitReason(end.stderr, end.waitErr), nil, nil
		case end.waitErr != nil:
			return exitReason(end.stderr, end.waitErr), nil, nil
		case !sawResult:
			return provider + " exited without a result", nil, nil
		}
		last := strings.TrimSpace(end.parser.LastMessage())
		if strings.HasPrefix(last, "I stopped:") {
			return last, nil, nil
		}
		if named := end.parser.SessionID(); named != "" {
			session = named
		}
		if reminded || (session == "" && provider != definition.ProviderCodex) {
			return "the agent ended its turn without calling finish", nil, nil
		}
		switch {
		case provider == definition.ProviderCodex && session == "":
			// A fresh thread holds none of the turn's work, so it gets the turn's prompt before the reminder.
			t.stdin = prompt + "\n\n" + finishReminder
			args = codexArgs(r.mcpURL(token), limit, model, "")
			if station.IsReviewStation() {
				if err := r.storeCheckoutHead(storeCtx, runID, worktree, log); err != nil {
					return "", nil, err
				}
			}
		case provider == definition.ProviderCodex:
			t.stdin = finishReminder
			args = codexArgs(r.mcpURL(token), limit, model, session)
		default:
			args = append(claudeArgs(finishReminder, factory, station, mcpConfig), "--resume", session)
		}
		reminded = true
	}
}

// resumeRefused reports whether the turn end shows provider refused to resume its session: no session or thread named,
// no result, and an error. claude's error is its exit; codex may also report it as an error line, and does not name the
// thread when it cannot resume it.
func resumeRefused(provider string, end turnEnd) bool {
	_, sawResult := end.parser.Result()
	if sawResult || end.parser.SessionID() != "" {
		return false
	}
	if provider == definition.ProviderCodex {
		return end.waitErr != nil || end.parser.ResultError() != ""
	}
	return end.waitErr != nil && end.parser.ResultError() == ""
}

// refusalReason is why provider refused to resume, for a turn end resumeRefused accepts.
func refusalReason(provider string, end turnEnd) string {
	switch {
	case end.parser.ResultError() != "":
		return end.parser.ResultError()
	case provider == definition.ProviderCodex:
		return codexExitReason(end.stderr, end.waitErr)
	}
	return exitReason(end.stderr, end.waitErr)
}

// addRunWorktree checks the work item w's branch out at worktree in clone under runCtx, making the branch when no
// earlier run did and recording it, and returns why it could not. Its error is only a failing store.
func (r *Runner) addRunWorktree(ctx, runCtx context.Context, runID int64, w workitem.WorkItem, clone, worktree string,
	limit time.Duration, log *slog.Logger,
) (string, error) {
	storeCtx := context.WithoutCancel(ctx)
	branchMade, err := r.Store.BranchMade(storeCtx, runID)
	if err != nil {
		return "", err
	}
	branch, err := branchOf(runCtx, clone, w, branchMade)
	if err != nil {
		log.Error("find branch", "err", err)
		if errors.Is(context.Cause(runCtx), errTimeLimit) {
			return "stopped at the time limit of " + formatLimit(limit), nil
		}
		return fmt.Sprintf("Could not add a git worktree for %s: %v", w.Ref(), err), nil
	}
	branchExisted, err := hasBranch(runCtx, clone, branch)
	if err != nil {
		branchExisted = true
	}
	if err := r.clearLeftoverFolder(runCtx, clone, worktree, log); err != nil {
		log.Error("clear worktree path", "err", err)
		if errors.Is(context.Cause(runCtx), errTimeLimit) {
			return "stopped at the time limit of " + formatLimit(limit), nil
		}
		return fmt.Sprintf("Could not add a git worktree for %s: %s", w.Ref(), firstLine("", err)), nil
	}
	added := addition{
		clone: clone, branch: branch, worktree: worktree, branchExisted: branchExisted,
		worktreeExisted: occupied(worktree),
	}
	if out, err := addWorktree(runCtx, clone, branch, worktree, branchMade); err != nil {
		log.Error("add worktree", "err", err, "output", out)
		if !errors.Is(err, errCloneBusy) {
			r.undoAdd(ctx, added, log)
		}
		if errors.Is(context.Cause(runCtx), errTimeLimit) {
			return "stopped at the time limit of " + formatLimit(limit), nil
		}
		return fmt.Sprintf("Could not add a git worktree for %s: %s", w.Ref(), firstLine(out, err)), nil
	}
	if !branchMade {
		if err := r.Store.MarkBranchMade(storeCtx, runID); err != nil {
			// An unrecorded branch would refuse every retry, so it goes with its worktree.
			r.undoAdd(ctx, added, log)
			return "", err
		}
	}
	return "", nil
}

// storeCheckoutHead stores the HEAD of worktree as run runID's read head, so a review that reads its checkout and never
// calls read_pr passes for that commit; a read_pr later overwrites it. A HEAD git cannot read clears the read head, which
// leaves the pass to ask for read_pr. Its error is only a failing store.
func (r *Runner) storeCheckoutHead(ctx context.Context, runID int64, worktree string, log *slog.Logger) error {
	out, gitErr := git(ctx, worktree, "rev-parse", "HEAD")
	if gitErr == nil {
		return r.Store.SetReadHead(ctx, runID, strings.TrimSpace(out))
	}
	log.Error("read checkout head", "err", gitErr, "output", out)
	return r.Store.SetReadHead(ctx, runID, "")
}

// finishReminder is the prompt of the one extra turn an agent gets when it ends its turn without calling finish.
// Recreates FINISH_REMINDER of the old engine's StationLauncher at 723c29a5.
const finishReminder = "You ended your turn without calling `finish`, so your work has not been handed on. " +
	"If the work is done, call `finish` now, as the How to finish section says. " +
	"If you cannot do it, end your turn with one message that starts with \"I stopped:\" and gives the reason."

// turn is what every agent process of one run shares.
type turn struct {
	program string
	// provider is the CLI program is, definition.ProviderClaude or ProviderCodex.
	provider string
	dir      string
	env      []string
	// stdin is the prompt codex reads; claude gets its prompt in its arguments.
	stdin string
	runID int64
	ref   string
	log   *slog.Logger
	// agent is the spawned agent the run's published entries are about, nil on the work item's main line.
	agent *AgentRef
	// session records whether claude's session of the run is stored, which happens once per run.
	session *sessionStore
}

type sessionStore struct {
	stored bool
}

// streamParser reads an agent CLI's output stream, one line at a time, into run entries and the turn's result.
type streamParser interface {
	Feed(line []byte, at time.Time) ([]Entry, error)
	// Result is the usage of the turn's result and whether one came.
	Result() (Usage, bool)
	// ResultError is why the CLI reported the turn failed, "" when it did not.
	ResultError() string
	// SessionID is the session or thread the turn can be resumed in, "" until the stream names it.
	SessionID() string
	LastMessage() string
}

// agentProgram is the path of the provider's CLI, or why it cannot be found.
func (r *Runner) agentProgram(provider string) (path, reason string) {
	if provider != definition.ProviderCodex {
		path, err := r.claudeProgram()
		if err != nil && r.ClaudeCommand == "" {
			return "", "claude is not on PATH."
		}
		if err != nil {
			return "", startFailure(provider, err)
		}
		return path, ""
	}
	command := r.CodexCommand
	if command == "" {
		command = "codex"
	}
	path, err := exec.LookPath(command)
	if err != nil {
		return "", startFailure(provider, err)
	}
	return path, ""
}

// claudeProgram is the path of ClaudeCommand, or of claude on PATH when it is empty.
func (r *Runner) claudeProgram() (string, error) {
	command := r.ClaudeCommand
	if command == "" {
		command = "claude"
	}
	return exec.LookPath(command)
}

// startFailure is the failure reason of a provider's CLI that did not start with err.
func startFailure(provider string, err error) string {
	if provider == definition.ProviderCodex {
		return fmt.Sprintf("cannot start codex: %v", err)
	}
	return fmt.Sprintf("Could not start claude: %v", err)
}

// turnEnd is how one claude process ended: startFailure when it never started, else the parser that read its stream,
// its exit and the tail of its stderr.
type turnEnd struct {
	startFailure string
	parser       streamParser
	waitErr      error
	stderr       string
}

// runTurn starts claude with args under procCtx, stores its stream as run entries until it exits and adds its result's
// tokens to total, storing the sum. Its error is only a failing store.
func (r *Runner) runTurn(ctx, procCtx context.Context, t turn, args []string, total *Usage) (turnEnd, error) {
	procCtx, kill := context.WithCancelCause(procCtx)
	defer kill(nil)
	cmd := exec.CommandContext(procCtx, t.program, args...) //nolint:gosec // program is the configured claude or codex binary from agentProgram; arguments are built here, no shell
	cmd.Dir = t.dir
	cmd.Env = t.env
	if t.provider == definition.ProviderCodex {
		cmd.Stdin = strings.NewReader(t.stdin)
	}
	killGroupOnCancel(cmd)
	cmd.WaitDelay = drainDelay
	// Pipes of our own, not exec's, so Wait returns when claude exits even while a child of it holds them open.
	stdout, stdoutW, err := os.Pipe()
	if err != nil {
		return turnEnd{startFailure: startFailure(t.provider, err)}, nil
	}
	defer func() { _ = stdout.Close() }()
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		_ = stdoutW.Close()
		return turnEnd{startFailure: startFailure(t.provider, err)}, nil
	}
	defer func() { _ = stderrR.Close() }()
	cmd.Stdout, cmd.Stderr = stdoutW, stderrW
	startErr := cmd.Start()
	_, _ = stdoutW.Close(), stderrW.Close()
	if startErr != nil {
		return turnEnd{startFailure: startFailure(t.provider, startErr)}, nil
	}
	stderr := &tailBuffer{max: maxStderrBytes}
	stderrDone := make(chan struct{})
	go func() {
		defer close(stderrDone)
		_, _ = io.Copy(stderr, stderrR)
	}()
	var waitErr error
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		waitErr = cmd.Wait()
	}()
	drained := make(chan struct{})
	defer close(drained)
	go closeAfterDrain(exited, drained, stdout, stderrR)

	parser, readErr := r.readStream(ctx, t, stdout)
	if readErr != nil {
		// Nobody reads claude's stdout any more, so it would block on a full pipe until the time limit.
		kill(readErr)
	}
	<-exited
	// Background children of claude, such as a dev server, would outlive the turn and write into a removed worktree.
	if err := killGroup(cmd); err != nil {
		r.Logger.Warn("kill claude's process group", "run", t.runID, "err", err)
	}
	<-stderrDone
	if readErr != nil {
		return turnEnd{}, readErr
	}
	if usage, ok := parser.Result(); ok {
		total.InputTokens += usage.InputTokens
		total.OutputTokens += usage.OutputTokens
		total.CacheReadTokens += usage.CacheReadTokens
		total.CacheCreationTokens += usage.CacheCreationTokens
		if err := r.Store.SetRunTokens(context.WithoutCancel(ctx), t.runID, *total); err != nil {
			return turnEnd{}, err
		}
	}
	return turnEnd{parser: parser, waitErr: waitErr, stderr: stderr.String()}, nil
}

// drainDelay is how long claude's output is still read after claude exits, for a child of it that inherited the pipes.
const drainDelay = time.Second

// closeAfterDrain closes files drainDelay after exited, so their readers end, unless done comes first.
func closeAfterDrain(exited, done <-chan struct{}, files ...*os.File) {
	select {
	case <-exited:
	case <-done:
		return
	}
	timer := time.NewTimer(drainDelay)
	defer timer.Stop()
	select {
	case <-timer.C:
		for _, f := range files {
			_ = f.Close()
		}
	case <-done:
	}
}

// stopAfterFinish stops claude, as the time limit does, once FinishGrace has passed after finish ended the run.
func (r *Runner) stopAfterFinish(ctx context.Context, box *finishBox, stop context.CancelCauseFunc) {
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

// exitReason is the first non-empty line claude printed to stderr, else how it exited.
func exitReason(stderr string, waitErr error) string {
	if line := firstNonEmptyLine(stderr); line != "" {
		return line
	}
	var exitErr *exec.ExitError
	if errors.As(waitErr, &exitErr) {
		if code := exitErr.ExitCode(); code >= 0 {
			return fmt.Sprintf("claude exited with code %d", code)
		}
		return "claude was stopped: " + exitErr.String()
	}
	return "claude failed: " + waitErr.Error()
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

// tailBuffer keeps the last max bytes written to it.
type tailBuffer struct {
	max int
	buf []byte
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.buf = append(b.buf, p...)
	if over := len(b.buf) - b.max; over > 0 {
		b.buf = append(b.buf[:0], b.buf[over:]...)
	}
	return len(p), nil
}

func (b *tailBuffer) String() string {
	return string(b.buf)
}

// readStream stores the entries of t's claude output as they complete, and claude's session once the stream names it
// unless t's run has it already, and returns the parser that read them. The result's own done entry is not stored: a
// run's done entry holds the summary finish handed in. Its error is only a failing store; a line it cannot read is
// logged and skipped. stdout closed under it ends the stream as EOF does.
func (r *Runner) readStream(ctx context.Context, t turn, stdout io.Reader) (streamParser, error) {
	ctx = context.WithoutCancel(ctx)
	runID, ref, log := t.runID, t.ref, t.log
	var parser streamParser = NewStreamParser(log)
	if t.provider == definition.ProviderCodex {
		parser = NewCodexParser(log)
	}
	reader := bufio.NewReaderSize(stdout, 64<<10)
	for {
		line, tooLong, readErr := readLine(reader, maxLineBytes)
		if tooLong {
			log.Warn("skip a claude output line over the limit", "limit_bytes", maxLineBytes)
		} else if len(line) > 0 {
			entries, err := parser.Feed(line, r.now())
			if err != nil {
				return nil, fmt.Errorf("read output of run %d: %w", runID, err)
			}
			if session := parser.SessionID(); session != "" && !t.session.stored {
				if err := r.Store.SetRunSession(ctx, runID, session); err != nil {
					return nil, err
				}
				t.session.stored = true
			}
			for _, e := range entries {
				if e.Kind == KindDone {
					continue
				}
				if err := r.addRunEntry(ctx, runID, ref, e, t.agent); err != nil {
					return nil, err
				}
			}
		}
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) && !errors.Is(readErr, os.ErrClosed) {
				log.Warn("read claude output", "err", readErr)
				// Drain the rest so claude is not blocked writing to a full pipe.
				_, _ = io.Copy(io.Discard, stdout)
			}
			break
		}
	}
	return parser, nil
}

// readLine reads up to the next newline and returns the line without it, or tooLong and no line when it is longer than
// limit, having read past it all the same so the next call starts on the following line.
func readLine(r *bufio.Reader, limit int) (line []byte, tooLong bool, err error) {
	for {
		chunk, err := r.ReadSlice('\n')
		if !tooLong {
			if len(line)+len(chunk) > limit+1 {
				tooLong, line = true, nil
			} else {
				line = append(line, chunk...)
			}
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return bytes.TrimRight(line, "\r\n"), tooLong, err
	}
}

// newMCPToken is a random token of 32 bytes, hex encoded, that names one run's MCP endpoint.
func newMCPToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// mcpConfig is claude's --mcp-config naming one server, the run's endpoint at Listen. A wildcard listen host is not an
// address to connect to (and a proxy that exempts only loopback names refuses it), so claude gets 127.0.0.1 instead.
func (r *Runner) mcpConfig(token string) (string, error) {
	type server struct {
		Type string `json:"type"`
		URL  string `json:"url"`
	}
	raw, err := json.Marshal(map[string]map[string]server{"mcpServers": {
		MCPServerName: {Type: "http", URL: r.mcpURL(token)},
	}})
	return string(raw), err
}

// mcpURL is the URL of the run's MCP endpoint named by token, at Listen as a local client dials it.
func (r *Runner) mcpURL(token string) string {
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

func claudeArgs(prompt string, factory definition.Factory, station definition.Station, mcpConfig string) []string {
	tools := append([]string{}, alwaysAllowed...)
	tools = append(tools, builtinTools(station)...)
	for _, t := range offeredAt(station) {
		tools = append(tools, mcpToolPrefix+t.name)
	}
	args := []string{
		"-p", prompt, "--output-format", "stream-json", "--verbose", "--allowedTools", strings.Join(tools, ","),
		"--mcp-config", mcpConfig, "--strict-mcp-config",
	}
	if model := modelOf(factory, station); model != "" {
		args = append(args, "--model", model)
	}
	return args
}

// modelOf is the model station's agent runs on: the station's own, else its factory's, "" for the CLI's default.
func modelOf(factory definition.Factory, station definition.Station) string {
	if station.Model != "" {
		return station.Model
	}
	return factory.Model
}

func (r *Runner) station(w workitem.WorkItem) (definition.Factory, definition.Station, bool) {
	return r.findStation(w.Factory, w.Station)
}

// moveTicket sets w's ticket in progress, moved from its station to station to; at End it also hands on the trigger
// that admitted w at its start station, to be taken off the ticket. The ticket is closed only by closeOutOnEnd.
func (r *Runner) moveTicket(ctx context.Context, w workitem.WorkItem, to string) {
	change := ticket.StateChange{State: ticket.InProgress, Factory: w.Factory, From: w.Station, To: to}
	if to == End && w.StartStation != "" {
		if _, st, found := r.findStation(w.Factory, w.StartStation); found {
			change.Trigger = st.StartsOn.Label
		}
	}
	workitem.SetTicketState(ctx, r.Tickets, r.Logger, w, change)
}

func (r *Runner) findStation(factory, station string) (definition.Factory, definition.Station, bool) {
	for _, f := range r.Definition.Current().Factories {
		if f.Key != factory {
			continue
		}
		for _, st := range f.Stations {
			if st.Name == station {
				return f, st, true
			}
		}
	}
	return definition.Factory{}, definition.Station{}, false
}

// GitHub treats owner/repo case-insensitively.
func (r *Runner) repo(github string) (config.Repo, bool) {
	for _, repo := range r.Repos {
		if strings.EqualFold(repo.GitHub, github) {
			return repo, true
		}
	}
	return config.Repo{}, false
}

// serves answers the repo (owner/repo) of a ticket key such as owner/repo#12, and whether the config holds it.
func (r *Runner) serves(key string) (string, bool) {
	repo := key[:max(strings.LastIndexByte(key, '#'), 0)]
	_, ok := r.repo(repo)
	return repo, ok && repo != ""
}

// hasBranch reports whether branch exists in clone; its error means git could not tell.
func hasBranch(ctx context.Context, clone, branch string) (bool, error) {
	out, err := git(ctx, clone, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
	if err == nil {
		return true, nil
	}
	var exitErr *exec.ExitError
	if ctx.Err() == nil && errors.As(err, &exitErr) && exitErr.ExitCode() == 1 && strings.TrimSpace(out) == "" {
		return false, nil
	}
	return false, err
}

// addition is a git worktree add of branch at worktree in clone, with what was there before it.
type addition struct {
	clone, branch, worktree string
	// Unknown counts as existing, so an undo never deletes what may not be the add's own.
	branchExisted, worktreeExisted bool
}

// clearLeftoverFolder removes the folder at worktree when git in clone doesn't know it as a worktree, such as one a
// leftover process recreated, since git worktree add refuses a non-empty path. A registered worktree, and anything
// at the path that is not a folder, is kept.
func (r *Runner) clearLeftoverFolder(ctx context.Context, clone, worktree string, log *slog.Logger) error {
	info, err := os.Lstat(worktree)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("stat worktree path: %w", err)
	}
	if !info.IsDir() {
		return nil
	}
	out, err := git(ctx, clone, "worktree", "list", "--porcelain")
	if err != nil {
		return fmt.Errorf("list worktrees: %s", firstLine(out, err))
	}
	want := resolvedPath(worktree)
	for line := range strings.Lines(out) {
		path, ok := strings.CutPrefix(strings.TrimRight(line, "\n"), "worktree ")
		if ok && resolvedPath(path) == want {
			return nil
		}
	}
	if err := os.RemoveAll(worktree); err != nil {
		return fmt.Errorf("remove leftover folder %s: %w", worktree, err)
	}
	log.Warn("removed a leftover folder at the worktree path", "path", worktree)
	return nil
}

// resolvedPath is path with its symbolic links resolved, or path itself when that fails.
func resolvedPath(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return filepath.Clean(path)
}

// occupied reports whether dir holds anything, or may: git worktree add checks out into an empty or missing dir only.
func occupied(dir string) bool {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return false
	}
	return err != nil || len(entries) > 0
}

// undoAdd removes the worktree folder and the branch a git worktree add made, unless they existed before it, and
// prunes the worktree's record. Each step runs within WorktreeRemoveLimit, even after ctx is done.
func (r *Runner) undoAdd(ctx context.Context, a addition, log *slog.Logger) {
	if _, err := os.Stat(a.worktree); err == nil && !a.worktreeExisted {
		r.gitRemoveWorktree(ctx, a.clone, a.worktree, log)
	}
	if out, err := r.boundedGit(ctx, a.clone, "worktree", "prune"); err != nil {
		log.Error("prune worktrees", "err", err, "output", out)
	}
	if a.branchExisted {
		return
	}
	checkCtx, cancel := r.removeLimitContext(ctx)
	exists, err := hasBranch(checkCtx, a.clone, a.branch)
	cancel()
	if err != nil || !exists {
		return
	}
	if out, err := r.boundedGit(ctx, a.clone, "branch", "-D", a.branch); err != nil {
		log.Error("delete branch", "branch", a.branch, "err", err, "output", out)
	}
}

// boundedGit runs git in dir within WorktreeRemoveLimit, even after ctx is done.
func (r *Runner) boundedGit(ctx context.Context, dir string, args ...string) (string, error) {
	ctx, cancel := r.removeLimitContext(ctx)
	defer cancel()
	return git(ctx, dir, args...)
}

// removeLimitContext is ctx without its cancel, ended after WorktreeRemoveLimit.
func (r *Runner) removeLimitContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), r.worktreeRemoveLimit())
}

func (r *Runner) worktreeRemoveLimit() time.Duration {
	if r.WorktreeRemoveLimit <= 0 {
		return DefaultWorktreeRemoveLimit
	}
	return r.WorktreeRemoveLimit
}

// cloneLocks holds a one-slot chan struct{} per clone path, serialising the git calls of addWorktree in that clone.
var cloneLocks sync.Map

// errCloneBusy is addWorktree's answer when its context ended while another run held the clone: nothing was added.
var errCloneBusy = errors.New("waited for another run's git calls in the clone")

// lockClone waits for clone's slot in cloneLocks and returns its release, or errCloneBusy when ctx ends first.
func lockClone(ctx context.Context, clone string) (func(), error) {
	held, _ := cloneLocks.LoadOrStore(clone, make(chan struct{}, 1))
	lock, ok := held.(chan struct{})
	if !ok {
		panic(fmt.Sprintf("cloneLocks holds %T for %s, want chan struct{}", held, clone))
	}
	select {
	case lock <- struct{}{}:
		return func() { <-lock }, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("%w: %w", errCloneBusy, context.Cause(ctx))
	}
}

// addWorktree checks branch out at worktree. When an earlier run of the work item made the branch, it keeps its
// commits so a retry goes on from them; else the branch is made new from origin's default branch, fetched first, and
// git refuses a branch of that name that is already there, as it is not this work item's.
func addWorktree(ctx context.Context, clone, branch, worktree string, branchMade bool) (string, error) {
	// Two first visits fetching and adding in one clone at once fail on git's ref locks.
	unlock, err := lockClone(ctx, clone)
	if err != nil {
		return "", err
	}
	defer unlock()
	if branchMade {
		if _, err := git(ctx, clone, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch); err == nil {
			return git(ctx, clone, "worktree", "add", worktree, branch)
		}
	}
	if out, err := git(ctx, clone, "fetch", "--quiet", "origin"); err != nil {
		return out, err
	}
	base, err := defaultBranch(ctx, clone)
	if err != nil {
		return "", err
	}
	return git(ctx, clone, "worktree", "add", "-b", branch, worktree, "origin/"+base)
}

// branchOf is the branch the work item w's run works on: the one an earlier run made, kept after a title edit, or
// else a new name from w's title.
func branchOf(ctx context.Context, clone string, w workitem.WorkItem, branchMade bool) (string, error) {
	if branchMade {
		found, err := findBranch(ctx, clone, w.Ref())
		if err != nil {
			return "", err
		}
		if found != "" {
			return found, nil
		}
	}
	return branchFor(w.Ref(), w.Title), nil
}

// git runs git in dir in its own process group, killed whole when ctx ends, so a hanging hook and its children go too.
func git(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...) //nolint:gosec // git with arguments the program builds, no shell
	killGroupOnCancel(cmd)
	cmd.WaitDelay = drainDelay
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return string(out), nil
}

func firstLine(output string, err error) string {
	line, _, _ := strings.Cut(strings.TrimSpace(output), "\n")
	if line = strings.TrimSpace(line); line != "" {
		return line
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.String()
	}
	return err.Error()
}

func (r *Runner) now() time.Time {
	if r.Now == nil {
		return time.Now()
	}
	return r.Now()
}

// issueBlock is the part of the first prompt about w's ticket; a scheduled item has none, so an <issue> block holds
// only its title.
func issueBlock(w workitem.WorkItem) string {
	if w.Ticket == nil {
		return "<issue>\n" + w.Title + "\n</issue>\n\n"
	}
	block := "# " + w.Title + "\n\n"
	if w.Body != "" {
		block += w.Body + "\n\n"
	}
	return block
}
