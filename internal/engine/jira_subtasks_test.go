package engine_test

import (
	"bytes"
	"context"
	"errors"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/schematicx/schematicx/internal/engine/fakeclaude"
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
	// reads of ABC-12 do not name it until the second filing looks for its attempt
	api := &jiratest.API{}
	api.AnswerNextCreates(jiratest.Answer{Apply: true, Err: errors.New("connection reset")})
	f := jiraTicketFixture(t, api, &bytes.Buffer{}, station("plan", to(factory.End)))
	f = subTaskToolsFixture(t, f, &subTasksHiding{API: api, hide: 3}, newSubIssuesGitHub())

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

func TestCreateSubissue_CreatesNoSecondJiraSubTaskWhileTheLostOneIsStillNotShown(t *testing.T) {
	t.Parallel()

	// Given a plan station on Jira's ABC-12, and a Jira that creates the first sub-task but loses the answer, and whose
	// reads of ABC-12 do not name it until the whole second filing is over
	api := &jiratest.API{}
	api.AnswerNextCreates(jiratest.Answer{Apply: true, Err: errors.New("connection reset")})
	f := jiraTicketFixture(t, api, &bytes.Buffer{}, station("plan", to(factory.End)))
	f = subTaskToolsFixture(t, f, &subTasksHiding{API: api, hide: 4}, newSubIssuesGitHub())

	// When the agent files the task three times with the same title
	call := toolCall{"create_subissue", subissueArgs("Add the label")}
	answers := answerTexts(toolsRun(t, f, call, call, call))

	// Then the second is answered as maybe created too, the third finds it, and Jira holds one sub-task
	if !strings.HasPrefix(answers[1], "refused: create_subissue could not confirm whether the tracker created") {
		t.Errorf("second answer = %q, want that it may exist", answers[1])
	}
	if answers[2] != "Created sub-issue ABC-13: Add the label" {
		t.Errorf("third answer = %q, want Created sub-issue ABC-13: Add the label", answers[2])
	}
	if diff := cmp.Diff([]string{"ABC-13 Sub-task ABC Add the label"}, jiraSubTasks(api, "ABC-12")); diff != "" {
		t.Errorf("sub-tasks (-want +got):\n%s", diff)
	}
}

// withoutMyself is a Jira that fails to tell whose access it is, so a lost sub-task cannot be looked for.
type withoutMyself struct{ *jiratest.API }

func (withoutMyself) Myself(context.Context) (string, error) {
	return "", errors.New("connection reset")
}

func TestCreateSubissue_SaysFilingAgainCreatesNoSecondJiraSubTaskWhenTheLookForTheLostOneFails(t *testing.T) {
	t.Parallel()

	// Given a plan station on Jira's ABC-12, and a Jira that loses the answer to the first create and fails each look
	api := &jiratest.API{}
	api.AnswerNextCreates(jiratest.Answer{Apply: true, Err: errors.New("connection reset")})
	f := jiraTicketFixture(t, api, &bytes.Buffer{}, station("plan", to(factory.End)))
	f = subTaskToolsFixture(t, f, withoutMyself{api}, newSubIssuesGitHub())

	// When the agent files the task twice with the same title
	call := toolCall{"create_subissue", subissueArgs("Add the label")}
	answers := answerTexts(toolsRun(t, f, call, call))

	// Then the second answer says that filing it again creates no second one
	if !strings.HasSuffix(answers[1], "which looks for that issue and creates no second one") {
		t.Errorf("second answer = %q, want that filing again creates no second one", answers[1])
	}
}

// siblingAfterCreate is a hidingAfterCreate where a person renames each created sub-task at once and adds ABC-15, titled
// Issue ABC-15, to ABC-12.
type siblingAfterCreate struct{ hidingAfterCreate }

func (s *siblingAfterCreate) CreateJiraIssue(ctx context.Context, in jira.NewIssue) (jira.Issue, error) {
	in.Summary = "Renamed"
	created, err := s.hidingAfterCreate.CreateJiraIssue(ctx, in)
	s.Put("ABC-15", "alice")
	s.MakeSubTaskOf("ABC-15", "ABC-12")
	return created, err
}

func TestCreateSubissue_FinishesTheLostJiraSubTaskAndNotASiblingWithItsTitle(t *testing.T) {
	t.Parallel()

	// Given a plan station on Jira's ABC-12 with its sub-task ABC-13, and a Jira that creates ABC-14 but loses the
	// answer, after which a person renames ABC-14 and adds ABC-15 with its title
	api := &jiratest.API{}
	api.AnswerNextCreates(jiratest.Answer{Apply: true, Err: errors.New("connection reset")})
	f := jiraTicketFixture(t, api, &bytes.Buffer{}, station("plan", to(factory.End)))
	api.Put("ABC-13", "alice")
	api.MakeSubTaskOf("ABC-13", "ABC-12")
	f = subTaskToolsFixture(t, f, &siblingAfterCreate{hidingAfterCreate{API: api}}, newSubIssuesGitHub())

	// When the agent files the task, blocked by 13, twice
	call := toolCall{"create_subissue", subissueArgs("Issue ABC-15", 13)}
	toolsRun(t, f, call, call)

	// Then ABC-14 is blocked by ABC-13 and ABC-15 by nothing
	blockedBy := map[string][]string{}
	for _, key := range []string{"ABC-14", "ABC-15"} {
		blockers, err := jira.NewTracker(api, jiraSite).Blockers(t.Context(), key)
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range blockers {
			blockedBy[key] = append(blockedBy[key], b.Key)
		}
	}
	if diff := cmp.Diff(map[string][]string{"ABC-14": {"ABC-13"}}, blockedBy); diff != "" {
		t.Errorf("blockers (-want +got):\n%s", diff)
	}
	// And ABC-14 is the one recorded as planned
	entries := subissueEntries(t, f)
	if len(entries) != 1 || entries[0].Action != factory.SubissuePlanned || entries[0].Key != "ABC-14" {
		t.Errorf("subissue entries = %+v, want ABC-14 planned once", entries)
	}
}

func TestCreateSubissue_AnswersAJiraSubTaskAPersonAddedInPlaceOfALostOne(t *testing.T) {
	t.Parallel()

	// Given a plan station on Jira's ABC-12, and a Jira that loses a create without carrying it out, after which a person
	// adds ABC-15 with the task's title
	api := &jiratest.API{}
	api.AnswerNextCreates(jiratest.Answer{Err: errors.New("connection reset")})
	f := jiraTicketFixture(t, api, &bytes.Buffer{}, station("plan", to(factory.End)))
	f = subTaskToolsFixture(t, f, &siblingAfterCreate{hidingAfterCreate{API: api}}, newSubIssuesGitHub())

	// When the agent files the task twice
	call := toolCall{"create_subissue", subissueArgs("Issue ABC-15")}
	answers := answerTexts(toolsRun(t, f, call, call))

	// Then the second answers ABC-15 as it is
	if want := "ABC-15 Issue ABC-15 already exists as a sub-issue; it is not filed again."; answers[1] != want {
		t.Errorf("second answer = %q, want %q", answers[1], want)
	}
}

// subTasksHiding is a Jira whose first hide reads of an issue that has sub-tasks name none.
type subTasksHiding struct {
	*jiratest.API
	mu   sync.Mutex
	hide int
}

func (s *subTasksHiding) GetIssue(ctx context.Context, key string) (jira.Issue, error) {
	issue, err := s.API.GetIssue(ctx, key)
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(issue.Fields.Subtasks) > 0 && s.hide > 0 {
		s.hide--
		issue.Fields.Subtasks = nil
	}
	return issue, err
}

func TestCreateSubissue_FinishesAJiraSubTaskWhoseAnswerWasLostOnceItIsListed(t *testing.T) {
	t.Parallel()

	// Given a plan station on Jira's ABC-12 with its sub-task ABC-13, and a Jira that creates the next sub-task but
	// loses the answer, and shows it only after the look that follows
	api := &jiratest.API{}
	api.AnswerNextCreates(jiratest.Answer{Apply: true, Err: errors.New("connection reset")})
	f := jiraTicketFixture(t, api, &bytes.Buffer{}, station("plan", to(factory.End)))
	api.Put("ABC-13", "alice")
	api.MakeSubTaskOf("ABC-13", "ABC-12")
	f = subTaskToolsFixture(t, f, &hidingAfterCreate{API: api}, newSubIssuesGitHub())

	// When the agent files a task blocked by 13, then again with the same title, and once more
	args := subissueArgs("Test the label", 13)
	answers := answerTexts(toolsRun(t, f, toolCall{"create_subissue", args}, toolCall{"create_subissue", args},
		toolCall{"create_subissue", args}))

	// Then the second answers ABC-14 as created, and the third that it exists, its attempt being settled
	if !strings.HasPrefix(answers[0], "refused: create_subissue could not confirm whether the tracker created") {
		t.Errorf("first answer = %q, want that it may exist", answers[0])
	}
	want := []string{
		"Created sub-issue ABC-14: Test the label",
		"ABC-14 Test the label already exists as a sub-issue; it is not filed again.",
	}
	if diff := cmp.Diff(want, answers[1:]); diff != "" {
		t.Errorf("later answers (-want +got):\n%s", diff)
	}
	// And ABC-14 is blocked by ABC-13 and recorded as planned once, by its key and URL
	blockers, err := jira.NewTracker(api, jiraSite).Blockers(t.Context(), "ABC-14")
	if err != nil || len(blockers) != 1 || blockers[0].Key != "ABC-13" {
		t.Errorf("blockers of ABC-14 = %+v, %v; want ABC-13", blockers, err)
	}
	at := now.UTC().Format("2006-01-02T15:04:05Z07:00")
	wantEntries := []factory.SubissueData{{
		Action: "planned", Number: 14, Title: "Test the label", At: at, Key: "ABC-14", URL: jiraSite + "/browse/ABC-14",
	}}
	if diff := cmp.Diff(wantEntries, subissueEntries(t, f)); diff != "" {
		t.Errorf("subissue entries (-want +got):\n%s", diff)
	}
}

// hidingAfterCreate is a Jira whose first read of an issue with sub-tasks after a create names none.
type hidingAfterCreate struct {
	*jiratest.API
	mu   sync.Mutex
	hide bool
}

func (h *hidingAfterCreate) CreateJiraIssue(ctx context.Context, in jira.NewIssue) (jira.Issue, error) {
	h.mu.Lock()
	h.hide = true
	h.mu.Unlock()
	return h.API.CreateJiraIssue(ctx, in)
}

func (h *hidingAfterCreate) GetIssue(ctx context.Context, key string) (jira.Issue, error) {
	issue, err := h.API.GetIssue(ctx, key)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.hide && len(issue.Fields.Subtasks) > 0 {
		h.hide = false
		issue.Fields.Subtasks = nil
	}
	return issue, err
}

func TestCreateSubissue_RefusesAJiraTitleOver255Characters(t *testing.T) {
	t.Parallel()

	// Given a plan station on Jira's ABC-12
	api := &jiratest.API{}
	f := jiraPlanFixture(t, api, newSubIssuesGitHub())

	// When the agent files a task with a title of 256 characters
	answer := answerTexts(toolsRun(t, f, toolCall{"create_subissue", subissueArgs(strings.Repeat("a", 256))}))[0]

	// Then it is refused, naming Jira's limit
	if want := "refused: title is at most 255 characters for a Jira sub-task."; answer != want {
		t.Errorf("answer = %q, want %q", answer, want)
	}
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

			// Then it is refused saying why, finish is accepted all the same, and Jira is as it was
			if w, err := f.store.WorkItem(t.Context(), "G", 1); err != nil || !w.Ended {
				t.Errorf("work item = %+v, %v; want it ended", w, err)
			}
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

// doneWontDo names, for project ABC, Done for a merged part's sub-task and Won't Do for a skipped one's.
var doneWontDo = map[string]jira.SubTaskStatuses{"ABC": {Done: "Done", Dropped: "Won't Do"}}

// subTaskWorkflow offers every issue a move to In Progress, Won't Do and Done, the last two of Jira's done category.
func subTaskWorkflow() []jira.Transition {
	move := func(id, name, category string) jira.Transition {
		return jira.Transition{ID: id, To: jira.Status{Name: name, StatusCategory: jira.StatusCategory{Key: category}}}
	}
	return []jira.Transition{
		move("21", "In Progress", "indeterminate"), move("41", "Won't Do", "done"), move("31", "Done", "done"),
	}
}

// abc13Moves is each transition POST api got for ABC-13, as "<key> <transition id>".
func abc13Moves(api *jiratest.API) []string {
	return slices.DeleteFunc(api.Posted(), func(p string) bool { return !strings.HasPrefix(p, "ABC-13 ") })
}

// jiraMergeFixture is a build station on Jira's ABC-12 with its sub-task ABC-13 to do, in subTaskWorkflow, whose
// tracker moves sub-tasks to statuses, and a build agent that spawns implement, waits and merges its branch for 13,
// answering into dir.
func jiraMergeFixture(t *testing.T, api *jiratest.API, statuses map[string]jira.SubTaskStatuses, dir string) fixture {
	t.Helper()
	f := jiraTicketFixture(t, api, &bytes.Buffer{},
		factory.Station{
			Name: "build", Next: to(factory.End), Spawns: []string{"implement"},
			Tools: []factory.Tool{{Name: "Edit"}, {Name: "Bash"}, {Name: "merge_subissue"}},
		},
		factory.Station{Name: "implement", Next: to(factory.End), Tools: writingTools})
	api.Put("ABC-13", "alice")
	api.MakeSubTaskOf("ABC-13", "ABC-12")
	api.SetWorkflow(subTaskWorkflow())
	tracker := jira.NewTracker(api, jiraSite).WithStatuses(abcStatuses).WithSubTaskStatuses(statuses)
	f.engine.Tickets, f.engine.Labels = tracker, tracker
	gitIn(t, f.personClone, "config", "user.name", "test")
	gitIn(t, f.personClone, "config", "user.email", "test@example.com")
	mergeClaude(t, f.engine, dir, "echo Save > label.txt", mergeArgs(13, implementBranch))
	return f
}

func TestMergeSubissue_MovesTheMergedJiraSubTaskToTheDoneStatusItsProjectNamesInOneMove(t *testing.T) {
	t.Parallel()

	// Given a build agent merging the branch for Jira sub-task ABC-13, whose project names Done for merged parts
	api := &jiratest.API{}
	dir := t.TempDir()
	f := jiraMergeFixture(t, api, doneWontDo, dir)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the merge commit names ABC-13 only by its key
	subjects := gitIn(t, f.clone, "log", "--branches", "--format=%s")
	if !strings.Contains(subjects, "Merge #13: ABC-13\n") || strings.Contains(subjects, "Issue ABC-13") {
		t.Errorf("commit subjects = %q, want Merge #13: ABC-13 and not the title", subjects)
	}
	// And the merge is answered without a problem, ABC-13 got the one move to Done, and the merged entry names it by key
	// and URL
	answer := readToolAnswer(t, filepath.Join(dir, "merge-0"))
	if text := answer.Content[0].Text; answer.IsError || !strings.Contains(text, "sub-issue ABC-13 ") ||
		!strings.HasSuffix(text, "is done.") {
		t.Errorf("answer = %+v, want that ABC-13 is done and nothing more", answer)
	}
	if diff := cmp.Diff([]string{"ABC-13 31"}, abc13Moves(api)); diff != "" {
		t.Errorf("moves of ABC-13 (-want +got):\n%s", diff)
	}
	at := now.UTC().Format("2006-01-02T15:04:05Z07:00")
	want := []factory.SubissueData{{
		Action: "merged", Number: 13, Title: "Issue ABC-13", At: at, Key: "ABC-13", URL: jiraSite + "/browse/ABC-13",
	}}
	if diff := cmp.Diff(want, subissueEntries(t, f)); diff != "" {
		t.Errorf("subissue entries (-want +got):\n%s", diff)
	}
}

func TestMergeSubissue_MovesNoJiraSubTaskWithoutSubtaskStatuses(t *testing.T) {
	t.Parallel()

	// Given a build agent merging the branch for Jira sub-task ABC-13, whose project names no sub-task statuses
	api := &jiratest.API{}
	dir := t.TempDir()
	f := jiraMergeFixture(t, api, nil, dir)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the merge is accepted and recorded, and ABC-13 got no move
	if answer := readToolAnswer(t, filepath.Join(dir, "merge-0")); answer.IsError {
		t.Errorf("answer = %+v, want it accepted", answer)
	}
	if entries := subissueEntries(t, f); len(entries) != 1 || entries[0].Action != "merged" {
		t.Errorf("subissue entries = %+v, want one merged", entries)
	}
	if moves := abc13Moves(api); len(moves) != 0 {
		t.Errorf("moves of ABC-13 = %v, want none", moves)
	}
}

func TestMergeSubissue_SaysAJiraSubTaskStaysOpenWhenItsWorkflowOffersNoMoveToTheDoneStatus(t *testing.T) {
	t.Parallel()

	// Given a build agent merging the branch for Jira sub-task ABC-13, whose project names Done for merged parts and
	// whose workflow offers only In Progress
	api := &jiratest.API{}
	dir := t.TempDir()
	f := jiraMergeFixture(t, api, doneWontDo, dir)
	api.SetWorkflow(subTaskWorkflow()[:1])

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the merge is accepted, saying that ABC-13 stays open in the tracker, which offers no move to Done, and
	// ABC-13 got no move
	answer := readToolAnswer(t, filepath.Join(dir, "merge-0"))
	if text := answer.Content[0].Text; answer.IsError || !strings.Contains(text, "ABC-13 stays open in the tracker") ||
		!strings.Contains(text, "to Done") {
		t.Errorf("answer = %+v, want it accepted saying ABC-13 stays open with no move to Done", answer)
	}
	if moves := abc13Moves(api); len(moves) != 0 {
		t.Errorf("moves of ABC-13 = %v, want none", moves)
	}
}

// jiraSkipFixture is jiraPlanFixture for a plan station that may skip, in subTaskWorkflow, whose tracker moves
// sub-tasks to statuses.
func jiraSkipFixture(t *testing.T, api *jiratest.API, statuses map[string]jira.SubTaskStatuses) fixture {
	t.Helper()
	f := jiraTicketFixture(t, api, &bytes.Buffer{}, station("plan", to(factory.End)))
	f = subTaskToolsFixture(t, f, api, newSubIssuesGitHub())
	f.engine.Tickets = jira.NewTracker(api, jiraSite).WithStatuses(abcStatuses).WithSubTaskStatuses(statuses)
	tools := &f.engine.Definition.Current().Factories[0].Stations[0].Tools
	*tools = append(*tools, factory.Tool{Name: "skip_subissue"})
	api.SetWorkflow(subTaskWorkflow())
	return f
}

func TestSkipSubissue_CommentsOnTheJiraSubTaskAndMovesItToTheDroppedStatusInOneMove(t *testing.T) {
	t.Parallel()

	// Given a plan station on Jira's ABC-12 that may skip, whose project names Won't Do for skipped parts
	api := &jiratest.API{}
	f := jiraSkipFixture(t, api, doneWontDo)

	// When the agent creates sub-task ABC-13 and skips it
	answers := toolsRun(t, f,
		toolCall{"create_subissue", subissueArgs("Add the label")},
		toolCall{"skip_subissue", skipArgs(13, "covered by ABC-14")},
	)

	// Then ABC-13 got the skip comment and the one move to Won't Do
	if want := "Skipped sub-issue ABC-13 Add the label: it is set as skipped in Jira."; answers[1].IsError ||
		answers[1].Content[0].Text != want {
		t.Errorf("skip_subissue = %+v, want %q", answers[1], want)
	}
	comments := api.CommentsOn("ABC-13")
	if len(comments) != 1 || !strings.HasPrefix(jira.Markdown(comments[0].Body), "Skipped: covered by ABC-14") {
		t.Errorf("comments on ABC-13 = %+v, want one starting Skipped: covered by ABC-14", comments)
	}
	if diff := cmp.Diff([]string{"ABC-13 41"}, abc13Moves(api)); diff != "" {
		t.Errorf("moves of ABC-13 (-want +got):\n%s", diff)
	}
}

func TestSkipSubissue_SaysAJiraSubTaskMovedToADroppedStatusOutsideDoneIsSetAsSkipped(t *testing.T) {
	t.Parallel()

	// Given a plan station on Jira's ABC-12 that may skip, whose project names In Progress, not of Jira's done
	// category, for skipped parts
	api := &jiratest.API{}
	f := jiraSkipFixture(t, api, map[string]jira.SubTaskStatuses{"ABC": {Dropped: "In Progress"}})

	// When the agent creates sub-task ABC-13 and skips it
	answers := answerTexts(toolsRun(t, f,
		toolCall{"create_subissue", subissueArgs("Add the label")},
		toolCall{"skip_subissue", skipArgs(13, "covered by ABC-14")},
	))

	// Then ABC-13 got the one move, and the skip is answered and recorded as made, not as left open
	if diff := cmp.Diff([]string{"ABC-13 21"}, abc13Moves(api)); diff != "" {
		t.Errorf("moves of ABC-13 (-want +got):\n%s", diff)
	}
	if want := "Skipped sub-issue ABC-13 Add the label: it is set as skipped in Jira."; answers[1] != want {
		t.Errorf("skip_subissue = %q, want %q", answers[1], want)
	}
	if entries := subissueEntries(t, f); len(entries) != 2 || entries[1].Action != "skipped" || entries[1].LeftOpen {
		t.Errorf("subissue entries = %+v, want created then skipped, not left open", entries)
	}
}

func TestSkipSubissue_LeavesAJiraSubTaskWhereItIsWithoutSubtaskStatusesAndCountsItAsSkipped(t *testing.T) {
	t.Parallel()

	// Given a plan station on Jira's ABC-12 that may skip and start sub-issues, whose project names no sub-task statuses
	api := &jiratest.API{}
	f := jiraSkipFixture(t, api, nil)

	// When the agent creates sub-task ABC-13, skips it, skips it again, lists the sub-issues and finishes
	answers := answerTexts(toolsRun(t, f,
		toolCall{"create_subissue", subissueArgs("Add the label")},
		toolCall{"skip_subissue", skipArgs(13, "covered by ABC-14")},
		toolCall{"skip_subissue", skipArgs(13, "covered by ABC-14")},
		toolCall{"list_subissues", "{}"},
		toolCall{"finish", fakeclaude.OKFinishArgs},
	))

	// Then the skip is accepted saying ABC-13 stays open, as its project names no status for it, and recorded left open;
	// ABC-13 got no move, the second skip answers it already skipped, it is listed skipped, and finish is accepted
	if !strings.HasPrefix(answers[1], "Skipped sub-issue ABC-13 ") || !strings.Contains(answers[1], "stays open") ||
		!strings.Contains(answers[1], "names no status") {
		t.Errorf("skip_subissue = %q, want it accepted saying ABC-13 stays open as no status is named", answers[1])
	}
	if moves := abc13Moves(api); len(moves) != 0 {
		t.Errorf("moves of ABC-13 = %v, want none", moves)
	}
	if want := "ABC-13 is already skipped; nothing more to do."; answers[2] != want {
		t.Errorf("second skip_subissue = %q, want %q", answers[2], want)
	}
	if answers[3] != "ABC-13 [skipped] Add the label" {
		t.Errorf("list_subissues = %q, want ABC-13 [skipped] Add the label", answers[3])
	}
	if strings.HasPrefix(answers[4], "refused: ") {
		t.Errorf("finish = %q, want it accepted", answers[4])
	}
	if entries := subissueEntries(t, f); len(entries) != 2 || entries[1].Action != "skipped" || !entries[1].LeftOpen {
		t.Errorf("subissue entries = %+v, want created then skipped left open", entries)
	}
}

func TestSkipSubissue_CountsASkippedJiraSubTaskAsSkippedThoughAPersonReopenedItInJira(t *testing.T) {
	t.Parallel()

	// Given a plan station on Jira's ABC-12 whose project names Won't Do for skipped parts, where a failed run created
	// sub-task ABC-13 and skipped it, moving it to Won't Do, and a person then moved it back to In Progress
	api := &jiratest.API{}
	f := jiraSkipFixture(t, api, doneWontDo)
	dir := t.TempDir()
	fakeClaudeScript(t, f.engine, "tool create_subissue '"+subissueArgs("Add the label")+"' '"+
		filepath.Join(dir, "create")+"'\ntool skip_subissue '"+skipArgs(13, "covered by ABC-14")+"' '"+
		filepath.Join(dir, "skip")+"'\nexit 1")
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if skip := readToolAnswer(t, filepath.Join(dir, "skip")); skip.IsError {
		t.Fatalf("skip_subissue = %+v, want it accepted", skip)
	}
	if err := api.Transition(t.Context(), "ABC-13", "21"); err != nil {
		t.Fatal(err)
	}

	// When G-1 is retried and its agent lists the sub-issues and finishes
	if err := f.engine.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	answers := answerTexts(toolsRun(t, f,
		toolCall{"list_subissues", "{}"},
		toolCall{"finish", fakeclaude.OKFinishArgs},
	))

	// Then ABC-13 is listed as skipped and finish is accepted
	if answers[0] != "ABC-13 [skipped] Add the label" {
		t.Errorf("list_subissues = %q, want ABC-13 [skipped] Add the label", answers[0])
	}
	if strings.HasPrefix(answers[1], "refused: ") {
		t.Errorf("finish = %q, want it accepted", answers[1])
	}
}

func TestSkipSubissue_LeavesAJiraSubTaskWhereItIsWhenItsWorkflowOffersNoMoveToTheDroppedStatus(t *testing.T) {
	t.Parallel()

	// Given a plan station on Jira's ABC-12 that may skip, whose project names Won't Do for skipped parts and whose
	// workflow offers only In Progress
	api := &jiratest.API{}
	f := jiraSkipFixture(t, api, doneWontDo)
	api.SetWorkflow(subTaskWorkflow()[:1])

	// When the agent creates sub-task ABC-13, skips it and lists the sub-issues
	answers := answerTexts(toolsRun(t, f,
		toolCall{"create_subissue", subissueArgs("Add the label")},
		toolCall{"skip_subissue", skipArgs(13, "covered by ABC-14")},
		toolCall{"list_subissues", "{}"},
	))

	// Then ABC-13 got the comment and no move, not even to In Progress, the skip is accepted saying it stays open with no
	// move to Won't Do, and it is listed as skipped
	if len(api.CommentsOn("ABC-13")) != 1 {
		t.Errorf("comments on ABC-13 = %+v, want one", api.CommentsOn("ABC-13"))
	}
	if moves := abc13Moves(api); len(moves) != 0 {
		t.Errorf("moves of ABC-13 = %v, want none", moves)
	}
	if !strings.HasPrefix(answers[1], "Skipped sub-issue ABC-13 ") || !strings.Contains(answers[1], "stays open") ||
		!strings.Contains(answers[1], "Won't Do") {
		t.Errorf("skip_subissue = %q, want it accepted saying ABC-13 stays open with no move to Won't Do", answers[1])
	}
	if answers[2] != "ABC-13 [skipped] Add the label" {
		t.Errorf("list_subissues = %q, want ABC-13 [skipped] Add the label", answers[2])
	}
}

func TestRunOnce_ClosesAnOpenJiraSubTaskOfAMergedWorkItemOnlyToTheStatusItsProjectNames(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		statuses map[string]jira.SubTaskStatuses
		want     []string
	}{
		{"done named", doneWontDo, []string{"ABC-13 31"}},
		{"no sub-task statuses", nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given G-1 from ABC-12 whose PR #5 is merged, with its sub-task ABC-13 to do, and tt.statuses
			api := &jiratest.API{}
			f := mirroredPRFixture(t, api, &onePullGitHub{pull: ghPull(5, "closed", true)}, station("a", to(factory.End)))
			api.Put("ABC-13", "alice")
			api.MakeSubTaskOf("ABC-13", "ABC-12")
			api.SetWorkflow(subTaskWorkflow())
			f.engine.Tickets = jira.NewTracker(api, jiraSite).WithStatuses(abcStatuses).WithSubTaskStatuses(tt.statuses)
			scriptedClaude(t, f.engine, "finish_ok")

			// When G-1 ends
			if err := f.engine.RunOnce(t.Context()); err != nil {
				t.Fatalf("RunOnce: %v", err)
			}

			// Then ABC-13 got tt.want's moves
			if diff := cmp.Diff(tt.want, abc13Moves(api), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("moves of ABC-13 (-want +got):\n%s", diff)
			}
		})
	}
}
