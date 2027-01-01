package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/activity"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/usage"
)

type activityEventWire struct {
	At          string              `json:"at"`
	Kind        string              `json:"kind"`
	WorkItem    string              `json:"workItem"`
	Factory     string              `json:"factory"`
	Repo        string              `json:"repo"`
	IssueNumber int                 `json:"issueNumber"`
	Ticket      *activityTicketWire `json:"ticket"`
	Title       string              `json:"title"`
	Text        string              `json:"text"`
}

type activityTicketWire struct {
	Tracker string `json:"tracker"`
	Key     string `json:"key"`
	URL     string `json:"url"`
}

type activityResponse struct {
	Events []activityEventWire `json:"events"`
	More   bool                `json:"more"`
}

func getActivity(t *testing.T, f fixture, query url.Values) (int, activityResponse) {
	t.Helper()
	path := "/api/activity"
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	code, body := getSignedIn(t, f, path)
	var got activityResponse
	if code == http.StatusOK {
		if err := json.Unmarshal([]byte(body), &got); err != nil {
			t.Fatalf("decode %s: %v", body, err)
		}
	}
	return code, got
}

func getSignedIn(t *testing.T, f fixture, path string) (int, string) {
	t.Helper()
	cookie := sessionCookie(t, f.server)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, f.server.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(&http.Cookie{Name: cookie.Name, Value: cookie.Value})
	resp, err := f.server.Client().Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	var raw json.RawMessage
	_ = json.NewDecoder(resp.Body).Decode(&raw)
	return resp.StatusCode, string(raw)
}

// insertActivityItem stores the work item letter-1 of factory on acme/widgets, issue issue, at station build.
func insertActivityItem(t *testing.T, f fixture, factoryName, letter string, issue int) {
	t.Helper()
	at := start.Add(-24 * time.Hour)
	insertWorkItem(t, f.store, factory.WorkItem{
		Factory: factoryName, Letter: letter, Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: issue, Author: "octocat", CreatedAt: at,
		}, factory.InProgress),
		Title: "Work item " + letter,
		Body:  "Do it.", Station: "build", CreatedAt: at,
	})
}

func startActivityRun(t *testing.T, f fixture, letter string, at time.Time) int64 {
	t.Helper()
	first := entry(t, factory.KindMessage, factory.MessageData{Text: "Go."}, at)
	runID, _, err := f.store.StartRun(t.Context(), letter, 1, at, first)
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	return runID
}

func failActivityRun(t *testing.T, f fixture, letter string, at time.Time) {
	t.Helper()
	runID := startActivityRun(t, f, letter, at)
	if _, err := f.store.EndRun(t.Context(), runID, factory.RunFailed, "claude exited 1", at); err != nil {
		t.Fatalf("end run: %v", err)
	}
}

func finishActivityRun(t *testing.T, f fixture, letter, next string, at time.Time) {
	t.Helper()
	runID := startActivityRun(t, f, letter, at)
	finish := factory.Finish{Summary: "Done.", Short: "done", Outcome: "done", Next: next}
	done := entry(t, factory.KindDone, factory.EndData{At: at.Format(time.RFC3339), Text: finish.Short}, at)
	if _, _, err := f.store.EndRunWithEntry(t.Context(), runID, done, factory.RunDone, "", finish, at); err != nil {
		t.Fatalf("finish run: %v", err)
	}
}

func TestActivity_AnswersAFailureAndAMoveNewestFirstWithEveryField(t *testing.T) {
	t.Parallel()

	// Given G-1 of gizmo whose build run failed two hours ago, and W-1 of widget whose build moved it to review an
	// hour ago
	f := newServer(t)
	insertActivityItem(t, f, "gizmo", "G", 3)
	insertActivityItem(t, f, "widget", "W", 4)
	failActivityRun(t, f, "G", start.Add(-2*time.Hour))
	runID := startActivityRun(t, f, "W", start.Add(-90*time.Minute))
	moved := start.Add(-time.Hour)
	built := factory.Finish{Summary: "Built.", Short: "built it", Outcome: "built", Next: "review"}
	done := entry(t, factory.KindDone, factory.EndData{At: moved.Format(time.RFC3339), Text: built.Short}, moved)
	if _, _, _, err := f.store.FinishRunAndMove(t.Context(), runID, done, built, factory.Arrival{Station: built.Next}, moved); err != nil {
		t.Fatalf("finish build: %v", err)
	}

	// When getting the activity
	code, got := getActivity(t, f, nil)

	// Then it answers the move, then the failure, each with its work item and sentence
	if code != http.StatusOK {
		t.Fatalf("GET /api/activity = %d, want 200", code)
	}
	want := activityResponse{Events: []activityEventWire{
		{
			At: "2026-12-16T08:00:00Z", Kind: "moved", WorkItem: "W-1", Factory: "widget", Repo: "acme/widgets",
			IssueNumber: 4, Title: "Work item W", Text: "moved from build to review",
		},
		{
			At: "2026-12-16T07:00:00Z", Kind: "fail", WorkItem: "G-1", Factory: "gizmo", Repo: "acme/widgets",
			IssueNumber: 3, Title: "Work item G", Text: "failed at build: claude exited 1",
		},
	}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("activity (-want +got):\n%s", diff)
	}
}

