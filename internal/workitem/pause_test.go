package workitem_test

import (
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"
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
