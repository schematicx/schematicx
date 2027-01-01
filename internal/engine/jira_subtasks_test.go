package engine_test

import (
	"bytes"
	"context"
	"errors"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/jira"
	"github.com/schematicx/schematicx/internal/jira/jiratest"
	"github.com/schematicx/schematicx/internal/ticket"
)

// jiraPlanFixture is jiraTicketFixture for a G-1 from ABC-12 at a station listing the sub-issue tools, whose engine
// sends Jira's keys to api and every other key to gh.
func jiraPlanFixture(t *testing.T, api *jiratest.API, gh *subIssuesGitHub) fixture {
	t.Helper()
	return subTaskToolsFixture(t, jiraTicketFixture(t, api, &bytes.Buffer{}, station("plan", to(factory.End))), api, gh)
}

// subTaskToolsFixture is f at a station listing the sub-issue tools, whose engine sends Jira's keys to api and every
// other key to gh.
func subTaskToolsFixture(t *testing.T, f fixture, api jira.API, gh *subIssuesGitHub) fixture {
	t.Helper()
	f.engine.Definition.Current().Factories[0].Stations[0].Tools = []factory.Tool{
		{Name: "create_subissue"}, {Name: "list_subissues"}, {Name: "start_subissue"},
	}
	server := httptest.NewServer(gh)
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t")}
	f.engine.Tickets = ticket.Dispatch{
		Default: newSubTaskTracker(client),
		Routes:  []ticket.Route{{Owns: jira.IsKey, Tracker: jira.NewTracker(api, jiraSite)}},
	}
	return f
}

// toolCall is one call of a tool by the fake claude.
type toolCall struct{ name, args string }

// toolsRun runs G-1 with a claude that makes calls in order, then finishes, and answers each call's answer in order.
// A turn after the first, such as one after a refused finish, makes none of them again.
func toolsRun(t *testing.T, f fixture, calls ...toolCall) []toolAnswer {
	t.Helper()
	dir := t.TempDir()
	var script []string
	for i, c := range calls {
		out := filepath.Join(dir, strconv.Itoa(i))
		script = append(script, "[ -e '"+out+"' ] || tool "+c.name+" '"+c.args+"' '"+out+"'")
	}
	fakeClaude(t, f.engine, strings.Join(script, "\n"))
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	answers := make([]toolAnswer, 0, len(calls))
	for i := range calls {
		answers = append(answers, readToolAnswer(t, filepath.Join(dir, strconv.Itoa(i))))
	}
	return answers
}

func answerTexts(answers []toolAnswer) []string {
	texts := make([]string, 0, len(answers))
	for _, a := range answers {
		text := a.Content[0].Text
		if a.IsError {
			text = "refused: " + text
		}
		texts = append(texts, text)
	}
	return texts
}

// jiraSubTasks answers each sub-task of parent in api as "<key> <type> <project> <summary>", by key.
func jiraSubTasks(api *jiratest.API, parent string) []string {
	var subs []string
	for _, issue := range api.Issues() {
		if issue.Fields.Parent != nil && issue.Fields.Parent.Key == parent {
			subs = append(subs, strings.Join([]string{
				issue.Key, issue.Fields.IssueType.Name, issue.Fields.Project.Key, issue.Fields.Summary,
			}, " "))
		}
	}
	return subs
}

