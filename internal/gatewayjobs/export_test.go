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
