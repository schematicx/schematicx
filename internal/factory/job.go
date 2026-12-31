package factory

import (
	"errors"
	"time"
)

// ErrJobRefused answers a report on, an extension of or an answer to a job from a runner that is not its holder, or on
// a job that has ended or whose deadline passed.
var ErrJobRefused = errors.New("job refused")

// ErrJobDetached answers a report on or an extension of a job its engine left to its runner as it shuts down: the
// runner sends it again to the engine that starts next.
var ErrJobDetached = errors.New("the engine is shutting down and left the job to its runner")

// NotTakenHeader is set on an engine's 503 for a call it did not carry out because it is stopping, so that the call
// is safe to send again once the engine is back.
const NotTakenHeader = "Schematicx-Not-Taken"

// JobKind is what a job carries out.
type JobKind string

// The kinds of job.
const (
	// JobTurn is one agent turn of a run, which reports its output.
	JobTurn JobKind = "turn"
	// JobAction is one folder or git action asked for by a run, which is answered once.
	JobAction JobKind = "action"
)

// Job is one agent turn or one action of run RunID, handed to a runner: Request is the turn's or action's request as
// JSON. Holder is the runner that took it, "" while untaken, and holds a turn until LeaseUntil unless it extends the
// lease. LastReport is the number of a turn's last report stored, 0 before the first; a turn is Ended once its last
// report is stored or its lease lapsed. An action is of the work item WorkItem, holds its answer as JSON in Answer,
// nil until answered, and is Ended once answered or at Deadline.
type Job struct {
	ID         int64
	RunID      int64
	Kind       JobKind
	WorkItem   string
	Request    []byte
	Answer     []byte
	Deadline   time.Time
	Holder     string
	LeaseUntil time.Time
	LastReport int64
	Ended      bool
}

// JobReceipt is what storing a job's report did. Stored tells the report was stored, with Seqs the work item's seq
// after each of its entries and Entries what each became: the entry with its seq, or for an answer the tools entry
// it answered, with that entry's own seq. An answer whose call was not found has seq 0 and a zero entry. When it was not, Expected is the number the job waits for, or 0 when the report was
// stored before and is confirmed.
type JobReceipt struct {
	Stored   bool
	Seqs     []int64
	Entries  []Entry
	Expected int64
}

// Refused tells that the report came before the one the job waits for.
func (r JobReceipt) Refused() bool { return r.Expected != 0 }

// ResumableJob is a turn job a runner took and that has not ended, of a run that is running: what a restarted engine
// waits on to go on with the run. LastReport is the number of its last stored report.
type ResumableJob struct {
	ID         int64
	RunID      int64
	Holder     string
	LastReport int64
	Request    []byte
}
