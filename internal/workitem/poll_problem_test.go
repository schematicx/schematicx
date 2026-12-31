package workitem_test

import (
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/workitem"
)

var errAccessRefused = errors.New("the access was refused")

func refusedProblem(err error) *workitem.GitHubProblem {
	if errors.Is(err, errAccessRefused) {
		return &workitem.GitHubProblem{Tool: "TRACKER_ACCESS", Fix: "set TRACKER_ACCESS"}
	}
	return nil
}

func TestNoteFailure_KeepsTheProblemOfAFailureOutsideAPollUntilAPollClearsIt(t *testing.T) {
	// Given a poller whose ProblemOf names a refused access
	f := newPoller(t, &fakeGitHub{})
	f.poller.ProblemOf = refusedProblem

	// When a failure outside a poll is noted, and then a poll reads every repo
	f.poller.NoteFailure(errAccessRefused)
	noted := f.poller.Problem()
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Then the problem was kept until the poll cleared it
	want := &workitem.GitHubProblem{Tool: "TRACKER_ACCESS", Fix: "set TRACKER_ACCESS"}
	if diff := cmp.Diff(want, noted); diff != "" {
		t.Errorf("noted problem (-want +got):\n%s", diff)
	}
	if got := f.poller.Problem(); got != nil {
		t.Errorf("problem after the poll = %+v, want none", got)
	}
}

func TestPollOnce_KeepsTheProblemOfARepoItCouldNotListAndAdmitsFromTheOther(t *testing.T) {
	// Given a poller naming a problem for each failed listing, acme/widgets failing to list, and acme/gadgets#3 labelled
	f, tracker, _ := newRefusingPoller(t)
	f.poller.ListProblemOf = func(repo string, _ error) *workitem.GitHubProblem {
		return &workitem.GitHubProblem{Tool: repo, Fix: "check " + repo}
	}
	tracker.refuse("acme/widgets", errors.New("the search was rejected"))

	// When polling once
	_ = f.poller.PollOnce(t.Context())

	// Then the problem names acme/widgets, and acme/gadgets#3 is admitted
	want := &workitem.GitHubProblem{Tool: "acme/widgets", Fix: "check acme/widgets"}
	if diff := cmp.Diff(want, f.poller.Problem()); diff != "" {
		t.Errorf("problem (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"acme/gadgets#3"}, admittedKeys(t, f)); diff != "" {
		t.Errorf("admitted tickets (-want +got):\n%s", diff)
	}
}
