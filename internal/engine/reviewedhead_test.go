package engine_test

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
)

// Recreates SpawnedReviewTest of the old engine at 723c29a5.

const (
	passArgs    = `{"outcome":"pass","summary":"The change is right.","short":"review passed"}`
	changesArgs = `{"outcome":"changes","summary":"The label is wrong.","short":"asked for changes"}`
)

// failingGitHub is approvalGitHub answering its first failures PR reads with a 500.
type failingGitHub struct {
	approvalGitHub
	mu       sync.Mutex
	failures int
}

func (g *failingGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	failing := g.failures > 0
	if failing {
		g.failures--
	}
	g.mu.Unlock()
	if failing {
		http.Error(w, `{"message":"GitHub is down"}`, http.StatusInternalServerError)
		return
	}
	g.approvalGitHub.ServeHTTP(w, r)
}

// reviewStation is a review station, listing read_pr and unable to write, whose pass leads to pass and changes to
// changes.
func reviewStation(pass, changes string) factory.Station {
	return factory.Station{
		Name: "review", Tools: []factory.Tool{{Name: "read_pr"}},
		Next: factory.Next{Outcomes: map[string]string{"pass": pass, "changes": changes}},
	}
}

// withMainLineReview makes f's factory review → merge_pr (listing merge_pr) or back to build, with G-1 at review, PR
// #12 open and failures failed PR reads ahead on the fake GitHub, and answers the file holding the PR's head.
func withMainLineReview(t *testing.T, f fixture, failures int) string {
	t.Helper()
	withStations(t, f,
		reviewStation("merge_pr", "build"),
		factory.Station{Name: "merge_pr", Next: to(factory.End), Tools: []factory.Tool{{Name: "merge_pr"}}},
		station("build", to(factory.End)),
	)
	return reviewGitHub(t, f, failures)
}

// reviewGitHub opens PR #12 at the review's checkout commit and answers the file holding its head, to move it.
func reviewGitHub(t *testing.T, f fixture, failures int) string {
	t.Helper()
	setPR(t, f, 12)
	headFile := filepath.Join(t.TempDir(), "head")
	if err := os.WriteFile(headFile, []byte(checkoutCommit(t, f)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gh := &failingGitHub{failures: failures}
	gh.state, gh.threads, gh.headFile = "open", reviewThreadsAnswer(), headFile
	f.runner.Pulls = githubClient(t, gh)
	return headFile
}

// checkoutCommit is the commit a review of G-1 checks out: the one commit of f's clone, where G-1's branch starts.
func checkoutCommit(t *testing.T, f fixture) string {
	t.Helper()
	return strings.TrimSpace(gitIn(t, f.clone, "rev-parse", "main"))
}

// withSpawnedReview makes f's factory a build station that may spawn at review, whose outcomes lead to end and build,
// with G-1 at build and PR #12 open, and answers the file holding the PR's head.
func withSpawnedReview(t *testing.T, f fixture) string {
	t.Helper()
	withStations(t, f,
		factory.Station{Name: "build", Next: to(factory.End), Spawns: []string{"review"}},
		reviewStation(factory.End, "build"),
	)
	return reviewGitHub(t, f, 0)
}

// spawnedReviewClaude makes the build agent spawn a review that runs review, then finish once collected.
func spawnedReviewClaude(t *testing.T, runner *engine.Runner, review string) {
	t.Helper()
	spawningClaude(t, runner, `if [ -n "$resume" ]; then finish_ok; else tool spawn '`+spawnArgs+`'; tool wait '{}'; fi`, review)
}

// mainLineReviewClaude makes the review agent run review, then finish_ok when resumed.
func mainLineReviewClaude(t *testing.T, runner *engine.Runner, review string) {
	t.Helper()
	scriptedClaude(t, runner, review, "finish_ok")
}

// movedHeadReview reads the PR, moves its head to def456 and passes, then reads and passes again.
func movedHeadReview(dir, headFile string) string {
	return "tool read_pr '{}' '" + filepath.Join(dir, "read1") + "'\necho def456 > '" + headFile + "'\n" +
		"finish '" + passArgs + "' '" + filepath.Join(dir, "first") + "'\n" +
		"tool read_pr '{}' '" + filepath.Join(dir, "read2") + "'\n" +
		"finish '" + passArgs + "' '" + filepath.Join(dir, "second") + "'"
}

// reviewPath is a way a review runs: spawned from build or on the main line; with it set up on f, claude runs review.
type reviewPath struct {
	name  string
	setUp func(t *testing.T, f fixture) (headFile string)
	run   func(t *testing.T, runner *engine.Runner, review string)
}

var reviewPaths = []reviewPath{
	{
		name: "Spawned", setUp: withSpawnedReview,
		run: spawnedReviewClaude,
	},
	{
		name: "MainLine", setUp: func(t *testing.T, f fixture) string { return withMainLineReview(t, f, 0) },
		run: mainLineReviewClaude,
	},
}

// reviewedHeadOfReview is the reviewed head stored on G-1's first run at review.
func reviewedHeadOfReview(t *testing.T, f fixture) string {
	t.Helper()
	for _, r := range runsOfG1(t, f) {
		if r.Station != "review" {
			continue
		}
		head, err := f.store.ReviewedHead(t.Context(), r.ID)
		if err != nil {
			t.Fatalf("reviewed head of run %d: %v", r.ID, err)
		}
		return head
	}
	t.Fatal("G-1 has no run at review")
	return ""
}

func TestSpawnedReview_StoresThePRHeadWhenItPassesAndNoneOnChanges(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		args string
		want string
	}{
		{name: "Pass", args: passArgs, want: "checkout"},
		{name: "Changes", args: changesArgs, want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given G-1 at build, whose agent spawns a review, which finishes with the case's outcome without calling
			// read_pr while PR #12's head is the review's checkout commit
			f := newFixture(t, "")
			withSpawnedReview(t, f)
			spawnedReviewClaude(t, f.runner, "finish '"+tt.args+"'")

			// When the runner runs once
			runOnce(t, f.runner)

			// Then the review's run row holds the case's reviewed head
			want := tt.want
			if want == "checkout" {
				want = checkoutCommit(t, f)
			}
			if got := reviewedHeadOfReview(t, f); got != want {
				t.Errorf("reviewed head = %q, want %q", got, want)
			}
		})
	}
}

