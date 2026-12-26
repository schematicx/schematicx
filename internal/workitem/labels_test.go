package workitem_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// labelWrites answers each label request f was sent, as "<method> <path>".
func (f *fakeGitHub) labelWrites() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var writes []string
	for i, path := range f.paths {
		if strings.Contains(path, "/labels") && f.methods[i] != http.MethodGet {
			writes = append(writes, f.methods[i]+" "+path)
		}
	}
	return slices.Clone(writes)
}

func TestPollOnce_AddsTheStartingStationsLabelToAnAdmittedIssue(t *testing.T) {
	// Given acme/widgets#7 labelled factory:g and ready
	f := newPoller(t, &fakeGitHub{repos: map[string][]fakeIssue{"acme/widgets": {{number: 7, labels: []string{"factory:g", "ready"}}}}})

	// When polling once
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Then labels are added to the issue once, and none removed
	if diff := cmp.Diff([]string{"POST /repos/acme/widgets/issues/7/labels"}, f.github.labelWrites()); diff != "" {
		t.Errorf("label writes (-want +got):\n%s", diff)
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
