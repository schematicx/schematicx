package engine_test

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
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
)

// Recreates the pr_merged cases of WaitingTest and the restart case of FailureHandlingTest of the old engine at
// 723c29a5.

// prGitHub is a fake GitHub holding one PR, #12 of acme/widgets, open until it is closed or merged; with status set
// it answers every request with that status instead.
type prGitHub struct {
	mu        sync.Mutex
	state     string
	merged    bool
	status    int
	additions int
	// whileReading, when set, runs while a PR read is answered, before the answer is sent.
	whileReading func()
}

func (g *prGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if g.whileReading != nil {
		g.whileReading()
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.status != 0 {
		http.Error(w, "fault", g.status)
		return
	}
	if r.Method != http.MethodGet || r.URL.Path != "/repos/acme/widgets/pulls/12" {
		http.NotFound(w, r)
		return
	}
	pr := ghPull(12, g.state, g.merged)
	pr["head"] = map[string]any{"sha": "abc123"}
	pr["title"], pr["additions"], pr["deletions"] = "Label the button", g.additions, 38
	_ = json.NewEncoder(w).Encode(pr)
}

func (g *prGitHub) set(state string, merged bool, status int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.state, g.merged, g.status = state, merged, status
}

// waitFixture is G-1 at station review, which waits for pr_merged and leads to deploy, then end; G-1 has PR #12 when
// withPR is set, and the engine reads the fake GitHub gh and logs into the returned buffer.
func waitFixture(t *testing.T, gh *prGitHub, withPR bool) (fixture, *bytes.Buffer) {
	t.Helper()
	f := newFixture(t, "")
	review := station("review", to("deploy"))
	review.WaitsFor = factory.WaitPRMerged
	withStations(t, f, review, station("deploy", to(factory.End)))
	if withPR {
		setPR(t, f, 12)
	}
	gh.set("open", false, 0)
	f.engine.Pulls = githubClient(t, gh)
	var logs bytes.Buffer
	f.engine.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	return f, &logs
}

func githubClient(t *testing.T, gh http.Handler) *github.Client {
	t.Helper()
	server := httptest.NewServer(gh)
	t.Cleanup(server.Close)
	return &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t")}
}

// setPR records PR number as G-1's in SQL.
func setPR(t *testing.T, f fixture, number int) {
	t.Helper()
	db, err := sql.Open("sqlite", rawDSN(f.dbPath))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(t.Context(), "UPDATE work_items SET pr_number = ?, pr_url = ? WHERE number = 1",
		number, "https://github.com/acme/widgets/pull/12"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), `INSERT OR REPLACE INTO ticket_pull_requests (work_item_id, number, url)
		SELECT id, pr_number, pr_url FROM work_items WHERE number = 1`); err != nil {
		t.Fatal(err)
	}
}

// finishHeld runs G-1's agent at review, which finishes, so G-1 is held there.
func finishHeld(t *testing.T, f fixture) {
	t.Helper()
	scriptedClaude(t, f.engine, "finish_ok", "finish_ok")
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
}

func checkWaits(t *testing.T, r *engine.Engine) {
	t.Helper()
	if err := r.CheckWaits(t.Context()); err != nil {
		t.Fatalf("CheckWaits: %v", err)
	}
}

// assertHeld fails unless G-1 is at review with its one run done and waiting for pr_merged.
func assertHeld(t *testing.T, f fixture) {
	t.Helper()
	d := detail(t, f.store)
	want := []visit{{Station: "review", Number: 1, Status: factory.RunDone, Next: "deploy"}}
	if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
	if d.Item.Station != "review" || d.WaitFor != factory.WaitPRMerged {
		t.Errorf("G-1 at %q waiting for %q, want review waiting for pr_merged", d.Item.Station, d.WaitFor)
	}
}