func TestCreateSubissue_FilesAJiraTicketsPartsAsJiraSubTasksAndListsThemByKey(t *testing.T) {
	t.Parallel()

	// Given a plan station on Jira's ABC-12, whose project has a sub-task type
	api := &jiratest.API{}
	gh := newSubIssuesGitHub()
	f := jiraPlanFixture(t, api, gh)

	// When the agent creates two sub-issues, the second blocked by the first (13), lists them and starts 14 and 13
	answers := toolsRun(t, f,
		toolCall{"create_subissue", subissueArgs("Add the label")},
		toolCall{"create_subissue", subissueArgs("Test the label", 13)},
		toolCall{"list_subissues", "{}"},
		toolCall{"start_subissue", `{"number":14}`},
		toolCall{"start_subissue", `{"number":13}`},
	)

	// Then Jira holds two sub-tasks of ABC-12 of its sub-task type in ABC, the second blocked by the first
	wantSubs := []string{"ABC-13 Sub-task ABC Add the label", "ABC-14 Sub-task ABC Test the label"}
	if diff := cmp.Diff(wantSubs, jiraSubTasks(api, "ABC-12")); diff != "" {
		t.Errorf("sub-tasks (-want +got):\n%s", diff)
	}
	blockers, err := jira.NewTracker(api, jiraSite).Blockers(t.Context(), "ABC-14")
	if err != nil || len(blockers) != 1 || blockers[0].Key != "ABC-13" {
		t.Errorf("blockers of ABC-14 = %+v, %v; want ABC-13", blockers, err)
	}
	// And the tools name them by key
	texts := answerTexts(answers)
	want := []string{
		"Created sub-issue ABC-13: Add the label",
		"Created sub-issue ABC-14: Test the label",
		"ABC-13 [todo] Add the label\nABC-14 [todo, blocked by ABC-13] Test the label",
		"refused: ABC-14 is blocked by ABC-13: start it once each is merged or skipped.",
	}
	if diff := cmp.Diff(want, texts[:4]); diff != "" {
		t.Errorf("answers (-want +got):\n%s", diff)
	}
	if !strings.HasPrefix(texts[4], "<subissue>\nABC-13 Add the label\n") {
		t.Errorf("start_subissue 13 = %q, want it to name ABC-13", texts[4])
	}
	// And GitHub got no issue
	if posts := gh.posts(); len(posts) != 0 {
		t.Errorf("GitHub got %d POSTs, want none", len(posts))
	}
}

func TestCreateSubissue_RecordsAJiraSubTasksKeyAndURLInItsEntries(t *testing.T) {
	t.Parallel()

	// Given a plan station on Jira's ABC-12
	api := &jiratest.API{}
	f := jiraPlanFixture(t, api, newSubIssuesGitHub())

	// When the agent creates a sub-issue and starts it
	toolsRun(t, f,
		toolCall{"create_subissue", subissueArgs("Add the label")},
		toolCall{"start_subissue", `{"number":13}`},
	)

	// Then both entries name ABC-13 by its key and URL
	at := now.UTC().Format("2006-01-02T15:04:05Z07:00")
	url := jiraSite + "/browse/ABC-13"
	want := []factory.SubissueData{
		{Action: "planned", Number: 13, Title: "Add the label", At: at, Key: "ABC-13", URL: url},
		{Action: "started", Number: 13, Title: "Add the label", At: at, Key: "ABC-13", URL: url},
	}
	if diff := cmp.Diff(want, subissueEntries(t, f)); diff != "" {
		t.Errorf("subissue entries (-want +got):\n%s", diff)
	}
}

func TestCreateSubissue_FindsAJiraSubTaskWhoseAnswerWasLostWhenTheTaskIsFiledAgain(t *testing.T) {
	t.Parallel()

	// Given a plan station on Jira's ABC-12, and a Jira that creates the first sub-task but loses the answer, and whose
	// listings of ABC-12's sub-tasks do not show it until the second filing looks for its attempt
	api := &jiratest.API{}
	api.AnswerNextCreates(jiratest.Answer{Apply: true, Err: errors.New("connection reset")})
	f := jiraTicketFixture(t, api, &bytes.Buffer{}, station("plan", to(factory.End)))
	f = subTaskToolsFixture(t, f, &searchHiding{API: api, hide: 2}, newSubIssuesGitHub())

	// When the agent files the task, then again with the same title
	answers := answerTexts(toolsRun(t, f,
		toolCall{"create_subissue", subissueArgs("Add the label")},
		toolCall{"create_subissue", subissueArgs("Add the label")},
	))

	// Then the first is answered as maybe created, the second finds it, and Jira holds one sub-task with that title
	if !strings.HasPrefix(answers[0], "refused: create_subissue could not confirm whether the tracker created") {
		t.Errorf("first answer = %q, want that it may exist", answers[0])
	}
	if answers[1] != "Created sub-issue ABC-13: Add the label" {
		t.Errorf("second answer = %q, want Created sub-issue ABC-13: Add the label", answers[1])
	}
	if diff := cmp.Diff([]string{"ABC-13 Sub-task ABC Add the label"}, jiraSubTasks(api, "ABC-12")); diff != "" {
		t.Errorf("sub-tasks (-want +got):\n%s", diff)
	}
}

// searchHiding is a Jira whose first hide searches for sub-tasks that find any answer none.
type searchHiding struct {
	*jiratest.API
	mu   sync.Mutex
	hide int
}

func (s *searchHiding) Search(ctx context.Context, jql string) ([]jira.Issue, error) {
	issues, err := s.API.Search(ctx, jql)
	s.mu.Lock()
	defer s.mu.Unlock()
	if strings.HasPrefix(jql, "parent = ") && len(issues) > 0 && s.hide > 0 {
		s.hide--
		return nil, err
	}
	return issues, err
}

