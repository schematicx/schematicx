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

const (
	depthRefusal   = "Not spawned: spawns go at most 2 levels deep, and you are a spawn at depth 2."
	waitingRefusal = "Not spawned: at most 4 spawns may wait at once per agent."
	totalRefusal   = "Not spawned: an agent may make at most 12 spawns in all."
)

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
func turnsClaude(t *testing.T, runner *engine.Runner, turns ...string) {
	t.Helper()
	count := filepath.Join(t.TempDir(), "turns")
	var script strings.Builder
	script.WriteString("echo turn >> '" + count + "'\ncase $(($(wc -l < '" + count + "'))) in\n")
	for i, turn := range turns {
		fmt.Fprintf(&script, "%d)\n%s\n;;\n", i+1, turn)
	}
	script.WriteString("esac")
	spawningClaude(t, runner, script.String(), "finish_ok")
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
	spawningClaude(t, f.runner, spawnCall("plan", "Plan", "")+"\nfinish_ok", `case "$prompt" in
*'At station plan.'*) `+spawnCall("check", "Check", depthOne)+`
finish_ok ;;
*) `+spawnCall("plan", "Plan again", depthTwo)+`
finish_ok ;;
esac`)

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the depth-1 spawn's spawn is accepted, the depth-2 spawn's spawn is refused naming depth 2, and only one plan
	// run is stored
	wantAnswer(t, "depth-1 spawn", depthOne, "")
	wantAnswer(t, "depth-2 spawn", depthTwo, depthRefusal)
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
	turnsClaude(t, f.runner,
		spawnCalls("review", 4)+"\n"+spawnCall("review", "Part 5", fifth)+"\ntool wait '{}'",
		spawnCall("review", "Part 6", after)+"\nfinish_ok",
	)

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the fifth spawn is refused and stores no run, and the spawn after the collect is accepted
	wantAnswer(t, "fifth spawn", fifth, waitingRefusal)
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
	turnsClaude(t, f.runner,
		spawnCalls("review", 4)+"\ntool wait '{}'",
		spawnCalls("review", 4)+"\ntool wait '{}'",
		spawnCalls("review", 3)+"\n"+spawnCall("review", "Part 12", twelfth)+"\ntool wait '{}'",
		spawnCall("review", "Part 13", thirteenth)+"\nfinish_ok",
	)

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the twelfth spawn is accepted, the thirteenth refused, and twelve review runs are stored
	wantAnswer(t, "twelfth spawn", twelfth, "")
	wantAnswer(t, "thirteenth spawn", thirteenth, totalRefusal)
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
	turnsClaude(t, f.runner,
		spawnCalls("review", 4)+"\ntool wait '{}'",
		spawnCall("review", "Part 5", fifthReview)+"\nfinish_ok",
	)

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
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
	turnsClaude(t, f.runner,
		spawnCalls("implement", 4)+"\ntool wait '{}'",
		spawnCalls("implement", 4)+"\ntool wait '{}'",
		spawnCalls("implement", 4)+"\n"+spawnCall("implement", "Part 13", waiting)+"\ntool wait '{}'",
		spawnCall("implement", "Part 13", total)+"\nfinish_ok",
	)

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then with four waiting and twelve in all the refusal is the waiting limit's, and once collected it is the total
	// limit's
	wantAnswer(t, "spawn with four waiting", waiting, waitingRefusal)
	wantAnswer(t, "spawn after the collect", total, totalRefusal)
}

func TestSpawn_AcceptsAReviewAfterTwelveOtherSpawns(t *testing.T) {
	t.Parallel()

	// Given G-1 at build, whose agent spawns four implements and waits three times over, then spawns a review
	f := newFixture(t, "")
	withReviewSpawns(t, f)
	review := filepath.Join(t.TempDir(), "review")
	turnsClaude(t, f.runner,
		spawnCalls("implement", 4)+"\ntool wait '{}'",
		spawnCalls("implement", 4)+"\ntool wait '{}'",
		spawnCalls("implement", 4)+"\ntool wait '{}'",
		spawnCall("review", "Review", review)+"\nfinish_ok",
	)

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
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
	turnsClaude(t, f.runner,
		spawnCalls("review", 4)+"\ntool wait '{}'",
		spawnCalls("implement", 4)+"\ntool wait '{}'",
		spawnCalls("implement", 4)+"\ntool wait '{}'",
		spawnCalls("implement", 4)+"\ntool wait '{}'",
		spawnCall("implement", "Part 13", thirteenth)+"\nfinish_ok",
	)

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the thirteenth implement is refused by the total limit and twelve implement runs are stored
	wantAnswer(t, "thirteenth implement", thirteenth, totalRefusal)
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
	spawningClaude(t, f.runner, spawnCall("plan", "Plan", "")+"\nfinish_ok", `case "$prompt" in
*'At station plan.'*) `+spawnCall("check", "Check", "")+`
finish_ok ;;
*) `+spawnCall("review", "Review", depthTwo)+`
finish_ok ;;
esac`)

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the depth-2 spawn's review is refused naming depth 2 and no review run is stored
	wantAnswer(t, "depth-2 review", depthTwo, depthRefusal)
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
	turnsClaude(t, f.runner, spawnCalls("review", 4)+"\n"+spawnCall("review", "Part 5", fifth)+"\nfinish_ok")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the fifth review is refused by the waiting limit and four review runs are stored
	wantAnswer(t, "fifth waiting review", fifth, waitingRefusal)
	if n := runsAt(t, f, "review"); n != 4 {
		t.Errorf("review runs = %d, want 4", n)
	}
}
