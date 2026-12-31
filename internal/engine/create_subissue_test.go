package engine_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/sqlite"
	"github.com/schematicx/schematicx/internal/ticket/trackertest"
)

func planFixture(t *testing.T, gh *subIssuesGitHub) fixture {
	t.Helper()
	f := newFixture(t, "")
	f.engine.Definition.Current().Factories[0].Stations[0].Tools = []factory.Tool{{Name: "create_subissue"}}
	server := httptest.NewServer(gh)
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t")}
	f.engine.Tickets = newSubTaskTracker(client)
	return f
}

// subissueArgs is create_subissue's arguments for a task titled title with one line each of why, do and done_when.
func subissueArgs(title string, blockedBy ...int) string {
	args := map[string]any{
		"title": title, "why": "The plan needs it.", "do": []string{"Write it", "Test it"},
		"done_when": []string{"It works"},
	}
	if blockedBy != nil {
		args["blocked_by"] = blockedBy
	}
	raw, _ := json.Marshal(args)
	return string(raw)
}

// createSubissueRun runs G-1 at f's station with a claude that calls create_subissue once per args, then finish, and
// answers each create_subissue answer in order.
func createSubissueRun(t *testing.T, f fixture, args ...string) []toolAnswer {
	t.Helper()
	dir := t.TempDir()
	var script []string
	for i, a := range args {
		script = append(script, "tool create_subissue '"+a+"' '"+filepath.Join(dir, strconv.Itoa(i))+"'")
	}
	fakeClaude(t, f.engine, strings.Join(script, "\n"))
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	answers := make([]toolAnswer, 0, len(args))
	for i := range args {
		answers = append(answers, readToolAnswer(t, filepath.Join(dir, strconv.Itoa(i))))
	}
	return answers
}

func TestCreateSubissue_FilesEachTaskAsASubIssueWithItsBlockersAndSections(t *testing.T) {
	t.Parallel()

	// Given a plan station on issue #7, which has no sub-issue yet
	gh := newSubIssuesGitHub()
	f := planFixture(t, gh)

	// When the agent creates three sub-issues, the third blocked by the first (#20)
	answers := createSubissueRun(t, f, subissueArgs("Add the label"), subissueArgs("Style the button"),
		subissueArgs("Test the button", 20))

	// Then GitHub gets three issues, one blocked_by on #22 with #20's id and three sub-issue links to #7, in order
	var got []string
	for _, p := range gh.posts() {
		got = append(got, p.Path)
	}
	want := []string{
		"/repos/acme/widgets/issues", "/repos/acme/widgets/issues/7/sub_issues",
		"/repos/acme/widgets/issues", "/repos/acme/widgets/issues/7/sub_issues",
		"/repos/acme/widgets/issues", "/repos/acme/widgets/issues/22/dependencies/blocked_by",
		"/repos/acme/widgets/issues/7/sub_issues",
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("POSTs (-want +got):\n%s", diff)
	}
	posts := gh.posts()
	if posts[5].Body != `{"issue_id":1020}` {
		t.Errorf("blocked_by body = %s, want the first sub-issue's id 1020", posts[5].Body)
	}
	for _, i := range []int{0, 2, 4} {
		var issue struct{ Body string }
		_ = json.Unmarshal([]byte(posts[i].Body), &issue)
		wantBody := "## Why\n\nThe plan needs it.\n\n## Do\n\n- Write it\n- Test it\n\n## Done when\n\n- It works\n"
		if !strings.HasPrefix(issue.Body, wantBody+"\n<!-- schematicx kind=subtask ref=acme/widgets#7/") {
			t.Errorf("issue body = %q, want %q and the attempt's marker", issue.Body, wantBody)
		}
	}
	if answers[2].IsError || answers[2].Content[0].Text != "Created sub-issue #22: Test the button" {
		t.Errorf("third answer = %+v, want Created sub-issue #22: Test the button", answers[2])
	}
}

func TestCreateSubissue_AddsANotIncludedSectionWhenGiven(t *testing.T) {
	t.Parallel()

	// Given a plan station on issue #7
	gh := newSubIssuesGitHub()
	f := planFixture(t, gh)

	// When the agent creates a sub-issue with not_included
	createSubissueRun(t, f, `{"title":"Add the label","why":"Why.","do":["Do"],"done_when":["Done"],`+
		`"not_included":["The icon"]}`)

	// Then the issue's body ends with a Not included section
	var issue struct{ Body string }
	_ = json.Unmarshal([]byte(gh.posts()[0].Body), &issue)
	if !strings.Contains(issue.Body, "\n## Done when\n\n- Done\n\n## Not included\n\n- The icon\n\n<!-- ") {
		t.Errorf("issue body = %q, want it to end with the Not included section", issue.Body)
	}
}

