package engine_test

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/runner"
)

const (
	spawnArgs = `{"station":"review","title":"Review the label","message":"Check that <b> reads well."}`
	// approvedArgs are the finish arguments of a spawned review agent that approves.
	approvedArgs = `{"outcome":"approved","summary":"The label reads well.","short":"approved the label"}`
	spawnedText  = `Spawned an agent at Review for "Review the label" on branch ` + branch +
		`. Go on with your own work; call wait when you need its result.`
)

// withSpawns makes f's factory a build station that may spawn at review and ends, and a review station whose outcomes
// approved and changes lead to end and build, with G-1 waiting at build.
func withSpawns(t *testing.T, f fixture) {
	t.Helper()
	withStations(t, f,
		factory.Station{Name: "build", Next: to(factory.End), Spawns: []string{"review"}},
		factory.Station{Name: "review", Next: factory.Next{
			Outcomes: map[string]string{"approved": factory.End, "changes": "build"},
		}},
	)
}

// spawningClaude puts a claude first on PATH that runs spawned when its prompt holds a spawn message and spawner
// otherwise, then prints the recorded successful stream.
func spawningClaude(t *testing.T, eng *engine.Engine, spawner, spawned string) {
	t.Helper()
	fakeClaudeStream(t, eng, "success.jsonl", "case \"$prompt\" in\n*'<spawn_message>'*)\n"+spawned+"\n;;\n*)\n"+spawner+
		"\n;;\nesac")
}

func runsOfG1(t *testing.T, f fixture) []factory.Run {
	t.Helper()
	runs, err := f.store.Runs(t.Context(), "G", 1)
	if err != nil {
		t.Fatalf("runs of G-1: %v", err)
	}
	return runs
}

func TestSpawn_StartsASpawnedRunAtTheStationThatFinishesDoneWithItsOutcome(t *testing.T) {
	t.Parallel()

	// Given G-1 at build, which may spawn at review, a build agent that spawns a review and finishes, and a review
	// agent that keeps its prompt and finishes approved
	f := newFixture(t, "")
	withSpawns(t, f)
	dir := t.TempDir()
	spawnOut, finishOut, prompt := filepath.Join(dir, "spawn"), filepath.Join(dir, "finish"), filepath.Join(dir, "prompt")
	spawningClaude(t, f.engine,
		"tool spawn '"+spawnArgs+"' '"+spawnOut+"'\nfinish_ok",
		"printf '%s' \"$prompt\" > '"+prompt+"'\nfinish '"+approvedArgs+"' '"+finishOut+"'")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then spawn answers the success text, a review run numbered 1 spawned by Build 1 one level deep with the title ran
	// on a prompt holding the escaped message and no handoff, and it ended done with its outcome
	if answer := readToolAnswer(t, spawnOut); answer.IsError || answer.Content[0].Text != spawnedText {
		t.Errorf("spawn answer = %+v, want %q", answer, spawnedText)
	}
	if answer := readToolAnswer(t, finishOut); answer.IsError ||
		answer.Content[0].Text != "Done. Your result goes back to Build (1)." {
		t.Errorf("spawned finish answer = %+v, want that the result goes back to Build (1)", answer)
	}
	runs := runsOfG1(t, f)
	if len(runs) != 2 {
		t.Fatalf("runs = %+v, want the build run and the spawned review run", runs)
	}
	got := runs[1]
	want := factory.Run{
		Station: "review", Number: 1, Status: factory.RunDone,
		Finish:    factory.Finish{Summary: "The label reads well.", Short: "approved the label", Outcome: "approved"},
		SpawnedBy: &factory.SpawnedBy{RunID: runs[0].ID, Station: "build", Number: 1}, SpawnTitle: "Review the label",
		Depth: 1,
	}
	got = factory.Run{
		Station: got.Station, Number: got.Number, Status: got.Status, Finish: got.Finish, SpawnedBy: got.SpawnedBy,
		SpawnTitle: got.SpawnTitle, Depth: got.Depth,
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("spawned run (-want +got):\n%s", diff)
	}
	data, err := os.ReadFile(prompt)
	if err != nil {
		t.Fatalf("the spawned agent kept no prompt: %v", err)
	}
	block := "<spawn_message>\nCheck that &lt;b&gt; reads well.\n</spawn_message>"
	if text := string(data); !strings.Contains(text, block) || strings.Contains(text, "<handoff>") {
		t.Errorf("spawned prompt = %q, want the block %q and no handoff", text, block)
	}
}

