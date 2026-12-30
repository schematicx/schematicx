package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
)

// DefaultMaxHeldReports is how many of a turn's reports Local holds unconfirmed when its MaxHeldReports is zero.
const DefaultMaxHeldReports = 10000

// spool holds the reports of one job, numbered from 1, as numbered JSON files in its folder until the engine
// confirms them, so a turn goes on while the engine is away without keeping its output in memory. It keeps nothing
// across a runner's restart: opening a job's spool removes what an earlier start left in it.
type spool struct {
	dir string

	mu sync.Mutex
	// first is the lowest report held, last the last added; none is held when first > last.
	first, last int64
	// closed is that no report is added any more: the end was added, or a report was replaced by the turn's end.
	closed bool
	// unwritten are the reports whose file could not be written, kept here so none is lost.
	unwritten map[int64]report
	// ready holds a token while a report was added or the spool closed since wait last looked.
	ready chan struct{}
}

// heldReport is a report's shape in its file.
type heldReport struct {
	Outputs []Output `json:",omitempty"`
	Session string   `json:",omitempty"`
	End     *TurnEnd `json:",omitempty"`
}

func openSpool(root string, jobID int64) (*spool, error) {
	dir := filepath.Join(root, strconv.FormatInt(jobID, 10))
	if err := os.RemoveAll(dir); err != nil {
		return nil, fmt.Errorf("clear the held reports of job %d: %w", jobID, err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("make the folder of job %d's held reports: %w", jobID, err)
	}
	return &spool{dir: dir, first: 1, unwritten: map[int64]report{}, ready: make(chan struct{}, 1)}, nil
}

// add holds r as the next report and answers how many are held. It holds r even when its file cannot be written,
// answering that error too. A report added once the spool closed is ignored.
func (s *spool) add(r report) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return s.held(), nil
	}
	s.last++
	s.closed = r.end != nil
	err := s.write(s.last, r)
	s.signal()
	return s.held(), err
}

func (s *spool) held() int { return int(s.last - s.first + 1) }

func (s *spool) write(number int64, r report) error {
	data, err := json.Marshal(heldReport{Outputs: r.outputs, Session: r.session, End: r.end})
	if err == nil {
		err = os.WriteFile(s.path(number), data, 0o600)
	}
	if err != nil {
		s.unwritten[number] = r
		return fmt.Errorf("hold report %d: %w", number, err)
	}
	delete(s.unwritten, number)
	return nil
}

func (s *spool) path(number int64) string {
	return filepath.Join(s.dir, strconv.FormatInt(number, 10)+".json")
}

func (s *spool) signal() {
	select {
	case s.ready <- struct{}{}:
	default:
	}
}

// wait waits for report number to be added and gives it, or answers false once ctx ended or the spool closed
// before it.
func (s *spool) wait(ctx context.Context, number int64) (report, bool, error) {
	for {
		s.mu.Lock()
		added, closed := number <= s.last, s.closed
		s.mu.Unlock()
		if added {
			r, err := s.get(number)
			return r, err == nil, err
		}
		if closed {
			return report{}, false, nil
		}
		select {
		case <-s.ready:
		case <-ctx.Done():
			return report{}, false, nil
		}
	}
}

// waitClosed waits for the spool to close and answers the number of its last report.
func (s *spool) waitClosed() int64 {
	for {
		s.mu.Lock()
		last, closed := s.last, s.closed
		s.mu.Unlock()
		if closed {
			return last
		}
		<-s.ready
	}
}

// lastNumber is the number of the last report added.
func (s *spool) lastNumber() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.last
}

// get gives held report number.
func (s *spool) get(number int64) (report, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if number < s.first || number > s.last {
		return report{}, fmt.Errorf("report %d is not held", number)
	}
	if r, ok := s.unwritten[number]; ok {
		return r, nil
	}
	data, err := os.ReadFile(s.path(number))
	if err != nil {
		return report{}, fmt.Errorf("read held report %d: %w", number, err)
	}
	var h heldReport
	if err := json.Unmarshal(data, &h); err != nil {
		return report{}, fmt.Errorf("read held report %d: %w", number, err)
	}
	return report{outputs: h.Outputs, session: h.Session, end: h.End}, nil
}

// replace holds r as report number in place of the one there, drops every report after it and closes the spool.
func (s *spool) replace(number int64, r report) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var errs []error
	for n := number + 1; n <= s.last; n++ {
		errs = append(errs, s.remove(n))
	}
	s.last, s.closed = number, true
	errs = append(errs, s.write(number, r))
	s.signal()
	return errors.Join(errs...)
}

// confirm drops every report up to number, which the engine has stored. A file it cannot remove is left for close.
func (s *spool) confirm(number int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for ; s.first <= number && s.first <= s.last; s.first++ {
		_ = s.remove(s.first)
	}
}

func (s *spool) remove(number int64) error {
	delete(s.unwritten, number)
	if err := os.Remove(s.path(number)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("drop held report %d: %w", number, err)
	}
	return nil
}

// close removes the spool's folder with whatever it still holds.
func (s *spool) close() error {
	if err := os.RemoveAll(s.dir); err != nil {
		return fmt.Errorf("remove the held reports: %w", err)
	}
	return nil
}
