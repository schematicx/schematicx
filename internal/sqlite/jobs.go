package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
)

// CreateJob stores an untaken job for a turn of run runID, request being the turn's request as JSON, and returns its
// id.
func (s *Store) CreateJob(ctx context.Context, runID int64, request []byte, at time.Time) (int64, error) {
	id, err := New(s.writer).CreateJob(ctx, CreateJobParams{RunID: runID, Request: string(request), CreatedAt: formatTime(at)})
	if err != nil {
		return 0, fmt.Errorf("create job of run %d: %w", runID, err)
	}
	return id, nil
}

// TakeJob gives the oldest untaken turn of one of the runs runIDs to holder until leaseUntil and returns it, or false
// when there is none.
func (s *Store) TakeJob(ctx context.Context, holder string, runIDs []int64, leaseUntil time.Time) (factory.Job, bool,
	error,
) {
	if len(runIDs) == 0 {
		return factory.Job{}, false, nil
	}
	row, err := New(s.writer).TakeJob(ctx, TakeJobParams{
		Holder: holder, LeaseUntil: formatLease(leaseUntil), RunIds: runIDs,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return factory.Job{}, false, nil
	}
	if err != nil {
		return factory.Job{}, false, fmt.Errorf("take a job for %s: %w", holder, err)
	}
	return factory.Job{
		ID: row.ID, RunID: row.RunID, Kind: factory.JobTurn, Request: []byte(row.Request), Holder: holder,
		LeaseUntil: leaseUntil.UTC(),
	}, true, nil
}

// Job returns the job id, or ErrNotFound.
func (s *Store) Job(ctx context.Context, id int64) (factory.Job, error) {
	j, err := New(s.reader).GetJob(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		return factory.Job{}, fmt.Errorf("read job %d: %w", id, err)
	}
	return jobOf(j), nil
}

// JobsOfRun returns the jobs of run runID, oldest first.
func (s *Store) JobsOfRun(ctx context.Context, runID int64) ([]factory.Job, error) {
	rows, err := New(s.reader).ListJobsOfRun(ctx, runID)
	if err != nil {
		return nil, fmt.Errorf("list jobs of run %d: %w", runID, err)
	}
	jobs := make([]factory.Job, 0, len(rows))
	for _, j := range rows {
		jobs = append(jobs, jobOf(j))
	}
	return jobs, nil
}

// ExtendJobLease moves the lease of the job jobID to until when holder holds it and it has not ended, and reports
// whether it did.
func (s *Store) ExtendJobLease(ctx context.Context, jobID int64, holder string, until time.Time) (bool, error) {
	n, err := New(s.writer).ExtendJobLease(ctx, ExtendJobLeaseParams{
		LeaseUntil: formatLease(until), ID: jobID, Holder: holder,
	})
	if err != nil {
		return false, fmt.Errorf("extend the lease of job %d: %w", jobID, err)
	}
	return n == 1, nil
}

// EndUnendedJobs marks every job that has not ended as ended, taken or not.
func (s *Store) EndUnendedJobs(ctx context.Context) error {
	if err := New(s.writer).EndUnendedJobs(ctx); err != nil {
		return fmt.Errorf("end unended jobs: %w", err)
	}
	return nil
}

// UntakeJob gives back the job id that holder took and that has not ended, so the next take may get it.
func (s *Store) UntakeJob(ctx context.Context, id int64, holder string) error {
	if err := New(s.writer).UntakeJob(ctx, UntakeJobParams{ID: id, Holder: holder}); err != nil {
		return fmt.Errorf("give back job %d of %s: %w", id, holder, err)
	}
	return nil
}

// EndJob marks the job id ended, so no runner takes it and no report is stored on it.
func (s *Store) EndJob(ctx context.Context, id int64) error {
	if err := New(s.writer).EndJob(ctx, id); err != nil {
		return fmt.Errorf("end job %d: %w", id, err)
	}
	return nil
}

// StoreJobReport stores report number of the job jobID that holder holds, in one change: session as the run's session
// unless it is "" or the run has one, entries as the run's entries in order, an answer entry as the answer of its call
// in the run's latest tools entry holding it, and number as the job's last report;
// the last report also ends the job. A number at or below the last report stored is confirmed and stores nothing; a
// higher one than the next is refused with the next. A new report from a runner that is not the job's holder, or on a
// job that has ended, answers factory.ErrJobRefused.
func (s *Store) StoreJobReport(ctx context.Context, jobID int64, holder string, number int64, entries []factory.Entry,
	session string, last bool,
) (factory.JobReceipt, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return factory.JobReceipt{}, fmt.Errorf("store report %d of job %d: %w", number, jobID, err)
	}
	receipt, err := storeJobReport(ctx, New(tx), jobID, holder, number, entries, session, last)
	if err != nil {
		return factory.JobReceipt{}, errors.Join(fmt.Errorf("store report %d of job %d: %w", number, jobID, err),
			tx.Rollback())
	}
	if !receipt.Stored {
		return receipt, tx.Rollback()
	}
	if err := tx.Commit(); err != nil {
		return factory.JobReceipt{}, fmt.Errorf("store report %d of job %d: commit: %w", number, jobID, err)
	}
	return receipt, nil
}

