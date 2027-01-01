package jira_test

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/jira"
	"github.com/schematicx/schematicx/internal/ticket"
	"github.com/schematicx/schematicx/internal/ticket/trackertest"
)

func newTracker(t *testing.T) (jira.Tracker, *fakeJira, string) {
	t.Helper()
	fake, site := newFakeJira(t)
	return jira.NewTracker(jira.NewClient(site, fakeAuthorization), site), fake, site
}

// wireIssue is tk as Jira answers it, its text a paragraph and its id 10000 more than its number.
func wireIssue(t *testing.T, tk factory.Ticket) jira.Issue {
	t.Helper()
	_, number, ok := cutKey(tk.Key)
	if !ok {
		t.Fatalf("key %q is not a Jira key", tk.Key)
	}
	category := map[factory.State]string{factory.ToDo: "new", factory.InProgress: "indeterminate", factory.Done: "done"}
	return jira.Issue{
		ID: strconv.Itoa(10000 + number), Key: tk.Key,
		Fields: jira.Fields{
			Summary: tk.Title, Description: paragraphs(tk.Text), Labels: tk.Labels,
			Status:  jira.Status{Name: string(tk.State), StatusCategory: jira.StatusCategory{Key: category[tk.State]}},
			Creator: &jira.User{AccountID: tk.Author}, Reporter: &jira.User{AccountID: tk.Author}, Created: jira.FormatTime(tk.CreatedAt),
		},
	}
}

func TestTracker_PassesTheSharedTrackerTests(t *testing.T) {
	trackertest.Run(t, func(t *testing.T) trackertest.Harness {
		tracker, fake, _ := newTracker(t)
		return trackertest.Harness{
			Tracker:     tracker.WithStatuses(map[string]map[string]string{"ABC": {"build": "in_progress", "end": "done"}}),
			Repo:        "ABC",
			Key:         func(n int) string { return "ABC-" + strconv.Itoa(n) },
			Unsupported: []trackertest.Operation{trackertest.AddLabel, trackertest.List},
			Comments:    fake.commented,
			ForwardOnly: true,
			Put: func(tk factory.Ticket, startedBy map[string]string) error {
				var changes []jira.History
				var labels []string
				for _, label := range slices.Sorted(maps.Keys(startedBy)) {
					changes = append(changes, labelAdded(startedBy[label], "2026-12-01T10:00:00.000+0000", labels, label))
					labels = append(labels, label)
				}
				fake.put(wireIssue(t, tk), changes)
				return nil
			},
		}
	})
}

func TestTracker_StartedAnswersJiraTicketsWithTheirIdURLAndText(t *testing.T) {
	// Given ABC-7, to do and labelled factory:g, whose description is two paragraphs
	tracker, fake, site := newTracker(t)
	issue := wireIssue(t, factory.Ticket{
		Key: "ABC-7", Title: "Add a widget", State: factory.ToDo, Author: "acc-1",
		CreatedAt: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC), Labels: []string{"factory:g"},
	})
	issue.Fields.Description = paragraphs("Please add it.", "Soon.")
	fake.put(issue, nil)

	// When listing project ABC's tickets started with factory:g
	got, err := tracker.Started(t.Context(), "ABC", "factory:g")
	if err != nil {
		t.Fatal(err)
	}

	// Then ABC-7 is a jira ticket with Jira's id, its browse URL and its paragraphs as text
	want := []factory.Ticket{{
		Tracker: "jira", Key: "ABC-7", TrackerID: "10007", URL: site + "/browse/ABC-7", Title: "Add a widget",
		Text: "Please add it.\n\nSoon.", Author: "acc-1", CreatedAt: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC),
		State: factory.ToDo, Labels: []string{"factory:g"},
	}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Started (-want +got):\n%s", diff)
	}
}

func TestTracker_StartedQuotesTheProjectAndTheLabelInItsSearch(t *testing.T) {
	// Given a Jira tracker
	tracker, fake, _ := newTracker(t)

	// When listing project ABC's tickets started with factory:ready
	if _, err := tracker.Started(t.Context(), "ABC", "factory:ready"); err != nil {
		t.Fatal(err)
	}

	// Then the search's JQL quotes the project and the label, and leaves done tickets out
	want := []string{`project = "ABC" AND statusCategory != Done AND labels = "factory:ready" ORDER BY created ASC`}
	if diff := cmp.Diff(want, fake.searched()); diff != "" {
		t.Errorf("searches (-want +got):\n%s", diff)
	}
}

