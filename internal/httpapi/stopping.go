package httpapi

import (
	"context"
	"net/http"
	"sync"

	"github.com/schematicx/schematicx/internal/factory"
)

// StoppingText answers each call an engine did not take because it is stopping.
const StoppingText = "the engine is stopping and did not take the call; send it again once the engine is back"

// Gate lets calls through to the handlers it wraps until it is closed, and from then on answers each new call at once
// with WriteStopping. A call Through lets in always goes in, and Close does not wait for it.
type Gate struct {
	// Through reports whether a call goes in whether the gate is closed or not; nil lets none in that way.
	Through func(*http.Request) bool

	mu     sync.Mutex
	closed bool
	taken  sync.WaitGroup
}

// Wrap serves h behind the gate.
func (g *Gate) Wrap(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if g.Through != nil && g.Through(r) {
			h.ServeHTTP(w, r)
			return
		}
		g.mu.Lock()
		closed := g.closed
		if !closed {
			g.taken.Add(1)
		}
		g.mu.Unlock()
		if closed {
			WriteStopping(w)
			return
		}
		defer g.taken.Done()
		h.ServeHTTP(w, r)
	})
}

// Close closes the gate and waits until the calls it let in before end, or ctx does.
func (g *Gate) Close(ctx context.Context) {
	g.mu.Lock()
	g.closed = true
	g.mu.Unlock()
	ended := make(chan struct{})
	go func() {
		g.taken.Wait()
		close(ended)
	}()
	select {
	case <-ended:
	case <-ctx.Done():
	}
}

// WriteStopping answers 503 with factory.NotTakenHeader for a call the engine did not take because it is stopping.
func WriteStopping(w http.ResponseWriter) {
	w.Header().Set(factory.NotTakenHeader, "stopping")
	writeRunnerError(w, http.StatusServiceUnavailable, StoppingText)
}
