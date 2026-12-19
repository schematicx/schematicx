package run_test

import (
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/run"
)

func TestEvents_DeliversOnlyTheSubscribedWorkItemsEventsInOrder(t *testing.T) {
	// Given a subscriber to G-1
	var events run.Events
	ch, unsubscribe := events.Subscribe("G-1")
	defer unsubscribe()

	// When publishing a status of G-1, one of G-2 and another of G-1
	events.Publish(run.Event{WorkItem: "G-1", Seq: 1, Status: run.Running})
	events.Publish(run.Event{WorkItem: "G-2", Seq: 1, Status: run.Running})
	events.Publish(run.Event{WorkItem: "G-1", Seq: 2, Status: run.Done})

	// Then the subscriber gets G-1's two events in order
	got := []run.Event{<-ch, <-ch}
	want := []run.Event{
		{WorkItem: "G-1", Seq: 1, Status: run.Running},
		{WorkItem: "G-1", Seq: 2, Status: run.Done},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("events (-want +got):\n%s", diff)
	}
}

func TestEvents_ClosesASubscriberThatFallsBehindWithoutBlocking(t *testing.T) {
	// Given a subscriber to G-1 that reads nothing
	var events run.Events
	ch, unsubscribe := events.Subscribe("G-1")
	defer unsubscribe()

	// When publishing more events than its buffer holds
	for seq := range int64(run.EventBuffer + 1) {
		events.Publish(run.Event{WorkItem: "G-1", Seq: seq + 1, Status: run.Running})
	}

	// Then its channel holds the buffered events and is then closed
	n := 0
	for range ch {
		n++
	}
	if n != run.EventBuffer {
		t.Errorf("read %d events before close, want %d", n, run.EventBuffer)
	}
}

func TestEvents_UnsubscribeClosesTheChannelAndStopsDelivery(t *testing.T) {
	// Given a subscriber to G-1
	var events run.Events
	ch, unsubscribe := events.Subscribe("G-1")

	// When it unsubscribes and an event of G-1 is published
	unsubscribe()
	events.Publish(run.Event{WorkItem: "G-1", Seq: 1, Status: run.Done})

	// Then its channel is closed without the event
	if e, ok := <-ch; ok {
		t.Errorf("got %+v after unsubscribe, want a closed channel", e)
	}
}

func TestEventsSubscribeAll_DeliversEveryWorkItemsEventsInOrder(t *testing.T) {
	// Given a subscriber to every work item
	var events run.Events
	ch, unsubscribe := events.SubscribeAll()
	defer unsubscribe()

	// When publishing a status of G-1 and then one of G-2
	events.Publish(run.Event{WorkItem: "G-1", Seq: 1, Status: run.Running})
	events.Publish(run.Event{WorkItem: "G-2", Seq: 1, Moved: &run.Move{Station: "review", Number: 1}})

	// Then the subscriber gets both events in order
	got := []run.Event{<-ch, <-ch}
	want := []run.Event{
		{WorkItem: "G-1", Seq: 1, Status: run.Running},
		{WorkItem: "G-2", Seq: 1, Moved: &run.Move{Station: "review", Number: 1}},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("events (-want +got):\n%s", diff)
	}
}

func TestEventsSubscribeAll_ClosesASubscriberThatFallsBehindWithoutBlocking(t *testing.T) {
	// Given a subscriber to every work item that reads nothing
	var events run.Events
	ch, unsubscribe := events.SubscribeAll()
	defer unsubscribe()

	// When publishing more events than its buffer holds, across two work items
	for seq := range int64(run.EventBuffer + 1) {
		events.Publish(run.Event{WorkItem: fmt.Sprintf("G-%d", seq%2+1), Seq: seq + 1, Status: run.Running})
	}

	// Then its channel holds the buffered events and is then closed
	n := 0
	for range ch {
		n++
	}
	if n != run.EventBuffer {
		t.Errorf("read %d events before close, want %d", n, run.EventBuffer)
	}
}

func TestEventsSubscribeAll_UnsubscribeClosesTheChannelAndStopsDelivery(t *testing.T) {
	// Given a subscriber to every work item
	var events run.Events
	ch, unsubscribe := events.SubscribeAll()

	// When it unsubscribes and an event of G-1 is published
	unsubscribe()
	events.Publish(run.Event{WorkItem: "G-1", Seq: 1, Status: run.Done})

	// Then its channel is closed without the event
	if e, ok := <-ch; ok {
		t.Errorf("got %+v after unsubscribe, want a closed channel", e)
	}
}
