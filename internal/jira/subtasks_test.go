package jira_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/jira"
	"github.com/schematicx/schematicx/internal/jira/jiratest"
	"github.com/schematicx/schematicx/internal/ticket"
)

const site = "https://example.atlassian.net"

// subTaskSite is a fake Jira site holding ABC-1, to do, and a Tracker reading it.
func subTaskSite(t *testing.T) (*jiratest.API, jira.Tracker) {
	t.Helper()
	fake := &jiratest.API{}
	fake.Put("ABC-1", "acc-ann")
	return fake, jira.NewTracker(fake, site)
}

// subTasksOf answers the keys and summaries of the sub-tasks of parent in the fake, by key.
func subTasksOf(fake *jiratest.API, parent string) []string {
	var subs []string
	for _, issue := range fake.Issues() {
		if issue.Fields.Parent != nil && issue.Fields.Parent.Key == parent {
			subs = append(subs, issue.Key+" "+issue.Fields.Summary)
		}
	}
	return subs
}

func TestClient_CreatesAnIssueWithItsProjectTypeParentSummaryAndDescription(t *testing.T) {
	// Given a Jira holding ABC-1
	fake, address := newFakeJira(t)
	fake.put(wireIssue(t, factory.Ticket{Key: "ABC-1", State: factory.ToDo}), nil)
	client := jira.NewClient(address, fakeAuthorization)

	// When creating a sub-task of ABC-1
	created, err := client.CreateJiraIssue(t.Context(), jira.NewIssue{
		Project: "ABC", IssueType: "10003", Parent: "ABC-1", Summary: "Add the label", Description: jira.ADF("Add it."),
	})
	if err != nil {
		t.Fatal(err)
	}

	// Then Jira got the fields and the answer names the new issue
	fake.mu.Lock()
	sent := fake.created[0]["fields"]
	fake.mu.Unlock()
	want := map[string]any{
		"project": map[string]any{"key": "ABC"}, "issuetype": map[string]any{"id": "10003"},
		"parent": map[string]any{"key": "ABC-1"}, "summary": "Add the label",
		"description": map[string]any{"type": "doc", "version": float64(1), "content": []any{map[string]any{
			"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "Add it."}},
		}}},
	}
	if diff := cmp.Diff(want, sent); diff != "" {
		t.Errorf("fields sent (-want +got):\n%s", diff)
	}
	if created.Key != "ABC-2" || created.ID == "" {
		t.Errorf("created = %+v, want ABC-2 with an id", created)
	}
}

func TestClient_IssueTypesReadsEveryPage(t *testing.T) {
	// Given a Jira whose projects have three issue types, more than a page holds
	fake, address := newFakeJira(t)
	fake.mu.Lock()
	fake.issueTypes = append(fake.issueTypes, jira.IssueType{ID: "10004", Name: "Bug"})
	fake.mu.Unlock()
	client := jira.NewClient(address, fakeAuthorization)

	// When reading the issue types of ABC
	types, err := client.IssueTypes(t.Context(), "ABC")
	if err != nil {
		t.Fatal(err)
	}

	// Then all three are answered
	var names []string
	for _, it := range types {
		names = append(names, it.Name)
	}
	if diff := cmp.Diff([]string{"Task", "Sub-task", "Bug"}, names); diff != "" {
		t.Errorf("issue types (-want +got):\n%s", diff)
	}
}

func TestClient_AddBlockLinkLinksTheBlockerAsInwardAndTheBlockedAsOutward(t *testing.T) {
	// Given a Jira holding ABC-1 and ABC-2
	fake, address := newFakeJira(t)
	fake.put(wireIssue(t, factory.Ticket{Key: "ABC-1", State: factory.ToDo}), nil)
	fake.put(wireIssue(t, factory.Ticket{Key: "ABC-2", State: factory.ToDo}), nil)
	client := jira.NewClient(address, fakeAuthorization)

	// When marking ABC-2 blocked by ABC-1
	if err := client.AddBlockLink(t.Context(), "ABC-1", "ABC-2"); err != nil {
		t.Fatal(err)
	}

	// Then ABC-2's links name ABC-1 as the issue blocking it
	issue, err := client.GetIssue(t.Context(), "ABC-2")
	if err != nil {
		t.Fatal(err)
	}
	if len(issue.Fields.IssueLinks) != 1 || issue.Fields.IssueLinks[0].InwardIssue == nil ||
		issue.Fields.IssueLinks[0].InwardIssue.Key != "ABC-1" || issue.Fields.IssueLinks[0].Type.Name != "Blocks" {
		t.Errorf("links of ABC-2 = %+v, want ABC-1 blocking it", issue.Fields.IssueLinks)
	}
}