func TestTracker_StartedReadsEveryPageOfTheSearch(t *testing.T) {
	// Given five tickets of ABC labelled factory:g, more than two pages of the fake's search
	tracker, fake, _ := newTracker(t)
	for n := 1; n <= 5; n++ {
		fake.put(wireIssue(t, factory.Ticket{
			Key: "ABC-" + strconv.Itoa(n), State: factory.ToDo,
			Labels: []string{"factory:g"},
		}), nil)
	}

	// When listing ABC's tickets started with factory:g
	got, err := tracker.Started(t.Context(), "ABC", "factory:g")
	if err != nil {
		t.Fatal(err)
	}

	// Then all five are listed, in order
	var keys []string
	for _, tk := range got {
		keys = append(keys, tk.Key)
	}
	if diff := cmp.Diff([]string{"ABC-1", "ABC-2", "ABC-3", "ABC-4", "ABC-5"}, keys); diff != "" {
		t.Errorf("started keys (-want +got):\n%s", diff)
	}
}

func TestTracker_StartedByNamesTheAccountThatLastAddedEachLabel(t *testing.T) {
	// Given ABC-3, whose factory:g alice added, bob removed and carol added again, and whose ready dave added while
	// erin later changed only another label
	tracker, fake, _ := newTracker(t)
	changes := []jira.History{
		labelAdded("alice", "2026-12-01T10:00:00.000+0000", nil, "factory:g"),
		labelChange("bob", "2026-12-01T10:01:00.000+0000", []string{"factory:g"}, nil),
		labelAdded("carol", "2026-12-01T10:02:00.000+0000", nil, "factory:g"),
		labelAdded("dave", "2026-12-01T10:03:00.000+0000", []string{"factory:g"}, "ready"),
		labelAdded("erin", "2026-12-01T10:04:00.000+0000", []string{"factory:g", "ready"}, "bug"),
	}
	fake.put(wireIssue(t, factory.Ticket{
		Key: "ABC-3", State: factory.ToDo,
		Labels: []string{"factory:g", "ready", "bug"},
	}), changes)

	// When reading who started ABC-3
	got, err := tracker.StartedBy(t.Context(), "ABC-3")
	if err != nil {
		t.Fatal(err)
	}

	// Then factory:g names carol, ready dave and bug erin
	want := map[string]string{"factory:g": "carol", "ready": "dave", "bug": "erin"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("StartedBy (-want +got):\n%s", diff)
	}
}

func TestTracker_StartedByNamesTheCreatorForTheLabelsATicketWasCreatedWith(t *testing.T) {
	created := "2026-12-01T10:00:00.000+0000"
	tests := []struct {
		name    string
		labels  []string
		changes []jira.History
		want    map[string]string
	}{
		{
			"no label changed since",
			[]string{"factory:g", "ready"},
			nil,
			map[string]string{"factory:g": "ann", "ready": "ann"},
		},
		{
			"bob added another later",
			[]string{"factory:g", "ready"},
			[]jira.History{labelAdded("bob", created, []string{"factory:g"}, "ready")},
			map[string]string{"factory:g": "ann", "ready": "bob"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given ABC-3, created by ann, not its reporter rita, with a label no change was logged for
			tracker, fake, _ := newTracker(t)
			issue := wireIssue(t, factory.Ticket{Key: "ABC-3", State: factory.ToDo, Labels: tt.labels, Author: "rita"})
			issue.Fields.Creator = &jira.User{AccountID: "ann"}
			fake.put(issue, tt.changes)

			// When reading who started ABC-3
			got, err := tracker.StartedBy(t.Context(), "ABC-3")
			if err != nil {
				t.Fatal(err)
			}

			// Then ann added the labels it was created with
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("StartedBy (-want +got):\n%s", diff)
			}
		})
	}
}

func TestTracker_StartedByLeavesOutALabelTheChangelogShowsRemoved(t *testing.T) {
	// Given ABC-3, listed with factory:g and ready by a search that has not seen that alice, who added both, removed
	// ready again
	tracker, fake, _ := newTracker(t)
	fake.put(wireIssue(t, factory.Ticket{Key: "ABC-3", State: factory.ToDo, Labels: []string{"factory:g", "ready"}}),
		[]jira.History{
			labelChange("alice", "2026-12-01T10:00:00.000+0000", nil, []string{"factory:g", "ready"}),
			labelChange("alice", "2026-12-01T10:01:00.000+0000", []string{"factory:g", "ready"}, []string{"factory:g"}),
		})

	// When reading who started ABC-3
	got, err := tracker.StartedBy(t.Context(), "ABC-3")
	if err != nil {
		t.Fatal(err)
	}

	// Then only factory:g names alice
	if diff := cmp.Diff(map[string]string{"factory:g": "alice"}, got); diff != "" {
		t.Errorf("StartedBy (-want +got):\n%s", diff)
	}
}

