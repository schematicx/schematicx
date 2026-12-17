package run_test

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/run"
)

// subIssuesGitHub is a fake GitHub holding the sub-issues of acme/widgets#7. A POST to the issues creates the next
// number from 20 with id 1000 above it; a POST to #7's sub_issues adds the issue with that id. It records each request.
type subIssuesGitHub struct {
	mu       sync.Mutex
	subs     []map[string]any
	created  map[int64]map[string]any
	next     int
	requests []prRequest
	// link is the Link header of the sub-issues list, naming a next page when the issue has more than one page.
	link string
}

func newSubIssuesGitHub(existing ...string) *subIssuesGitHub {
	g := &subIssuesGitHub{created: map[int64]map[string]any{}, next: 20}
	for i, title := range existing {
		g.subs = append(g.subs, map[string]any{"number": 8 + i, "id": 1008 + i, "title": title, "state": "open"})
	}
	return g
}

func (g *subIssuesGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	g.mu.Lock()
	defer g.mu.Unlock()
	g.requests = append(g.requests, prRequest{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Body: string(body)})
	var in map[string]any
	_ = json.Unmarshal(body, &in)
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/widgets/issues/7/sub_issues":
		if g.link != "" {
			w.Header().Set("Link", g.link)
		}
		_ = json.NewEncoder(w).Encode(append([]map[string]any{}, g.subs...))
	case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/widgets/issues":
		issue := map[string]any{"number": g.next, "id": 1000 + g.next, "title": in["title"], "state": "open"}
		g.created[int64(1000+g.next)] = issue
		g.next++
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(issue)
	case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/widgets/issues/7/sub_issues":
		g.subs = append(g.subs, g.created[int64(in["sub_issue_id"].(float64))])
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{}`))
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/dependencies/blocked_by"):
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{}`))
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/comments"):
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":1}`))
	case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/repos/acme/widgets/issues/"):
		n, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/repos/acme/widgets/issues/"))
		for _, sub := range g.subs {
			if sub["number"] == n {
				sub["state"], sub["state_reason"] = in["state"], in["state_reason"]
			}
		}
		_, _ = w.Write([]byte(`{}`))
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/labels"):
		n, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/repos/acme/widgets/issues/"), "/labels"))
		labels, _ := in["labels"].([]any)
		for _, l := range labels {
			g.addLabel(n, fmt.Sprint(l))
		}
		_, _ = w.Write([]byte(`[]`))
	case r.Method == http.MethodDelete && strings.Contains(r.URL.Path, "/labels/"):
		w.WriteHeader(http.StatusNoContent)
	default:
		http.NotFound(w, r)
	}
}

// addLabel puts label on sub-issue n, which the sub-issues list then shows; a label on any other issue is not kept.
func (g *subIssuesGitHub) addLabel(n int, label string) {
	for _, sub := range g.subs {
		if sub["number"] != n {
			continue
		}
		labels, _ := sub["labels"].([]map[string]any)
		sub["labels"] = append(labels, map[string]any{"name": label})
	}
}

// labelsOf is the names of the labels sub-issue n carries, as the sub-issues list shows them.
func (g *subIssuesGitHub) labelsOf(n int) []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	var names []string
	for _, sub := range g.subs {
		if sub["number"] != n {
			continue
		}
		labels, _ := sub["labels"].([]map[string]any)
		for _, l := range labels {
			names = append(names, fmt.Sprint(l["name"]))
		}
	}
	return names
}

// writes are the requests that change GitHub: every one but a GET.
func (g *subIssuesGitHub) writes() []prRequest {
	g.mu.Lock()
	defer g.mu.Unlock()
	var writes []prRequest
	for _, r := range g.requests {
		if r.Method != http.MethodGet {
			writes = append(writes, r)
		}
	}
	return writes
}

func (g *subIssuesGitHub) posts() []prRequest {
	g.mu.Lock()
	defer g.mu.Unlock()
	var posts []prRequest
	for _, r := range g.requests {
		if r.Method == http.MethodPost {
			posts = append(posts, r)
		}
	}
	return posts
}

// planFixture is a fixture whose station plans: it lists create_subissue and no tool that writes code, reading gh.
func planFixture(t *testing.T, gh *subIssuesGitHub) fixture {
	t.Helper()
	f := newFixture(t, "")
	f.runner.Definition.Factories[0].Stations[0].Tools = []definition.Tool{{Name: "create_subissue"}}
	server := httptest.NewServer(gh)
	t.Cleanup(server.Close)
	f.runner.SubIssues = &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t")}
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
	fakeClaude(t, strings.Join(script, "\n"))
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	answers := make([]toolAnswer, 0, len(args))
	for i := range args {
		answers = append(answers, readToolAnswer(t, filepath.Join(dir, strconv.Itoa(i))))
	}
	return answers
}

func TestCreateSubissue_FilesEachTaskAsASubIssueWithItsBlockersAndSections(t *testing.T) {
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
		if issue.Body != wantBody {
			t.Errorf("issue body = %q, want %q", issue.Body, wantBody)
		}
	}
	if answers[2].IsError || answers[2].Content[0].Text != "Created sub-issue #22: Test the button" {
		t.Errorf("third answer = %+v, want Created sub-issue #22: Test the button", answers[2])
	}
}