func TestCreateSubissue_LinksOneIssueWhenGitHubsAnswerToItsCreationWasLost(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		// hidden is how many lists of issues do not show the created one yet; one call makes one.
		hidden int
		// calls is how often the agent files the task.
		calls int
	}{
		"found by the first call":  {hidden: 0, calls: 1},
		"found by the second call": {hidden: 1, calls: 2},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			// Given a run on issue #7 that may only use create_subissue, reaching GitHub through the gateway, and a GitHub
			// that creates the issue, breaks off its answer and lists it after the case's lists
			gh := newSubIssuesGitHub()
			gh.losesCreate, gh.hidden = true, tt.hidden
			f := planFixture(t, gh)
			throughGateway(t, f, gh)

			// When the agent files the task the case's number of times
			answers := createSubissueRun(t, f, slices.Repeat([]string{subissueArgs("Add the label")}, tt.calls)...)

			// Then the last call answers #20 as created, and GitHub got one issue and its one link to #7
			if last := answers[tt.calls-1]; last.IsError || last.Content[0].Text != "Created sub-issue #20: Add the label" {
				t.Errorf("last answer = %+v, want Created sub-issue #20: Add the label", last)
			}
			var got []string
			for _, p := range gh.posts() {
				if p.Path != "/graphql" {
					got = append(got, p.Path)
				}
			}
			want := []string{"/repos/acme/widgets/issues", "/repos/acme/widgets/issues/7/sub_issues"}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("POSTs (-want +got):\n%s", diff)
			}
		})
	}
}

func TestCreateSubissue_LinksTheLostIssueWhenAHundredPullRequestsWereOpenedBeforeTheNextCall(t *testing.T) {
	t.Parallel()

	// Given a run on issue #7 whose new issue #20 lost its answer, was not listed to the first call, and is on the second
	// page of the repo's newest issues since
	gh := newSubIssuesGitHub()
	gh.losesCreate, gh.hidden, gh.newerPulls = true, 2, 100
	f := planFixture(t, gh)
	throughGateway(t, f, gh)

	// When the agent files the task twice
	answers := createSubissueRun(t, f, subissueArgs("Add the label"), subissueArgs("Add the label"))

	// Then the second answer is #20, and GitHub got one issue and its one link to #7
	if !answers[0].IsError {
		t.Errorf("first answer = %+v, want an error", answers[0])
	}
	if a := answers[1]; a.IsError || a.Content[0].Text != "Created sub-issue #20: Add the label" {
		t.Errorf("second answer = %+v, want Created sub-issue #20: Add the label", a)
	}
	var got []string
	for _, p := range gh.posts() {
		if p.Path != "/graphql" {
			got = append(got, p.Path)
		}
	}
	want := []string{"/repos/acme/widgets/issues", "/repos/acme/widgets/issues/7/sub_issues"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("POSTs (-want +got):\n%s", diff)
	}
}

func TestCreateSubissue_FilesALostTaskThatNeverReachedGitHubWithoutReadingOlderIssues(t *testing.T) {
	t.Parallel()

	// Given a run on issue #7, the repo's newest, whose first creation never reaches GitHub, and a GitHub that fails to
	// list the issues older than #7
	gh := newSubIssuesGitHub()
	gh.dropsCreate, gh.failsOlder = true, true
	f := planFixture(t, gh)
	throughGateway(t, f, gh)

	// When the agent files the task twice
	answers := createSubissueRun(t, f, subissueArgs("Add the label"), subissueArgs("Add the label"))

	// Then the first answer says the issue may exist, and the second that #20 was created
	if a := answers[0]; !a.IsError || !strings.Contains(a.Content[0].Text, "it may exist") {
		t.Errorf("first answer = %+v, want an error saying the issue may exist", a)
	}
	if a := answers[1]; a.IsError || a.Content[0].Text != "Created sub-issue #20: Add the label" {
		t.Errorf("second answer = %+v, want Created sub-issue #20: Add the label", a)
	}
}

func TestCreateSubissue_FilesOneIssueForOverlappingCallsWithTheSameTitle(t *testing.T) {
	t.Parallel()

	// Given a run on issue #7 that may use create_subissue
	gh := newSubIssuesGitHub()
	f := planFixture(t, gh)
	tools, _ := commentPRTools(t, f)

	// When the agent files the same task in eight calls at once
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			answer, err := tools.Call(t.Context(), "create_subissue", json.RawMessage(subissueArgs("Add the label")))
			if err != nil || answer.IsError {
				t.Errorf("answer = %+v, %v; want a non-error", answer, err)
			}
		})
	}
	wg.Wait()

	// Then GitHub got one issue
	created := 0
	for _, p := range gh.posts() {
		if p.Path == "/repos/acme/widgets/issues" {
			created++
		}
	}
	if created != 1 {
		t.Errorf("issues created = %d, want 1", created)
	}
}

