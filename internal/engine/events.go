package engine

import (
	"sync"

	"github.com/schematicx/schematicx/internal/factory"
)

// EventBuffer is how many events a subscriber may fall behind before it is dropped.
const EventBuffer = 256

// Event is a change to a work item's run: a stored entry, a move to the next station, or else a new status.
type Event struct {
	// WorkItem is the work item's reference, such as G-12.
	WorkItem string
	// Seq is the work item's change count after the change.
	Seq int64
	// Entry is a new entry, or a tools entry whose call got its answer, which has the Seq it was added with.
	Entry *factory.Entry
	// Moved is where a done run sent the work item, with a new agent queued there.
	Moved  *factory.Move
	Status factory.Status
	// Agent is the spawned agent whose run the event is about, nil for the run on the work item's main line.
	Agent *AgentRef
}

// AgentRef names one agent of a work item: its station and its number there.
type AgentRef struct {
	Station string
	Number  int
}

// spawnAgent is the agent of the spawned run spawn, nil when spawn is nil, as a run on the main line has.
func spawnAgent(spawn *factory.QueuedSpawn) *AgentRef {
	if spawn == nil {
		return nil
	}
	return &AgentRef{Station: spawn.Station, Number: spawn.Number}
}

// Events hands each published event to the subscribers of its work item and to the subscribers of every work item. The
// zero value is ready to use, and a nil *Events drops what is published.
type Events struct {
	mu   sync.Mutex
	subs map[string]map[chan Event]struct{}
	all  map[chan Event]struct{}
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

// SubscribeAll returns a channel of the events of every work item and a func that ends the subscription and closes the
// channel. A subscriber more than EventBuffer events behind has its channel closed, as with Subscribe.
func (b *Events) SubscribeAll() (<-chan Event, func()) {
	ch := make(chan Event, EventBuffer)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.all == nil {
		b.all = make(map[chan Event]struct{})
	}
	b.all[ch] = struct{}{}
	return ch, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.dropAll(ch)
	}
}

// Publish hands e to the subscribers of its work item and of every work item without waiting on any of them.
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
	b.sendAll(e)
}

// sendAll hands e to the subscribers of every work item, dropping any that is full. b.mu must be held.
func (b *Events) sendAll(e Event) {
	for ch := range b.all {
		select {
		case ch <- e:
		default:
			b.dropAll(ch)
		}
	}
}

// Changed tells the subscribers of every work item that workItem changed outside its run, such as being created or
// its PR being recorded, with an Event holding only WorkItem; an empty workItem means the list changed as a whole. The subscribers of workItem alone never see it, since it
// is no entry, move or status of a run.
func (b *Events) Changed(workItem string) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sendAll(Event{WorkItem: workItem})
}

// dropAll closes ch and removes it from the subscribers of every work item, unless it is already gone. b.mu must be
// held.
func (b *Events) dropAll(ch chan Event) {
	if _, ok := b.all[ch]; !ok {
		return
	}
	delete(b.all, ch)
	close(ch)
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