func TestSpawn_LeavesTheWorkItemOnItsMainLineWhileAndAfterTheSpawnRuns(t *testing.T) {
	t.Parallel()

	// Given G-1 at build with a labeler, a build agent that spawns a review and finishes, and a review agent that says
	// it started and waits for the test before it finishes approved
	f := newFixture(t, "")
	withSpawns(t, f)
	labels := &fakeLabeler{}
	labelWith(t, f, labels, nil)
	dir := t.TempDir()
	started, proceed := filepath.Join(dir, "started"), filepath.Join(dir, "proceed")
	for _, fifo := range []string{started, proceed} {
		if out, err := exec.CommandContext(t.Context(), "mkfifo", fifo).CombinedOutput(); err != nil {
			t.Fatalf("mkfifo: %v\n%s", err, out)
		}
	}
	spawningClaude(t, f.engine,
		"tool spawn '"+spawnArgs+"'\nfinish_ok",
		"echo started > '"+started+"'\ncat '"+proceed+"' > /dev/null\nfinish '"+approvedArgs+"'")

	// When the engine runs once, looking at G-1 while the spawned agent runs
	ran := make(chan error, 1)
	go func() { ran <- f.engine.RunOnce(t.Context()) }()
	if _, err := os.ReadFile(started); err != nil {
		t.Fatalf("wait for the spawned agent: %v", err)
	}
	during := detail(t, f.store)
	if err := os.WriteFile(proceed, []byte("go\n"), 0o600); err != nil {
		t.Fatalf("let the spawned agent go on: %v", err)
	}
	if err := <-ran; err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then G-1 stays at build with Build 1 as its run during and after the spawn, and the only label calls are those
	// of Build's own finish
	after := detail(t, f.store)
	for when, d := range map[string]struct {
		station string
		run     *factory.Run
	}{"during": {during.Item.Station, during.Run}, "after": {after.Item.Station, after.Run}} {
		if d.station != "build" || d.run == nil || d.run.Station != "build" || d.run.Number != 1 {
			t.Errorf("%s the spawn, G-1 at %s with run %+v; want at build with Build 1's run", when, d.station, d.run)
		}
	}
	want := []string{
		"add " + github.DoneLabel + " to acme/widgets#7", "remove " + github.StationLabel("build") + " from acme/widgets#7",
	}
	if diff := cmp.Diff(want, labels.recorded()); diff != "" {
		t.Errorf("label calls (-want +got):\n%s", diff)
	}
}

func TestSpawn_RefusesBadArgumentsAndStoresNoRun(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, args, want string
	}{{
		name: "a station outside spawns",
		args: `{"station":"deploy","title":"Ship it","message":"Ship the change."}`,
		want: "deploy is not a station Build may spawn at; choose one of: review, docs.",
	}, {
		name: "a blank title",
		args: `{"station":"review","title":"  ","message":"Check the label."}`,
		want: "title must name the part of the work in a few words.",
	}, {
		name: "a blank message",
		args: `{"station":"review","title":"Review the label","message":" "}`,
		want: "message must tell the spawned agent what to do.",
	}}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Given G-1 at build, which may spawn at review and docs, and a build agent that calls spawn with the
			// arguments and finishes
			f := newFixture(t, "")
			withStations(t, f,
				factory.Station{Name: "build", Next: to(factory.End), Spawns: []string{"review", "docs"}},
				factory.Station{Name: "review", Next: to(factory.End)},
				factory.Station{Name: "docs", Next: to(factory.End)},
			)
			out := filepath.Join(t.TempDir(), "spawn")
			spawningClaude(t, f.engine, "tool spawn '"+tc.args+"' '"+out+"'\nfinish_ok", "finish_ok")

			// When the engine runs once
			if err := f.engine.RunOnce(t.Context()); err != nil {
				t.Fatalf("RunOnce: %v", err)
			}

			// Then spawn answers the refusal as an error and G-1 has only its build run
			if answer := readToolAnswer(t, out); !answer.IsError || answer.Content[0].Text != tc.want {
				t.Errorf("answer = %+v, want the error %q", answer, tc.want)
			}
			if runs := runsOfG1(t, f); len(runs) != 1 || runs[0].Station != "build" {
				t.Errorf("runs = %+v, want only the build run", runs)
			}
		})
	}
}