func TestCreateSubissue_SaysTheLostIssueMayStillAppearWhenGitHubRefusesTheNextOne(t *testing.T) {
	t.Parallel()

	// Given a run whose issue lost its answer and is never listed, and a GitHub that refuses the next creation
	gh := newSubIssuesGitHub()
	gh.losesCreate, gh.refusesNextCreate, gh.hidden = true, true, 100
	f := planFixture(t, gh)
	throughGateway(t, f, gh)

	// When the agent files the task twice
	answers := createSubissueRun(t, f, subissueArgs("Add the label"), subissueArgs("Add the label"))

	// Then the second error says that the issue of the first call may still appear
	if a := answers[1]; !a.IsError || !strings.Contains(a.Content[0].Text, "may still appear") {
		t.Errorf("second answer = %+v, want an error saying the first issue may still appear", a)
	}
}

func TestCreateSubissue_SaysHowAPersonCanSettleALostIssueThatCannotBeLookedFor(t *testing.T) {
	t.Parallel()

	// Given a run whose new issue lost its answer and is never listed
	gh := newSubIssuesGitHub()
	gh.losesCreate, gh.hidden = true, 100
	f := planFixture(t, gh)
	throughGateway(t, f, gh)

	// When the agent files the task
	answer := createSubissueRun(t, f, subissueArgs("Add the label"))[0]

	// Then the error says that a sub-issue of #7 with this title, linked by a person, settles it
	want := "a person can link that issue to #7, or add a sub-issue with this title there"
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, want) {
		t.Errorf("answer = %+v, want an error containing %q", answer, want)
	}
}

func TestCreateSubissue_AnswersTheSubIssueAPersonLinkedForATaskWhoseLostIssueIsNeverListed(t *testing.T) {
	t.Parallel()

	// Given a run whose new issue #20 lost its answer and is never listed, and a person who links it to #7
	gh := newSubIssuesGitHub()
	gh.losesCreate, gh.hidden, gh.linksCreated = true, 100, true
	f := planFixture(t, gh)
	throughGateway(t, f, gh)

	// When the agent files the task twice
	answers := createSubissueRun(t, f, subissueArgs("Add the label"), subissueArgs("Add the label"))

	// Then the first answer is an error, and the second names #20 as an existing sub-issue
	if !answers[0].IsError {
		t.Errorf("first answer = %+v, want an error", answers[0])
	}
	if a := answers[1]; a.IsError || !strings.HasPrefix(a.Content[0].Text, "#20 Add the label already exists") {
		t.Errorf("second answer = %+v, want #20 Add the label already exists", a)
	}
}

func TestCreateSubissue_FilesNothingWhenTheIssueWhoseAnswerWasLostWasClosedBeforeTheNextCall(t *testing.T) {
	t.Parallel()

	// Given a run on issue #7, which has a sub-issue, whose new issue lost its answer, was not listed to the first call
	// and is closed since
	gh := newSubIssuesGitHub("Existing task")
	gh.losesCreate, gh.closesCreated, gh.hidden = true, true, 1
	f := planFixture(t, gh)
	throughGateway(t, f, gh)

	// When the agent files the task twice
	answers := createSubissueRun(t, f, subissueArgs("Add the label"), subissueArgs("Add the label"))

	// Then the second answer names #20 as closed, and GitHub got one issue and no link
	wantText := "#20 Add the label, created earlier for this task, is closed; it is not filed again. " +
		"Filing the task again creates a new issue."
	if answers[1].IsError || answers[1].Content[0].Text != wantText {
		t.Errorf("second answer = %+v, want %q", answers[1], wantText)
	}
	var got []string
	for _, p := range gh.posts() {
		if p.Path != "/graphql" {
			got = append(got, p.Path)
		}
	}
	if diff := cmp.Diff([]string{"/repos/acme/widgets/issues"}, got); diff != "" {
		t.Errorf("POSTs (-want +got):\n%s", diff)
	}
}

// throughGateway has f's runs reach gh's issues through f's gateway in the run's name, as the binary wires them.
func throughGateway(t *testing.T, f fixture, gh *subIssuesGitHub) {
	t.Helper()
	server := httptest.NewServer(gh)
	t.Cleanup(server.Close)
	f.gateway.setGitHub(server.URL)
	client := f.gateway.engineClient()
	f.engine.ForRun = func(runID int64, regrant func(context.Context) error) engine.RunClients {
		run := client.ForRun(runID).WithRegrant(regrant)
		tracker := github.IssueTracker{Client: run, LookDelay: time.Minute, Login: client.CurrentLogin}
		return engine.RunClients{Pulls: run, Tickets: tracker, Issues: tracker}
	}
}