func storeJobReport(ctx context.Context, q *Queries, jobID int64, holder string, number int64, entries []factory.Entry,
	session string, last bool,
) (factory.JobReceipt, error) {
	j, err := q.GetJob(ctx, jobID)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		return factory.JobReceipt{}, err
	}
	if j.Holder == "" || j.Holder != holder {
		return factory.JobReceipt{}, fmt.Errorf("%w: held by %q, not %q", factory.ErrJobRefused, j.Holder, holder)
	}
	switch {
	case number <= j.LastReport:
		return factory.JobReceipt{}, nil
	case j.Ended != 0:
		return factory.JobReceipt{}, fmt.Errorf("%w: the job has ended", factory.ErrJobRefused)
	case number > j.LastReport+1:
		return factory.JobReceipt{Expected: j.LastReport + 1}, nil
	}
	if session != "" {
		if err := q.SetRunSession(ctx, SetRunSessionParams{SessionID: session, ID: j.RunID}); err != nil {
			return factory.JobReceipt{}, fmt.Errorf("set session: %w", err)
		}
	}
	seqs := make([]int64, 0, len(entries))
	stored := make([]factory.Entry, 0, len(entries))
	for _, e := range entries {
		if e.Kind == factory.KindAnswer {
			answered, seq, err := answerCall(ctx, q, j.RunID, e)
			if err != nil {
				return factory.JobReceipt{}, fmt.Errorf("answer a call: %w", err)
			}
			seqs = append(seqs, seq)
			stored = append(stored, answered)
			continue
		}
		seq, err := addEntry(ctx, q, j.RunID, e)
		if err != nil {
			return factory.JobReceipt{}, fmt.Errorf("add %s entry: %w", e.Kind, err)
		}
		seqs = append(seqs, seq)
		e.Seq = seq
		stored = append(stored, e)
	}
	if _, err := q.AdvanceJobReport(ctx, AdvanceJobReportParams{Number: number, ID: jobID}); err != nil {
		return factory.JobReceipt{}, fmt.Errorf("advance last report: %w", err)
	}
	if last {
		if err := q.EndJob(ctx, jobID); err != nil {
			return factory.JobReceipt{}, fmt.Errorf("end: %w", err)
		}
	}
	return factory.JobReceipt{Stored: true, Seqs: seqs, Entries: stored}, nil
}

func jobOf(j Job) factory.Job {
	job := factory.Job{
		ID: j.ID, RunID: j.RunID, Kind: factory.JobKind(j.Kind), WorkItem: j.WorkItem, Request: []byte(j.Request),
		Holder: j.Holder, LastReport: j.LastReport, Ended: j.Ended != 0,
	}
	if j.Answer.Valid {
		job.Answer = []byte(j.Answer.String)
	}
	if until, err := time.Parse(time.RFC3339, j.LeaseUntil); err == nil {
		job.LeaseUntil = until
	}
	if deadline, err := time.Parse(time.RFC3339, j.Deadline); err == nil {
		job.Deadline = deadline
	}
	return job
}

