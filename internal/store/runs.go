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
	seq, err := queueRun(ctx, New(tx), letter, number, after, 0, at)
	if err != nil {
		return 0, errors.Join(fmt.Errorf("queue run of %s: %w", ref, err), tx.Rollback())
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("queue run of %s: commit: %w", ref, err)
	}
	return seq, nil
}

// QueueRetry adds a queued run, at at, to the work item letter-number when its latest main-line run is still the
// failed run failedRunID, else answers run.ErrStatusDiffers. The queued run keeps note, the person's note on the
// retry. When text is not nil it also stores text as the work item's issue title and body and marks the queued run as
// starting from updated issue text, in one transaction. The branch keeps its name.
func (s *Store) QueueRetry(ctx context.Context, letter string, number int, failedRunID int64, at time.Time,
	text *run.IssueText, note string,
) (int64, error) {
	ref := workitem.Ref(letter, number)
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("queue retry of %s: %w", ref, err)
	}
	seq, err := queueRetry(ctx, New(tx), letter, number, failedRunID, at, text, note)
	if err != nil {
		return 0, errors.Join(fmt.Errorf("queue retry of %s: %w", ref, err), tx.Rollback())
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("queue retry of %s: commit: %w", ref, err)
	}
	return seq, nil
}

// QueueGrantedRetry grants one more visit to station past its limit for the failed run failedRunID and queues a
// retry of it as QueueRetry does, in one transaction; a work item whose latest main-line run is no longer that run
// answers run.ErrStatusDiffers and gets no grant.
func (s *Store) QueueGrantedRetry(ctx context.Context, letter string, number int, failedRunID int64, station string,
	at time.Time, text *run.IssueText,
) (int64, error) {
	ref := workitem.Ref(letter, number)
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("queue granted retry of %s: %w", ref, err)
	}
	q := New(tx)
	seq, err := queueRetry(ctx, q, letter, number, failedRunID, at, text, "")
	if err == nil {
		err = q.InsertVisitGrant(ctx, InsertVisitGrantParams{RunID: failedRunID, Station: station})
	}
	if err != nil {
		return 0, errors.Join(fmt.Errorf("queue granted retry of %s: %w", ref, err), tx.Rollback())
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("queue granted retry of %s: commit: %w", ref, err)
	}
	return seq, nil
}

func queueRetry(ctx context.Context, q *Queries, letter string, number int, failedRunID int64, at time.Time,
	text *run.IssueText, note string,
) (int64, error) {
	seq, err := queueRun(ctx, q, letter, number, run.Failed, failedRunID, at)
	if err != nil {
		return seq, err
	}
	if note != "" {
		if _, err := q.SetQueuedRunRetryNote(ctx, SetQueuedRunRetryNoteParams{
			RetryNote: note, Letter: workitem.NormalLetter(letter), Number: int64(number),
		}); err != nil {
			return 0, fmt.Errorf("set retry note: %w", err)
		}
	}
	if text == nil {
		return seq, nil
	}
	return seq, updateIssueText(ctx, q, workitem.NormalLetter(letter), number, text.Title, text.Body)
}

