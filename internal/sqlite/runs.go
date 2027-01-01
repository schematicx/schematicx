package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
)

// ErrNotFound is returned when no row matches.
var ErrNotFound = errors.New("not found")

// ListWaitingWorkItems returns the work items that have never had a run or whose latest run is queued, oldest
// admission first.
func (s *Store) ListWaitingWorkItems(ctx context.Context) ([]factory.WorkItem, error) {
	rows, err := New(s.reader).ListWaitingWorkItems(ctx)
	if err != nil {
		return nil, fmt.Errorf("list waiting work items: %w", err)
	}
	items := make([]factory.WorkItem, 0, len(rows))
	for _, row := range rows {
		w, err := toWorkItem(row.WorkItem, row.Ticket)
		if err != nil {
			return nil, fmt.Errorf("list waiting work items: %w", err)
		}
		items = append(items, w)
	}
	return items, nil
}

// QueueRun adds a queued run, at at, to the work item letter-number when its latest run has status after, bumps the
// work item's seq and returns it. The queued run is the same agent as the latest run: its station and number. It
// answers factory.ErrStatusDiffers when the latest run has another status or there is none, and ErrNotFound for an
// unknown work item.
func (s *Store) QueueRun(ctx context.Context, letter string, number int, after factory.Status, at time.Time) (int64,
	error,
) {
	ref := factory.Ref(letter, number)
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("queue run of %s: %w", ref, err)
	}
	seq, err := queueRun(ctx, New(tx), letter, number, after, 0, at)
	if err != nil {
		return 0, errors.Join(fmt.Errorf("queue run of %s: %w", ref, err), tx.Rollback())
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("queue run of %s: commit: %w", ref, err)
	}
	return seq, nil
}

// queueRun queues a run after the latest main-line run when that run has status after and, unless latestID is 0, is
// the run latestID.
func queueRun(ctx context.Context, q *Queries, letter string, number int, after factory.Status, latestID int64,
	at time.Time,
) (int64, error) {
	workItemID, err := q.WorkItemIDByRef(ctx, WorkItemIDByRefParams{
		Letter: factory.NormalLetter(letter), Number: int64(number),
	})
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	latest, err := q.LatestRunOfWorkItem(ctx, workItemID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, factory.ErrStatusDiffers
	}
	if err != nil {
		return 0, fmt.Errorf("latest run: %w", err)
	}
	if factory.Status(latest.Status) != after || (latestID != 0 && latest.ID != latestID) {
		return 0, factory.ErrStatusDiffers
	}
	runID, seq, err := queueAgent(ctx, q, workItemID, latest.Station, latest.AgentNumber, at)
	if err != nil {
		return 0, err
	}
	// A codex retry resumes the failed run's thread; claude's retry starts a new session, so it carries none.
	if latest.Provider == "codex" && latest.SessionID != "" {
		if err := q.CarryRunSession(ctx, CarryRunSessionParams{SessionID: latest.SessionID, ID: runID}); err != nil {
			return 0, fmt.Errorf("carry session: %w", err)
		}
	}
	return seq, nil
}

// queueAgent adds a queued run of agent number at station to the work item and bumps its seq, and returns the run's
// id and the seq.
func queueAgent(ctx context.Context, q *Queries, workItemID int64, station string, number int64, at time.Time) (
	runID, seq int64, err error,
) {
	runID, err = q.InsertQueuedRun(ctx, InsertQueuedRunParams{
		WorkItemID: workItemID, StartedAt: formatTime(at), Station: station, AgentNumber: number,
	})
	if err != nil {
		return 0, 0, err
	}
	seq, err = q.BumpWorkItemSeqForRun(ctx, runID)
	if err != nil {
		return 0, 0, fmt.Errorf("bump seq: %w", err)
	}
	return runID, seq, nil
}

// StartRun moves the queued run of the work item letter-number to running, or stores a new running run when it has
// none, started at at with first and then more as its first entries, and returns the run's id and the work item's seq
// after the last entry. Each entry bumps the seq by one; starting the run itself does not, as the item was already
// shown running. A work item that has ended answers factory.ErrWorkItemEnded and gets no run.
func (s *Store) StartRun(ctx context.Context, letter string, number int, at time.Time, first factory.Entry,
	more ...factory.Entry,
) (runID, seq int64, err error) {
	ref := factory.Ref(letter, number)
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, fmt.Errorf("start run of %s: %w", ref, err)
	}
	q := New(tx)
	workItemID, err := q.WorkItemIDByRef(ctx, WorkItemIDByRefParams{
		Letter: factory.NormalLetter(letter), Number: int64(number),
	})
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		return 0, 0, errors.Join(fmt.Errorf("start run of %s: %w", ref, err), tx.Rollback())
	}
	ended, err := q.WorkItemEnded(ctx, workItemID)
	if err == nil && ended != 0 {
		err = factory.ErrWorkItemEnded
	}
	if err != nil {
		return 0, 0, errors.Join(fmt.Errorf("start run of %s: %w", ref, err), tx.Rollback())
	}
	runID, err = q.StartQueuedRun(ctx, StartQueuedRunParams{StartedAt: formatTime(at), WorkItemID: workItemID})
	if errors.Is(err, sql.ErrNoRows) {
		runID, err = q.InsertRun(ctx, InsertRunParams{WorkItemID: workItemID, StartedAt: formatTime(at)})
	}
	if err != nil {
		return 0, 0, errors.Join(fmt.Errorf("start run of %s: %w", ref, err), tx.Rollback())
	}
	for _, e := range append([]factory.Entry{first}, more...) {
		seq, err = addEntry(ctx, q, runID, e)
		if err != nil {
			return 0, 0, errors.Join(fmt.Errorf("start run of %s: %w", ref, err), tx.Rollback())
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, fmt.Errorf("start run of %s: commit: %w", ref, err)
	}
	return runID, seq, nil
}