// CreateActionJob stores an untaken action of run runID on the work item ref, request being the action's request as
// JSON, answered by deadline at the latest, and returns its id.
func (s *Store) CreateActionJob(ctx context.Context, runID int64, ref string, request []byte, deadline, at time.Time,
) (int64, error) {
	id, err := New(s.writer).CreateActionJob(ctx, CreateActionJobParams{
		RunID: runID, WorkItem: ref, Request: string(request), Deadline: formatLease(deadline), CreatedAt: formatTime(at),
	})
	if err != nil {
		return 0, fmt.Errorf("create action of run %d: %w", runID, err)
	}
	return id, nil
}

// TakeActionJob gives holder the oldest untaken action of one of the work items refs and returns it, or false when
// there is none.
func (s *Store) TakeActionJob(ctx context.Context, holder string, refs []string) (factory.Job, bool, error) {
	if len(refs) == 0 {
		return factory.Job{}, false, nil
	}
	row, err := New(s.writer).TakeActionJob(ctx, TakeActionJobParams{Holder: holder, WorkItems: refs})
	if errors.Is(err, sql.ErrNoRows) {
		return factory.Job{}, false, nil
	}
	if err != nil {
		return factory.Job{}, false, fmt.Errorf("take an action for %s: %w", holder, err)
	}
	job := factory.Job{
		ID: row.ID, RunID: row.RunID, Kind: factory.JobAction, WorkItem: row.WorkItem, Request: []byte(row.Request),
		Holder: holder,
	}
	if deadline, err := time.Parse(time.RFC3339, row.Deadline); err == nil {
		job.Deadline = deadline
	}
	return job, true, nil
}

// AnswerActionJob stores answer, as JSON, as the answer of the action jobID that holder holds and ends it, in one
// change. An action held by another runner, one that has ended or one whose deadline is not after at answers
// factory.ErrJobRefused and stores nothing.
func (s *Store) AnswerActionJob(ctx context.Context, jobID int64, holder string, answer []byte, at time.Time) error {
	n, err := New(s.writer).AnswerActionJob(ctx, AnswerActionJobParams{
		Answer: sql.NullString{String: string(answer), Valid: true}, ID: jobID, Holder: holder, At: formatLease(at),
	})
	if err != nil {
		return fmt.Errorf("answer action %d: %w", jobID, err)
	}
	if n == 0 {
		return fmt.Errorf("answer action %d from %s: %w", jobID, holder, factory.ErrJobRefused)
	}
	return nil
}

// RunEnded reports whether run runID is done or failed, or ErrNotFound.
func (s *Store) RunEnded(ctx context.Context, runID int64) (bool, error) {
	ended, err := New(s.reader).RunEnded(ctx, runID)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		return false, fmt.Errorf("read whether run %d ended: %w", runID, err)
	}
	return ended != 0, nil
}

// formatLease writes a lease end to the millisecond, at a fixed width so that lease ends compare as text.
func formatLease(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000Z07:00")
}