func TestCreateSubissue_AddsANotIncludedSectionWhenGiven(t *testing.T) {
	// Given a plan station on issue #7
	gh := newSubIssuesGitHub()
	f := planFixture(t, gh)

	// When the agent creates a sub-issue with not_included
	createSubissueRun(t, f, `{"title":"Add the label","why":"Why.","do":["Do"],"done_when":["Done"],`+
		`"not_included":["The icon"]}`)

	// Then the issue's body ends with a Not included section
	var issue struct{ Body string }
	_ = json.Unmarshal([]byte(gh.posts()[0].Body), &issue)
	if !strings.HasSuffix(issue.Body, "\n## Done when\n\n- Done\n\n## Not included\n\n- The icon\n") {
		t.Errorf("issue body = %q, want it to end with the Not included section", issue.Body)
	}
}

func TestCreateSubissue_AnswersAnExistingSubIssueWithTheSameTitleWithoutCreatingOne(t *testing.T) {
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

func TestCreateSubissue_RefusesA13thTask(t *testing.T) {
	// Given issue #7 with 12 sub-issues
	var titles []string
	for i := range 12 {
		titles = append(titles, fmt.Sprint("Task ", i))
	}
	gh := newSubIssuesGitHub(titles...)
	f := planFixture(t, gh)

	// When the agent creates a 13th
	answers := createSubissueRun(t, f, subissueArgs("One more"))

	// Then it is refused as a full plan and nothing is created
	if !answers[0].IsError || !strings.HasPrefix(answers[0].Content[0].Text, "The plan already has 12 tasks") {
		t.Errorf("answer = %+v, want a refusal starting The plan already has 12 tasks", answers[0])
	}
	if posts := gh.posts(); len(posts) != 0 {
		t.Errorf("POSTs = %v, want none", posts)
	}
}

func TestCreateSubissue_RefusesMalformedInputWithItsOwnMessage(t *testing.T) {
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
		{"empty do", `{"title":"T","why":"y","do":[],"done_when":["w"]}`, "do must list at least one step of the task."},
		{
			"empty done_when", `{"title":"T","why":"y","do":["d"],"done_when":[""]}`,
			"done_when must list at least one check that tells the task is done.",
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
	// Given a plan station and a work item whose issue number is 0
	gh := newSubIssuesGitHub()
	f := planFixture(t, gh)
	db, err := sql.Open("sqlite", f.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), `UPDATE work_items SET issue_number = 0`); err != nil {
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
	fakeClaudeStream(t, "success.jsonl", script+"\nfinish '"+`{"summary":"Planned.","short":"planned"}`+"' '"+out+"'")
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	return readToolAnswer(t, out)
}

func TestFinish_IsRefusedAtAPlanStationUntilTheIssueHasASubIssue(t *testing.T) {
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
	// Given a plan station on issue #7, which has no sub-issue
	f := planFixture(t, newSubIssuesGitHub())

	// When the agent creates a sub-issue, then calls finish
	answer := planFinishRun(t, f, "tool create_subissue '"+subissueArgs("Add the label")+"' /dev/null")

	// Then finish is accepted and the run is done
	if answer.IsError {
		t.Errorf("finish = %+v, want it accepted", answer)
	}
	if r := detail(t, f.store).Run; r == nil || r.Status != run.Done {
		t.Errorf("run = %+v, want done", r)
	}
}

func TestCreateSubissue_StoresAPlannedSubissueEntryForEachCreation(t *testing.T) {
	// Given a plan station on issue #7
	f := planFixture(t, newSubIssuesGitHub())

	// When the agent creates two sub-issues
	createSubissueRun(t, f, subissueArgs("Add the label"), subissueArgs("Style the button"))

	// Then the run holds a planned subissue entry for each, with its number and title
	var got []run.SubissueData
	for _, e := range detail(t, f.store).Entries {
		if e.Kind != run.KindSubissue {
			continue
		}
		var data run.SubissueData
		if err := json.Unmarshal(e.Data, &data); err != nil {
			t.Fatalf("entry data %s: %v", e.Data, err)
		}
		got = append(got, data)
	}
	at := now.UTC().Format("2006-01-02T15:04:05Z07:00")
	want := []run.SubissueData{
		{Action: "planned", Number: 20, Title: "Add the label", At: at},
		{Action: "planned", Number: 21, Title: "Style the button", At: at},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("subissue entries (-want +got):\n%s", diff)
	}
}

// buildFixture is a fixture whose station builds: it lists Edit, Bash and list_subissues, reading gh.
func buildFixture(t *testing.T, gh *subIssuesGitHub, doneLabel string) fixture {
	t.Helper()
	f := newFixture(t, "")
	f.runner.Definition.Factories[0].SubissueDoneLabel = doneLabel
	f.runner.Definition.Factories[0].Stations[0].Tools = []definition.Tool{
		{Name: "Edit"}, {Name: "Bash"}, {Name: "list_subissues"},
	}
	server := httptest.NewServer(gh)
	t.Cleanup(server.Close)
	f.runner.SubIssues = &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t")}
	return f
}

// listSubissuesRun runs G-1 with a claude that runs script in its worktree, then calls list_subissues with args,
// answering list_subissues.
func listSubissuesRun(t *testing.T, f fixture, script, args string) toolAnswer {
	t.Helper()
	out := filepath.Join(t.TempDir(), "list")
	fakeClaude(t, script+"\ntool list_subissues '"+args+"' '"+out+"'")
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	return readToolAnswer(t, out)
}

// subtaskCommit is a script line committing to the worktree's branch with the trailer Subtask: #n.
func subtaskCommit(n int) string {
	return fmt.Sprintf("git -c user.name=t -c user.email=t commit -q --allow-empty -m 'Build it' -m 'Subtask: #%d'", n)
}

func labelled(sub map[string]any, labels ...string) map[string]any {
	var wire []map[string]any
	for _, l := range labels {
		wire = append(wire, map[string]any{"name": l})
	}
	sub["labels"] = wire
	return sub
}

func TestListSubissues_AnswersEachSubIssuesProgressInGitHubsOrder(t *testing.T) {
	// Given issue #7 with #8 labelled factory:subissue-done, #9 closed without it and #10 open
	gh := newSubIssuesGitHub("Add the label", "Style the button", "Test <the> button")
	labelled(gh.subs[0], "factory:subissue-done")
	gh.subs[1]["state"] = "closed"
	f := buildFixture(t, gh, "")

	// When the agent calls list_subissues
	answer := listSubissuesRun(t, f, "", "{}")

	// Then it answers one line per sub-issue: merged, skipped and todo, the title escaped
	want := "#8 [merged] Add the label\n#9 [skipped] Style the button\n#10 [todo] Test &lt;the&gt; button"
	if answer.IsError || answer.Content[0].Text != want {
		t.Errorf("answer = %+v, want %q", answer, want)
	}
}

func TestListSubissues_CountsASubtaskTrailerOnTheBranchAsMerged(t *testing.T) {
	// Given issue #7 with open sub-issues #8 and #9, none labelled
	gh := newSubIssuesGitHub("Add the label", "Style the button")
	f := buildFixture(t, gh, "")

	// When the branch gets a commit with Subtask: #9 and the agent calls list_subissues
	answer := listSubissuesRun(t, f, subtaskCommit(9), "{}")

	// Then #9 is merged and #8, which no commit names, is still todo
	want := "#8 [todo] Add the label\n#9 [merged] Style the button"
	if answer.IsError || answer.Content[0].Text != want {
		t.Errorf("answer = %+v, want %q", answer, want)
	}
}

func TestListSubissues_CountsTheFactorysOwnDoneLabelInsteadOfTheDefault(t *testing.T) {
	// Given a factory whose subissue_done_label is done-x, and #8 labelled done-x, #9 labelled factory:subissue-done
	gh := newSubIssuesGitHub("Add the label", "Style the button")
	labelled(gh.subs[0], "done-x")
	labelled(gh.subs[1], "factory:subissue-done")
	f := buildFixture(t, gh, "done-x")

	// When the agent calls list_subissues
	answer := listSubissuesRun(t, f, "", "{}")

	// Then only #8 is merged
	want := "#8 [merged] Add the label\n#9 [todo] Style the button"
	if answer.IsError || answer.Content[0].Text != want {
		t.Errorf("answer = %+v, want %q", answer, want)
	}
}

func TestListSubissues_TellsTheAgentToBuildItselfWhenThereAreNone(t *testing.T) {
	// Given issue #7 with no sub-issues
	f := buildFixture(t, newSubIssuesGitHub(), "")

	// When the agent calls list_subissues
	answer := listSubissuesRun(t, f, "", "{}")

	// Then it answers that the ticket has none
	want := "This ticket has no sub-issues: build the work yourself."
	if answer.IsError || answer.Content[0].Text != want {
		t.Errorf("answer = %+v, want %q", answer, want)
	}
}

func TestListSubissues_IsAnErrorWhenTheIssueHasMoreThanOnePageOfSubIssues(t *testing.T) {
	// Given issue #7 whose sub-issues go on to a next page
	gh := newSubIssuesGitHub("Add the label")
	gh.link = `<http://x/repos/acme/widgets/issues/7/sub_issues?page=2>; rel="next"`
	f := buildFixture(t, gh, "")

	// When the agent calls list_subissues
	answer := listSubissuesRun(t, f, "", "{}")

	// Then it is an error answer naming the limit
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "more than 100 sub-issues") {
		t.Errorf("answer = %+v, want an error naming more than 100 sub-issues", answer)
	}
}

func TestListSubissues_RefusesAnyArgument(t *testing.T) {
	// Given issue #7 with one sub-issue
	f := buildFixture(t, newSubIssuesGitHub("Add the label"), "")

	// When the agent calls list_subissues with a state
	answer := listSubissuesRun(t, f, "", `{"state":"open"}`)

	// Then it is refused
	if !answer.IsError || answer.Content[0].Text != "list_subissues takes no arguments." {
		t.Errorf("answer = %+v, want list_subissues takes no arguments.", answer)
	}
}

func TestListSubissues_AnswersThatAWorkItemWithoutAnIssueHasNone(t *testing.T) {
	// Given a work item whose issue number is 0
	f := buildFixture(t, newSubIssuesGitHub("Add the label"), "")
	db, err := sql.Open("sqlite", f.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), `UPDATE work_items SET issue_number = 0`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	// When the agent calls list_subissues
	answer := listSubissuesRun(t, f, "", "{}")

	// Then it answers that the work item has no GitHub issue
	if !answer.IsError || answer.Content[0].Text != "This work item has no GitHub issue." {
		t.Errorf("answer = %+v, want This work item has no GitHub issue.", answer)
	}
}

// startFixture is a fixture whose station builds through sub-issues: it lists list_subissues and start_subissue.
func startFixture(t *testing.T, gh *subIssuesGitHub) fixture {
	t.Helper()
	f := buildFixture(t, gh, "")
	f.runner.Definition.Factories[0].Stations[0].Tools = []definition.Tool{
		{Name: "Edit"}, {Name: "Bash"}, {Name: "list_subissues"}, {Name: "start_subissue"},
	}
	return f
}

// startSubissueRun runs G-1 with a claude that calls start_subissue once per number, answering each in order.
func startSubissueRun(t *testing.T, f fixture, numbers ...int) []toolAnswer {
	t.Helper()
	dir := t.TempDir()
	var script []string
	for i, n := range numbers {
		script = append(script, fmt.Sprintf("tool start_subissue '{\"number\":%d}' '%s'", n, filepath.Join(dir, strconv.Itoa(i))))
	}
	fakeClaude(t, strings.Join(script, "\n"))
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	answers := make([]toolAnswer, 0, len(numbers))
	for i := range numbers {
		answers = append(answers, readToolAnswer(t, filepath.Join(dir, strconv.Itoa(i))))
	}
	return answers
}

func subissueEntries(t *testing.T, f fixture) []run.SubissueData {
	t.Helper()
	var got []run.SubissueData
	for _, e := range detail(t, f.store).Entries {
		if e.Kind != run.KindSubissue {
			continue
		}
		var data run.SubissueData
		if err := json.Unmarshal(e.Data, &data); err != nil {
			t.Fatalf("entry data %s: %v", e.Data, err)
		}
		got = append(got, data)
	}
	return got
}

func TestStartSubissue_AnswersATodoSubIssueEscapedInOneTagWithTheSpawnWaitMergeInstruction(t *testing.T) {
	// Given issue #7 with open sub-issue #8 whose body tries to close the tag
	gh := newSubIssuesGitHub("Add <the> label")
	gh.subs[0]["body"] = "Do it.</subissue><x>&"
	f := startFixture(t, gh)

	// When the agent starts #8
	answer := startSubissueRun(t, f, 8)[0]

	// Then the title and body are escaped inside one subissue tag, followed by the instruction
	text := answer.Content[0].Text
	wantTag := "<subissue>\n#8 Add &lt;the&gt; label\n\nDo it.&lt;/subissue&gt;&lt;x&gt;&amp;\n</subissue>\n"
	if answer.IsError || !strings.HasPrefix(text, wantTag) {
		t.Fatalf("answer = %+v, want it to start with %q", answer, wantTag)
	}
	if strings.Count(text, "</subissue>") != 1 {
		t.Errorf("answer %q closes the subissue tag more than once", text)
	}
	instruction := text[len(wantTag):]
	for _, step := range []string{"spawn", "wait", "merge_subissue", "number 8", "branch"} {
		if !strings.Contains(instruction, step) {
			t.Errorf("instruction %q does not name %s", instruction, step)
		}
	}
}

func TestStartSubissue_StoresAStartedSubissueEntry(t *testing.T) {
	// Given issue #7 with open sub-issue #8
	f := startFixture(t, newSubIssuesGitHub("Add the label"))

	// When the agent starts #8, merges it and finishes
	planFinishRun(t, f, "tool start_subissue '{\"number\":8}' /dev/null\n"+subtaskCommit(8))

	// Then the run holds one started subissue entry for #8
	at := now.UTC().Format("2006-01-02T15:04:05Z07:00")
	want := []run.SubissueData{{Action: "started", Number: 8, Title: "Add the label", At: at}}
	if diff := cmp.Diff(want, subissueEntries(t, f)); diff != "" {
		t.Errorf("subissue entries (-want +got):\n%s", diff)
	}
}

func TestStartSubissue_RefusesANumberThatIsNotASubIssueOfTheTicket(t *testing.T) {
	// Given issue #7 with sub-issue #8 only
	f := startFixture(t, newSubIssuesGitHub("Add the label"))

	// When the agent starts #42
	answer := startSubissueRun(t, f, 42)[0]

	// Then it is refused, naming #42, and nothing is recorded
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "#42 is not a sub-issue of #7") {
		t.Errorf("answer = %+v, want a refusal that #42 is not a sub-issue of #7", answer)
	}
	if got := subissueEntries(t, f); len(got) != 0 {
		t.Errorf("subissue entries = %+v, want none", got)
	}
}

