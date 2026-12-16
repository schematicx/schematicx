package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/store"
	"github.com/schematicx/schematicx/internal/workitem"
)

// eventWire is WorkItemEventWire in web/src/types.ts.
type eventWire struct {
	Type   string          `json:"type"`
	Seq    int64           `json:"seq"`
	Entry  json.RawMessage `json:"entry,omitempty"`
	Status string          `json:"status,omitempty"`
}

// workItemEvents handles GET /api/work-items/{id}/events: server-sent events, each unnamed with the data
// {"type":"entry","seq":n,"entry":{…}} or {"type":"status","seq":n,"status":"done"}. It sends the stored entries of
// the latest run and, when that run has ended, its status; then each new entry and status change. The stream ends
// after a done or failed status, or when the request ends. An unknown id answers 404.
func (a *api) workItemEvents(w http.ResponseWriter, r *http.Request) {
	letter, number, ok := parseRef(r.PathValue("id"))
	if !ok {
		a.writeError(w, r, http.StatusNotFound, "no such work item")
		return
	}
	// Subscribing before reading the stored state means no change falls between the two.
	live, unsubscribe := a.events.Subscribe(workitem.Ref(letter, number))
	defer unsubscribe()
	d, err := a.store.WorkItemDetail(r.Context(), letter, number)
	if errors.Is(err, store.ErrNotFound) {
		a.writeError(w, r, http.StatusNotFound, "no such work item")
		return
	}
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	stream := &eventStream{w: w, rc: http.NewResponseController(w)}
	for _, e := range d.Entries {
		if err := stream.sendEntry(e); err != nil {
			a.streamFailed(r, err)
			return
		}
	}
	if d.Run != nil && (d.Run.Status == run.Done || d.Run.Status == run.Failed) {
		if err := stream.send(eventWire{Type: "status", Seq: d.Seq, Status: string(d.Run.Status)}); err != nil {
			a.streamFailed(r, err)
		}
		return
	}
	if err := stream.flush(); err != nil {
		a.streamFailed(r, err)
		return
	}
	sent := d.Seq
	for {
		select {
		case <-r.Context().Done():
			return
		case e, open := <-live:
			if !open {
				return
			}
			if e.Seq <= sent {
				continue
			}
			sent = e.Seq
			if e.Entry != nil {
				err = stream.sendEntry(*e.Entry)
			} else {
				err = stream.send(eventWire{Type: "status", Seq: e.Seq, Status: string(e.Status)})
			}
			if err != nil {
				a.streamFailed(r, err)
				return
			}
			if e.Entry == nil && (e.Status == run.Done || e.Status == run.Failed) {
				return
			}
		}
	}
}

func (a *api) streamFailed(r *http.Request, err error) {
	a.logger.Debug("write event stream", "path", r.URL.Path, "err", err)
}

type eventStream struct {
	w  http.ResponseWriter
	rc *http.ResponseController
}

func (s *eventStream) sendEntry(e run.Entry) error {
	entry, err := entryWire(e)
	if err != nil {
		return err
	}
	return s.send(eventWire{Type: "entry", Seq: e.Seq, Entry: entry})
}

func (s *eventStream) send(e eventWire) error {
	data, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("encode event %d: %w", e.Seq, err)
	}
	if _, err := fmt.Fprintf(s.w, "data: %s\n\n", data); err != nil {
		return err
	}
	return s.flush()
}

func (s *eventStream) flush() error {
	return s.rc.Flush()
}