func TestTracker_CreateSubTaskCreatesASubTaskInTheParentsProjectBlockedByItsBlockers(t *testing.T) {
	// Given ABC-1 with a sub-task ABC-2
	fake, tracker := subTaskSite(t)
	first, err := tracker.CreateSubTask(t.Context(), "ABC-1", ticket.NewSubTask{Title: "Add the label", Text: "Add it."})
	if err != nil {
		t.Fatal(err)
	}

	// When creating a sub-task blocked by ABC-2
	second, err := tracker.CreateSubTask(t.Context(), "ABC-1",
		ticket.NewSubTask{Title: "Test the label", Text: "Test it.", BlockedBy: []string{first.Key}})
	if err != nil {
		t.Fatal(err)
	}

	// Then it is ABC-3, of the sub-task type, in ABC, without labels, blocked by ABC-2, and answered with its URL
	issue, err := fake.GetIssue(t.Context(), second.Key)
	if err != nil {
		t.Fatal(err)
	}
	got := []string{issue.Key, issue.Fields.IssueType.Name, issue.Fields.Project.Key, issue.Fields.Parent.Key}
	if diff := cmp.Diff([]string{"ABC-3", "Sub-task", "ABC", "ABC-1"}, got); diff != "" {
		t.Errorf("created (-want +got):\n%s", diff)
	}
	if len(issue.Fields.Labels) != 0 {
		t.Errorf("labels = %v, want none", issue.Fields.Labels)
	}
	blockers, err := tracker.Blockers(t.Context(), second.Key)
	if err != nil {
		t.Fatal(err)
	}
	if len(blockers) != 1 || blockers[0].Key != "ABC-2" || blockers[0].State != factory.ToDo {
		t.Errorf("blockers = %+v, want ABC-2 to do", blockers)
	}
	if second.URL != site+"/browse/ABC-3" {
		t.Errorf("URL = %q, want %s/browse/ABC-3", second.URL, site)
	}
}

func TestTracker_CreateSubTaskFindsTheSubTaskWhoseAnswerWasLostByItsAttempt(t *testing.T) {
	// Given a Jira that creates the sub-task but loses the answer
	fake, tracker := subTaskSite(t)
	fake.AnswerNextCreates(jiratest.Answer{Apply: true, Err: errors.New("connection reset")})

	// When creating a sub-task with an attempt
	created, err := tracker.CreateSubTask(t.Context(), "ABC-1",
		ticket.NewSubTask{Title: "Add the label", Text: "Add it.", Attempt: "ATTEMPT1"})
	if err != nil {
		t.Fatalf("CreateSubTask = %v, want nil", err)
	}

	// Then the sub-task it created is answered, and it is the only one
	if created.Key != "ABC-2" || created.Text != "Add it." {
		t.Errorf("created = %+v, want ABC-2 with the text given", created)
	}
	if diff := cmp.Diff([]string{"ABC-2 Add the label"}, subTasksOf(fake, "ABC-1")); diff != "" {
		t.Errorf("sub-tasks (-want +got):\n%s", diff)
	}
}

func TestTracker_CreateSubTaskFindsTheLostSubTaskWhoseTextLeavesACodeBlockOpen(t *testing.T) {
	// Given a Jira that creates the sub-task but loses the answer
	fake, tracker := subTaskSite(t)
	fake.AnswerNextCreates(jiratest.Answer{Apply: true, Err: errors.New("connection reset")})

	// When creating a sub-task whose text never closes its code block
	created, err := tracker.CreateSubTask(t.Context(), "ABC-1",
		ticket.NewSubTask{Title: "Add the label", Text: "Run:\n\n```sh\nmake check", Attempt: "ATTEMPT1"})

	// Then the sub-task it created is answered
	if err != nil || created.Key != "ABC-2" {
		t.Errorf("CreateSubTask = %+v, %v; want ABC-2", created, err)
	}
}

