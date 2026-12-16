package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/workitem"
)

// ErrNotFound is returned when no row matches.
var ErrNotFound = errors.New("not found")

// ListWaitingWorkItems returns the work items that have never had a run or whose latest run is queued, oldest
// admission first.
func (s *Store) ListWaitingWorkItems(ctx context.Context) ([]workitem.WorkItem, error) {
	rows, err := New(s.reader).ListWaitingWorkItems(ctx)
	if err != nil {
		return nil, fmt.Errorf("list waiting work items: %w", err)
	}
	items := make([]workitem.WorkItem, 0, len(rows))
	for _, row := range rows {
		w, err := toWorkItem(row)
		if err != nil {
			return nil, fmt.Errorf("list waiting work items: %w", err)
		}
		items = append(items, w)
	}
	return items, nil
}

// QueueRun adds a queued run, at at, to the work item letter-number when its latest run has status after, bumps the
// work item's seq and returns it. The queued run is the same agent as the latest run: its station and number. It
// answers run.ErrStatusDiffers when the latest run has another status or there is none, and ErrNotFound for an
// unknown work item.
func (s *Store) QueueRun(ctx context.Context, letter string, number int, after run.Status, at time.Time) (int64,
	error,
) {
	ref := workitem.Ref(letter, number)
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("queue run of %s: %w", ref, err)
	}
	seq, err := queueRun(ctx, New(tx), letter, number, after, at)
	if err != nil {
		return 0, errors.Join(fmt.Errorf("queue run of %s: %w", ref, err), tx.Rollback())
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("queue run of %s: commit: %w", ref, err)
	}
	return seq, nil
}

func queueRun(ctx context.Context, q *Queries, letter string, number int, after run.Status, at time.Time) (int64,
	error,
) {
	workItemID, err := q.WorkItemIDByRef(ctx, WorkItemIDByRefParams{
		Letter: workitem.NormalLetter(letter), Number: int64(number),
	})
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	latest, err := q.LatestRunOfWorkItem(ctx, workItemID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, run.ErrStatusDiffers
	}
	if err != nil {
		return 0, fmt.Errorf("latest run: %w", err)
	}
	if run.Status(latest.Status) != after {
		return 0, run.ErrStatusDiffers
	}
	return queueAgent(ctx, q, workItemID, latest.Station, latest.AgentNumber, at)
}

// queueAgent adds a queued run of agent number at station to the work item and bumps its seq, which it returns.
func queueAgent(ctx context.Context, q *Queries, workItemID int64, station string, number int64, at time.Time) (
	int64, error,
) {
	runID, err := q.InsertQueuedRun(ctx, InsertQueuedRunParams{
		WorkItemID: workItemID, StartedAt: formatTime(at), Station: station, AgentNumber: number,
	})
	if err != nil {
		return 0, err
	}
	seq, err := q.BumpWorkItemSeqForRun(ctx, runID)
	if err != nil {
		return 0, fmt.Errorf("bump seq: %w", err)
	}
	return seq, nil
}

