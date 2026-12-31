package engine_test

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
)

// Recreates the limit cases of SpawnsTest and ReviewSpawnLimitTest of the old engine at 723c29a5.

func depthRefusal(limit, depth int) string {
	return fmt.Sprintf("Not spawned: spawns go at most %d levels deep, and you are a spawn at depth %d.", limit, depth)
}

func waitingRefusal(limit int) string {
	return fmt.Sprintf("Not spawned: at most %d spawns may wait at once per agent.", limit)
}

func totalRefusal(limit int) string {
	return fmt.Sprintf("Not spawned: an agent may make at most %d spawns in all.", limit)
}

// withSpawnLimits sets the spawn limits of f's factory.
func withSpawnLimits(f fixture, limits factory.SpawnLimits) {
	f.engine.Definition.Current().Factories[0].SpawnLimits = limits
}

// spawnCall is a fake claude line that spawns at station with title, writing the answer to out when out is not "".
func spawnCall(station, title, out string) string {
	line := fmt.Sprintf(`tool spawn '{"station":%q,"title":%q,"message":"Do it."}'`, station, title)
	if out != "" {
		line += " '" + out + "'"
	}
	return line
}

// spawnCalls is n spawnCall lines at station without answers.
func spawnCalls(station string, n int) string {
	lines := make([]string, 0, n)
	for i := range n {
		lines = append(lines, spawnCall(station, fmt.Sprintf("Part %d", i+1), ""))
	}
	return strings.Join(lines, "\n")
}

// turnsClaude puts a claude first on PATH whose spawner runs turns[k] on its (k+1)-th start, fresh or resumed, and
// whose spawned agents finish at once.
func turnsClaude(t *testing.T, eng *engine.Engine, turns ...string) {
	t.Helper()
	count := filepath.Join(t.TempDir(), "turns")
	var script strings.Builder
	script.WriteString("echo turn >> '" + count + "'\ncase $(($(wc -l < '" + count + "'))) in\n")
	for i, turn := range turns {
		fmt.Fprintf(&script, "%d)\n%s\n;;\n", i+1, turn)
	}
	script.WriteString("esac")
	spawningClaude(t, eng, script.String(), "finish_ok")
}

func runsAt(t *testing.T, f fixture, station string) int {
	t.Helper()
	n := 0
	for _, r := range runsOfG1(t, f) {
		if r.Station == station {
			n++
		}
	}
	return n
}

func wantAnswer(t *testing.T, name, out, refusal string) {
	t.Helper()
	answer := readToolAnswer(t, out)
	switch {
	case refusal == "" && answer.IsError:
		t.Errorf("%s answer = %+v, want accepted", name, answer)
	case refusal != "" && (!answer.IsError || answer.Content[0].Text != refusal):
		t.Errorf("%s answer = %+v, want the error %q", name, answer, refusal)
	}
}

func TestSpawn_RefusesASpawnAtDepthTwoAndLetsASpawnAtDepthOneSpawn(t *testing.T) {
	t.Parallel()

	// Given G-1 at build, which spawns a plan agent; the plan agent spawns a check agent, which tries to spawn a plan
	// agent
	f := newFixture(t, "")
	withStations(t, f,
		factory.Station{Name: "build", Next: to(factory.End), Spawns: []string{"plan"}},
		factory.Station{Name: "plan", Next: to(factory.End), Spawns: []string{"check"}},
		factory.Station{Name: "check", Next: to(factory.End), Spawns: []string{"plan"}},
	)
	dir := t.TempDir()
	depthOne, depthTwo := filepath.Join(dir, "depth1"), filepath.Join(dir, "depth2")
	spawningClaude(t, f.engine, spawnCall("plan", "Plan", "")+"\nfinish_ok", `case "$prompt" in
*'At station plan.'*) `+spawnCall("check", "Check", depthOne)+`
finish_ok ;;
*) `+spawnCall("plan", "Plan again", depthTwo)+`
finish_ok ;;
esac`)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the depth-1 spawn's spawn is accepted, the depth-2 spawn's spawn is refused naming depth 2, and only one plan
	// run is stored
	wantAnswer(t, "depth-1 spawn", depthOne, "")
	wantAnswer(t, "depth-2 spawn", depthTwo, depthRefusal(2, 2))
	if n := runsAt(t, f, "plan"); n != 1 {
		t.Errorf("plan runs = %d, want 1", n)
	}
}

