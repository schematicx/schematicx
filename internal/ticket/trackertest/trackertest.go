// Package trackertest holds the tests every ticket.Tracker must pass, and a small tracker in memory to run them on.
package trackertest

import (
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/schematicx/schematicx/internal/ticket"
)

// Harness is a tracker under test and a way to put tickets into it.
type Harness struct {
	Tracker ticket.Tracker
	// Repo is the repository the tickets are put in; their keys are Repo#1, Repo#2, ….
	Repo string
	// Put adds tk to the tracker, with each start signal given by the login startedBy names. It answers an error
	// wrapping ticket.ErrUnsupported when the tracker cannot hold tk's state.
	Put func(tk ticket.Ticket, startedBy map[string]string) error
}

var created = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

// The tracker's own fields are checked by each tracker's tests; these are what every tracker shares.
var trackerOwnFields = cmpopts.IgnoreFields(ticket.Ticket{}, "Tracker", "TrackerID", "URL")

// Run runs the shared tracker tests, each on a new harness from newTracker.
func Run(t *testing.T, newTracker func(t *testing.T) Harness) {
	t.Run("StartedListsTheTicketsNotDoneThatCarryTheSignal", func(t *testing.T) {
		// Given #1 to do with the signal, #2 to do without it and #3 done with it
		h := newTracker(t)
		toDo := sample(h, 1, ticket.ToDo, "factory:g", "ready")
		put(t, h, toDo, nil)
		put(t, h, sample(h, 2, ticket.ToDo, "bug"), nil)
		put(t, h, sample(h, 3, ticket.Done, "factory:g"), nil)

		// When listing the tickets started with factory:g
		got, err := h.Tracker.Started(t.Context(), h.Repo, "factory:g")
		if err != nil {
			t.Fatal(err)
		}

		// Then only #1 is listed, with its fields and labels
		if diff := cmp.Diff([]ticket.Ticket{toDo}, got, trackerOwnFields); diff != "" {
			t.Errorf("Started (-want +got):\n%s", diff)
		}
	})

	t.Run("ReadAnswersTheTicketAsTheTrackerHasIt", func(t *testing.T) {
		// Given #4, done
		h := newTracker(t)
		done := sample(h, 4, ticket.Done, "factory:g")
		put(t, h, done, nil)

		// When reading #4
		got, err := h.Tracker.Read(t.Context(), done.Key)
		if err != nil {
			t.Fatal(err)
		}

		// Then it answers #4's fields, done
		if diff := cmp.Diff(done, got, trackerOwnFields); diff != "" {
			t.Errorf("Read (-want +got):\n%s", diff)
		}
	})

	t.Run("ReadFailsForATicketThatIsNotThere", func(t *testing.T) {
		// Given a tracker without #9
		h := newTracker(t)

		// When reading #9
		_, err := h.Tracker.Read(t.Context(), key(h, 9))

		// Then it fails
		if err == nil {
			t.Error("Read = nil error, want a failure")
		}
	})

	t.Run("StartedByNamesWhoLastGaveEachSignal", func(t *testing.T) {
		// Given #5 whose factory:g was given by alice and ready by bob
		h := newTracker(t)
		tk := sample(h, 5, ticket.ToDo, "factory:g", "ready")
		put(t, h, tk, map[string]string{"factory:g": "alice", "ready": "bob"})

		// When reading who started #5
		got, err := h.Tracker.StartedBy(t.Context(), tk.Key)
		if err != nil {
			t.Fatal(err)
		}

		// Then factory:g names alice and ready bob
		if diff := cmp.Diff(map[string]string{"factory:g": "alice", "ready": "bob"}, got); diff != "" {
			t.Errorf("StartedBy (-want +got):\n%s", diff)
		}
	})

	t.Run("ATicketInProgressReadsInProgressUnlessTheTrackerCannotShowIt", func(t *testing.T) {
		// Given #6 put in progress
		h := newTracker(t)
		inProgress := sample(h, 6, ticket.InProgress, "factory:g")
		err := h.Put(inProgress, nil)
		if errors.Is(err, ticket.ErrUnsupported) {
			return
		}
		if err != nil {
			t.Fatalf("Put in progress = %v, want nil or an error wrapping ticket.ErrUnsupported", err)
		}

		// When reading #6
		got, err := h.Tracker.Read(t.Context(), inProgress.Key)
		if err != nil {
			t.Fatal(err)
		}

		// Then it is in progress
		if got.State != ticket.InProgress {
			t.Errorf("State = %q, want %q", got.State, ticket.InProgress)
		}
	})

	t.Run("SetStateReachesDoneAndBackToToDo", func(t *testing.T) {
		// Given #7, to do
		h := newTracker(t)
		tk := sample(h, 7, ticket.ToDo, "factory:g")
		put(t, h, tk, nil)

		// When setting it done as completed, then back to to do, reading it after each
		var states []ticket.State
		for _, change := range []ticket.StateChange{
			{State: ticket.Done, Reason: ticket.Completed},
			{State: ticket.ToDo},
		} {
			if err := h.Tracker.SetState(t.Context(), tk.Key, change); err != nil {
				t.Fatalf("SetState %s: %v", change.State, err)
			}
			got, err := h.Tracker.Read(t.Context(), tk.Key)
			if err != nil {
				t.Fatal(err)
			}
			states = append(states, got.State)
		}

		// Then it read done, then to do
		if diff := cmp.Diff([]ticket.State{ticket.Done, ticket.ToDo}, states); diff != "" {
			t.Errorf("states read (-want +got):\n%s", diff)
		}
	})

	t.Run("SetStateInProgressLeavesTheTicketNotDoneUnlessTheTrackerCannotShowIt", func(t *testing.T) {
		// Given #8, to do
		h := newTracker(t)
		tk := sample(h, 8, ticket.ToDo, "factory:g")
		put(t, h, tk, nil)

		// When setting it in progress, moved to station build
		err := h.Tracker.SetState(t.Context(), tk.Key, ticket.StateChange{State: ticket.InProgress, Factory: "g", To: "build"})
		if errors.Is(err, ticket.ErrUnsupported) {
			return
		}
		if err != nil {
			t.Fatalf("SetState in progress = %v, want nil or an error wrapping ticket.ErrUnsupported", err)
		}

		// Then it reads in progress, or to do for a tracker that shows in progress by the station alone
		got, err := h.Tracker.Read(t.Context(), tk.Key)
		if err != nil {
			t.Fatal(err)
		}
		if got.State != ticket.InProgress && got.State != ticket.ToDo {
			t.Errorf("State = %q, want %q or %q", got.State, ticket.InProgress, ticket.ToDo)
		}
	})
}

func key(h Harness, n int) string { return h.Repo + "#" + strconv.Itoa(n) }

func sample(h Harness, n int, state ticket.State, labels ...string) ticket.Ticket {
	digit := strconv.Itoa(n)
	return ticket.Ticket{
		Key: key(h, n), Title: "Ticket " + digit, Text: "Text of " + digit, Author: "octo",
		CreatedAt: created.Add(time.Duration(n) * time.Minute), State: state, Labels: labels,
	}
}

func put(t *testing.T, h Harness, tk ticket.Ticket, startedBy map[string]string) {
	t.Helper()
	if err := h.Put(tk, startedBy); err != nil {
		t.Fatalf("put %s: %v", tk.Key, err)
	}
}
