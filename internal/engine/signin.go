package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/mcpclient"
)

// holdForSignIn queues run runID of w again, its agent not started, and holds w at its station until server has usable
// access, publishing the sign_in_needed entry and the waiting status, then comments on w's ticket with the command that
// signs in. A failing comment is logged, not returned.
func (r *Engine) holdForSignIn(ctx context.Context, runID int64, w factory.WorkItem, server string) error {
	at := r.now()
	entry, err := factory.NewEntry(factory.KindEvent, factory.EventData{
		Event: factory.EventSignInNeeded, Server: server, At: formatTime(at),
	}, at)
	if err != nil {
		return fmt.Errorf("hold run %d for a sign-in: %w", runID, err)
	}
	ref := w.Ref()
	unlock := r.lockRef(ref)
	entrySeq, endSeq, err := r.Store.HoldRunForSignIn(ctx, runID, entry, server, at)
	if err != nil {
		unlock()
		return err
	}
	entry.Seq = entrySeq
	r.Events.Publish(Event{WorkItem: ref, Seq: entrySeq, Entry: &entry})
	r.Events.Publish(Event{WorkItem: ref, Seq: endSeq, Status: factory.RunWaiting})
	unlock()
	// Outside lockRef: the tracker may be slow, and a failed comment must not undo the hold.
	if r.Tickets == nil || w.Ticket == nil {
		return nil
	}
	text := fmt.Sprintf("Waiting for a sign-in to MCP server %s: run `schematicx mcp connect %s`.", server, server)
	if err := r.Tickets.Comment(ctx, w.Ticket.Key, text); err != nil {
		r.Logger.Warn("comment on the ticket of a work item waiting for a sign-in", "work_item", ref, "server", server,
			"err", err)
	}
	return nil
}

// checkSignIn releases w's mcp_sign_in wait once its server's access is usable, which it checks by connecting to the
// server alone, as w's station names its tools, and closing it again; no agent starts. A server w's station no longer names, or config.yaml no longer has, ends the wait too, so the run's start
// says why it cannot connect. A sign-in still needed, or any other failure to connect, keeps w waiting, logged.
func (r *Engine) checkSignIn(ctx context.Context, w factory.Wait) error {
	log := r.Logger.With("work_item", w.Item.Ref(), "waits_for", w.WaitFor, "server", w.Server)
	_, station, found := r.findStation(w.Item.Factory, w.Item.Station)
	servers, reason := stationServers(station, r.configuredServers())
	i := slices.IndexFunc(servers, func(s mcpclient.Server) bool { return s.Name == w.Server })
	if found && reason == "" && i >= 0 {
		if r.ToolServers == nil {
			log.Error("cannot check the sign-in: this engine cannot connect to MCP servers")
			return nil
		}
		client, err := r.ToolServers.Connect(ctx, servers[i:i+1])
		if errors.Is(err, mcpclient.ErrSignInNeeded) {
			return nil
		}
		if err != nil {
			// Only err.Error(): mcpclient keeps what a server said in ServerError.Detail, which may hold a secret.
			log.Warn("connect to the MCP server a work item waits for a sign-in to; it keeps waiting", "err", err.Error())
			return nil
		}
		r.closeServers(client)
	}
	_, err := r.Admit(func() error { return r.releaseSignIn(ctx, w) })
	return err
}

// releaseSignIn ends w's mcp_sign_in wait, publishing the signed_in entry and the running status, so its queued run
// starts on the engine's next pass.
func (r *Engine) releaseSignIn(ctx context.Context, w factory.Wait) error {
	at := r.now()
	entry, err := factory.NewEntry(factory.KindEvent, factory.EventData{
		Event: factory.EventSignedIn, Server: w.Server, At: formatTime(at),
	}, at)
	if err != nil {
		return fmt.Errorf("release the sign-in wait of %s: %w", w.Item.Ref(), err)
	}
	ref := w.Item.Ref()
	unlock := r.lockRef(ref)
	entrySeq, endSeq, err := r.Store.ReleaseSignInWait(ctx, w.RunID, entry)
	if err != nil {
		unlock()
		return fmt.Errorf("release the sign-in wait of %s: %w", ref, err)
	}
	entry.Seq = entrySeq
	r.Events.Publish(Event{WorkItem: ref, Seq: entrySeq, Entry: &entry})
	r.Events.Publish(Event{WorkItem: ref, Seq: endSeq, Status: factory.RunRunning})
	unlock()
	r.Wake()
	return nil
}