func TestCreateSubissue_AnswersAnExistingSubIssueWithTheSameTitleWithoutCreatingOne(t *testing.T) {
	t.Parallel()

	// Given issue #7 with sub-issue #8 Add the label
	gh := newSubIssuesGitHub("Add the label")
	f := planFixture(t, gh)

	// When the agent creates a sub-issue titled "  Add the label "
	answers := createSubissueRun(t, f, subissueArgs("  Add the label "))

	// Then the answer names #8 as existing and GitHub got no POST
	if text := answers[0].Content[0].Text; answers[0].IsError || !strings.HasPrefix(text, "#8 Add the label already exists") {
		t.Errorf("answer = %+v, want #8 Add the label already exists", answers[0])
	}
	if posts := gh.posts(); len(posts) != 0 {
		t.Errorf("POSTs = %v, want none", posts)
	}
}

func TestCreateSubissue_FilesA13thTask(t *testing.T) {
	t.Parallel()

	// Given issue #7 with 12 sub-issues
	var titles []string
	for i := range 12 {
		titles = append(titles, fmt.Sprint("Task ", i))
	}
	gh := newSubIssuesGitHub(titles...)
	f := planFixture(t, gh)

	// When the agent creates "One more"
	answers := createSubissueRun(t, f, subissueArgs("One more"))

	// Then it is created as #20 and linked to #7 by its id, as any other task is
	if answers[0].IsError || !strings.Contains(answers[0].Content[0].Text, "Created sub-issue #20") {
		t.Errorf("answer = %+v, want Created sub-issue #20", answers[0])
	}
	var got []string
	for _, p := range gh.posts() {
		got = append(got, p.Path)
	}
	want := []string{"/repos/acme/widgets/issues", "/repos/acme/widgets/issues/7/sub_issues"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("POSTs (-want +got):\n%s", diff)
	}
	var link struct {
		SubIssueID int64 `json:"sub_issue_id"`
	}
	if err := json.Unmarshal([]byte(gh.posts()[1].Body), &link); err != nil || link.SubIssueID != 1020 {
		t.Errorf("sub_issues body = %s, want sub_issue_id 1020", gh.posts()[1].Body)
	}
}

func TestCreateSubissue_SaysGitHubRefusedTheLinkAndNamesTheCreatedIssue(t *testing.T) {
	t.Parallel()

	// Given issue #7 with one sub-issue, and GitHub refusing more with a multiline 422 "Sub-issue limit reached"
	gh := newSubIssuesGitHub("Existing task")
	gh.refuseLink = &githubRefusal{status: http.StatusUnprocessableEntity, message: "Sub-issue limit reached"}
	f := planFixture(t, gh)

	// When the agent creates a task
	answer := createSubissueRun(t, f, subissueArgs("Add the label"))[0]

	// Then the answer is an error naming the created #20, the parent #7 and GitHub's message, and allows one retry
	text := answer.Content[0].Text
	if !answer.IsError || !strings.Contains(text, "created #20") || !strings.Contains(text, "#7") ||
		!strings.Contains(text, "Sub-issue limit reached") || !strings.Contains(text, "File the task again once.") ||
		!strings.Contains(text, "If that fails too, stop the run") {
		t.Errorf("answer = %+v, want an error naming #20, #7 and Sub-issue limit reached, allowing one retry", answer)
	}
}

func TestCreateSubissue_LinksTheIssueCreatedEarlierWhenATaskIsFiledAgainAfterItsLinkFailed(t *testing.T) {
	t.Parallel()

	// Given issue #7, and GitHub refusing the first sub-issue link only
	gh := newSubIssuesGitHub()
	gh.refuseLink = &githubRefusal{status: http.StatusUnprocessableEntity, message: "Try again"}
	gh.refuseLinks = 1
	f := planFixture(t, gh)

	// When the agent files the task, whose link fails, and then files it again
	answers := createSubissueRun(t, f, subissueArgs("Add the label"), subissueArgs("Add the label"))

	// Then GitHub created one issue, #20, linked it to #7 on the second call, and the task is answered as created
	var got []string
	for _, p := range gh.posts() {
		if p.Path == "/repos/acme/widgets/issues" {
			got = append(got, p.Path)
		} else {
			got = append(got, p.Path+" "+p.Body)
		}
	}
	want := []string{
		"/repos/acme/widgets/issues",
		`/repos/acme/widgets/issues/7/sub_issues {"sub_issue_id":1020}`,
		`/repos/acme/widgets/issues/7/sub_issues {"sub_issue_id":1020}`,
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("POSTs (-want +got):\n%s", diff)
	}
	if answers[1].IsError || answers[1].Content[0].Text != "Created sub-issue #20: Add the label" {
		t.Errorf("second answer = %+v, want Created sub-issue #20: Add the label", answers[1])
	}
}