// EarlierAgents returns the agents of the work item letter-number other than the one its latest run belongs to, in
// the order they first started, each with its latest run. A work item without a run has none; an unknown one answers
// ErrNotFound.
func (s *Store) EarlierAgents(ctx context.Context, letter string, number int) ([]factory.Agent, error) {
	ref := factory.Ref(letter, number)
	tx, err := s.reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("list earlier agents of %s: %w", ref, err)
	}
	defer func() { _ = tx.Rollback() }()
	q := New(tx)
	workItemID, err := q.WorkItemIDByRef(ctx, WorkItemIDByRefParams{
		Letter: factory.NormalLetter(letter), Number: int64(number),
	})
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("list earlier agents of %s: %w", ref, err)
	}
	rows, err := q.ListEarlierAgents(ctx, workItemID)
	if err != nil {
		return nil, fmt.Errorf("list earlier agents of %s: %w", ref, err)
	}
	agents := make([]factory.Agent, 0, len(rows))
	for _, row := range rows {
		a := factory.Agent{
			RunID: row.ID, Station: row.Station, Number: int(row.AgentNumber), Status: factory.Status(row.Status), Provider: row.Provider,
			Finish: factory.Finish{
				Summary: row.FinishSummary, Short: row.FinishShort, Outcome: row.FinishOutcome, Next: row.FinishNext,
			},
		}
		if row.EndedAt.Valid {
			a.EndedAt, err = time.Parse(time.RFC3339, row.EndedAt.String)
			if err != nil {
				return nil, fmt.Errorf("list earlier agents of %s: ended_at %q: %w", ref, row.EndedAt.String, err)
			}
		}
		agents = append(agents, a)
	}
	return agents, nil
}

// AddRunEntry appends e to run runID and bumps its work item's seq, in one transaction, and returns the new seq. An
// answer is set on its call instead; one whose call is not found changes nothing and gives seq 0.
func (s *Store) AddRunEntry(ctx context.Context, runID int64, e factory.Entry) (int64, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("add %s entry to run %d: %w", e.Kind, runID, err)
	}
	var seq int64
	if e.Kind == factory.KindAnswer {
		_, seq, err = answerCall(ctx, New(tx), runID, e)
	} else {
		seq, err = addEntry(ctx, New(tx), runID, e)
	}
	if err != nil {
		return 0, errors.Join(fmt.Errorf("add %s entry to run %d: %w", e.Kind, runID, err), tx.Rollback())
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("add %s entry to run %d: commit: %w", e.Kind, runID, err)
	}
	return seq, nil
}

func addEntry(ctx context.Context, q *Queries, runID int64, e factory.Entry) (int64, error) {
	seq, err := q.BumpWorkItemSeqForRun(ctx, runID)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("bump seq: %w", err)
	}
	err = q.InsertRunEntry(ctx, InsertRunEntryParams{
		RunID: runID, Seq: seq, Kind: e.Kind, Data: string(e.Data), CreatedAt: formatTime(e.At),
	})
	if err != nil {
		return 0, err
	}
	return seq, nil
}

// EndRun moves the running run runID to status (done or failed) at at, with reason when it failed, bumps its work
// item's seq and returns the new seq. A run already ended is left as it is and answers ErrNotFound.
func (s *Store) EndRun(ctx context.Context, runID int64, status factory.Status, reason string, at time.Time) (int64,
	error,
) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("end run %d: %w", runID, err)
	}
	seq, err := finishRun(ctx, New(tx), runID, status, reason, factory.Finish{}, at)
	if err != nil {
		return 0, errors.Join(fmt.Errorf("end run %d: %w", runID, err), tx.Rollback())
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("end run %d: commit: %w", runID, err)
	}
	return seq, nil
}

// EndRunWithEntry appends the run's last entry and ends it as EndRun does, with finish as what the agent handed in
// (zero for a failed run), in one transaction, so a reader never sees the entry without the end or the end without
// the entry. It returns the seq of the entry and of the end.
func (s *Store) EndRunWithEntry(ctx context.Context, runID int64, last factory.Entry, status factory.Status, reason string,
	finish factory.Finish, at time.Time,
) (entrySeq, endSeq int64, err error) {
	return s.EndRunWithHistory(ctx, runID, last, status, reason, finish, at, nil)
}

// EndRunWithHistory ends the run as EndRunWithEntry does and, in the same transaction, adds history, when not nil, to
// its work item's history.
func (s *Store) EndRunWithHistory(ctx context.Context, runID int64, last factory.Entry, status factory.Status, reason string,
	finish factory.Finish, at time.Time, history *factory.HistoryEntry,
) (entrySeq, endSeq int64, err error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, fmt.Errorf("end run %d: %w", runID, err)
	}
	q := New(tx)
	entrySeq, err = addEntry(ctx, q, runID, last)
	if err != nil {
		return 0, 0, errors.Join(fmt.Errorf("end run %d: add %s entry: %w", runID, last.Kind, err), tx.Rollback())
	}
	endSeq, err = finishRun(ctx, q, runID, status, reason, finish, at)
	if err == nil {
		err = addRunHistory(ctx, q, runID, history)
	}
	if err != nil {
		return 0, 0, errors.Join(fmt.Errorf("end run %d: %w", runID, err), tx.Rollback())
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, fmt.Errorf("end run %d: commit: %w", runID, err)
	}
	return entrySeq, endSeq, nil
}