func TestSpawn_RefusesAFifthWaitingSpawnUntilWaitCollectsThem(t *testing.T) {
	t.Parallel()

	// Given G-1 at build, whose agent spawns four reviews and a fifth, then waits, and resumed spawns once more
	f := newFixture(t, "")
	withStations(t, f,
		factory.Station{Name: "build", Next: to(factory.End), Spawns: []string{"review"}},
		factory.Station{Name: "review", Next: to(factory.End)},
	)
	dir := t.TempDir()
	fifth, after := filepath.Join(dir, "fifth"), filepath.Join(dir, "after")
	turnsClaude(t, f.engine,
		spawnCalls("review", 4)+"\n"+spawnCall("review", "Part 5", fifth)+"\ntool wait '{}'",
		spawnCall("review", "Part 6", after)+"\nfinish_ok",
	)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the fifth spawn is refused and stores no run, and the spawn after the collect is accepted
	wantAnswer(t, "fifth spawn", fifth, waitingRefusal(4))
	wantAnswer(t, "spawn after wait", after, "")
	if n := runsAt(t, f, "review"); n != 5 {
		t.Errorf("review runs = %d, want 5", n)
	}
}

func TestSpawn_RefusesTheThirteenthSpawnOfAnAgentCountingCollectedOnes(t *testing.T) {
	t.Parallel()

	// Given G-1 at build, whose agent spawns four reviews and waits three times over, then spawns a thirteenth
	f := newFixture(t, "")
	withStations(t, f,
		factory.Station{Name: "build", Next: to(factory.End), Spawns: []string{"review"}},
		factory.Station{Name: "review", Next: to(factory.End)},
	)
	dir := t.TempDir()
	twelfth, thirteenth := filepath.Join(dir, "twelfth"), filepath.Join(dir, "thirteenth")
	turnsClaude(t, f.engine,
		spawnCalls("review", 4)+"\ntool wait '{}'",
		spawnCalls("review", 4)+"\ntool wait '{}'",
		spawnCalls("review", 3)+"\n"+spawnCall("review", "Part 12", twelfth)+"\ntool wait '{}'",
		spawnCall("review", "Part 13", thirteenth)+"\nfinish_ok",
	)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the twelfth spawn is accepted, the thirteenth refused, and twelve review runs are stored
	wantAnswer(t, "twelfth spawn", twelfth, "")
	wantAnswer(t, "thirteenth spawn", thirteenth, totalRefusal(12))
	if n := runsAt(t, f, "review"); n != 12 {
		t.Errorf("review runs = %d, want 12", n)
	}
}

// withReviewSpawns makes f's factory a build station that may spawn at review, which lists read_pr and cannot write,
// and at implement, which is not a review station, with G-1 at build.
func withReviewSpawns(t *testing.T, f fixture) {
	t.Helper()
	withStations(t, f,
		factory.Station{Name: "build", Next: to(factory.End), Spawns: []string{"review", "implement"}},
		factory.Station{Name: "review", Next: to(factory.End), Tools: []factory.Tool{{Name: "read_pr"}}},
		factory.Station{Name: "implement", Next: to(factory.End)},
	)
}

func TestSpawn_AcceptsAFifthSpawnOfAReviewStation(t *testing.T) {
	t.Parallel()

	// Given G-1 at build, whose agent spawns four reviews and waits, then a fifth review
	f := newFixture(t, "")
	withReviewSpawns(t, f)
	fifthReview := filepath.Join(t.TempDir(), "review")
	turnsClaude(t, f.engine,
		spawnCalls("review", 4)+"\ntool wait '{}'",
		spawnCall("review", "Part 5", fifthReview)+"\nfinish_ok",
	)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the fifth review is accepted and five review runs are stored
	wantAnswer(t, "fifth review", fifthReview, "")
	if n := runsAt(t, f, "review"); n != 5 {
		t.Errorf("review runs = %d, want 5", n)
	}
}

