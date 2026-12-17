package run_test

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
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
	default:
		http.NotFound(w, r)
	}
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
