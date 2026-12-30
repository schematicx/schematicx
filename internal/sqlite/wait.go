package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
)

// FinishRunAndHold appends the run's done entry and ends it done with finish, and holds its work item at its station
// until waitFor happens, keeping finish's exit for SettleWait, in one transaction. Nothing moves and nothing is queued.
// It returns the seq of the entry and the seq after the whole change. A run already ended answers ErrNotFound and
// nothing changes.
func (s *Store) FinishRunAndHold(ctx context.Context, runID int64, last factory.Entry, finish factory.Finish, waitFor string,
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

func finishRunAndHold(ctx context.Context, q *Queries, runID int64, last factory.Entry, finish factory.Finish, waitFor string,
	at time.Time,
) (entrySeq, endSeq int64, err error) {
	entrySeq, err = addEntry(ctx, q, runID, last)
	if err != nil {
		return 0, 0, fmt.Errorf("add %s entry: %w", last.Kind, err)
	}
	endSeq, err = finishRun(ctx, q, runID, factory.RunDone, "", finish, at)
	if err != nil {
		return 0, 0, err
	}
	_, err = q.HoldWorkItemForRun(ctx, HoldWorkItemForRunParams{
		WaitFor: waitFor, WaitNext: finish.Next, WaitOutcome: finish.Outcome,
		RunID:  sql.NullInt64{Int64: runID, Valid: true},
		HeldAt: sql.NullString{String: formatPreciseTime(at), Valid: true},
	})
	if err != nil {
		return 0, 0, fmt.Errorf("hold: %w", err)
	}
	return entrySeq, endSeq, nil
}

// ListGitHubWaits returns every work item held at its station by FinishRunAndHold and not settled yet, oldest
// admission first, for the engine to check against GitHub, each with when its hold began and the review comments
// ResumeHeldRun already answered for its work item.
func (s *Store) ListGitHubWaits(ctx context.Context) ([]factory.Wait, error) {
	q := New(s.reader)
	rows, err := q.ListWaits(ctx)
	if err != nil {
		return nil, fmt.Errorf("list waits: %w", err)
	}
	waits := make([]factory.Wait, 0, len(rows))
	for _, row := range rows {
		answered, err := q.ListAnsweredComments(ctx, row.WaitRunID)
		if err != nil {
			return nil, fmt.Errorf("list waits: answered comments: %w", err)
		}
		var heldAt time.Time
		if row.HeldAt.Valid {
			if heldAt, err = time.Parse(time.RFC3339, row.HeldAt.String); err != nil {
				return nil, fmt.Errorf("list waits: held_at %q of run %d: %w", row.HeldAt.String, row.WaitRunID, err)
			}
		}
		t, err := toTicket(row.Ticket)
		if err != nil {
			return nil, fmt.Errorf("list waits: run %d: %w", row.WaitRunID, err)
		}
		waits = append(waits, factory.Wait{
			Answered: answered,
			HeldAt:   heldAt,
			RunID:    row.WaitRunID,
			Item: factory.WorkItem{
				Factory: row.Factory, Letter: row.Letter, Number: int(row.Number), Repo: row.Repo,
				Ticket: t, Station: row.Station, StartStation: row.StartStation.String,
			},
			WaitFor: row.WaitFor, Next: row.WaitNext, Outcome: row.WaitOutcome, PR: int(row.PrNumber.Int64),
			Server: row.WaitServer, SpawnStation: row.SpawnStation, SpawnNumber: int(row.SpawnNumber),
		})
	}
	return waits, nil
}

// SettleWait ends the wait of the work item held by run runID, in one transaction: it appends event to the run, then
// the skipped entries of to, clears the wait, and unless to.Station is factory.End moves the work item there as
// FinishRunAndMove does, holding it again when to.Station is a wait station, which to.Wait describes. It returns the
// event's seq, the seq after the whole change and the move, nil at factory.End. A work item no longer held by the run
// answers ErrNotFound and nothing changes.
func (s *Store) SettleWait(ctx context.Context, runID int64, event factory.Entry, to factory.Arrival, at time.Time) (
	eventSeq, endSeq int64, moved *factory.Move, err error,
) {
	if to.Station == "" {
		return 0, 0, nil, fmt.Errorf("settle wait of run %d: no station to move to", runID)
	}
	tx, err := s.writer.BeginTx(ctx, nil)
	if err == nil {
		eventSeq, endSeq, moved, err = settleWait(ctx, New(tx), runID, event, to, at)
		if err != nil {
			err = errors.Join(err, tx.Rollback())
		} else if err = tx.Commit(); err == nil {
			return eventSeq, endSeq, moved, nil
		}
	}
	return 0, 0, nil, fmt.Errorf("settle wait of run %d: %w", runID, err)
}

func settleWait(ctx context.Context, q *Queries, runID int64, event factory.Entry, to factory.Arrival, at time.Time) (
	eventSeq, endSeq int64, moved *factory.Move, err error,
) {
	held := sql.NullInt64{Int64: runID, Valid: true}
	n, err := q.ClearWaitOfRun(ctx, held)
	if err != nil {
		return 0, 0, nil, fmt.Errorf("clear: %w", err)
	}
	if n == 0 {
		return 0, 0, nil, ErrNotFound
	}
	eventSeq, err = addEntry(ctx, q, runID, event)
	if err != nil {
		return 0, 0, nil, fmt.Errorf("add %s entry: %w", event.Kind, err)
	}
	for _, skipped := range to.Skipped {
		if _, err := addEntry(ctx, q, runID, skipped); err != nil {
			return 0, 0, nil, fmt.Errorf("add %s entry: %w", skipped.Kind, err)
		}
	}
	if to.Station == factory.End {
		if err := endWorkItem(ctx, q, runID); err != nil {
			return 0, 0, nil, fmt.Errorf("end work item: %w", err)
		}
		endSeq, err = q.BumpWorkItemSeqForRun(ctx, runID)
		if err != nil {
			return 0, 0, nil, fmt.Errorf("bump seq: %w", err)
		}
		return eventSeq, endSeq, nil, nil
	}
	moved, endSeq, err = moveWorkItem(ctx, q, runID, to.Station, to.Wait, at)
	if err != nil {
		return 0, 0, nil, fmt.Errorf("move to %s: %w", to.Station, err)
	}
	return eventSeq, endSeq, moved, nil
}

// HoldRunForSignIn queues the running run runID again, to resume its session with resumePrompt when it has one and
// resumePrompt is not "", else to start afresh, appends event to it and holds its work item at its station until the
// MCP server has usable access, in one transaction. The held work item's queued run, and its queued spawned runs,
// start only once ReleaseSignInWait ends the wait. A work item waits for one sign-in at a time: when it is already
// waiting, its wait is kept, so run runID stays queued until that wait ends, and held is false. It returns the event's
// seq, the seq after the whole change and whether this call held the work item. A run no longer running answers
// ErrNotFound and nothing changes.
func (s *Store) HoldRunForSignIn(ctx context.Context, runID int64, event factory.Entry, server, resumePrompt string,
	at time.Time,
) (eventSeq, endSeq int64, held bool, err error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err == nil {
		eventSeq, endSeq, held, err = holdRunForSignIn(ctx, New(tx), runID, event, server, resumePrompt, at)
		if err != nil {
			err = errors.Join(err, tx.Rollback())
		} else if err = tx.Commit(); err == nil {
			return eventSeq, endSeq, held, nil
		}
	}
	return 0, 0, false, fmt.Errorf("hold run %d for a sign-in to %s: %w", runID, server, err)
}

func holdRunForSignIn(ctx context.Context, q *Queries, runID int64, event factory.Entry, server, resumePrompt string,
	at time.Time,
) (eventSeq, endSeq int64, held bool, err error) {
	n, err := q.RequeueRunningRun(ctx, RequeueRunningRunParams{ResumePrompt: resumePrompt, ID: runID})
	if err != nil {
		return 0, 0, false, fmt.Errorf("queue: %w", err)
	}
	if n == 0 {
		return 0, 0, false, ErrNotFound
	}
	eventSeq, err = addEntry(ctx, q, runID, event)
	if err != nil {
		return 0, 0, false, fmt.Errorf("add %s entry: %w", event.Kind, err)
	}
	n, err = q.HoldWorkItemForSignIn(ctx, HoldWorkItemForSignInParams{
		WaitFor: factory.WaitMCPSignIn, WaitServer: server, RunID: sql.NullInt64{Int64: runID, Valid: true},
		HeldAt: sql.NullString{String: formatPreciseTime(at), Valid: true},
	})
	if err != nil {
		return 0, 0, false, fmt.Errorf("hold: %w", err)
	}
	endSeq, err = q.BumpWorkItemSeqForRun(ctx, runID)
	if err != nil {
		return 0, 0, false, fmt.Errorf("bump seq: %w", err)
	}
	return eventSeq, endSeq, n > 0, nil
}

// ReleaseSignInWait ends the mcp_sign_in wait of the work item held by run runID, in one transaction: it clears the
// wait and appends event to the run, which is queued, so the engine starts it. It returns the event's seq and the seq
// after the whole change. A work item no longer held by the run answers ErrNotFound and nothing changes.
func (s *Store) ReleaseSignInWait(ctx context.Context, runID int64, event factory.Entry) (eventSeq, endSeq int64,
	err error,
) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err == nil {
		eventSeq, endSeq, err = releaseSignInWait(ctx, New(tx), runID, event)
		if err != nil {
			err = errors.Join(err, tx.Rollback())
		} else if err = tx.Commit(); err == nil {
			return eventSeq, endSeq, nil
		}
	}
	return 0, 0, fmt.Errorf("release the sign-in wait of run %d: %w", runID, err)
}