// ParkRun moves the running run runID to waiting with text as its question and appends the question entry, in one
// transaction, and returns the seq of the entry and of the status change. The run keeps no ended_at, as it goes on
// once the person replies. A run that is not running answers ErrNotFound and nothing changes.
func (s *Store) ParkRun(ctx context.Context, runID int64, question factory.Entry, text string) (entrySeq, waitSeq int64,
	err error,
) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, fmt.Errorf("park run %d: %w", runID, err)
	}
	entrySeq, waitSeq, err = parkRunWithEntry(ctx, New(tx), runID, question, text)
	if err != nil {
		return 0, 0, errors.Join(fmt.Errorf("park run %d: %w", runID, err), tx.Rollback())
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, fmt.Errorf("park run %d: commit: %w", runID, err)
	}
	return entrySeq, waitSeq, nil
}

func parkRunWithEntry(ctx context.Context, q *Queries, runID int64, question factory.Entry, text string) (entrySeq, waitSeq int64,
	err error,
) {
	n, err := q.ParkRun(ctx, ParkRunParams{Question: text, ID: runID})
	if err == nil && n == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return 0, 0, err
	}
	entrySeq, err = addEntry(ctx, q, runID, question)
	if err != nil {
		return 0, 0, fmt.Errorf("add %s entry: %w", question.Kind, err)
	}
	waitSeq, err = q.BumpWorkItemSeqForRun(ctx, runID)
	if err != nil {
		return 0, 0, fmt.Errorf("bump seq: %w", err)
	}
	return entrySeq, waitSeq, nil
}

// ReplyToRun stores text as the reply to the latest run of agent agentNumber at station of the work item letter-number,
// pending for the engine, and appends the reply entry, in one transaction, returning the entry's seq and whether the
// agent is a spawned one. A run that is not waiting, or whose reply is already pending, answers factory.ErrStatusDiffers;
// an unknown work item or agent answers ErrNotFound. history, when not nil, is added to the work item's history in the
// same transaction.
func (s *Store) ReplyToRun(ctx context.Context, letter string, number int, station string, agentNumber int,
	reply factory.Entry, text string, history *factory.HistoryEntry,
) (seq int64, spawned bool, err error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err == nil {
		q := New(tx)
		seq, spawned, err = replyToAgent(ctx, q, letter, number, station, agentNumber, reply, text)
		if err == nil {
			err = addHistory(ctx, q, letter, number, history)
		}
		if err != nil {
			err = errors.Join(err, tx.Rollback())
		} else if err = tx.Commit(); err == nil {
			return seq, spawned, nil
		}
	}
	return 0, false, fmt.Errorf("reply to agent %s %d of %s: %w", station, agentNumber, factory.Ref(letter, number), err)
}

func replyToAgent(ctx context.Context, q *Queries, letter string, number int, station string, agentNumber int,
	reply factory.Entry, text string,
) (int64, bool, error) {
	workItemID, err := q.WorkItemIDByRef(ctx, WorkItemIDByRefParams{
		Letter: factory.NormalLetter(letter), Number: int64(number),
	})
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, ErrNotFound
	}
	if err != nil {
		return 0, false, err
	}
	latest, err := q.LatestRunOfAgent(ctx, LatestRunOfAgentParams{
		WorkItemID: workItemID, Station: station, AgentNumber: int64(agentNumber),
	})
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, ErrNotFound
	}
	if err != nil {
		return 0, false, fmt.Errorf("latest run: %w", err)
	}
	n, err := q.ReplyToRun(ctx, ReplyToRunParams{
		Reply: text, RepliedAt: sql.NullString{String: formatTime(reply.At), Valid: true}, ID: latest.ID,
	})
	if err != nil {
		return 0, false, err
	}
	if n == 0 {
		return 0, false, factory.ErrStatusDiffers
	}
	seq, err := addEntry(ctx, q, latest.ID, reply)
	return seq, latest.ParentRunID.Valid, err
}

// ListRepliedRuns returns the waiting runs whose reply is pending, with their work items and, for a spawned run, its
// spawn, oldest reply first.
func (s *Store) ListRepliedRuns(ctx context.Context) ([]factory.RepliedRun, error) {
	rows, err := New(s.reader).ListRepliedRuns(ctx)
	if err != nil {
		return nil, fmt.Errorf("list replied runs: %w", err)
	}
	runs := make([]factory.RepliedRun, 0, len(rows))
	for _, row := range rows {
		w, err := toWorkItem(row.WorkItem, row.Ticket)
		if err != nil {
			return nil, fmt.Errorf("list replied runs: %w", err)
		}
		runs = append(runs, factory.RepliedRun{
			ID: row.RunID, Item: w, Session: row.SessionID, Reply: row.Reply,
			Usage: factory.Usage{
				InputTokens: row.InputTokens, OutputTokens: row.OutputTokens, CacheReadTokens: row.CacheReadTokens,
				CacheCreationTokens: row.CacheCreationTokens,
			},
			Spawn: spawnColumns{
				runID: row.RunID, station: row.RunStation, number: row.AgentNumber, parentRunID: row.ParentRunID,
				parentStation: row.ParentStation, parentNumber: row.ParentNumber, title: row.SpawnTitle,
				message: row.SpawnMessage, depth: row.Depth,
			}.spawn(w),
		})
	}
	return runs, nil
}

// ResumeRun moves the waiting run runID whose reply is pending back to running, clearing the pending reply and its
// MCP token so the token of its earlier turn is refused, bumps its work item's seq and returns it. A run that is not
// waiting with a pending reply answers ErrNotFound and nothing changes.
func (s *Store) ResumeRun(ctx context.Context, runID int64) (int64, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("resume run %d: %w", runID, err)
	}
	q := New(tx)
	n, err := q.ResumeRun(ctx, runID)
	if err == nil && n == 0 {
		err = ErrNotFound
	}
	var seq int64
	if err == nil {
		seq, err = q.BumpWorkItemSeqForRun(ctx, runID)
	}
	if err != nil {
		return 0, errors.Join(fmt.Errorf("resume run %d: %w", runID, err), tx.Rollback())
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("resume run %d: commit: %w", runID, err)
	}
	return seq, nil
}

