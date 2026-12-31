package github_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/ticket"
)

func TestIssueTrackerCreateSubTask_MarksTheIssueBlockedByEachBlockersID(t *testing.T) {
	// Given acme/widgets#7 with sub-issue #101
	tracker, fake := newIssueTracker(t)
	fake.put("acme/widgets#7", map[string]any{"id": 1007, "number": 7, "state": "open"}, nil)
	first, err := tracker.CreateSubTask(t.Context(), "acme/widgets#7", ticket.NewSubTask{Title: "Add", Text: "Add it."})
	if err != nil {
		t.Fatal(err)
	}

	// When creating a sub-task blocked by #101
	second, err := tracker.CreateSubTask(t.Context(), "acme/widgets#7",
		ticket.NewSubTask{Title: "Test", Text: "Test it.", BlockedBy: []string{first.Key}})
	if err != nil {
		t.Fatal(err)
	}

	// Then GitHub marked #102 blocked by #101's id
	if diff := cmp.Diff([]string{"block acme/widgets#102 by 1101"}, fake.written()); diff != "" {
		t.Errorf("writes (-want +got):\n%s", diff)
	}
	if second.Key != "acme/widgets#102" {
		t.Errorf("Key = %q, want acme/widgets#102", second.Key)
	}
}

func TestIssueTrackerCreateSubTask_ABlockerGitHubRefusesAnswersTheSubTaskWithABlockerError(t *testing.T) {
	// Given acme/widgets#7 with sub-issue #101, and a GitHub refusing blocked_by
	tracker, fake := newIssueTracker(t)
	fake.put("acme/widgets#7", map[string]any{"id": 1007, "number": 7, "state": "open"}, nil)
	first, err := tracker.CreateSubTask(t.Context(), "acme/widgets#7", ticket.NewSubTask{Title: "Add", Text: "Add it."})
	if err != nil {
		t.Fatal(err)
	}
	fake.failBlockers = true

	// When creating a sub-task blocked by #101
	second, err := tracker.CreateSubTask(t.Context(), "acme/widgets#7",
		ticket.NewSubTask{Title: "Test", Text: "Test it.", BlockedBy: []string{first.Key}})

	// Then the sub-task is answered with a BlockerError naming #101, and it is a sub-issue of #7
	var blocker *ticket.BlockerError
	if !errors.As(err, &blocker) || blocker.Blocker != first.Key {
		t.Fatalf("err = %v, want a BlockerError naming %s", err, first.Key)
	}
	subs, err := tracker.SubTasks(t.Context(), "acme/widgets#7")
	if err != nil {
		t.Fatal(err)
	}
	if len(subs) != 2 || subs[1].Key != second.Key {
		t.Errorf("SubTasks = %v, want #101 and %s", subs, second.Key)
	}
}

func TestIssueTrackerBlockers_NamesTheSubTaskEachSubTaskWasCreatedBlockedBy(t *testing.T) {
	// Given acme/widgets#7 with sub-issue #101 and #102, created blocked by #101
	tracker, fake := newIssueTracker(t)
	fake.put("acme/widgets#7", map[string]any{"id": 1007, "number": 7, "state": "open"}, nil)
	first, err := tracker.CreateSubTask(t.Context(), "acme/widgets#7", ticket.NewSubTask{Title: "Add", Text: "Add it."})
	if err != nil {
		t.Fatal(err)
	}
	second, err := tracker.CreateSubTask(t.Context(), "acme/widgets#7",
		ticket.NewSubTask{Title: "Test", Text: "Test it.", BlockedBy: []string{first.Key}})
	if err != nil {
		t.Fatal(err)
	}

	// When reading #102's blockers
	blockers, err := tracker.Blockers(t.Context(), second.Key)
	// Then they are #101 alone
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, b := range blockers {
		keys = append(keys, b.Key)
	}
	if diff := cmp.Diff([]string{first.Key}, keys); diff != "" {
		t.Errorf("blockers (-want +got):\n%s", diff)
	}
}