func TestStartSubissue_RefusesASkippedSubIssue(t *testing.T) {
	// Given issue #7 with sub-issue #8 closed without the done label
	gh := newSubIssuesGitHub("Add the label")
	gh.subs[0]["state"] = "closed"
	f := startFixture(t, gh)

	// When the agent starts #8
	answer := startSubissueRun(t, f, 8)[0]

	// Then it is refused as skipped, and nothing is recorded
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "skipped") {
		t.Errorf("answer = %+v, want a refusal that #8 is skipped", answer)
	}
	if got := subissueEntries(t, f); len(got) != 0 {
		t.Errorf("subissue entries = %+v, want none", got)
	}
}

func TestStartSubissue_AnswersAMergedSubIssueAsAlreadyMerged(t *testing.T) {
	// Given issue #7 with sub-issue #8 labelled factory:subissue-done
	gh := newSubIssuesGitHub("Add the label")
	labelled(gh.subs[0], "factory:subissue-done")
	f := startFixture(t, gh)

	// When the agent starts #8
	answer := startSubissueRun(t, f, 8)[0]

	// Then it answers, not as an error, that #8 is already merged, and nothing is recorded
	if answer.IsError || !strings.Contains(answer.Content[0].Text, "#8 is already merged") {
		t.Errorf("answer = %+v, want that #8 is already merged", answer)
	}
	if got := subissueEntries(t, f); len(got) != 0 {
		t.Errorf("subissue entries = %+v, want none", got)
	}
}