func TestSpawn_RefusesASubissueThatIsNotASubIssueOfTheTicketAndStoresNoRun(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, subissue, want string
	}{{
		name: "a number of no sub-issue", subissue: "12", want: "#12 is not a sub-issue of #7.",
	}, {
		name: "a negative number", subissue: "-8", want: "subissue must be the number of a sub-issue",
	}, {
		name: "a fraction", subissue: "8.5", want: "subissue must be the number of a sub-issue",
	}, {
		name: "a string", subissue: `"8"`, want: "subissue must be the number of a sub-issue",
	}}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Given issue #7 with open sub-issue #8 and a build agent that spawns implement with the subissue
			f, _ := mergeFixture(t, newSubIssuesGitHub("Add the label"))
			out := filepath.Join(t.TempDir(), "spawn")
			args := `{"station":"implement","title":"Build it","message":"Build it.","subissue":` + tc.subissue + `}`
			spawningClaude(t, f.engine, "tool spawn '"+args+"' '"+out+"'\nfinish_ok", "finish_ok")

			// When the engine runs once
			if err := f.engine.RunOnce(t.Context()); err != nil {
				t.Fatalf("RunOnce: %v", err)
			}

			// Then spawn answers the refusal as an error and G-1 has only its build run
			if answer := readToolAnswer(t, out); !answer.IsError || !strings.Contains(answer.Content[0].Text, tc.want) {
				t.Errorf("answer = %+v, want an error with %q", answer, tc.want)
			}
			if runs := runsOfG1(t, f); len(runs) != 1 || runs[0].Station != "build" {
				t.Errorf("runs = %+v, want only the build run", runs)
			}
		})
	}
}

func TestSpawn_QueuesTheSpawnUntilAWorkingSlotFrees(t *testing.T) {
	t.Parallel()

	// Given max_working 1, G-1 at build, a build agent that spawns a review and finishes, and a review agent that
	// finishes approved
	f := newFixture(t, "")
	withSpawns(t, f)
	f.setPlaces(t, 1)
	out := filepath.Join(t.TempDir(), "spawn")
	spawningClaude(t, f.engine, "tool spawn '"+spawnArgs+"' '"+out+"'\nfinish_ok", "finish '"+approvedArgs+"'")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then spawn answers that the spawn is queued until a slot frees, and the spawn ran once build's run freed it
	want := `Spawned an agent at Review for "Review the label" on branch ` + branch +
		`; it is queued until a working slot frees. Go on with your own work; call wait when you need its result.`
	if answer := readToolAnswer(t, out); answer.IsError || answer.Content[0].Text != want {
		t.Errorf("answer = %+v, want %q", answer, want)
	}
	runs := runsOfG1(t, f)
	if len(runs) != 2 || runs[1].Station != "review" || runs[1].Status != factory.RunDone {
		t.Errorf("runs = %+v, want the spawned review run done after the build run", runs)
	}
}

func TestSpawnedFinish_RefusesWhatItsResultCannotBe(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, args, want string
	}{{
		name: "a blank summary",
		args: `{"outcome":"approved","summary":" ","short":"approved the label"}`,
		want: "summary must say in a sentence what you found or did",
	}, {
		name: "an outcome its station does not have",
		args: `{"outcome":"shipped","summary":"Shipped it.","short":"shipped"}`,
		want: "\"shipped\" is not an outcome of review. outcome must be exactly one of:\n" +
			"- `approved`: the ticket goes to **End**.\n- `changes`: the ticket goes to **Build**.\n" +
			"Call finish again with one of them; 2 tries left before the run fails.",
	}}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Given G-1 at build, a build agent that spawns a review and finishes, and a review agent that calls finish
			// with the arguments, then finishes approved
			f := newFixture(t, "")
			withSpawns(t, f)
			out := filepath.Join(t.TempDir(), "finish")
			spawningClaude(t, f.engine, "tool spawn '"+spawnArgs+"'\nfinish_ok",
				"finish '"+tc.args+"' '"+out+"'\nfinish '"+approvedArgs+"'")

			// When the engine runs once
			if err := f.engine.RunOnce(t.Context()); err != nil {
				t.Fatalf("RunOnce: %v", err)
			}

			// Then the first finish answers the refusal as an error, and the spawned run ended with the second
			if answer := readToolAnswer(t, out); !answer.IsError || answer.Content[0].Text != tc.want {
				t.Errorf("answer = %+v, want the error %q", answer, tc.want)
			}
			runs := runsOfG1(t, f)
			if len(runs) != 2 || runs[1].Status != factory.RunDone || runs[1].Finish.Outcome != "approved" {
				t.Errorf("runs = %+v, want the spawned review run done approved", runs)
			}
		})
	}
}

const (
	implementSpawnArgs = `{"station":"implement","title":"Implement the label","message":"Label the button."}`
	fixSpawnArgs       = `{"station":"fix","title":"Fix the edge","message":"Fix the edge."}`
	implementBranch    = "schematicx/G-1-spawn-implement-1"
)