func TestIssueTrackerLinkSubTask_MarksTheLinkedIssueBlockedByEachBlocker(t *testing.T) {
	// Given acme/widgets#7 with sub-issue #101, and issue #150 that is no sub-issue and has no blockers
	tracker, fake := newIssueTracker(t)
	fake.put("acme/widgets#7", map[string]any{"id": 1007, "number": 7, "state": "open"}, nil)
	first, err := tracker.CreateSubTask(t.Context(), "acme/widgets#7", ticket.NewSubTask{Title: "Add", Text: "Add it."})
	if err != nil {
		t.Fatal(err)
	}
	fake.put("acme/widgets#150", map[string]any{"id": 1150, "number": 150, "state": "open"}, nil)

	// When linking #150 as a sub-task of #7 blocked by #101
	err = tracker.LinkSubTask(t.Context(), "acme/widgets#7", "acme/widgets#150", []string{first.Key})
	// Then GitHub marked #150 blocked by #101's id
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]string{"block acme/widgets#150 by 1101"}, fake.written()); diff != "" {
		t.Errorf("writes (-want +got):\n%s", diff)
	}
}

func TestIssueTrackerLinkSubTask_LeavesABlockerTheIssueIsAlreadyMarkedBlockedByAsItIs(t *testing.T) {
	// Given acme/widgets#7 with sub-issues #101 and #102, created blocked by #101
	tracker, fake := newIssueTracker(t)
	fake.put("acme/widgets#7", map[string]any{"id": 1007, "number": 7, "state": "open"}, nil)
	first, err := tracker.CreateSubTask(t.Context(), "acme/widgets#7", ticket.NewSubTask{Title: "Add", Text: "Add it."})
	if err != nil {
		t.Fatal(err)
	}
	second, err := tracker.CreateSubTask(t.Context(), "acme/widgets#7",
		ticket.NewSubTask{Title: "Test", Text: "Test it.", BlockedBy: []string{first.Key}})
	if err != nil {
		t.Fatal(err)
	}

	// When linking #102 again blocked by #101
	err = tracker.LinkSubTask(t.Context(), "acme/widgets#7", second.Key, []string{first.Key})
	// Then GitHub was asked to mark #102 blocked by #101 only once, at its creation
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]string{"block acme/widgets#102 by 1101"}, fake.written()); diff != "" {
		t.Errorf("writes (-want +got):\n%s", diff)
	}
}

func TestIssueTrackerLinkSubTask_RefusesAClosedIssueWithoutLinkingIt(t *testing.T) {
	// Given acme/widgets#7, and issue #150 that a person closed
	tracker, fake := newIssueTracker(t)
	fake.put("acme/widgets#7", map[string]any{"id": 1007, "number": 7, "state": "open"}, nil)
	fake.put("acme/widgets#150", map[string]any{"id": 1150, "number": 150, "state": "closed"}, nil)

	// When linking #150 as a sub-task of #7
	err := tracker.LinkSubTask(t.Context(), "acme/widgets#7", "acme/widgets#150", nil)

	// Then the error is ErrTicketClosed and #7 has no sub-issue
	if !errors.Is(err, ticket.ErrTicketClosed) {
		t.Errorf("err = %v, want ErrTicketClosed", err)
	}
	subs, err := tracker.SubTasks(t.Context(), "acme/widgets#7")
	if err != nil {
		t.Fatal(err)
	}
	if len(subs) != 0 {
		t.Errorf("SubTasks = %v, want none", subs)
	}
}

// lostAnswerError is an error whose request went out but whose answer never came back.
type lostAnswerError struct{}

func (lostAnswerError) Error() string        { return "the answer was lost" }
func (lostAnswerError) OutcomeUnknown() bool { return true }

