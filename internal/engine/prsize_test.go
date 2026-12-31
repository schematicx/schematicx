package engine_test

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/gateway"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/runner"
	"github.com/schematicx/schematicx/internal/sqlite"
	"github.com/schematicx/schematicx/internal/usage"
)

// Recreates the measuring cases of PullRequestSizes and MergedPullRequestSizing of the old engine at 723c29a5.

// squashMergedAt is the committer date of the squash commits the tests push, two hours east of UTC.
const squashMergedAt = "2026-12-15T10:30:00+02:00"

// squashOrigin is the path of f's stand-in GitHub, with origin/HEAD set in f's clone to its main.
func squashOrigin(t *testing.T, f fixture) string {
	t.Helper()
	gitIn(t, f.clone, "remote", "set-head", "origin", "main")
	return f.origin
}

// pushSquash commits files to origin's main in a clone of its own, with subject and the committer date
// squashMergedAt, and returns the commit.
func pushSquash(t *testing.T, origin, subject string, files map[string]string) string {
	t.Helper()
	work, sha := commitSquash(t, origin, subject, files)
	gitIn(t, work, "push", "--quiet", "--force", "origin", "HEAD:main")
	return sha
}

// commitSquash commits files on origin's main in a clone of its own, as pushSquash does, without pushing it, and
// returns the clone and the commit.
func commitSquash(t *testing.T, origin, subject string, files map[string]string) (work, sha string) {
	t.Helper()
	work = t.TempDir()
	gitIn(t, work, "clone", "--quiet", origin, ".")
	for name, content := range files {
		path := filepath.Join(work, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	gitIn(t, work, "add", "-A")
	commit := exec.CommandContext(t.Context(), "git", "-C", work, "-c", "user.name=test", "-c", "user.email=test",
		"commit", "--quiet", "-m", subject)
	commit.Env = append(os.Environ(), "GIT_COMMITTER_DATE="+squashMergedAt)
	if out, err := commit.CombinedOutput(); err != nil {
		t.Fatalf("commit: %v\n%s", err, out)
	}
	return work, strings.TrimSpace(gitIn(t, work, "rev-parse", "HEAD"))
}

// addXFiles is the change of PR #7: three lines of code and a lockfile.
var addXFiles = map[string]string{
	"src/x.go":          "package x\n\nfunc X() {}\n\nvar y = 1\n",
	"package-lock.json": "{\n  \"name\": \"widgets\",\n  \"lockfileVersion\": 3\n}\n",
}

// sizeOf reads the stored size of acme/widgets#7, failing the test on anything but a missing row, which is false.
func sizeOf(t *testing.T, f fixture) (usage.PullRequestSize, bool) {
	t.Helper()
	size, err := f.store.PullRequestSize(t.Context(), "acme/widgets", 7)
	if errors.Is(err, sqlite.ErrNotFound) {
		return usage.PullRequestSize{}, false
	}
	if err != nil {
		t.Fatalf("read size: %v", err)
	}
	return size, true
}

func assertEndedDone(t *testing.T, f fixture) {
	t.Helper()
	want := []visit{{Station: "implement", Number: 1, Status: factory.RunDone, Next: factory.End}}
	if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("visits (-want +got):\n%s", diff)
	}
}

func TestEnd_StoresTheSizeOfTheSquashMergedPullRequest(t *testing.T) {
	t.Parallel()

	// Given G-1 with PR #7, squash-merged on origin's main as "Add x (#7)" with a lockfile among its changes
	f := newFixture(t, "")
	sha := pushSquash(t, squashOrigin(t, f), "Add x (#7)", addXFiles)
	setPR(t, f, 7)
	fakeClaude(t, f.engine, "")

	// When G-1's agent finishes and G-1 moves to end
	runOnce(t, f.engine)

	// Then #7's size holds its title without the number, the committer date in UTC, the squash commit and its three
	// lines of code, the lockfile left out
	got, ok := sizeOf(t, f)
	if !ok {
		t.Fatal("no size stored for #7")
	}
	want := usage.PullRequestSize{
		Repo: "acme/widgets", Number: 7, MergeCommit: sha, Title: "Add x",
		MergedAt: time.Date(2026, 12, 15, 8, 30, 0, 0, time.UTC), ChangedLines: 3,
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("size (-want +got):\n%s", diff)
	}
}

func TestEnd_StoresNoSizeForAPullRequestWithoutASquashCommit(t *testing.T) {
	t.Parallel()

	// Given G-1 with PR #7, whose number no commit on origin's main names
	f := newFixture(t, "")
	pushSquash(t, squashOrigin(t, f), "Add y (#8)", addXFiles)
	setPR(t, f, 7)
	fakeClaude(t, f.engine, "")

	// When G-1's agent finishes
	runOnce(t, f.engine)

	// Then G-1 moved to end and #7 has no size
	assertEndedDone(t, f)
	if size, ok := sizeOf(t, f); ok {
		t.Errorf("size = %+v, want none", size)
	}
}

func TestMeasurePullRequest_KeepsTheStoredSizeWhenTheSquashCommitChanged(t *testing.T) {
	t.Parallel()

	// Given G-1 ended with the size of PR #7 stored, after which origin's main got another "Add x (#7)" commit
	f := newFixture(t, "")
	origin := squashOrigin(t, f)
	pushSquash(t, origin, "Add x (#7)", addXFiles)
	setPR(t, f, 7)
	fakeClaude(t, f.engine, "")
	runOnce(t, f.engine)
	before, ok := sizeOf(t, f)
	if !ok {
		t.Fatal("no size stored for #7")
	}
	pushSquash(t, origin, "Add x again (#7)", map[string]string{"src/z.go": "package z\n\nvar z = 1\n"})

	// When measuring #7 again
	if err := f.engine.MeasurePullRequest(t.Context(), "acme/widgets", 7); err != nil {
		t.Fatalf("measure: %v", err)
	}

	// Then the stored size is the first one
	after, _ := sizeOf(t, f)
	if diff := cmp.Diff(before, after); diff != "" {
		t.Errorf("size (-before +after):\n%s", diff)
	}
}

func TestEnd_MeasuresAPullRequestMergedSinceTheClonesLastFetch(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		setUp func(t *testing.T) fixture
	}{
		{name: "runner and engine as separate programs", setUp: newSeparateProgramsFixture},
		{name: "schematicx start", setUp: func(t *testing.T) fixture { return newFixture(t, "") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given G-1 with PR #7, and an agent that squash-merges it on origin's main after the run fetched
			f := tt.setUp(t)
			work, sha := commitSquash(t, squashOrigin(t, f), "Add x (#7)", addXFiles)
			setPR(t, f, 7)
			var logs bytes.Buffer
			f.engine.Logger = slog.New(slog.NewTextHandler(&logs, nil))
			fakeClaude(t, f.engine, "git -C '"+work+"' push --quiet --force origin HEAD:main")

			// When G-1's agent finishes and G-1 moves to end
			runOnce(t, f.engine)

			// Then #7 is measured at its squash commit, with no failed grant or fetch logged
			if size, ok := sizeOf(t, f); !ok || size.MergeCommit != sha {
				t.Errorf("size = %+v (stored %v), want one at %s", size, ok, sha)
			}
			for _, failure := range []string{"grant a read", "fetch the default branch"} {
				if strings.Contains(logs.String(), failure) {
					t.Errorf("logs hold %q:\n%s", failure, logs.String())
				}
			}
		})
	}
}

