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
