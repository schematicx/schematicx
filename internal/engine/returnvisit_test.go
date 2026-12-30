package engine_test

import (
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/sqlite"
)

// The session the recorded success stream names.
const recordedSession = "5f2c9a3e-1b7d-4c1e-9a0b-2f6d8e4c7a10"

// claudeStart is what one start of the fake claude got: its -p prompt and its --resume session.
type claudeStart struct {
	prompt string
	resume string
}

// recordedClaude puts a claude on PATH whose nth start runs the nth script, then prints the recorded successful stream.
// It returns a reader of the prompt and session each start got.
func recordedClaude(t *testing.T, eng *engine.Engine, scripts ...string) func() []claudeStart {
	t.Helper()
	prompts, resumes := t.TempDir(), t.TempDir()
	var cases strings.Builder
	for i, s := range scripts {
		cases.WriteString(strconv.Itoa(i+1) + ")\n" + s + "\n;;\n")
	}
	fakeClaudeScript(t, eng, `n=$(( $(ls '`+prompts+`' | wc -l) + 1 ))
printf '%s' "$prompt" > '`+prompts+`/'$n
printf '%s' "$resume" > '`+resumes+`/'$n
case $n in
`+cases.String()+`esac
cat '`+testdataPath(t, "success.jsonl")+`'`)
	return func() []claudeStart {
		t.Helper()
		files, err := os.ReadDir(prompts)
		if err != nil {
			t.Fatal(err)
		}
		starts := make([]claudeStart, len(files))
		for i := range files {
			name := strconv.Itoa(i + 1)
			prompt, err := os.ReadFile(filepath.Join(prompts, name))
			if err != nil {
				t.Fatal(err)
			}
			resume, err := os.ReadFile(filepath.Join(resumes, name))
			if err != nil {
				t.Fatal(err)
			}
			starts[i] = claudeStart{prompt: string(prompt), resume: string(resume)}
		}
		return starts
	}
}

// buildAndReview makes f's factory build → review, whose review passes to end or sends changes back to build, with
// build's context set to buildContext.
func buildAndReview(t *testing.T, f fixture, buildContext string) {
	t.Helper()
	build := station("build", to("review"))
	build.Context = buildContext
	withStations(t, f, build,
		station("review", factory.Next{Outcomes: map[string]string{"pass": factory.End, "changes": "build"}}))
}

