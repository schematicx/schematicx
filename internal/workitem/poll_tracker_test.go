package workitem_test

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/sqlite"
	"github.com/schematicx/schematicx/internal/sqlite/sqlitetest"
	"github.com/schematicx/schematicx/internal/ticket"
	"github.com/schematicx/schematicx/internal/ticket/trackertest"
	"github.com/schematicx/schematicx/internal/workitem"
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

func TestPollOnce_AdmitsAScopesTicketAsAWorkItemOfTheRepoItsScopeNames(t *testing.T) {
	// Given a poller of scope ABC, whose work is done in acme/widgets, and ABC#3 labelled factory:g and ready by alice
	f := newPoller(t, &fakeGitHub{})
	tracker := &trackertest.Memory{}
	err := tracker.Put(factory.Ticket{
		Tracker: "jira", Key: "ABC#3", Title: "Ticket 3", CreatedAt: issueCreated, State: factory.ToDo,
		Labels: []string{"factory:g", "ready"},
	}, map[string]string{"factory:g": "alice", "ready": "alice"})
	if err != nil {
		t.Fatal(err)
	}
	f.poller.Tracker = tracker
	f.poller.Trust = github.NewTrust("alice", nil)
	f.poller.Repos = []string{"ABC"}
	f.poller.RepoOf = map[string]string{"ABC": "acme/widgets"}

	// When polling once
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Then ABC#3 is admitted as a work item of acme/widgets
	items, err := f.store.ListWorkItems(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, w := range items {
		got = append(got, w.Repo+" "+w.Ticket.Tracker+" "+w.Ticket.Key)
	}
	if diff := cmp.Diff([]string{"acme/widgets jira ABC#3"}, got); diff != "" {
		t.Errorf("work items (-want +got):\n%s", diff)
	}
}

// newScopesPoller is newPoller over store reading tracker with scopes ABC and XYZ, whose work is done in acme/widgets,
// trusting alice.
func newScopesPoller(t *testing.T, store workitem.Store, tracker *trackertest.Memory) *workitem.Poller {
	t.Helper()
	p := newPoller(t, &fakeGitHub{}).poller
	p.Store = store
	p.Tracker = tracker
	p.Trust = github.NewTrust("alice", nil)
	p.Repos = []string{"ABC", "XYZ"}
	p.RepoOf = map[string]string{"ABC": "acme/widgets", "XYZ": "acme/widgets"}
	return p
}

func openStore(t *testing.T, path string) *sqlite.Store {
	t.Helper()
	s, err := sqlite.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func moveTicket(t *testing.T, tracker *trackertest.Memory, from, to string) {
	t.Helper()
	tk, err := tracker.Read(t.Context(), from)
	if err != nil {
		t.Fatal(err)
	}
	if err := tracker.SetState(t.Context(), from, ticket.StateChange{State: factory.Done}); err != nil {
		t.Fatal(err)
	}
	tk.Key = to
	tk.State = factory.ToDo
	if err := tracker.Put(tk, map[string]string{"factory:g": "alice", "ready": "alice"}); err != nil {
		t.Fatal(err)
	}
}

func TestPollOnce_AdmitsNoSecondWorkItemForATicketMovedToAnotherKey(t *testing.T) {
	for _, tc := range []struct {
		name    string
		restart bool
	}{
		{name: "same poller"},
		{name: "new poller on the same database", restart: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given ABC#1 with tracker id 10001, labelled factory:g and ready by alice, admitted once
			path := sqlitetest.Path(t)
			store := openStore(t, path)
			tracker := &trackertest.Memory{}
			err := tracker.Put(factory.Ticket{
				Tracker: "jira", Key: "ABC#1", TrackerID: "10001", Title: "Ticket 1", CreatedAt: issueCreated,
				State: factory.ToDo, Labels: []string{"factory:g", "ready"},
			}, map[string]string{"factory:g": "alice", "ready": "alice"})
			if err != nil {
				t.Fatal(err)
			}
			p := newScopesPoller(t, store, tracker)
			if err := p.PollOnce(t.Context()); err != nil {
				t.Fatal(err)
			}

			// When the ticket is listed as XYZ#7 with the same tracker id, and polled again
			moveTicket(t, tracker, "ABC#1", "XYZ#7")
			if tc.restart {
				if err := store.Close(); err != nil {
					t.Fatal(err)
				}
				store = openStore(t, path)
				p = newScopesPoller(t, store, tracker)
			}
			if err := p.PollOnce(t.Context()); err != nil {
				t.Fatal(err)
			}

			// Then the one work item of ABC#1 is all there is
			items, err := store.ListWorkItems(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			var keys []string
			for _, w := range items {
				keys = append(keys, w.Ticket.Key)
			}
			if diff := cmp.Diff([]string{"ABC#1"}, keys); diff != "" {
				t.Errorf("admitted tickets (-want +got):\n%s", diff)
			}
		})
	}
}

// movedOnTracker is a memory tracker whose tickets all changed since they were listed.
type movedOnTracker struct{ *trackertest.Memory }

func (movedOnTracker) StartedBy(context.Context, string) (map[string]string, error) {
	return nil, fmt.Errorf("ABC#1 is now XYZ#7: %w", ticket.ErrMovedOn)
}

func TestPollOnce_LeavesATicketThatMovedOnSinceItWasListedToALaterPoll(t *testing.T) {
	// Given ABC#1, listed as labelled factory:g and ready, which has moved to another key since
	tracker := &trackertest.Memory{}
	err := tracker.Put(factory.Ticket{
		Tracker: "jira", Key: "ABC#1", CreatedAt: issueCreated, State: factory.ToDo, Labels: []string{"factory:g", "ready"},
	}, map[string]string{"factory:g": "alice", "ready": "alice"})
	if err != nil {
		t.Fatal(err)
	}
	store := openStore(t, sqlitetest.Path(t))
	p := newScopesPoller(t, store, tracker)
	p.Tracker = movedOnTracker{tracker}

	// When polling once
	err = p.PollOnce(t.Context())
	// Then the poll succeeds and admits nothing
	if err != nil {
		t.Errorf("PollOnce = %v, want nil", err)
	}
	items, err := store.ListWorkItems(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 0 {
		t.Errorf("work items = %+v, want none", items)
	}
}