func TestCreateSubissue_FilesNothingWhenTheIssueCreatedEarlierWasClosedBeforeTheTaskIsFiledAgain(t *testing.T) {
	t.Parallel()

	// Given issue #7, GitHub refusing the first sub-issue link only, and a person closing the issue it refused
	gh := newSubIssuesGitHub()
	gh.refuseLink = &githubRefusal{status: http.StatusUnprocessableEntity, message: "Try again"}
	gh.refuseLinks = 1
	gh.closeRefused = true
	f := planFixture(t, gh)

	// When the agent files the task, whose link fails, and then files it again
	answers := createSubissueRun(t, f, subissueArgs("Add the label"), subissueArgs("Add the label"))

	// Then GitHub created only #20 and was asked to link it once, and the task is answered as closed, not filed again
	var got []string
	for _, p := range gh.posts() {
		if p.Path == "/repos/acme/widgets/issues" {
			got = append(got, p.Path)
		} else {
			got = append(got, p.Path+" "+p.Body)
		}
	}
	want := []string{
		"/repos/acme/widgets/issues",
		`/repos/acme/widgets/issues/7/sub_issues {"sub_issue_id":1020}`,
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("POSTs (-want +got):\n%s", diff)
	}
	wantText := "#20 Add the label, created earlier for this task, is closed; it is not filed again."
	if answers[1].IsError || answers[1].Content[0].Text != wantText {
		t.Errorf("second answer = %+v, want %q", answers[1], wantText)
	}
}

func TestCreateSubissue_RecordsAsPlannedAnIssueGitHubLinkedThoughItAnsweredTheLinkWithAnError(t *testing.T) {
	t.Parallel()

	// Given issue #7, and GitHub answering the first sub-issue link with an error though it made the link
	gh := newSubIssuesGitHub()
	gh.refuseLink = &githubRefusal{status: http.StatusBadGateway, message: "Bad gateway"}
	gh.refuseLinks = 1
	gh.linkRefused = true
	f := planFixture(t, gh)

	// When the agent files the task, whose link answers the error, and then files it again
	createSubissueRun(t, f, subissueArgs("Add the label"), subissueArgs("Add the label"))

	// Then the latest subissue entry of #20 records it as planned, so the work item's page shows it
	action := ""
	for _, e := range detail(t, f.store).Entries {
		var data factory.SubissueData
		if e.Kind == factory.KindSubissue && json.Unmarshal(e.Data, &data) == nil && data.Number == 20 {
			action = data.Action
		}
	}
	if action != factory.SubissuePlanned {
		t.Errorf("latest action of #20 = %q, want %q", action, factory.SubissuePlanned)
	}
}

func TestCreateSubissue_RecordsAsPlannedTheIssueGitHubLinkedWhenAnotherChildOfTheSameTitleIsListedFirst(t *testing.T) {
	t.Parallel()

	// Given issue #7, GitHub answering the first sub-issue link with an error though it made the link, and another
	// child #9 of the same title listed before it from then on
	gh := newSubIssuesGitHub()
	gh.refuseLink = &githubRefusal{status: http.StatusBadGateway, message: "Bad gateway"}
	gh.refuseLinks = 1
	gh.linkRefused = true
	gh.listedFirst = map[string]any{"number": 9, "id": 1009, "title": "Add the label", "state": "open"}
	f := planFixture(t, gh)

	// When the agent files the task, whose link answers the error, and then files it again
	answers := createSubissueRun(t, f, subissueArgs("Add the label"), subissueArgs("Add the label"))

	// Then the latest subissue entry of #20 records it as planned, and the answer names #20 as existing
	action := ""
	for _, e := range detail(t, f.store).Entries {
		var data factory.SubissueData
		if e.Kind == factory.KindSubissue && json.Unmarshal(e.Data, &data) == nil && data.Number == 20 {
			action = data.Action
		}
	}
	if action != factory.SubissuePlanned {
		t.Errorf("latest action of #20 = %q, want %q", action, factory.SubissuePlanned)
	}
	if text := answers[1].Content[0].Text; answers[1].IsError || !strings.HasPrefix(text, "#20 Add the label already exists") {
		t.Errorf("second answer = %+v, want #20 Add the label already exists", answers[1])
	}
}

