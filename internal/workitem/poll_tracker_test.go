package workitem_test

import (
	"context"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/ticket/trackertest"
)

// listingTracker is a memory tracker whose listings leave out the hidden keys and list every other ticket times
// times, as a search behind recent changes or paging over a moving list may.
type listingTracker struct {
	*trackertest.Memory
	mu     sync.Mutex
	hidden map[string]bool
	times  int
}

func (l *listingTracker) Started(ctx context.Context, repo, signal string) ([]factory.Ticket, error) {
	all, err := l.Memory.Started(ctx, repo, signal)
	if err != nil {
		return nil, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	var listed []factory.Ticket
	for _, tk := range all {
		if l.hidden[tk.Key] {
			continue
		}
		for range max(l.times, 1) {
			listed = append(listed, tk)
		}
	}
	return listed, nil
}

func (l *listingTracker) show(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.hidden, key)
}

// newListingPoller is newPoller reading tickets from a listingTracker holding acme/widgets#7, labelled factory:g
// and ready by alice, whom the poller trusts.
func newListingPoller(t *testing.T, tracker *listingTracker) pollFixture {
	t.Helper()
	f := newPoller(t, &fakeGitHub{})
	tracker.Memory = &trackertest.Memory{}
	err := tracker.Put(factory.Ticket{
		Tracker: "test", Key: "acme/widgets#7", Title: "Issue 7", CreatedAt: issueCreated, State: factory.ToDo,
		Labels: []string{"factory:g", "ready"},
	}, map[string]string{"factory:g": "alice", "ready": "alice"})
	if err != nil {
		t.Fatal(err)
	}
	f.poller.Tracker = tracker
	f.poller.Trust = github.NewTrust("alice", nil)
	return f
}

func admittedKeys(t *testing.T, f pollFixture) []string {
	t.Helper()
	items, err := f.store.ListWorkItems(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, w := range items {
		keys = append(keys, w.Ticket.Key)
	}
	return keys
}

func TestPollOnce_AdmitsInALaterPassATicketOneListingMissed(t *testing.T) {
	// Given acme/widgets#7, labelled, left out of the first pass's listing
	tracker := &listingTracker{hidden: map[string]bool{"acme/widgets#7": true}}
	f := newListingPoller(t, tracker)
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	// When the next pass lists it
	tracker.show("acme/widgets#7")
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Then it is admitted
	if diff := cmp.Diff([]string{"acme/widgets#7"}, admittedKeys(t, f)); diff != "" {
		t.Errorf("admitted tickets (-want +got):\n%s", diff)
	}
}

func TestPollOnce_AdmitsATicketListedTwiceOnce(t *testing.T) {
	// Given a listing that lists acme/widgets#7 twice
	f := newListingPoller(t, &listingTracker{times: 2})

	// When polling once
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Then one work item holds it
	if diff := cmp.Diff([]string{"acme/widgets#7"}, admittedKeys(t, f)); diff != "" {
		t.Errorf("admitted tickets (-want +got):\n%s", diff)
	}
}
