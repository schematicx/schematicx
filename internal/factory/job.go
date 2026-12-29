package factory

import (
	"errors"
	"time"
)

// ErrJobRefused answers a report on or an extension of a job from a runner that is not its holder, or on a job that
// has ended.
var ErrJobRefused = errors.New("job refused")

// Job is one agent turn of run RunID, handed to a runner: Request is the turn's request as JSON. Holder is the runner
// that took it, "" while untaken, and holds it until LeaseUntil unless it extends the lease. LastReport is the number
// of the last report stored, 0 before the first; the job is Ended once its last report is stored or its lease lapsed.
type Job struct {
	ID         int64
	RunID      int64
	Request    []byte
	Holder     string
	LeaseUntil time.Time
	LastReport int64
	Ended      bool
}

// JobReceipt is what storing a job's report did. Stored tells the report was stored, with Seqs the work item's seq
// after each of its entries. When it was not, Expected is the number the job waits for, or 0 when the report was
// stored before and is confirmed.
type JobReceipt struct {
	Stored   bool
	Seqs     []int64
	Expected int64
}

// Refused tells that the report came before the one the job waits for.
func (r JobReceipt) Refused() bool { return r.Expected != 0 }
