package run

import "sync"

// EventBuffer is how many events a subscriber may fall behind before it is dropped.
const EventBuffer = 256

// Event is a change to a work item's run: a stored entry, a move to the next station, or else a new status.
type Event struct {
	// WorkItem is the work item's reference, such as G-12.
	WorkItem string
	// Seq is the work item's change count after the change.
	Seq   int64
	Entry *Entry
	// Moved is where a done run sent the work item, with a new agent queued there.
	Moved  *Move
	Status Status
	// Agent is the spawned agent whose run the event is about, nil for the run on the work item's main line.
	Agent *AgentRef
}

// AgentRef names one agent of a work item: its station and its number there.
type AgentRef struct {
	Station string
	Number  int
}

// spawnAgent is the agent of the spawned run spawn, nil when spawn is nil, as a run on the main line has.
func spawnAgent(spawn *QueuedSpawn) *AgentRef {
	if spawn == nil {
		return nil
	}
	return &AgentRef{Station: spawn.Station, Number: spawn.Number}
}

// Events hands each published event to the subscribers of its work item. The zero value is ready to use, and a nil
// *Events drops what is published.
type Events struct {
	mu   sync.Mutex
	subs map[string]map[chan Event]struct{}
}

// Subscribe returns a channel of the events of workItem and a func that ends the subscription and closes the channel.
// A subscriber more than EventBuffer events behind has its channel closed, so it never blocks Publish; it should
// read the stored state again.
func (b *Events) Subscribe(workItem string) (<-chan Event, func()) {
	ch := make(chan Event, EventBuffer)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.subs == nil {
		b.subs = make(map[string]map[chan Event]struct{})
	}
	if b.subs[workItem] == nil {
		b.subs[workItem] = make(map[chan Event]struct{})
	}
	b.subs[workItem][ch] = struct{}{}
	return ch, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.drop(workItem, ch)
	}
}

// Publish hands e to the subscribers of its work item without waiting on any of them.
func (b *Events) Publish(e Event) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for ch := range b.subs[e.WorkItem] {
		select {
		case ch <- e:
		default:
			b.drop(e.WorkItem, ch)
		}
	}
}

// drop closes ch and removes it from workItem's subscribers, unless it is already gone. b.mu must be held.
func (b *Events) drop(workItem string, ch chan Event) {
	subs := b.subs[workItem]
	if _, ok := subs[ch]; !ok {
		return
	}
	delete(subs, ch)
	close(ch)
	if len(subs) == 0 {
		delete(b.subs, workItem)
	}
}
