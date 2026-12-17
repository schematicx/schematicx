package workitem_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/workitem"
)

// fakeLabeler records each label call as "add <label> to <repo>#<n>" or "remove <label> from <repo>#<n>", failing
// every call with err when it is set.
type fakeLabeler struct {
	mu    sync.Mutex
	calls []string
	err   error
}

func (f *fakeLabeler) AddLabels(_ context.Context, repo string, number int, labels ...string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, l := range labels {
		f.calls = append(f.calls, "add "+l+" to "+repo+"#"+strconv.Itoa(number))
	}
	return f.err
}

func (f *fakeLabeler) RemoveLabel(_ context.Context, repo string, number int, label string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "remove "+label+" from "+repo+"#"+strconv.Itoa(number))
	return f.err
}

var movedItem = workitem.WorkItem{Letter: "G", Number: 3, Repo: "acme/widgets", Issue: 7}

func TestMoveLabels_AddsTheNewStationsLabelThenRemovesTheOldOne(t *testing.T) {
	// Given a labeler
	labels := &fakeLabeler{}

	// When moving G-3 from build to review
	workitem.MoveLabels(t.Context(), labels, slog.New(slog.DiscardHandler), movedItem, "build", "review")

	// Then factory:review is added and factory:build removed, in that order
	want := []string{"add factory:review to acme/widgets#7", "remove factory:build from acme/widgets#7"}
	if diff := cmp.Diff(want, labels.calls); diff != "" {
		t.Errorf("label calls (-want +got):\n%s", diff)
	}
}

func TestMoveLabels_LabelsNothingForAWorkItemWithNoIssue(t *testing.T) {
	// Given a labeler and G-4, scheduled by sweep with no issue
	labels := &fakeLabeler{}
	scheduled := workitem.WorkItem{Letter: "G", Number: 4, Repo: "acme/widgets", ScheduledBy: "sweep"}

	// When moving G-4 from build to end
	workitem.MoveLabels(t.Context(), labels, slog.New(slog.DiscardHandler), scheduled, "build", "end")

	// Then no label call is made
	if len(labels.calls) != 0 {
		t.Errorf("label calls = %q, want none", labels.calls)
	}
}

func TestMoveLabels_AMoveToEndAddsFactoryDone(t *testing.T) {
	// Given a labeler
	labels := &fakeLabeler{}

	// When moving G-3 from review to end
	workitem.MoveLabels(t.Context(), labels, slog.New(slog.DiscardHandler), movedItem, "review", "end")

	// Then factory:done is added and factory:review removed
	want := []string{"add factory:done to acme/widgets#7", "remove factory:review from acme/widgets#7"}
	if diff := cmp.Diff(want, labels.calls); diff != "" {
		t.Errorf("label calls (-want +got):\n%s", diff)
	}
}

func TestMoveLabels_AMoveBackToTheSameStationKeepsItsLabel(t *testing.T) {
	// Given a labeler
	labels := &fakeLabeler{}

	// When moving G-3 from build to build
	workitem.MoveLabels(t.Context(), labels, slog.New(slog.DiscardHandler), movedItem, "build", "build")

	// Then factory:build is added and not removed
	want := []string{"add factory:build to acme/widgets#7"}
	if diff := cmp.Diff(want, labels.calls); diff != "" {
		t.Errorf("label calls (-want +got):\n%s", diff)
	}
}

func TestMoveLabels_LogsEachFailingCallWithItsLabelAndWorkItem(t *testing.T) {
	// Given a labeler failing every call
	labels := &fakeLabeler{err: errors.New("boom")}
	var logs bytes.Buffer

	// When moving G-3 from build to review
	workitem.MoveLabels(t.Context(), labels, slog.New(slog.NewTextHandler(&logs, nil)), movedItem, "build", "review")

	// Then both calls were tried and the log names each label and the work item
	if len(labels.calls) != 2 {
		t.Errorf("label calls = %q, want an add and a remove", labels.calls)
	}
	for _, label := range []string{"label=factory:review", "label=factory:build"} {
		if !strings.Contains(logs.String(), label) {
			t.Errorf("log %q does not name %s", logs.String(), label)
		}
	}
	if !strings.Contains(logs.String(), "work_item=G-3") {
		t.Errorf("log %q does not name work item G-3", logs.String())
	}
}