func TestCreateSubissue_LinksTheIssueCreatedInAnEarlierRunWhenARetryFilesTheTaskAgain(t *testing.T) {
	t.Parallel()

	// Given issue #7, GitHub refusing the first sub-issue link only, and a run that filed the task and then failed
	gh := newSubIssuesGitHub()
	gh.refuseLink = &githubRefusal{status: http.StatusUnprocessableEntity, message: "Try again"}
	gh.refuseLinks = 1
	f := planFixture(t, gh)
	dir := t.TempDir()
	filed := filepath.Join(dir, "filed")
	fakeClaudeStream(t, f.engine, "success.jsonl", "[ -e '"+filed+"' ] || tool create_subissue '"+
		subissueArgs("Add the label")+"' '"+filepath.Join(dir, "first")+"'\ntouch '"+filed+"'")
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if r := detail(t, f.store).Run; r == nil || r.Status != factory.RunFailed {
		t.Fatalf("run = %+v, want failed", r)
	}

	// When the person retries the work item and the new run files the task again
	fakeClaude(t, f.engine, "tool create_subissue '"+subissueArgs("Add the label")+"' '"+filepath.Join(dir, "again")+"'")
	if err := f.engine.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then GitHub created one issue, #20, linked it to #7 in the retry, and the task is answered as created
	var got []string
	for _, p := range gh.posts() {
		if p.Path == "/repos/acme/widgets/issues" {
			got = append(got, p.Path)
		} else {
			got = append(got, p.Path+" "+p.Body)
		}
	}
	want := []string{
		"/repos/acme/widgets/issues",
		`/repos/acme/widgets/issues/7/sub_issues {"sub_issue_id":1020}`,
		`/repos/acme/widgets/issues/7/sub_issues {"sub_issue_id":1020}`,
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("POSTs (-want +got):\n%s", diff)
	}
	if again := readToolAnswer(t, filepath.Join(dir, "again")); again.IsError ||
		again.Content[0].Text != "Created sub-issue #20: Add the label" {
		t.Errorf("retry's answer = %+v, want Created sub-issue #20: Add the label", again)
	}
}

func TestCreateSubissue_MarksTheBlockersOfTheIssueItLinksWhenATaskIsFiledAgainAfterBothFailed(t *testing.T) {
	t.Parallel()

	// Given issue #7 with sub-issue #8, and GitHub refusing the first blocked_by mark and the first sub-issue link
	gh := newSubIssuesGitHub("Existing task")
	gh.refuseBlocks = 1
	gh.refuseLink = &githubRefusal{status: http.StatusUnprocessableEntity, message: "Try again"}
	gh.refuseLinks = 1
	f := planFixture(t, gh)

	// When the agent files the task blocked by #8, which fails, and then files it again
	answers := createSubissueRun(t, f, subissueArgs("Add the label", 8), subissueArgs("Add the label", 8))

	// Then the second filing answers #20 as created, and starting #20 is refused as blocked by #8
	if answers[1].IsError || answers[1].Content[0].Text != "Created sub-issue #20: Add the label" {
		t.Errorf("second answer = %+v, want Created sub-issue #20: Add the label", answers[1])
	}
	started := startSubissueRun(t, startFixture(t, gh), 20)[0]
	want := "#20 is blocked by #8: start it once each is merged or skipped."
	if !started.IsError || !strings.Contains(started.Content[0].Text, want) {
		t.Errorf("start_subissue answer = %+v, want an error holding %q", started, want)
	}
}

