package httpapi

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/runner"
)

// StoppingText answers each call an engine did not take because it is stopping.
const StoppingText = "the engine is stopping and did not take the call; send it again once the engine is back"

// CutText answers a tool call that failed after its context ended, which may have been carried out.
const CutText = "the engine stopped while it carried out the call, which may have been carried out"

// cutWait is how long Close still waits, after it ended the calls under way, for their handlers to return.
const cutWait = time.Second

// Gate lets calls through to the handlers it wraps until it is closed, and from then on answers each new call at once
// with WriteStopping. A call it let in always gives its handler's own answer. A call Through lets in always goes in,
// and Close does not wait for it.
type Gate struct {
	// Through reports whether a call goes in whether the gate is closed or not; nil lets none in that way.
	Through func(*http.Request) bool
	// Long reports whether a call may only be waiting, such as an event stream or a held take: Close ends its context at
	// once, for its handler to stop waiting and answer, and does not wait for it. nil makes no call long.
	Long func(*http.Request) bool

	mu     sync.Mutex
	closed bool
	calls  map[*gateCall]struct{}
	taken  sync.WaitGroup
}

// gateCall is one call the gate let in, and how to end its context.
type gateCall struct {
	cancel context.CancelFunc
	long   bool
}

// Wrap serves h behind the gate.
func (g *Gate) Wrap(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if g.Through != nil && g.Through(r) {
			h.ServeHTTP(w, r)
			return
		}
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		call := &gateCall{cancel: cancel, long: g.Long != nil && g.Long(r)}
		if !g.admit(call) {
			WriteStopping(w)
			return
		}
		defer g.leave(call)
		h.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (g *Gate) admit(call *gateCall) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return false
	}
	if g.calls == nil {
		g.calls = map[*gateCall]struct{}{}
	}
	g.calls[call] = struct{}{}
	if !call.long {
		g.taken.Add(1)
	}
	return true
}

func (g *Gate) leave(call *gateCall) {
	g.mu.Lock()
	delete(g.calls, call)
	g.mu.Unlock()
	if !call.long {
		g.taken.Done()
	}
}

// Close closes the gate, ends the contexts of the long calls under way at once and waits until the other calls it let
// in before end, or ctx does. Then it ends the contexts of those still under way, and returns once their handlers have
// returned too, or a second later.
func (g *Gate) Close(ctx context.Context) {
	g.mu.Lock()
	g.closed = true
	for call := range g.calls {
		if call.long {
			call.cancel()
		}
	}
	g.mu.Unlock()
	ended := make(chan struct{})
	go func() {
		g.taken.Wait()
		close(ended)
	}()
	select {
	case <-ended:
		return
	case <-ctx.Done():
	}
	g.mu.Lock()
	for call := range g.calls {
		call.cancel()
	}
	g.mu.Unlock()
	select {
	case <-ended:
	case <-time.After(cutWait):
	}
}

// LongCall reports whether r is a call that stays open for long and may be sent again unchanged: an event stream of
// the app, a runner's held take of a job or an action, which its number makes safe to send again, or its held extension
// of a job's lease, which only moves the lease.
func LongCall(r *http.Request) bool {
	switch {
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/work-items/"):
		return strings.HasSuffix(r.URL.Path, "/events") || r.URL.Path == "/api/work-items/stream"
	case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, runner.ProtocolPath):
		rest := strings.TrimPrefix(r.URL.Path, runner.ProtocolPath)
		return rest == "jobs/take" || rest == "actions/take" ||
			strings.HasPrefix(rest, "jobs/") && strings.HasSuffix(rest, "/extend")
	}
	return false
}

// WriteStopping answers 503 with factory.NotTakenHeader for a call the engine did not take because it is stopping.
func WriteStopping(w http.ResponseWriter) {
	w.Header().Set(factory.NotTakenHeader, "stopping")
	writeRunnerError(w, http.StatusServiceUnavailable, StoppingText)
}

// WriteCut answers 503 without factory.NotTakenHeader for a tool call that failed after its context ended, so that a
// runner's relay tells the agent it may have been carried out rather than sending it again.
func WriteCut(w http.ResponseWriter) {
	writeRunnerError(w, http.StatusServiceUnavailable, CutText)
}
