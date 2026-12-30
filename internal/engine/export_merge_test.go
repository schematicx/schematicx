package engine

import (
	"context"
	"sync"
	"time"
)

// GitHubRequestsTimeOutOnCall has each GitHub request merge_pr makes wait with no timeout of its own, and returns
// timeOut, which ends every such request started before it as timed out.
func (r *Engine) GitHubRequestsTimeOutOnCall() (timeOut func()) {
	var mu sync.Mutex
	var live []context.CancelCauseFunc
	r.exchangeTimeout = func(ctx context.Context, _ time.Duration) context.Context {
		ctx, cancel := context.WithCancelCause(ctx)
		mu.Lock()
		defer mu.Unlock()
		live = append(live, cancel)
		return ctx
	}
	return func() {
		mu.Lock()
		defer mu.Unlock()
		for _, cancel := range live {
			cancel(context.DeadlineExceeded)
		}
		live = nil
	}
}

// MergeBudgetRunsOutOnCall has merge_pr's time budget run out only once spend is called, not with time.
func (r *Engine) MergeBudgetRunsOutOnCall() (spend func()) {
	var mu sync.Mutex
	var live []func()
	r.mergeBudget = func(ctx context.Context, _ time.Duration, cause error) (context.Context, context.CancelFunc) {
		ctx, cancel := context.WithCancelCause(ctx)
		mu.Lock()
		defer mu.Unlock()
		live = append(live, func() { cancel(cause) })
		return ctx, func() { cancel(context.Canceled) }
	}
	return func() {
		mu.Lock()
		defer mu.Unlock()
		for _, spend := range live {
			spend()
		}
		live = nil
	}
}
