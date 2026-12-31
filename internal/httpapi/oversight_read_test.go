package httpapi_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
)

// fakeGitHub answers one pull request and the checks on its head, or err for both.
type fakeGitHub struct {
	pr     github.PullRequest
	checks []github.Check
	err    error
}

func (g fakeGitHub) PullRequest(_ context.Context, _ string, _ int) (github.PullRequest, error) {
	return g.pr, g.err
}

func (g fakeGitHub) Checks(_ context.Context, _, _ string) ([]github.Check, error) {
	return g.checks, g.err
}

const waitingRunToken = "run-mcp-token-of-w-2"

var readTools = []string{"list_work_items", "get_work_item", "read_run", "activity"}

// newReadToolsServer serves the factories gizmo (G: implement, review, merge) and widget (W: build) with GitHub
// answered by gh, seeded with:
//   - G-1 on acme/widgets issue 7, whose implement 1 moved it to review, which approved head abc123 and moved it to
//     merge, where merge 1 is queued; it has PR #12.
//   - W-1 on acme/gadgets issue 4, whose build 1 failed with "claude exited 1".
//   - W-2 on acme/gadgets issue 5, whose build 1 waits on the question "Which colour?" and holds an MCP token.
func newReadToolsServer(t *testing.T, gh fakeGitHub) oauthClient {
	t.Helper()
	workItems := testWorkItems
	workItems.Definition = definition.Fixed(factory.Definition{Factories: []factory.Factory{
		{Key: "gizmo", Name: "Gizmo", Letter: "G", Stations: []factory.Station{
			{Name: "implement", Tools: []factory.Tool{{Name: "Edit"}, {Name: "open_pr"}}},
			{Name: "review", Tools: []factory.Tool{{Name: "read_pr"}}},
			{Name: "merge", Tools: []factory.Tool{{Name: "merge_pr"}}},
		}},
		{Key: "widget", Name: "Widget", Letter: "W", Stations: []factory.Station{
			{Name: "build", Tools: []factory.Tool{{Name: "Edit"}}},
		}},
	}})
	workItems.Pulls = gh
	f := newServerWith(t, workItems)
	seedReadTools(t, f)
	return oauthClient{t: t, f: f, session: sessionCookie(t, f.server)}
}

func seedReadTools(t *testing.T, f fixture) {
	t.Helper()
	admitted := start.Add(-3 * time.Hour)
	for _, w := range []factory.WorkItem{
		{
			Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
			Ticket: github.Ticket("acme/widgets", github.Issue{Number: 7}, factory.InProgress),
			Title:  "Label the button", Station: "implement",
		},
		{
			Factory: "widget", Letter: "W", Repo: "acme/gadgets",
			Ticket: github.Ticket("acme/gadgets", github.Issue{Number: 4}, factory.InProgress),
			Title:  "Polish the widget", Station: "build",
		},
		{
			Factory: "widget", Letter: "W", Repo: "acme/gadgets",
			Ticket: github.Ticket("acme/gadgets", github.Issue{Number: 5}, factory.InProgress),
			Title:  "Paint the widget", Station: "build",
		},
	} {
		w.Body, w.CreatedAt = "Do it.", admitted
		w.Ticket.Author, w.Ticket.CreatedAt = "octocat", admitted.Add(-time.Hour)
		insertWorkItem(t, f.store, w)
	}

	implemented := start.Add(-2 * time.Hour)
	implement := startActivityRun(t, f, "G", implemented.Add(-30*time.Minute))
	if err := f.store.SetPullRequest(t.Context(), implement, 12, "https://github.com/acme/widgets/pull/12"); err != nil {
		t.Fatalf("set PR: %v", err)
	}
	moveRun(t, f, implement, factory.Finish{Summary: "Implemented.", Short: "implemented", Outcome: "done", Next: "review"},
		implemented)
	reviewed := start.Add(-time.Hour)
	review := startActivityRun(t, f, "G", reviewed.Add(-10*time.Minute))
	moveRun(t, f, review, factory.Finish{
		Summary: "The change labels the button.", Short: "approved", Outcome: "approved", Next: "merge",
		ReviewedHead: "abc123",
	}, reviewed)

	failActivityRun(t, f, "W", start.Add(-90*time.Minute))

	asked := start.Add(-30 * time.Minute)
	first := entry(t, factory.KindMessage, factory.MessageData{Text: "Go."}, asked)
	waiting, _, err := f.store.StartRun(t.Context(), "W", 2, asked, first)
	if err != nil {
		t.Fatalf("start W-2: %v", err)
	}
	sum := sha256.Sum256([]byte(waitingRunToken))
	if err := f.store.SetRunMCPTokenHash(t.Context(), waiting, hex.EncodeToString(sum[:])); err != nil {
		t.Fatalf("set token: %v", err)
	}
	question := entry(t, factory.KindQuestion, factory.QuestionData{Text: "Which colour?", At: asked.Format(time.RFC3339)}, asked)
	if _, _, err := f.store.ParkRun(t.Context(), waiting, question, "Which colour?"); err != nil {
		t.Fatalf("park W-2: %v", err)
	}
}