// assertReadKeysEnded fails unless the gateway gave f's engine a read key, and refuses each one it gave, nor do f's
// logs or stored jobs of G-1's latest run hold one.
func assertReadKeysEnded(t *testing.T, f fixture, logs string) {
	t.Helper()
	reads := f.gateway.readsGranted()
	if len(reads) == 0 {
		t.Fatal("the gateway granted no read")
	}
	runID, _, err := f.store.LatestRunOfPullRequest(t.Context(), "acme/widgets", 7)
	if err != nil {
		t.Fatal(err)
	}
	jobs, err := f.store.JobsOfRun(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	for _, authorization := range reads {
		out, err := exec.CommandContext(t.Context(), "git", "-c", "http.extraHeader=Authorization: "+authorization,
			"ls-remote", f.gateway.url+gateway.GitPrefix+"Acme/Widgets.git").CombinedOutput()
		if err == nil || !strings.Contains(string(out), "403") {
			t.Errorf("fetch with a read key after measuring = %v\n%s, want it answered 403", err, out)
		}
		if strings.Contains(logs, authorization) {
			t.Errorf("logs hold a read key:\n%s", logs)
		}
		for _, job := range jobs {
			if strings.Contains(string(job.Request), authorization) {
				t.Errorf("stored request %s holds a read key", job.Request)
			}
		}
	}
}

func TestMeasurePullRequest_EndsTheReadKeyOnceMeasured(t *testing.T) {
	t.Parallel()

	// Given G-1, whose run ended, with PR #7 squash-merged on origin's main, and a runner with no key of its own
	f := newSeparateProgramsFixture(t)
	sha := pushSquash(t, squashOrigin(t, f), "Add x (#7)", addXFiles)
	setPR(t, f, 7)
	endRunOfG1(t, f)
	var logs bytes.Buffer
	f.engine.Logger = slog.New(slog.NewTextHandler(&logs, nil))

	// When measuring #7
	if err := f.engine.MeasurePullRequest(t.Context(), "acme/widgets", 7); err != nil {
		t.Fatalf("measure: %v", err)
	}

	// Then #7 is measured, and the read key it was fetched with is refused and was neither logged nor stored
	if size, ok := sizeOf(t, f); !ok || size.MergeCommit != sha {
		t.Errorf("size = %+v (stored %v), want one at %s", size, ok, sha)
	}
	assertReadKeysEnded(t, f, logs.String())
}

func TestMeasurePullRequest_EndsTheReadKeyWhenTheMeasureActionFails(t *testing.T) {
	t.Parallel()

	// Given G-1, whose run ended, with PR #7, and no runner to answer the measure action
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	setPR(t, f, 7)
	endRunOfG1(t, f)
	var logs bytes.Buffer
	f.engine.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()

	// When measuring #7 until the caller gives up
	err := f.engine.MeasurePullRequest(ctx, "acme/widgets", 7)

	// Then measuring fails, and the read key granted for it is refused
	if err == nil {
		t.Fatal("measure succeeded, want it to fail with no runner")
	}
	assertReadKeysEnded(t, f, logs.String())
}

// refusingReads is a Remote whose gateway grants no read.
type refusingReads struct{ engine.Remote }

func (refusingReads) GrantRead(context.Context, string, time.Time) (string, string, error) {
	return "", "", errors.New("no gateway took the job")
}

// timedReads is a Remote that keeps until when its last read was granted and how long its last GrantRead and EndRead
// calls may take, 0 for no limit.
type timedReads struct {
	engine.Remote
	until                time.Time
	grantLimit, endLimit time.Duration
}

func (r *timedReads) GrantRead(ctx context.Context, repo string, until time.Time) (string, string, error) {
	r.until = until
	if deadline, ok := ctx.Deadline(); ok {
		r.grantLimit = time.Until(deadline)
	}
	return r.Remote.GrantRead(ctx, repo, until)
}

func (r *timedReads) EndRead(ctx context.Context, id string) error {
	if deadline, ok := ctx.Deadline(); ok {
		r.endLimit = time.Until(deadline)
	}
	return r.Remote.EndRead(ctx, id)
}

func TestMeasurePullRequest_GrantsAReadThatOutlastsEveryTryOfItsAction(t *testing.T) {
	t.Parallel()

	// Given G-1, whose run ended, with PR #7, and a measure action of up to a minute, asked at most twice
	f := newSeparateProgramsFixture(t)
	setPR(t, f, 7)
	endRunOfG1(t, f)
	f.engine.ActionLimit = time.Minute
	reads := &timedReads{Remote: f.engine.Remote}
	f.engine.Remote = reads
	asked := time.Now()

	// When measuring #7
	if err := f.engine.MeasurePullRequest(t.Context(), "acme/widgets", 7); err != nil {
		t.Fatalf("measure: %v", err)
	}

	// Then the read is granted for at least the two minutes the action may take
	if got := reads.until.Sub(asked); got < 2*time.Minute {
		t.Errorf("read granted for %v, want at least 2m", got)
	}
}

func TestMeasurePullRequest_FetchesAfterACleanupHeldItBackPastAReadKeysTime(t *testing.T) {
	t.Parallel()

	// Given G-1, whose run ended, with PR #7 squash-merged on origin's main, a runner with no key of its own, and a
	// clean-up of G-1 the runner has taken and not answered
	f := newSeparateProgramsFixture(t)
	sha := pushSquash(t, squashOrigin(t, f), "Add x (#7)", addXFiles)
	setPR(t, f, 7)
	endRunOfG1(t, f)
	held, release := releaser(t)
	gate := newGatedActions(f.engine)
	gate.hold = func(req runner.ActionRequest) <-chan struct{} {
		if req.Kind == runner.ActionReleaseTmp {
			return held
		}
		return nil
	}
	f.stopJobs()
	f.stopJobs = runJobsThrough(t, f.engine, 1, gate)
	runID, _, err := f.store.LatestRunOfPullRequest(t.Context(), "acme/widgets", 7)
	if err != nil {
		t.Fatal(err)
	}
	cleanup := factory.Cleanup{Kind: factory.CleanupReleaseTmp, WorkItem: "G-1", RunID: runID}
	if _, err := f.store.AddCleanup(t.Context(), cleanup, now); err != nil {
		t.Fatal(err)
	}
	if err := f.engine.SendDueCleanups(t.Context()); err != nil {
		t.Fatal(err)
	}
	receive(t, gate.taken, "take of the clean-up")
	asked := make(chan string, 1)
	f.engine.AfterActionAsked(func(ref string) { asked <- ref })

	// When measuring #7 waits for the clean-up until every read key given by then has expired
	measured := make(chan error, 1)
	go func() { measured <- f.engine.MeasurePullRequest(t.Context(), "acme/widgets", 7) }()
	receive(t, asked, "measure action")
	f.gateway.expireReads(t)
	release()

	// Then #7 is measured at its squash commit, which only a fetch brings into the clone
	if err := receive(t, measured, "end of measuring"); err != nil {
		t.Fatalf("measure: %v", err)
	}
	if size, ok := sizeOf(t, f); !ok || size.MergeCommit != sha {
		t.Errorf("size = %+v (stored %v), want one at %s", size, ok, sha)
	}
}

func TestMeasurePullRequest_DoesNotWaitLongForAGatewayThatIsAway(t *testing.T) {
	t.Parallel()

	// Given G-1, whose run ended, with PR #7, and the default time limits
	f := newSeparateProgramsFixture(t)
	setPR(t, f, 7)
	endRunOfG1(t, f)
	reads := &timedReads{Remote: f.engine.Remote}
	f.engine.Remote = reads

	// When measuring #7
	if err := f.engine.MeasurePullRequest(t.Context(), "acme/widgets", 7); err != nil {
		t.Fatalf("measure: %v", err)
	}

	// Then granting and ending the read may each take at most a minute, as measuring and a shutdown wait for them
	for call, limit := range map[string]time.Duration{"granting": reads.grantLimit, "ending": reads.endLimit} {
		if limit <= 0 || limit > time.Minute {
			t.Errorf("time limit of %s the read = %v, want one of at most 1m", call, limit)
		}
	}
}

func TestEnd_MeasuresWithWhatTheCloneHasWhenNoReadIsGranted(t *testing.T) {
	t.Parallel()

	// Given G-1 with PR #7, squash-merged on main and fetched into the clone, a runner with no key of its own, and a
	// gateway that grants no read
	f := newSeparateProgramsFixture(t)
	origin := squashOrigin(t, f)
	sha := pushSquash(t, origin, "Add x (#7)", addXFiles)
	gitIn(t, f.clone, "-c", "http.extraHeader=Authorization: "+f.gateway.RunnerAuthorization(), "fetch", "--quiet",
		"origin")
	setPR(t, f, 7)
	var logs bytes.Buffer
	f.engine.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	f.engine.Remote = refusingReads{Remote: f.engine.Remote}
	fakeClaude(t, f.engine, "")

	// When G-1's agent finishes and G-1 moves to end
	runOnce(t, f.engine)

	// Then G-1 moved to end, the refused read and the failed fetch are logged, and #7 is measured at the commit the
	// clone has
	assertEndedDone(t, f)
	for _, want := range []string{"no gateway took the job", "fetch the default branch"} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("logs lack %q:\n%s", want, logs.String())
		}
	}
	if size, ok := sizeOf(t, f); !ok || size.MergeCommit != sha {
		t.Errorf("size = %+v (stored %v), want one at %s", size, ok, sha)
	}
}

