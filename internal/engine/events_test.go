package engine_test

import (
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
)

func TestEvents_DeliversOnlyTheSubscribedWorkItemsEventsInOrder(t *testing.T) {
	t.Parallel()

	// Given a subscriber to G-1
	var events engine.Events
	ch, unsubscribe := events.Subscribe("G-1")
	defer unsubscribe()

	// When publishing a status of G-1, one of G-2 and another of G-1
	events.Publish(engine.Event{WorkItem: "G-1", Seq: 1, Status: factory.RunRunning})
	events.Publish(engine.Event{WorkItem: "G-2", Seq: 1, Status: factory.RunRunning})
	events.Publish(engine.Event{WorkItem: "G-1", Seq: 2, Status: factory.RunDone})

	// Then the subscriber gets G-1's two events in order
	got := []engine.Event{<-ch, <-ch}
	want := []engine.Event{
		{WorkItem: "G-1", Seq: 1, Status: factory.RunRunning},
		{WorkItem: "G-1", Seq: 2, Status: factory.RunDone},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("events (-want +got):\n%s", diff)
	}
}

func TestEvents_ClosesASubscriberThatFallsBehindWithoutBlocking(t *testing.T) {
	t.Parallel()

	// Given a subscriber to G-1 that reads nothing
	var events engine.Events
	ch, unsubscribe := events.Subscribe("G-1")
	defer unsubscribe()

	// When publishing more events than its buffer holds
	for seq := range int64(engine.EventBuffer + 1) {
		events.Publish(engine.Event{WorkItem: "G-1", Seq: seq + 1, Status: factory.RunRunning})
	}

	// Then its channel holds the buffered events and is then closed
	n := 0
	for range ch {
		n++
	}
	if n != engine.EventBuffer {
		t.Errorf("read %d events before close, want %d", n, engine.EventBuffer)
	}
}

func TestEvents_UnsubscribeClosesTheChannelAndStopsDelivery(t *testing.T) {
	t.Parallel()

	// Given a subscriber to G-1
	var events engine.Events
	ch, unsubscribe := events.Subscribe("G-1")

	// When it unsubscribes and an event of G-1 is published
	unsubscribe()
	events.Publish(engine.Event{WorkItem: "G-1", Seq: 1, Status: factory.RunDone})

	// Then its channel is closed without the event
	if e, ok := <-ch; ok {
		t.Errorf("got %+v after unsubscribe, want a closed channel", e)
	}
}

func TestEventsSubscribeAll_DeliversEveryWorkItemsEventsInOrder(t *testing.T) {
	t.Parallel()

	// Given a subscriber to every work item
	var events engine.Events
	ch, unsubscribe := events.SubscribeAll()
	defer unsubscribe()

	// When publishing a status of G-1 and then one of G-2
	events.Publish(engine.Event{WorkItem: "G-1", Seq: 1, Status: factory.RunRunning})
	events.Publish(engine.Event{WorkItem: "G-2", Seq: 1, Moved: &factory.Move{Station: "review", Number: 1}})

	// Then the subscriber gets both events in order
	got := []engine.Event{<-ch, <-ch}
	want := []engine.Event{
		{WorkItem: "G-1", Seq: 1, Status: factory.RunRunning},
		{WorkItem: "G-2", Seq: 1, Moved: &factory.Move{Station: "review", Number: 1}},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("events (-want +got):\n%s", diff)
	}
}

func TestEventsSubscribeAll_ClosesASubscriberThatFallsBehindWithoutBlocking(t *testing.T) {
	t.Parallel()

	// Given a subscriber to every work item that reads nothing
	var events engine.Events
	ch, unsubscribe := events.SubscribeAll()
	defer unsubscribe()

	// When publishing more events than its buffer holds, across two work items
	for seq := range int64(engine.EventBuffer + 1) {
		events.Publish(engine.Event{WorkItem: fmt.Sprintf("G-%d", seq%2+1), Seq: seq + 1, Status: factory.RunRunning})
	}

	// Then its channel holds the buffered events and is then closed
	n := 0
	for range ch {
		n++
	}
	if n != engine.EventBuffer {
		t.Errorf("read %d events before close, want %d", n, engine.EventBuffer)
	}
}

func TestEventsSubscribeAll_UnsubscribeClosesTheChannelAndStopsDelivery(t *testing.T) {
	t.Parallel()

	// Given a subscriber to every work item
	var events engine.Events
	ch, unsubscribe := events.SubscribeAll()

	// When it unsubscribes and an event of G-1 is published
	unsubscribe()
	events.Publish(engine.Event{WorkItem: "G-1", Seq: 1, Status: factory.RunDone})

	// Then its channel is closed without the event
	if e, ok := <-ch; ok {
		t.Errorf("got %+v after unsubscribe, want a closed channel", e)
	}
}

func TestEventsChanged_ReachesOnlyTheSubscribersOfEveryWorkItem(t *testing.T) {
	t.Parallel()

	// Given a subscriber to every work item and one to G-1
	var events engine.Events
	all, unsubscribeAll := events.SubscribeAll()
	defer unsubscribeAll()
	one, unsubscribeOne := events.Subscribe("G-1")

	// When G-1 changes outside its run, and then the subscriber to G-1 unsubscribes
	events.Changed("G-1")
	unsubscribeOne()

	// Then the subscriber to every work item gets an event naming only G-1, and the one to G-1 gets nothing
	if diff := cmp.Diff(engine.Event{WorkItem: "G-1"}, <-all); diff != "" {
		t.Errorf("event to every work item (-want +got):\n%s", diff)
	}
	if e, ok := <-one; ok {
		t.Errorf("subscriber to G-1 got %+v, want nothing", e)
	}
}

func TestEventsChanged_DropsTheChangeOnANilEvents(t *testing.T) {
	t.Parallel()

	// Given no Events
	var events *engine.Events

	// When a work item changes
	events.Changed("G-1")

	// Then nothing panics
}
