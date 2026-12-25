package run

import (
	"context"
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

// FactoryEventKind is what happened to the whole factory.
type FactoryEventKind string

// The kinds of factory event.
const (
	FactoryPaused  FactoryEventKind = "paused"
	FactoryResumed FactoryEventKind = "resumed"
)

// FactoryEvent is a pause or resume of the whole factory at At, by the connection named Connection, for Reason.
type FactoryEvent struct {
	At         time.Time
	Kind       FactoryEventKind
	Connection string
	Reason     string
}

// Pause holds the runner's queued work from at on, for reason given by the connection named connection: runs already
// going finish, with the agents they spawn, but no queued main-line run starts until Resume. The pause is kept only in
// memory, so a new Runner is not paused; its FactoryEvent is stored first, and a store that fails leaves the runner as
// it was. A paused runner answers ErrAlreadyPaused, keeps its pause and stores nothing.
// Pause first waits for every Admit already admitting to return.
func (r *Runner) Pause(ctx context.Context, at time.Time, connection, reason string) error {
	r.admit.Lock()
	defer r.admit.Unlock()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pause != nil {
		return fmt.Errorf("pause: %w", ErrAlreadyPaused)
	}
	e := FactoryEvent{At: at.UTC(), Kind: FactoryPaused, Connection: connection, Reason: reason}
	if err := r.Store.AddFactoryEvent(ctx, e); err != nil {
		return fmt.Errorf("pause: %w", err)
	}
	r.pause = &Pause{Since: e.At, Connection: connection, Reason: reason}
	return nil
}

// Resume ends the pause at at, for reason given by the connection named connection, returns the pause it ended, and
// wakes the runner, so the held work starts at once. Its FactoryEvent is stored first, and a store that fails keeps the
// pause. A runner that is not paused answers ErrNotPaused and stores nothing.
func (r *Runner) Resume(ctx context.Context, at time.Time, connection, reason string) (Pause, error) {
	ended, err := r.endPause(ctx, at, connection, reason)
	if err != nil {
		return Pause{}, err
	}
	r.Wake()
	return ended, nil
}

func (r *Runner) endPause(ctx context.Context, at time.Time, connection, reason string) (Pause, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pause == nil {
		return Pause{}, fmt.Errorf("resume: %w", ErrNotPaused)
	}
	e := FactoryEvent{At: at.UTC(), Kind: FactoryResumed, Connection: connection, Reason: reason}
	if err := r.Store.AddFactoryEvent(ctx, e); err != nil {
		return Pause{}, fmt.Errorf("resume: %w", err)
	}
	ended := *r.pause
	r.pause = nil
	return ended, nil
}

// Admit calls start, which writes the start of main-line work to the store, unless the runner is paused, and reports
// whether it did. Pause waits for a start already called to return, so after Pause no admitted work is still being
// written and none is admitted until Resume. start must not call Admit or Pause, nor wait on claude or git, and waits on
// GitHub for at most one write, as Pause waits for it.
func (r *Runner) Admit(start func() error) (bool, error) {
	r.admit.RLock()
	defer r.admit.RUnlock()
	if _, paused := r.Paused(); paused {
		return false, nil
	}
	return true, start()
}

// admitUnlessSpawned calls start through Admit for main-line work, and at once for a spawned run, whose spawner's
// agent is still running and finishes during a pause.
func (r *Runner) admitUnlessSpawned(spawn *QueuedSpawn, start func() error) (bool, error) {
	if spawn != nil {
		return true, start()
	}
	return r.Admit(start)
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