func TestEnd_MeasuresWithWhatTheCloneHasWhenTheFetchFails(t *testing.T) {
	t.Parallel()

	// Given G-1 with PR #7, squash-merged on main and fetched into the clone, and an agent that removes origin
	f := newFixture(t, "")
	origin := squashOrigin(t, f)
	sha := pushSquash(t, origin, "Add x (#7)", addXFiles)
	gitAsRunner(t, f, "fetch", "--quiet", "origin")
	setPR(t, f, 7)
	var logs bytes.Buffer
	f.engine.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	fakeClaude(t, f.engine, "rm -rf '"+origin+"'")

	// When G-1's agent finishes
	runOnce(t, f.engine)

	// Then G-1 moved to end, the failed fetch is logged and #7 is measured at the commit the clone has
	assertEndedDone(t, f)
	if !strings.Contains(logs.String(), "fetch the default branch") {
		t.Errorf("logs lack the failed fetch:\n%s", logs.String())
	}
	if size, ok := sizeOf(t, f); !ok || size.MergeCommit != sha {
		t.Errorf("size = %+v (stored %v), want one at %s", size, ok, sha)
	}
}

func TestMeasureUnmeasured_StoresThePullRequestOnceItsSquashCommitIsOnMain(t *testing.T) {
	t.Parallel()

	// Given G-1 ended with PR #7 before any commit on origin's main named it, so #7 has no size
	f := newFixture(t, "")
	origin := squashOrigin(t, f)
	setPR(t, f, 7)
	fakeClaude(t, f.engine, "")
	runOnce(t, f.engine)
	if size, ok := sizeOf(t, f); ok {
		t.Fatalf("size at end = %+v, want none", size)
	}
	sha := pushSquash(t, origin, "Add x (#7)", addXFiles)

	// When sweeping the unmeasured pull requests
	f.engine.MeasureUnmeasured(t.Context())

	// Then #7's size is stored from its squash commit
	got, ok := sizeOf(t, f)
	if !ok {
		t.Fatal("no size stored for #7")
	}
	want := usage.PullRequestSize{
		Repo: "Acme/Widgets", Number: 7, MergeCommit: sha, Title: "Add x",
		MergedAt: time.Date(2026, 12, 15, 8, 30, 0, 0, time.UTC), ChangedLines: 3,
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("size (-want +got):\n%s", diff)
	}
}

