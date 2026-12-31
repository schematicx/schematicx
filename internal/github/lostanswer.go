package github

import (
	"cmp"
	"context"
	"errors"
	"time"
)

// DefaultLookDelay is the wait between two looks for what a write whose answer was lost made.
const DefaultLookDelay = 3 * time.Second

// lostAnswerLooks is how often LookFor looks: GitHub can show a write it took only some seconds later.
const lostAnswerLooks = 6

// LookFor calls look, up to six times with delay between two calls (zero means DefaultLookDelay), until it finds what
// a write whose answer was lost made. A look that fails is tried again, unless it timed out; the error is the last
// look's, or ctx's once ctx ends.
func LookFor(ctx context.Context, delay time.Duration, look func(context.Context) (bool, error)) (bool, error) {
	for n := 1; ; n++ {
		found, err := look(ctx)
		if found && err == nil {
			return true, nil
		}
		if n == lostAnswerLooks || errors.Is(err, context.DeadlineExceeded) {
			return false, err
		}
		timer := time.NewTimer(cmp.Or(delay, DefaultLookDelay))
		select {
		case <-ctx.Done():
			timer.Stop()
			return false, errors.Join(ctx.Err(), err)
		case <-timer.C:
		}
	}
}

// outcomeUnknown reports whether err is a write whose answer was lost after it went out, so GitHub may have done it.
func outcomeUnknown(err error) bool {
	var unknown interface{ OutcomeUnknown() bool }
	return errors.As(err, &unknown) && unknown.OutcomeUnknown()
}