// writingTools are the tools of a station whose agent changes code.
var writingTools = []factory.Tool{{Name: "Edit"}, {Name: "Write"}, {Name: "Bash"}}

// withWritingSpawns makes f's factory a build station that may spawn at implement, an implement station with
// writingTools and open_pr and push_branch that may spawn at fix, and a fix station with writingTools, with G-1 at
// build.
func withWritingSpawns(t *testing.T, f fixture) {
	t.Helper()
	implementTools := append(slices.Clone(writingTools), factory.Tool{Name: "open_pr"}, factory.Tool{Name: "push_branch"})
	withStations(t, f,
		factory.Station{Name: "build", Next: to(factory.End), Spawns: []string{"implement"}},
		factory.Station{Name: "implement", Next: to(factory.End), Tools: implementTools, Spawns: []string{"fix"}},
		factory.Station{Name: "fix", Next: to(factory.End), Tools: writingTools},
	)
}

// writingSpawnClaude puts a claude first on PATH, writing what it sees into dir. Build, started fresh, commits, notes
// its HEAD in build-head, spawns an implement agent, answer in spawn, and waits; resumed, it keeps its prompt in
// build-prompt and finishes. Implement notes the HEAD and branch it starts on in implement-start, commits, notes its
// HEAD in implement-head and runs implement, then finishes once resumed. Fix notes its start in fix-start and finishes.
func writingSpawnClaude(t *testing.T, eng *engine.Engine, dir, implement string) {
	t.Helper()
	note := `echo "$(git rev-parse HEAD) $(git symbolic-ref --short HEAD)" > '` + dir + `/`
	commit := "git -c user.name=test -c user.email=test commit --quiet --allow-empty -m "
	fakeClaudeStream(t, eng, "success.jsonl", `case "$prompt" in
*'Fix the edge.'*)
`+note+`fix-start'
finish_ok ;;
*'<spawn_message>'*)
if [ -z "$resume" ]; then
`+note+`implement-start'
`+commit+`implement
git rev-parse HEAD > '`+dir+`/implement-head'
`+implement+`
else
finish_ok
fi ;;
*)
if [ -z "$resume" ]; then
`+commit+`build
git rev-parse HEAD > '`+dir+`/build-head'
tool spawn '`+implementSpawnArgs+`' '`+dir+`/spawn'
tool wait '{}'
else
printf '%s' "$prompt" > '`+dir+`/build-prompt'
finish_ok
fi ;;
esac`)
}

func readNote(t *testing.T, dir, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatalf("the fake claude noted no %s: %v", name, err)
	}
	return strings.TrimSpace(string(data))
}

func TestSpawn_StartsAWritingSpawnOnItsOwnBranchAtTheSpawnersUnpushedHead(t *testing.T) {
	t.Parallel()

	// Given G-1 at build, a build agent that commits without pushing and spawns an implement agent with Edit, Write and
	// Bash, which commits and finishes
	f := newFixture(t, "")
	withWritingSpawns(t, f)
	dir := t.TempDir()
	writingSpawnClaude(t, f.engine, dir, "finish_ok")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then spawn names the spawn's own branch, and the implement agent started on that branch at build's commit
	want := `Spawned an agent at Implement for "Implement the label" on its own local branch ` + implementBranch +
		`, started at your HEAD. Go on with your own work; call wait when you need its result.`
	if answer := readToolAnswer(t, filepath.Join(dir, "spawn")); answer.IsError || answer.Content[0].Text != want {
		t.Errorf("spawn answer = %+v, want %q", answer, want)
	}
	if got, want := readNote(t, dir, "implement-start"), readNote(t, dir, "build-head")+" "+implementBranch; got != want {
		t.Errorf("implement started on %q, want %q", got, want)
	}
}