func TestSpawn_RefusesWithTheFirstLimitThatAppliesInOrder(t *testing.T) {
	t.Parallel()

	// Given G-1 at build, whose agent has spawned twelve implements, the last four uncollected, then spawns an
	// implement, waits and spawns an implement again
	f := newFixture(t, "")
	withReviewSpawns(t, f)
	dir := t.TempDir()
	waiting, total := filepath.Join(dir, "waiting"), filepath.Join(dir, "total")
	turnsClaude(t, f.engine,
		spawnCalls("implement", 4)+"\ntool wait '{}'",
		spawnCalls("implement", 4)+"\ntool wait '{}'",
		spawnCalls("implement", 4)+"\n"+spawnCall("implement", "Part 13", waiting)+"\ntool wait '{}'",
		spawnCall("implement", "Part 13", total)+"\nfinish_ok",
	)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then with four waiting and twelve in all the refusal is the waiting limit's, and once collected it is the total
	// limit's
	wantAnswer(t, "spawn with four waiting", waiting, waitingRefusal(4))
	wantAnswer(t, "spawn after the collect", total, totalRefusal(12))
}

func TestSpawn_AcceptsAReviewAfterTwelveOtherSpawns(t *testing.T) {
	t.Parallel()

	// Given G-1 at build, whose agent spawns four implements and waits three times over, then spawns a review
	f := newFixture(t, "")
	withReviewSpawns(t, f)
	review := filepath.Join(t.TempDir(), "review")
	turnsClaude(t, f.engine,
		spawnCalls("implement", 4)+"\ntool wait '{}'",
		spawnCalls("implement", 4)+"\ntool wait '{}'",
		spawnCalls("implement", 4)+"\ntool wait '{}'",
		spawnCall("review", "Review", review)+"\nfinish_ok",
	)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the review is accepted and a review run is stored
	wantAnswer(t, "review after twelve implements", review, "")
	if n := runsAt(t, f, "review"); n != 1 {
		t.Errorf("review runs = %d, want 1", n)
	}
}

func TestSpawn_RefusesTheThirteenthOtherSpawnWhateverTheReviews(t *testing.T) {
	t.Parallel()

	// Given G-1 at build, whose agent spawns four reviews and waits, then four implements and waits three times over,
	// then spawns a thirteenth implement
	f := newFixture(t, "")
	withReviewSpawns(t, f)
	thirteenth := filepath.Join(t.TempDir(), "thirteenth")
	turnsClaude(t, f.engine,
		spawnCalls("review", 4)+"\ntool wait '{}'",
		spawnCalls("implement", 4)+"\ntool wait '{}'",
		spawnCalls("implement", 4)+"\ntool wait '{}'",
		spawnCalls("implement", 4)+"\ntool wait '{}'",
		spawnCall("implement", "Part 13", thirteenth)+"\nfinish_ok",
	)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the thirteenth implement is refused by the total limit and twelve implement runs are stored
	wantAnswer(t, "thirteenth implement", thirteenth, totalRefusal(12))
	if n := runsAt(t, f, "implement"); n != 12 {
		t.Errorf("implement runs = %d, want 12", n)
	}
}

func TestSpawn_RefusesAReviewSpawnAtDepthTwo(t *testing.T) {
	t.Parallel()

	// Given G-1 at build, which spawns a plan agent; the plan agent spawns a check agent, which tries to spawn a review
	f := newFixture(t, "")
	withStations(t, f,
		factory.Station{Name: "build", Next: to(factory.End), Spawns: []string{"plan"}},
		factory.Station{Name: "plan", Next: to(factory.End), Spawns: []string{"check"}},
		factory.Station{Name: "check", Next: to(factory.End), Spawns: []string{"review"}},
		factory.Station{Name: "review", Next: to(factory.End), Tools: []factory.Tool{{Name: "read_pr"}}},
	)
	depthTwo := filepath.Join(t.TempDir(), "depth2")
	spawningClaude(t, f.engine, spawnCall("plan", "Plan", "")+"\nfinish_ok", `case "$prompt" in
*'At station plan.'*) `+spawnCall("check", "Check", "")+`
finish_ok ;;
*) `+spawnCall("review", "Review", depthTwo)+`
finish_ok ;;
esac`)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the depth-2 spawn's review is refused naming depth 2 and no review run is stored
	wantAnswer(t, "depth-2 review", depthTwo, depthRefusal(2, 2))
	if n := runsAt(t, f, "review"); n != 0 {
		t.Errorf("review runs = %d, want 0", n)
	}
}

