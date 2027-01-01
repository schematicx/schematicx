// Package trackertest holds the tests every ticket.Tracker must pass, and a small tracker in memory to run them on.
package trackertest

import (
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/ticket"
)

// Harness is a tracker under test and a way to put tickets into it.
type Harness struct {
	Tracker ticket.Tracker
	// Repo is the repository, or the tracker's other scope such as a Jira project, the tickets are put in.
	Repo string
	// Key is the key of the scope's ticket numbered n; nil means Repo#n.
	Key func(n int) string
	// Put adds tk to the tracker, with each start signal given by the login startedBy names. It answers an error
	// wrapping ticket.ErrUnsupported when the tracker cannot hold tk's state.
	Put func(tk factory.Ticket, startedBy map[string]string) error
	// Comments answers the comments the ticket with key got, oldest first, each as the tracker keeps it; nil for a
	// tracker that cannot comment.
	Comments func(key string) []string
	// Unsupported are the operations the tracker answers ticket.ErrUnsupported to; every other one must work.
	Unsupported []Operation
	// ForwardOnly tells that SetState never moves a ticket back, so setting a done ticket to do is not tested.
	ForwardOnly bool
}

// Operation is something a tracker may lack.
type Operation string

// The operations a tracker may lack.
const (
	PutInProgress Operation = "put a ticket in progress"
	SetState      Operation = "SetState to done and to do"
	SetInProgress Operation = "SetState in progress"
	SubTasks      Operation = "SubTasks"
	CreateSubTask Operation = "CreateSubTask"
	Blockers      Operation = "Blockers"
	AddLabel      Operation = "AddLabel"
	List          Operation = "List"
	Comment       Operation = "Comment"
)

// lacks reports whether h's tracker lacks op, and ends the test when err, op's answer, says otherwise than Unsupported.
func (h Harness) lacks(t *testing.T, op Operation, err error) bool {
	t.Helper()
	declared := slices.Contains(h.Unsupported, op)
	if got := errors.Is(err, ticket.ErrUnsupported); got != declared {
		t.Fatalf("%s = %v, want an error wrapping ticket.ErrUnsupported: %t", op, err, declared)
	}
	return declared
}

var created = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

// The tracker's own fields are checked by each tracker's tests; these are what every tracker shares.
var trackerOwnFields = cmpopts.IgnoreFields(factory.Ticket{}, "Tracker", "TrackerID", "URL")