func TestMainLineReview_StoresThePRHeadOnAnExitToTheMergeStationAndNoneBackToBuild(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		args string
		want string
	}{
		{name: "PassToMergePR", args: passArgs, want: "checkout"},
		{name: "ChangesToBuild", args: changesArgs, want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given G-1 at review, whose agent finishes with the case's outcome without calling read_pr while PR #12's
			// head is the review's checkout commit
			f := newFixture(t, "")
			withMainLineReview(t, f, 0)
			scriptedClaude(t, f.runner, "finish '"+tt.args+"'", "finish_ok")

			// When the runner runs once
			runOnce(t, f.runner)

			// Then the review's run row holds the case's reviewed head
			want := tt.want
			if want == "checkout" {
				want = checkoutCommit(t, f)
			}
			if got := reviewedHeadOfReview(t, f); got != want {
				t.Errorf("reviewed head = %q, want %q", got, want)
			}
		})
	}
}

func TestMainLineReview_RefusesFinishWhileThePRHeadCannotBeReadAndAcceptsItOnceGitHubRecovers(t *testing.T) {
	t.Parallel()

	// Given G-1 at review with GitHub failing its first PR read, and a review agent that finishes pass twice
	f := newFixture(t, "")
	withMainLineReview(t, f, 1)
	down := &failingGitHub{failures: 1}
	_, githubErr := githubClient(t, down).PullRequest(t.Context(), "acme/widgets", 12)
	if githubErr == nil {
		t.Fatal("the failing fake GitHub answered the PR read")
	}
	dir := t.TempDir()
	first, second := filepath.Join(dir, "first"), filepath.Join(dir, "second")
	scriptedClaude(t, f.runner, "finish '"+passArgs+"' '"+first+"'\nfinish '"+passArgs+"' '"+second+"'", "finish_ok")

	// When the runner runs once
	runOnce(t, f.runner)

	// Then the first finish is refused with GitHub's error, the run stayed running for the second, which is accepted,
	// and the review run stores the head
	wantAnswer(t, "first finish", first, "cannot finish the review yet: the pull request's head commit could not be "+
		"read ("+githubErr.Error()+"); call finish again")
	wantAnswer(t, "second finish", second, "")
	if got, want := reviewedHeadOfReview(t, f), checkoutCommit(t, f); got != want {
		t.Errorf("reviewed head = %q, want %q", got, want)
	}
}