func moveRun(t *testing.T, f fixture, runID int64, finish factory.Finish, at time.Time) {
	t.Helper()
	done := entry(t, factory.KindDone, factory.EndData{At: at.Format(time.RFC3339), Text: finish.Short}, at)
	if _, _, _, err := f.store.FinishRunAndMove(t.Context(), runID, done, finish, factory.Arrival{Station: finish.Next}, at); err != nil {
		t.Fatalf("finish run %d: %v", runID, err)
	}
}

// connectWith connects a client granted tools and returns its access token.
func (c oauthClient) connectWith(tools []string) string {
	c.t.Helper()
	clientID := c.clientID()
	granted, err := json.Marshal(tools)
	if err != nil {
		c.t.Fatal(err)
	}
	reply := c.answer(c.requestID(clientID), `{"allow":true,"name":"My laptop","tools":`+string(granted)+`,"days":30}`)
	if reply.status != http.StatusOK {
		c.t.Fatalf("approve = %d %s, want 200", reply.status, reply.body)
	}
	var answer struct {
		Redirect string `json:"redirect"`
	}
	reply.decode(c.t, &answer)
	code := answer.Redirect[strings.Index(answer.Redirect, "code=")+len("code="):]
	code, _, _ = strings.Cut(code, "&")
	return c.tokens(codeForm(clientID, code)).AccessToken
}

// callWith calls the tool name with the JSON object args and returns its result.
func (c oauthClient) callWith(bearer, name, args string) callResult {
	c.t.Helper()
	reply := c.postMCP("/mcp", bearer,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+name+`","arguments":`+args+`}}`)
	if reply.status != http.StatusOK {
		c.t.Fatalf("tools/call %s = %d %s, want 200", name, reply.status, reply.body)
	}
	var rpc rpcReply
	reply.decode(c.t, &rpc)
	var result callResult
	if err := json.Unmarshal(rpc.Result, &result); err != nil || len(result.Content) != 1 {
		c.t.Fatalf("tools/call %s answered %s, want one content", name, reply.body)
	}
	return result
}

// answerOf decodes a tool's JSON answer into into, failing on an error result.
func answerOf(t *testing.T, name string, result callResult, into any) {
	t.Helper()
	if result.IsError {
		t.Fatalf("%s = error %q, want an answer", name, result.Content[0].Text)
	}
	if err := json.Unmarshal([]byte(result.Content[0].Text), into); err != nil {
		t.Fatalf("decode %s answer %s: %v", name, result.Content[0].Text, err)
	}
}

type listedWorkItem struct {
	Ref      string `json:"ref"`
	Floor    string `json:"floor"`
	Station  string `json:"station"`
	State    string `json:"state"`
	Title    string `json:"title"`
	Issue    int    `json:"issue"`
	PRNumber int    `json:"prNumber"`
}

var (
	listedG1 = listedWorkItem{
		Ref: "G-1", Floor: "gizmo", Station: "merge", State: "running", Title: "Label the button", Issue: 7, PRNumber: 12,
	}
	listedW1 = listedWorkItem{
		Ref: "W-1", Floor: "widget", Station: "build", State: "failed", Title: "Polish the widget", Issue: 4,
	}
	listedW2 = listedWorkItem{
		Ref: "W-2", Floor: "widget", Station: "build", State: "waiting", Title: "Paint the widget", Issue: 5,
	}
)

func listWorkItems(c oauthClient, bearer, args string) []listedWorkItem {
	c.t.Helper()
	var answer struct {
		WorkItems []listedWorkItem `json:"workItems"`
	}
	answerOf(c.t, "list_work_items", c.callWith(bearer, "list_work_items", args), &answer)
	return answer.WorkItems
}

func TestListWorkItemsTool_AnswersTheWorkItemsOfEveryFloor(t *testing.T) {
	t.Parallel()

	// Given work items on the floors gizmo and widget, and a client granted the read tools
	c := newReadToolsServer(t, fakeGitHub{})
	bearer := c.connectWith(readTools)

	// When it calls list_work_items without filters
	got := listWorkItems(c, bearer, `{}`)

	// Then it answers every work item with its floor, station, state, title, issue and PR number
	want := []listedWorkItem{listedW2, listedW1, listedG1}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("work items (-want +got):\n%s", diff)
	}
}