func TestMeasureUnmeasured_LeavesAMeasuredPullRequestAsItIs(t *testing.T) {
	t.Parallel()

	// Given G-1, whose run ended, with PR #7 measured by a sweep, after which origin's main got another "Add x (#7)"
	// commit
	f := newFixture(t, "")
	origin := squashOrigin(t, f)
	setPR(t, f, 7)
	endRunOfG1(t, f)
	pushSquash(t, origin, "Add x (#7)", addXFiles)
	f.engine.MeasureUnmeasured(t.Context())
	before, ok := sizeOf(t, f)
	if !ok {
		t.Fatal("no size stored for #7 by the first sweep")
	}
	pushSquash(t, origin, "Add x again (#7)", map[string]string{"src/z.go": "package z\n\nvar z = 1\n"})

	// When sweeping again
	f.engine.MeasureUnmeasured(t.Context())

	// Then #7's size is the first one
	after, _ := sizeOf(t, f)
	if diff := cmp.Diff(before, after); diff != "" {
		t.Errorf("size (-before +after):\n%s", diff)
	}
}

func TestMeasureUnmeasured_SkipsThePullRequestOfARepoNotInTheConfig(t *testing.T) {
	t.Parallel()

	// Given G-1 on other/repo with PR #7, and a configured clone of acme/widgets whose main has "Add x (#7)"
	f := newFixtureForItem(t, "", factory.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "other/repo",
		Ticket:  github.Ticket("other/repo", github.Issue{Number: 7, Author: "octocat"}, factory.InProgress),
		Title:   "Label the button",
		Station: "implement",
	}, nil)
	pushSquash(t, squashOrigin(t, f), "Add x (#7)", addXFiles)
	setPR(t, f, 7)

	// When sweeping the unmeasured pull requests
	f.engine.MeasureUnmeasured(t.Context())

	// Then neither repo has a size for #7
	for _, repo := range []string{"other/repo", "acme/widgets"} {
		if size, err := f.store.PullRequestSize(t.Context(), repo, 7); !errors.Is(err, sqlite.ErrNotFound) {
			t.Errorf("size of %s#7 = %+v, %v; want none", repo, size, err)
		}
	}
}