func TestTracker_StartedByNeverNamesTheAccountOfTheAccessInUseAlsoAfterItChanged(t *testing.T) {
	// Given a trust listing acc-a and acc-b, ABC-3 labelled by acc-b, and a tracker whose gateway read Jira with
	// acc-a's access and was then restarted with acc-b's
	fake, site := newFakeJira(t)
	fake.accounts = map[string]string{"access-a": "acc-a", "access-b": "acc-b"}
	fake.put(wireIssue(t, factory.Ticket{Key: "ABC-3", State: factory.ToDo, Labels: []string{"ready"}}),
		[]jira.History{labelAdded("acc-b", "2026-12-01T10:00:00.000+0000", nil, "ready")})
	trust := jira.NewTrust([]string{"acc-a", "acc-b"})
	restartable := &restartableAPI{jira.NewClient(site, "access-a")}
	tracker := jira.NewTracker(restartable, site)
	before, err := tracker.StartedBy(t.Context(), "ABC-3")
	if err != nil {
		t.Fatal(err)
	}
	restartable.API = jira.NewClient(site, "access-b")

	// When reading who started ABC-3 again
	after, err := tracker.StartedBy(t.Context(), "ABC-3")
	if err != nil {
		t.Fatal(err)
	}

	// Then acc-b's label may start work only while the access was acc-a's
	if !trust.MayStart(before["ready"]) || trust.MayStart(after["ready"]) {
		t.Errorf("started by %v before and %v after the restart, want only the first trusted", before, after)
	}
}

// restartableAPI is a gateway whose access a restart can change.
type restartableAPI struct{ jira.API }

func TestTracker_StartedByFailsWhileTheAccessesAccountIsUnknown(t *testing.T) {
	// Given ABC-3, labelled by alice, in a Jira that names no account for the access
	tracker, fake, _ := newTracker(t)
	fake.accounts[fakeAuthorization] = ""
	fake.put(wireIssue(t, factory.Ticket{Key: "ABC-3", State: factory.ToDo, Labels: []string{"ready"}}),
		[]jira.History{labelAdded("alice", "2026-12-01T10:00:00.000+0000", nil, "ready")})

	// When reading who started ABC-3
	got, err := tracker.StartedBy(t.Context(), "ABC-3")

	// Then it fails, naming nobody
	if err == nil || len(got) != 0 {
		t.Errorf("StartedBy = %v, %v; want an error", got, err)
	}
}

func TestTracker_AddLabelAndListAnswerErrUnsupported(t *testing.T) {
	tracker, fake, _ := newTracker(t)
	fake.put(wireIssue(t, factory.Ticket{Key: "ABC-1", State: factory.ToDo}), nil)
	tests := []struct {
		name string
		call func() error
	}{
		{"AddLabel", func() error { return tracker.AddLabel(t.Context(), "ABC-1", "done") }},
		{"List", func() error {
			_, err := tracker.List(t.Context(), "ABC", ticket.ListQuery{States: ticket.AnyState, Limit: 5})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given ABC-1 in a Jira tracker

			// When calling tt.name
			err := tt.call()

			// Then it answers an error wrapping ticket.ErrUnsupported
			if !errors.Is(err, ticket.ErrUnsupported) {
				t.Errorf("%s = %v, want an error wrapping ticket.ErrUnsupported", tt.name, err)
			}
		})
	}
}

func TestTracker_OwnCommentFindsTheAccessesCommentHoldingTheLinkOnAnyPage(t *testing.T) {
	// Given ABC-1 with, before the factory's comment linking to PR 5, one by acc-ann linking to it, one of the
	// factory's linking to PR 4 and one of the factory's holding PR 5's address within a longer one
	tracker, fake, _ := newTracker(t)
	fake.put(wireIssue(t, factory.Ticket{Key: "ABC-1", State: factory.ToDo}), nil)
	link := "https://github.com/acme/widgets/pull/5"
	fake.putComment("ABC-1", "acc-ann", jira.ADF("See [#5]("+link+")"))
	fake.putComment("ABC-1", "factory-account", jira.ADF("Pull request: [#4](https://github.com/acme/widgets/pull/4)"))
	fake.putComment("ABC-1", "factory-account", jira.ADF("Pull request: [#50]("+link+"0) at "+link+"0"))
	posted, err := tracker.PostComment(t.Context(), "ABC-1", "Pull request: [acme/widgets#5]("+link+")")
	if err != nil {
		t.Fatal(err)
	}

	// When looking for the factory's comment linking to PR 5, and to PR 6
	found, err := tracker.OwnComment(t.Context(), "ABC-1", link)
	if err != nil {
		t.Fatal(err)
	}
	none, err := tracker.OwnComment(t.Context(), "ABC-1", "https://github.com/acme/widgets/pull/6")
	if err != nil {
		t.Fatal(err)
	}

	// Then the one posted is found, on the second page, and none links to PR 6
	if posted == "" || found != posted {
		t.Errorf("OwnComment = %q, want the posted comment %q", found, posted)
	}
	if none != "" {
		t.Errorf("OwnComment for PR 6 = %q, want none", none)
	}
}