func releaseSignInWait(ctx context.Context, q *Queries, runID int64, event factory.Entry) (eventSeq, endSeq int64,
	err error,
) {
	n, err := q.ClearWaitOfRun(ctx, sql.NullInt64{Int64: runID, Valid: true})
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
	endSeq, err = q.BumpWorkItemSeqForRun(ctx, runID)
	if err != nil {
		return 0, 0, fmt.Errorf("bump seq: %w", err)
	}
	return eventSeq, endSeq, nil
}

// ResumeHeldRun ends the wait of the work item held by run runID without moving it, in one transaction: it clears the
// wait, queues a run of the same agent that resumes the held run's claude session with prompt, appends event to that
// queued run, so the agent's chat shows it, and records the review comments answered, which ListGitHubWaits returns
// from then on. It returns the event's seq and the seq after the whole change. A work item no longer held by the run
// answers ErrNotFound and nothing changes.
func (s *Store) ResumeHeldRun(ctx context.Context, runID int64, event factory.Entry, prompt string, answered []string,
	at time.Time,
) (eventSeq, endSeq int64, err error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err == nil {
		eventSeq, endSeq, err = resumeHeldRun(ctx, New(tx), runID, event, prompt, answered, at)
		if err != nil {
			err = errors.Join(err, tx.Rollback())
		} else if err = tx.Commit(); err == nil {
			return eventSeq, endSeq, nil
		}
	}
	return 0, 0, fmt.Errorf("resume held run %d: %w", runID, err)
}

