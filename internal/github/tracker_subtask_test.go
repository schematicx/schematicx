package github_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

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
// Its lists answer listErr when that is set, and issue texts without their trailing newlines.
type lostCreate struct {
	github.IssueClient
	reached bool
	listErr error
}

func (c lostCreate) CreateIssue(ctx context.Context, repo, title, body string) (github.CreatedIssue, error) {
	if c.reached {
		if _, err := c.IssueClient.CreateIssue(ctx, repo, title, body); err != nil {
			return github.CreatedIssue{}, err
		}
	}
	return github.CreatedIssue{}, lostAnswerError{}
}

func (c lostCreate) NewestIssues(ctx context.Context, repo string) ([]github.Issue, error) {
	if c.listErr != nil {
		return nil, c.listErr
	}
	issues, err := c.IssueClient.NewestIssues(ctx, repo)
	for i := range issues {
		issues[i].Body = strings.TrimRight(issues[i].Body, "\n")
	}
	return issues, err
}

// issueCount is how many issues acme/widgets has.
func issueCount(t *testing.T, tracker github.IssueTracker) int {
	t.Helper()
	issues, err := tracker.Client.ListIssues(t.Context(), "acme/widgets", "all", "", 100)
	if err != nil {
		t.Fatal(err)
	}
	return len(issues)
}