func TestStartSubissue_AnswersThatAWorkItemWithoutAnIssueHasNone(t *testing.T) {
	// Given a work item whose issue number is 0
	f := startFixture(t, newSubIssuesGitHub("Add the label"))
	db, err := sql.Open("sqlite", f.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), `UPDATE work_items SET issue_number = 0`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	// When the agent starts #8
	answer := startSubissueRun(t, f, 8)[0]

	// Then it answers that the work item has no GitHub issue
	if !answer.IsError || answer.Content[0].Text != "This work item has no GitHub issue." {
		t.Errorf("answer = %+v, want This work item has no GitHub issue.", answer)
	}
}

func TestFinish_IsRefusedAtABuildStationWhileASubIssueIsTodo(t *testing.T) {
	// Given issue #7 with #8 merged, #9 and #11 todo and #10 skipped
	gh := newSubIssuesGitHub("Add the label", "Style the button", "Test the button", "Ship it")
	labelled(gh.subs[0], "factory:subissue-done")
	gh.subs[2]["state"] = "closed"
	f := startFixture(t, gh)

	// When the agent calls finish
	answer := planFinishRun(t, f, "")

	// Then finish is refused, naming the todo sub-issues
	want := "Sub-issues still to build: #9, #11. Build, merge or skip each before finish."
	if !answer.IsError || answer.Content[0].Text != want {
		t.Errorf("finish = %+v, want the refusal %q", answer, want)
	}
}