func TestRunOnce_HoldsTheWorkItemAtAPRMergedStationWhenItsAgentFinishes(t *testing.T) {
	t.Parallel()

	// Given G-1 with PR #12 at review, which waits for pr_merged, a claude that finishes, a labeler and a subscriber
	f, _ := waitFixture(t, &prGitHub{}, true)
	labels := &fakeLabeler{}
	labelWith(t, f, labels, nil)
	f.engine.Events = &engine.Events{}
	events, unsubscribe := f.engine.Events.Subscribe("G-1")
	defer unsubscribe()

	// When the engine runs once
	finishHeld(t, f)

	// Then G-1 stays at review with its run done and waiting, no label changed, and the done entry was published
	// before the waiting status
	assertHeld(t, f)
	if got := labels.recorded(); len(got) != 0 {
		t.Errorf("label calls = %v, want none", got)
	}
	var last []string
	for len(events) > 0 {
		e := <-events
		if e.Entry != nil {
			last = append(last, e.Entry.Kind)
		} else {
			last = append(last, string(e.Status))
		}
	}
	if len(last) < 2 || !cmp.Equal(last[len(last)-2:], []string{factory.KindDone, string(factory.RunWaiting)}) {
		t.Errorf("events = %v, want them to end with done, waiting", last)
	}
}

func TestCheckWaits_KeepsWaitingWhileThePRIsOpen(t *testing.T) {
	t.Parallel()

	// Given G-1 held at review and its PR #12 open
	f, _ := waitFixture(t, &prGitHub{}, true)
	finishHeld(t, f)

	// When the waits are checked
	checkWaits(t, f.engine)

	// Then G-1 is still held at review
	assertHeld(t, f)
}

func TestCheckWaits_RecordsThePRsTitleAndChangedLinesAsGitHubGivesThem(t *testing.T) {
	t.Parallel()

	// Given G-1 held at review and its PR #12 open, titled Label the button, after a push to 220 added lines
	f, _ := waitFixture(t, &prGitHub{additions: 220}, true)
	finishHeld(t, f)

	// When the waits are checked
	checkWaits(t, f.engine)

	// Then G-1's PR has the title and the line counts GitHub gave
	pr := detail(t, f.store).PR
	if pr == nil || pr.Title != "Label the button" || pr.Additions == nil || *pr.Additions != 220 ||
		pr.Deletions == nil || *pr.Deletions != 38 {
		t.Errorf("PR = %+v, want title Label the button, 220 additions and 38 deletions", pr)
	}
}

func TestCheckWaits_PublishesTheMergedEventThenMovesToTheExitWithAQueuedRun(t *testing.T) {
	t.Parallel()

	// Given G-1 held at review after a pass that saw PR #12 open, then PR #12 merged, a labeler and a subscriber
	gh := &prGitHub{}
	f, _ := waitFixture(t, gh, true)
	finishHeld(t, f)
	checkWaits(t, f.engine)
	gh.set("closed", true, 0)
	labels := &fakeLabeler{}
	labelWith(t, f, labels, nil)
	f.engine.Events = &engine.Events{}
	events, unsubscribe := f.engine.Events.Subscribe("G-1")
	defer unsubscribe()

	// When the waits are checked
	checkWaits(t, f.engine)

	// Then the merged event entry of PR #12 is published, then the move to deploy at a higher seq; G-1 is at deploy
	// with a queued run there, and its label moved from review to deploy
	entry := <-events
	if entry.Entry == nil || entry.Entry.Kind != factory.KindEvent {
		t.Fatalf("first event = %+v, want the event entry", entry)
	}
	var data map[string]any
	if err := json.Unmarshal(entry.Entry.Data, &data); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(map[string]any{"event": "merged", "pr": 12.0, "at": now.UTC().Format(time.RFC3339)}, data); diff != "" {
		t.Errorf("event data (-want +got):\n%s", diff)
	}
	moved := <-events
	if diff := cmp.Diff(&factory.Move{Station: "deploy", Number: 1}, moved.Moved); diff != "" || moved.Seq <= entry.Seq {
		t.Errorf("second event at seq %d after %d; move (-want +got):\n%s", moved.Seq, entry.Seq, diff)
	}
	d := detail(t, f.store)
	if d.Item.Station != "deploy" || d.Run.Station != "deploy" || d.Run.Status != factory.RunQueued || d.WaitFor != "" {
		t.Errorf("G-1 at %q waiting for %q, latest run %+v; want deploy, not waiting, a queued run there",
			d.Item.Station, d.WaitFor, d.Run)
	}
	want := []string{"add factory:deploy to acme/widgets#7", "remove factory:review from acme/widgets#7"}
	if diff := cmp.Diff(want, labels.recorded()); diff != "" {
		t.Errorf("label calls (-want +got):\n%s", diff)
	}
}

