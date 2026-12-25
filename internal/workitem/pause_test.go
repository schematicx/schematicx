package workitem_test

import (
	"net/http"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/workitem"
)

func TestPollOnce_AdmitsNoLabelledIssueWhilePausedAndAdmitsItAfterResume(t *testing.T) {
	// Given acme/widgets#7 labelled factory:g and ready, a labeler, and a paused poller
	f := newPoller(t, &fakeGitHub{repos: map[string][]fakeIssue{"acme/widgets": {{number: 7, labels: []string{"factory:g", "ready"}}}}})
	labels := &fakeLabeler{}
	f.poller.Labels = labels
	paused := true
	f.poller.Paused = func() bool { return paused }

	// When polling while paused, then again after the pause ends
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	whilePaused, labelsWhilePaused := f.issues(t), len(labels.calls)
	paused = false
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Then the paused poll admitted nothing and wrote no label, and the poll after resume admitted #7
	if len(whilePaused) != 0 || labelsWhilePaused != 0 {
		t.Errorf("while paused admitted %v and made %d label calls, want none", whilePaused, labelsWhilePaused)
	}
	if diff := cmp.Diff([]int{7}, f.issues(t)); diff != "" {
		t.Errorf("admitted issues after resume (-want +got):\n%s", diff)
	}
}

// pauseGate is a stand-in for the runner's Admit: it calls each start until pause is called.
type pauseGate struct {
	mu     sync.Mutex
	paused bool
}

func (g *pauseGate) pause() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.paused = true
}

func (g *pauseGate) admit(start func() error) (bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.paused {
		return false, nil
	}
	return true, start()
}

func TestPollOnce_AdmitsNoIssueWhenThePauseComesWhileItsListingIsRead(t *testing.T) {
	// Given acme/widgets#7 labelled factory:g and ready, a labeler, and a GitHub that pauses the factory while it
	// answers the listing of issues
	gate := &pauseGate{}
	gh := &fakeGitHub{repos: map[string][]fakeIssue{"acme/widgets": {{number: 7, labels: []string{"factory:g", "ready"}}}}}
	gh.whileListing = gate.pause
	f := newPoller(t, gh)
	labels := &fakeLabeler{}
	f.poller.Labels = labels
	f.poller.Admit = gate.admit

	// When polling
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Then nothing was admitted and no label was written
	if got := f.issues(t); len(got) != 0 || len(labels.calls) != 0 {
		t.Errorf("admitted %v and made %d label calls, want none", got, len(labels.calls))
	}
}

func TestPollOnce_APausedPassThatListsIssuesClearsAnEarlierProblemAndAdmitsNothing(t *testing.T) {
	// Given a problem stored by a pass answered 401, then a pause, and acme/widgets#7 labelled factory:g and ready
	fake := &fakeGitHub{repos: map[string][]fakeIssue{"acme/widgets": {{number: 7, labels: []string{"factory:g", "ready"}}}}}
	f := newPoller(t, fake)
	changes := 0
	f.poller.ProblemChanged = func() { changes++ }
	fake.answerWith(http.StatusUnauthorized)
	_ = f.poller.PollOnce(t.Context())
	f.poller.Paused = func() bool { return true }

	// When GitHub answers again and a paused pass runs
	fake.answerWith(0)
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Then the problem is cleared and announced, and no work item was admitted
	if problem := f.poller.Problem(); problem != nil {
		t.Errorf("problem = %+v, want nil", problem)
	}
	if changes != 2 {
		t.Errorf("problem changes = %d, want 2: on the failure and on the recovery", changes)
	}
	if got := f.issues(t); len(got) != 0 {
		t.Errorf("admitted %v, want none", got)
	}
}

func TestPollOnce_APausedPassAnswered401StoresTheProblem(t *testing.T) {
	// Given a paused poller and acme/widgets#7 labelled factory:g and ready
	fake := &fakeGitHub{repos: map[string][]fakeIssue{"acme/widgets": {{number: 7, labels: []string{"factory:g", "ready"}}}}}
	f := newPoller(t, fake)
	f.poller.Paused = func() bool { return true }

	// When the listing answers 401
	fake.answerWith(http.StatusUnauthorized)
	err := f.poller.PollOnce(t.Context())

	// Then the pass fails, the problem says to sign in with gh, and no work item exists
	if err == nil {
		t.Fatal("PollOnce error = nil, want the 401")
	}
	want := &workitem.GitHubProblem{Tool: "gh", Fix: "gh auth login"}
	if diff := cmp.Diff(want, f.poller.Problem()); diff != "" {
		t.Errorf("problem (-want +got):\n%s", diff)
	}
	if got := f.issues(t); len(got) != 0 {
		t.Errorf("work items %v, want none", got)
	}
}