// SetRunSession stores session as claude's session of run runID unless the run has one already, which it keeps.
func (s *Store) SetRunSession(ctx context.Context, runID int64, session string) error {
	if err := New(s.writer).SetRunSession(ctx, SetRunSessionParams{SessionID: session, ID: runID}); err != nil {
		return fmt.Errorf("set session of run %d: %w", runID, err)
	}
	return nil
}

// FinishRunAndMove appends the run's done entry, then the skipped entries of to at the seqs following it, and ends
// the run done with finish, in one transaction, and unless to.Station is factory.End moves its work item to to.Station
// with a queued run there, numbered one above the highest number of the work item's earlier runs at that station.
// When to.Station is a wait station, which to.Wait describes, it holds the work item there as moveWorkItem does
// instead. At factory.End nothing is queued and the work item stays at its last station. It returns the seq of the done
// entry, the seq after the whole change and the move, nil at factory.End. A run already ended answers ErrNotFound and
// nothing changes.
func (s *Store) FinishRunAndMove(ctx context.Context, runID int64, last factory.Entry, finish factory.Finish, to factory.Arrival,
	at time.Time,
) (entrySeq, endSeq int64, moved *factory.Move, err error) {
	if to.Station == "" {
		return 0, 0, nil, fmt.Errorf("finish run %d: no station to move to", runID)
	}
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, nil, fmt.Errorf("finish run %d: %w", runID, err)
	}
	q := New(tx)
	entrySeq, err = addEntry(ctx, q, runID, last)
	if err != nil {
		return 0, 0, nil, errors.Join(fmt.Errorf("finish run %d: add %s entry: %w", runID, last.Kind, err),
			tx.Rollback())
	}
	for _, skipped := range to.Skipped {
		if _, err := addEntry(ctx, q, runID, skipped); err != nil {
			return 0, 0, nil, errors.Join(fmt.Errorf("finish run %d: add %s entry: %w", runID, skipped.Kind, err),
				tx.Rollback())
		}
	}
	endSeq, err = finishRun(ctx, q, runID, factory.RunDone, "", finish, at)
	if err != nil {
		return 0, 0, nil, errors.Join(fmt.Errorf("finish run %d: %w", runID, err), tx.Rollback())
	}
	if to.Station == factory.End {
		if err := endWorkItem(ctx, q, runID); err != nil {
			return 0, 0, nil, errors.Join(fmt.Errorf("finish run %d: end work item: %w", runID, err), tx.Rollback())
		}
	} else {
		moved, endSeq, err = moveWorkItem(ctx, q, runID, to.Station, to.Wait, at)
		if err != nil {
			return 0, 0, nil, errors.Join(fmt.Errorf("finish run %d: move to %s: %w", runID, to.Station, err),
				tx.Rollback())
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, nil, fmt.Errorf("finish run %d: commit: %w", runID, err)
	}
	return entrySeq, endSeq, moved, nil
}

// moveWorkItem sets run runID's work item at station with a queued run of its next agent number there, and returns
// the move and the work item's seq after it. At a wait station it queues nothing and holds the work item there by run
// runID until wait.WaitFor happens, with wait.Next as its exit; the move, numbered 0, then takes the seq before the one
// returned, which is the hold's. It keeps the move of a Jira ticket to station's status with it.
func moveWorkItem(ctx context.Context, q *Queries, runID int64, station string, wait factory.WaitStation, at time.Time) (
	*factory.Move, int64, error,
) {
	if err := keepJiraArrival(ctx, q, runID, station, at); err != nil {
		return nil, 0, err
	}
	if wait.WaitFor != "" {
		return moveToWaitStation(ctx, q, runID, station, wait, at)
	}
	workItemID, err := q.WorkItemIDOfRun(ctx, runID)
	if err != nil {
		return nil, 0, fmt.Errorf("work item: %w", err)
	}
	number, err := q.NextAgentNumber(ctx, NextAgentNumberParams{WorkItemID: workItemID, Station: station})
	if err != nil {
		return nil, 0, fmt.Errorf("agent number: %w", err)
	}
	if _, err := q.SetWorkItemStationForRun(ctx, SetWorkItemStationForRunParams{Station: station, ID: runID}); err != nil {
		return nil, 0, fmt.Errorf("set station: %w", err)
	}
	_, seq, err := queueAgent(ctx, q, workItemID, station, number, at)
	if err != nil {
		return nil, 0, err
	}
	return &factory.Move{Station: station, Number: int(number)}, seq, nil
}

func finishRun(ctx context.Context, q *Queries, runID int64, status factory.Status, reason string, finish factory.Finish,
	at time.Time,
) (int64, error) {
	n, err := q.EndRun(ctx, EndRunParams{
		Status: string(status), FailureReason: reason, EndedAt: sql.NullString{String: formatTime(at), Valid: true},
		FinishSummary: finish.Summary, FinishShort: finish.Short, FinishOutcome: finish.Outcome,
		FinishNext: finish.Next, ReviewedHead: finish.ReviewedHead, ID: runID,
	})
	if err == nil && n == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	seq, err := q.BumpWorkItemSeqForRun(ctx, runID)
	if err != nil {
		return 0, fmt.Errorf("bump seq: %w", err)
	}
	return seq, nil
}

// BranchMade reports whether an earlier run of run runID's work item made its branch; an unknown run answers
// ErrNotFound.
func (s *Store) BranchMade(ctx context.Context, runID int64) (bool, error) {
	made, err := New(s.reader).WorkItemBranchMadeForRun(ctx, runID)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		return false, fmt.Errorf("read branch of run %d: %w", runID, err)
	}
	return made != 0, nil
}