// StartRun moves the queued run of the work item letter-number to running, or stores a new running run when it has
// none, started at at with first and then more as its first entries, and returns the run's id and the work item's seq
// after the last entry. Each entry bumps the seq by one; starting the run itself does not, as the item was already
// shown running.
func (s *Store) StartRun(ctx context.Context, letter string, number int, at time.Time, first run.Entry,
	more ...run.Entry,
) (runID, seq int64, err error) {
	ref := workitem.Ref(letter, number)
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, fmt.Errorf("start run of %s: %w", ref, err)
	}
	q := New(tx)
	workItemID, err := q.WorkItemIDByRef(ctx, WorkItemIDByRefParams{
		Letter: workitem.NormalLetter(letter), Number: int64(number),
	})
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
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
	for _, e := range append([]run.Entry{first}, more...) {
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
func (s *Store) EarlierAgents(ctx context.Context, letter string, number int) ([]run.Agent, error) {
	ref := workitem.Ref(letter, number)
	tx, err := s.reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("list earlier agents of %s: %w", ref, err)
	}
	defer func() { _ = tx.Rollback() }()
	q := New(tx)
	workItemID, err := q.WorkItemIDByRef(ctx, WorkItemIDByRefParams{
		Letter: workitem.NormalLetter(letter), Number: int64(number),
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
	agents := make([]run.Agent, 0, len(rows))
	for _, row := range rows {
		a := run.Agent{
			Station: row.Station, Number: int(row.AgentNumber), Status: run.Status(row.Status),
			Finish: run.Finish{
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

// AddRunEntry appends e to run runID and bumps its work item's seq, in one transaction, and returns the new seq.
func (s *Store) AddRunEntry(ctx context.Context, runID int64, e run.Entry) (int64, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("add %s entry to run %d: %w", e.Kind, runID, err)
	}
	seq, err := addEntry(ctx, New(tx), runID, e)
	if err != nil {
		return 0, errors.Join(fmt.Errorf("add %s entry to run %d: %w", e.Kind, runID, err), tx.Rollback())
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("add %s entry to run %d: commit: %w", e.Kind, runID, err)
	}
	return seq, nil
}

func addEntry(ctx context.Context, q *Queries, runID int64, e run.Entry) (int64, error) {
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
func (s *Store) EndRun(ctx context.Context, runID int64, status run.Status, reason string, at time.Time) (int64,
	error,
) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("end run %d: %w", runID, err)
	}
	seq, err := finishRun(ctx, New(tx), runID, status, reason, run.Finish{}, at)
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
func (s *Store) EndRunWithEntry(ctx context.Context, runID int64, last run.Entry, status run.Status, reason string,
	finish run.Finish, at time.Time,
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
func (s *Store) ParkRun(ctx context.Context, runID int64, question run.Entry, text string) (entrySeq, waitSeq int64,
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

func parkRunWithEntry(ctx context.Context, q *Queries, runID int64, question run.Entry, text string) (entrySeq, waitSeq int64,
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

// ReplyToRun stores text as the reply to the latest run of agent agentNumber at station of the work item
// letter-number, pending for the runner, and appends the reply entry, in one transaction, returning the entry's seq.
// A run that is not waiting, or whose reply is already pending, answers run.ErrStatusDiffers; an unknown work item or
// agent answers ErrNotFound.
func (s *Store) ReplyToRun(ctx context.Context, letter string, number int, station string, agentNumber int,
	reply run.Entry, text string,
) (int64, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err == nil {
		var seq int64
		seq, err = replyToAgent(ctx, New(tx), letter, number, station, agentNumber, reply, text)
		if err != nil {
			err = errors.Join(err, tx.Rollback())
		} else if err = tx.Commit(); err == nil {
			return seq, nil
		}
	}
	return 0, fmt.Errorf("reply to agent %s %d of %s: %w", station, agentNumber, workitem.Ref(letter, number), err)
}

func replyToAgent(ctx context.Context, q *Queries, letter string, number int, station string, agentNumber int,
	reply run.Entry, text string,
) (int64, error) {
	workItemID, err := q.WorkItemIDByRef(ctx, WorkItemIDByRefParams{
		Letter: workitem.NormalLetter(letter), Number: int64(number),
	})
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	latest, err := q.LatestRunOfAgent(ctx, LatestRunOfAgentParams{
		WorkItemID: workItemID, Station: station, AgentNumber: int64(agentNumber),
	})
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("latest run: %w", err)
	}
	n, err := q.ReplyToRun(ctx, ReplyToRunParams{
		Reply: text, RepliedAt: sql.NullString{String: formatTime(reply.At), Valid: true}, ID: latest.ID,
	})
	if err != nil {
		return 0, err
	}
	if n == 0 {
		return 0, run.ErrStatusDiffers
	}
	return addEntry(ctx, q, latest.ID, reply)
}

// ListRepliedRuns returns the waiting runs whose reply is pending, with their work items, oldest reply first.
func (s *Store) ListRepliedRuns(ctx context.Context) ([]run.RepliedRun, error) {
	rows, err := New(s.reader).ListRepliedRuns(ctx)
	if err != nil {
		return nil, fmt.Errorf("list replied runs: %w", err)
	}
	runs := make([]run.RepliedRun, 0, len(rows))
	for _, row := range rows {
		w, err := toWorkItem(row.WorkItem)
		if err != nil {
			return nil, fmt.Errorf("list replied runs: %w", err)
		}
		runs = append(runs, run.RepliedRun{
			ID: row.RunID, Item: w, Session: row.SessionID, Reply: row.Reply,
			Usage: run.Usage{InputTokens: row.InputTokens, OutputTokens: row.OutputTokens},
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

// FinishRunAndMove appends the run's done entry and ends it done with finish, in one transaction, and unless
// finish.Next is run.End moves its work item to finish.Next with a queued run there, numbered one above the highest
// number of the work item's earlier runs at that station. When finish.Next is a wait station, which wait describes, it
// holds the work item there as moveWorkItem does instead. At run.End nothing is queued and the work item stays at its
// last station. It returns the seq of the entry, the seq after the whole change and the move, nil at run.End. A run
// already ended answers ErrNotFound and nothing changes.
func (s *Store) FinishRunAndMove(ctx context.Context, runID int64, last run.Entry, finish run.Finish,
	wait run.WaitStation, at time.Time,
) (entrySeq, endSeq int64, moved *run.Move, err error) {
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
	endSeq, err = finishRun(ctx, q, runID, run.Done, "", finish, at)
	if err != nil {
		return 0, 0, nil, errors.Join(fmt.Errorf("finish run %d: %w", runID, err), tx.Rollback())
	}
	if finish.Next != run.End {
		moved, endSeq, err = moveWorkItem(ctx, q, runID, finish.Next, wait, at)
		if err != nil {
			return 0, 0, nil, errors.Join(fmt.Errorf("finish run %d: move to %s: %w", runID, finish.Next, err),
				tx.Rollback())
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, nil, fmt.Errorf("finish run %d: commit: %w", runID, err)
	}
	return entrySeq, endSeq, moved, nil
}

// FinishRunAndHold appends the run's done entry and ends it done with finish, and holds its work item at its station
// until waitFor happens, keeping finish's exit for SettleWait, in one transaction. Nothing moves and nothing is queued.
// It returns the seq of the entry and the seq after the whole change. A run already ended answers ErrNotFound and
// nothing changes.
func (s *Store) FinishRunAndHold(ctx context.Context, runID int64, last run.Entry, finish run.Finish, waitFor string,
	at time.Time,
) (entrySeq, endSeq int64, err error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err == nil {
		entrySeq, endSeq, err = finishRunAndHold(ctx, New(tx), runID, last, finish, waitFor, at)
		if err != nil {
			err = errors.Join(err, tx.Rollback())
		} else if err = tx.Commit(); err == nil {
			return entrySeq, endSeq, nil
		}
	}
	return 0, 0, fmt.Errorf("finish and hold run %d: %w", runID, err)
}

func finishRunAndHold(ctx context.Context, q *Queries, runID int64, last run.Entry, finish run.Finish, waitFor string,
	at time.Time,
) (entrySeq, endSeq int64, err error) {
	entrySeq, err = addEntry(ctx, q, runID, last)
	if err != nil {
		return 0, 0, fmt.Errorf("add %s entry: %w", last.Kind, err)
	}
	endSeq, err = finishRun(ctx, q, runID, run.Done, "", finish, at)
	if err != nil {
		return 0, 0, err
	}
	_, err = q.HoldWorkItemForRun(ctx, HoldWorkItemForRunParams{
		WaitFor: waitFor, WaitNext: finish.Next, WaitOutcome: finish.Outcome,
		RunID: sql.NullInt64{Int64: runID, Valid: true},
	})
	if err != nil {
		return 0, 0, fmt.Errorf("hold: %w", err)
	}
	return entrySeq, endSeq, nil
}

// ListGitHubWaits returns every work item held at its station by FinishRunAndHold and not settled yet, oldest
// admission first, for the runner to check against GitHub.
func (s *Store) ListGitHubWaits(ctx context.Context) ([]run.Wait, error) {
	rows, err := New(s.reader).ListWaits(ctx)
	if err != nil {
		return nil, fmt.Errorf("list waits: %w", err)
	}
	waits := make([]run.Wait, 0, len(rows))
	for _, row := range rows {
		waits = append(waits, run.Wait{
			RunID: row.WaitRunID,
			Item: workitem.WorkItem{
				Factory: row.Factory, Letter: row.Letter, Number: int(row.Number), Repo: row.Repo,
				Issue: int(row.IssueNumber), Station: row.Station,
			},
			WaitFor: row.WaitFor, Next: row.WaitNext, Outcome: row.WaitOutcome, PR: int(row.PrNumber.Int64),
		})
	}
	return waits, nil
}

// SettleWait ends the wait of the work item held by run runID, in one transaction: it appends event to the run, clears
// the wait, and unless the stored exit is run.End moves the work item there as FinishRunAndMove does, holding it again
// when the exit is a wait station, which wait describes. It returns the event's seq, the seq after the whole change and
// the move, nil at run.End. A work item no longer held by the run answers ErrNotFound and nothing changes.
func (s *Store) SettleWait(ctx context.Context, runID int64, event run.Entry, wait run.WaitStation, at time.Time) (
	eventSeq, endSeq int64, moved *run.Move, err error,
) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err == nil {
		eventSeq, endSeq, moved, err = settleWait(ctx, New(tx), runID, event, wait, at)
		if err != nil {
			err = errors.Join(err, tx.Rollback())
		} else if err = tx.Commit(); err == nil {
			return eventSeq, endSeq, moved, nil
		}
	}
	return 0, 0, nil, fmt.Errorf("settle wait of run %d: %w", runID, err)
}

func settleWait(ctx context.Context, q *Queries, runID int64, event run.Entry, wait run.WaitStation, at time.Time) (
	eventSeq, endSeq int64, moved *run.Move, err error,
) {
	held := sql.NullInt64{Int64: runID, Valid: true}
	next, err := q.WaitNextOfRun(ctx, held)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		return 0, 0, nil, err
	}
	if _, err := q.ClearWaitOfRun(ctx, held); err != nil {
		return 0, 0, nil, fmt.Errorf("clear: %w", err)
	}
	eventSeq, err = addEntry(ctx, q, runID, event)
	if err != nil {
		return 0, 0, nil, fmt.Errorf("add %s entry: %w", event.Kind, err)
	}
	if next == run.End {
		endSeq, err = q.BumpWorkItemSeqForRun(ctx, runID)
		if err != nil {
			return 0, 0, nil, fmt.Errorf("bump seq: %w", err)
		}
		return eventSeq, endSeq, nil, nil
	}
	moved, endSeq, err = moveWorkItem(ctx, q, runID, next, wait, at)
	if err != nil {
		return 0, 0, nil, fmt.Errorf("move to %s: %w", next, err)
	}
	return eventSeq, endSeq, moved, nil
}

// ResumeHeldRun ends the wait of the work item held by run runID without moving it, in one transaction: it appends
// event to the run, clears the wait and queues a run of the same agent that resumes the held run's claude session with
// prompt. It returns the event's seq and the seq after the whole change. A work item no longer held by the run answers
// ErrNotFound and nothing changes.
func (s *Store) ResumeHeldRun(ctx context.Context, runID int64, event run.Entry, prompt string, at time.Time) (
	eventSeq, endSeq int64, err error,
) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err == nil {
		eventSeq, endSeq, err = resumeHeldRun(ctx, New(tx), runID, event, prompt, at)
		if err != nil {
			err = errors.Join(err, tx.Rollback())
		} else if err = tx.Commit(); err == nil {
			return eventSeq, endSeq, nil
		}
	}
	return 0, 0, fmt.Errorf("resume held run %d: %w", runID, err)
}

func resumeHeldRun(ctx context.Context, q *Queries, runID int64, event run.Entry, prompt string, at time.Time) (
	eventSeq, endSeq int64, err error,
) {
	held := sql.NullInt64{Int64: runID, Valid: true}
	n, err := q.ClearWaitOfRun(ctx, held)
	if err != nil {
		return 0, 0, fmt.Errorf("clear: %w", err)
	}
	if n == 0 {
		return 0, 0, ErrNotFound
	}
	eventSeq, err = addEntry(ctx, q, runID, event)
	if err != nil {
		return 0, 0, fmt.Errorf("add %s entry: %w", event.Kind, err)
	}
	queued, err := q.QueueResumeOfRun(ctx, QueueResumeOfRunParams{
		StartedAt: formatTime(at), ResumePrompt: prompt, RunID: runID,
	})
	if err != nil {
		return 0, 0, fmt.Errorf("queue: %w", err)
	}
	endSeq, err = q.BumpWorkItemSeqForRun(ctx, queued)
	if err != nil {
		return 0, 0, fmt.Errorf("bump seq: %w", err)
	}
	return eventSeq, endSeq, nil
}

// QueuedResume returns how the queued run of the work item letter-number resumes its agent's claude session, zero when
// it starts fresh or the work item has no queued run.
func (s *Store) QueuedResume(ctx context.Context, letter string, number int) (run.QueuedResume, error) {
	row, err := New(s.reader).QueuedRunResume(ctx, QueuedRunResumeParams{
		Letter: workitem.NormalLetter(letter), Number: int64(number),
	})
	if errors.Is(err, sql.ErrNoRows) || (err == nil && row.ResumePrompt == "") {
		return run.QueuedResume{}, nil
	}
	if err != nil {
		return run.QueuedResume{}, fmt.Errorf("read queued run of %s: %w", workitem.Ref(letter, number), err)
	}
	return run.QueuedResume{Session: row.SessionID, Prompt: row.ResumePrompt}, nil
}

// moveWorkItem sets run runID's work item at station with a queued run of its next agent number there, and returns
// the move and the work item's seq after it. At a wait station it queues nothing and holds the work item there by run
// runID until wait.WaitFor happens, with wait.Next as its exit; the move, numbered 0, then takes the seq before the one
// returned, which is the hold's.
func moveWorkItem(ctx context.Context, q *Queries, runID int64, station string, wait run.WaitStation, at time.Time) (
	*run.Move, int64, error,
) {
	if wait.WaitFor != "" {
		return moveToWaitStation(ctx, q, runID, station, wait)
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
	seq, err := queueAgent(ctx, q, workItemID, station, number, at)
	if err != nil {
		return nil, 0, err
	}
	return &run.Move{Station: station, Number: int(number)}, seq, nil
}

func moveToWaitStation(ctx context.Context, q *Queries, runID int64, station string, wait run.WaitStation) (
	*run.Move, int64, error,
) {
	if _, err := q.SetWorkItemStationForRun(ctx, SetWorkItemStationForRunParams{Station: station, ID: runID}); err != nil {
		return nil, 0, fmt.Errorf("set station: %w", err)
	}
	if _, err := q.BumpWorkItemSeqForRun(ctx, runID); err != nil {
		return nil, 0, fmt.Errorf("bump seq: %w", err)
	}
	_, err := q.HoldWorkItemForRun(ctx, HoldWorkItemForRunParams{
		WaitFor: wait.WaitFor, WaitNext: wait.Next, RunID: sql.NullInt64{Int64: runID, Valid: true},
	})
	if err != nil {
		return nil, 0, fmt.Errorf("hold: %w", err)
	}
	seq, err := q.BumpWorkItemSeqForRun(ctx, runID)
	if err != nil {
		return nil, 0, fmt.Errorf("bump seq: %w", err)
	}
	return &run.Move{Station: station}, seq, nil
}

func finishRun(ctx context.Context, q *Queries, runID int64, status run.Status, reason string, finish run.Finish,
	at time.Time,
) (int64, error) {
	n, err := q.EndRun(ctx, EndRunParams{
		Status: string(status), FailureReason: reason, EndedAt: sql.NullString{String: formatTime(at), Valid: true},
		FinishSummary: finish.Summary, FinishShort: finish.Short, FinishOutcome: finish.Outcome,
		FinishNext: finish.Next, ID: runID,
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

// CountedVisits is the number of done runs at station on run runID's work item that count toward the station's limit:
// those after the latest run that failed with limitReason and was retried.
func (s *Store) CountedVisits(ctx context.Context, runID int64, station, limitReason string) (int, error) {
	n, err := New(s.reader).CountedVisits(ctx, CountedVisitsParams{
		RunID: runID, Station: station, LimitReason: limitReason,
	})
	if err != nil {
		return 0, fmt.Errorf("count visits to %s for run %d: %w", station, runID, err)
	}
	return int(n), nil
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
// ErrNotFound.
func (s *Store) SetPullRequest(ctx context.Context, runID int64, number int, url string) error {
	n, err := New(s.writer).SetWorkItemPullRequestForRun(ctx, SetWorkItemPullRequestForRunParams{
		PrNumber: sql.NullInt64{Int64: int64(number), Valid: true}, PrUrl: sql.NullString{String: url, Valid: true},
		ID: runID,
	})
	if err == nil && n == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("set PR of run %d: %w", runID, err)
	}
	return nil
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
func (s *Store) LiveRunByMCPTokenHash(ctx context.Context, hash string) (run.StationRun, bool, error) {
	row, err := New(s.reader).LiveRunByMCPTokenHash(ctx, hash)
	if errors.Is(err, sql.ErrNoRows) {
		return run.StationRun{}, false, nil
	}
	if err != nil {
		return run.StationRun{}, false, fmt.Errorf("find run by MCP token: %w", err)
	}
	return run.StationRun{
		RunningRun: run.RunningRun{ID: row.ID, Letter: row.Letter, Number: int(row.Number), Repo: row.Repo},
		Factory:    row.Factory,
		Station:    row.Station,
		RunStation: row.RunStation,
		Waiting:    run.Status(row.Status) == run.Waiting,
	}, true, nil
}

// SetRunTokens stores the input and output tokens of run runID's result; an unknown run answers ErrNotFound.
func (s *Store) SetRunTokens(ctx context.Context, runID int64, usage run.Usage) error {
	n, err := New(s.writer).SetRunTokens(ctx, SetRunTokensParams{
		InputTokens: usage.InputTokens, OutputTokens: usage.OutputTokens, ID: runID,
	})
	if err == nil && n == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("set tokens of run %d: %w", runID, err)
	}
	return nil
}

// ListRunningRuns returns every running run with its work item's reference and repository, oldest first.
func (s *Store) ListRunningRuns(ctx context.Context) ([]run.RunningRun, error) {
	rows, err := New(s.reader).ListRunningRuns(ctx)
	if err != nil {
		return nil, fmt.Errorf("list running runs: %w", err)
	}
	runs := make([]run.RunningRun, 0, len(rows))
	for _, row := range rows {
		runs = append(runs, run.RunningRun{ID: row.ID, Letter: row.Letter, Number: int(row.Number), Repo: row.Repo})
	}
	return runs, nil
}

// Runs returns every run of the work item letter-number, oldest first, or ErrNotFound when there is no such item.
func (s *Store) Runs(ctx context.Context, letter string, number int) ([]run.Run, error) {
	ref := workitem.Ref(letter, number)
	tx, err := s.reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("list runs of %s: %w", ref, err)
	}
	defer func() { _ = tx.Rollback() }()
	q := New(tx)
	workItemID, err := q.WorkItemIDByRef(ctx, WorkItemIDByRefParams{
		Letter: workitem.NormalLetter(letter), Number: int64(number),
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
	runs := make([]run.Run, 0, len(rows))
	for _, row := range rows {
		r, err := toRun(row)
		if err != nil {
			return nil, fmt.Errorf("list runs of %s: %w", ref, err)
		}
		runs = append(runs, r)
	}
	return runs, nil
}

// WorkItemRun is a work item with its latest run, when it has one.
type WorkItemRun struct {
	Item workitem.WorkItem
	Run  *run.Run
	// WaitFor is what the work item is held at its station for, "" when it is not held; WaitPR is its PR, 0 for none.
	WaitFor string
	WaitPR  int
}

// ListWorkItemsWithRuns returns every work item with its latest run, newest admission first.
func (s *Store) ListWorkItemsWithRuns(ctx context.Context) ([]WorkItemRun, error) {
	tx, err := s.reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("list work items with runs: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := New(tx)
	rows, err := q.ListWorkItems(ctx)
	if err != nil {
		return nil, fmt.Errorf("list work items with runs: %w", err)
	}
	runRows, err := q.ListLatestRuns(ctx)
	if err != nil {
		return nil, fmt.Errorf("list work items with runs: %w", err)
	}
	latest := make(map[int64]*run.Run, len(runRows))
	for _, row := range runRows {
		r, err := toRun(row)
		if err != nil {
			return nil, fmt.Errorf("list work items with runs: %w", err)
		}
		latest[row.WorkItemID] = &r
	}
	items := make([]WorkItemRun, 0, len(rows))
	for _, row := range rows {
		w, err := toWorkItem(row)
		if err != nil {
			return nil, fmt.Errorf("list work items with runs: %w", err)
		}
		items = append(items, WorkItemRun{
			Item: w, Run: latest[row.ID], WaitFor: row.WaitFor, WaitPR: int(row.PrNumber.Int64),
		})
	}
	return items, nil
}

// WorkItemDetail is a work item with its change count, its latest run with that run's entries when it has one, and
// its agents.
type WorkItemDetail struct {
	Item    workitem.WorkItem
	Seq     int64
	Run     *run.Run
	Entries []run.Entry
	// Agents holds the latest run of each agent, one per visit to a station, in the order the agents first started.
	Agents []run.Run
	// PR is the work item's pull request, nil until one is recorded.
	PR *PullRequest
	// WaitFor is what the work item is held at its station for, "" when it is not held.
	WaitFor string
}

// PullRequest is the number and URL of a work item's pull request.
type PullRequest struct {
	Number int
	URL    string
}

// WorkItemDetail returns the work item letter-number read in one snapshot, or ErrNotFound when there is none.
func (s *Store) WorkItemDetail(ctx context.Context, letter string, number int) (WorkItemDetail, error) {
	ref := workitem.Ref(letter, number)
	tx, err := s.reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return WorkItemDetail{}, fmt.Errorf("read work item %s: %w", ref, err)
	}
	defer func() { _ = tx.Rollback() }()
	q := New(tx)
	row, err := q.GetWorkItemByRef(ctx, GetWorkItemByRefParams{
		Letter: workitem.NormalLetter(letter), Number: int64(number),
	})
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		return WorkItemDetail{}, fmt.Errorf("read work item %s: %w", ref, err)
	}
	w, err := toWorkItem(row)
	if err != nil {
		return WorkItemDetail{}, fmt.Errorf("read work item %s: %w", ref, err)
	}
	detail := WorkItemDetail{Item: w, Seq: row.Seq, WaitFor: row.WaitFor}
	if row.PrNumber.Valid {
		detail.PR = &PullRequest{Number: int(row.PrNumber.Int64), URL: row.PrUrl.String}
	}
	agentRows, err := q.ListAgentRuns(ctx, row.ID)
	if err != nil {
		return WorkItemDetail{}, fmt.Errorf("read work item %s: agents: %w", ref, err)
	}
	detail.Agents = make([]run.Run, 0, len(agentRows))
	for _, ar := range agentRows {
		r, err := toRun(ar)
		if err != nil {
			return WorkItemDetail{}, fmt.Errorf("read work item %s: %w", ref, err)
		}
		detail.Agents = append(detail.Agents, r)
	}
	runRow, err := q.LatestRunOfWorkItem(ctx, row.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return detail, nil
	}
	if err != nil {
		return WorkItemDetail{}, fmt.Errorf("read work item %s: latest run: %w", ref, err)
	}
	r, err := toRun(runRow)
	if err != nil {
		return WorkItemDetail{}, fmt.Errorf("read work item %s: %w", ref, err)
	}
	detail.Run = &r
	detail.Entries, err = runEntries(ctx, q, runRow.ID)
	if err != nil {
		return WorkItemDetail{}, fmt.Errorf("read work item %s: %w", ref, err)
	}
	return detail, nil
}

// AgentRun is one agent's latest run with that run's entries.
type AgentRun struct {
	Run     run.Run
	Entries []run.Entry
}

// AgentRun returns the latest run of agent agentNumber at station of the work item letter-number, with its entries,
// read in one snapshot. An unknown work item or agent answers ErrNotFound.
func (s *Store) AgentRun(ctx context.Context, letter string, number int, station string, agentNumber int) (AgentRun,
	error,
) {
	tx, err := s.reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err == nil {
		defer func() { _ = tx.Rollback() }()
		var a AgentRun
		a, err = agentRun(ctx, New(tx), letter, number, station, agentNumber)
		if err == nil {
			return a, nil
		}
	}
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return AgentRun{}, fmt.Errorf("read agent %s %d of %s: %w", station, agentNumber, workitem.Ref(letter, number), err)
}

func agentRun(ctx context.Context, q *Queries, letter string, number int, station string, agentNumber int) (AgentRun,
	error,
) {
	workItemID, err := q.WorkItemIDByRef(ctx, WorkItemIDByRefParams{
		Letter: workitem.NormalLetter(letter), Number: int64(number),
	})
	if err != nil {
		return AgentRun{}, err
	}
	row, err := q.LatestRunOfAgent(ctx, LatestRunOfAgentParams{
		WorkItemID: workItemID, Station: station, AgentNumber: int64(agentNumber),
	})
	if err != nil {
		return AgentRun{}, err
	}
	r, err := toRun(row)
	if err != nil {
		return AgentRun{}, err
	}
	entries, err := runEntries(ctx, q, row.ID)
	if err != nil {
		return AgentRun{}, err
	}
	return AgentRun{Run: r, Entries: entries}, nil
}

func runEntries(ctx context.Context, q *Queries, runID int64) ([]run.Entry, error) {
	rows, err := q.ListRunEntries(ctx, runID)
	if err != nil {
		return nil, fmt.Errorf("entries of run %d: %w", runID, err)
	}
	entries := make([]run.Entry, 0, len(rows))
	for _, er := range rows {
		at, err := time.Parse(time.RFC3339, er.CreatedAt)
		if err != nil {
			return nil, fmt.Errorf("entry %d created_at %q: %w", er.ID, er.CreatedAt, err)
		}
		entries = append(entries, run.Entry{Seq: er.Seq, Kind: er.Kind, Data: []byte(er.Data), At: at})
	}
	return entries, nil
}

func toRun(row Run) (run.Run, error) {
	started, err := time.Parse(time.RFC3339, row.StartedAt)
	if err != nil {
		return run.Run{}, fmt.Errorf("run %d started_at %q: %w", row.ID, row.StartedAt, err)
	}
	r := run.Run{
		ID:            row.ID,
		Station:       row.Station,
		Number:        int(row.AgentNumber),
		Status:        run.Status(row.Status),
		FailureReason: row.FailureReason,
		StartedAt:     started,
		InputTokens:   row.InputTokens,
		OutputTokens:  row.OutputTokens,
		Finish: run.Finish{
			Summary: row.FinishSummary, Short: row.FinishShort, Outcome: row.FinishOutcome, Next: row.FinishNext,
		},
		SessionID: row.SessionID,
		Question:  row.Question,
	}
	if row.EndedAt.Valid {
		r.EndedAt, err = time.Parse(time.RFC3339, row.EndedAt.String)
		if err != nil {
			return run.Run{}, fmt.Errorf("run %d ended_at %q: %w", row.ID, row.EndedAt.String, err)
		}
	}
	return r, nil
}

func formatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}