func TestSpawn_KeepsAWritingSpawnsBranchLocalAndNamesItInTheSpawnersResults(t *testing.T) {
	t.Parallel()

	// Given G-1 at build, a build agent that spawns an implement agent and waits, and an implement agent that commits
	// and finishes
	f := newFixture(t, "")
	withWritingSpawns(t, f)
	dir := t.TempDir()
	writingSpawnClaude(t, f.engine, dir, "finish_ok")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the clone keeps the branch at implement's commit with no worktree on it, origin lacks it, and build's
	// results name it
	if head := strings.TrimSpace(gitIn(t, f.clone, "rev-parse", "refs/heads/"+implementBranch)); head !=
		readNote(t, dir, "implement-head") {
		t.Errorf("branch %s at %s, want implement's commit %s", implementBranch, head, readNote(t, dir, "implement-head"))
	}
	if list := gitIn(t, f.clone, "worktree", "list", "--porcelain"); strings.Contains(list, implementBranch) {
		t.Errorf("worktrees = %q, want none on %s", list, implementBranch)
	}
	if remote := gitAsRunner(t, f, "ls-remote", "origin", "refs/heads/"+implementBranch); remote != "" {
		t.Errorf("origin has %q, want no %s", remote, implementBranch)
	}
	result := "Station: implement\nTitle: Implement the label\nOutcome: none\nBranch: " + implementBranch +
		"\nSummary: The button gets the label Save."
	if prompt := readNote(t, dir, "build-prompt"); !strings.Contains(prompt, result) {
		t.Errorf("build's resumed prompt = %q, want the result %q", prompt, result)
	}
}

func TestSpawn_StartsASpawnOfASpawnAtTheFirstSpawnsHead(t *testing.T) {
	t.Parallel()

	// Given G-1 at build, a build agent that spawns an implement agent, which commits, spawns a fix agent and waits
	f := newFixture(t, "")
	withWritingSpawns(t, f)
	dir := t.TempDir()
	writingSpawnClaude(t, f.engine, dir, "tool spawn '"+fixSpawnArgs+"'\ntool wait '{}'")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the fix agent started on its own branch at implement's commit
	want := readNote(t, dir, "implement-head") + " schematicx/G-1-spawn-fix-1"
	if got := readNote(t, dir, "fix-start"); got != want {
		t.Errorf("fix started on %q, want %q", got, want)
	}
}

func TestSpawn_OffersAWritingSpawnNoToolThatPushes(t *testing.T) {
	t.Parallel()

	// Given G-1 at build, which spawns an implement agent whose station lists push_branch, and an implement agent that
	// calls push_branch and finishes
	f := newFixture(t, "")
	withWritingSpawns(t, f)
	dir := t.TempDir()
	writingSpawnClaude(t, f.engine, dir, "tool push_branch '{}' '"+dir+"/push'\nfinish_ok")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then push_branch is refused as not offered and origin has no branch of the spawn
	if answer := readToolAnswer(t, filepath.Join(dir, "push")); !answer.IsError ||
		!strings.Contains(answer.Content[0].Text, "push_branch is not offered") {
		t.Errorf("push_branch answer = %+v, want that it is not offered", answer)
	}
	if remote := gitAsRunner(t, f, "ls-remote", "origin", "refs/heads/schematicx/*"); remote != "" {
		t.Errorf("origin has %q, want no schematicx branch", remote)
	}
}

func TestSpawn_ChecksAReadOnlySpawnOutWithoutABranchAndReportsBranchNone(t *testing.T) {
	t.Parallel()

	// Given G-1 at build, a build agent that spawns a review and waits, and a review agent without writing tools that
	// notes its branch and finishes approved
	f := newFixture(t, "")
	withSpawns(t, f)
	seen := filepath.Join(t.TempDir(), "seen")
	starts := waitingSpawner(t, f.engine, "(git symbolic-ref -q --short HEAD || echo detached) > '"+seen+"'\n"+reviewByMessage,
		labelSpawnArgs)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the review ran detached, the clone has no spawn branch, and build's results say Branch: none
	if got := readNote(t, filepath.Dir(seen), "seen"); got != "detached" {
		t.Errorf("review's branch = %q, want detached", got)
	}
	if refs := gitIn(t, f.clone, "for-each-ref", "refs/heads/schematicx/G-1-spawn-*"); refs != "" {
		t.Errorf("spawn branches = %q, want none", refs)
	}
	if prompt := starts.read(t, "prompt"); !strings.Contains(prompt, labelResult) {
		t.Errorf("build's resumed prompt = %q, want the result %q", prompt, labelResult)
	}
}

// failingSpawnClaude puts a claude first on PATH whose build agent, started fresh, spawns a label review and waits,
// and resumed, records its prompt in dir and finishes. The review, and its finish reminder, run spawned and then print
// the recorded successful stream.
func failingSpawnClaude(t *testing.T, eng *engine.Engine, dir, spawned string) {
	t.Helper()
	fakeClaudeStream(t, eng, "success.jsonl", `case "$prompt" in
*'<spawn_message>'*|*'You ended your turn without calling'*)
`+spawned+` ;;
*)
if [ -z "$resume" ]; then
tool spawn '`+labelSpawnArgs+`'
tool wait '{}'
else
printf '%s' "$prompt" > '`+dir+`/prompt'
finish_ok
fi ;;
esac`)
}