// MarkBranchMade records that run runID made its work item's branch; an unknown run answers ErrNotFound.
func (s *Store) MarkBranchMade(ctx context.Context, runID int64) error {
	n, err := New(s.writer).MarkWorkItemBranchMadeForRun(ctx, runID)
	if err == nil && n == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("mark branch of run %d: %w", runID, err)
	}
	return nil
}

// SetPullRequest records the PR number at url as run runID's work item's pull request; an unknown run answers
// ErrNotFound. A Jira ticket's work item also keeps it among all its PRs, for PullRequestsMissingTicketWrites.
func (s *Store) SetPullRequest(ctx context.Context, runID int64, number int, url string) error {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("set PR of run %d: %w", runID, err)
	}
	q := New(tx)
	n, err := q.SetWorkItemPullRequestForRun(ctx, SetWorkItemPullRequestForRunParams{
		PrNumber: sql.NullInt64{Int64: int64(number), Valid: true}, PrUrl: sql.NullString{String: url, Valid: true},
		ID: runID,
	})
	if err == nil && n == 0 {
		err = ErrNotFound
	}
	if err == nil {
		err = q.AddTicketPullRequestForRun(ctx, AddTicketPullRequestForRunParams{
			Number: int64(number), Url: url, RunID: runID, Tracker: factory.JiraTracker,
		})
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("set PR of run %d: %w", runID, err)
	}
	return nil
}

// SetPullRequestDetails records title and the added and deleted lines as run runID's work item's pull request's; a
// nil count keeps the one stored. An unknown run answers ErrNotFound.
func (s *Store) SetPullRequestDetails(ctx context.Context, runID int64, title string, additions, deletions *int) error {
	n, err := New(s.writer).SetWorkItemPullRequestDetailsForRun(ctx, SetWorkItemPullRequestDetailsForRunParams{
		Title: sql.NullString{String: title, Valid: true}, Additions: nullInt64(additions),
		Deletions: nullInt64(deletions), RunID: runID,
	})
	if err == nil && n == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("set PR details of run %d: %w", runID, err)
	}
	return nil
}

// SetPullRequestReviews records reviews as run runID's work item's pull request's reviewers as GitHub last gave them,
// replacing the ones stored, and reports whether it did. Reviewers recorded as final, those at the merge,
// stay, and so do an ended work item's, also when these are final: such calls store nothing and answer false. An
// unknown run answers ErrNotFound.
func (s *Store) SetPullRequestReviews(ctx context.Context, runID int64, reviews []factory.PullRequestReview, final bool) (
	bool, error,
) {
	text, err := marshalPullRequestReviews(reviews)
	var n, finalFlag int64
	if final {
		finalFlag = 1
	}
	if err == nil {
		n, err = New(s.writer).SetWorkItemPullRequestReviewsForRun(ctx, SetWorkItemPullRequestReviewsForRunParams{
			Reviews: sql.NullString{String: text, Valid: true}, Final: finalFlag, RunID: runID,
		})
	}
	return s.reviewsStored(ctx, runID, n, err)
}

// SetMergedPullRequestReviews records reviews as the reviewers of run runID's work item's pull request at the merge
// the factory made, as final, also when the work item has ended since, and reports whether it did. Reviewers already
// final stay, and the call answers false. An unknown run answers ErrNotFound.
func (s *Store) SetMergedPullRequestReviews(ctx context.Context, runID int64, reviews []factory.PullRequestReview) (
	bool, error,
) {
	text, err := marshalPullRequestReviews(reviews)
	var n int64
	if err == nil {
		n, err = New(s.writer).SetWorkItemMergedPullRequestReviewsForRun(ctx,
			SetWorkItemMergedPullRequestReviewsForRunParams{
				Reviews: sql.NullString{String: text, Valid: true}, RunID: runID,
			})
	}
	return s.reviewsStored(ctx, runID, n, err)
}

// reviewsStored answers a reviewers write of run runID that changed n rows or failed with err.
func (s *Store) reviewsStored(ctx context.Context, runID, n int64, err error) (bool, error) {
	if err == nil && n == 0 {
		_, _, err = s.PullRequest(ctx, runID)
	}
	if err != nil {
		return false, fmt.Errorf("set PR reviews of run %d: %w", runID, err)
	}
	return n > 0, nil
}

// PullRequestFollowed reports whether run runID's work item's pull request is still one UnwaitedPullRequests lists:
// not held for GitHub, not ended, its reviewers not final.
func (s *Store) PullRequestFollowed(ctx context.Context, runID int64) (bool, error) {
	followed, err := New(s.reader).WorkItemPullRequestFollowedForRun(ctx, runID)
	if err != nil {
		return false, fmt.Errorf("check PR of run %d is followed: %w", runID, err)
	}
	return followed, nil
}

// WaitHeld reports whether a work item that has not ended is still held by run runID's wait.
func (s *Store) WaitHeld(ctx context.Context, runID int64) (bool, error) {
	held, err := New(s.reader).WaitHeldByRun(ctx, sql.NullInt64{Int64: runID, Valid: true})
	if err != nil {
		return false, fmt.Errorf("check wait of run %d is held: %w", runID, err)
	}
	return held, nil
}

// UnwaitedPullRequests returns the pull request of every work item that has one, has not ended, is not held for GitHub
// and whose reviewers are not yet final, each with its latest run, oldest work item first.
func (s *Store) UnwaitedPullRequests(ctx context.Context) ([]factory.UnwaitedPullRequest, error) {
	rows, err := New(s.reader).ListUnwaitedPullRequests(ctx)
	if err != nil {
		return nil, fmt.Errorf("list unwaited PRs: %w", err)
	}
	prs := make([]factory.UnwaitedPullRequest, 0, len(rows))
	for _, row := range rows {
		prs = append(prs, factory.UnwaitedPullRequest{
			RunID: row.RunID, Letter: row.Letter, Number: int(row.Number), Repo: row.Repo, PR: int(row.PrNumber),
		})
	}
	return prs, nil
}

