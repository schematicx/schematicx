package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
)

// ErrNotHolder answers a report on a job that another runner holds, or that no runner took.
var ErrNotHolder = errors.New("not the job's holder")

// CreateJob stores an untaken job for a turn of run runID, request being the turn's request as JSON, and returns its
// id.
func (s *Store) CreateJob(ctx context.Context, runID int64, request []byte, at time.Time) (int64, error) {
	id, err := New(s.writer).CreateJob(ctx, CreateJobParams{RunID: runID, Request: string(request), CreatedAt: formatTime(at)})
	if err != nil {
		return 0, fmt.Errorf("create job of run %d: %w", runID, err)
	}
	return id, nil
}

// TakeJob gives the oldest untaken job to holder until leaseUntil and returns it, or false when there is none.
func (s *Store) TakeJob(ctx context.Context, holder string, leaseUntil time.Time) (factory.Job, bool, error) {
	row, err := New(s.writer).TakeJob(ctx, TakeJobParams{Holder: holder, LeaseUntil: formatTime(leaseUntil)})
	if errors.Is(err, sql.ErrNoRows) {
		return factory.Job{}, false, nil
	}
	if err != nil {
		return factory.Job{}, false, fmt.Errorf("take a job for %s: %w", holder, err)
	}
	return factory.Job{ID: row.ID, RunID: row.RunID, Request: []byte(row.Request), Holder: holder}, true, nil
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

// EndJob marks the job id ended, so no runner takes it and no report is stored on it.
func (s *Store) EndJob(ctx context.Context, id int64) error {
	if err := New(s.writer).EndJob(ctx, id); err != nil {
		return fmt.Errorf("end job %d: %w", id, err)
	}
	return nil
}

// StoreJobReport stores report number of the job jobID that holder holds, in one change: session as the run's session
// unless it is "" or the run has one, entries as the run's entries in order, and number as the job's last report;
// the last report also ends the job. A number at or below the last report stored is confirmed and stores nothing; a
// higher one than the next is refused with the next. A job another holder holds answers ErrNotHolder.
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
		return factory.JobReceipt{}, fmt.Errorf("%w: held by %q, not %q", ErrNotHolder, j.Holder, holder)
	}
	switch {
	case number <= j.LastReport:
		return factory.JobReceipt{}, nil
	case number > j.LastReport+1 || j.Ended != 0:
		return factory.JobReceipt{Expected: j.LastReport + 1}, nil
	}
	if session != "" {
		if err := q.SetRunSession(ctx, SetRunSessionParams{SessionID: session, ID: j.RunID}); err != nil {
			return factory.JobReceipt{}, fmt.Errorf("set session: %w", err)
		}
	}
	seqs := make([]int64, 0, len(entries))
	for _, e := range entries {
		seq, err := addEntry(ctx, q, j.RunID, e)
		if err != nil {
			return factory.JobReceipt{}, fmt.Errorf("add %s entry: %w", e.Kind, err)
		}
		seqs = append(seqs, seq)
	}
	if _, err := q.AdvanceJobReport(ctx, AdvanceJobReportParams{Number: number, ID: jobID}); err != nil {
		return factory.JobReceipt{}, fmt.Errorf("advance last report: %w", err)
	}
	if last {
		if err := q.EndJob(ctx, jobID); err != nil {
			return factory.JobReceipt{}, fmt.Errorf("end: %w", err)
		}
	}
	return factory.JobReceipt{Stored: true, Seqs: seqs}, nil
}

func jobOf(j Job) factory.Job {
	return factory.Job{
		ID: j.ID, RunID: j.RunID, Request: []byte(j.Request), Holder: j.Holder, LastReport: j.LastReport,
		Ended: j.Ended != 0,
	}
}