func TestTracker_CreateSubTaskAnswersErrMayExistWhenALostAnswersSubTaskIsNotShown(t *testing.T) {
	// Given a Jira whose answer to the create is lost, without a sub-task to show
	fake, tracker := subTaskSite(t)
	fake.AnswerNextCreates(jiratest.Answer{Err: errors.New("connection reset")})

	// When creating a sub-task with an attempt
	created, err := tracker.CreateSubTask(t.Context(), "ABC-1",
		ticket.NewSubTask{Title: "Add the label", Text: "Add it.", Attempt: "ATTEMPT1"})

	// Then no ticket is answered, with an error wrapping ticket.ErrMayExist
	if !errors.Is(err, ticket.ErrMayExist) || created.Key != "" {
		t.Errorf("CreateSubTask = %+v, %v; want no ticket and ticket.ErrMayExist", created, err)
	}
}

func TestTracker_CreateSubTaskWithMayExistFindsTheSubTaskOfTheEarlierCallWithoutCreatingAnother(t *testing.T) {
	// Given a sub-task created with attempt ATTEMPT1 whose answer was lost and not shown then
	fake, tracker := subTaskSite(t)
	in := ticket.NewSubTask{Title: "Add the label", Text: "Add it.", Attempt: "ATTEMPT1"}
	fake.AnswerNextCreates(jiratest.Answer{Apply: true, Err: errors.New("connection reset")})
	hidden := hidingSubTasks{fake}
	if _, err := jira.NewTracker(hidden, site).CreateSubTask(t.Context(), "ABC-1", in); !errors.Is(err, ticket.ErrMayExist) {
		t.Fatalf("first CreateSubTask = %v, want ticket.ErrMayExist", err)
	}

	// When creating it again with the same attempt, as one that may exist
	in.MayExist = true
	created, err := tracker.CreateSubTask(t.Context(), "ABC-1", in)

	// Then the earlier sub-task is answered and no second one is created
	if err != nil || created.Key != "ABC-2" {
		t.Errorf("CreateSubTask = %+v, %v; want ABC-2", created, err)
	}
	if diff := cmp.Diff([]string{"ABC-2 Add the label"}, subTasksOf(fake, "ABC-1")); diff != "" {
		t.Errorf("sub-tasks (-want +got):\n%s", diff)
	}
}

func TestTracker_CreateSubTaskWithMayExistCreatesNoneWhenTheEarlierOneIsNotShown(t *testing.T) {
	// Given a Jira that shows no sub-task of an earlier call with attempt ATTEMPT1
	fake, tracker := subTaskSite(t)

	// When creating the sub-task with that attempt, as one that may exist
	created, err := tracker.CreateSubTask(t.Context(), "ABC-1",
		ticket.NewSubTask{Title: "Add the label", Text: "Add it.", Attempt: "ATTEMPT1", MayExist: true})

	// Then no ticket is answered, with an error wrapping ticket.ErrMayExist, and none is created
	if !errors.Is(err, ticket.ErrMayExist) || created.Key != "" {
		t.Errorf("CreateSubTask = %+v, %v; want no ticket and ticket.ErrMayExist", created, err)
	}
	if subs := subTasksOf(fake, "ABC-1"); len(subs) != 0 {
		t.Errorf("sub-tasks = %q, want none", subs)
	}
}

func TestTracker_CreateSubTaskWithMayExistTellsAFailedLookFromASubTaskNotShown(t *testing.T) {
	// Given a Jira that does not answer whose account the access is, which the look for the earlier sub-task needs
	fake, _ := subTaskSite(t)
	tracker := jira.NewTracker(namelessAccess{fake}, site)

	// When creating a sub-task as one that may exist
	_, err := tracker.CreateSubTask(t.Context(), "ABC-1",
		ticket.NewSubTask{Title: "Add the label", Text: "Add it.", Attempt: "ATTEMPT1", MayExist: true})

	// Then the look's failure is answered, without ticket.ErrMayExist
	if !errors.Is(err, errNameless) || errors.Is(err, ticket.ErrMayExist) {
		t.Errorf("CreateSubTask = %v, want the look's failure without ticket.ErrMayExist", err)
	}
}