// Run runs the shared tracker tests, each on a new harness from newTracker.
func Run(t *testing.T, newTracker func(t *testing.T) Harness) {
	t.Run("StartedListsTheTicketsNotDoneThatCarryTheSignal", func(t *testing.T) {
		// Given #1 to do with the signal, #2 to do without it and #3 done with it
		h := newTracker(t)
		toDo := sample(h, 1, factory.ToDo, "factory:g", "ready")
		put(t, h, toDo, nil)
		put(t, h, sample(h, 2, factory.ToDo, "bug"), nil)
		put(t, h, sample(h, 3, factory.Done, "factory:g"), nil)

		// When listing the tickets started with factory:g
		got, err := h.Tracker.Started(t.Context(), h.Repo, "factory:g")
		if err != nil {
			t.Fatal(err)
		}

		// Then only #1 is listed, with its fields and labels
		if diff := cmp.Diff([]factory.Ticket{toDo}, got, trackerOwnFields); diff != "" {
			t.Errorf("Started (-want +got):\n%s", diff)
		}
	})

	t.Run("ReadAnswersTheTicketAsTheTrackerHasIt", func(t *testing.T) {
		// Given #4, done
		h := newTracker(t)
		done := sample(h, 4, factory.Done, "factory:g")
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
		tk := sample(h, 5, factory.ToDo, "factory:g", "ready")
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
		inProgress := sample(h, 6, factory.InProgress, "factory:g")
		err := h.Put(inProgress, nil)
		if h.lacks(t, PutInProgress, err) {
			return
		}
		if err != nil {
			t.Fatalf("Put in progress = %v, want nil", err)
		}

		// When reading #6
		got, err := h.Tracker.Read(t.Context(), inProgress.Key)
		if err != nil {
			t.Fatal(err)
		}

		// Then it is in progress
		if got.State != factory.InProgress {
			t.Errorf("State = %q, want %q", got.State, factory.InProgress)
		}
	})

	t.Run("SetStateReachesDoneAndBackToToDoUnlessTheTrackerCannotWrite", func(t *testing.T) {
		// Given #7, to do
		h := newTracker(t)
		tk := sample(h, 7, factory.ToDo, "factory:g")
		put(t, h, tk, nil)

		// When setting it done as completed, then back to to do unless the tracker only moves forward, reading it after
		// each
		changes := []ticket.StateChange{{State: factory.Done, Reason: ticket.Completed}}
		want := []factory.State{factory.Done}
		if !h.ForwardOnly {
			changes = append(changes, ticket.StateChange{State: factory.ToDo})
			want = append(want, factory.ToDo)
		}
		var states []factory.State
		for _, change := range changes {
			err := h.Tracker.SetState(t.Context(), tk.Key, change)
			if h.lacks(t, SetState, err) {
				continue
			}
			if err != nil {
				t.Fatalf("SetState %s: %v", change.State, err)
			}
			got, err := h.Tracker.Read(t.Context(), tk.Key)
			if err != nil {
				t.Fatal(err)
			}
			states = append(states, got.State)
		}
		if slices.Contains(h.Unsupported, SetState) {
			return
		}

		// Then it read done, then to do
		if diff := cmp.Diff(want, states); diff != "" {
			t.Errorf("states read (-want +got):\n%s", diff)
		}
	})

	t.Run("SetStateInProgressLeavesTheTicketNotDoneUnlessTheTrackerCannotShowIt", func(t *testing.T) {
		// Given #8, to do
		h := newTracker(t)
		tk := sample(h, 8, factory.ToDo, "factory:g")
		put(t, h, tk, nil)

		// When setting it in progress, moved to station build
		err := h.Tracker.SetState(t.Context(), tk.Key, ticket.StateChange{State: factory.InProgress, Factory: "g", To: "build"})
		if h.lacks(t, SetInProgress, err) {
			return
		}
		if err != nil {
			t.Fatalf("SetState in progress = %v, want nil", err)
		}

		// Then it reads in progress, or to do for a tracker that shows in progress by the station alone
		got, err := h.Tracker.Read(t.Context(), tk.Key)
		if err != nil {
			t.Fatal(err)
		}
		if got.State != factory.InProgress && got.State != factory.ToDo {
			t.Errorf("State = %q, want %q or %q", got.State, factory.InProgress, factory.ToDo)
		}
	})

	t.Run("SubTasksOfATicketWithoutSubTasksIsEmptyUnlessTheTrackerCannotReadThem", func(t *testing.T) {
		// Given #9 without sub-tasks
		h := newTracker(t)
		tk := sample(h, 9, factory.ToDo, "factory:g")
		put(t, h, tk, nil)

		// When listing its sub-tasks
		got, err := h.Tracker.SubTasks(t.Context(), tk.Key)
		if h.lacks(t, SubTasks, err) {
			return
		}
		if err != nil {
			t.Fatal(err)
		}

		// Then there are none
		if len(got) != 0 {
			t.Errorf("SubTasks = %v, want none", got)
		}
	})

	t.Run("BlockersOfATicketWithoutBlockersIsEmptyUnlessTheTrackerCannotReadThem", func(t *testing.T) {
		// Given #13 without blockers
		h := newTracker(t)
		tk := sample(h, 13, factory.ToDo, "factory:g")
		put(t, h, tk, nil)

		// When reading its blockers
		got, err := h.Tracker.Blockers(t.Context(), tk.Key)
		if h.lacks(t, Blockers, err) {
			return
		}
		if err != nil {
			t.Fatal(err)
		}

		// Then there are none
		if len(got) != 0 {
			t.Errorf("Blockers = %v, want none", got)
		}
	})

	t.Run("CreatedSubTasksAreListedInOrderUnlessTheTrackerCannotCreateThem", func(t *testing.T) {
		// Given #10, to do
		h := newTracker(t)
		parent := sample(h, 10, factory.ToDo, "factory:g")
		put(t, h, parent, nil)

		// When creating two sub-tasks of it, the second blocked by the first
		first, err := h.Tracker.CreateSubTask(t.Context(), parent.Key,
			ticket.NewSubTask{Title: "Add the label", Text: "## Why\n\nIt has none.\n"})
		if h.lacks(t, CreateSubTask, err) {
			subs, err := h.Tracker.SubTasks(t.Context(), parent.Key)
			if !h.lacks(t, SubTasks, err) && (err != nil || len(subs) != 0) {
				t.Errorf("SubTasks after an unsupported create = %v, %v; want none", subs, err)
			}
			return
		}
		if err != nil {
			t.Fatalf("CreateSubTask = %v, want nil", err)
		}
		second, err := h.Tracker.CreateSubTask(t.Context(), parent.Key,
			ticket.NewSubTask{Title: "Test the label", Text: "Test it.", BlockedBy: []string{first.Key}})
		if err != nil {
			t.Fatal(err)
		}

		// Then both are to do and listed in the order they were created, as they were answered
		subs, err := h.Tracker.SubTasks(t.Context(), parent.Key)
		if err != nil {
			t.Fatal(err)
		}
		want := []factory.Ticket{
			{Key: first.Key, Title: "Add the label", Text: "## Why\n\nIt has none.\n", State: factory.ToDo},
			{Key: second.Key, Title: "Test the label", Text: "Test it.", State: factory.ToDo},
		}
		subTaskFields := cmpopts.IgnoreFields(factory.Ticket{}, "Tracker", "TrackerID", "URL", "Author", "CreatedAt", "Labels")
		if diff := cmp.Diff(want, subs, subTaskFields); diff != "" {
			t.Errorf("SubTasks (-want +got):\n%s", diff)
		}
		if diff := cmp.Diff(want, []factory.Ticket{first, second}, subTaskFields); diff != "" {
			t.Errorf("created (-want +got):\n%s", diff)
		}

		// And the second's blockers name the first, to do, unless the tracker cannot read blockers
		blockers, err := h.Tracker.Blockers(t.Context(), second.Key)
		if h.lacks(t, Blockers, err) {
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		var got []factory.Ticket
		for _, b := range blockers {
			got = append(got, factory.Ticket{Key: b.Key, State: b.State})
		}
		if diff := cmp.Diff([]factory.Ticket{{Key: first.Key, State: factory.ToDo}}, got); diff != "" {
			t.Errorf("Blockers of the second (-want +got):\n%s", diff)
		}
	})

	t.Run("AddLabelPutsTheLabelOnTheTicketOnceUnlessTheTrackerCannotWrite", func(t *testing.T) {
		// Given #6 to do with ready
		h := newTracker(t)
		put(t, h, sample(h, 6, factory.ToDo, "ready"), nil)

		// When adding done twice
		for range 2 {
			err := h.Tracker.AddLabel(t.Context(), key(h, 6), "done")
			if h.lacks(t, AddLabel, err) {
				return
			}
			if err != nil {
				t.Fatal(err)
			}
		}

		// Then the ticket carries ready and done, done once
		got, err := h.Tracker.Read(t.Context(), key(h, 6))
		if err != nil {
			t.Fatal(err)
		}
		byName := cmpopts.SortSlices(func(a, b string) bool { return a < b })
		if diff := cmp.Diff([]string{"done", "ready"}, got.Labels, byName); diff != "" {
			t.Errorf("labels (-want +got):\n%s", diff)
		}
	})

	t.Run("ListAnswersTheTicketsInTheStateCarryingTheLabelNewestFirstUpToTheLimitUnlessTheTrackerCannotList", func(t *testing.T) {
		tests := []struct {
			name  string
			query ticket.ListQuery
			want  []int
		}{
			{name: "not done", query: ticket.ListQuery{States: ticket.NotDone, Limit: 10}, want: []int{4, 2, 1}},
			{name: "done", query: ticket.ListQuery{States: ticket.DoneOnly, Limit: 10}, want: []int{3}},
			{name: "any state", query: ticket.ListQuery{States: ticket.AnyState, Limit: 10}, want: []int{4, 3, 2, 1}},
			{name: "label", query: ticket.ListQuery{States: ticket.AnyState, Label: "bug", Limit: 10}, want: []int{3, 1}},
			{name: "limit", query: ticket.ListQuery{States: ticket.AnyState, Limit: 2}, want: []int{4, 3}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				// Given #1 to do with bug, #2 to do, #3 done with bug and #4 to do, each opened after the one before
				h := newTracker(t)
				tickets := map[int]factory.Ticket{
					1: sample(h, 1, factory.ToDo, "bug"), 2: sample(h, 2, factory.ToDo),
					3: sample(h, 3, factory.Done, "bug"), 4: sample(h, 4, factory.ToDo, "ready"),
				}
				for n := 1; n <= 4; n++ {
					put(t, h, tickets[n], nil)
				}

				// When listing the repo's tickets with the query
				got, err := h.Tracker.List(t.Context(), h.Repo, tt.query)
				if h.lacks(t, List, err) {
					return
				}
				if err != nil {
					t.Fatal(err)
				}

				// Then the tickets the query picks are listed newest first with their fields and labels
				var want []factory.Ticket
				for _, n := range tt.want {
					want = append(want, tickets[n])
				}
				if diff := cmp.Diff(want, got, trackerOwnFields, cmpopts.EquateEmpty()); diff != "" {
					t.Errorf("List (-want +got):\n%s", diff)
				}
			})
		}
	})

	t.Run("CommentArrivesAsMarkdownUnlessTheTrackerCannotWrite", func(t *testing.T) {
		// Given #11, to do
		h := newTracker(t)
		tk := sample(h, 11, factory.ToDo, "factory:g")
		put(t, h, tk, nil)

		// When commenting Markdown on it
		markdown := "Skipped: **covered** by #9\n\n- one\n- two\n\n<!-- schematicx kind=skip ref=G-1 -->"
		err := h.Tracker.Comment(t.Context(), tk.Key, markdown)
		if h.lacks(t, Comment, err) {
			return
		}
		if err != nil {
			t.Fatal(err)
		}

		// Then #11 has that one comment, as Markdown
		if diff := cmp.Diff([]string{markdown}, h.Comments(tk.Key)); diff != "" {
			t.Errorf("comments (-want +got):\n%s", diff)
		}
	})

	t.Run("CommentOnATicketThatIsNotThereFails", func(t *testing.T) {
		// Given a tracker without #12
		h := newTracker(t)

		// When commenting on #12
		err := h.Tracker.Comment(t.Context(), key(h, 12), "Hello")

		// Then it fails
		if err == nil {
			t.Error("Comment = nil error, want a failure")
		}
	})
}

func key(h Harness, n int) string {
	if h.Key != nil {
		return h.Key(n)
	}
	return h.Repo + "#" + strconv.Itoa(n)
}

func sample(h Harness, n int, state factory.State, labels ...string) factory.Ticket {
	digit := strconv.Itoa(n)
	return factory.Ticket{
		Key: key(h, n), Title: "Ticket " + digit, Text: "Text of " + digit, Author: "octo",
		CreatedAt: created.Add(time.Duration(n) * time.Minute), State: state, Labels: labels,
	}
}

func put(t *testing.T, h Harness, tk factory.Ticket, startedBy map[string]string) {
	t.Helper()
	if err := h.Put(tk, startedBy); err != nil {
		t.Fatalf("put %s: %v", tk.Key, err)
	}
}