// PullRequest returns the number and URL of run runID's work item's pull request, 0 and "" when it has none; an
// unknown run answers ErrNotFound.
func (s *Store) PullRequest(ctx context.Context, runID int64) (number int, url string, err error) {
	row, err := New(s.reader).WorkItemPullRequestForRun(ctx, runID)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		return 0, "", fmt.Errorf("read PR of run %d: %w", runID, err)
	}
	return int(row.PrNumber.Int64), row.PrUrl.String, nil
}

// SetRunMCPTokenHash stores hash as the SHA-256 hex of run runID's MCP token; an unknown run answers ErrNotFound.
func (s *Store) SetRunMCPTokenHash(ctx context.Context, runID int64, hash string) error {
	n, err := New(s.writer).SetRunMCPTokenHash(ctx, SetRunMCPTokenHashParams{McpTokenHash: hash, ID: runID})
	if err == nil && n == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("set MCP token of run %d: %w", runID, err)
	}
	return nil
}

// LiveRunByMCPTokenHash returns the running or waiting run whose MCP token has the SHA-256 hex hash, and false when
// no such run has it.
func (s *Store) LiveRunByMCPTokenHash(ctx context.Context, hash string) (factory.StationRun, bool, error) {
	row, err := New(s.reader).LiveRunByMCPTokenHash(ctx, hash)
	if errors.Is(err, sql.ErrNoRows) {
		return factory.StationRun{}, false, nil
	}
	if err != nil {
		return factory.StationRun{}, false, fmt.Errorf("find run by MCP token: %w", err)
	}
	t, err := toTicket(row.Ticket)
	if err != nil {
		return factory.StationRun{}, false, fmt.Errorf("find run by MCP token: run %d: %w", row.ID, err)
	}
	sr := factory.StationRun{
		RunningRun: factory.RunningRun{
			ID: row.ID, Letter: row.Letter, Number: int(row.Number), Repo: row.Repo, ParentRunID: row.ParentRunID,
		},
		Factory:     row.Factory,
		Station:     row.Station,
		RunStation:  row.RunStation,
		AgentNumber: int(row.AgentNumber),
		Depth:       int(row.Depth),
		Waiting:     factory.Status(row.Status) == factory.RunWaiting,
		Issue:       github.IssueNumber(t),
	}
	if t != nil {
		sr.TicketKey = t.Key
	}
	if row.ParentRunID != 0 {
		sr.Spawner = &factory.SpawnedBy{RunID: row.ParentRunID, Station: row.ParentStation, Number: int(row.ParentNumber)}
	}
	return sr, true, nil
}

// SetRunTokens stores the input, output, cache read and cache creation tokens of run runID's result; an unknown run
// answers ErrNotFound.
func (s *Store) SetRunTokens(ctx context.Context, runID int64, usage factory.Usage) error {
	n, err := New(s.writer).SetRunTokens(ctx, SetRunTokensParams{
		InputTokens: usage.InputTokens, OutputTokens: usage.OutputTokens, CacheReadTokens: usage.CacheReadTokens,
		CacheCreationTokens: usage.CacheCreationTokens, ID: runID,
	})
	if err == nil && n == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("set tokens of run %d: %w", runID, err)
	}
	return nil
}

// SetRunStationPrompt stores prompt as the station prompt run runID's agent was given or already held; a nil prompt
// marks it as unknown. An unknown run answers ErrNotFound.
func (s *Store) SetRunStationPrompt(ctx context.Context, runID int64, prompt *string) error {
	stored := sql.NullString{}
	if prompt != nil {
		stored = sql.NullString{String: *prompt, Valid: true}
	}
	n, err := New(s.writer).SetRunStationPrompt(ctx, SetRunStationPromptParams{StationPrompt: stored, ID: runID})
	if err == nil && n == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("set station prompt of run %d: %w", runID, err)
	}
	return nil
}

// SetRunProvider stores the CLI run runID's agent runs on and its model; an unknown run answers ErrNotFound.
func (s *Store) SetRunProvider(ctx context.Context, runID int64, provider, model string) error {
	n, err := New(s.writer).SetRunProvider(ctx, SetRunProviderParams{Provider: provider, Model: model, ID: runID})
	if err == nil && n == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("set provider of run %d: %w", runID, err)
	}
	return nil
}

// SetRunDeadline stores deadline as the end of run runID's time limit; the zero time stores none.
func (s *Store) SetRunDeadline(ctx context.Context, runID int64, deadline time.Time) error {
	text := ""
	if !deadline.IsZero() {
		text = formatLease(deadline)
	}
	n, err := New(s.writer).SetRunDeadline(ctx, SetRunDeadlineParams{Deadline: text, ID: runID})
	if err == nil && n == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("set deadline of run %d: %w", runID, err)
	}
	return nil
}

// SetRunReminded stores that run runID's agent was reminded to call finish.
func (s *Store) SetRunReminded(ctx context.Context, runID int64) error {
	n, err := New(s.writer).SetRunReminded(ctx, runID)
	if err == nil && n == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("set run %d reminded: %w", runID, err)
	}
	return nil
}

// SetRunFallback stores prompt as the prompt of the fresh session run runID falls back to; "" stores none.
func (s *Store) SetRunFallback(ctx context.Context, runID int64, prompt string) error {
	n, err := New(s.writer).SetRunFallback(ctx, SetRunFallbackParams{FallbackPrompt: prompt, ID: runID})
	if err == nil && n == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("set fallback of run %d: %w", runID, err)
	}
	return nil
}

