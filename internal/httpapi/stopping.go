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

// CutText answers a call the engine stopped before it had answered it, which may have been carried out.
const CutText = "the engine stopped while it carried out the call, which may have been carried out"

// cutWait is how long Close still waits, after it ended the calls under way, for their handlers to return.
const cutWait = time.Second

// Gate lets calls through to the handlers it wraps until it is closed, and from then on answers each new call at once
// with WriteStopping. A call Through lets in always goes in, and Close does not wait for it.
type Gate struct {
	// Through reports whether a call goes in whether the gate is closed or not; nil lets none in that way.
	Through func(*http.Request) bool
	// Long reports whether a call may stay open for long and may be sent again unchanged, such as an event stream or a
	// held take: Close ends it at once instead of waiting for it, while a 200 its handler still answers goes out. nil
	// makes no call long.
	Long func(*http.Request) bool

	mu     sync.Mutex
	closed bool
	calls  map[*gateCall]struct{}
	taken  sync.WaitGroup
}

// gateCall is one call the gate let in: how to end its context, and whether its answer was started or ended by the gate.
type gateCall struct {
	cancel context.CancelFunc
	long   bool

	mu      sync.Mutex
	started bool
	// endedBy writes the answer of a call the gate ended before its handler had answered; nil until then.
	endedBy func(http.ResponseWriter)
	// replaced is set once endedBy wrote the answer, so the handler's own is dropped.
	replaced bool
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
		gw := &gateWriter{w: w, call: call}
		h.ServeHTTP(gw, r.WithContext(ctx))
		gw.answerIfEnded()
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

// Close closes the gate, ends the long calls under way at once and waits until the other calls it let in before end,
// or ctx does. A long call whose handler then does not answer 200 is answered with WriteStopping. Then it ends those
// still under way: one whose handler had not answered yet is answered with WriteCut, as it may have been carried out.
// It returns once their handlers have returned too, or a second later.
func (g *Gate) Close(ctx context.Context) {
	g.mu.Lock()
	g.closed = true
	for call := range g.calls {
		if call.long {
			call.end(WriteStopping)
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
		call.end(WriteCut)
	}
	g.mu.Unlock()
	select {
	case <-ended:
	case <-time.After(cutWait):
	}
}

// end ends the call's context, so that its answer is written by answer unless its handler had already started one, or
// the call is long and its handler still answers 200.
func (c *gateCall) end(answer func(http.ResponseWriter)) {
	c.mu.Lock()
	if c.endedBy == nil {
		c.endedBy = answer
	}
	c.mu.Unlock()
	c.cancel()
}

// gateWriter passes a handler's answer on, unless the gate ended the call before the handler started it: then it writes
// the gate's answer instead and drops the handler's, but for a long call's 200, such as a job its take had already
// claimed.
type gateWriter struct {
	w    http.ResponseWriter
	call *gateCall
}

func (g *gateWriter) Header() http.Header { return g.w.Header() }

func (g *gateWriter) WriteHeader(code int) {
	if g.passes(code) {
		g.w.WriteHeader(code)
	}
}

func (g *gateWriter) Write(b []byte) (int, error) {
	if !g.passes(http.StatusOK) {
		return len(b), nil
	}
	return g.w.Write(b)
}

// Unwrap lets http.ResponseController flush and set deadlines on the underlying writer.
func (g *gateWriter) Unwrap() http.ResponseWriter { return g.w }

// passes reports whether the handler's answer, started with code, goes through, writing the gate's answer first when it
// does not.
func (g *gateWriter) passes(code int) bool {
	c := g.call
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.started {
		return !c.replaced
	}
	c.started = true
	if c.endedBy != nil && (!c.long || code != http.StatusOK) {
		g.replace()
		return false
	}
	return true
}

// answerIfEnded writes the gate's answer for a call it ended whose handler returned without answering.
func (g *gateWriter) answerIfEnded() {
	c := g.call
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.started && c.endedBy != nil {
		c.started = true
		g.replace()
	}
}

func (g *gateWriter) replace() {
	h := g.w.Header()
	for k := range h {
		delete(h, k)
	}
	g.call.endedBy(g.w)
	g.call.replaced = true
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

// WriteCut answers 503 without factory.NotTakenHeader for a call the engine stopped while carrying it out, so that a
// runner's relay tells the agent it may have been carried out rather than sending it again.
func WriteCut(w http.ResponseWriter) {
	writeRunnerError(w, http.StatusServiceUnavailable, CutText)
}
