package github

import (
	"cmp"
	"context"
	"errors"
	"time"
)

// DefaultLookDelay is the wait between two looks for what a write whose answer was lost made.
const DefaultLookDelay = 3 * time.Second

// lookWindow bounds LookFor, its looks and waits together: GitHub can show a write it took only some seconds later.
const lookWindow = 30 * time.Second

// LookFor calls look, with delay between two calls (zero means DefaultLookDelay), until it finds what a write whose
// answer was lost made, for at most 30 seconds in all. It looks once when delay is no shorter than that. A look that
// fails is tried again. The error is ctx's once ctx ends, otherwise that of the last look the 30 seconds did not cut
// short, or of the only look.
func LookFor(ctx context.Context, delay time.Duration, look func(context.Context) (bool, error)) (bool, error) {
	delay = cmp.Or(delay, DefaultLookDelay)
	end := time.Now().Add(lookWindow)
	window, cancel := context.WithDeadline(ctx, end)
	defer cancel()
	var last error
	for first := true; ; first = false {
		found, err := look(window)
		switch {
		case found && err == nil:
			return true, nil
		case ctx.Err() != nil:
			return false, errors.Join(ctx.Err(), err)
		case first || window.Err() == nil:
			last = err
		}
		if time.Until(end) <= delay {
			return false, last
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return false, errors.Join(ctx.Err(), last)
		case <-timer.C:
		}
	}
}

// outcomeUnknown reports whether err is a write whose answer was lost after it went out, so GitHub may have done it.
func outcomeUnknown(err error) bool {
	var unknown interface{ OutcomeUnknown() bool }
	return errors.As(err, &unknown) && unknown.OutcomeUnknown()
}