// SetRunGrantBranch stores branch as the branch run runID's gateway grant names.
func (s *Store) SetRunGrantBranch(ctx context.Context, runID int64, branch string) error {
	n, err := New(s.writer).SetRunGrantBranch(ctx, SetRunGrantBranchParams{GrantBranch: branch, ID: runID})
	if err == nil && n == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("set grant branch of run %d: %w", runID, err)
	}
	return nil
}

// UnparkRun moves run runID, waiting for a reply or for its spawns, back to running, so it can be ended as a running run
// is, or answers ErrNotFound when it does not wait.
func (s *Store) UnparkRun(ctx context.Context, runID int64) error {
	n, err := New(s.writer).UnparkRun(ctx, runID)
	if err == nil && n == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("unpark run %d: %w", runID, err)
	}
	return nil
}

// RunResume returns what run runID's turns stored for a restarted engine to go on with them, or ErrNotFound.
func (s *Store) RunResume(ctx context.Context, runID int64) (factory.RunResume, error) {
	row, err := New(s.reader).GetRunResume(ctx, runID)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		return factory.RunResume{}, fmt.Errorf("read what run %d keeps to resume: %w", runID, err)
	}
	resume := factory.RunResume{
		Reminded: row.Reminded != 0, Fallback: row.FallbackPrompt, Branch: row.GrantBranch, MCPTokenHash: row.McpTokenHash,
		Session: row.SessionID,
		Usage: factory.Usage{
			InputTokens: row.InputTokens, OutputTokens: row.OutputTokens, CacheReadTokens: row.CacheReadTokens,
			CacheCreationTokens: row.CacheCreationTokens,
		},
	}
	if row.Deadline != "" {
		if resume.Deadline, err = time.Parse(time.RFC3339, row.Deadline); err != nil {
			return factory.RunResume{}, fmt.Errorf("read the deadline of run %d: %w", runID, err)
		}
	}
	resume.Parked = factory.Status(row.Status) == factory.RunWaiting
	resume.Box = factory.FinishBox{
		Failure: row.FinishFailure, Refusals: int(row.OutcomeRefusals), SignIn: row.SignInServer,
		SignInResume: row.SignInResume,
	}
	if row.FinishSummary != "" {
		resume.Box.Finish = &factory.Finish{
			Summary: row.FinishSummary, Short: row.FinishShort, Outcome: row.FinishOutcome, Next: row.FinishNext,
			ReviewedHead: row.FinishReviewedHead, HoldFor: row.FinishHoldFor,
		}
	}
	if row.FinishArrival != "" {
		var arrival factory.Arrival
		if err := json.Unmarshal([]byte(row.FinishArrival), &arrival); err != nil {
			return factory.RunResume{}, fmt.Errorf("read the finish arrival of run %d: %w", runID, err)
		}
		resume.Box.Arrival = &arrival
	}
	return resume, nil
}

// SetRunFinishBox stores box as what running run runID's agent handed in or ran into, or ErrNotFound when no such run
// is running. Only a box with a finish keeps its arrival.
func (s *Store) SetRunFinishBox(ctx context.Context, runID int64, box factory.FinishBox) error {
	params := SetRunFinishBoxParams{
		FinishFailure: box.Failure, OutcomeRefusals: int64(box.Refusals), SignInServer: box.SignIn,
		SignInResume: box.SignInResume, ID: runID,
	}
	if f := box.Finish; f != nil {
		params.FinishSummary, params.FinishShort, params.FinishOutcome, params.FinishNext = f.Summary, f.Short,
			f.Outcome, f.Next
		params.FinishReviewedHead, params.FinishHoldFor = f.ReviewedHead, f.HoldFor
		if box.Arrival != nil {
			arrival, err := json.Marshal(box.Arrival)
			if err != nil {
				return fmt.Errorf("set finish box of run %d: %w", runID, err)
			}
			params.FinishArrival = string(arrival)
		}
	}
	n, err := New(s.writer).SetRunFinishBox(ctx, params)
	if err == nil && n == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("set finish box of run %d: %w", runID, err)
	}
	return nil
}

// ListRunningRuns returns every running run with its work item's reference and repository, oldest first.
func (s *Store) ListRunningRuns(ctx context.Context) ([]factory.RunningRun, error) {
	rows, err := New(s.reader).ListRunningRuns(ctx)
	if err != nil {
		return nil, fmt.Errorf("list running runs: %w", err)
	}
	runs := make([]factory.RunningRun, 0, len(rows))
	for _, row := range rows {
		runs = append(runs, factory.RunningRun{
			ID: row.ID, Letter: row.Letter, Number: int(row.Number), Repo: row.Repo, ParentRunID: row.ParentRunID,
		})
	}
	return runs, nil
}

// ListWaitingRuns returns every waiting run with its work item's reference and repository, oldest first.
func (s *Store) ListWaitingRuns(ctx context.Context) ([]factory.RunningRun, error) {
	rows, err := New(s.reader).ListWaitingRuns(ctx)
	if err != nil {
		return nil, fmt.Errorf("list waiting runs: %w", err)
	}
	runs := make([]factory.RunningRun, 0, len(rows))
	for _, row := range rows {
		runs = append(runs, factory.RunningRun{
			ID: row.ID, Letter: row.Letter, Number: int(row.Number), Repo: row.Repo, ParentRunID: row.ParentRunID,
		})
	}
	return runs, nil
}

// Runs returns every run of the work item letter-number, oldest first, or ErrNotFound when there is no such item.
func (s *Store) Runs(ctx context.Context, letter string, number int) ([]factory.Run, error) {
	ref := factory.Ref(letter, number)
	tx, err := s.reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("list runs of %s: %w", ref, err)
	}
	defer func() { _ = tx.Rollback() }()
	q := New(tx)
	workItemID, err := q.WorkItemIDByRef(ctx, WorkItemIDByRefParams{
		Letter: factory.NormalLetter(letter), Number: int64(number),
	})
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("list runs of %s: %w", ref, err)
	}
	rows, err := q.ListRunsOfWorkItem(ctx, workItemID)
	if err != nil {
		return nil, fmt.Errorf("list runs of %s: %w", ref, err)
	}
	runs := make([]factory.Run, 0, len(rows))
	for _, row := range rows {
		r, err := toRun(row)
		if err != nil {
			return nil, fmt.Errorf("list runs of %s: %w", ref, err)
		}
		runs = append(runs, r)
	}
	return runs, nil
}