func TestTracker_ReadRefusesAKeyThatIsNotJiras(t *testing.T) {
	// Given a Jira tracker
	tracker, fake, _ := newTracker(t)

	// When reading the GitHub key acme/widgets#7
	_, err := tracker.Read(t.Context(), "acme/widgets#7")

	// Then it fails naming the key, without asking Jira
	if err == nil || !strings.Contains(err.Error(), "acme/widgets#7") {
		t.Errorf("Read = %v, want an error naming the key", err)
	}
	if got := fake.searched(); len(got) != 0 {
		t.Errorf("searches = %v, want none", got)
	}
}

func TestIsKey_TellsJiraKeysFromOthers(t *testing.T) {
	tests := []struct {
		key  string
		want bool
	}{
		{"ABC-12", true},
		{"A1_B-3", true},
		{"acme/widgets#12", false},
		{"abc-12", false},
		{"ABC-0", false},
		{"ABC-", false},
		{"-12", false},
	}
	for _, tt := range tests {
		t.Run(tt.key, func(t *testing.T) {
			// Given the key tt.key

			// When asking whether it is a Jira key
			got := jira.IsKey(tt.key)

			// Then it is exactly when tt.want says
			if got != tt.want {
				t.Errorf("IsKey(%q) = %v, want %v", tt.key, got, tt.want)
			}
		})
	}
}

func TestTracker_ReadAnswersTheDescriptionAsMarkdown(t *testing.T) {
	// Given ABC-8, whose description is a heading and a list with inline code
	tracker, fake, _ := newTracker(t)
	issue := wireIssue(t, factory.Ticket{Key: "ABC-8", Title: "Format", State: factory.ToDo, Author: "acc-1"})
	issue.Fields.Description = json.RawMessage(`{"type":"doc","version":1,"content":[
		{"type":"heading","attrs":{"level":2},"content":[{"type":"text","text":"Do"}]},
		{"type":"bulletList","content":[{"type":"listItem","content":[{"type":"paragraph","content":[
			{"type":"text","text":"run "},{"type":"text","text":"make check","marks":[{"type":"code"}]}]}]}]}]}`)
	fake.put(issue, nil)

	// When reading ABC-8
	got, err := tracker.Read(t.Context(), "ABC-8")
	if err != nil {
		t.Fatal(err)
	}

	// Then its text is the description as Markdown
	if want := "## Do\n\n- run `make check`"; got.Text != want {
		t.Errorf("Text = %q, want %q", got.Text, want)
	}
}

func TestTracker_StartedByAnswersErrMovedOnForATicketThatMovedOrIsDone(t *testing.T) {
	labels := []string{"factory:g", "ready"}
	for _, tc := range []struct {
		name string
		now  factory.Ticket
	}{
		{"moved to XYZ-7", factory.Ticket{Key: "XYZ-7", State: factory.ToDo, Labels: labels}},
		{"done", factory.Ticket{Key: "ABC-3", State: factory.Done, Labels: labels}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a ticket a search listed as ABC-3, to do, which Jira now answers for ABC-3 as tc.now
			tracker, fake, _ := newTracker(t)
			fake.mu.Lock()
			fake.issues["ABC-3"] = wireIssue(t, tc.now)
			fake.mu.Unlock()

			// When reading who started ABC-3
			_, err := tracker.StartedBy(t.Context(), "ABC-3")

			// Then it answers that the ticket moved on
			if !errors.Is(err, ticket.ErrMovedOn) {
				t.Errorf("StartedBy = %v, want an error wrapping ticket.ErrMovedOn", err)
			}
		})
	}
}

// The statuses of a workflow whose statuses are named as a person names them, and its moves from each to each other.
var (
	namedToDo       = jira.Status{Name: "To Do", StatusCategory: jira.StatusCategory{Key: "new"}}
	namedInProgress = jira.Status{Name: "In Progress", StatusCategory: jira.StatusCategory{Key: "indeterminate"}}
	namedInReview   = jira.Status{Name: "In Review", StatusCategory: jira.StatusCategory{Key: "indeterminate"}}
	namedReadyForQA = jira.Status{Name: "Ready for QA", StatusCategory: jira.StatusCategory{Key: "indeterminate"}}
	namedDone       = jira.Status{Name: "Done", StatusCategory: jira.StatusCategory{Key: "done"}}
)