func TestSpawn_ResumesTheSpawnerWithAFailedSpawnsReasonWhileTheWorkItemStaysAtBuild(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		limit   time.Duration
		spawned func(t *testing.T) string
		reason  string
	}{
		{
			name:    "claude exits non-zero",
			spawned: func(*testing.T) string { return "echo 'review broke' >&2\nexit 3" },
			reason:  "review broke",
		},
		{
			name:    "time limit",
			limit:   time.Second,
			spawned: func(*testing.T) string { return "sleep 30" },
			reason:  "stopped at the time limit of 1s",
		},
		{
			name:    "no finish after the reminder",
			spawned: func(*testing.T) string { return ":" },
			reason:  "the agent ended its turn without calling finish",
		},
		{
			name: "I stopped",
			spawned: func(t *testing.T) string {
				return "cat '" + testdataPath(t, "stopped.jsonl") + "'\nexit 0"
			},
			reason: "I stopped: the issue names a file that is not in the repository.",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Given G-1 at build, a build agent that spawns a review with the case's time limit and waits, and a review
			// agent that fails as the case says
			f := newFixture(t, "")
			withSpawns(t, f)
			f.engine.Definition.Current().Factories[0].Stations[1].TimeLimit = tc.limit
			dir := t.TempDir()
			failingSpawnClaude(t, f.engine, dir, tc.spawned(t))

			// When the engine runs once
			if err := f.engine.RunOnce(t.Context()); err != nil {
				t.Fatalf("RunOnce: %v", err)
			}

			// Then the review run failed with the reason, Build was resumed with it as Outcome: failed, and G-1 stayed
			// at build
			runs := runsOfG1(t, f)
			if len(runs) != 2 || runs[1].Status != factory.RunFailed || runs[1].FailureReason != tc.reason {
				t.Errorf("runs = %+v, want build and a review failed with %q", runs, tc.reason)
			}
			want := resultsIntro + "Station: review\nTitle: Review the label\nOutcome: failed\nBranch: none\nReason: " +
				tc.reason + "\n</spawn_results>"
			if diff := cmp.Diff(want, readNote(t, dir, "prompt")); diff != "" {
				t.Errorf("resumed prompt (-want +got):\n%s", diff)
			}
			if station := detail(t, f.store).Item.Station; station != "build" {
				t.Errorf("G-1 at %s, want build", station)
			}
		})
	}
}

func TestSpawn_RemovesAWritingSpawnsCleanWorktreeAtOnceWhenItStoppedAtItsTimeLimit(t *testing.T) {
	t.Parallel()

	// Given G-1 at build, a build agent that spawns a writing review and waits, and a review agent that changes
	// nothing and runs past its time limit of 1s
	f := newFixture(t, "")
	withStations(t, f,
		factory.Station{Name: "build", Next: to(factory.End), Spawns: []string{"review"}},
		factory.Station{Name: "review", Tools: writingTools, TimeLimit: time.Second, Next: factory.Next{
			Outcomes: map[string]string{"approved": factory.End, "changes": "build"},
		}},
	)
	failingSpawnClaude(t, f.engine, t.TempDir(), "sleep 30")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the review failed at its time limit, its worktree is gone and no clean-up is left for a later try
	const reason = "stopped at the time limit of 1s"
	if runs := runsOfG1(t, f); len(runs) != 2 || runs[1].Status != factory.RunFailed || runs[1].FailureReason != reason {
		t.Errorf("runs = %+v, want build and a review failed with %q", runs, reason)
	}
	left, err := filepath.Glob(filepath.Join(f.home, "checkouts", "G-1-spawn-*"))
	if err != nil || len(left) != 0 {
		t.Errorf("spawn worktrees = %v, %v, want none", left, err)
	}
	if cleanups := cleanupsLeft(t, f); len(cleanups) != 0 {
		t.Errorf("clean-ups = %+v, want none", cleanups)
	}
}