var errNameless = errors.New("no account")

// namelessAccess is a Jira that fails to answer the access's account.
type namelessAccess struct{ *jiratest.API }

func (namelessAccess) Myself(context.Context) (string, error) { return "", errNameless }

// hidingSubTasks is a Jira whose issues name no sub-task yet.
type hidingSubTasks struct{ *jiratest.API }

func (h hidingSubTasks) GetIssue(ctx context.Context, key string) (jira.Issue, error) {
	issue, err := h.API.GetIssue(ctx, key)
	issue.Fields.Subtasks = nil
	return issue, err
}

func TestTracker_CreateSubTaskPassesByAMarkedSubTaskAnotherAccountCreated(t *testing.T) {
	// Given a lost create and a sub-task by another account carrying the same attempt's marker
	fake, tracker := subTaskSite(t)
	marker := "<!-- schematicx kind=subtask ref=ABC-1/ATTEMPT1 -->"
	if _, err := tracker.CreateSubTask(t.Context(), "ABC-1", ticket.NewSubTask{Title: "Copy", Text: "x\n\n" + marker}); err != nil {
		t.Fatal(err)
	}
	fake.SetCreator("ABC-2", "acc-mallory")
	fake.AnswerNextCreates(jiratest.Answer{Err: errors.New("connection reset")})

	// When creating the sub-task with that attempt
	_, err := tracker.CreateSubTask(t.Context(), "ABC-1",
		ticket.NewSubTask{Title: "Add the label", Text: "Add it.", Attempt: "ATTEMPT1"})

	// Then the other account's sub-task is not taken for it
	if !errors.Is(err, ticket.ErrMayExist) {
		t.Errorf("CreateSubTask = %v, want ticket.ErrMayExist", err)
	}
}

func TestTracker_CreateSubTaskAnswersAJiraRefusalWithoutLookingForTheSubTask(t *testing.T) {
	// Given a Jira refusing the create with a 400
	fake, tracker := subTaskSite(t)
	fake.AnswerNextCreates(jiratest.Answer{Err: &jira.StatusError{Method: http.MethodPost, Path: "/rest/api/3/issue", Code: 400}})

	// When creating a sub-task with an attempt
	_, err := tracker.CreateSubTask(t.Context(), "ABC-1",
		ticket.NewSubTask{Title: "Add the label", Text: "Add it.", Attempt: "ATTEMPT1"})

	// Then the refusal is answered, not that the sub-task may exist
	var status *jira.StatusError
	if !errors.As(err, &status) || errors.Is(err, ticket.ErrMayExist) {
		t.Errorf("CreateSubTask = %v, want Jira's refusal without ticket.ErrMayExist", err)
	}
}

func TestTracker_CreateSubTaskRefusesAProjectWithoutASubTaskTypeSayingSo(t *testing.T) {
	// Given a project without a sub-task issue type
	fake, tracker := subTaskSite(t)
	fake.RemoveSubTaskType()

	// When creating a sub-task of ABC-1
	_, err := tracker.CreateSubTask(t.Context(), "ABC-1", ticket.NewSubTask{Title: "Add the label", Text: "Add it."})

	// Then the error says the project has no sub-task type, wrapping ticket.ErrNoSubTasks, and nothing is created
	if err == nil || !strings.Contains(err.Error(), "no sub-task issue type") || !errors.Is(err, ticket.ErrNoSubTasks) {
		t.Errorf("CreateSubTask = %v, want an error saying ABC has no sub-task issue type", err)
	}
	if got := len(fake.Issues()); got != 1 {
		t.Errorf("%d issues, want only ABC-1", got)
	}
}