func TestSpawn_RefusesAFifthWaitingReview(t *testing.T) {
	t.Parallel()

	// Given G-1 at build, whose agent spawns four reviews and, without waiting, a fifth
	f := newFixture(t, "")
	withReviewSpawns(t, f)
	fifth := filepath.Join(t.TempDir(), "fifth")
	turnsClaude(t, f.engine, spawnCalls("review", 4)+"\n"+spawnCall("review", "Part 5", fifth)+"\nfinish_ok")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the fifth review is refused by the waiting limit and four review runs are stored
	wantAnswer(t, "fifth waiting review", fifth, waitingRefusal(4))
	if n := runsAt(t, f, "review"); n != 4 {
		t.Errorf("review runs = %d, want 4", n)
	}
}

func TestSpawn_RefusesASpawnBelowTheFactorysOwnDepth(t *testing.T) {
	t.Parallel()

	// Given a factory with spawn depth 1 and G-1 at build, which spawns a plan agent that tries to spawn a check agent
	f := newFixture(t, "")
	withStations(t, f,
		factory.Station{Name: "build", Next: to(factory.End), Spawns: []string{"plan"}},
		factory.Station{Name: "plan", Next: to(factory.End), Spawns: []string{"check"}},
		factory.Station{Name: "check", Next: to(factory.End)},
	)
	withSpawnLimits(f, factory.SpawnLimits{Depth: 1})
	depthOne := filepath.Join(t.TempDir(), "depth1")
	spawningClaude(t, f.engine, spawnCall("plan", "Plan", "")+"\nfinish_ok",
		spawnCall("check", "Check", depthOne)+"\nfinish_ok")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the depth-1 spawn's spawn is refused naming the factory's depth 1, and no check run is stored
	wantAnswer(t, "depth-1 spawn", depthOne, depthRefusal(1, 1))
	if n := runsAt(t, f, "check"); n != 0 {
		t.Errorf("check runs = %d, want 0", n)
	}
}

func TestSpawn_RefusesASpawnOverTheFactorysOwnWaitingLimit(t *testing.T) {
	t.Parallel()

	// Given a factory with at most 2 spawns waiting and G-1 at build, whose agent spawns two implements and a third
	f := newFixture(t, "")
	withReviewSpawns(t, f)
	withSpawnLimits(f, factory.SpawnLimits{Waiting: 2})
	third := filepath.Join(t.TempDir(), "third")
	turnsClaude(t, f.engine, spawnCalls("implement", 2)+"\n"+spawnCall("implement", "Part 3", third)+"\nfinish_ok")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the third spawn is refused naming the factory's 2, and two implement runs are stored
	wantAnswer(t, "third spawn", third, waitingRefusal(2))
	if n := runsAt(t, f, "implement"); n != 2 {
		t.Errorf("implement runs = %d, want 2", n)
	}
}

func TestSpawn_RefusesASpawnOverTheFactorysOwnTotalButNotAReview(t *testing.T) {
	t.Parallel()

	// Given a factory with at most 3 spawns in all and G-1 at build, whose agent spawns three implements and waits,
	// then spawns a review and a fourth implement
	f := newFixture(t, "")
	withReviewSpawns(t, f)
	withSpawnLimits(f, factory.SpawnLimits{Total: 3})
	dir := t.TempDir()
	review, fourth := filepath.Join(dir, "review"), filepath.Join(dir, "fourth")
	turnsClaude(t, f.engine,
		spawnCalls("implement", 3)+"\ntool wait '{}'",
		spawnCall("review", "Review", review)+"\n"+spawnCall("implement", "Part 4", fourth)+"\nfinish_ok",
	)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the review is accepted, the fourth implement is refused naming the factory's 3, and three implement runs
	// are stored
	wantAnswer(t, "review after three implements", review, "")
	wantAnswer(t, "fourth implement", fourth, totalRefusal(3))
	if n := runsAt(t, f, "implement"); n != 3 {
		t.Errorf("implement runs = %d, want 3", n)
	}
}

