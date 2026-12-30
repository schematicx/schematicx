package engine_test

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
)

// afterReviewsRead is Pulls that calls then once GitHub answered a read of a PR's reviews.
type afterReviewsRead struct {
	engine.Pulls
	then func()
}

func (p afterReviewsRead) Reviews(ctx context.Context, repo string, number int) ([]github.Review, error) {
	reviews, err := p.Pulls.Reviews(ctx, repo, number)
	p.then()
	return reviews, err
}

// waitStationRequiring gives the exit of f's wait station, its second station, which leads to deploy, requires.
func waitStationRequiring(f fixture, requires factory.Requires) {
	f.engine.Definition.Current().Factories[0].Stations[1].Next = factory.Next{
		Station: "deploy", Requires: map[string]*factory.Requires{"": &requires},
	}
}

// keepIdentityVerdict stores identity's review of G-1's head abc123 with verdict on G-1's first run.
func keepIdentityVerdict(t *testing.T, f fixture, identity, verdict string) {
	t.Helper()
	runs, err := f.store.Runs(t.Context(), "G", 1)
	if err != nil || len(runs) == 0 {
		t.Fatalf("runs of G-1 = %v, %v", runs, err)
	}
	review := factory.PostedReview{
		Identity: identity, Login: identity + "-bot", Verdict: verdict, Commit: "abc123", ReviewID: 100,
		URL: "https://github.com/acme/widgets/pull/12", At: now.Add(-time.Minute),
	}
	if err := f.store.SaveRunReview(t.Context(), runs[0].ID, review); err != nil {
		t.Fatalf("save review: %v", err)
	}
}

func TestCheckWaits_KeepsAnApprovalWaitStationWaitingWhileItsExitsIdentityHasNotApproved(t *testing.T) {
	t.Parallel()

	// Given G-1 waiting at approve, whose exit requires altair's approval, and alice's approval of the head
	gh := &approvalGitHub{}
	f := approvalFixture(t, gh)
	waitStationRequiring(f, factory.Requires{Approved: []string{"altair"}})
	gh.review("alice", "APPROVED", "abc123")

	// When the engine checks the waits
	checkWaits(t, f.engine)

	// Then G-1 still waits at approve
	assertAtApprove(t, f)
}

func TestCheckWaits_MovesFromAnApprovalWaitStationOnceItsExitsIdentityApprovedToo(t *testing.T) {
	t.Parallel()

	// Given G-1 waiting at approve, whose exit requires altair's approval, alice's approval of the head, and altair's
	// approval kept in the store
	gh := &approvalGitHub{}
	f := approvalFixture(t, gh)
	waitStationRequiring(f, factory.Requires{Approved: []string{"altair"}})
	gh.review("alice", "APPROVED", "abc123")
	keepIdentityVerdict(t, f, "altair", "approve")

	// When the engine checks the waits
	checkWaits(t, f.engine)

	// Then G-1 moved on to deploy
	if d := detail(t, f.store); d.Item.Station != "deploy" {
		t.Errorf("G-1 at %q, want deploy", d.Item.Station)
	}
}

func TestCheckWaits_KeepsAnApprovalWaitStationWaitingWhileItsExitsConditionsCannotBeRead(t *testing.T) {
	t.Parallel()

	// Given G-1 waiting at approve, whose exit requires answered threads, alice's approval of the head, and a GitHub
	// that cannot answer for the review threads
	gh := &approvalGitHub{}
	f := approvalFixture(t, gh)
	waitStationRequiring(f, factory.Requires{ThreadsAnswered: true})
	gh.review("alice", "APPROVED", "abc123")

	// When the engine checks the waits
	checkWaits(t, f.engine)

	// Then G-1 still waits at approve
	assertAtApprove(t, f)
}

func TestCheckWaits_KeepsAPRMergedWaitStationWaitingOnTheMergeWhileItsExitsIdentityHasNotApproved(t *testing.T) {
	t.Parallel()

	// Given G-1 waiting at merge, a wait station for pr_merged whose exit requires altair's approval, and PR #12
	// merged
	gh := &prGitHub{}
	f, _, _ := waitStationFixture(t, gh, true)
	runOnce(t, f.engine)
	waitStationRequiring(f, factory.Requires{Approved: []string{"altair"}})
	gh.set("closed", true, 0)

	// When the engine checks the waits
	checkWaits(t, f.engine)

	// Then G-1 still waits at merge
	assertAtWaitStation(t, f)
}

func TestCheckWaits_MovesFromAPRMergedWaitStationOnceThePRMergedAndItsExitsIdentityApproved(t *testing.T) {
	t.Parallel()

	// Given G-1 waiting at merge, a wait station for pr_merged whose exit requires altair's approval, altair's
	// approval kept in the store, and PR #12 merged
	gh := &prGitHub{}
	f, _, _ := waitStationFixture(t, gh, true)
	runOnce(t, f.engine)
	waitStationRequiring(f, factory.Requires{Approved: []string{"altair"}})
	keepIdentityVerdict(t, f, "altair", "approve")
	gh.set("closed", true, 0)

	// When the engine checks the waits
	checkWaits(t, f.engine)

	// Then G-1 moved on to deploy
	if d := detail(t, f.store); d.Item.Station != "deploy" {
		t.Errorf("G-1 at %q, want deploy", d.Item.Station)
	}
}