// answerCall sets the answer e on its waiting call in the latest tools entry of run runID holding it and bumps the work
// item's seq. It returns that tools entry, with its own seq, and the new seq. The program's stream gives a call before
// its answer, so an answer whose call is not found is a stream the parser read wrong: it changes nothing and gives a
// zero entry and seq 0.
func answerCall(ctx context.Context, q *Queries, runID int64, e factory.Entry) (factory.Entry, int64, error) {
	var a factory.AnswerData
	if err := json.Unmarshal(e.Data, &a); err != nil {
		return factory.Entry{}, 0, err
	}
	id, err := json.Marshal(a.ID)
	if err != nil {
		return factory.Entry{}, 0, err
	}
	rows, err := q.LatestWaitingToolsEntriesHolding(ctx, LatestWaitingToolsEntriesHoldingParams{RunID: runID, Needle: `"id":` + string(id)})
	if err != nil {
		return factory.Entry{}, 0, err
	}
	for _, row := range rows {
		var d factory.ToolsData
		if err := json.Unmarshal([]byte(row.Data), &d); err != nil {
			return factory.Entry{}, 0, fmt.Errorf("entry %d: %w", row.ID, err)
		}
		i := slices.IndexFunc(d.Tools, func(c factory.ToolCall) bool { return c.ID == a.ID })
		if i < 0 {
			continue
		}
		d.Tools[i].Answer(a)
		data, err := json.Marshal(d)
		if err != nil {
			return factory.Entry{}, 0, err
		}
		at, err := time.Parse(time.RFC3339, row.CreatedAt)
		if err != nil {
			return factory.Entry{}, 0, fmt.Errorf("entry %d created_at %q: %w", row.ID, row.CreatedAt, err)
		}
		if err := q.SetRunEntryData(ctx, SetRunEntryDataParams{Data: string(data), ID: row.ID}); err != nil {
			return factory.Entry{}, 0, err
		}
		seq, err := q.BumpWorkItemSeqForRun(ctx, runID)
		if errors.Is(err, sql.ErrNoRows) {
			err = ErrNotFound
		}
		if err != nil {
			return factory.Entry{}, 0, fmt.Errorf("bump seq: %w", err)
		}
		return factory.Entry{Seq: row.Seq, Kind: factory.KindTools, Data: data, At: at}, seq, nil
	}
	return factory.Entry{}, 0, nil
}

// ListRunsWithWaitingCalls gives the runs, whatever their status, with a call still waiting for its answer.
func (s *Store) ListRunsWithWaitingCalls(ctx context.Context) ([]int64, error) {
	ids, err := New(s.reader).ListRunsWithWaitingCalls(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the runs with waiting calls: %w", err)
	}
	return ids, nil
}

// AnswerWaitingCalls fails every call of run runID still waiting for its answer, with detail, in one change, for a
// turn whose program's answers can no longer come. Each tools entry it changes gets a new seq of its work item; it
// returns the changed entries, each with its own seq, and those new seqs, in order.
func (s *Store) AnswerWaitingCalls(ctx context.Context, runID int64, detail string) ([]factory.Entry, []int64, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("answer the waiting calls of run %d: %w", runID, err)
	}
	entries, seqs, err := answerWaitingCalls(ctx, New(tx), runID, detail)
	if err != nil {
		return nil, nil, errors.Join(fmt.Errorf("answer the waiting calls of run %d: %w", runID, err), tx.Rollback())
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, fmt.Errorf("answer the waiting calls of run %d: commit: %w", runID, err)
	}
	return entries, seqs, nil
}

func answerWaitingCalls(ctx context.Context, q *Queries, runID int64, detail string) ([]factory.Entry, []int64, error) {
	rows, err := q.WaitingToolsEntries(ctx, runID)
	if err != nil {
		return nil, nil, err
	}
	entries, seqs := make([]factory.Entry, 0, len(rows)), make([]int64, 0, len(rows))
	for _, row := range rows {
		var d factory.ToolsData
		if err := json.Unmarshal([]byte(row.Data), &d); err != nil {
			return nil, nil, fmt.Errorf("entry %d: %w", row.ID, err)
		}
		for i := range d.Tools {
			if d.Tools[i].Waiting {
				d.Tools[i].Answer(factory.AnswerData{ID: d.Tools[i].ID, State: factory.ToolFailed, Detail: detail})
			}
		}
		data, err := json.Marshal(d)
		if err != nil {
			return nil, nil, err
		}
		at, err := time.Parse(time.RFC3339, row.CreatedAt)
		if err != nil {
			return nil, nil, fmt.Errorf("entry %d created_at %q: %w", row.ID, row.CreatedAt, err)
		}
		if err := q.SetRunEntryData(ctx, SetRunEntryDataParams{Data: string(data), ID: row.ID}); err != nil {
			return nil, nil, err
		}
		seq, err := q.BumpWorkItemSeqForRun(ctx, runID)
		if err != nil {
			return nil, nil, fmt.Errorf("bump seq: %w", err)
		}
		entries = append(entries, factory.Entry{Seq: row.Seq, Kind: factory.KindTools, Data: data, At: at})
		seqs = append(seqs, seq)
	}
	return entries, seqs, nil
}