func resumeHeldRun(ctx context.Context, q *Queries, runID int64, event factory.Entry, prompt string, answered []string,
	at time.Time,
) (eventSeq, endSeq int64, err error) {
	held := sql.NullInt64{Int64: runID, Valid: true}
	n, err := q.ClearWaitOfRun(ctx, held)
	if err != nil {
		return 0, 0, fmt.Errorf("clear: %w", err)
	}
	if n == 0 {
		return 0, 0, ErrNotFound
	}
	for _, id := range answered {
		if err := q.AddAnsweredComment(ctx, AddAnsweredCommentParams{CommentID: id, RunID: runID}); err != nil {
			return 0, 0, fmt.Errorf("answered comment: %w", err)
		}
	}
	queued, err := q.QueueResumeOfRun(ctx, QueueResumeOfRunParams{
		StartedAt: formatTime(at), ResumePrompt: prompt, RunID: runID,
	})
	if err != nil {
		return 0, 0, fmt.Errorf("queue: %w", err)
	}
	eventSeq, err = addEntry(ctx, q, queued, event)
	if err != nil {
		return 0, 0, fmt.Errorf("add %s entry: %w", event.Kind, err)
	}
	endSeq, err = q.BumpWorkItemSeqForRun(ctx, queued)
	if err != nil {
		return 0, 0, fmt.Errorf("bump seq: %w", err)
	}
	return eventSeq, endSeq, nil
}