func TestMeasureUnmeasured_LogsAFailedFetchAndMeasuresWithWhatTheCloneHas(t *testing.T) {
	t.Parallel()

	// Given G-1, whose run ended, with PR #7, squash-merged on main and fetched into the clone, after which origin is
	// gone
	f := newFixture(t, "")
	origin := squashOrigin(t, f)
	sha := pushSquash(t, origin, "Add x (#7)", addXFiles)
	gitAsRunner(t, f, "fetch", "--quiet", "origin")
	setPR(t, f, 7)
	endRunOfG1(t, f)
	if err := os.RemoveAll(origin); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	f.engine.Logger = slog.New(slog.NewTextHandler(&logs, nil))

	// When sweeping the unmeasured pull requests
	f.engine.MeasureUnmeasured(t.Context())

	// Then the failed fetch is logged and #7 is measured at the commit the clone has
	if !strings.Contains(logs.String(), "fetch the default branch") {
		t.Errorf("logs lack the failed fetch:\n%s", logs.String())
	}
	if size, ok := sizeOf(t, f); !ok || size.MergeCommit != sha {
		t.Errorf("size = %+v (stored %v), want one at %s", size, ok, sha)
	}
}

func TestCheckWaits_ReturnsWhileThePRItEndedIsStillBeingMeasured(t *testing.T) {
	t.Parallel()

	// Given G-1 held at review until PR #12 merges, PR #12 merged and squash-merged on origin's main, and a gateway
	// whose fetches block until released
	gh := &prGitHub{}
	f := newFixture(t, "")
	review := station("review", to(factory.End))
	review.WaitsFor = factory.WaitPRMerged
	withStations(t, f, review)
	startedAt(t, f, "review", "factory:ready")
	pushSquash(t, squashOrigin(t, f), "Add x (#12)", addXFiles)
	setPR(t, f, 12)
	gh.set("open", false, 0)
	f.engine.Pulls = githubClient(t, gh)
	finishHeld(t, f)
	gh.set("closed", true, 0)
	release := f.gateway.blockFetches(t)

	// When the waits are checked
	checkWaits(t, f.engine)

	// Then CheckWaits has returned with #12 not measured yet, and once the fetch is released #12 is measured
	if _, err := f.store.PullRequestSize(t.Context(), "acme/widgets", 12); !errors.Is(err, sqlite.ErrNotFound) {
		t.Errorf("size of #12 before the fetch ended: err = %v, want not found", err)
	}
	release()
	f.engine.WaitMeasures()
	if _, err := f.store.PullRequestSize(t.Context(), "acme/widgets", 12); err != nil {
		t.Errorf("size of #12 after the fetch ended: %v", err)
	}
}