func TestActivity_AnswersAJiraWorkItemsTicketWithoutAnIssueNumber(t *testing.T) {
	t.Parallel()

	// Given G-1 of gizmo made from Jira's LS-412, whose build run failed two hours ago
	f := newServer(t)
	at := start.Add(-24 * time.Hour)
	insertWorkItem(t, f.store, factory.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
		Ticket: &factory.Ticket{
			Tracker: "jira", Key: "LS-412", URL: "https://example.atlassian.net/browse/LS-412", State: factory.InProgress,
		},
		Title: "Work item G", Body: "Do it.", Station: "build", CreatedAt: at,
	})
	failActivityRun(t, f, "G", start.Add(-2*time.Hour))

	// When getting the activity
	code, body := getSignedIn(t, f, "/api/activity")

	// Then the event has the Jira ticket and no issue number
	if code != http.StatusOK {
		t.Fatalf("GET /api/activity = %d %s, want 200", code, body)
	}
	var got struct {
		Events []map[string]json.RawMessage `json:"events"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	if len(got.Events) != 1 {
		t.Fatalf("events = %s, want one", body)
	}
	if n, ok := got.Events[0]["issueNumber"]; ok {
		t.Errorf("event has issueNumber %s, want none", n)
	}
	var ticket activityTicketWire
	if err := json.Unmarshal(got.Events[0]["ticket"], &ticket); err != nil {
		t.Fatalf("decode ticket of %s: %v", body, err)
	}
	want := activityTicketWire{Tracker: "jira", Key: "LS-412", URL: "https://example.atlassian.net/browse/LS-412"}
	if diff := cmp.Diff(want, ticket); diff != "" {
		t.Errorf("ticket (-want +got):\n%s", diff)
	}
}

func TestActivity_LeavesOutDoneRunsThatStayOrNameNoNextStation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, next string }{
		{"next is its own station", "build"},
		{"next is empty", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Given G-1 whose build run ended done with that next
			f := newServer(t)
			insertActivityItem(t, f, "gizmo", "G", 3)
			finishActivityRun(t, f, "G", tc.next, start.Add(-time.Hour))

			// When getting the activity
			_, got := getActivity(t, f, nil)

			// Then it answers no event
			if len(got.Events) != 0 {
				t.Errorf("events = %+v, want none", got.Events)
			}
		})
	}
}

func TestActivity_LeavesOutASpawnedRunsFailure(t *testing.T) {
	t.Parallel()

	// Given G-1 whose build run spawned an implement run that failed
	f := newServer(t)
	insertActivityItem(t, f, "gizmo", "G", 3)
	at := start.Add(-time.Hour)
	parent := startActivityRun(t, f, "G", at)
	spawned, _, err := f.store.SpawnRun(t.Context(), parent, "implement", "Part", "Do part.", 0, at)
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	if err := f.store.StartQueuedSpawn(t.Context(), spawned, at); err != nil {
		t.Fatalf("start spawn: %v", err)
	}
	if _, err := f.store.EndRun(t.Context(), spawned, factory.RunFailed, "boom", at); err != nil {
		t.Fatalf("fail spawn: %v", err)
	}

	// When getting the activity
	_, got := getActivity(t, f, nil)

	// Then it answers no event
	if len(got.Events) != 0 {
		t.Errorf("events = %+v, want none", got.Events)
	}
}

func TestActivity_AnswersOnlyTheNewestEventsUpToTheCapAndTellsMore(t *testing.T) {
	t.Parallel()

	// Given G-1 with one failed run more than the cap, a minute apart
	f := newServer(t)
	insertActivityItem(t, f, "gizmo", "G", 3)
	oldest := start.Add(-time.Duration(activity.Limit+1) * time.Minute)
	for i := range activity.Limit + 1 {
		failActivityRun(t, f, "G", oldest.Add(time.Duration(i)*time.Minute))
	}

	// When getting the activity
	_, got := getActivity(t, f, nil)

	// Then it answers the cap's number of events, the oldest left out, and more
	if len(got.Events) != activity.Limit || !got.More {
		t.Fatalf("events = %d, more = %v; want %d and true", len(got.Events), got.More, activity.Limit)
	}
	if last, cut := got.Events[len(got.Events)-1].At, oldest.Format(time.RFC3339); last == cut {
		t.Errorf("the last event is the oldest, at %s; want it cut", last)
	}
	if first, newest := got.Events[0].At, start.Add(-time.Minute).Format(time.RFC3339); first != newest {
		t.Errorf("first event at %s, want the newest at %s", first, newest)
	}
}

func TestActivity_AnswersOnlyEventsAtOrAfterSince(t *testing.T) {
	t.Parallel()

	// Given G-1 with failed runs three, two and one hours ago
	f := newServer(t)
	insertActivityItem(t, f, "gizmo", "G", 3)
	for _, hours := range []int{3, 2, 1} {
		failActivityRun(t, f, "G", start.Add(-time.Duration(hours)*time.Hour))
	}

	// When getting the activity since two hours ago
	_, got := getActivity(t, f, url.Values{"since": {start.Add(-2 * time.Hour).Format(time.RFC3339)}})

	// Then it answers the two at or after it, and no more
	var ats []string
	for _, e := range got.Events {
		ats = append(ats, e.At)
	}
	if diff := cmp.Diff([]string{"2026-12-16T08:00:00Z", "2026-12-16T07:00:00Z"}, ats); diff != "" || got.More {
		t.Errorf("at (-want +got):\n%s more = %v", diff, got.More)
	}
}

func TestActivity_AnswersAMalformedSinceWith400(t *testing.T) {
	t.Parallel()

	// Given the router
	f := newServer(t)

	// When getting the activity since nonsense
	code, _ := getActivity(t, f, url.Values{"since": {"nonsense"}})

	// Then it answers 400
	if code != http.StatusBadRequest {
		t.Errorf("GET /api/activity?since=nonsense = %d, want 400", code)
	}
}

func TestActivity_AnswersAnEmptyListWithoutEvents(t *testing.T) {
	t.Parallel()

	// Given the router with no runs
	f := newServer(t)

	// When getting the activity
	_, body := getSignedIn(t, f, "/api/activity")

	// Then it answers an empty events array
	if body != `{"events":[],"more":false}` {
		t.Errorf("body = %s, want an empty events array", body)
	}
}

// setActivityPR gives letter-1 pull request number through a running run, which itself tells no event.
func setActivityPR(t *testing.T, f fixture, letter string, number int, at time.Time) {
	t.Helper()
	runID := startActivityRun(t, f, letter, at)
	if err := f.store.SetPullRequest(t.Context(), runID, number, "https://github.com/acme/widgets/pull/1"); err != nil {
		t.Fatalf("set PR: %v", err)
	}
}

func mergeActivityPR(t *testing.T, f fixture, number int, at time.Time) {
	t.Helper()
	err := f.store.RecordPullRequestSize(t.Context(), usage.PullRequestSize{
		Repo: "acme/widgets", Number: number, MergeCommit: "abc123", Title: "PR", MergedAt: at, ChangedLines: 10,
	})
	if err != nil {
		t.Fatalf("record size: %v", err)
	}
}

func askActivityQuestion(t *testing.T, f fixture, letter, question string, at time.Time) {
	t.Helper()
	runID := startActivityRun(t, f, letter, at.Add(-time.Minute))
	asked := entry(t, factory.KindQuestion, factory.QuestionData{Text: question, At: at.Format(time.RFC3339)}, at)
	if _, _, err := f.store.ParkRun(t.Context(), runID, asked, question); err != nil {
		t.Fatalf("park run: %v", err)
	}
}

func TestActivity_AnswersOneMergedEventAtTheMergeOfAMeasuredPR(t *testing.T) {
	t.Parallel()

	// Given G-1 with PR #42 merged an hour ago, and W-1 with PR #43 not merged
	f := newServer(t)
	insertActivityItem(t, f, "gizmo", "G", 3)
	insertActivityItem(t, f, "widget", "W", 4)
	setActivityPR(t, f, "G", 42, start.Add(-2*time.Hour))
	setActivityPR(t, f, "W", 43, start.Add(-2*time.Hour))
	mergeActivityPR(t, f, 42, start.Add(-time.Hour))

	// When getting the activity
	_, got := getActivity(t, f, nil)

	// Then it answers G-1's merge alone, at the merge
	want := []activityEventWire{{
		At: "2026-12-16T08:00:00Z", Kind: "merged", WorkItem: "G-1", Factory: "gizmo", Repo: "acme/widgets",
		IssueNumber: 3, Title: "Work item G", Text: "merged PR #42",
	}}
	if diff := cmp.Diff(want, got.Events); diff != "" {
		t.Errorf("events (-want +got):\n%s", diff)
	}
}

func TestActivity_AnswersAnAgentsQuestionAsANeedEventByItsFirstLine(t *testing.T) {
	t.Parallel()

	// Given G-1 whose build agent asked a two-line question an hour ago
	f := newServer(t)
	insertActivityItem(t, f, "gizmo", "G", 3)
	askActivityQuestion(t, f, "G", "Which label?\nThe issue names two.", start.Add(-time.Hour))

	// When getting the activity
	_, got := getActivity(t, f, nil)

	// Then it answers one need event at the question's time, told by its first line
	want := []activityEventWire{{
		At: "2026-12-16T08:00:00Z", Kind: "need", WorkItem: "G-1", Factory: "gizmo", Repo: "acme/widgets",
		IssueNumber: 3, Title: "Work item G", Text: "Which label?",
	}}
	if diff := cmp.Diff(want, got.Events); diff != "" {
		t.Errorf("events (-want +got):\n%s", diff)
	}
}

func TestActivity_AnswersASpawnedAgentsQuestionAsANeedEvent(t *testing.T) {
	t.Parallel()

	// Given G-1 whose build run spawned a review agent that asked the person an hour ago
	f := newServer(t)
	insertActivityItem(t, f, "gizmo", "G", 3)
	at := start.Add(-time.Hour)
	parent := startActivityRun(t, f, "G", at.Add(-2*time.Minute))
	spawned, _, err := f.store.SpawnRun(t.Context(), parent, "review", "Review", "Review it.", 0, at.Add(-time.Minute))
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	if err := f.store.StartQueuedSpawn(t.Context(), spawned, at.Add(-time.Minute)); err != nil {
		t.Fatalf("start spawn: %v", err)
	}
	asked := entry(t, factory.KindQuestion, factory.QuestionData{Text: "Keep the old name?", At: at.Format(time.RFC3339)}, at)
	if _, _, err := f.store.ParkRun(t.Context(), spawned, asked, "Keep the old name?"); err != nil {
		t.Fatalf("park spawn: %v", err)
	}

	// When getting the activity
	_, got := getActivity(t, f, nil)

	// Then it answers the question as a need event at its time
	want := []activityEventWire{{
		At: "2026-12-16T08:00:00Z", Kind: "need", WorkItem: "G-1", Factory: "gizmo", Repo: "acme/widgets",
		IssueNumber: 3, Title: "Work item G", Text: "Keep the old name?",
	}}
	if diff := cmp.Diff(want, got.Events); diff != "" {
		t.Errorf("events (-want +got):\n%s", diff)
	}
}

func TestActivity_AnswersAWorkItemHeldAtAWaitStationAsANeedEventAtTheRunsEnd(t *testing.T) {
	t.Parallel()

	// Given G-1 whose build run finished into merge, a wait station for pr_merged, an hour ago
	f := newServer(t)
	insertActivityItem(t, f, "gizmo", "G", 3)
	runID := startActivityRun(t, f, "G", start.Add(-2*time.Hour))
	ended := start.Add(-time.Hour)
	finish := factory.Finish{Summary: "Built.", Short: "built", Outcome: "built", Next: "merge"}
	done := entry(t, factory.KindDone, factory.EndData{At: ended.Format(time.RFC3339), Text: finish.Short}, ended)
	if _, _, _, err := f.store.FinishRunAndMove(t.Context(), runID, done, finish,
		factory.Arrival{Station: finish.Next, Wait: factory.WaitStation{WaitFor: factory.WaitPRMerged, Next: "deploy"}}, ended); err != nil {
		t.Fatalf("finish build: %v", err)
	}

	// When getting the activity
	_, got := getActivity(t, f, nil)

	// Then it answers the hold at merge as a need event at the run's end, beside the move into merge
	var need []activityEventWire
	for _, e := range got.Events {
		if e.Kind == "need" {
			need = append(need, e)
		}
	}
	want := []activityEventWire{{
		At: "2026-12-16T08:00:00Z", Kind: "need", WorkItem: "G-1", Factory: "gizmo", Repo: "acme/widgets",
		IssueNumber: 3, Title: "Work item G", Text: "waits at merge for its PR to be merged",
	}}
	if diff := cmp.Diff(want, need); diff != "" {
		t.Errorf("need events (-want +got):\n%s", diff)
	}
}

func TestActivity_LeavesOutAWorkItemHeldWhileItsChecksRun(t *testing.T) {
	t.Parallel()

	// Given G-1 whose merge run ended an hour ago held for pr_settled, as merge_pr holds it while checks run
	f := newServer(t)
	insertActivityItem(t, f, "gizmo", "G", 3)
	runID := startActivityRun(t, f, "G", start.Add(-2*time.Hour))
	ended := start.Add(-time.Hour)
	finish := factory.Finish{Summary: "Checks run.", Short: "waits for GitHub", Next: "build"}
	done := entry(t, factory.KindDone, factory.EndData{At: ended.Format(time.RFC3339), Text: finish.Short}, ended)
	if _, _, err := f.store.FinishRunAndHold(t.Context(), runID, done, finish, factory.WaitPRSettled, ended); err != nil {
		t.Fatalf("finish held: %v", err)
	}

	// When getting the activity
	_, got := getActivity(t, f, nil)

	// Then no need event tells the hold, as nobody has to act on it
	for _, e := range got.Events {
		if e.Kind == "need" {
			t.Errorf("event %+v, want no need event", e)
		}
	}
}

func TestActivity_InterleavesEveryKindNewestFirst(t *testing.T) {
	t.Parallel()

	// Given a failure four hours ago, a merge two hours ago, a question three hours ago and a move an hour ago, on three
	// work items
	f := newServer(t)
	insertActivityItem(t, f, "gizmo", "G", 3)
	insertActivityItem(t, f, "widget", "W", 4)
	insertActivityItem(t, f, "gizmo", "Q", 5)
	failActivityRun(t, f, "G", start.Add(-4*time.Hour))
	setActivityPR(t, f, "G", 42, start.Add(-4*time.Hour))
	mergeActivityPR(t, f, 42, start.Add(-2*time.Hour))
	askActivityQuestion(t, f, "Q", "Which label?", start.Add(-3*time.Hour))
	finishActivityRun(t, f, "W", "review", start.Add(-time.Hour))

	// When getting the activity
	_, got := getActivity(t, f, nil)

	// Then it answers the move, the merge, the question and the failure, in that order
	var kinds []string
	for _, e := range got.Events {
		kinds = append(kinds, e.At+" "+e.Kind)
	}
	want := []string{
		"2026-12-16T08:00:00Z moved", "2026-12-16T07:00:00Z merged", "2026-12-16T06:00:00Z need",
		"2026-12-16T05:00:00Z fail",
	}
	if diff := cmp.Diff(want, kinds); diff != "" || got.More {
		t.Errorf("events (-want +got):\n%s more = %v", diff, got.More)
	}
}

func TestActivity_CutsTheOldestEventsAcrossKindsAtTheCap(t *testing.T) {
	t.Parallel()

	// Given a question older than all, then two fewer failures than the cap a minute apart, then a merge newer than all
	f := newServer(t)
	insertActivityItem(t, f, "gizmo", "G", 3)
	insertActivityItem(t, f, "gizmo", "Q", 5)
	oldest := start.Add(-time.Duration(activity.Limit+1) * time.Minute)
	askActivityQuestion(t, f, "Q", "Which label?", oldest)
	for i := range activity.Limit - 1 {
		failActivityRun(t, f, "G", oldest.Add(time.Duration(i+1)*time.Minute))
	}
	setActivityPR(t, f, "G", 42, oldest)
	mergeActivityPR(t, f, 42, start)

	// When getting the activity
	_, got := getActivity(t, f, nil)

	// Then it answers the cap's number of events, the merge first, the question cut, and more
	if len(got.Events) != activity.Limit || !got.More {
		t.Fatalf("events = %d, more = %v; want %d and true", len(got.Events), got.More, activity.Limit)
	}
	if first := got.Events[0].Kind; first != "merged" {
		t.Errorf("first event is %s, want the merge", first)
	}
	for _, e := range got.Events {
		if e.Kind == "need" {
			t.Errorf("the question at %s is answered, want it cut", e.At)
		}
	}
}