func TestTracker_CreateSubTaskRefusesAParentThatIsItselfASubTaskSayingSo(t *testing.T) {
	// Given ABC-2, a sub-task of ABC-1
	fake, tracker := subTaskSite(t)
	if _, err := tracker.CreateSubTask(t.Context(), "ABC-1", ticket.NewSubTask{Title: "Sub"}); err != nil {
		t.Fatal(err)
	}

	// When creating a sub-task of ABC-2
	_, err := tracker.CreateSubTask(t.Context(), "ABC-2", ticket.NewSubTask{Title: "Sub of sub"})

	// Then the error says ABC-2 is itself a sub-task, wrapping ticket.ErrNoSubTasks, and nothing is created
	if err == nil || !strings.Contains(err.Error(), "ABC-2 is itself a sub-task") || !errors.Is(err, ticket.ErrNoSubTasks) {
		t.Errorf("CreateSubTask = %v, want an error saying ABC-2 is itself a sub-task", err)
	}
	if got := len(fake.Issues()); got != 2 {
		t.Errorf("%d issues, want ABC-1 and ABC-2", got)
	}
}

func TestTracker_CreateSubTaskAnswersTheSubTaskWithABlockerErrorWhenJiraRefusesTheLink(t *testing.T) {
	// Given ABC-1 with a sub-task ABC-2, and a Jira refusing the next link
	fake, tracker := subTaskSite(t)
	if _, err := tracker.CreateSubTask(t.Context(), "ABC-1", ticket.NewSubTask{Title: "First"}); err != nil {
		t.Fatal(err)
	}
	fake.AnswerNextLinks(jiratest.Answer{Err: &jira.StatusError{Method: http.MethodPost, Path: "/rest/api/3/issueLink", Code: 403}})

	// When creating a sub-task blocked by ABC-2
	created, err := tracker.CreateSubTask(t.Context(), "ABC-1", ticket.NewSubTask{Title: "Second", BlockedBy: []string{"ABC-2"}})

	// Then the sub-task is answered with a *ticket.BlockerError naming ABC-2
	var blockerErr *ticket.BlockerError
	if !errors.As(err, &blockerErr) || blockerErr.Blocker != "ABC-2" || created.Key != "ABC-3" {
		t.Errorf("CreateSubTask = %+v, %v; want ABC-3 with a BlockerError for ABC-2", created, err)
	}
}