// lostCreate is an IssueClient whose CreateIssue answers lostAnswerError, after calling through when reached is set.
type lostCreate struct {
	github.IssueClient
	reached bool
}

func (c lostCreate) CreateIssue(ctx context.Context, repo, title, body string) (github.CreatedIssue, error) {
	if c.reached {
		if _, err := c.IssueClient.CreateIssue(ctx, repo, title, body); err != nil {
			return github.CreatedIssue{}, err
		}
	}
	return github.CreatedIssue{}, lostAnswerError{}
}

func TestIssueTrackerCreateSubTask_FindsTheIssueGitHubCreatedWhenTheAnswerWasLost(t *testing.T) {
	// Given acme/widgets#7 with sub-issue #101, and a GitHub that creates the next issue but whose answer is lost
	tracker, fake := newIssueTracker(t)
	fake.put("acme/widgets#7", map[string]any{"id": 1007, "number": 7, "state": "open"}, nil)
	first, err := tracker.CreateSubTask(t.Context(), "acme/widgets#7", ticket.NewSubTask{Title: "Add", Text: "Add it."})
	if err != nil {
		t.Fatal(err)
	}
	lost := github.NewIssueTracker(lostCreate{IssueClient: tracker.Client, reached: true})

	// When creating a sub-task blocked by #101
	second, err := lost.CreateSubTask(t.Context(), "acme/widgets#7",
		ticket.NewSubTask{Title: "Test", Text: "Test it.", BlockedBy: []string{first.Key}})
	if err != nil {
		t.Fatal(err)
	}

	// Then the one issue GitHub created is answered, marked blocked by #101 and linked as a sub-issue of #7
	if second.Key != "acme/widgets#102" {
		t.Errorf("Key = %q, want acme/widgets#102", second.Key)
	}
	issues, err := tracker.Client.ListIssues(t.Context(), "acme/widgets", "all", "", 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 3 {
		t.Errorf("GitHub holds %d issues, want #7, #101 and #102", len(issues))
	}
	if diff := cmp.Diff([]string{"block acme/widgets#102 by 1101"}, fake.written()); diff != "" {
		t.Errorf("writes (-want +got):\n%s", diff)
	}
	subs, err := tracker.SubTasks(t.Context(), "acme/widgets#7")
	if err != nil {
		t.Fatal(err)
	}
	if len(subs) != 2 || subs[1].Key != "acme/widgets#102" {
		t.Errorf("SubTasks = %v, want #101 and #102", subs)
	}
}

func TestIssueTrackerCreateSubTask_AnswersNoIssueWhenTheLostRequestNeverReachedGitHub(t *testing.T) {
	// Given acme/widgets#7, and a GitHub the create request never reached though its answer was lost
	tracker, fake := newIssueTracker(t)
	fake.put("acme/widgets#7", map[string]any{"id": 1007, "number": 7, "state": "open"}, nil)
	lost := github.NewIssueTracker(lostCreate{IssueClient: tracker.Client})

	// When creating a sub-task
	got, err := lost.CreateSubTask(t.Context(), "acme/widgets#7", ticket.NewSubTask{Title: "Add", Text: "Add it."})

	// Then no issue is answered, the error keeps the lost answer, and nothing was created or linked
	if err == nil || got.Key != "" {
		t.Fatalf("CreateSubTask = %q, %v; want no key and an error", got.Key, err)
	}
	var unknown lostAnswerError
	if !errors.As(err, &unknown) {
		t.Errorf("err = %v, want it to wrap the lost answer", err)
	}
	issues, err := tracker.Client.ListIssues(t.Context(), "acme/widgets", "all", "", 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 1 {
		t.Errorf("GitHub holds %d issues, want only #7", len(issues))
	}
	subs, err := tracker.SubTasks(t.Context(), "acme/widgets#7")
	if err != nil {
		t.Fatal(err)
	}
	if len(subs) != 0 {
		t.Errorf("SubTasks = %v, want none", subs)
	}
}
