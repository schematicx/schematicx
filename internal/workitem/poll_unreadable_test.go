package workitem_test

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/ticket/trackertest"
)

// refusingTracker is a memory tracker whose listings of a repo fail with the error set for it.
type refusingTracker struct {
	*trackertest.Memory
	mu   sync.Mutex
	errs map[string]error
}

func (r *refusingTracker) Started(ctx context.Context, repo, signal string) ([]factory.Ticket, error) {
	r.mu.Lock()
	err := r.errs[repo]
	r.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return r.Memory.Started(ctx, repo, signal)
}

// refuse makes every listing of repo fail with err; nil lists it again.
func (r *refusingTracker) refuse(repo string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.errs == nil {
		r.errs = map[string]error{}
	}
	r.errs[repo] = err
}

func notFound() error {
	return &github.StatusError{Method: "GET", Path: "/repos/acme/widgets/issues", Code: http.StatusNotFound, Status: "404 Not Found"}
}

func unreachable() error {
	return &url.Error{Op: "Get", URL: "https://api.github.com/repos/acme/widgets/issues", Err: errors.New("connection refused")}
}

// newRefusingPoller is newPoller over acme/widgets and acme/gadgets, reading tickets from a refusingTracker holding
// acme/gadgets#3, labelled factory:g and ready by alice, whom the poller trusts, and counting its reading changes.
func newRefusingPoller(t *testing.T) (pollFixture, *refusingTracker, *int) {
	t.Helper()
	f := newPoller(t, &fakeGitHub{})
	tracker := &refusingTracker{Memory: &trackertest.Memory{}}
	err := tracker.Put(factory.Ticket{
		Tracker: "test", Key: "acme/gadgets#3", Title: "Issue 3", CreatedAt: issueCreated, State: factory.ToDo,
		Labels: []string{"factory:g", "ready"},
	}, map[string]string{"factory:g": "alice", "ready": "alice"})
	if err != nil {
		t.Fatal(err)
	}
	f.poller.Tracker = tracker
	f.poller.Trust = github.NewTrust("alice", nil)
	f.poller.Repos = []string{"acme/widgets", "acme/gadgets"}
	changes := 0
	f.poller.ReadingChanged = func() { changes++ }
	return f, tracker, &changes
}

func TestPollOnce_A404NamesTheRepoAsUnreadableAndLeavesGitHubOK(t *testing.T) {
	// Given acme/widgets answering 404
	f, tracker, changes := newRefusingPoller(t)
	f.poller.Repos = []string{"acme/widgets"}
	tracker.refuse("acme/widgets", notFound())

	// When polling once
	_ = f.poller.PollOnce(t.Context())

	// Then acme/widgets is unreadable, there is no GitHub problem and the change was told once
	if diff := cmp.Diff([]string{"acme/widgets"}, f.poller.UnreadableRepos()); diff != "" {
		t.Errorf("unreadable repos (-want +got):\n%s", diff)
	}
	if problem := f.poller.Problem(); problem != nil {
		t.Errorf("problem = %+v, want nil", problem)
	}
	if *changes != 1 {
		t.Errorf("reading changes = %d, want 1", *changes)
	}
}

