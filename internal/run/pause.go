package run

import (
	"errors"
	"fmt"
	"time"
)

// ErrAlreadyPaused is Pause's answer for a runner that is paused already.
var ErrAlreadyPaused = errors.New("the factory is already paused")

// ErrNotPaused is Resume's answer for a runner that is not paused.
var ErrNotPaused = errors.New("the factory is not paused")

// Pause is why and since when a runner holds its queued work: Since, by the connection named Connection, for Reason.
type Pause struct {
	Since      time.Time
	Connection string
	Reason     string
}

// Pause holds the runner's queued work from at on, for reason given by the connection named connection: runs already
// going finish, with the agents they spawn, but no queued main-line run starts until Resume. The pause is kept only in
// memory, so a new Runner is not paused. A paused runner answers ErrAlreadyPaused and keeps its pause.
func (r *Runner) Pause(at time.Time, connection, reason string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pause != nil {
		return fmt.Errorf("pause: %w", ErrAlreadyPaused)
	}
	r.pause = &Pause{Since: at.UTC(), Connection: connection, Reason: reason}
	return nil
}

// Resume ends the pause and wakes the runner, so the held work starts at once. A runner that is not paused answers
// ErrNotPaused.
func (r *Runner) Resume() error {
	r.mu.Lock()
	paused := r.pause != nil
	r.pause = nil
	r.mu.Unlock()
	if !paused {
		return fmt.Errorf("resume: %w", ErrNotPaused)
	}
	r.Wake()
	return nil
}

// Paused returns the runner's pause and true while it is paused.
func (r *Runner) Paused() (Pause, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pause == nil {
		return Pause{}, false
	}
	return *r.pause, true
}