func TestReview_StoresTheReadHeadWhenItPassesWithThePRUnchanged(t *testing.T) {
	t.Parallel()

	for _, path := range reviewPaths {
		t.Run(path.name, func(t *testing.T) {
			// Given G-1's review, which calls read_pr and finishes pass while PR #12's head stays at the checkout commit
			f := newFixture(t, "")
			path.setUp(t, f)
			dir := t.TempDir()
			read, finished := filepath.Join(dir, "read"), filepath.Join(dir, "finish")
			path.run(t, f.runner, "tool read_pr '{}' '"+read+"'\nfinish '"+passArgs+"' '"+finished+"'")

			// When the runner runs once
			runOnce(t, f.runner)

			// Then read_pr names the head, the pass is accepted and the review stores it as its reviewed head
			head := checkoutCommit(t, f)
			if answer := readToolAnswer(t, read); answer.IsError ||
				!strings.HasPrefix(answer.Content[0].Text, "Head commit: "+head+"\n") {
				t.Errorf("read_pr answer = %+v, want it to start with the head commit %s", answer, head)
			}
			wantAnswer(t, "finish", finished, "")
			if got := reviewedHeadOfReview(t, f); got != head {
				t.Errorf("reviewed head = %q, want %q", got, head)
			}
		})
	}
}

func TestReview_RefusesAPassAfterThePRHeadMovedAndAcceptsItAfterANewReadPR(t *testing.T) {
	t.Parallel()

	for _, path := range reviewPaths {
		t.Run(path.name, func(t *testing.T) {
			// Given G-1's review, which reads PR #12 at the checkout commit, sees its head move to def456 and finishes
			// pass, then reads it again and finishes pass again
			f := newFixture(t, "")
			headFile := path.setUp(t, f)
			dir := t.TempDir()
			path.run(t, f.runner, movedHeadReview(dir, headFile))

			// When the runner runs once
			runOnce(t, f.runner)

			// Then the first pass is refused naming both commits, the second is accepted and stores def456
			wantAnswer(t, "first finish", filepath.Join(dir, "first"), "cannot pass the review: you read "+
				checkoutCommit(t, f)+" but pull request #12 is now at def456; call read_pr to read the new diff, then "+
				"finish again")
			wantAnswer(t, "second finish", filepath.Join(dir, "second"), "")
			if got := reviewedHeadOfReview(t, f); got != "def456" {
				t.Errorf("reviewed head = %q, want def456", got)
			}
		})
	}
}

func TestReview_FinishesWithChangesAfterThePRHeadMovedAndStoresNoReviewedHead(t *testing.T) {
	t.Parallel()

	for _, path := range reviewPaths {
		t.Run(path.name, func(t *testing.T) {
			// Given G-1's review, which reads PR #12 at the checkout commit, sees its head move to def456 and asks for changes
			f := newFixture(t, "")
			headFile := path.setUp(t, f)
			finished := filepath.Join(t.TempDir(), "finish")
			path.run(t, f.runner, "tool read_pr '{}'\necho def456 > '"+headFile+"'\nfinish '"+changesArgs+"' '"+finished+"'")

			// When the runner runs once
			runOnce(t, f.runner)

			// Then the finish is accepted and the review stores no reviewed head
			wantAnswer(t, "finish", finished, "")
			if got := reviewedHeadOfReview(t, f); got != "" {
				t.Errorf("reviewed head = %q, want none", got)
			}
		})
	}
}