func TestListWorkItemsTool_FiltersNarrowTheAnswer(t *testing.T) {
	t.Parallel()
	c := newReadToolsServer(t, fakeGitHub{})
	bearer := c.connectWith(readTools)
	for _, tc := range []struct {
		name string
		args string
		want []listedWorkItem
	}{
		{name: "floor", args: `{"floor":"widget"}`, want: []listedWorkItem{listedW2, listedW1}},
		{name: "state", args: `{"state":"failed"}`, want: []listedWorkItem{listedW1}},
		{name: "station", args: `{"station":"merge"}`, want: []listedWorkItem{listedG1}},
		{name: "floor and state", args: `{"floor":"widget","state":"waiting"}`, want: []listedWorkItem{listedW2}},
		{name: "nothing matches", args: `{"floor":"gizmo","state":"failed"}`, want: []listedWorkItem{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Given work items on two floors and a client granted the read tools

			// When it calls list_work_items with the filters
			got := listWorkItems(c.in(t), bearer, tc.args)

			// Then only the matching work items are answered
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("work items (-want +got):\n%s", diff)
			}
		})
	}
}

func TestListWorkItemsTool_RefusesAnUnknownState(t *testing.T) {
	t.Parallel()

	// Given a client granted the read tools
	c := newReadToolsServer(t, fakeGitHub{})
	bearer := c.connectWith(readTools)

	// When it filters list_work_items by a state that does not exist
	result := c.callWith(bearer, "list_work_items", `{"state":"sleeping"}`)

	// Then it answers a tool error
	if !result.IsError {
		t.Errorf("list_work_items = %q, want a tool error", result.Content[0].Text)
	}
}

type workItemAnswer struct {
	Ref     string `json:"ref"`
	Floor   string `json:"floor"`
	Station string `json:"station"`
	State   string `json:"state"`
	Runs    []struct {
		Station   string `json:"station"`
		Number    int    `json:"number"`
		Status    string `json:"status"`
		StartedAt string `json:"startedAt"`
		EndedAt   string `json:"endedAt"`
	} `json:"runs"`
	PullRequest *struct {
		Number int    `json:"number"`
		State  string `json:"state"`
		Head   string `json:"head"`
		Error  string `json:"error"`
	} `json:"pullRequest"`
	CI *struct {
		State string `json:"state"`
		Error string `json:"error"`
	} `json:"ci"`
	LastReview *struct {
		Station      string `json:"station"`
		Number       int    `json:"number"`
		Outcome      string `json:"outcome"`
		ReviewedHead string `json:"reviewedHead"`
	} `json:"lastReview"`
}

func TestGetWorkItemTool_AnswersRunsPullRequestCIAndLastReview(t *testing.T) {
	t.Parallel()

	// Given G-1 on gizmo with PR #12, open at head abc123 whose checks all passed, approved by review 1
	c := newReadToolsServer(t, fakeGitHub{
		pr:     github.PullRequest{Number: 12, State: "open", HeadSHA: "abc123"},
		checks: []github.Check{{Name: "build"}, {Name: "lint"}},
	})
	bearer := c.connectWith(readTools)

	// When it calls get_work_item for G-1
	var got workItemAnswer
	answerOf(t, "get_work_item", c.callWith(bearer, "get_work_item", `{"ref":"G-1"}`), &got)

	// Then it answers its station, runs, PR, passed CI and the review's outcome and reviewed head
	if got.Ref != "G-1" || got.Floor != "gizmo" || got.Station != "merge" || got.State != "running" {
		t.Errorf("work item = %s %s %s %s, want G-1 gizmo merge running", got.Ref, got.Floor, got.Station, got.State)
	}
	var runs []string
	for _, r := range got.Runs {
		runs = append(runs, r.Station+" "+strconv.Itoa(r.Number)+" "+r.Status)
	}
	if diff := cmp.Diff([]string{"implement 1 done", "review 1 done", "merge 1 queued"}, runs); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
	if got.Runs[1].StartedAt != "2026-12-16T07:50:00Z" || got.Runs[1].EndedAt != "2026-12-16T08:00:00Z" {
		t.Errorf("review 1 ran %s to %s, want 07:50 to 08:00", got.Runs[1].StartedAt, got.Runs[1].EndedAt)
	}
	if pr := got.PullRequest; pr == nil || pr.Number != 12 || pr.State != "open" || pr.Head != "abc123" {
		t.Errorf("pull request = %+v, want #12 open at abc123", pr)
	}
	if got.CI == nil || got.CI.State != "passed" {
		t.Errorf("ci = %+v, want passed", got.CI)
	}
	if r := got.LastReview; r == nil || r.Station != "review" || r.Number != 1 || r.Outcome != "approved" ||
		r.ReviewedHead != "abc123" {
		t.Errorf("last review = %+v, want review 1 approved abc123", r)
	}
}