func namedWorkflow() map[string][]fakeTransition {
	ids := map[string]string{
		namedToDo.Name: "11", namedInProgress.Name: "21", namedInReview.Name: "31", namedReadyForQA.Name: "41",
		namedDone.Name: "51",
	}
	all := []jira.Status{namedToDo, namedInProgress, namedInReview, namedReadyForQA, namedDone}
	workflow := map[string][]fakeTransition{}
	for _, from := range all {
		for _, to := range all {
			if to != from {
				workflow[from.Name] = append(workflow[from.Name], fakeTransition{id: ids[to.Name], to: to})
			}
		}
	}
	return workflow
}

// qaStatuses is project ABC's statuses: In Progress at build, In Review at review and Ready for QA at end.
var qaStatuses = map[string]map[string]string{
	"ABC": {"build": "In Progress", "review": "In Review", "end": "Ready for QA"},
}

// namedTracker is a tracker with statuses over a fake holding ABC-1 in status in the named workflow.
func namedTracker(t *testing.T, status jira.Status, statuses map[string]map[string]string) (jira.Tracker, *fakeJira) {
	t.Helper()
	tracker, fake, _ := newTracker(t)
	issue := wireIssue(t, factory.Ticket{Key: "ABC-1", State: factory.ToDo})
	issue.Fields.Status = status
	fake.put(issue, nil)
	fake.setWorkflow(namedWorkflow())
	return tracker.WithStatuses(statuses), fake
}

func TestTracker_SetStateMovesTheTicketToTheStatusItsProjectNamesForTheStation(t *testing.T) {
	tests := []struct {
		name   string
		change ticket.StateChange
		want   string
	}{
		{"arriving at build", ticket.StateChange{State: factory.InProgress, From: "plan", To: "build"}, "In Progress"},
		{"arriving at review", ticket.StateChange{State: factory.InProgress, From: "build", To: "review"}, "In Review"},
		{"done as merged", ticket.StateChange{State: factory.Done, Reason: ticket.Completed}, "Ready for QA"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given ABC-1 in To Do, in project ABC naming In Progress, In Review and Ready for QA for its stations
			tracker, _ := namedTracker(t, namedToDo, qaStatuses)

			// When setting it to tt.change
			err := tracker.SetState(t.Context(), "ABC-1", tt.change)
			// Then it is in tt.want
			if err != nil {
				t.Fatalf("SetState = %v, want nil", err)
			}
			got, err := tracker.Read(t.Context(), "ABC-1")
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(namedStatusState(tt.want), got.State); diff != "" {
				t.Errorf("state (-want +got):\n%s", diff)
			}
		})
	}
}

// namedStatusState is the state of the named workflow's status called name.
func namedStatusState(name string) factory.State {
	if name == namedDone.Name {
		return factory.Done
	}
	if name == namedToDo.Name {
		return factory.ToDo
	}
	return factory.InProgress
}

func TestTracker_SetStateMovesTheTicketBackToTheStatusOfAStationItReturnsTo(t *testing.T) {
	// Given ABC-1 in To Do, in project ABC naming In Progress for build and In Review for review
	tracker, fake := namedTracker(t, namedToDo, qaStatuses)

	// When its work item arrives at build, review, build again, review again, then ends merged
	for _, change := range []ticket.StateChange{
		{State: factory.InProgress, To: "build"},
		{State: factory.InProgress, From: "build", To: "review"},
		{State: factory.InProgress, From: "review", To: "build"},
		{State: factory.InProgress, From: "build", To: "review"},
		{State: factory.Done, Reason: ticket.Completed},
	} {
		if err := tracker.SetState(t.Context(), "ABC-1", change); err != nil {
			t.Fatalf("SetState %+v: %v", change, err)
		}
	}

	// Then Jira got the moves to In Progress, In Review, In Progress, In Review and Ready for QA
	if diff := cmp.Diff([]string{"ABC-1 21", "ABC-1 31", "ABC-1 21", "ABC-1 31", "ABC-1 41"}, fake.moved()); diff != "" {
		t.Errorf("moves (-want +got):\n%s", diff)
	}
}

