package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/sqlite"
)

// eventWire is WorkItemEventWire in web/src/types.ts.
type eventWire struct {
	Type   string          `json:"type"`
	Seq    int64           `json:"seq"`
	Entry  json.RawMessage `json:"entry,omitempty"`
	Status string          `json:"status,omitempty"`
	// Station and Number name the agent a moved event queued; Number is 0 at a wait station, where no agent runs.
	Station string `json:"station,omitempty"`
	Number  *int   `json:"number,omitempty"`
	// Agent names the spawned agent an entry or status is about; it is left out for the work item's main line.
	Agent *parentWire `json:"agent,omitempty"`
}

// workItemEvents handles GET /api/work-items/{id}/events: server-sent events, each unnamed with the data
// {"type":"entry","seq":n,"entry":{…}}, {"type":"moved","seq":n,"station":"review","number":1} or
// {"type":"status","seq":n,"status":"done"}, where status is running, waiting, done or failed. It sends the stored
// entries of the latest run, a question entry among them, and, when that run has ended or waits for the person, its
// status, waiting too for a work item held at its station after its agent finished; then each new entry, move to the
// next station and status change. A move or a waiting status leaves the stream open, for the next station's run, the
// run going on after the reply, or the event that ends a hold. The stream ends after a done or failed status, or when
// the request ends. An entry or status of a spawned agent carries {"agent":{"station":"review","number":2}}; its done
// or failed status ends only that agent's run, so the stream goes on. An unknown id answers 404.
func (a *api) workItemEvents(w http.ResponseWriter, r *http.Request) {
	letter, number, ok := parseRef(r.PathValue("id"))
	if !ok {
		a.writeError(w, r, http.StatusNotFound, "no such work item")
		return
	}
	// Subscribing before reading the stored state means no change falls between the two.
	live, unsubscribe := a.events.Subscribe(factory.Ref(letter, number))
	defer unsubscribe()
	d, err := a.store.WorkItemDetail(r.Context(), letter, number)
	if errors.Is(err, sqlite.ErrNotFound) {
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
	held := d.WaitFor != ""
	if d.Run != nil && !held && (d.Run.Status == factory.RunDone || d.Run.Status == factory.RunFailed) {
		if err := stream.send(eventWire{Type: "status", Seq: d.Seq, Status: string(d.Run.Status)}); err != nil {
			a.streamFailed(r, err)
		}
		return
	}
	if held || (d.Run != nil && d.Run.Status == factory.RunWaiting) {
		if err := stream.send(eventWire{Type: "status", Seq: d.Seq, Status: string(factory.RunWaiting)}); err != nil {
			a.streamFailed(r, err)
			return
		}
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
			var agent *parentWire
			if e.Agent != nil {
				agent = &parentWire{Station: e.Agent.Station, Number: e.Agent.Number}
			}
			switch {
			case e.Entry != nil:
				err = stream.sendAgentEntry(e.Seq, *e.Entry, agent)
			case e.Moved != nil:
				err = stream.send(eventWire{Type: "moved", Seq: e.Seq, Station: e.Moved.Station, Number: &e.Moved.Number})
			default:
				err = stream.send(eventWire{Type: "status", Seq: e.Seq, Status: string(e.Status), Agent: agent})
			}
			if err != nil {
				a.streamFailed(r, err)
				return
			}
			if agent == nil && e.Entry == nil && e.Moved == nil && (e.Status == factory.RunDone || e.Status == factory.RunFailed) {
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

func (s *eventStream) sendEntry(e factory.Entry) error {
	return s.sendAgentEntry(e.Seq, e, nil)
}

// sendAgentEntry sends e, at the work item's change count seq, as an entry of the spawned agent, or of the main line
// when agent is nil.
func (s *eventStream) sendAgentEntry(seq int64, e factory.Entry, agent *parentWire) error {
	entry, err := entryWire(e)
	if err != nil {
		return err
	}
	return s.send(eventWire{Type: "entry", Seq: seq, Entry: entry, Agent: agent})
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