func TestCheckWaits_MovesFromAWaitStationOnceAPersonMergedThePRTheyApprovedOnlyAnEarlierCommitOf(t *testing.T) {
	t.Parallel()

	// Given G-1 waiting at approve, whose exit requires person's approval, alice's approval of old999 only, and PR #12
	// merged at head abc123
	gh := &approvalGitHub{}
	f := approvalFixture(t, gh)
	waitStationRequiring(f, factory.Requires{Approved: []string{factory.PersonApprover}})
	gh.review("alice", "APPROVED", "old999")
	gh.merge()

	// When the engine checks the waits
	checkWaits(t, f.engine)

	// Then G-1 moved on to deploy
	if d := detail(t, f.store); d.Item.Station != "deploy" {
		t.Errorf("G-1 at %q, want deploy", d.Item.Station)
	}
}

func TestCheckWaits_KeepsAWaitStationWaitingAfterAMergeOnAPersonsEarlierApprovalWhileItsExitsIdentityHasNotApproved(
	t *testing.T,
) {
	t.Parallel()

	// Given G-1 waiting at approve, whose exit requires person's and altair's approval, alice's approval of old999
	// only, no verdict of altair, and PR #12 merged at head abc123
	gh := &approvalGitHub{}
	f := approvalFixture(t, gh)
	waitStationRequiring(f, factory.Requires{Approved: []string{factory.PersonApprover, "altair"}})
	gh.review("alice", "APPROVED", "old999")
	gh.merge()

	// When the engine checks the waits
	checkWaits(t, f.engine)

	// Then G-1 still waits at approve
	assertAtApprove(t, f)
}

func TestCheckWaits_KeepsAWaitStationWaitingAfterAMergeOnAPersonsEarlierApprovalWhileAnotherRequestedChangesEarlier(
	t *testing.T,
) {
	t.Parallel()

	// Given G-1 waiting at approve, whose exit requires person's approval, alice's approval of old999, bob's changes
	// requested on old999, and PR #12 merged at head abc123
	gh := &approvalGitHub{}
	f := approvalFixture(t, gh)
	waitStationRequiring(f, factory.Requires{Approved: []string{factory.PersonApprover}})
	gh.review("alice", "APPROVED", "old999")
	gh.review("bob", "CHANGES_REQUESTED", "old999")
	gh.merge()

	// When the engine checks the waits
	checkWaits(t, f.engine)

	// Then G-1 still waits at approve
	assertAtApprove(t, f)
}

func TestCheckWaits_ReadsTheReviewsOnceInAPassThatMovesAnApprovalWaitStationOnItsExitsPersonApproval(t *testing.T) {
	t.Parallel()

	// Given G-1 waiting at approve, whose exit requires a person's approval, and alice's approval of the head
	gh := &approvalGitHub{}
	f := approvalFixture(t, gh)
	waitStationRequiring(f, factory.Requires{Approved: []string{factory.PersonApprover}})
	gh.review("alice", "APPROVED", "abc123")
	gh.reads()

	// When the engine checks the waits
	checkWaits(t, f.engine)

	// Then G-1 moved on to deploy, and PR #12's reviews were read once
	if d := detail(t, f.store); d.Item.Station != "deploy" {
		t.Errorf("G-1 at %q, want deploy", d.Item.Station)
	}
	if got := gh.reads(); got != 1 {
		t.Errorf("reviews reads = %d, want 1", got)
	}
}

func TestCheckWaits_KeepsAnApprovalWaitStationWaitingWhenItsExitsOutsideReviewerRefusesAHeadPushedDuringThePass(
	t *testing.T,
) {
	t.Parallel()

	// Given G-1 waiting at approve, whose exit requires coderabbit's approval, alice's and coderabbit's approvals of
	// head abc123, and a push of def456 that coderabbit requests changes on once GitHub answered a read of the reviews
	headFile := filepath.Join(t.TempDir(), "head")
	if err := os.WriteFile(headFile, []byte("abc123\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gh := &approvalGitHub{headFile: headFile}
	f := approvalFixture(t, gh)
	waitStationRequiring(f, factory.Requires{Approved: []string{"coderabbit"}})
	f.engine.OutsideReviewers = map[string]string{"coderabbit": coderabbitLogin}
	f.engine.Trust = github.NewTrust("factory-bot", []string{"alice", coderabbitLogin})
	gh.review("alice", "APPROVED", "abc123")
	gh.review(coderabbitLogin, "APPROVED", "abc123")
	var push sync.Once
	f.engine.Pulls = afterReviewsRead{Pulls: f.engine.Pulls, then: func() {
		push.Do(func() {
			if err := os.WriteFile(headFile, []byte("def456\n"), 0o600); err != nil {
				t.Error(err)
			}
			gh.review(coderabbitLogin, "CHANGES_REQUESTED", "def456")
		})
	}}

	// When the engine checks the waits
	checkWaits(t, f.engine)

	// Then G-1 still waits at approve
	assertAtApprove(t, f)
}
