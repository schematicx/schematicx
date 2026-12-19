package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// defaultPingEvery keeps a quiet stream heard: the client polls a stream it has not heard from in 6 seconds.
const defaultPingEvery = 5 * time.Second

// snapshotDelay gathers a burst of events, such as a run's entries, into one snapshot.
const snapshotDelay = 150 * time.Millisecond

// workItemsStream handles GET /api/work-items/stream: server-sent events named work-items, whose data is GET
// /api/work-items's body, with only the items of factory <key> when ?factory=<key> is given. It sends one on connect
// and a fresh one shortly after any work item's run changes, a work item is created or its PR is recorded, one for a
// burst of changes. A stream quiet for 5 seconds sends a comment line and an event named ping with the data {}. The
// stream ends when the request ends, at shutdown too.
func (a *api) workItemsStream(w http.ResponseWriter, r *http.Request) {
	factory := r.URL.Query().Get("factory")
	// Subscribing before reading the snapshot means no change falls between the two.
	live, unsubscribe := a.events.SubscribeAll()
	defer func() { unsubscribe() }()
	snapshot, err := a.workItemsSnapshot(r.Context(), factory)
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	stream := &namedEventStream{w: w, rc: http.NewResponseController(w)}
	if err := stream.send("work-items", snapshot); err != nil {
		a.streamFailed(r, err)
		return
	}
	ping := time.NewTimer(a.pingEvery)
	defer ping.Stop()
	var due <-chan time.Time
	for {
		select {
		case <-r.Context().Done():
			return
		case _, open := <-live:
			if !open {
				// The subscription fell behind and lost events; a fresh one and a fresh snapshot catch up.
				live, unsubscribe = a.events.SubscribeAll()
			}
			if due == nil {
				due = time.After(snapshotDelay)
			}
		case <-due:
			due = nil
			snapshot, err := a.workItemsSnapshot(r.Context(), factory)
			if err != nil {
				a.logger.Error("read work items snapshot", "err", err)
				return
			}
			if err := stream.send("work-items", snapshot); err != nil {
				a.streamFailed(r, err)
				return
			}
			ping.Reset(a.pingEvery)
		case <-ping.C:
			if err := stream.ping(); err != nil {
				a.streamFailed(r, err)
				return
			}
			ping.Reset(a.pingEvery)
		}
	}
}

type namedEventStream struct {
	w  http.ResponseWriter
	rc *http.ResponseController
}

// ping writes a comment line, which keeps proxies from timing out, and an event named ping, since EventSource listeners
// never see comments and the client counts only events as heard.
func (s *namedEventStream) ping() error {
	if _, err := fmt.Fprint(s.w, ": keep-alive\n"); err != nil {
		return err
	}
	return s.send("ping", struct{}{})
}

func (s *namedEventStream) send(event string, data any) error {
	body, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("encode %s event: %w", event, err)
	}
	if _, err := fmt.Fprintf(s.w, "event: %s\ndata: %s\n\n", event, body); err != nil {
		return err
	}
	return s.rc.Flush()
}