func TestGetWorkItemTool_AnswersAWorkItemOfAnotherFloor(t *testing.T) {
	t.Parallel()

	// Given W-1 on widget, whose build 1 failed and which has no PR
	c := newReadToolsServer(t, fakeGitHub{})
	bearer := c.connectWith(readTools)

	// When it calls get_work_item for W-1
	var got workItemAnswer
	answerOf(t, "get_work_item", c.callWith(bearer, "get_work_item", `{"ref":"W-1"}`), &got)

	// Then it answers widget's build station, the failed run, and no PR, CI or review
	if got.Floor != "widget" || got.Station != "build" || got.State != "failed" || len(got.Runs) != 1 ||
		got.Runs[0].Status != "failed" || got.PullRequest != nil || got.CI != nil || got.LastReview != nil {
		t.Errorf("W-1 = %+v, want widget build failed with one failed run and no PR, CI or review", got)
	}
}

func TestGetWorkItemTool_SaysGitHubCannotBeReadRatherThanFail(t *testing.T) {
	t.Parallel()

	// Given G-1 with PR #12, and GitHub failing
	c := newReadToolsServer(t, fakeGitHub{err: errors.New("github: 502 Bad Gateway")})
	bearer := c.connectWith(readTools)

	// When it calls get_work_item for G-1
	var got workItemAnswer
	answerOf(t, "get_work_item", c.callWith(bearer, "get_work_item", `{"ref":"G-1"}`), &got)

	// Then the PR's number is answered, and the PR and CI say GitHub could not be read
	if got.PullRequest == nil || got.PullRequest.Number != 12 || !strings.Contains(got.PullRequest.Error, "502") {
		t.Errorf("pull request = %+v, want #12 with GitHub's error", got.PullRequest)
	}
	if got.CI == nil || got.CI.State != "unknown" || got.CI.Error == "" {
		t.Errorf("ci = %+v, want unknown with an error", got.CI)
	}
}

type runAnswer struct {
	Ref           string `json:"ref"`
	Station       string `json:"station"`
	Number        int    `json:"number"`
	Status        string `json:"status"`
	Summary       string `json:"summary"`
	FailureReason string `json:"failureReason"`
	Question      string `json:"question"`
}

func TestReadRunTool_AnswersSummaryFailureAndQuestion(t *testing.T) {
	t.Parallel()
	c := newReadToolsServer(t, fakeGitHub{})
	bearer := c.connectWith(readTools)
	for _, tc := range []struct {
		name string
		args string
		want runAnswer
	}{
		{
			name: "done on gizmo", args: `{"ref":"G-1","station":"review","number":1}`,
			want: runAnswer{
				Ref: "G-1", Station: "review", Number: 1, Status: "done", Summary: "The change labels the button.",
			},
		},
		{
			name: "failed on widget", args: `{"ref":"W-1","station":"build","number":1}`,
			want: runAnswer{Ref: "W-1", Station: "build", Number: 1, Status: "failed", FailureReason: "claude exited 1"},
		},
		{
			name: "waiting on widget", args: `{"ref":"W-2","station":"build","number":1}`,
			want: runAnswer{Ref: "W-2", Station: "build", Number: 1, Status: "waiting", Question: "Which colour?"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Given runs that finished, failed and wait on a question, on two floors

			// When it calls read_run for the run
			var got runAnswer
			answerOf(t, "read_run", c.in(t).callWith(bearer, "read_run", tc.args), &got)

			// Then it answers the run's summary, failure reason or question
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("run (-want +got):\n%s", diff)
			}
		})
	}
}

func TestReadRunTool_ReadsStepsOverAConnectionGrantedOnlyReadRun(t *testing.T) {
	t.Parallel()

	// Given W-2, whose build 1 said "Go." and asks "Which colour?", and a connection granted only read_run
	c := newReadToolsServer(t, fakeGitHub{})
	bearer := c.connectWith([]string{"read_run"})

	// When it calls read_run for that run's steps
	var got struct {
		Total int `json:"total"`
		Steps []struct {
			Kind string `json:"kind"`
			Data struct {
				Text string `json:"text"`
			} `json:"data"`
		} `json:"steps"`
	}
	answerOf(t, "read_run", c.callWith(bearer, "read_run", `{"ref":"W-2","station":"build","number":1,"steps":{}}`),
		&got)

	// Then it answers the message and the question, in the order they happened
	var steps []string
	for _, st := range got.Steps {
		steps = append(steps, st.Kind+": "+st.Data.Text)
	}
	want := []string{"message: Go.", "question: Which colour?"}
	if diff := cmp.Diff(want, steps); diff != "" || got.Total != 2 {
		t.Errorf("total %d, steps (-want +got):\n%s", got.Total, diff)
	}
}