func TestSpawn_AcceptsASpawnAtDepthTwoWithNoDepthLimit(t *testing.T) {
	t.Parallel()

	// Given a factory with no depth limit and G-1 at build, which spawns a plan agent; the plan agent spawns a check
	// agent, which spawns a review
	f := newFixture(t, "")
	withStations(t, f,
		factory.Station{Name: "build", Next: to(factory.End), Spawns: []string{"plan"}},
		factory.Station{Name: "plan", Next: to(factory.End), Spawns: []string{"check"}},
		factory.Station{Name: "check", Next: to(factory.End), Spawns: []string{"review"}},
		factory.Station{Name: "review", Next: to(factory.End)},
	)
	withSpawnLimits(f, factory.SpawnLimits{Depth: factory.NoSpawnLimit})
	depthTwo := filepath.Join(t.TempDir(), "depth2")
	spawningClaude(t, f.engine, spawnCall("plan", "Plan", "")+"\nfinish_ok", `case "$prompt" in
*'At station plan.'*) `+spawnCall("check", "Check", "")+`
finish_ok ;;
*'At station check.'*) `+spawnCall("review", "Review", depthTwo)+`
finish_ok ;;
*) finish_ok ;;
esac`)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the depth-2 spawn's spawn is accepted and a review run is stored
	wantAnswer(t, "depth-2 spawn", depthTwo, "")
	if n := runsAt(t, f, "review"); n != 1 {
		t.Errorf("review runs = %d, want 1", n)
	}
}

func TestSpawn_AcceptsAFifthWaitingSpawnWithNoWaitingLimit(t *testing.T) {
	t.Parallel()

	// Given a factory with no waiting limit and G-1 at build, whose agent spawns five implements without waiting
	f := newFixture(t, "")
	withReviewSpawns(t, f)
	withSpawnLimits(f, factory.SpawnLimits{Waiting: factory.NoSpawnLimit})
	fifth := filepath.Join(t.TempDir(), "fifth")
	turnsClaude(t, f.engine, spawnCalls("implement", 4)+"\n"+spawnCall("implement", "Part 5", fifth)+"\nfinish_ok")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the fifth spawn is accepted and five implement runs are stored
	wantAnswer(t, "fifth spawn", fifth, "")
	if n := runsAt(t, f, "implement"); n != 5 {
		t.Errorf("implement runs = %d, want 5", n)
	}
}

func TestSpawn_AcceptsAThirteenthSpawnWithNoTotalLimit(t *testing.T) {
	t.Parallel()

	// Given a factory with no total limit and G-1 at build, whose agent spawns four implements and waits three times
	// over, then spawns a thirteenth
	f := newFixture(t, "")
	withReviewSpawns(t, f)
	withSpawnLimits(f, factory.SpawnLimits{Total: factory.NoSpawnLimit})
	thirteenth := filepath.Join(t.TempDir(), "thirteenth")
	turnsClaude(t, f.engine,
		spawnCalls("implement", 4)+"\ntool wait '{}'",
		spawnCalls("implement", 4)+"\ntool wait '{}'",
		spawnCalls("implement", 4)+"\ntool wait '{}'",
		spawnCall("implement", "Part 13", thirteenth)+"\nfinish_ok",
	)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the thirteenth spawn is accepted and thirteen implement runs are stored
	wantAnswer(t, "thirteenth spawn", thirteenth, "")
	if n := runsAt(t, f, "implement"); n != 13 {
		t.Errorf("implement runs = %d, want 13", n)
	}
}

func TestSpawn_FollowsALimitChangedBetweenTwoTurnsOfARunningAgent(t *testing.T) {
	t.Parallel()

	// Given a factory with at most 3 spawns in all and G-1 at build, whose agent spawns two implements and asks the
	// person, and once replied spawns a third; between its turns the factory's total is lowered to 2
	f := newFixture(t, "")
	withReviewSpawns(t, f)
	build := &f.engine.Definition.Current().Factories[0].Stations[0]
	build.Tools = append(build.Tools, factory.Tool{Name: "ask_person"})
	withSpawnLimits(f, factory.SpawnLimits{Total: 3})
	third := filepath.Join(t.TempDir(), "third")
	turnsClaude(t, f.engine,
		spawnCalls("implement", 2)+"\ntool ask_person '"+`{"question":"Go on?"}`+"'",
		spawnCall("implement", "Part 3", third)+"\nfinish_ok",
	)
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("first RunOnce: %v", err)
	}
	withSpawnLimits(f, factory.SpawnLimits{Total: 2})

	// When the person replies and the engine runs once more
	if err := f.engine.Reply(t.Context(), "G", 1, "build", 1, "Yes.", nil); err != nil {
		t.Fatalf("Reply: %v", err)
	}
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("second RunOnce: %v", err)
	}

	// Then the third spawn is refused naming the new total 2, and two implement runs are stored
	wantAnswer(t, "third spawn", third, totalRefusal(2))
	if n := runsAt(t, f, "implement"); n != 2 {
		t.Errorf("implement runs = %d, want 2", n)
	}
}