func TestCheckWaits_KeepsWaitingOnAPRClosedWithoutMergingAndLogsEachPass(t *testing.T) {
	t.Parallel()

	// Given G-1 held at review and its PR #12 closed without merging
	gh := &prGitHub{}
	f, logs := waitFixture(t, gh, true)
	finishHeld(t, f)
	gh.set("closed", false, 0)

	// When the waits are checked three times
	for range 3 {
		checkWaits(t, f.engine)
	}

	// Then G-1 is still held at review, and each pass logged the closed PR with the work item
	assertHeld(t, f)
	if n := strings.Count(logs.String(), "closed without merging"); n != 3 {
		t.Errorf("log has %d lines on the closed PR, want 3:\n%s", n, logs)
	}
	if !strings.Contains(logs.String(), "work_item=G-1") || !strings.Contains(logs.String(), "pr=12") {
		t.Errorf("log %q does not name work item G-1 and PR 12", logs)
	}
}

func TestCheckWaits_KeepsWaitingWhenGitHubFailsAndSettlesOnTheNextPass(t *testing.T) {
	t.Parallel()

	// Given G-1 held at review, its PR #12 merged, and GitHub answering 500
	gh := &prGitHub{}
	f, logs := waitFixture(t, gh, true)
	finishHeld(t, f)
	gh.set("closed", true, http.StatusInternalServerError)

	// When the waits are checked, then GitHub answers again and they are checked once more
	checkWaits(t, f.engine)
	heldAfterFailure := detail(t, f.store).Item.Station
	gh.set("closed", true, 0)
	checkWaits(t, f.engine)

	// Then the failing pass left G-1 at review and logged it, and the next moved it to deploy
	if heldAfterFailure != "review" || !strings.Contains(logs.String(), "work_item=G-1") {
		t.Errorf("after the failing pass G-1 at %q, log %q; want review and a line naming G-1", heldAfterFailure, logs)
	}
	if d := detail(t, f.store); d.Item.Station != "deploy" {
		t.Errorf("G-1 at %q, want deploy", d.Item.Station)
	}
}