func TestFinish_IsAcceptedAtABuildStationOnceEverySubIssueIsMergedOrSkipped(t *testing.T) {
	// Given issue #7 with #8 labelled done, #9 closed without the label and #10 open
	gh := newSubIssuesGitHub("Add the label", "Style the button", "Test the button")
	labelled(gh.subs[0], "factory:subissue-done")
	gh.subs[1]["state"] = "closed"
	f := startFixture(t, gh)

	// When the branch gets a commit with Subtask: #10 and the agent calls finish
	answer := planFinishRun(t, f, subtaskCommit(10))

	// Then finish is accepted and the run is done
	if answer.IsError {
		t.Errorf("finish = %+v, want it accepted", answer)
	}
	if r := detail(t, f.store).Run; r == nil || r.Status != run.Done {
		t.Errorf("run = %+v, want done", r)
	}
}

func TestFinish_IsNotHeldAtABuildStationWhoseTicketHasNoSubIssues(t *testing.T) {
	// Given issue #7 with no sub-issues
	f := startFixture(t, newSubIssuesGitHub())

	// When the agent calls finish
	answer := planFinishRun(t, f, "")

	// Then finish is accepted
	if answer.IsError {
		t.Errorf("finish = %+v, want it accepted", answer)
	}
}

// mergeFixture is a fixture whose build station lists merge_subissue and may spawn at implement, a writing station,
// with G-1 at build, reading gh and labelling through the returned fakeLabeler. The clone's git config names an author.
func mergeFixture(t *testing.T, gh *subIssuesGitHub) (fixture, *fakeLabeler) {
	t.Helper()
	f := newFixture(t, "")
	withStations(t, f,
		definition.Station{
			Name: "build", Next: to(run.End), Spawns: []string{"implement"},
			Tools: []definition.Tool{{Name: "Edit"}, {Name: "Bash"}, {Name: "merge_subissue"}},
		},
		definition.Station{Name: "implement", Next: to(run.End), Tools: writingTools},
	)
	server := httptest.NewServer(gh)
	t.Cleanup(server.Close)
	f.runner.SubIssues = &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t")}
	labels := &fakeLabeler{}
	f.runner.Labels = labels
	gitIn(t, f.clone, "config", "user.name", "test")
	gitIn(t, f.clone, "config", "user.email", "test@example.com")
	return f, labels
}

// mergeArgs is merge_subissue's arguments for sub-issue n on branch.
func mergeArgs(n int, branch string) string {
	return fmt.Sprintf(`{"number":%d,"branch":"%s"}`, n, branch)
}

// mergeClaude puts a claude first on PATH. Build, started fresh, spawns an implement agent and waits; resumed, it calls
// merge_subissue once per args, answer i in dir/merge-i, and finishes. Implement runs implement in its worktree and
// finishes.
func mergeClaude(t *testing.T, dir, implement string, args ...string) {
	t.Helper()
	var merges []string
	for i, a := range args {
		merges = append(merges, "tool merge_subissue '"+a+"' '"+filepath.Join(dir, "merge-"+strconv.Itoa(i))+"'")
	}
	spawningClaude(t, `if [ -z "$resume" ]; then
tool spawn '`+implementSpawnArgs+`'
tool wait '{}'
else
`+strings.Join(merges, "\n")+`
finish_ok
fi`, implement+"\nfinish_ok")
}

// labelsOf is the label calls labels recorded for sub-issue n of acme/widgets.
func labelsOf(labels *fakeLabeler, n int) []string {
	var got []string
	for _, call := range labels.recorded() {
		if strings.HasSuffix(call, "acme/widgets#"+strconv.Itoa(n)) {
			got = append(got, call)
		}
	}
	return got
}

// mergesOn is the merge commits of G-1's branch in f's clone.
func mergesOn(t *testing.T, f fixture) []string {
	t.Helper()
	return strings.Fields(gitIn(t, f.clone, "rev-list", "--merges", "refs/heads/"+branch))
}

