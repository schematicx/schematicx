package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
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

// TakeJob gives the oldest untaken job of one of the runs runIDs to holder until leaseUntil and returns it, or false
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
		ID: row.ID, RunID: row.RunID, Request: []byte(row.Request), Holder: holder, LeaseUntil: leaseUntil.UTC(),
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

// LapsedJobs returns the taken jobs that have not ended and whose lease ended before at, oldest first.
func (s *Store) LapsedJobs(ctx context.Context, at time.Time) ([]factory.Job, error) {
	rows, err := New(s.reader).ListLapsedJobs(ctx, formatLease(at))
	if err != nil {
		return nil, fmt.Errorf("list lapsed jobs: %w", err)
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
	job := factory.Job{
		ID: j.ID, RunID: j.RunID, Request: []byte(j.Request), Holder: j.Holder, LastReport: j.LastReport,
		Ended: j.Ended != 0,
	}
	if until, err := time.Parse(time.RFC3339, j.LeaseUntil); err == nil {
		job.LeaseUntil = until
	}
	return job
}

// formatLease writes a lease end to the millisecond, at a fixed width so that lease ends compare as text.
func formatLease(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000Z07:00")
}
