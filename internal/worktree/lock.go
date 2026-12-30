package worktree

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// cloneLocks holds a one-slot chan struct{} per clone path, serialising the git calls that move a clone's refs.
var cloneLocks sync.Map

// ErrCloneBusy is LockClone's answer when its context ended while another run held the clone: nothing was done.
var ErrCloneBusy = errors.New("waited for another run's git calls in the clone")

// LockClone waits for clone's slot in cloneLocks and returns its release, or ErrCloneBusy when ctx ends first.
func LockClone(ctx context.Context, clone string) (func(), error) {
	held, _ := cloneLocks.LoadOrStore(clone, make(chan struct{}, 1))
	lock, ok := held.(chan struct{})
	if !ok {
		panic(fmt.Sprintf("cloneLocks holds %T for %s, want chan struct{}", held, clone))
	}
	select {
	case lock <- struct{}{}:
		return func() { <-lock }, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("%w: %w", ErrCloneBusy, context.Cause(ctx))
	}
}

// CloneBusy reports whether clone's slot in cloneLocks is held now, without waiting for it.
func CloneBusy(clone string) bool {
	held, ok := cloneLocks.Load(clone)
	if !ok {
		return false
	}
	lock, ok := held.(chan struct{})
	if !ok {
		panic(fmt.Sprintf("cloneLocks holds %T for %s, want chan struct{}", held, clone))
	}
	select {
	case lock <- struct{}{}:
		<-lock
		return false
	default:
		return true
	}
}

// LockCloneWithin is LockClone waiting at most limit, even after ctx is done. Cleanup that gets ErrCloneBusy runs
// without the lock: a leftover worktree or processes are worse than a spawn's read failing.
func LockCloneWithin(ctx context.Context, clone string, limit time.Duration) (func(), error) {
	lockCtx, cancel := removeLimitContext(ctx, limit)
	defer cancel()
	return LockClone(lockCtx, clone)
}

// removeLimitContext is ctx without its cancel, ended after limit.
func removeLimitContext(ctx context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), limit)
}

// boundedGit runs git in dir within limit, even after ctx is done.
func boundedGit(ctx context.Context, limit time.Duration, dir string, args ...string) (string, error) {
	ctx, cancel := removeLimitContext(ctx, limit)
	defer cancel()
	return Git(ctx, dir, args...)
}