func TestTracker_SetStateMovesNothingForAStatusNoneIsNamedFor(t *testing.T) {
	tests := []struct {
		name     string
		statuses map[string]map[string]string
		change   ticket.StateChange
	}{
		{"a station the project names none for", qaStatuses, ticket.StateChange{State: factory.InProgress, To: "plan"}},
		{"a project without statuses", nil, ticket.StateChange{State: factory.InProgress, To: "build"}},
		{
			"another project's statuses",
			map[string]map[string]string{"XYZ": {"build": "In Progress"}},
			ticket.StateChange{State: factory.InProgress, To: "build"},
		},
		{"done without statuses", nil, ticket.StateChange{State: factory.Done, Reason: ticket.Completed}},
		{"arriving at end in progress", qaStatuses, ticket.StateChange{State: factory.InProgress, To: "end"}},
		{"done as not planned", qaStatuses, ticket.StateChange{State: factory.Done, Reason: ticket.NotPlanned}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given ABC-1 in To Do, with tt.statuses
			tracker, fake := namedTracker(t, namedToDo, tt.statuses)

			// When setting it to tt.change
			err := tracker.SetState(t.Context(), "ABC-1", tt.change)
			// Then it answers nil and Jira got no move
			if err != nil {
				t.Errorf("SetState = %v, want nil", err)
			}
			if moves := fake.moved(); len(moves) != 0 {
				t.Errorf("moves = %v, want none", moves)
			}
		})
	}
}

func TestTracker_SetStateLeavesATicketInJirasDoneCategoryOrAlreadyInTheStatus(t *testing.T) {
	tests := []struct {
		name   string
		status jira.Status
		change ticket.StateChange
	}{
		{"moved to done by a person", namedDone, ticket.StateChange{State: factory.InProgress, To: "build"}},
		{"moved to done by a person, set done", namedDone, ticket.StateChange{State: factory.Done, Reason: ticket.Completed}},
		{
			"already in the status",
			jira.Status{Name: "in review", StatusCategory: namedInReview.StatusCategory},
			ticket.StateChange{State: factory.InProgress, To: "review"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given ABC-1 in tt.status, in project ABC naming a status for each of its stations
			tracker, fake := namedTracker(t, tt.status, qaStatuses)

			// When setting it to tt.change
			err := tracker.SetState(t.Context(), "ABC-1", tt.change)
			// Then it answers nil and Jira got no move
			if err != nil {
				t.Errorf("SetState = %v, want nil", err)
			}
			if moves := fake.moved(); len(moves) != 0 {
				t.Errorf("moves = %v, want none", moves)
			}
		})
	}
}

func TestTracker_SetStateAnswersErrNoFittingMoveNamingTheStatusWantedAndTheOnesOffered(t *testing.T) {
	tests := []struct {
		name     string
		workflow []fakeTransition
	}{
		{"no move to the status", []fakeTransition{{id: "21", to: namedInProgress}, {id: "51", to: namedDone}}},
		{"the move to the status asks for a field", []fakeTransition{
			{id: "21", to: namedInProgress}, {id: "31", to: namedInReview, required: true},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given ABC-1 in To Do, whose workflow offers tt.workflow from it
			tracker, fake := namedTracker(t, namedToDo, qaStatuses)
			fake.setWorkflow(map[string][]fakeTransition{namedToDo.Name: tt.workflow})

			// When its work item arrives at review, for which project ABC names In Review
			err := tracker.SetState(t.Context(), "ABC-1", ticket.StateChange{State: factory.InProgress, To: "review"})

			// Then it answers a ticket.ErrNoFittingMove naming ABC-1, In Review and what was offered, and Jira got no move
			var noMove *ticket.NoFittingMoveError
			if !errors.Is(err, ticket.ErrNoFittingMove) || !errors.As(err, &noMove) {
				t.Fatalf("SetState = %v, want a *ticket.NoFittingMoveError wrapping ticket.ErrNoFittingMove", err)
			}
			var offered []string
			for _, move := range tt.workflow {
				offered = append(offered, move.to.Name)
			}
			want := ticket.NoFittingMoveError{Ticket: "ABC-1", Wanted: "In Review", Offered: offered}
			if diff := cmp.Diff(want, *noMove, cmpopts.IgnoreFields(ticket.NoFittingMoveError{}, "Refusals")); diff != "" {
				t.Errorf("error (-want +got):\n%s", diff)
			}
			if moves := fake.moved(); len(moves) != 0 {
				t.Errorf("moves = %v, want none", moves)
			}
		})
	}
}

// refusingMoves is an API whose every transition Jira refuses with a 400.
type refusingMoves struct{ jira.API }

func (refusingMoves) Transition(_ context.Context, key, _ string) error {
	return &jira.StatusError{Method: "POST", Path: "/rest/api/3/issue/" + key + "/transitions", Code: 400}
}