// queueRun queues a run after the latest main-line run when that run has status after and, unless latestID is 0, is
// the run latestID.
func queueRun(ctx context.Context, q *Queries, letter string, number int, after run.Status, latestID int64,
	at time.Time,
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
	latest, err := q.LatestRunOfWorkItem(ctx, workItemID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, run.ErrStatusDiffers
	}
	if err != nil {
		return 0, fmt.Errorf("latest run: %w", err)
	}
	if run.Status(latest.Status) != after || (latestID != 0 && latest.ID != latestID) {
		return 0, run.ErrStatusDiffers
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
			Station: row.Station, Number: int(row.AgentNumber), Status: run.Status(row.Status), Provider: row.Provider,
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

// ReplyToRun stores text as the reply to the latest run of agent agentNumber at station of the work item letter-number,
// pending for the runner, and appends the reply entry, in one transaction, returning the entry's seq and whether the
// agent is a spawned one. A run that is not waiting, or whose reply is already pending, answers run.ErrStatusDiffers;
// an unknown work item or agent answers ErrNotFound.
func (s *Store) ReplyToRun(ctx context.Context, letter string, number int, station string, agentNumber int,
	reply run.Entry, text string,
) (seq int64, spawned bool, err error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err == nil {
		seq, spawned, err = replyToAgent(ctx, New(tx), letter, number, station, agentNumber, reply, text)
		if err != nil {
			err = errors.Join(err, tx.Rollback())
		} else if err = tx.Commit(); err == nil {
			return seq, spawned, nil
		}
	}
	return 0, false, fmt.Errorf("reply to agent %s %d of %s: %w", station, agentNumber, workitem.Ref(letter, number), err)
}

func replyToAgent(ctx context.Context, q *Queries, letter string, number int, station string, agentNumber int,
	reply run.Entry, text string,
) (int64, bool, error) {
	workItemID, err := q.WorkItemIDByRef(ctx, WorkItemIDByRefParams{
		Letter: workitem.NormalLetter(letter), Number: int64(number),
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
		return 0, false, run.ErrStatusDiffers
	}
	seq, err := addEntry(ctx, q, latest.ID, reply)
	return seq, latest.ParentRunID.Valid, err
}

// ListRepliedRuns returns the waiting runs whose reply is pending, with their work items and, for a spawned run, its
// spawn, oldest reply first.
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
			Usage: run.Usage{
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
	if finish.Next == run.End {
		if err := q.EndWorkItemForRun(ctx, runID); err != nil {
			return 0, 0, nil, errors.Join(fmt.Errorf("finish run %d: end work item: %w", runID, err), tx.Rollback())
		}
	} else {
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

// EndWorkItem ends the work item letter-number without an agent, as a run done toward run.End does, in one change: a
// new main-line run at the work item's station, numbered next there, ends done with finish and last as its done entry,
// the work item is marked ended and its wait cleared. It returns the run's id, the entry's seq and the seq after the
// whole change. A work item with a queued, running or waiting run answers run.ErrStatusDiffers and nothing changes; an
// unknown one answers ErrNotFound.
func (s *Store) EndWorkItem(ctx context.Context, letter string, number int, last run.Entry, finish run.Finish,
	at time.Time,
) (runID, entrySeq, endSeq int64, err error) {
	ref := workitem.Ref(letter, number)
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("end %s: %w", ref, err)
	}
	fail := func(what string, err error) (int64, int64, int64, error) {
		return 0, 0, 0, errors.Join(fmt.Errorf("end %s: %s: %w", ref, what, err), tx.Rollback())
	}
	q := New(tx)
	w, err := q.GetWorkItemByRef(ctx, GetWorkItemByRefParams{Letter: workitem.NormalLetter(letter), Number: int64(number)})
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		return fail("read work item", err)
	}
	unended, err := q.CountUnendedRunsOfWorkItem(ctx, w.ID)
	if err != nil {
		return fail("count unended runs", err)
	}
	if unended > 0 {
		return fail("check runs", run.ErrStatusDiffers)
	}
	agentNumber, err := q.NextAgentNumber(ctx, NextAgentNumberParams{WorkItemID: w.ID, Station: w.Station})
	if err != nil {
		return fail("agent number", err)
	}
	if runID, _, err = queueAgent(ctx, q, w.ID, w.Station, agentNumber, at); err != nil {
		return fail("store run", err)
	}
	if _, err := q.StartQueuedRun(ctx, StartQueuedRunParams{StartedAt: formatTime(at), WorkItemID: w.ID}); err != nil {
		return fail("start run", err)
	}
	if entrySeq, err = addEntry(ctx, q, runID, last); err != nil {
		return fail("add "+last.Kind+" entry", err)
	}
	if endSeq, err = finishRun(ctx, q, runID, run.Done, "", finish, at); err != nil {
		return fail("finish run", err)
	}
	if err := q.EndWorkItemForRun(ctx, runID); err != nil {
		return fail("mark ended", err)
	}
	if err := q.ClearWaitOfWorkItem(ctx, w.ID); err != nil {
		return fail("clear wait", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, 0, fmt.Errorf("end %s: commit: %w", ref, err)
	}
	return runID, entrySeq, endSeq, nil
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
	_, seq, err := queueAgent(ctx, q, workItemID, station, number, at)
	if err != nil {
		return nil, 0, err
	}
	return &run.Move{Station: station, Number: int(number)}, seq, nil
}

func finishRun(ctx context.Context, q *Queries, runID int64, status run.Status, reason string, finish run.Finish,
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

// ReviewedHead returns the PR head commit run runID's passing review approved, "" for any other run; an unknown run
// answers ErrNotFound.
func (s *Store) ReviewedHead(ctx context.Context, runID int64) (string, error) {
	head, err := New(s.reader).RunReviewedHead(ctx, runID)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("read reviewed head of run %d: %w", runID, err)
	}
	return head, nil
}

// MoveReviewedHead replaces run runID's reviewed head oldHead with newHead. A run whose reviewed head is not oldHead,
// or no such run, answers run.ErrStatusDiffers and nothing changes.
func (s *Store) MoveReviewedHead(ctx context.Context, runID int64, oldHead, newHead string) error {
	n, err := New(s.writer).MoveRunReviewedHead(ctx, MoveRunReviewedHeadParams{
		NewHead: newHead, ID: runID, OldHead: oldHead,
	})
	if err == nil && n == 0 {
		err = run.ErrStatusDiffers
	}
	if err != nil {
		return fmt.Errorf("move reviewed head of run %d to %s: %w", runID, newHead, err)
	}
	return nil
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

// CountedVisits is the number of done runs at station on run runID's work item that count toward the station's limit,
// and the visits granted past that limit: those after the latest run that failed with limitReason and was retried
// without a grant.
func (s *Store) CountedVisits(ctx context.Context, runID int64, station, limitReason string) (visits, granted int,
	err error,
) {
	row, err := New(s.reader).CountedVisits(ctx, CountedVisitsParams{
		RunID: runID, Station: station, LimitReason: limitReason,
	})
	if err != nil {
		return 0, 0, fmt.Errorf("count visits to %s for run %d: %w", station, runID, err)
	}
	return int(row.Visits), int(row.Granted), nil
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
	sr := run.StationRun{
		RunningRun: run.RunningRun{
			ID: row.ID, Letter: row.Letter, Number: int(row.Number), Repo: row.Repo, ParentRunID: row.ParentRunID,
		},
		Factory:     row.Factory,
		Station:     row.Station,
		RunStation:  row.RunStation,
		AgentNumber: int(row.AgentNumber),
		Depth:       int(row.Depth),
		Waiting:     run.Status(row.Status) == run.Waiting,
		Issue:       int(row.IssueNumber),
	}
	if row.ParentRunID != 0 {
		sr.Spawner = &run.SpawnedBy{RunID: row.ParentRunID, Station: row.ParentStation, Number: int(row.ParentNumber)}
	}
	return sr, true, nil
}

// SetRunTokens stores the input, output, cache read and cache creation tokens of run runID's result; an unknown run
// answers ErrNotFound.
func (s *Store) SetRunTokens(ctx context.Context, runID int64, usage run.Usage) error {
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

// ListRunningRuns returns every running run with its work item's reference and repository, oldest first.
func (s *Store) ListRunningRuns(ctx context.Context) ([]run.RunningRun, error) {
	rows, err := New(s.reader).ListRunningRuns(ctx)
	if err != nil {
		return nil, fmt.Errorf("list running runs: %w", err)
	}
	runs := make([]run.RunningRun, 0, len(rows))
	for _, row := range rows {
		runs = append(runs, run.RunningRun{
			ID: row.ID, Letter: row.Letter, Number: int(row.Number), Repo: row.Repo, ParentRunID: row.ParentRunID,
		})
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
	// WaitingOnSpawns is how many spawns of Run it has not collected while it waits on them, else 0.
	WaitingOnSpawns int
}

// PullRequest is the number and URL of a work item's pull request, and whether its size was recorded at its merge,
// with its title and added and deleted lines as GitHub last gave them: "" and nil until known.
type PullRequest struct {
	Number    int
	URL       string
	Merged    bool
	Title     string
	Additions *int
	Deletions *int
}

func workItemPullRequest(row WorkItem, merged bool) *PullRequest {
	if !row.PrNumber.Valid {
		return nil
	}
	return &PullRequest{
		Number: int(row.PrNumber.Int64), URL: row.PrUrl.String, Merged: merged, Title: row.PrTitle.String,
		Additions: nullInt(row.PrAdditions), Deletions: nullInt(row.PrDeletions),
	}
}

func nullInt(n sql.NullInt64) *int {
	if !n.Valid {
		return nil
	}
	v := int(n.Int64)
	return &v
}

func nullInt64(n *int) sql.NullInt64 {
	if n == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: int64(*n), Valid: true}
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
		merged, err := q.IsPullRequestMerged(ctx, IsPullRequestMergedParams{Repo: row.Repo, Number: row.PrNumber.Int64})
		if err != nil {
			return WorkItemDetail{}, fmt.Errorf("read work item %s: merged: %w", ref, err)
		}
		detail.PR = workItemPullRequest(row, merged)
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
	if r.Status == run.Waiting && r.WaitsOnSpawns {
		n, err := q.CountUncollectedSpawns(ctx, runRow.ID)
		if err != nil {
			return WorkItemDetail{}, fmt.Errorf("read work item %s: spawns: %w", ref, err)
		}
		detail.WaitingOnSpawns = int(n)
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
		ID:                  row.ID,
		Station:             row.Station,
		Number:              int(row.AgentNumber),
		Status:              run.Status(row.Status),
		FailureReason:       row.FailureReason,
		StartedAt:           started,
		InputTokens:         row.InputTokens,
		OutputTokens:        row.OutputTokens,
		CacheReadTokens:     row.CacheReadTokens,
		CacheCreationTokens: row.CacheCreationTokens,
		Provider:            row.Provider,
		Model:               row.Model,
		Finish: run.Finish{
			Summary: row.FinishSummary, Short: row.FinishShort, Outcome: row.FinishOutcome, Next: row.FinishNext,
			ReviewedHead: row.ReviewedHead,
		},
		SessionID:     row.SessionID,
		Question:      row.Question,
		WaitsOnSpawns: row.WaitsOnSpawns != 0,
		SpawnTitle:    row.SpawnTitle,
		Depth:         int(row.Depth),
	}
	if row.ParentRunID.Valid {
		r.SpawnedBy = &run.SpawnedBy{
			RunID: row.ParentRunID.Int64, Station: row.ParentStation, Number: int(row.ParentNumber),
		}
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
