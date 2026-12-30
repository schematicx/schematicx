package gatewayjobs

import "context"

// AwaitOnBoard waits until n jobs wait on b to be taken, or ctx ends, and reports whether they did.
func AwaitOnBoard(ctx context.Context, b *Board, n int) bool {
	for {
		b.mu.Lock()
		waiting, changed := len(b.waiting), b.changed
		b.mu.Unlock()
		if waiting >= n {
			return true
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return false
		}
	}
}

// FoundNone is closed once a take next finds no job on b to hand out, and so waits for one.
func FoundNone(b *Board) <-chan struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.foundNone == nil {
		b.foundNone = make(chan struct{})
	}
	return b.foundNone
}

// WantedWaits is closed once a wanted call next finds its job on b still wanted, and so waits for a change.
func WantedWaits(b *Board) <-chan struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.wantedWaits == nil {
		b.wantedWaits = make(chan struct{})
	}
	return b.wantedWaits
}