func nullInt64(n *int) sql.NullInt64 {
	if n == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: int64(*n), Valid: true}
}

// RunEntries returns the entries of run runID in the order they were added.
func (s *Store) RunEntries(ctx context.Context, runID int64) ([]factory.Entry, error) {
	return runEntries(ctx, New(s.reader), runID)
}

// WorkItemEntries returns the entries of kind of every run of the work item letter-number, run by run oldest first,
// each run's in the order they were added.
func (s *Store) WorkItemEntries(ctx context.Context, letter string, number int, kind string) ([]factory.Entry, error) {
	ref := factory.Ref(letter, number)
	tx, err := s.reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("%s entries of %s: %w", kind, ref, err)
	}
	defer func() { _ = tx.Rollback() }()
	q := New(tx)
	workItemID, err := q.WorkItemIDByRef(ctx, WorkItemIDByRefParams{
		Letter: factory.NormalLetter(letter), Number: int64(number),
	})
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("%s entries of %s: %w", kind, ref, err)
	}
	rows, err := q.ListWorkItemEntriesOfKind(ctx, ListWorkItemEntriesOfKindParams{WorkItemID: workItemID, Kind: kind})
	if err != nil {
		return nil, fmt.Errorf("%s entries of %s: %w", kind, ref, err)
	}
	return toEntries(rows)
}

func runEntries(ctx context.Context, q *Queries, runID int64) ([]factory.Entry, error) {
	rows, err := q.ListRunEntries(ctx, runID)
	if err != nil {
		return nil, fmt.Errorf("entries of run %d: %w", runID, err)
	}
	return toEntries(rows)
}

// chatEntries returns the entries of run runID in the order they were added, their tools entries without the calls'
// inputs and answers, which SQL leaves out so they are never read into Go.
func chatEntries(ctx context.Context, q *Queries, runID int64) ([]factory.Entry, error) {
	rows, err := q.ListRunChatEntries(ctx, runID)
	if err != nil {
		return nil, fmt.Errorf("chat entries of run %d: %w", runID, err)
	}
	entries := make([]factory.Entry, 0, len(rows))
	for _, row := range rows {
		e, err := toEntry(RunEntry(row))
		if err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	return entries, nil
}

func toEntries(rows []RunEntry) ([]factory.Entry, error) {
	entries := make([]factory.Entry, 0, len(rows))
	for _, er := range rows {
		e, err := toEntry(er)
		if err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	return entries, nil
}

func toEntry(er RunEntry) (factory.Entry, error) {
	at, err := time.Parse(time.RFC3339, er.CreatedAt)
	if err != nil {
		return factory.Entry{}, fmt.Errorf("entry %d created_at %q: %w", er.ID, er.CreatedAt, err)
	}
	return factory.Entry{Seq: er.Seq, Kind: er.Kind, Data: []byte(er.Data), At: at}, nil
}

func toRun(row Run) (factory.Run, error) {
	started, err := time.Parse(time.RFC3339, row.StartedAt)
	if err != nil {
		return factory.Run{}, fmt.Errorf("run %d started_at %q: %w", row.ID, row.StartedAt, err)
	}
	r := factory.Run{
		ID:                  row.ID,
		Station:             row.Station,
		Number:              int(row.AgentNumber),
		Status:              factory.Status(row.Status),
		FailureReason:       row.FailureReason,
		StartedAt:           started,
		InputTokens:         row.InputTokens,
		OutputTokens:        row.OutputTokens,
		CacheReadTokens:     row.CacheReadTokens,
		CacheCreationTokens: row.CacheCreationTokens,
		Provider:            row.Provider,
		Model:               row.Model,
		Finish: factory.Finish{
			Summary: row.FinishSummary, Short: row.FinishShort, Outcome: row.FinishOutcome, Next: row.FinishNext,
			ReviewedHead: row.ReviewedHead,
		},
		SessionID:     row.SessionID,
		Question:      row.Question,
		WaitsOnSpawns: row.WaitsOnSpawns != 0,
		Replied:       row.Status == string(factory.RunWaiting) && row.RepliedAt.Valid,
		SpawnTitle:    row.SpawnTitle,
		Depth:         int(row.Depth),
	}
	// A running run holds its agent's finish too, kept for a restart, which is not yet the run's.
	if r.Status == factory.RunRunning {
		r.Finish = factory.Finish{}
	}
	if row.ParentRunID.Valid {
		r.SpawnedBy = &factory.SpawnedBy{
			RunID: row.ParentRunID.Int64, Station: row.ParentStation, Number: int(row.ParentNumber),
		}
	}
	if row.EndedAt.Valid {
		r.EndedAt, err = time.Parse(time.RFC3339, row.EndedAt.String)
		if err != nil {
			return factory.Run{}, fmt.Errorf("run %d ended_at %q: %w", row.ID, row.EndedAt.String, err)
		}
	}
	return r, nil
}

// endWorkItem marks the work item of run runID as ended, and its ticket, when it has one, as done.
func endWorkItem(ctx context.Context, q *Queries, runID int64) error {
	if err := q.EndWorkItemForRun(ctx, runID); err != nil {
		return err
	}
	if err := q.MarkTicketDoneForRun(ctx, runID); err != nil {
		return fmt.Errorf("mark ticket done: %w", err)
	}
	return nil
}

func formatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}