func TestPollOnce_A404ForOneOfTwoReposNamesOnlyItAndAdmitsFromTheOther(t *testing.T) {
	// Given acme/widgets answering 404 and acme/gadgets#3 labelled
	f, tracker, _ := newRefusingPoller(t)
	tracker.refuse("acme/widgets", notFound())

	// When polling once
	_ = f.poller.PollOnce(t.Context())

	// Then only acme/widgets is unreadable and acme/gadgets#3 is admitted
	if diff := cmp.Diff([]string{"acme/widgets"}, f.poller.UnreadableRepos()); diff != "" {
		t.Errorf("unreadable repos (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"acme/gadgets#3"}, admittedKeys(t, f)); diff != "" {
		t.Errorf("admitted tickets (-want +got):\n%s", diff)
	}
}

func TestPollOnce_ARepoReadAgainIsNoLongerUnreadable(t *testing.T) {
	// Given a poll in which acme/widgets answered 404
	f, tracker, changes := newRefusingPoller(t)
	tracker.refuse("acme/widgets", notFound())
	_ = f.poller.PollOnce(t.Context())

	// When it answers again for two polls
	tracker.refuse("acme/widgets", nil)
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	afterRecovery := *changes
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Then no repo is unreadable, the recovery was told and the identical poll after it was not
	if diff := cmp.Diff([]string{}, f.poller.UnreadableRepos()); diff != "" {
		t.Errorf("unreadable repos (-want +got):\n%s", diff)
	}
	if afterRecovery != 2 {
		t.Errorf("reading changes after the recovery = %d, want 2", afterRecovery)
	}
	if *changes != afterRecovery {
		t.Errorf("reading changes after the identical poll = %d, want %d", *changes, afterRecovery)
	}
}

func TestPollOnce_GitHubAnsweringWithA404ClearsANetworkProblem(t *testing.T) {
	// Given a poll that could not reach GitHub
	f, tracker, _ := newRefusingPoller(t)
	tracker.refuse("acme/widgets", unreachable())
	_ = f.poller.PollOnce(t.Context())
	if f.poller.Problem() == nil {
		t.Fatal("problem = nil after the network error, want one")
	}

	// When GitHub answers again but acme/widgets answers 404
	tracker.refuse("acme/widgets", notFound())
	_ = f.poller.PollOnce(t.Context())

	// Then there is no GitHub problem and only acme/widgets is unreadable
	if problem := f.poller.Problem(); problem != nil {
		t.Errorf("problem = %+v, want nil", problem)
	}
	if diff := cmp.Diff([]string{"acme/widgets"}, f.poller.UnreadableRepos()); diff != "" {
		t.Errorf("unreadable repos (-want +got):\n%s", diff)
	}
}

func TestPollOnce_AGitHubProblemLeavesTheUnreadableReposAsTheyWere(t *testing.T) {
	problems := []struct {
		name string
		err  error
	}{
		{name: "401", err: &github.UnauthorizedError{Source: github.SourceEnv}},
		{name: "403 rate limit", err: &github.RateLimitError{Status: &github.StatusError{
			Code: http.StatusForbidden, Status: "403 Forbidden",
		}}},
		{name: "429 rate limit", err: &github.RateLimitError{Status: &github.StatusError{
			Code: http.StatusTooManyRequests, Status: "429 Too Many Requests",
		}}},
		{name: "network error", err: unreachable()},
	}
	starts := []struct {
		name string
		// widgets404 makes a first poll in which acme/widgets answers 404.
		widgets404 bool
		want       []string
	}{
		{name: "none unreadable", want: []string{}},
		{name: "acme/widgets unreadable", widgets404: true, want: []string{"acme/widgets"}},
	}
	for _, problem := range problems {
		for _, start := range starts {
			t.Run(problem.name+", "+start.name, func(t *testing.T) {
				// Given a poller, after a poll with acme/widgets answering 404 when the case says so
				f, tracker, _ := newRefusingPoller(t)
				if start.widgets404 {
					tracker.refuse("acme/widgets", notFound())
					_ = f.poller.PollOnce(t.Context())
				}

				// When acme/widgets reads again but acme/gadgets fails with the GitHub problem
				tracker.refuse("acme/widgets", nil)
				tracker.refuse("acme/gadgets", problem.err)
				_ = f.poller.PollOnce(t.Context())

				// Then Problem is set and the unreadable repos are as they were
				if f.poller.Problem() == nil {
					t.Error("problem = nil, want one")
				}
				if diff := cmp.Diff(start.want, f.poller.UnreadableRepos()); diff != "" {
					t.Errorf("unreadable repos (-want +got):\n%s", diff)
				}
			})
		}
	}
}