func TestTracker_SetStateAnswersErrNoFittingMoveWhenJiraRefusesTheMoveWith400(t *testing.T) {
	// Given ABC-1 in To Do, in a Jira that refuses each move with a 400
	fake, site := newFakeJira(t)
	issue := wireIssue(t, factory.Ticket{Key: "ABC-1", State: factory.ToDo})
	issue.Fields.Status = namedToDo
	fake.put(issue, nil)
	fake.setWorkflow(namedWorkflow())
	tracker := jira.NewTracker(refusingMoves{jira.NewClient(site, fakeAuthorization)}, site).WithStatuses(qaStatuses)

	// When its work item arrives at build
	err := tracker.SetState(t.Context(), "ABC-1", ticket.StateChange{State: factory.InProgress, To: "build"})

	// Then it answers an error wrapping ticket.ErrNoFittingMove
	if !errors.Is(err, ticket.ErrNoFittingMove) {
		t.Errorf("SetState = %v, want an error wrapping ticket.ErrNoFittingMove", err)
	}
}

// refusingFirst is an API whose first transition Jira refuses with a 400.
type refusingFirst struct {
	jira.API
	refused bool
}

func (r *refusingFirst) Transition(ctx context.Context, key, id string) error {
	if !r.refused {
		r.refused = true
		return refusingMoves{}.Transition(ctx, key, id)
	}
	return r.API.Transition(ctx, key, id)
}

func TestTracker_SetStateTakesAnotherMoveToTheStatusWhenJiraRefusesTheFirstWith400(t *testing.T) {
	// Given ABC-1 in To Do offering two moves to In Progress, the first of which Jira refuses with a 400
	fake, site := newFakeJira(t)
	issue := wireIssue(t, factory.Ticket{Key: "ABC-1", State: factory.ToDo})
	issue.Fields.Status = namedToDo
	fake.put(issue, nil)
	fake.setWorkflow(map[string][]fakeTransition{namedToDo.Name: {
		{id: "21", to: namedInProgress}, {id: "22", to: namedInProgress},
	}})
	tracker := jira.NewTracker(&refusingFirst{API: jira.NewClient(site, fakeAuthorization)}, site).
		WithStatuses(qaStatuses)

	// When its work item arrives at build
	err := tracker.SetState(t.Context(), "ABC-1", ticket.StateChange{State: factory.InProgress, To: "build"})
	// Then it is moved by the second
	if err != nil {
		t.Errorf("SetState = %v, want nil", err)
	}
	if diff := cmp.Diff([]string{"ABC-1 22"}, fake.moved()); diff != "" {
		t.Errorf("moves (-want +got):\n%s", diff)
	}
}

// firstPageOnly is an API that fails to read any page of comments but the first.
type firstPageOnly struct{ jira.API }

func (f firstPageOnly) Comments(ctx context.Context, key string, startAt int) (jira.CommentPage, error) {
	if startAt > 0 {
		return jira.CommentPage{}, errors.New("no later page")
	}
	return f.API.Comments(ctx, key, startAt)
}

func TestTracker_OwnCommentReadsNoPageAfterTheOneHoldingTheLink(t *testing.T) {
	// Given ABC-1 with the factory's comment linking to PR 5 first of more comments than a page holds
	fake, site := newFakeJira(t)
	fake.put(wireIssue(t, factory.Ticket{Key: "ABC-1", State: factory.ToDo}), nil)
	link := "https://github.com/acme/widgets/pull/5"
	want := fake.putComment("ABC-1", "factory-account", jira.ADF("Pull request: [#5]("+link+")"))
	for range pageSize {
		fake.putComment("ABC-1", "acc-ann", jira.ADF("Thanks"))
	}
	tracker := jira.NewTracker(firstPageOnly{jira.NewClient(site, fakeAuthorization)}, site)

	// When looking for it
	got, err := tracker.OwnComment(t.Context(), "ABC-1", link)

	// Then it is found without reading the second page
	if err != nil || got != want {
		t.Errorf("OwnComment = %q, %v; want %q", got, err, want)
	}
}

// shrinkingComments is an API whose issue ABC-1 loses its first comment right after the first page of comments is read.
type shrinkingComments struct {
	jira.API
	fake *fakeJira
}

func (s shrinkingComments) Comments(ctx context.Context, key string, startAt int) (jira.CommentPage, error) {
	page, err := s.API.Comments(ctx, key, startAt)
	if startAt == 0 {
		s.fake.deleteFirstComment("ABC-1")
	}
	return page, err
}