// askingSpawnClaude puts a claude first on PATH, writing what it sees into dir. Build, started fresh, spawns a label
// review and waits; resumed, it notes its prompt in build-prompt and finishes. The review notes its branch and folder
// in review-start and asks the person; resumed with the reply, it notes its --resume, branch and folder in
// review-resume and finishes approved, the answer in finish.
func askingSpawnClaude(t *testing.T, eng *engine.Engine, dir string) {
	t.Helper()
	note := `echo "$(git symbolic-ref --short HEAD) $(pwd)" > '` + dir + `/`
	stream := testdataPath(t, "success.jsonl")
	fakeClaudeScript(t, eng, `sed -n 1p '`+stream+`'
case "$prompt" in
*'<person_reply>'*)
`+note+`review-resume'
printf '%s' "$resume" > '`+dir+`/review-session'
finish '`+approvedArgs+`' '`+dir+`/finish' ;;
*'<spawn_message>'*)
`+note+`review-start'
tool ask_person '{"question":"Which colour?"}' ;;
*)
if [ -z "$resume" ]; then
tool spawn '`+labelSpawnArgs+`'
tool wait '{}'
else
printf '%s' "$prompt" > '`+dir+`/build-prompt'
finish_ok
fi ;;
esac
sed -n 3p '`+stream+`'`)
}

func TestSpawn_ParksOnlyTheAskingSpawnAndAReplyResumesItBeforeItsSpawner(t *testing.T) {
	t.Parallel()

	// Given G-1 at build, a build agent that spawns a writing review and waits, and a review agent that asks the person
	// and finishes approved once replied to
	f := newFixture(t, "")
	withStations(t, f,
		factory.Station{Name: "build", Next: to(factory.End), Spawns: []string{"review"}},
		factory.Station{
			Name: "review", Tools: append(slices.Clone(writingTools), factory.Tool{Name: "ask_person"}),
			Next: factory.Next{Outcomes: map[string]string{"approved": factory.End, "changes": "build"}},
		},
	)
	dir := t.TempDir()
	askingSpawnClaude(t, f.engine, dir)
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	parked := runsOfG1(t, f)
	refusal := f.engine.Reply(t.Context(), "G", 1, "build", 1, "Go on.", nil)

	// When the person replies to review 1 and the engine runs once more
	if err := f.engine.Reply(t.Context(), "G", 1, "review", 1, "Blue.", nil); err != nil {
		t.Fatalf("Reply: %v", err)
	}
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the ask parked only the review while Build waited on it, a reply to Build was refused, the review resumed
	// its session on its own branch and folder and finished as a spawn, and only then was Build resumed with its result
	if len(parked) != 2 || parked[0].Status != factory.RunWaiting || !parked[0].WaitsOnSpawns ||
		parked[1].Status != factory.RunWaiting || parked[1].Question != "Which colour?" {
		t.Errorf("runs after the ask = %+v, want build waiting on spawns and review waiting on its question", parked)
	}
	if !errors.Is(refusal, engine.ErrNotWaiting) {
		t.Errorf("Reply to build 1 = %v, want ErrNotWaiting", refusal)
	}
	if start, resumed := readNote(t, dir, "review-start"), readNote(t, dir, "review-resume"); resumed != start ||
		!strings.HasPrefix(start, "schematicx/G-1-spawn-review-1 ") {
		t.Errorf("review resumed in %q, want where it started, %q, on its spawn branch", resumed, start)
	}
	if session := readNote(t, dir, "review-session"); session != sessionOfSuccess {
		t.Errorf("review --resume = %q, want %s", session, sessionOfSuccess)
	}
	if answer := readToolAnswer(t, filepath.Join(dir, "finish")); answer.IsError ||
		answer.Content[0].Text != "Done. Your result goes back to Build (1)." {
		t.Errorf("review finish answer = %+v, want that the result goes back to Build (1)", answer)
	}
	want := resultsIntro + "Station: review\nTitle: Review the label\nOutcome: approved\n" +
		"Branch: schematicx/G-1-spawn-review-1\nSummary: The label reads well.\n</spawn_results>"
	if diff := cmp.Diff(want, readNote(t, dir, "build-prompt")); diff != "" {
		t.Errorf("Build's resumed prompt (-want +got):\n%s", diff)
	}
	if runs := runsOfG1(t, f); len(runs) != 2 || runs[0].Status != factory.RunDone || runs[1].Status != factory.RunDone {
		t.Errorf("runs = %+v, want build and review done", runs)
	}
}

func TestReply_PublishesTheReplyToASpawnedAgentForThatAgent(t *testing.T) {
	t.Parallel()

	// Given G-1 at build, whose build agent spawned a review that asked the person and waits on the reply
	f := newFixture(t, "")
	withStations(t, f,
		factory.Station{Name: "build", Next: to(factory.End), Spawns: []string{"review"}},
		factory.Station{
			Name: "review", Tools: append(slices.Clone(writingTools), factory.Tool{Name: "ask_person"}),
			Next: factory.Next{Outcomes: map[string]string{"approved": factory.End, "changes": "build"}},
		},
	)
	askingSpawnClaude(t, f.engine, t.TempDir())
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	f.engine.Events = &engine.Events{}
	events, unsubscribe := f.engine.Events.Subscribe("G-1")
	defer unsubscribe()

	// When the person replies to review 1
	if err := f.engine.Reply(t.Context(), "G", 1, "review", 1, "Blue.", nil); err != nil {
		t.Fatalf("Reply: %v", err)
	}

	// Then the reply entry is published for review 1
	e := <-events
	if e.Entry == nil || e.Entry.Kind != factory.KindReply || e.Agent == nil ||
		*e.Agent != (engine.AgentRef{Station: "review", Number: 1}) {
		t.Errorf("event = %+v, want the reply entry for review 1", e)
	}
}