func TestCheckWaits_ARestartedEngineSettlesAWaitStoredBeforeTheRestart(t *testing.T) {
	t.Parallel()

	// Given G-1 held at review by one engine, and its PR #12 merged
	gh := &prGitHub{}
	f, _ := waitFixture(t, gh, true)
	finishHeld(t, f)
	gh.set("closed", true, 0)

	// When a new engine on a newly opened store of the same database recovers and checks the waits once
	s, err := sqlite.Open(t.Context(), f.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	restarted := &engine.Engine{
		Store: s, Definition: f.engine.Definition, Repos: f.engine.Repos,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: f.engine.Now, Pulls: githubClient(t, gh),
		Remote: f.engine.Remote,
	}
	restartJobs(t, f, restarted, config.DefaultMaxWorking)
	if err := restarted.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	checkWaits(t, restarted)

	// Then G-1 is at deploy with a queued run there
	want := []visit{
		{Station: "review", Number: 1, Status: factory.RunDone, Next: "deploy"},
		{Station: "deploy", Number: 1, Status: factory.RunQueued},
	}
	if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
}

func TestFinish_RefusesToLeaveAPRMergedStationWhenTheWorkItemHasNoPR(t *testing.T) {
	t.Parallel()

	// Given G-1 without a PR at review, which waits for pr_merged, and a claude that calls finish, then gives up
	f, _ := waitFixture(t, &prGitHub{}, false)
	out := filepath.Join(t.TempDir(), "answer")
	fakeClaudeStream(t, f.engine, "success.jsonl", "finish '{\"summary\":\"Reviewed.\",\"short\":\"reviewed\"}' '"+out+"'")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then finish answered the refusal naming the station and its wait, and G-1 was not held
	answer := readToolAnswer(t, out)
	want := "cannot leave Review yet: it waits for pr_merged and the work item has no PR"
	if !answer.IsError || answer.Content[0].Text != want {
		t.Errorf("answer = %+v, want the error %q", answer, want)
	}
	if d := detail(t, f.store); d.WaitFor != "" {
		t.Errorf("G-1 waits for %q, want nothing", d.WaitFor)
	}
}

func TestRunOnce_AnExitBackToAPRMergedStationMovesAtOnce(t *testing.T) {
	t.Parallel()

	// Given G-1 with PR #12 at review, which waits for pr_merged and whose outcome again leads back to review and
	// done to end, and a claude that finishes with again, then with done
	f := newFixture(t, "")
	review := factory.Station{
		Name: "review", WaitsFor: factory.WaitPRMerged,
		Next: factory.Next{Outcomes: map[string]string{"again": "review", "done": factory.End}},
	}
	withStations(t, f, review)
	setPR(t, f, 12)
	scriptedClaude(t, f.engine, `finish '{"outcome":"again","summary":"Again.","short":"again"}'`,
		`finish '{"outcome":"done","summary":"Done.","short":"done"}'`)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the finish with again moved G-1 back to review at once, where a second agent ran
	want := []visit{
		{Station: "review", Number: 1, Status: factory.RunDone, Outcome: "again", Next: "review"},
		{Station: "review", Number: 2, Status: factory.RunDone, Outcome: "done", Next: factory.End},
	}
	if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
}

func TestCheckWaits_KeepsAWaitThatIsOverHeldWhilePausedAndSettlesItAfterResume(t *testing.T) {
	t.Parallel()

	// Given G-1 held at review, its PR #12 merged, and the engine paused
	gh := &prGitHub{}
	f, _ := waitFixture(t, gh, true)
	finishHeld(t, f)
	gh.set("closed", true, 0)
	if err := f.engine.Pause(t.Context(), now, "ops", "updating"); err != nil {
		t.Fatal(err)
	}

	// When the waits are checked while paused, then again after Resume
	checkWaits(t, f.engine)
	heldWhilePaused := detail(t, f.store)
	if _, err := f.engine.Resume(t.Context(), now, "ops", "updated"); err != nil {
		t.Fatal(err)
	}
	checkWaits(t, f.engine)

	// Then the paused check left G-1 waiting at review, and the check after resume moved it to deploy
	if heldWhilePaused.Item.Station != "review" || heldWhilePaused.WaitFor != factory.WaitPRMerged {
		t.Errorf("while paused G-1 at %q waiting for %q, want review waiting for pr_merged",
			heldWhilePaused.Item.Station, heldWhilePaused.WaitFor)
	}
	if d := detail(t, f.store); d.Item.Station != "deploy" {
		t.Errorf("after resume G-1 at %q, want deploy", d.Item.Station)
	}
}

func TestCheckWaits_KeepsAWaitHeldWhenThePauseComesDuringItsPRRead(t *testing.T) {
	t.Parallel()

	// Given G-1 held at review, its PR #12 merged, and a GitHub that pauses the engine while it answers the PR read
	gh := &prGitHub{}
	f, _ := waitFixture(t, gh, true)
	finishHeld(t, f)
	gh.set("closed", true, 0)
	gh.whileReading = func() {
		if _, paused := f.engine.Paused(); !paused {
			if err := f.engine.Pause(t.Context(), now, "ops", "updating"); err != nil {
				t.Errorf("Pause: %v", err)
			}
		}
	}

	// When the waits are checked
	checkWaits(t, f.engine)

	// Then G-1 still waits at review for its PR to merge
	if d := detail(t, f.store); d.Item.Station != "review" || d.WaitFor != factory.WaitPRMerged {
		t.Errorf("G-1 at %q waiting for %q, want review waiting for pr_merged", d.Item.Station, d.WaitFor)
	}
}