func TestCreateSubissue_RefusesMalformedInputWithItsOwnMessage(t *testing.T) {
	t.Parallel()

	const doRefusal = "do must list at least one step of the task, each a string."
	long := strings.Repeat("x", 20001)
	tests := []struct {
		name, args, want string
	}{
		{"title of 257 characters", subissueArgs(strings.Repeat("t", 257)), "title is one line of 1 to 256 characters."},
		{"title with a newline", subissueArgs("Add\nthe label"), "title is one line of 1 to 256 characters."},
		{
			"empty why", `{"title":"T","why":" ","do":["d"],"done_when":["w"]}`,
			"why must say in a sentence or two why the task is needed.",
		},
		{"empty do", `{"title":"T","why":"y","do":[],"done_when":["w"]}`, doRefusal},
		{"do with an item that is not a string", `{"title":"T","why":"y","do":["step",42],"done_when":["w"]}`, doRefusal},
		{"do with a null item", `{"title":"T","why":"y","do":["step",null],"done_when":["w"]}`, doRefusal},
		{
			"done_when with a null item", `{"title":"T","why":"y","do":["d"],"done_when":["w",null]}`,
			"done_when must list at least one check that tells the task is done, each a string.",
		},
		{
			"not_included with a null item", `{"title":"T","why":"y","do":["d"],"done_when":["w"],"not_included":[null]}`,
			"not_included lists strings, one per thing left out.",
		},
		{
			"empty done_when", `{"title":"T","why":"y","do":["d"],"done_when":[""]}`,
			"done_when must list at least one check that tells the task is done, each a string.",
		},
		{
			"over 20,000 characters", `{"title":"T","why":"` + long + `","do":["d"],"done_when":["w"]}`,
			"The sub-issue's text is over 20,000 characters; shorten it.",
		},
		{"repeated blocker", subissueArgs("T", 8, 8), "blocked_by lists sub-issue numbers, each once."},
		{"blocker that is not a sub-issue", subissueArgs("T", 99), "blocked_by #99 is not a sub-issue of #7."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given issue #7 with sub-issue #8
			gh := newSubIssuesGitHub("Existing")
			f := planFixture(t, gh)

			// When the agent calls create_subissue with the malformed input
			answers := createSubissueRun(t, f, tt.args)

			// Then it is refused with its own message and nothing is created
			if !answers[0].IsError || answers[0].Content[0].Text != tt.want {
				t.Errorf("answer = %+v, want the refusal %q", answers[0], tt.want)
			}
			if posts := gh.posts(); len(posts) != 0 {
				t.Errorf("POSTs = %v, want none", posts)
			}
		})
	}
}

func TestCreateSubissue_AnswersThatAWorkItemWithoutAnIssueHasNone(t *testing.T) {
	t.Parallel()

	// Given a plan station and a work item without a ticket
	gh := newSubIssuesGitHub()
	f := planFixture(t, gh)
	db, err := sql.Open("sqlite", rawDSN(f.dbPath))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), `UPDATE work_items SET ticket_id = NULL`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	// When the agent calls create_subissue
	answers := createSubissueRun(t, f, subissueArgs("Add the label"))

	// Then it answers that the work item has no GitHub issue
	if !answers[0].IsError || answers[0].Content[0].Text != "This work item has no GitHub issue." {
		t.Errorf("answer = %+v, want This work item has no GitHub issue.", answers[0])
	}
}

// planFinishRun runs G-1 at a plan station with a claude that runs script, then calls finish, answering finish.
func planFinishRun(t *testing.T, f fixture, script string) toolAnswer {
	t.Helper()
	out := filepath.Join(t.TempDir(), "finish")
	fakeClaudeStream(t, f.engine, "success.jsonl", script+"\nfinish '"+`{"summary":"Planned.","short":"planned"}`+"' '"+out+"'")
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	return readToolAnswer(t, out)
}

func TestFinish_IsRefusedAtAPlanStationUntilTheIssueHasASubIssue(t *testing.T) {
	t.Parallel()

	// Given a plan station on issue #7, which has no sub-issue
	f := planFixture(t, newSubIssuesGitHub())

	// When the agent calls finish without creating one
	answer := planFinishRun(t, f, "")

	// Then finish is refused, telling the agent to call create_subissue
	want := "this station needs at least one sub-issue before finish: call create_subissue"
	if !answer.IsError || answer.Content[0].Text != want {
		t.Errorf("finish = %+v, want the refusal %q", answer, want)
	}
}

func TestFinish_IsAcceptedAtAPlanStationOnceASubIssueIsCreated(t *testing.T) {
	t.Parallel()

	// Given a plan station on issue #7, which has no sub-issue
	f := planFixture(t, newSubIssuesGitHub())

	// When the agent creates a sub-issue, then calls finish
	answer := planFinishRun(t, f, "tool create_subissue '"+subissueArgs("Add the label")+"' /dev/null")

	// Then finish is accepted and the run is done
	if answer.IsError {
		t.Errorf("finish = %+v, want it accepted", answer)
	}
	if r := detail(t, f.store).Run; r == nil || r.Status != factory.RunDone {
		t.Errorf("run = %+v, want done", r)
	}
}