func TestTracker_LinkSubTaskAddsOnlyTheMissingBlockerLinks(t *testing.T) {
	// Given sub-tasks ABC-2, ABC-3 and ABC-4 of ABC-1, ABC-4 blocked by ABC-2
	_, tracker := subTaskSite(t)
	for _, title := range []string{"A", "B"} {
		if _, err := tracker.CreateSubTask(t.Context(), "ABC-1", ticket.NewSubTask{Title: title}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tracker.CreateSubTask(t.Context(), "ABC-1", ticket.NewSubTask{Title: "C", BlockedBy: []string{"ABC-2"}}); err != nil {
		t.Fatal(err)
	}

	// When linking ABC-4 blocked by ABC-2 and ABC-3
	err := tracker.LinkSubTask(t.Context(), "ABC-1", "ABC-4", []string{"ABC-2", "ABC-3"})
	if err != nil {
		t.Fatal(err)
	}

	// Then ABC-4 is blocked by each once
	blockers, err := tracker.Blockers(t.Context(), "ABC-4")
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, b := range blockers {
		keys = append(keys, b.Key)
	}
	if diff := cmp.Diff([]string{"ABC-2", "ABC-3"}, keys); diff != "" {
		t.Errorf("blockers (-want +got):\n%s", diff)
	}
}

func TestTracker_LinkSubTaskRefusesAnIssueThatIsNoSubTaskOfTheParent(t *testing.T) {
	// Given ABC-1 and ABC-5, no sub-task of it
	fake, tracker := subTaskSite(t)
	fake.Put("ABC-5", "acc-ann")

	// When linking ABC-5 as a sub-task of ABC-1
	err := tracker.LinkSubTask(t.Context(), "ABC-1", "ABC-5", nil)

	// Then it is refused, saying it is not a sub-task
	if err == nil || !strings.Contains(err.Error(), "ABC-5 is not a sub-task of ABC-1") {
		t.Errorf("LinkSubTask = %v, want an error saying ABC-5 is not a sub-task of ABC-1", err)
	}
}

func TestTracker_LinkSubTaskAnswersErrTicketClosedForADoneSubTask(t *testing.T) {
	// Given a done sub-task ABC-2 of ABC-1
	fake, tracker := subTaskSite(t)
	if _, err := tracker.CreateSubTask(t.Context(), "ABC-1", ticket.NewSubTask{Title: "A"}); err != nil {
		t.Fatal(err)
	}
	if err := fake.Transition(t.Context(), "ABC-2", "31"); err != nil {
		t.Fatal(err)
	}

	// When linking it
	err := tracker.LinkSubTask(t.Context(), "ABC-1", "ABC-2", nil)

	// Then it answers an error wrapping ticket.ErrTicketClosed
	if !errors.Is(err, ticket.ErrTicketClosed) {
		t.Errorf("LinkSubTask = %v, want ticket.ErrTicketClosed", err)
	}
}

func TestTracker_NewestAnswersNoBoundWithoutReadingTheProject(t *testing.T) {
	// Given a Jira whose searches fail
	fake, _ := subTaskSite(t)
	tracker := jira.NewTracker(failingSearch{fake}, site)

	// When reading the newest beside ABC-1
	newest, err := tracker.Newest(t.Context(), "ABC-1")

	// Then it is "", read without a search
	if err != nil || newest != "" {
		t.Errorf("Newest = %q, %v; want none", newest, err)
	}
}

// failingSearch is a Jira whose every search fails.
type failingSearch struct{ *jiratest.API }

func (failingSearch) Search(context.Context, string) ([]jira.Issue, error) {
	return nil, errors.New("search is down")
}

func TestTracker_SubTasksListsASubTaskJirasSearchDoesNotShowYet(t *testing.T) {
	// Given a sub-task ABC-2 of ABC-1 in a Jira whose searches show nothing yet
	fake, _ := subTaskSite(t)
	tracker := jira.NewTracker(hidingSearch{fake}, site)
	if _, err := tracker.CreateSubTask(t.Context(), "ABC-1", ticket.NewSubTask{Title: "A"}); err != nil {
		t.Fatal(err)
	}

	// When listing the sub-tasks of ABC-1
	subs, err := tracker.SubTasks(t.Context(), "ABC-1")

	// Then ABC-2 is listed
	if err != nil || len(subs) != 1 || subs[0].Key != "ABC-2" {
		t.Errorf("SubTasks = %+v, %v; want ABC-2", subs, err)
	}
}

// hidingSearch is a Jira whose searches show no issue yet.
type hidingSearch struct{ *jiratest.API }

func (hidingSearch) Search(context.Context, string) ([]jira.Issue, error) { return nil, nil }

func TestTracker_SubTasksLeavesOutAnEpicsStories(t *testing.T) {
	// Given the epic ABC-1 with the story ABC-2 and the sub-task ABC-3
	fake, tracker := subTaskSite(t)
	fake.Put("ABC-2", "acc-ann")
	fake.MakeChildOf("ABC-2", "ABC-1")
	if _, err := tracker.CreateSubTask(t.Context(), "ABC-1", ticket.NewSubTask{Title: "A"}); err != nil {
		t.Fatal(err)
	}

	// When listing the sub-tasks of ABC-1
	subs, err := tracker.SubTasks(t.Context(), "ABC-1")

	// Then only ABC-3 is listed
	if err != nil || len(subs) != 1 || subs[0].Key != "ABC-3" {
		t.Errorf("SubTasks = %+v, %v; want only ABC-3", subs, err)
	}
}

func TestTracker_LinkSubTaskRefusesAnEpicsStory(t *testing.T) {
	// Given the epic ABC-1 with the story ABC-2
	fake, tracker := subTaskSite(t)
	fake.Put("ABC-2", "acc-ann")
	fake.MakeChildOf("ABC-2", "ABC-1")

	// When linking ABC-2 as a sub-task of ABC-1
	err := tracker.LinkSubTask(t.Context(), "ABC-1", "ABC-2", nil)

	// Then it is refused, saying it is not a sub-task
	if err == nil || !strings.Contains(err.Error(), "ABC-2 is not a sub-task of ABC-1") {
		t.Errorf("LinkSubTask = %v, want an error saying ABC-2 is not a sub-task of ABC-1", err)
	}
}

func TestTracker_ASubTaskTheFactoryLabelledStartsNoWorkButOneATrustedAccountLabelledDoes(t *testing.T) {
	// The factory's own accountId is listed too, by mistake: its labels must still start nothing.
	trust := jira.NewTrust([]string{"acc-ann", jiratest.Own})
	tests := []struct {
		name     string
		labeller string
		want     bool
	}{
		{"labelled by the factory's own access", jiratest.Own, false},
		{"labelled by a trusted account", "acc-ann", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a sub-task the factory's Jira access created, then labelled factory:g by tt.labeller
			fake, tracker := subTaskSite(t)
			sub, err := tracker.CreateSubTask(t.Context(), "ABC-1", ticket.NewSubTask{Title: "A"})
			if err != nil {
				t.Fatal(err)
			}
			fake.AddLabel(sub.Key, tt.labeller, "factory:g")

			// When reading who gave its label
			adders, err := tracker.StartedBy(t.Context(), sub.Key)
			if err != nil {
				t.Fatal(err)
			}

			// Then only a trusted account's label may start work
			if got := trust.MayStart(adders["factory:g"]); got != tt.want {
				t.Errorf("MayStart(%q) = %v, want %v", adders["factory:g"], got, tt.want)
			}
		})
	}
}

// subTaskWorkflow offers a sub-task a move to In Progress, Done and Won't Do, the last two of Jira's done category.
func subTaskWorkflow() []jira.Transition {
	return []jira.Transition{
		{ID: "21", To: jira.Status{Name: "In Progress", StatusCategory: jira.StatusCategory{Key: "indeterminate"}}},
		{ID: "41", To: jira.Status{Name: "Won't Do", StatusCategory: jira.StatusCategory{Key: "done"}}},
		{ID: "31", To: jira.Status{Name: "Done", StatusCategory: jira.StatusCategory{Key: "done"}}},
	}
}

// subTaskTracker is a fake holding ABC-2, to do, a sub-task of ABC-1, offering subTaskWorkflow, and a tracker moving
// project ABC's sub-tasks to statuses.
func subTaskTracker(t *testing.T, statuses jira.SubTaskStatuses) (*jiratest.API, jira.Tracker) {
	t.Helper()
	fake, tracker := subTaskSite(t)
	fake.Put("ABC-2", "acc-ann")
	fake.MakeSubTaskOf("ABC-2", "ABC-1")
	fake.SetWorkflow(subTaskWorkflow())
	return fake, tracker.WithSubTaskStatuses(map[string]jira.SubTaskStatuses{"ABC": statuses})
}

func TestTracker_SetStateMovesASubTaskToTheStatusItsProjectNamesForItsPartInOneMove(t *testing.T) {
	tests := []struct {
		name   string
		reason ticket.DoneReason
		want   string
	}{
		{"a merged part to done", ticket.Completed, "ABC-2 31"},
		{"a skipped part to dropped", ticket.NotPlanned, "ABC-2 41"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given sub-task ABC-2 in To Do, whose project names Done for merged parts and Won't Do for skipped ones
			fake, tracker := subTaskTracker(t, jira.SubTaskStatuses{Done: "Done", Dropped: "Won't Do"})

			// When it is set done for its part with tt.reason
			err := tracker.SetState(t.Context(), "ABC-2", ticket.StateChange{
				State: factory.Done, Reason: tt.reason, SubTask: true,
			})
			// Then Jira got the one move to the status named for it
			if err != nil {
				t.Fatalf("SetState = %v, want nil", err)
			}
			if diff := cmp.Diff([]string{tt.want}, fake.Posted()); diff != "" {
				t.Errorf("moves (-want +got):\n%s", diff)
			}
		})
	}
}