func TestReview_RefusesAPassWithoutReadPRAfterThePRHeadMovedPastTheCheckout(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		then string
		want string
	}{
		{name: "ThenReadPRAndPass", then: "tool read_pr '{}'\nfinish '" + passArgs + "'", want: "def456"},
		{name: "ThenChanges", then: "finish '" + changesArgs + "'", want: ""},
	}
	for _, path := range reviewPaths {
		for _, tt := range tests {
			t.Run(path.name+"/"+tt.name, func(t *testing.T) {
				// Given G-1's review, which never calls read_pr before PR #12's head moves past its checkout commit to
				// def456 and it finishes pass, then goes on as the case says
				f := newFixture(t, "")
				headFile := path.setUp(t, f)
				first := filepath.Join(t.TempDir(), "first")
				path.run(t, f.runner, "echo def456 > '"+headFile+"'\nfinish '"+passArgs+"' '"+first+"'\n"+tt.then)

				// When the runner runs once
				runOnce(t, f.runner)

				// Then the pass is refused naming both commits, and the review stores only the case's reviewed head
				wantAnswer(t, "first finish", first, "cannot pass the review: you read "+checkoutCommit(t, f)+
					" but pull request #12 is now at def456; call read_pr to read the new diff, then finish again")
				if got := reviewedHeadOfReview(t, f); got != tt.want {
					t.Errorf("reviewed head = %q, want %q", got, tt.want)
				}
			})
		}
	}
}

func TestReview_RefusesAPassWithNeitherACheckoutCommitNorAReadPR(t *testing.T) {
	t.Parallel()

	for _, path := range reviewPaths {
		t.Run(path.name, func(t *testing.T) {
			// Given G-1's review, whose store keeps no read head, which finishes pass without calling read_pr while
			// PR #12 is at its checkout commit, then asks for changes
			f := newFaultFixture(t, func(fs *faultStore) {
				fs.setReadHead = func(context.Context, int64, string) error { return nil }
			})
			path.setUp(t, f)
			first := filepath.Join(t.TempDir(), "first")
			path.run(t, f.runner, "finish '"+passArgs+"' '"+first+"'\nfinish '"+changesArgs+"'")

			// When the runner runs once
			runOnce(t, f.runner)

			// Then the pass is refused asking for read_pr, and the review stores no reviewed head
			wantAnswer(t, "first finish", first, "cannot pass the review: no commit of pull request #12 is known to "+
				"be the one you read; call read_pr to read its diff, then finish again")
			if got := reviewedHeadOfReview(t, f); got != "" {
				t.Errorf("reviewed head = %q, want none", got)
			}
		})
	}
}