func TestCreateSubissue_StoresAPlannedSubissueEntryForEachCreation(t *testing.T) {
	t.Parallel()

	// Given a plan station on issue #7
	f := planFixture(t, newSubIssuesGitHub())

	// When the agent creates two sub-issues
	createSubissueRun(t, f, subissueArgs("Add the label"), subissueArgs("Style the button"))

	// Then the run holds a planned subissue entry for each, with its number and title
	var got []factory.SubissueData
	for _, e := range detail(t, f.store).Entries {
		if e.Kind != factory.KindSubissue {
			continue
		}
		var data factory.SubissueData
		if err := json.Unmarshal(e.Data, &data); err != nil {
			t.Fatalf("entry data %s: %v", e.Data, err)
		}
		got = append(got, data)
	}
	at := now.UTC().Format("2006-01-02T15:04:05Z07:00")
	want := []factory.SubissueData{
		{Action: "planned", Number: 20, Title: "Add the label", At: at},
		{Action: "planned", Number: 21, Title: "Style the button", At: at},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("subissue entries (-want +got):\n%s", diff)
	}
}

func TestFinish_MovesThePlanOnWithoutASubIssueWhenTheTrackerCannotCreateSubTasks(t *testing.T) {
	t.Parallel()

	// Given a plan station whose work item's ticket acme/widgets#7 is in a tracker that cannot create sub-tasks
	f := newFixture(t, "")
	f.engine.Definition.Current().Factories[0].Stations[0].Tools = []factory.Tool{
		{Name: "create_subissue"}, {Name: "list_subissues"},
	}
	tracker := &trackertest.Memory{}
	if err := tracker.Put(factory.Ticket{Key: "acme/widgets#7", Title: "Label the button", State: factory.ToDo}, nil); err != nil {
		t.Fatal(err)
	}
	f.engine.Tickets = tracker
	dir := t.TempDir()

	// When the agent creates a sub-issue, lists the sub-issues, then calls finish
	finish := planFinishRun(t, f,
		"tool create_subissue '"+subissueArgs("Add the label")+"' '"+filepath.Join(dir, "create")+"'\n"+
			"tool list_subissues '{}' '"+filepath.Join(dir, "list")+"'")

	// Then create_subissue answers that sub-tasks cannot be made, list_subissues that there are none, and finish is
	// accepted with G-1's run done toward end
	created := readToolAnswer(t, filepath.Join(dir, "create"))
	want := "This work item's tracker cannot create sub-tasks; build the work without them."
	if !created.IsError || created.Content[0].Text != want {
		t.Errorf("create_subissue = %+v, want the error %q", created, want)
	}
	listed := readToolAnswer(t, filepath.Join(dir, "list"))
	if listed.IsError || listed.Content[0].Text != "This ticket has no sub-issues: build the work yourself." {
		t.Errorf("list_subissues = %+v, want the answer that there are no sub-issues", listed)
	}
	if finish.IsError {
		t.Errorf("finish = %+v, want it accepted", finish)
	}
	assertEndedDone(t, f)
}

func TestFinish_MovesThePlanOnAfterARestartAndAReplyWhenTheTrackerAnsweredBeforeTheAskThatItCannotCreateSubTasks(
	t *testing.T,
) {
	t.Parallel()

	// Given a plan station whose ticket acme/widgets#7 is in a tracker that cannot create sub-tasks, and an agent that
	// creates a sub-issue and asks the person, then calls finish once resumed with the reply
	f := newFixture(t, "")
	f.engine.Definition.Current().Factories[0].Stations[0].Tools = []factory.Tool{
		{Name: "create_subissue"}, {Name: "ask_person"},
	}
	tracker := &trackertest.Memory{}
	if err := tracker.Put(factory.Ticket{Key: "acme/widgets#7", Title: "Label the button", State: factory.ToDo}, nil); err != nil {
		t.Fatal(err)
	}
	f.engine.Tickets = tracker
	out := filepath.Join(t.TempDir(), "finish")
	askingClaude(t, f.engine, `if [ -n "$resume" ]; then
  finish '{"summary":"Planned.","short":"planned"}' '`+out+`'
else
  tool create_subissue '`+subissueArgs("Add the label")+`'
  tool ask_person '{"question":"Which colour?"}'
fi`)
	parkG1(t, f)

	// When the factory restarts, and the person replies and the new engine runs once
	s, err := sqlite.Open(t.Context(), f.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	restarted := &engine.Engine{
		Store: s, Definition: f.engine.Definition, Repos: f.engine.Repos, Tickets: tracker,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: f.engine.Now,
		Remote: f.engine.Remote,
	}
	serveMCP(t, s, restarted)
	restartJobs(t, f, restarted, config.DefaultMaxWorking)
	if err := restarted.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if err := restarted.Reply(t.Context(), "G", 1, "implement", 1, "Blue.", nil); err != nil {
		t.Fatalf("Reply: %v", err)
	}
	runOnce(t, restarted)

	// Then finish is accepted and G-1's run is done toward end
	if answer := readToolAnswer(t, out); answer.IsError {
		t.Errorf("finish = %+v, want it accepted", answer)
	}
	assertEndedDone(t, f)
}
