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
		if err := stream.sendEntry(e.Seq, e, storedStatus(d.Run), nil); err != nil {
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
	statuses := runStatuses{}
	statuses.set(nil, storedStatus(d.Run))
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
				err = stream.sendEntry(e.Seq, *e.Entry, statuses.of(agent), agent)
			case e.Moved != nil:
				statuses.set(agent, factory.RunQueued)
				err = stream.send(eventWire{Type: "moved", Seq: e.Seq, Station: e.Moved.Station, Number: &e.Moved.Number})
			default:
				statuses.set(agent, e.Status)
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

// runStatuses is the latest status of each agent's run, the main line's under the zero parentWire.
type runStatuses map[parentWire]factory.Status

func (s runStatuses) set(agent *parentWire, status factory.Status) {
	// A queued run starts with an entry and no status event, so its live entries are a running run's.
	if status == factory.RunQueued {
		status = factory.RunRunning
	}
	s[agentKey(agent)] = status
}

// of is the status of agent's run, running until an event says otherwise.
func (s runStatuses) of(agent *parentWire) factory.Status {
	if status, ok := s[agentKey(agent)]; ok {
		return status
	}
	return factory.RunRunning
}

func agentKey(agent *parentWire) parentWire {
	if agent == nil {
		return parentWire{}
	}
	return *agent
}

// sendEntry sends e of a run of status, at the work item's change count seq, as an entry of the spawned agent, or of
// the main line when agent is nil.
func (s *eventStream) sendEntry(seq int64, e factory.Entry, status factory.Status, agent *parentWire) error {
	entry, err := entryWire(e, status)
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