func TestIssueTrackerCreateSubTask_FindsAndLinksTheIssueGitHubCreatedWhenTheAnswerWasLost(t *testing.T) {
	// Given acme/widgets#7 with sub-issue #101, and a GitHub that creates the next issue but whose answer is lost
	tracker, fake := newIssueTracker(t)
	fake.put("acme/widgets#7", map[string]any{"id": 1007, "number": 7, "state": "open"}, nil)
	first, err := tracker.CreateSubTask(t.Context(), "acme/widgets#7", ticket.NewSubTask{Title: "Add", Text: "Add it."})
	if err != nil {
		t.Fatal(err)
	}
	lost := github.IssueTracker{Client: lostCreate{IssueClient: tracker.Client, reached: true}, Login: factoryLogin}

	// When creating a sub-task blocked by #101
	second, err := lost.CreateSubTask(t.Context(), "acme/widgets#7",
		ticket.NewSubTask{Title: "Test", Text: "Test it.\n", BlockedBy: []string{first.Key}, Attempt: "a1"})
	if err != nil {
		t.Fatal(err)
	}

	// Then the one issue GitHub created is answered, marked blocked by #101 and linked as a sub-issue of #7
	if second.Key != "acme/widgets#102" {
		t.Errorf("Key = %q, want acme/widgets#102", second.Key)
	}
	if n := issueCount(t, tracker); n != 3 {
		t.Errorf("GitHub holds %d issues, want #7, #101 and #102", n)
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
	// Given acme/widgets#7, an older issue created for the same task by another attempt, and a GitHub the create request
	// never reached though its answer was lost
	tracker, fake := newIssueTracker(t)
	fake.put("acme/widgets#7", map[string]any{"id": 1007, "number": 7, "state": "open"}, nil)
	in := ticket.NewSubTask{Title: "Add", Text: "Add it.", Attempt: "a1"}
	if _, err := tracker.CreateSubTask(t.Context(), "acme/widgets#7", in); err != nil {
		t.Fatal(err)
	}
	lost := github.IssueTracker{
		Client: lostCreate{IssueClient: tracker.Client}, LookDelay: time.Minute, Login: factoryLogin,
	}

	// When creating the sub-task with an attempt of its own
	in.Attempt = "a2"
	got, err := lost.CreateSubTask(t.Context(), "acme/widgets#7", in)

	// Then no issue is answered, the error says it may exist, and nothing was created
	if got.Key != "" || !errors.Is(err, ticket.ErrMayExist) {
		t.Errorf("CreateSubTask = %q, %v; want no key and ErrMayExist", got.Key, err)
	}
	if n := issueCount(t, tracker); n != 2 {
		t.Errorf("GitHub holds %d issues, want #7 and the older one", n)
	}
}

func TestIssueTrackerCreateSubTask_LinksTheIssueOfAnEarlierAttemptInsteadOfCreatingAnother(t *testing.T) {
	// Given acme/widgets#7, and an issue created for a sub-task whose answer was lost and whose lookup failed
	tracker, fake := newIssueTracker(t)
	fake.put("acme/widgets#7", map[string]any{"id": 1007, "number": 7, "state": "open"}, nil)
	in := ticket.NewSubTask{Title: "Add", Text: "Add it.", Attempt: "a1"}
	lost := github.IssueTracker{
		Client:    lostCreate{IssueClient: tracker.Client, reached: true, listErr: errors.New("bad gateway")},
		LookDelay: time.Minute, Login: factoryLogin,
	}
	if _, err := lost.CreateSubTask(t.Context(), "acme/widgets#7", in); !errors.Is(err, ticket.ErrMayExist) {
		t.Fatalf("err = %v, want ErrMayExist", err)
	}

	// When creating the sub-task again with the same attempt and another wording
	in.Text, in.MayExist = "Add it now.", true
	got, err := tracker.CreateSubTask(t.Context(), "acme/widgets#7", in)
	if err != nil {
		t.Fatal(err)
	}

	// Then the issue created first is answered as the sub-task, and no other was created
	if n := issueCount(t, tracker); got.Key != "acme/widgets#101" || n != 2 {
		t.Errorf("Key = %q with %d issues, want acme/widgets#101 with #7 and #101", got.Key, n)
	}
}

// lostSubTask creates a sub-task "Add" of acme/widgets#7 with attempt a1 whose answer was lost and whose lookup failed,
// and answers what a later call creates it with.
func lostSubTask(t *testing.T, tracker github.IssueTracker, fake *issueGitHub) ticket.NewSubTask {
	t.Helper()
	fake.put("acme/widgets#7", map[string]any{"id": 1007, "number": 7, "state": "open"}, nil)
	in := ticket.NewSubTask{Title: "Add", Text: "Add it.", Attempt: "a1"}
	lost := github.IssueTracker{
		Client:    lostCreate{IssueClient: tracker.Client, reached: true, listErr: errors.New("bad gateway")},
		LookDelay: time.Minute, Login: factoryLogin,
	}
	if _, err := lost.CreateSubTask(t.Context(), "acme/widgets#7", in); !errors.Is(err, ticket.ErrMayExist) {
		t.Fatalf("err = %v, want ErrMayExist", err)
	}
	in.MayExist = true
	return in
}

func TestIssueTrackerCreateSubTask_PassesByAStrangersCopyOfTheLostIssue(t *testing.T) {
	// Given the factory's issue #101 whose answer was lost, and a stranger's newer issue #150 with the same text
	tracker, fake := newIssueTracker(t)
	in := lostSubTask(t, tracker, fake)
	original, err := tracker.Client.Issue(t.Context(), "acme/widgets", 101)
	if err != nil {
		t.Fatal(err)
	}
	fake.put("acme/widgets#150", map[string]any{
		"id": 1150, "number": 150, "state": "open", "body": original.Body, "created_at": "2030-01-01T00:00:00Z",
		"user": map[string]any{"login": "stranger"},
	}, nil)

	// When creating the sub-task again
	got, err := tracker.CreateSubTask(t.Context(), "acme/widgets#7", in)
	// Then the factory's own issue is answered
	if err != nil || got.Key != "acme/widgets#101" {
		t.Errorf("CreateSubTask = %q, %v; want acme/widgets#101", got.Key, err)
	}
}

func TestIssueTrackerCreateSubTask_FindsTheLostIssueInARepoWithManyPagesOfClosedPullRequests(t *testing.T) {
	// Given a lost issue #101 among the newest entries of a GitHub that fails on any page of older pull requests
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/widgets/issues", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Has("page") {
			http.Error(w, `{"message":"read past the newest entries"}`, http.StatusBadGateway)
			return
		}
		w.Header().Set("Link", `<http://`+r.Host+r.URL.Path+`?page=2>; rel="next"`)
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{"id": 1102, "number": 102, "state": "closed", "pull_request": map[string]any{"url": "x"}},
			{
				"id": 1101, "number": 101, "state": "open", "user": map[string]any{"login": "factory-bot"},
				"body": "Add it.\n\n<!-- schematicx kind=subtask ref=acme/widgets#7/a1 -->",
			},
		})
	})
	mux.HandleFunc("POST /repos/acme/widgets/issues/7/sub_issues", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{}`)
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	tracker := github.IssueTracker{
		Client:    &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")},
		LookDelay: time.Minute, Login: factoryLogin,
	}

	// When creating the sub-task again
	got, err := tracker.CreateSubTask(t.Context(), "acme/widgets#7",
		ticket.NewSubTask{Title: "Add", Text: "Add it.", Attempt: "a1", MayExist: true})
	// Then #101 is answered as the sub-task
	if err != nil || got.Key != "acme/widgets#101" {
		t.Errorf("CreateSubTask = %q, %v; want acme/widgets#101", got.Key, err)
	}
}

func TestIssueTrackerCreateSubTask_AnswersALostIssueClosedSinceWithoutLinkingOrReplacingIt(t *testing.T) {
	// Given the factory's issue #101 whose answer was lost, closed since
	tracker, fake := newIssueTracker(t)
	in := lostSubTask(t, tracker, fake)
	if err := tracker.Client.CloseIssue(t.Context(), "acme/widgets", 101, "completed"); err != nil {
		t.Fatal(err)
	}

	// When creating the sub-task again
	got, err := tracker.CreateSubTask(t.Context(), "acme/widgets#7", in)

	// Then #101 is answered as closed, no other issue was created and #7 has no sub-issue
	if got.Key != "acme/widgets#101" || !errors.Is(err, ticket.ErrTicketClosed) {
		t.Errorf("CreateSubTask = %q, %v; want acme/widgets#101 and ErrTicketClosed", got.Key, err)
	}
	if n := issueCount(t, tracker); n != 2 {
		t.Errorf("GitHub holds %d issues, want #7 and #101", n)
	}
	if subs, err := tracker.SubTasks(t.Context(), "acme/widgets#7"); err != nil || len(subs) != 0 {
		t.Errorf("SubTasks = %v, %v; want none", subs, err)
	}
}