func TestReview_HoldsACodexReviewResumedWithoutAThreadToItsCheckoutCommit(t *testing.T) {
	// Given G-1's codex review, held at review for person_reply after a pass from a turn that named no thread, then
	// alice's reply on PR #12, whose head stays at the checkout commit, and a fresh exec that passes without read_pr
	f := newFixture(t, "")
	review := reviewStation("merge_pr", "build")
	review.Provider, review.WaitsFor = factory.ProviderCodex, factory.WaitPersonReply
	withStations(t, f, review,
		factory.Station{Name: "merge_pr", Next: to(factory.End), Tools: []factory.Tool{{Name: "merge_pr"}}},
		station("build", to(factory.End)),
	)
	f.runner.Definition.Current().Factories[0].Model = ""
	setPR(t, f, 12)
	headFile := filepath.Join(t.TempDir(), "head")
	if err := os.WriteFile(headFile, []byte(checkoutCommit(t, f)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gh := &approvalGitHub{state: "open", threads: reviewThreadsAnswer(), headFile: headFile}
	f.runner.Pulls = githubClient(t, gh)
	f.runner.Trust = github.NewTrust("factory-bot", []string{"alice"})
	second := filepath.Join(t.TempDir(), "second")
	countingCodex(t, `if [ "$n" -eq 1 ]; then finish '`+passArgs+`'; else finish '`+passArgs+`' '`+second+`'; fi
sed -n '$p' '`+testdataPath(t, "codex/success.jsonl")+`'`)
	runOnce(t, f.runner)
	gh.mu.Lock()
	gh.threads = reviewThreadsAnswer(ghComment("alice", "Check the label too."))
	gh.mu.Unlock()

	// When the waits are checked and the runner runs once
	checkWaits(t, f.runner)
	runOnce(t, f.runner)

	// Then the resumed review's pass is accepted for the checkout commit
	if out := readFile(t, second); strings.Contains(out, "cannot pass") {
		t.Errorf("second finish = %q, want it accepted", out)
	}
	runs := runsOfG1(t, f)
	head, err := f.store.ReviewedHead(t.Context(), runs[len(runs)-1].ID)
	if err != nil || head != checkoutCommit(t, f) {
		t.Errorf("reviewed head of the resumed run = %q, %v; want %s", head, err, checkoutCommit(t, f))
	}
}

func TestReview_HoldsACodexReviewRepliedToWithoutAThreadToItsCheckoutCommitNotItsEarlierReadPR(t *testing.T) {
	// Given G-1's codex review, whose first turn reads PR #12 after its head moved past the checkout to def456 and asks
	// the person without naming a thread, then a reply and a fresh exec that passes without read_pr
	f := newFixture(t, "")
	headFile := withMainLineReview(t, f, 0)
	codexStation(f, "")
	f.runner.Definition.Current().Factories[0].Stations[0].Tools = []factory.Tool{
		{Name: "read_pr"}, {Name: "ask_person"},
	}
	second := filepath.Join(t.TempDir(), "second")
	countingCodex(t, `if [ "$n" -eq 1 ]; then echo def456 > '`+headFile+`'; tool read_pr '{}'
tool ask_person '{"question":"Which label?"}'; else finish '`+passArgs+`' '`+second+`'; fi
sed -n '$p' '`+testdataPath(t, "codex/success.jsonl")+`'`)
	parkG1(t, f)

	// When the person replies and the runner runs once
	if err := f.runner.Reply(t.Context(), "G", 1, "review", 1, "Blue", nil); err != nil {
		t.Fatalf("Reply: %v", err)
	}
	runOnce(t, f.runner)

	// Then the fresh exec's pass is refused for its checkout commit, which is not the PR's head
	wantAnswer(t, "second finish", second, "cannot pass the review: you read "+checkoutCommit(t, f)+
		" but pull request #12 is now at def456; call read_pr to read the new diff, then finish again")
}

func TestReview_HoldsACodexReviewRemindedWithoutAThreadToItsCheckoutCommitNotItsEarlierReadPR(t *testing.T) {
	// Given G-1's codex review, whose first turn reads PR #12 after its head moved past the checkout to def456 and ends
	// without finish or a thread, and whose fresh reminder exec passes without read_pr
	f := newFixture(t, "")
	headFile := withMainLineReview(t, f, 0)
	codexStation(f, "")
	f.runner.Definition.Current().Factories[0].Stations[0].Tools = []factory.Tool{{Name: "read_pr"}}
	second := filepath.Join(t.TempDir(), "second")
	countingCodex(t, `if [ "$n" -eq 1 ]; then echo def456 > '`+headFile+`'; tool read_pr '{}'
else finish '`+passArgs+`' '`+second+`'; fi
sed -n '$p' '`+testdataPath(t, "codex/success.jsonl")+`'`)

	// When the runner runs once
	runOnce(t, f.runner)

	// Then the fresh exec's pass is refused for its checkout commit, which is not the PR's head
	wantAnswer(t, "second finish", second, "cannot pass the review: you read "+checkoutCommit(t, f)+
		" but pull request #12 is now at def456; call read_pr to read the new diff, then finish again")
}

func TestReview_AcceptsAPassFromTheCheckoutAloneOnAResumedReturnVisit(t *testing.T) {
	t.Parallel()

	// Given G-1 at a context: resume review that asks for changes, a build that sends it back, PR #12 at the checkout
	// commit, and a second review that resumes the first one's session and passes without read_pr
	f := newFixture(t, "")
	review := reviewStation(factory.End, "build")
	review.Context = "resume"
	withStations(t, f, review, station("build", to("review")))
	reviewGitHub(t, f, 0)
	passed := filepath.Join(t.TempDir(), "pass")
	starts := recordedClaude(t, f.runner, finishWith("changes"), "finish_ok", "finish '"+passArgs+"' '"+passed+"'")

	// When the runner runs once
	runOnce(t, f.runner)

	// Then the second review resumed its session and its pass is accepted on the commit it checked out
	if got := starts(); len(got) < 3 || got[2].resume != recordedSession {
		t.Fatalf("claude starts = %+v, want the third to resume %s", got, recordedSession)
	}
	wantAnswer(t, "pass", passed, "")
}