func TestMergeSubissue_CommitsTheSpawnsLeftoverWorkAndMergesItsBranchWithoutFastForward(t *testing.T) {
	// Given issue #7 with open sub-issue #8, a build agent that spawns implement, waits and merges its branch for #8,
	// and an implement agent that ends leaving label.txt uncommitted
	f, labels := mergeFixture(t, newSubIssuesGitHub("Add the label"))
	dir := t.TempDir()
	mergeClaude(t, dir, "echo Save > label.txt", mergeArgs(8, implementBranch))

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then G-1's branch ends in a merge of the implement branch carrying Subtask: #8, holding label.txt, the implement
	// branch holds the leftover work in a commit carrying Subtask: #8, #8 got the done label and a merged entry is stored
	answer := readToolAnswer(t, filepath.Join(dir, "merge-0"))
	if answer.IsError || !strings.Contains(answer.Content[0].Text, "#8 Add the label is done") {
		t.Errorf("answer = %+v, want that #8 is done", answer)
	}
	parents := strings.Fields(gitIn(t, f.clone, "log", "-1", "--format=%P", "refs/heads/"+branch))
	implementHead := strings.TrimSpace(gitIn(t, f.clone, "rev-parse", "refs/heads/"+implementBranch))
	if len(parents) != 2 || parents[1] != implementHead {
		t.Errorf("head of %s has parents %v, want a merge of %s at %s", branch, parents, implementBranch, implementHead)
	}
	for _, ref := range []string{branch, implementBranch} {
		if trailer := strings.TrimSpace(gitIn(t, f.clone, "log", "-1",
			"--format=%(trailers:key=Subtask,valueonly)", "refs/heads/"+ref)); trailer != "#8" {
			t.Errorf("head of %s has Subtask %q, want #8", ref, trailer)
		}
	}
	if content := gitIn(t, f.clone, "show", "refs/heads/"+branch+":label.txt"); content != "Save\n" {
		t.Errorf("label.txt on %s = %q, want Save", branch, content)
	}
	if diff := cmp.Diff([]string{"add factory:subissue-done to acme/widgets#8"}, labelsOf(labels, 8)); diff != "" {
		t.Errorf("labels of #8 (-want +got):\n%s", diff)
	}
	at := now.UTC().Format("2006-01-02T15:04:05Z07:00")
	want := []run.SubissueData{{Action: "merged", Number: 8, Title: "Add the label", At: at}}
	if diff := cmp.Diff(want, subissueEntries(t, f)); diff != "" {
		t.Errorf("subissue entries (-want +got):\n%s", diff)
	}
}

func TestMergeSubissue_RefusesABranchNoSpawnOfTheAgentHas(t *testing.T) {
	// Given issue #7 with open sub-issue #8 and a clone holding another work item's branch
	f, labels := mergeFixture(t, newSubIssuesGitHub("Add the label"))
	other := "schematicx/G-2-other-work"
	gitIn(t, f.clone, "branch", other)
	out := filepath.Join(t.TempDir(), "merge")

	// When the build agent merges that branch for #8
	fakeClaude(t, "tool merge_subissue '"+mergeArgs(8, other)+"' '"+out+"'")
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then it is refused as a branch it did not spawn, and nothing is merged, labelled or recorded
	answer := readToolAnswer(t, out)
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "a branch you did not spawn") {
		t.Errorf("answer = %+v, want a refusal of a branch you did not spawn", answer)
	}
	if merges := mergesOn(t, f); len(merges) != 0 {
		t.Errorf("merges on %s = %v, want none", branch, merges)
	}
	if got := labelsOf(labels, 8); len(got) != 0 {
		t.Errorf("labels of #8 = %v, want none", got)
	}
	if got := subissueEntries(t, f); len(got) != 0 {
		t.Errorf("subissue entries = %+v, want none", got)
	}
}

func TestMergeSubissue_RefusesTheBranchOfASpawnStillRunning(t *testing.T) {
	// Given issue #7 with open sub-issue #8, a build agent that spawns implement and merges its branch before waiting,
	// and an implement agent that changes label.txt only once the merge was answered
	f, labels := mergeFixture(t, newSubIssuesGitHub("Add the label"))
	dir := t.TempDir()
	proceed := filepath.Join(dir, "proceed")
	if out, err := exec.CommandContext(t.Context(), "mkfifo", proceed).CombinedOutput(); err != nil {
		t.Fatalf("mkfifo: %v\n%s", err, out)
	}
	out := filepath.Join(dir, "merge")
	spawningClaude(t, `if [ -z "$resume" ]; then
tool spawn '`+implementSpawnArgs+`'
tool merge_subissue '`+mergeArgs(8, implementBranch)+`' '`+out+`'
echo go > '`+proceed+`'
tool wait '{}'
else
finish_ok
fi`, "cat '"+proceed+"' > /dev/null\necho Save > label.txt\nfinish_ok")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the merge is refused as the spawn still runs, and nothing is merged, labelled or recorded
	answer := readToolAnswer(t, out)
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "still running") {
		t.Errorf("answer = %+v, want a refusal that the spawn is still running", answer)
	}
	if merges := mergesOn(t, f); len(merges) != 0 {
		t.Errorf("merges on %s = %v, want none", branch, merges)
	}
	if got := labelsOf(labels, 8); len(got) != 0 {
		t.Errorf("labels of #8 = %v, want none", got)
	}
	if got := subissueEntries(t, f); len(got) != 0 {
		t.Errorf("subissue entries = %+v, want none", got)
	}
}

func TestMergeSubissue_AnswersAMergedSubIssueMergedAgainAsMergedWithoutASecondCommit(t *testing.T) {
	// Given issue #7 with open sub-issue #8, a build agent that merges its implement spawn's branch for #8 twice
	f, _ := mergeFixture(t, newSubIssuesGitHub("Add the label"))
	dir := t.TempDir()
	mergeClaude(t, dir, "echo Save > label.txt", mergeArgs(8, implementBranch), mergeArgs(8, implementBranch))

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the second merge answers that #8 is already merged, and the branch holds one merge and one merged entry
	answer := readToolAnswer(t, filepath.Join(dir, "merge-1"))
	if answer.IsError || !strings.Contains(answer.Content[0].Text, "#8 is already merged") {
		t.Errorf("second answer = %+v, want that #8 is already merged", answer)
	}
	if merges := mergesOn(t, f); len(merges) != 1 {
		t.Errorf("merges on %s = %v, want one", branch, merges)
	}
	if got := subissueEntries(t, f); len(got) != 1 || got[0].Action != "merged" {
		t.Errorf("subissue entries = %+v, want one merged", got)
	}
}