// execSQL runs query on f's database.
func execSQL(t *testing.T, f fixture, query string, args ...any) {
	t.Helper()
	db, err := sql.Open("sqlite", rawDSN(f.dbPath))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(t.Context(), query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

type storedRun struct {
	Station      string
	TokenHash    string
	InputTokens  int64
	OutputTokens int64
}

// storedRuns reads G-1's runs, oldest first, from SQL.
func storedRuns(t *testing.T, f fixture) []storedRun {
	t.Helper()
	db, err := sql.Open("sqlite", rawDSN(f.dbPath))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	rows, err := db.QueryContext(t.Context(), `SELECT runs.station, runs.mcp_token_hash, runs.input_tokens,
    runs.output_tokens FROM runs JOIN work_items ON work_items.id = runs.work_item_id
WHERE work_items.number = 1 ORDER BY runs.id`)
	if err != nil {
		t.Fatalf("read runs: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var runs []storedRun
	for rows.Next() {
		var r storedRun
		if err := rows.Scan(&r.Station, &r.TokenHash, &r.InputTokens, &r.OutputTokens); err != nil {
			t.Fatalf("scan run: %v", err)
		}
		runs = append(runs, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read runs: %v", err)
	}
	return runs
}

// sentBackOnce is the scripts of build, a review that asks for changes, build again, and a review that passes.
func sentBackOnce() []string {
	return []string{"finish_ok", finishWith("changes"), "finish_ok", finishWith("pass")}
}

func TestRunOnce_AReturnVisitToAResumeStationResumesItsLastSessionWithTheHandoffAndFinishSection(t *testing.T) {
	t.Parallel()

	// Given G-1 at a context: resume build station whose review sends it back once
	f := newFixture(t, "")
	buildAndReview(t, f, "resume")
	starts := recordedClaude(t, f.engine, sentBackOnce()...)

	// When the engine runs once
	runOnce(t, f.engine)

	// Then the second build start resumes the first build's session with the review's handoff and build's finish
	// section, without build's prompt
	got := starts()
	if len(got) != 4 {
		t.Fatalf("claude started %d times, want 4", len(got))
	}
	second := got[2]
	if second.resume != recordedSession {
		t.Errorf("second build's --resume = %q, want %q", second.resume, recordedSession)
	}
	for _, want := range []string{"<handoff>", "The previous agent, at Review", "## How to finish"} {
		if !strings.Contains(second.prompt, want) {
			t.Errorf("second build's prompt lacks %q:\n%s", want, second.prompt)
		}
	}
	if strings.Contains(second.prompt, "At station build.") {
		t.Errorf("second build's prompt holds the station's prompt:\n%s", second.prompt)
	}
}

func TestRunOnce_AResumedReturnVisitLeavesTheIssueOutWhenItDidNotChange(t *testing.T) {
	t.Parallel()

	// Given G-1 at a context: resume build station whose review sends it back once, its issue unchanged
	f := newFixture(t, "")
	buildAndReview(t, f, "resume")
	starts := recordedClaude(t, f.engine, sentBackOnce()...)

	// When the engine runs once
	runOnce(t, f.engine)

	// Then the second build's prompt holds no issue text
	second := starts()[2]
	if strings.Contains(second.prompt, "Label the button") || strings.Contains(second.prompt, "no label") {
		t.Errorf("second build's prompt holds the unchanged issue:\n%s", second.prompt)
	}
}

func TestRunOnce_AResumedReturnVisitHoldsTheIssueWhenItsBodyChanged(t *testing.T) {
	t.Parallel()

	// Given G-1 at a context: resume build station that finished, a review that failed, and the issue body then
	// edited before the review was retried
	f := newFixture(t, "")
	buildAndReview(t, f, "resume")
	starts := recordedClaude(t, f.engine, "finish_ok", "exit 1", finishWith("changes"), "finish_ok", finishWith("pass"))
	runOnce(t, f.engine)
	execSQL(t, f, "UPDATE work_items SET body = ? WHERE number = 1", "Use the label Save, as decided.")
	if err := f.engine.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}

	// When the engine runs once more and the review sends G-1 back
	runOnce(t, f.engine)

	// Then the resumed build's prompt holds the new issue text
	got := starts()
	if len(got) != 5 {
		t.Fatalf("claude started %d times, want 5", len(got))
	}
	resumed := got[3]
	if resumed.resume != recordedSession {
		t.Errorf("second build's --resume = %q, want %q", resumed.resume, recordedSession)
	}
	if !strings.Contains(resumed.prompt, "# Label the button\n\nUse the label Save, as decided.") {
		t.Errorf("second build's prompt lacks the new issue text:\n%s", resumed.prompt)
	}
}

func TestRunOnce_AFirstVisitToAResumeStationStartsFreshWithTheFullPrompt(t *testing.T) {
	t.Parallel()

	// Given G-1 at a context: resume build station it never visited
	f := newFixture(t, "")
	buildAndReview(t, f, "resume")
	starts := recordedClaude(t, f.engine, "finish_ok", finishWith("pass"))

	// When the engine runs once
	runOnce(t, f.engine)

	// Then build's claude got no --resume and the station's prompt, the issue and the finish section
	first := starts()[0]
	if first.resume != "" {
		t.Errorf("first build's --resume = %q, want none", first.resume)
	}
	for _, want := range []string{"At station build.", "# Label the button", "## How to finish"} {
		if !strings.Contains(first.prompt, want) {
			t.Errorf("first build's prompt lacks %q:\n%s", want, first.prompt)
		}
	}
}

func TestRunOnce_AReturnVisitToAFreshStationStartsFreshWithTheFullPrompt(t *testing.T) {
	t.Parallel()

	for _, context := range []string{"fresh", ""} {
		t.Run("context "+context, func(t *testing.T) {
			// Given G-1 at a build station with this context whose review sends it back once
			f := newFixture(t, "")
			buildAndReview(t, f, context)
			starts := recordedClaude(t, f.engine, sentBackOnce()...)

			// When the engine runs once
			runOnce(t, f.engine)

			// Then the second build's claude got no --resume and the full prompt
			second := starts()[2]
			if second.resume != "" {
				t.Errorf("second build's --resume = %q, want none", second.resume)
			}
			for _, want := range []string{"At station build.", "# Label the button", "<handoff>", "## How to finish"} {
				if !strings.Contains(second.prompt, want) {
					t.Errorf("second build's prompt lacks %q:\n%s", want, second.prompt)
				}
			}
		})
	}
}

func TestRunOnce_AResumedReturnVisitGetsAFreshTokenTheBranchHeadAndOnlyItsOwnUsage(t *testing.T) {
	t.Parallel()

	// Given G-1 at a context: resume build station, a review that commits a file on the branch and sends it back,
	// and a second build that copies the file out and reports usage of its own
	f := newFixture(t, "")
	buildAndReview(t, f, "resume")
	seen := filepath.Join(t.TempDir(), "seen")
	stream := filepath.Join(t.TempDir(), "own.jsonl")
	ownStream := `{"type":"system","subtype":"init","session_id":"` + recordedSession + `"}
{"type":"result","subtype":"success","is_error":false,"num_turns":1,"result":"Done.","session_id":"` +
		recordedSession + `","usage":{"input_tokens":7,"output_tokens":3}}
`
	if err := os.WriteFile(stream, []byte(ownStream), 0o600); err != nil {
		t.Fatal(err)
	}
	recordedClaude(t, f.engine, "finish_ok",
		"echo from-review > review.txt && git add review.txt && "+
			"git -c user.name=test -c user.email=test commit --quiet -m review || exit 1\n"+finishWith("changes"),
		"cp review.txt '"+seen+"'\nfinish_ok\ncat '"+stream+"'\nexit 0",
		finishWith("pass"))

	// When the engine runs once
	runOnce(t, f.engine)

	// Then the second build found the review's commit, stored a token hash of its own and only its own usage
	if raw, err := os.ReadFile(seen); err != nil || string(raw) != "from-review\n" {
		t.Errorf("second build saw %q, %v; want from-review", raw, err)
	}
	runs := storedRuns(t, f)
	if len(runs) != 4 {
		t.Fatalf("G-1 has %d runs, want 4", len(runs))
	}
	first, second := runs[0], runs[2]
	if second.TokenHash == "" || second.TokenHash == first.TokenHash {
		t.Errorf("second build's token hash = %q, first's %q; want a different one", second.TokenHash, first.TokenHash)
	}
	if second.InputTokens != 7 || second.OutputTokens != 3 {
		t.Errorf("second build's tokens = %d in, %d out; want 7 and 3", second.InputTokens, second.OutputTokens)
	}
}

func TestRetry_AFailedReturnVisitAtAResumeStationStartsFreshAsBefore(t *testing.T) {
	t.Parallel()

	// Given G-1 at a context: resume build station whose review sent it back, and whose return visit failed in the
	// resumed session
	f := newFixture(t, "")
	buildAndReview(t, f, "resume")
	failsInSession := "sed -n 1p '" + testdataPath(t, "success.jsonl") + "'\nexit 1"
	starts := recordedClaude(t, f.engine, "finish_ok", finishWith("changes"), failsInSession, "finish_ok", finishWith("pass"))
	runOnce(t, f.engine)

	// When the return visit is retried and the engine runs once more
	if err := f.engine.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	runOnce(t, f.engine)

	// Then the retry's claude got no --resume and the full prompt, as a Retry gets
	got := starts()
	if len(got) != 5 {
		t.Fatalf("claude started %d times, want 5", len(got))
	}
	retry := got[3]
	if retry.resume != "" {
		t.Errorf("retry's --resume = %q, want none", retry.resume)
	}
	for _, want := range []string{"At station build.", "# Label the button", "## How to finish"} {
		if !strings.Contains(retry.prompt, want) {
			t.Errorf("retry's prompt lacks %q:\n%s", want, retry.prompt)
		}
	}
}

func TestRunOnce_AThirdVisitToAResumeStationResumesTheSecondVisitsSession(t *testing.T) {
	t.Parallel()

	// Given G-1 at a context: resume build station whose review sends it back twice, and a second build whose
	// resumed claude names a session of its own
	f := newFixture(t, "")
	buildAndReview(t, f, "resume")
	const secondSession = "9a1d4c7e-3b2f-4e8a-b6c0-7d5e1f2a3b49"
	stream := filepath.Join(t.TempDir(), "second.jsonl")
	secondStream := `{"type":"system","subtype":"init","session_id":"` + secondSession + `"}
{"type":"result","subtype":"success","is_error":false,"num_turns":1,"result":"Done.","session_id":"` +
		secondSession + `","usage":{"input_tokens":1,"output_tokens":1}}
`
	if err := os.WriteFile(stream, []byte(secondStream), 0o600); err != nil {
		t.Fatal(err)
	}
	starts := recordedClaude(t, f.engine, "finish_ok", finishWith("changes"), "finish_ok\ncat '"+stream+"'\nexit 0",
		finishWith("changes"), "finish_ok", finishWith("pass"))

	// When the engine runs once
	runOnce(t, f.engine)

	// Then the third build resumes the second build's session
	got := starts()
	if len(got) != 6 {
		t.Fatalf("claude started %d times, want 6", len(got))
	}
	if third := got[4]; third.resume != secondSession {
		t.Errorf("third build's --resume = %q, want %q", third.resume, secondSession)
	}
}

func TestReply_ResumesTheSessionOfAResumedReturnVisitThatAskedThePerson(t *testing.T) {
	t.Parallel()

	// Given G-1 at a context: resume build station listing ask_person, whose review sent it back, and whose resumed
	// return visit asked the person and waits
	f := newFixture(t, "")
	build := station("build", to("review"))
	build.Context = "resume"
	build.Tools = []factory.Tool{{Name: "ask_person"}}
	withStations(t, f, build,
		station("review", factory.Next{Outcomes: map[string]string{"pass": factory.End, "changes": "build"}}))
	starts := recordedClaude(t, f.engine, "finish_ok", finishWith("changes"), `tool ask_person '{"question":"Which colour?"}'`,
		"finish_ok", finishWith("pass"))
	runOnce(t, f.engine)

	// When the person replies to build 2 and the engine runs once more
	if err := f.engine.Reply(t.Context(), "G", 1, "build", 2, "Blue.", nil); err != nil {
		t.Fatalf("Reply: %v", err)
	}
	runOnce(t, f.engine)

	// Then the reply resumes the return visit's session and build 2 ends done
	got := starts()
	if len(got) < 4 {
		t.Fatalf("claude started %d times, want at least 4", len(got))
	}
	if reply := got[3]; reply.resume != recordedSession || !strings.Contains(reply.prompt, "<person_reply>") {
		t.Errorf("reply's start = %+v, want --resume %s with the person's reply", reply, recordedSession)
	}
	build2, err := f.store.AgentRun(t.Context(), "G", 1, "build", 2)
	if err != nil {
		t.Fatalf("read build 2: %v", err)
	}
	if build2.Run.Status != factory.RunDone {
		t.Errorf("build 2 = %+v, want done", build2.Run)
	}
}

func TestRunOnce_AStationThatSendsTheWorkItemBackToItselfResumesItsLastSession(t *testing.T) {
	t.Parallel()

	// Given G-1 at a context: resume build station whose exit "again" leads back to build, and a build that takes it
	// once
	f := newFixture(t, "")
	build := station("build", factory.Next{Outcomes: map[string]string{"again": "build", "done": factory.End}})
	build.Context = "resume"
	withStations(t, f, build)
	starts := recordedClaude(t, f.engine, finishWith("again"), finishWith("done"))

	// When the engine runs once
	runOnce(t, f.engine)

	// Then the second build resumes the first build's session
	got := starts()
	if len(got) != 2 {
		t.Fatalf("claude started %d times, want 2", len(got))
	}
	if second := got[1]; second.resume != recordedSession {
		t.Errorf("second build's --resume = %q, want %q", second.resume, recordedSession)
	}
}

// buildTwiceThenFailingReview runs G-1 at a context: resume build through build, changes, build and a failing review,
// sets the second build's run with update, retries the review and lets it send G-1 back to a third build. It returns
// the claude starts.
func buildTwiceThenFailingReview(t *testing.T, update string) []claudeStart {
	t.Helper()
	f := newFixture(t, "")
	buildAndReview(t, f, "resume")
	starts := recordedClaude(t, f.engine, "finish_ok", finishWith("changes"), "finish_ok", "exit 1", finishWith("changes"),
		"finish_ok", finishWith("pass"))
	runOnce(t, f.engine)
	execSQL(t, f, "UPDATE runs SET "+update+
		" WHERE id = (SELECT id FROM runs WHERE station = 'build' ORDER BY id LIMIT 1 OFFSET 1)")
	if err := f.engine.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	runOnce(t, f.engine)
	got := starts()
	if len(got) != 7 {
		t.Fatalf("claude started %d times, want 7", len(got))
	}
	return got
}

func TestRunOnce_AThirdVisitStartsFreshWhenTheSecondVisitRanOnAnotherProvider(t *testing.T) {
	t.Parallel()

	// Given G-1's first build on claude, its second build recorded as a codex run, and a review that sends it back
	// When the work item comes back to build a third time
	got := buildTwiceThenFailingReview(t, "provider = 'codex'")

	// Then the third build starts a fresh session instead of the first build's
	if third := got[5]; third.resume != "" {
		t.Errorf("third build's --resume = %q, want none", third.resume)
	}
}

func TestRunOnce_AThirdVisitStartsFreshWhenTheSecondVisitStoredNoSession(t *testing.T) {
	t.Parallel()

	// Given G-1's first build with a session, its second build without one, and a review that sends it back
	// When the work item comes back to build a third time
	got := buildTwiceThenFailingReview(t, "session_id = ''")

	// Then the third build starts a fresh session instead of the first build's
	if third := got[5]; third.resume != "" {
		t.Errorf("third build's --resume = %q, want none", third.resume)
	}
}

const (
	changedBuildPrompt = "At station build, with tests first."
	replacesEarlier    = "They replace the instructions you got earlier in this session"
)

// newFixtureWithChangedBuildPrompt is a fixture whose build prompt becomes changedBuildPrompt each time a return visit
// finds an earlier session, as a reload landing between that lookup and the run's start would.
func newFixtureWithChangedBuildPrompt(t *testing.T) fixture {
	t.Helper()
	var f fixture
	f = newFixtureWithStore(t, "", "The save button has no label.", func(s *sqlite.Store) engine.Store {
		return reloadingStore{Store: s, reload: func() {
			def := *f.engine.Definition.Current()
			fac := def.Factories[0]
			fac.Stations = slices.Clone(fac.Stations)
			fac.Stations[0].Prompt = changedBuildPrompt
			def.Factories = append([]factory.Factory{fac}, def.Factories[1:]...)
			f.engine.Definition = definition.Fixed(def)
		}}
	})
	return f
}

func TestRunOnce_AResumedReturnVisitGetsTheStationsCurrentPromptWhenItChanged(t *testing.T) {
	t.Parallel()

	// Given G-1 at a context: resume build station whose review sends it back once, and build's prompt changed in the
	// definition before the return visit starts
	f := newFixtureWithChangedBuildPrompt(t)
	buildAndReview(t, f, "resume")
	starts := recordedClaude(t, f.engine, sentBackOnce()...)

	// When the engine runs once
	runOnce(t, f.engine)

	// Then the second build resumes the first build's session with the current prompt, saying it replaces the earlier one
	second := starts()[2]
	if second.resume != recordedSession {
		t.Errorf("second build's --resume = %q, want %q", second.resume, recordedSession)
	}
	for _, want := range []string{replacesEarlier, changedBuildPrompt} {
		if !strings.Contains(second.prompt, want) {
			t.Errorf("second build's prompt lacks %q:\n%s", want, second.prompt)
		}
	}
}

func TestRunOnce_AResumedReturnVisitLeavesTheStationPromptOutWhenItDidNotChange(t *testing.T) {
	t.Parallel()

	// Given G-1 at a context: resume build station whose review sends it back once, build's prompt unchanged
	f := newFixture(t, "")
	buildAndReview(t, f, "resume")
	starts := recordedClaude(t, f.engine, sentBackOnce()...)

	// When the engine runs once
	runOnce(t, f.engine)

	// Then the second build resumes the session without the station's prompt
	second := starts()[2]
	if second.resume != recordedSession {
		t.Errorf("second build's --resume = %q, want %q", second.resume, recordedSession)
	}
	if strings.Contains(second.prompt, "At station build.") || strings.Contains(second.prompt, replacesEarlier) {
		t.Errorf("second build's prompt holds the station's prompt:\n%s", second.prompt)
	}
}

func TestRunOnce_AThirdVisitLeavesOutAChangedPromptTheSecondVisitAlreadyGot(t *testing.T) {
	t.Parallel()

	// Given G-1 at a context: resume build station whose review sends it back twice, and build's prompt changed before
	// the second build, which resumed with it
	f := newFixtureWithChangedBuildPrompt(t)
	buildAndReview(t, f, "resume")
	starts := recordedClaude(t, f.engine, "finish_ok", finishWith("changes"), "finish_ok", finishWith("changes"), "finish_ok",
		finishWith("pass"))

	// When the engine runs once
	runOnce(t, f.engine)

	// Then the second build's prompt holds the changed prompt and the third build's does not
	got := starts()
	if len(got) != 6 {
		t.Fatalf("claude started %d times, want 6", len(got))
	}
	if !strings.Contains(got[2].prompt, changedBuildPrompt) {
		t.Errorf("second build's prompt lacks the changed prompt:\n%s", got[2].prompt)
	}
	if third := got[4]; third.resume != recordedSession || strings.Contains(third.prompt, changedBuildPrompt) {
		t.Errorf("third build's start = %+v, want --resume %s without the station's prompt", third, recordedSession)
	}
}

func TestRunOnce_AResumedReturnVisitGetsTheStationsPromptWhenTheEarlierRunsPromptIsUnknown(t *testing.T) {
	t.Parallel()

	// Given G-1 at a context: resume build station that finished, a review that failed, the build run's prompt unknown
	// as for a run from before prompts were stored, and the review retried
	f := newFixture(t, "")
	buildAndReview(t, f, "resume")
	starts := recordedClaude(t, f.engine, "finish_ok", "exit 1", finishWith("changes"), "finish_ok", finishWith("pass"))
	runOnce(t, f.engine)
	execSQL(t, f, "UPDATE runs SET station_prompt = NULL WHERE station = 'build'")
	if err := f.engine.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}

	// When the engine runs once more and the review sends G-1 back
	runOnce(t, f.engine)

	// Then the resumed build's prompt holds the station's prompt, saying it replaces the earlier one
	got := starts()
	if len(got) != 5 {
		t.Fatalf("claude started %d times, want 5", len(got))
	}
	resumed := got[3]
	if resumed.resume != recordedSession {
		t.Errorf("second build's --resume = %q, want %q", resumed.resume, recordedSession)
	}
	for _, want := range []string{replacesEarlier, "At station build."} {
		if !strings.Contains(resumed.prompt, want) {
			t.Errorf("second build's prompt lacks %q:\n%s", want, resumed.prompt)
		}
	}
}

func TestRunOnce_AThirdVisitLeavesTheStationPromptOutAfterTheSecondFellBackToAFreshSession(t *testing.T) {
	t.Parallel()

	// Given G-1 at a context: resume build station whose review sends it back twice, and a claude that refuses to
	// resume the second build's session but finishes in a fresh one
	f := newFixture(t, "")
	buildAndReview(t, f, "resume")
	starts := recordedClaude(t, f.engine, "finish_ok", finishWith("changes"), refusesResume("finish_ok"), "finish_ok",
		finishWith("changes"), "finish_ok", finishWith("pass"))

	// When the engine runs once
	runOnce(t, f.engine)

	// Then the third build resumes the fresh session without the station's prompt
	got := starts()
	if len(got) != 7 {
		t.Fatalf("claude started %d times, want 7", len(got))
	}
	if fresh := got[3]; fresh.resume != "" || !strings.Contains(fresh.prompt, "At station build.") {
		t.Errorf("second build's fallback start = %+v, want a fresh start with the full prompt", fresh)
	}
	if third := got[5]; third.resume != recordedSession || strings.Contains(third.prompt, "At station build.") {
		t.Errorf("third build's start = %+v, want --resume %s without the station's prompt", third, recordedSession)
	}
}
