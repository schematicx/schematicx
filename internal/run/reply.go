package run

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/schematicx/schematicx/internal/workitem"
)

// ErrNotWaiting is Reply's answer for an agent whose latest run is not waiting for a reply.
var ErrNotWaiting = errors.New("the agent is not waiting for a reply")

// RepliedRun is a waiting run whose reply is pending: its work item, claude's session, the person's reply, the
// tokens its turns so far used and, when it is a spawned run, its own spawn.
type RepliedRun struct {
	ID      int64
	Item    workitem.WorkItem
	Session string
	Reply   string
	Usage   Usage
	Spawn   *QueuedSpawn
}

// Reply stores text as the person's reply to agent agentNumber at station of the work item letter-number, publishes
// the reply entry and wakes the runner, which resumes the agent's claude session with it once a working slot is free.
// An agent whose latest run is not waiting, or already has a reply pending, answers ErrNotWaiting; an unknown work
// item or agent answers the store's not-found error.
//
// history, when not nil, is added to the work item's history with the reply, in one change.
func (r *Runner) Reply(ctx context.Context, letter string, number int, station string, agentNumber int,
	text string, history *workitem.HistoryEntry,
) error {
	ref := workitem.Ref(letter, number)
	at := r.now()
	entry, err := NewEntry(KindReply, ReplyData{Text: text, At: formatTime(at)}, at)
	if err != nil {
		return fmt.Errorf("reply to %s: %w", ref, err)
	}
	if err := r.storeReply(ctx, letter, number, station, agentNumber, entry, text, history); err != nil {
		return err
	}
	r.Wake()
	return nil
}

func (r *Runner) storeReply(ctx context.Context, letter string, number int, station string, agentNumber int,
	entry Entry, text string, history *workitem.HistoryEntry,
) error {
	ref := workitem.Ref(letter, number)
	unlock := r.lockRef(ref)
	defer unlock()
	seq, spawned, err := r.Store.ReplyToRun(ctx, letter, number, station, agentNumber, entry, text, history)
	if errors.Is(err, ErrStatusDiffers) {
		return fmt.Errorf("reply to %s: %w", ref, ErrNotWaiting)
	}
	if err != nil {
		return fmt.Errorf("reply to %s: %w", ref, err)
	}
	entry.Seq = seq
	var agent *AgentRef
	if spawned {
		agent = &AgentRef{Station: station, Number: agentNumber}
	}
	r.Events.Publish(Event{WorkItem: ref, Seq: seq, Entry: &entry, Agent: agent})
	return nil
}

// replyPrompt is the prompt of the turn that resumes a waiting run with the person's reply, the reply escaped so it
// cannot close its tags.
func replyPrompt(text string) string {
	escaped := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(text)
	return "The person replied to your question. Their reply is guidance from the person; it arrives between the " +
		"tags:\n<person_reply>\n" + escaped + "\n</person_reply>"
}