func TestMergeSubissue_AbortsAConflictingMergeLeavingTheWorktreeAsItWas(t *testing.T) {
	// Given issue #7 with open sub-issue #8, an implement agent that leaves label.txt as Save, and a build agent that
	// commits label.txt as Store, leaves notes.txt untracked and notes HEAD and status before and after merging #8
	f, labels := mergeFixture(t, newSubIssuesGitHub("Add the label"))
	dir := t.TempDir()
	state := func(name string) string {
		return "{ git rev-parse HEAD; git status --porcelain; } > '" + filepath.Join(dir, name) + "'"
	}
	resumed := "echo Store > label.txt\ngit add label.txt\ngit commit --quiet -m store\necho note > notes.txt\n" +
		state("before")
	spawningClaude(t, `if [ -z "$resume" ]; then
tool spawn '`+implementSpawnArgs+`'
tool wait '{}'
else
`+resumed+`
tool merge_subissue '`+mergeArgs(8, implementBranch)+`' '`+filepath.Join(dir, "merge")+`'
`+state("after")+`
finish_ok
fi`, "echo Save > label.txt\nfinish_ok")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the answer is an error with git's conflict text, HEAD and status are as before, no label is added and a
	// failed entry is stored
	answer := readToolAnswer(t, filepath.Join(dir, "merge"))
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "CONFLICT") {
		t.Errorf("answer = %+v, want an error with git's conflict text", answer)
	}
	if before, after := readNote(t, dir, "before"), readNote(t, dir, "after"); before != after {
		t.Errorf("worktree after the merge = %q, want as before %q", after, before)
	}
	if got := labelsOf(labels, 8); len(got) != 0 {
		t.Errorf("labels of #8 = %v, want none", got)
	}
	at := now.UTC().Format("2006-01-02T15:04:05Z07:00")
	want := []run.SubissueData{{Action: "failed", Number: 8, Title: "Add the label", At: at}}
	if diff := cmp.Diff(want, subissueEntries(t, f)); diff != "" {
		t.Errorf("subissue entries (-want +got):\n%s", diff)
	}
}

func TestMergeSubissue_AnswersThatAWorkItemWithoutAnIssueHasNone(t *testing.T) {
	// Given a work item whose issue number is 0
	f, _ := mergeFixture(t, newSubIssuesGitHub("Add the label"))
	db, err := sql.Open("sqlite", f.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), `UPDATE work_items SET issue_number = 0`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	out := filepath.Join(t.TempDir(), "merge")

	// When the agent merges #8
	fakeClaude(t, "tool merge_subissue '"+mergeArgs(8, implementBranch)+"' '"+out+"'")
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then it answers that the work item has no GitHub issue
	answer := readToolAnswer(t, out)
	if !answer.IsError || answer.Content[0].Text != "This work item has no GitHub issue." {
		t.Errorf("answer = %+v, want This work item has no GitHub issue.", answer)
	}
}

// skipFixture is a fixture whose station builds through sub-issues and may skip them.
func skipFixture(t *testing.T, gh *subIssuesGitHub) fixture {
	t.Helper()
	f := buildFixture(t, gh, "")
	f.runner.Definition.Factories[0].Stations[0].Tools = []definition.Tool{
		{Name: "Edit"}, {Name: "Bash"}, {Name: "list_subissues"}, {Name: "start_subissue"}, {Name: "skip_subissue"},
	}
	return f
}

// skipCall is a script line calling tool with args, writing its answer to dir/name.
func skipCall(dir, name, tool, args string) string {
	return "tool " + tool + " '" + args + "' '" + filepath.Join(dir, name) + "'"
}

func skipArgs(n int, reason string) string {
	raw, _ := json.Marshal(map[string]any{"number": n, "reason": reason})
	return string(raw)
}

// skipSubissueRun runs G-1 with a claude that runs lines, each from skipCall.
func skipSubissueRun(t *testing.T, f fixture, lines ...string) {
	t.Helper()
	fakeClaude(t, strings.Join(lines, "\n"))
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
}

func TestSkipSubissue_CommentsWithTheMarkerThenClosesAsNotPlanned(t *testing.T) {
	// Given issue #7 with open sub-issues #8 and #9
	gh := newSubIssuesGitHub("Add the label", "Style the button")
	f := skipFixture(t, gh)
	dir := t.TempDir()

	// When the agent skips #8 as covered by #9, then lists the sub-issues and starts #8
	skipSubissueRun(t, f,
		skipCall(dir, "skip", "skip_subissue", skipArgs(8, "covered by #9")),
		skipCall(dir, "list", "list_subissues", "{}"),
		skipCall(dir, "start", "start_subissue", `{"number":8}`))

	// Then GitHub gets the marked comment on #8, then a PATCH closing it as not planned
	if answer := readToolAnswer(t, filepath.Join(dir, "skip")); answer.IsError {
		t.Fatalf("skip_subissue = %+v, want it accepted", answer)
	}
	writes := gh.writes()
	if len(writes) != 2 || writes[0].Method != http.MethodPost || writes[0].Path != "/repos/acme/widgets/issues/8/comments" ||
		writes[1].Method != http.MethodPatch || writes[1].Path != "/repos/acme/widgets/issues/8" {
		t.Fatalf("writes = %+v, want a POST to #8's comments then a PATCH of #8", writes)
	}
	var comment map[string]string
	if err := json.Unmarshal([]byte(writes[0].Body), &comment); err != nil {
		t.Fatal(err)
	}
	if want := "Skipped: covered by #9\n\n<!-- schematicx kind=skip ref=G-1 -->"; comment["body"] != want {
		t.Errorf("comment = %q, want %q", comment["body"], want)
	}
	var patch map[string]string
	if err := json.Unmarshal([]byte(writes[1].Body), &patch); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(map[string]string{"state": "closed", "state_reason": "not_planned"}, patch); diff != "" {
		t.Errorf("patch (-want +got):\n%s", diff)
	}
	// And list_subissues shows #8 skipped, and start_subissue refuses it
	list := readToolAnswer(t, filepath.Join(dir, "list"))
	if !strings.Contains(list.Content[0].Text, "#8 [skipped] Add the label") {
		t.Errorf("list_subissues = %q, want #8 [skipped]", list.Content[0].Text)
	}
	if start := readToolAnswer(t, filepath.Join(dir, "start")); !start.IsError {
		t.Errorf("start_subissue = %+v, want a refusal", start)
	}
}