// unreachable is an API any call on which panics, for a tracker that is to call Jira not at all.
type unreachable struct{ jira.API }

func TestTracker_SetStateCallsJiraNotAtAllForASubTaskWhoseStatusIsNotNamed(t *testing.T) {
	tests := []struct {
		name     string
		statuses map[string]jira.SubTaskStatuses
		change   ticket.StateChange
	}{
		{"no sub-task statuses", nil, ticket.StateChange{State: factory.Done, Reason: ticket.Completed, SubTask: true}},
		{
			"a skipped part with only done named",
			map[string]jira.SubTaskStatuses{"ABC": {Done: "Done"}},
			ticket.StateChange{State: factory.Done, Reason: ticket.NotPlanned, SubTask: true},
		},
		{
			"a merged part with only dropped named",
			map[string]jira.SubTaskStatuses{"ABC": {Dropped: "Won't Do"}},
			ticket.StateChange{State: factory.Done, Reason: ticket.Completed, SubTask: true},
		},
		{
			"another project's statuses",
			map[string]jira.SubTaskStatuses{"XYZ": {Done: "Done", Dropped: "Won't Do"}},
			ticket.StateChange{State: factory.Done, Reason: ticket.Completed, SubTask: true},
		},
		{
			"a sub-task set in progress",
			map[string]jira.SubTaskStatuses{"ABC": {Done: "Done", Dropped: "Won't Do"}},
			ticket.StateChange{State: factory.InProgress, SubTask: true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a tracker over a Jira that must not be reached, with tt.statuses
			tracker := jira.NewTracker(unreachable{}, site).WithSubTaskStatuses(tt.statuses)

			// When sub-task ABC-2 is set as tt.change says
			err := tracker.SetState(t.Context(), "ABC-2", tt.change)

			// Then it answers that no status is named, without reaching Jira
			if !errors.Is(err, ticket.ErrNoStatusNamed) {
				t.Errorf("SetState = %v, want an error wrapping ticket.ErrNoStatusNamed", err)
			}
		})
	}
}