func TestTracker_OwnCommentDoesNotAnswerNoneWhenADeletedCommentMovedItToAReadPlace(t *testing.T) {
	// Given ABC-1 with a page of alice's comments, then the factory's linking to PR 5 and one more of alice's, whose
	// first comment is deleted once the first page is read
	fake, site := newFakeJira(t)
	fake.put(wireIssue(t, factory.Ticket{Key: "ABC-1", State: factory.ToDo}), nil)
	link := "https://github.com/acme/widgets/pull/5"
	for range pageSize {
		fake.putComment("ABC-1", "acc-ann", jira.ADF("Thanks"))
	}
	fake.putComment("ABC-1", "factory-account", jira.ADF("Pull request: [#5]("+link+")"))
	fake.putComment("ABC-1", "acc-ann", jira.ADF("Great"))
	tracker := jira.NewTracker(shrinkingComments{jira.NewClient(site, fakeAuthorization), fake}, site)

	// When looking for the factory's comment
	id, err := tracker.OwnComment(t.Context(), "ABC-1", link)

	// Then it answers an error, not that there is none
	if err == nil {
		t.Errorf("OwnComment = %q and no error, want an error", id)
	}
}

// shortPages is an API whose pages of comments hold at most size comments and that calls read, when set, after each.
type shortPages struct {
	jira.API
	size int
	read func(startAt int)
}

func (s shortPages) Comments(ctx context.Context, key string, startAt int) (jira.CommentPage, error) {
	page, err := s.API.Comments(ctx, key, startAt)
	page.Comments = page.Comments[:min(s.size, len(page.Comments))]
	if s.read != nil {
		s.read(startAt)
	}
	return page, err
}

func TestTracker_OwnCommentFindsTheLinkOnALaterPageWhenAPageHoldsOneComment(t *testing.T) {
	// Given ABC-1 with two of alice's comments and then the factory's linking to PR 5, read one comment a page
	fake, site := newFakeJira(t)
	fake.put(wireIssue(t, factory.Ticket{Key: "ABC-1", State: factory.ToDo}), nil)
	link := "https://github.com/acme/widgets/pull/5"
	fake.putComment("ABC-1", "acc-ann", jira.ADF("Thanks"))
	fake.putComment("ABC-1", "acc-ann", jira.ADF("Great"))
	want := fake.putComment("ABC-1", "factory-account", jira.ADF("Pull request: [#5]("+link+")"))
	tracker := jira.NewTracker(shortPages{API: jira.NewClient(site, fakeAuthorization), size: 1}, site)

	// When looking for the factory's comment
	got, err := tracker.OwnComment(t.Context(), "ABC-1", link)

	// Then it is found
	if err != nil || got != want {
		t.Errorf("OwnComment = %q, %v; want %q", got, err, want)
	}
}

func TestTracker_OwnCommentDoesNotAnswerNoneWhenACommentIsDeletedBetweenPagesOfOneComment(t *testing.T) {
	// Given ABC-1 with alice's comment, the factory's linking to PR 5 and one more of alice's, read one comment a page,
	// whose first comment is deleted once the first page was read twice
	fake, site := newFakeJira(t)
	fake.put(wireIssue(t, factory.Ticket{Key: "ABC-1", State: factory.ToDo}), nil)
	link := "https://github.com/acme/widgets/pull/5"
	fake.putComment("ABC-1", "acc-ann", jira.ADF("Thanks"))
	fake.putComment("ABC-1", "factory-account", jira.ADF("Pull request: [#5]("+link+")"))
	fake.putComment("ABC-1", "acc-ann", jira.ADF("Great"))
	firstPageReads := 0
	tracker := jira.NewTracker(shortPages{API: jira.NewClient(site, fakeAuthorization), size: 1, read: func(startAt int) {
		if startAt > 0 {
			return
		}
		if firstPageReads++; firstPageReads == 2 {
			fake.deleteFirstComment("ABC-1")
		}
	}}, site)

	// When looking for the factory's comment
	id, err := tracker.OwnComment(t.Context(), "ABC-1", link)

	// Then it answers an error, not that there is none
	if err == nil {
		t.Errorf("OwnComment = %q and no error, want an error", id)
	}
}

func TestTracker_OwnCommentDoesNotAnswerNoneWhenJiraReportsCommentsItDoesNotGive(t *testing.T) {
	// Given ABC-1 with a comment that Jira counts but gives on no page
	fake, site := newFakeJira(t)
	fake.put(wireIssue(t, factory.Ticket{Key: "ABC-1", State: factory.ToDo}), nil)
	link := "https://github.com/acme/widgets/pull/5"
	fake.putComment("ABC-1", "factory-account", jira.ADF("Pull request: [#5]("+link+")"))
	tracker := jira.NewTracker(shortPages{API: jira.NewClient(site, fakeAuthorization), size: 0}, site)

	// When looking for the factory's comment
	id, err := tracker.OwnComment(t.Context(), "ABC-1", link)

	// Then it answers an error, not that there is none
	if err == nil {
		t.Errorf("OwnComment = %q and no error, want an error", id)
	}
}