func TestSpawn_NamesTheSubissueUnderTheBranchInTheSpawnersResultsOnlyForASpawnGivenOne(t *testing.T) {
	t.Parallel()

	// Given issue #7 with open sub-issue #8, and a build agent that spawns implement for #8 and implement without a
	// sub-issue, waits, and keeps its resumed prompt
	f, _ := mergeFixture(t, newSubIssuesGitHub("Add the label"))
	dir := t.TempDir()
	spawningClaude(t, f.engine, `if [ -z "$resume" ]; then
tool spawn '`+subissueSpawnArgs(8)+`'
tool spawn '`+implementSpawnArgs+`'
tool wait '{}'
else
printf '%s' "$prompt" > '`+dir+`/build-prompt'
finish_ok
fi`, "finish_ok")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then #8's result has Sub-issue: #8 right after its Branch line, and the other result has no Sub-issue line
	prompt := readNote(t, dir, "build-prompt")
	withSubissue := "Title: Build #8\nOutcome: none\nBranch: " + implementBranch + "\nSub-issue: #8\nSummary: "
	if !strings.Contains(prompt, withSubissue) {
		t.Errorf("build's resumed prompt = %q, want %q", prompt, withSubissue)
	}
	without := "Title: Implement the label\nOutcome: none\nBranch: " + secondImplementBranch + "\nSummary: "
	if !strings.Contains(prompt, without) {
		t.Errorf("build's resumed prompt = %q, want %q", prompt, without)
	}
	if n := strings.Count(prompt, "Sub-issue:"); n != 1 {
		t.Errorf("build's resumed prompt has %d Sub-issue lines, want 1", n)
	}
}

func TestSpawn_RefusesAToolCallThatArrivesAfterTheSpawnsAgentEnded(t *testing.T) {
	t.Parallel()

	// Given a build agent that spawns a writing review, a review agent that runs past its time limit of 1s, and its
	// question for its changes held, so the review has not ended yet
	f := newFixture(t, "")
	withStations(t, f,
		factory.Station{Name: "build", Next: to(factory.End), Spawns: []string{"review"}},
		factory.Station{Name: "review", Tools: writingTools, TimeLimit: time.Second, Next: factory.Next{
			Outcomes: map[string]string{"approved": factory.End, "changes": "build"},
		}},
	)
	gate := newGatedActions(f.engine)
	held := make(chan struct{})
	open := sync.OnceFunc(func() { close(held) })
	gate.hold = func(req runner.ActionRequest) <-chan struct{} {
		if req.Kind == runner.ActionHasChanges {
			return held
		}
		return nil
	}
	f.stopJobs()
	f.stopJobs = runJobsThrough(t, f.engine, config.DefaultMaxWorking, gate)
	t.Cleanup(open)
	dir := t.TempDir()
	configFile := filepath.Join(dir, "config")
	failingSpawnClaude(t, f.engine, dir, `printf '%s' "$mcp_config" > '`+configFile+`'
sleep 30`)
	ran := make(chan error, 1)
	go func() { ran <- f.engine.RunOnce(t.Context()) }()
	for receive(t, gate.taken, "has changes").Kind != runner.ActionHasChanges {
	}
	url := mcpServerURL(t, []string{"--mcp-config", readFile(t, configFile)})
	tools, ok, err := f.engine.MCPTools(t.Context(), url[strings.LastIndex(url, "/")+1:])
	if err != nil || !ok {
		t.Fatalf("MCPTools = %v, %v, want the review's tools", ok, err)
	}

	// When the review's finish arrives late
	answer, err := tools.Call(t.Context(), "finish", json.RawMessage(approvedArgs))
	open()
	if err := <-ran; err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then it is refused as a call of a run that has ended
	if err != nil {
		t.Fatalf("Call finish: %v", err)
	}
	if !answer.IsError || !strings.Contains(answer.Text, "the run has ended") {
		t.Errorf("answer = %+v, want the run-ended refusal", answer)
	}
}