func TestReadTools_AnswerAnUnknownRefOrRunWithAToolError(t *testing.T) {
	t.Parallel()
	c := newReadToolsServer(t, fakeGitHub{})
	bearer := c.connectWith(readTools)
	for _, tc := range []struct{ tool, args string }{
		{tool: "get_work_item", args: `{"ref":"Z-9"}`},
		{tool: "get_work_item", args: `{"ref":"not a ref"}`},
		{tool: "read_run", args: `{"ref":"Z-9","station":"build","number":1}`},
		{tool: "read_run", args: `{"ref":"G-1","station":"review","number":7}`},
	} {
		t.Run(tc.tool+" "+tc.args, func(t *testing.T) {
			t.Parallel()

			// Given a client granted the read tools

			// When it names a work item or run that does not exist
			result := c.in(t).callWith(bearer, tc.tool, tc.args)

			// Then it answers a tool error, not a failed request
			if !result.IsError {
				t.Errorf("%s %s = %q, want a tool error", tc.tool, tc.args, result.Content[0].Text)
			}
		})
	}
}

func TestActivityTool_AnswersRecentEventsAcrossFloors(t *testing.T) {
	t.Parallel()

	// Given G-1's moves on gizmo and W-1's failure and W-2's question on widget
	c := newReadToolsServer(t, fakeGitHub{})
	bearer := c.connectWith(readTools)

	// When it calls activity since 07:00 with a limit of 3
	var got struct {
		Events []struct {
			At    string `json:"at"`
			Ref   string `json:"ref"`
			Floor string `json:"floor"`
			Text  string `json:"text"`
		} `json:"events"`
		More bool `json:"more"`
	}
	answerOf(t, "activity", c.callWith(bearer, "activity", `{"since":"2026-12-16T07:00:00Z","limit":3}`), &got)

	// Then it answers the three newest events, newest first, each with its time, ref, floor and sentence
	var lines []string
	for _, e := range got.Events {
		lines = append(lines, e.At+" "+e.Ref+" "+e.Floor+" "+e.Text)
	}
	want := []string{
		"2026-12-16T08:30:00Z W-2 widget Which colour?",
		"2026-12-16T08:00:00Z G-1 gizmo moved from review to merge",
		"2026-12-16T07:30:00Z W-1 widget failed at build: claude exited 1",
	}
	if diff := cmp.Diff(want, lines); diff != "" {
		t.Errorf("events (-want +got):\n%s", diff)
	}
	if !got.More {
		t.Errorf("more = false, want true as G-1's first move was cut")
	}
}

func TestActivityTool_RefusesALimitAboveTheFeedsLimit(t *testing.T) {
	t.Parallel()

	// Given a client granted the read tools
	c := newReadToolsServer(t, fakeGitHub{})
	bearer := c.connectWith(readTools)

	// When it asks for more events than the feed holds
	result := c.callWith(bearer, "activity", `{"limit":501}`)

	// Then it answers a tool error
	if !result.IsError {
		t.Errorf("activity = %q, want a tool error", result.Content[0].Text)
	}
}

func TestReadTools_NeverAnswerARunsMCPToken(t *testing.T) {
	t.Parallel()

	// Given W-2 whose waiting run holds an MCP token
	c := newReadToolsServer(t, fakeGitHub{})
	bearer := c.connectWith(readTools)
	sum := sha256.Sum256([]byte(waitingRunToken))
	hash := hex.EncodeToString(sum[:])

	// When it calls every read tool on W-2
	results := []callResult{
		c.callWith(bearer, "list_work_items", `{}`),
		c.callWith(bearer, "get_work_item", `{"ref":"W-2"}`),
		c.callWith(bearer, "read_run", `{"ref":"W-2","station":"build","number":1}`),
		c.callWith(bearer, "activity", `{}`),
	}

	// Then no answer holds the token or its hash
	for i, r := range results {
		text := r.Content[0].Text
		if r.IsError || strings.Contains(text, waitingRunToken) || strings.Contains(text, hash) {
			t.Errorf("%s answered %q, want an answer without the run's MCP token", readTools[i], text)
		}
	}
}