func TestTracker_SetStateLeavesASubTaskInJirasDoneCategory(t *testing.T) {
	// Given sub-task ABC-2 already in Won't Do, whose project names Done for merged parts
	fake, tracker := subTaskTracker(t, jira.SubTaskStatuses{Done: "Done", Dropped: "Won't Do"})
	if err := tracker.SetState(t.Context(), "ABC-2", ticket.StateChange{
		State: factory.Done, Reason: ticket.NotPlanned, SubTask: true,
	}); err != nil {
		t.Fatal(err)
	}

	// When it is set done for its part as merged
	err := tracker.SetState(t.Context(), "ABC-2", ticket.StateChange{
		State: factory.Done, Reason: ticket.Completed, SubTask: true,
	})
	// Then it stays in Won't Do: Jira got no move but the first
	if err != nil {
		t.Fatalf("SetState = %v, want nil", err)
	}
	if diff := cmp.Diff([]string{"ABC-2 41"}, fake.Posted()); diff != "" {
		t.Errorf("moves (-want +got):\n%s", diff)
	}
}

func TestTracker_SetStateAnswersErrNoFittingMoveForASubTaskWhoseDoneStatusIsNotOffered(t *testing.T) {
	// Given sub-task ABC-2 in To Do, whose project names Closed for merged parts, which its workflow does not offer
	fake, tracker := subTaskTracker(t, jira.SubTaskStatuses{Done: "Closed"})

	// When it is set done for its part as merged
	err := tracker.SetState(t.Context(), "ABC-2", ticket.StateChange{
		State: factory.Done, Reason: ticket.Completed, SubTask: true,
	})

	// Then it answers a ticket.ErrNoFittingMove naming Closed and the statuses offered, and Jira got no move
	var noMove *ticket.NoFittingMoveError
	if !errors.As(err, &noMove) || !errors.Is(err, ticket.ErrNoFittingMove) {
		t.Fatalf("SetState = %v, want a *ticket.NoFittingMoveError", err)
	}
	want := ticket.NoFittingMoveError{Ticket: "ABC-2", Wanted: "Closed", Offered: []string{"In Progress", "Won't Do", "Done"}}
	if diff := cmp.Diff(want, *noMove); diff != "" {
		t.Errorf("error (-want +got):\n%s", diff)
	}
	if moves := fake.Posted(); len(moves) != 0 {
		t.Errorf("moves = %v, want none", moves)
	}
}