// QueuedResume returns how the queued run of the work item letter-number resumes its agent's session: its session and
// resume prompt, a session without a prompt for a codex retry, zero when it starts fresh or there is no queued run, the
// tokens it used so far, and the note of the retry that queued it.
func (s *Store) QueuedResume(ctx context.Context, letter string, number int) (factory.QueuedResume, error) {
	row, err := New(s.reader).QueuedRunResume(ctx, QueuedRunResumeParams{
		Letter: factory.NormalLetter(letter), Number: int64(number),
	})
	if errors.Is(err, sql.ErrNoRows) {
		return factory.QueuedResume{}, nil
	}
	if err != nil {
		return factory.QueuedResume{}, fmt.Errorf("read queued run of %s: %w", factory.Ref(letter, number), err)
	}
	return factory.QueuedResume{
		Session: row.SessionID, Prompt: row.ResumePrompt, IssueUpdated: row.IssueUpdated != 0, Note: row.RetryNote,
		Usage: factory.Usage{
			InputTokens: row.InputTokens, OutputTokens: row.OutputTokens, CacheReadTokens: row.CacheReadTokens,
			CacheCreationTokens: row.CacheCreationTokens,
		},
	}, nil
}

// EarlierSession returns the session of the work item letter-number's latest done main-line run at station, with the
// title and body of that run's issue entry and the station prompt that run stored. It answers false when there is no
// such run, when it ran on another provider or stored no session, or when the work item's latest started main-line run
// is a failed one at station, as a Retry is.
func (s *Store) EarlierSession(ctx context.Context, letter string, number int, station, provider string) (
	factory.EarlierSession, bool, error,
) {
	row, err := New(s.reader).EarlierVisitSession(ctx, EarlierVisitSessionParams{
		Letter: factory.NormalLetter(letter), Number: int64(number), Station: station, Provider: provider,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return factory.EarlierSession{}, false, nil
	}
	if err != nil {
		return factory.EarlierSession{}, false, fmt.Errorf("read earlier session of %s at %s: %w",
			factory.Ref(letter, number), station, err)
	}
	return factory.EarlierSession{
		Session: row.SessionID, Issue: factory.IssueText{Title: row.IssueTitle, Body: row.IssueBody},
		Prompt: row.StationPrompt.String, PromptKnown: row.StationPrompt.Valid,
	}, true, nil
}

func moveToWaitStation(ctx context.Context, q *Queries, runID int64, station string, wait factory.WaitStation,
	at time.Time,
) (
	*factory.Move, int64, error,
) {
	if _, err := q.SetWorkItemStationForRun(ctx, SetWorkItemStationForRunParams{Station: station, ID: runID}); err != nil {
		return nil, 0, fmt.Errorf("set station: %w", err)
	}
	if _, err := q.BumpWorkItemSeqForRun(ctx, runID); err != nil {
		return nil, 0, fmt.Errorf("bump seq: %w", err)
	}
	_, err := q.HoldWorkItemForRun(ctx, HoldWorkItemForRunParams{
		WaitFor: wait.WaitFor, WaitNext: wait.Next, RunID: sql.NullInt64{Int64: runID, Valid: true},
		HeldAt: sql.NullString{String: formatPreciseTime(at), Valid: true},
	})
	if err != nil {
		return nil, 0, fmt.Errorf("hold: %w", err)
	}
	seq, err := q.BumpWorkItemSeqForRun(ctx, runID)
	if err != nil {
		return nil, 0, fmt.Errorf("bump seq: %w", err)
	}
	return &factory.Move{Station: station}, seq, nil
}