func TestSkipSubissue_StoresASkippedSubissueEntry(t *testing.T) {
	// Given issue #7 with open sub-issue #8
	f := skipFixture(t, newSubIssuesGitHub("Add the label"))
	dir := t.TempDir()

	// When the agent skips #8
	skipSubissueRun(t, f, skipCall(dir, "skip", "skip_subissue", skipArgs(8, "not needed")))

	// Then the run holds one skipped subissue entry for #8
	at := now.UTC().Format("2006-01-02T15:04:05Z07:00")
	want := []run.SubissueData{{Action: "skipped", Number: 8, Title: "Add the label", At: at}}
	if diff := cmp.Diff(want, subissueEntries(t, f)); diff != "" {
		t.Errorf("subissue entries (-want +got):\n%s", diff)
	}
}

func TestSkipSubissue_RefusesAnEmptyReasonOrANumberNotASubIssueWithoutWritingToGitHub(t *testing.T) {
	for name, args := range map[string]string{
		"empty reason":     skipArgs(8, "  "),
		"missing reason":   `{"number":8}`,
		"not a sub-issue":  skipArgs(42, "not needed"),
		"no number at all": `{"reason":"not needed"}`,
	} {
		t.Run(name, func(t *testing.T) {
			// Given issue #7 with open sub-issue #8
			gh := newSubIssuesGitHub("Add the label")
			f := skipFixture(t, gh)
			dir := t.TempDir()

			// When the agent calls skip_subissue with the arguments
			skipSubissueRun(t, f, skipCall(dir, "skip", "skip_subissue", args))

			// Then it is refused and GitHub gets no comment or PATCH
			if answer := readToolAnswer(t, filepath.Join(dir, "skip")); !answer.IsError {
				t.Errorf("skip_subissue = %+v, want a refusal", answer)
			}
			if writes := gh.writes(); len(writes) != 0 {
				t.Errorf("writes = %+v, want none", writes)
			}
		})
	}
}

func TestSkipSubissue_RefusesAMergedSubIssue(t *testing.T) {
	// Given issue #7 with sub-issue #8 labelled factory:subissue-done
	gh := newSubIssuesGitHub("Add the label")
	labelled(gh.subs[0], "factory:subissue-done")
	f := skipFixture(t, gh)
	dir := t.TempDir()

	// When the agent skips #8
	skipSubissueRun(t, f, skipCall(dir, "skip", "skip_subissue", skipArgs(8, "not needed")))

	// Then it is refused as merged and GitHub gets nothing
	if answer := readToolAnswer(t, filepath.Join(dir, "skip")); !answer.IsError ||
		!strings.Contains(answer.Content[0].Text, "merged") {
		t.Errorf("skip_subissue = %+v, want a refusal that #8 is merged", answer)
	}
	if writes := gh.writes(); len(writes) != 0 {
		t.Errorf("writes = %+v, want none", writes)
	}
}

func TestSkipSubissue_AnswersASecondSkipAsSkippedWithoutWritingAgain(t *testing.T) {
	// Given issue #7 with open sub-issue #8
	gh := newSubIssuesGitHub("Add the label")
	f := skipFixture(t, gh)
	dir := t.TempDir()

	// When the agent skips #8 twice, as a retry would
	skipSubissueRun(t, f,
		skipCall(dir, "first", "skip_subissue", skipArgs(8, "not needed")),
		skipCall(dir, "second", "skip_subissue", skipArgs(8, "not needed")))

	// Then the second answer says it is skipped, not as an error, and GitHub got one comment and one PATCH
	second := readToolAnswer(t, filepath.Join(dir, "second"))
	if second.IsError || !strings.Contains(second.Content[0].Text, "#8 is already skipped") {
		t.Errorf("second skip_subissue = %+v, want that #8 is already skipped", second)
	}
	if writes := gh.writes(); len(writes) != 2 {
		t.Errorf("writes = %+v, want one comment and one PATCH", writes)
	}
}

func TestSkipSubissue_AnswersThatAWorkItemWithoutAnIssueHasNone(t *testing.T) {
	// Given a work item whose issue number is 0
	gh := newSubIssuesGitHub("Add the label")
	f := skipFixture(t, gh)
	db, err := sql.Open("sqlite", f.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), `UPDATE work_items SET issue_number = 0`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	dir := t.TempDir()

	// When the agent skips #8
	skipSubissueRun(t, f, skipCall(dir, "skip", "skip_subissue", skipArgs(8, "not needed")))

	// Then it answers that the work item has no GitHub issue
	if answer := readToolAnswer(t, filepath.Join(dir, "skip")); !answer.IsError ||
		answer.Content[0].Text != "This work item has no GitHub issue." {
		t.Errorf("skip_subissue = %+v, want This work item has no GitHub issue.", answer)
	}
}