func TestStopMeasures_EndsTheMeasuringOfAPRWhoseRunnerStopped(t *testing.T) {
	t.Parallel()

	// Given G-1 held at review until PR #12 merges, PR #12 merged, and no runner taking actions after the hold
	gh := &prGitHub{}
	f := newFixture(t, "")
	review := station("review", to(factory.End))
	review.WaitsFor = factory.WaitPRMerged
	withStations(t, f, review)
	startedAt(t, f, "review", "factory:ready")
	setPR(t, f, 12)
	gh.set("open", false, 0)
	f.engine.Pulls = githubClient(t, gh)
	finishHeld(t, f)
	gh.set("closed", true, 0)
	f.stopJobs()
	checkWaits(t, f.engine)

	// When the measures are stopped
	stopped := make(chan struct{})
	go func() {
		f.engine.StopMeasures()
		close(stopped)
	}()

	// Then StopMeasures returns, with #12 not measured
	receive(t, stopped, "return of StopMeasures")
	if _, err := f.store.PullRequestSize(t.Context(), "acme/widgets", 12); !errors.Is(err, sqlite.ErrNotFound) {
		t.Errorf("size of #12: err = %v, want not found", err)
	}
}

func TestMeasureUnmeasured_AWorkWithNoFetchMeasuresOnlyWhatTheCloneHas(t *testing.T) {
	t.Parallel()

	// Given G-1, whose run ended, with PR #7, squash-merged on origin's main but not fetched into the clone, and a Work
	// with no fetch
	f := newFixture(t, "")
	pushSquash(t, squashOrigin(t, f), "Add x (#7)", addXFiles)
	setPR(t, f, 7)
	endRunOfG1(t, f)
	workOf(t, f.engine).Fetch = nil
	var logs bytes.Buffer
	f.engine.Logger = slog.New(slog.NewTextHandler(&logs, nil))

	// When sweeping the unmeasured pull requests
	f.engine.MeasureUnmeasured(t.Context())

	// Then the fetch fails naming the missing fetch, and #7 is not measured, since the clone lacks its squash commit
	if !strings.Contains(logs.String(), runner.ErrNoFetch.Error()) {
		t.Errorf("logs lack the refused fetch:\n%s", logs.String())
	}
	if size, ok := sizeOf(t, f); ok {
		t.Errorf("size = %+v, want none", size)
	}
}