func TestPollOnce_AddsTheStartingStationsLabelToAnAdmittedIssue(t *testing.T) {
	// Given acme/widgets#7 labelled factory:g and ready, and a poller with a labeler
	f := newPoller(t, &fakeGitHub{repos: map[string][]fakeIssue{"acme/widgets": {{number: 7, labels: []string{"factory:g", "ready"}}}}})
	labels := &fakeLabeler{}
	f.poller.Labels = labels

	// When polling once
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Then factory:build is added to the issue and nothing removed
	if diff := cmp.Diff([]string{"add factory:build to acme/widgets#7"}, labels.calls); diff != "" {
		t.Errorf("label calls (-want +got):\n%s", diff)
	}
}

func TestPollOnce_AdmitsAnIssueCarryingAStationOrDoneLabelBesideItsFactoryLabel(t *testing.T) {
	for _, stationLabel := range []string{"factory:review", "factory:done"} {
		t.Run(stationLabel, func(t *testing.T) {
			// Given an issue labelled factory:g, ready and a station label of the factory
			f := newPoller(t, &fakeGitHub{repos: map[string][]fakeIssue{
				"acme/widgets": {{number: 7, labels: []string{"factory:g", "ready", stationLabel}}},
			}})

			// When polling once
			if err := f.poller.PollOnce(t.Context()); err != nil {
				t.Fatal(err)
			}

			// Then it is admitted and nothing is logged as skipped
			if diff := cmp.Diff([]int{7}, f.issues(t)); diff != "" {
				t.Errorf("admitted issues (-want +got):\n%s", diff)
			}
			if f.logs.Len() != 0 {
				t.Errorf("log = %q, want nothing", f.logs.String())
			}
		})
	}
}

func TestMoveLabels_DoesNotLogARemovalGitHubAnswers404(t *testing.T) {
	// Given a GitHub that adds labels and answers 404 to every removal, as for a label the issue does not carry
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			http.Error(w, `{"message":"Label does not exist"}`, http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`[]`))
	}))
	defer server.Close()
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t")}
	var logs bytes.Buffer

	// When moving G-3 from build to review
	workitem.MoveLabels(t.Context(), client, slog.New(slog.NewTextHandler(&logs, nil)), movedItem, "build", "review")

	// Then nothing is logged
	if logs.Len() != 0 {
		t.Errorf("log = %q, want nothing", logs.String())
	}
}

func TestRemoveTriggerLabel_DoesNotLogATriggerLabelTheIssueNoLongerCarries(t *testing.T) {
	// Given a GitHub that answers 404 to every removal, as for a label the issue does not carry
	var removed []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			removed = append(removed, r.URL.Path)
			http.Error(w, `{"message":"Label does not exist"}`, http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`[]`))
	}))
	defer server.Close()
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t")}
	var logs bytes.Buffer

	// When removing G-3's trigger label factory:ready
	workitem.RemoveTriggerLabel(t.Context(), client, slog.New(slog.NewTextHandler(&logs, nil)), movedItem,
		"factory:ready")

	// Then GitHub was asked to remove it and nothing is logged
	if len(removed) != 1 || !strings.HasSuffix(removed[0], "/labels/factory:ready") {
		t.Errorf("removals = %q, want one of factory:ready", removed)
	}
	if logs.Len() != 0 {
		t.Errorf("log = %q, want nothing", logs.String())
	}
}

func TestRemoveTriggerLabel_KeepsATriggerThatIsAlsoTheDoneOrFactoryLabel(t *testing.T) {
	for _, trigger := range []string{"factory:done", "factory:gizmo"} {
		t.Run(trigger, func(t *testing.T) {
			// Given G-3 of factory gizmo, started by the trigger label, and a labeler
			labels := &fakeLabeler{}
			w := movedItem
			w.Factory = "gizmo"

			// When removing G-3's trigger label
			workitem.RemoveTriggerLabel(t.Context(), labels, slog.New(slog.DiscardHandler), w, trigger)

			// Then nothing is removed, since the issue keeps factory:done and factory:gizmo at end
			if len(labels.calls) != 0 {
				t.Errorf("label calls = %q, want none", labels.calls)
			}
		})
	}
}