func TestCreateSubissue_RefusesAJiraTicketThatCannotGetSubTasksSayingWhy(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		setUp func(api *jiratest.API)
		want  string
	}{
		{"a project without a sub-task type", func(api *jiratest.API) { api.RemoveSubTaskType() }, "no sub-task issue type"},
		{"a ticket that is itself a sub-task", func(api *jiratest.API) {
			api.Put("ABC-11", "alice")
			api.MakeSubTaskOf("ABC-12", "ABC-11")
		}, "ABC-12 is itself a sub-task"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given a plan station on Jira's ABC-12, which is tt.name
			api := &jiratest.API{}
			f := jiraPlanFixture(t, api, newSubIssuesGitHub())
			tt.setUp(api)
			before := api.Issues()

			// When the agent files a task
			answer := answerTexts(toolsRun(t, f, toolCall{"create_subissue", subissueArgs("Add the label")}))[0]

			// Then it is refused saying why, and Jira is as it was
			if !strings.HasPrefix(answer, "refused: create_subissue could not create the issue: ") ||
				!strings.Contains(answer, tt.want) {
				t.Errorf("answer = %q, want a refusal saying %q", answer, tt.want)
			}
			if diff := cmp.Diff(before, api.Issues()); diff != "" {
				t.Errorf("issues (-before +after):\n%s", diff)
			}
		})
	}
}

func TestSubissueTools_RefuseAWorkItemWhoseTicketKeyNamesNoNumber(t *testing.T) {
	t.Parallel()

	// Given a plan station on a ticket keyed widgets-main, which names no sub-task by number
	item := issueItem(7, "The save button has no label.")
	item.Ticket = &factory.Ticket{Tracker: "other", Key: "widgets-main", State: factory.InProgress}
	gh := newSubIssuesGitHub("Existing")
	f := newFixtureForItem(t, "", item, nil)
	withStations(t, f, station("plan", to(factory.End)))
	f = subTaskToolsFixture(t, f, &jiratest.API{}, gh)

	// When the agent calls each sub-issue tool
	answers := answerTexts(toolsRun(t, f,
		toolCall{"create_subissue", subissueArgs("Add the label")},
		toolCall{"list_subissues", "{}"},
		toolCall{"start_subissue", `{"number":8}`},
	))

	// Then each is refused, saying the tracker's keys don't name sub-tasks by number, and nothing is created
	for i, answer := range answers {
		if !strings.HasPrefix(answer, "refused: ") || !strings.Contains(answer, "don't name sub-tasks by number") {
			t.Errorf("answer %d = %q, want a refusal saying the keys don't name sub-tasks by number", i, answer)
		}
	}
	if posts := gh.posts(); len(posts) != 0 {
		t.Errorf("GitHub got %d POSTs, want none", len(posts))
	}
}

// jiraStatus is the name of the status of issue key in api.
func jiraStatus(api *jiratest.API, key string) string {
	for _, issue := range api.Issues() {
		if issue.Key == key {
			return issue.Fields.Status.Name
		}
	}
	return ""
}

func TestMergeSubissue_MovesTheMergedJiraSubTaskToDone(t *testing.T) {
	t.Parallel()

	// Given a build station on Jira's ABC-12 with its open sub-task ABC-13, a tracker without labels as the labeler,
	// and a build agent that spawns implement, waits and merges its branch for 13
	api := &jiratest.API{}
	f := jiraTicketFixture(t, api, &bytes.Buffer{},
		factory.Station{
			Name: "build", Next: to(factory.End), Spawns: []string{"implement"},
			Tools: []factory.Tool{{Name: "Edit"}, {Name: "Bash"}, {Name: "merge_subissue"}},
		},
		factory.Station{Name: "implement", Next: to(factory.End), Tools: writingTools})
	api.Put("ABC-13", "alice")
	api.MakeSubTaskOf("ABC-13", "ABC-12")
	f.engine.Labels = jira.NewTracker(api, jiraSite)
	gitIn(t, f.personClone, "config", "user.name", "test")
	gitIn(t, f.personClone, "config", "user.email", "test@example.com")
	dir := t.TempDir()
	mergeClaude(t, f.engine, dir, "echo Save > label.txt", mergeArgs(13, implementBranch))

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the merge is answered without a problem, ABC-13 is in Done, and the merged entry names it by key and URL
	answer := readToolAnswer(t, filepath.Join(dir, "merge-0"))
	if text := answer.Content[0].Text; answer.IsError || !strings.Contains(text, "sub-issue ABC-13 ") ||
		!strings.HasSuffix(text, "is done.") {
		t.Errorf("answer = %+v, want that ABC-13 is done and nothing more", answer)
	}
	if status := jiraStatus(api, "ABC-13"); status != "Done" {
		t.Errorf("status of ABC-13 = %q, want Done", status)
	}
	at := now.UTC().Format("2006-01-02T15:04:05Z07:00")
	want := []factory.SubissueData{{
		Action: "merged", Number: 13, Title: "Issue ABC-13", At: at, Key: "ABC-13", URL: jiraSite + "/browse/ABC-13",
	}}
	if diff := cmp.Diff(want, subissueEntries(t, f)); diff != "" {
		t.Errorf("subissue entries (-want +got):\n%s", diff)
	}
}