func TestMeasurePullRequest_MeasuresGitHubsDefaultBranchWhenOriginHEADIsUnset(t *testing.T) {
	t.Parallel()

	// Given G-1, whose run ended, with PR #7 squash-merged on origin's main, a clone whose origin/HEAD was removed, and
	// GitHub naming main
	f := newFixture(t, "")
	sha := pushSquash(t, squashOrigin(t, f), "Add x (#7)", addXFiles)
	setPR(t, f, 7)
	endRunOfG1(t, f)
	gitIn(t, f.clone, "remote", "set-head", "origin", "-d")
	f.engine.Pulls = githubClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"full_name":"acme/widgets","default_branch":"main"}`))
	}))

	// When measuring #7
	err := f.engine.MeasurePullRequest(t.Context(), "acme/widgets", 7)
	// Then #7 is measured at its squash commit on main
	if err != nil {
		t.Fatalf("measure: %v", err)
	}
	if size, ok := sizeOf(t, f); !ok || size.MergeCommit != sha {
		t.Errorf("size = %+v (stored %v), want one at %s", size, ok, sha)
	}
}

func TestMeasureUnmeasured_ReportsAPullRequestWhoseDiffFailsAndStoresTheOthers(t *testing.T) {
	t.Parallel()

	// Given origin's main starting over at a root commit "Start (#2)", which has no parent to diff, then "Add x (#7)",
	// with G-1 on PR #7, whose run ended, and G-2 on PR #2, with no run
	f := newFixture(t, "")
	origin := squashOrigin(t, f)
	root := t.TempDir()
	gitIn(t, root, "init", "--quiet", "-b", "main")
	gitIn(t, root, "-c", "user.name=test", "-c", "user.email=test", "commit", "--quiet", "--allow-empty", "-m",
		"Start (#2)")
	gitIn(t, root, "push", "--quiet", "--force", origin, "main")
	sha := pushSquash(t, origin, "Add x (#7)", addXFiles)
	setPR(t, f, 7)
	second, err := f.store.InsertWorkItem(t.Context(), factory.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{Number: 2, Author: "octocat"}, factory.InProgress),
		Title:  "Start", Station: "implement",
	})
	if err != nil {
		t.Fatalf("insert work item: %v", err)
	}
	setPROf(t, f, second, 2)
	endRunOfG1(t, f)
	var logs bytes.Buffer
	f.engine.Logger = slog.New(slog.NewTextHandler(&logs, nil))

	// When sweeping the unmeasured pull requests
	f.engine.MeasureUnmeasured(t.Context())

	// Then #2's failed diff is logged and not stored, and #7 is stored
	if !strings.Contains(logs.String(), "pr=2") {
		t.Errorf("logs lack #2's failure:\n%s", logs.String())
	}
	if size, err := f.store.PullRequestSize(t.Context(), "acme/widgets", 2); !errors.Is(err, sqlite.ErrNotFound) {
		t.Errorf("size of #2 = %+v, %v; want none", size, err)
	}
	if size, ok := sizeOf(t, f); !ok || size.MergeCommit != sha {
		t.Errorf("size of #7 = %+v (stored %v), want one at %s", size, ok, sha)
	}
}

// setPROf records PR number as the work item's of the given number in SQL.
func setPROf(t *testing.T, f fixture, workItem, number int) {
	t.Helper()
	db, err := sql.Open("sqlite", rawDSN(f.dbPath))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(t.Context(), "UPDATE work_items SET pr_number = ? WHERE number = ?",
		number, workItem); err != nil {
		t.Fatal(err)
	}
}

// endRunOfG1 starts a run of G-1 and ends it done.
func endRunOfG1(t *testing.T, f fixture) {
	t.Helper()
	if _, err := f.store.EndRun(t.Context(), startRunOf(t, f, 1), factory.RunDone, "", now); err != nil {
		t.Fatalf("end the run of G-1: %v", err)
	}
}