func TestSkipSubissue_CommentsOnTheJiraSubTaskAndMovesItToWontDo(t *testing.T) {
	t.Parallel()

	// Given a plan station on Jira's ABC-12 that may skip, whose workflow offers Done and Won't Do
	api := &jiratest.API{}
	f := jiraPlanFixture(t, api, newSubIssuesGitHub())
	tools := &f.engine.Definition.Current().Factories[0].Stations[0].Tools
	*tools = append(*tools, factory.Tool{Name: "skip_subissue"})
	done := jira.StatusCategory{Key: "done"}
	api.SetWorkflow(append(jiratest.Workflow(), jira.Transition{
		ID: "41", To: jira.Status{Name: "Won't Do", StatusCategory: done},
	}))

	// When the agent creates sub-task ABC-13 and skips it
	answers := toolsRun(t, f,
		toolCall{"create_subissue", subissueArgs("Add the label")},
		toolCall{"skip_subissue", skipArgs(13, "covered by ABC-14")},
	)

	// Then ABC-13 got the skip comment and is in Won't Do
	if want := "Skipped sub-issue ABC-13 Add the label: it is closed as not planned."; answers[1].IsError ||
		answers[1].Content[0].Text != want {
		t.Errorf("skip_subissue = %+v, want %q", answers[1], want)
	}
	comments := api.CommentsOn("ABC-13")
	if len(comments) != 1 || !strings.HasPrefix(jira.Markdown(comments[0].Body), "Skipped: covered by ABC-14") {
		t.Errorf("comments on ABC-13 = %+v, want one starting Skipped: covered by ABC-14", comments)
	}
	if status := jiraStatus(api, "ABC-13"); status != "Won't Do" {
		t.Errorf("status of ABC-13 = %q, want Won't Do", status)
	}
}

func TestSkipSubissue_LeavesOpenAndRecordsAJiraSubTaskWhoseWorkflowOffersNoDoneMove(t *testing.T) {
	t.Parallel()

	// Given a plan station on Jira's ABC-12 that may skip, whose workflow offers only In Progress
	api := &jiratest.API{}
	f := jiraPlanFixture(t, api, newSubIssuesGitHub())
	tools := &f.engine.Definition.Current().Factories[0].Stations[0].Tools
	*tools = append(*tools, factory.Tool{Name: "skip_subissue"})
	api.SetWorkflow(jiratest.Workflow()[:1])

	// When the agent creates sub-task ABC-13, skips it and lists the sub-issues
	answers := answerTexts(toolsRun(t, f,
		toolCall{"create_subissue", subissueArgs("Add the label")},
		toolCall{"skip_subissue", skipArgs(13, "covered by ABC-14")},
		toolCall{"list_subissues", "{}"},
	))

	// Then ABC-13 got the comment, stays in To Do, and is listed as skipped
	if len(api.CommentsOn("ABC-13")) != 1 {
		t.Errorf("comments on ABC-13 = %+v, want one", api.CommentsOn("ABC-13"))
	}
	if status := jiraStatus(api, "ABC-13"); status != "To Do" {
		t.Errorf("status of ABC-13 = %q, want To Do", status)
	}
	if !strings.HasPrefix(answers[1], "Skipped sub-issue ABC-13 ") || !strings.Contains(answers[1], "stays open in the tracker") {
		t.Errorf("skip_subissue = %q, want it accepted saying ABC-13 stays open", answers[1])
	}
	if answers[2] != "ABC-13 [skipped] Add the label" {
		t.Errorf("list_subissues = %q, want ABC-13 [skipped] Add the label", answers[2])
	}
}
