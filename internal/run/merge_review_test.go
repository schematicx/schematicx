package run_test

import (
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/run"
)

// Recreates the head, stale and base-modified cases of MergeStationTest and MergeServiceTest of the old engine at
// 723c29a5.

// mergesWithoutReview is a repo.yaml that lets the factory merge without a person's approval.
const mergesWithoutReview = "merge: factory\nreview: none\n"

// reviewedAt stores a finished review of G-1 for each of heads, oldest first and each a minute after the one before,
// "" being a review that approved no head, and leaves G-1 at implement.
func reviewedAt(t *testing.T, f fixture, heads ...string) {
	t.Helper()
	stations := &f.runner.Definition.Current().Factories[0].Stations
	*stations = append(*stations, factory.Station{
		Name: "review", Prompt: "Review the PR.", Tools: []factory.Tool{{Name: "read_pr"}}, Next: to("implement"),
	})
	for i, head := range heads {
		setStation(t, f, "review")
		at := now.Add(time.Duration(i-len(heads)) * time.Hour)
		start, err := run.NewEntry(factory.KindIssue, factory.IssueData{Title: "Label the button"}, at)
		if err != nil {
			t.Fatal(err)
		}
		runID, _, err := f.store.StartRun(t.Context(), "G", 1, at, start)
		if err != nil {
			t.Fatalf("start review: %v", err)
		}
		done, err := run.NewEntry(factory.KindDone, map[string]string{}, at.Add(time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		finish := factory.Finish{Summary: "Reviewed.", Short: "reviewed", Next: factory.End, ReviewedHead: head}
		if _, _, _, err := f.store.FinishRunAndMove(t.Context(), runID, done, finish, factory.Arrival{Station: finish.Next},
			at.Add(time.Minute)); err != nil {
			t.Fatalf("finish review: %v", err)
		}
	}
	setStation(t, f, "implement")
}

func TestMergePR_RefusesAPRWhoseLatestReviewDidNotPass(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		reviews []string
		want    string
	}{
		{
			name: "the latest review recorded no head", reviews: []string{"abc", ""},
			want: "review did not pass in its latest review; it cannot merge. Do not work around this.",
		},
		{
			name: "no review",
			want: "review has not finished a review; it cannot merge. Do not work around this.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given a repo the factory may merge, the work item's open PR #5 at head abc, the case's reviews, and an
			// exit to end that requires review passed
			gh := &mergeGitHub{pull: mergePull(branch, "open", false), files: map[string]string{"main": mergesWithoutReview}}
			f := mergePRFixture(t, gh, "acme/widgets")
			reviewedAt(t, f, tt.reviews...)

			// When the agent calls merge_pr
			answer := callMergePR(t, f, 5, "{}")

			// Then it is refused with the case's reason, and no merge was asked of GitHub
			if !answer.IsError || answer.Text != tt.want {
				t.Errorf("answer = %+v, want the error %q", answer, tt.want)
			}
			if len(gh.mergesAsked()) != 0 {
				t.Errorf("merges asked = %v, want none", gh.mergesAsked())
			}
		})
	}
}

func TestMergePR_SquashMergesAPRReviewedAtItsHeadPinnedToThatHead(t *testing.T) {
	t.Parallel()

	// Given a repo the factory may merge without approval, and the work item's open PR #5 reviewed at its head abc
	gh := &mergeGitHub{pull: mergePull(branch, "open", false), files: map[string]string{"main": mergesWithoutReview}}
	f := mergePRFixture(t, gh, "acme/widgets")
	reviewedAt(t, f, "abc")

	// When the agent calls merge_pr
	answer := callMergePR(t, f, 5, "{}")

	// Then GitHub got one squash merge pinned to abc, and the answer says it merged
	if diff := cmp.Diff([]map[string]string{{"merge_method": "squash", "sha": "abc"}}, gh.mergesAsked()); diff != "" {
		t.Errorf("merges asked (-want +got):\n%s", diff)
	}
	want := "Merged pull request #5 by squash; its branch is kept. Now call finish."
	if answer.IsError || answer.Text != want {
		t.Errorf("answer = %+v, want %q", answer, want)
	}
}

func TestMergePR_RetriesOnlyABaseBranchModifiedRefusal(t *testing.T) {
	t.Parallel()

	const baseModified = "Base branch was modified. Review and try the merge again."
	merged := "Merged pull request #5 by squash; its branch is kept. Now call finish."
	tests := []struct {
		name    string
		merges  []mergeReply
		puts    int
		want    string
		isError bool
	}{
		{
			name: "base modified once", merges: []mergeReply{{405, baseModified}, {200, "Merged"}}, puts: 2,
			want: merged,
		},
		{
			name: "base modified four times", merges: []mergeReply{{405, baseModified}}, puts: 4, isError: true,
			want: "pull request #5 was not merged: GitHub refused the merge: 405 Base branch was modified. Review and " +
				"try the merge again. Do not work around this.",
		},
		{
			name: "not mergeable", merges: []mergeReply{{405, "Pull Request is not mergeable"}}, puts: 1, isError: true,
			want: "pull request #5 was not merged: GitHub refused the merge: 405 Pull Request is not mergeable. " +
				"Do not work around this.",
		},
		{
			name: "head moved", merges: []mergeReply{{409, "Head branch was modified. Review and try the merge again."}},
			puts: 1, isError: true,
			want: "pull request #5 was not merged: GitHub refused the merge: 409 Head branch was modified. Review and " +
				"try the merge again. Do not work around this.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given the work item's open PR #5 reviewed at its head, which GitHub answers with the case's merges
			gh := &mergeGitHub{
				pull: mergePull(branch, "open", false), files: map[string]string{"main": mergesWithoutReview},
				merges: tt.merges,
			}
			f := mergePRFixture(t, gh, "acme/widgets")
			f.runner.MergeRetryDelay = time.Millisecond
			reviewedAt(t, f, "abc")

			// When the agent calls merge_pr
			answer := callMergePR(t, f, 5, "{}")

			// Then GitHub was asked the case's number of merges and the answer is the case's
			if asked := len(gh.mergesAsked()); asked != tt.puts {
				t.Errorf("merges asked = %d, want %d", asked, tt.puts)
			}
			if answer.IsError != tt.isError || answer.Text != tt.want {
				t.Errorf("answer = %+v, want %q (error %t)", answer, tt.want, tt.isError)
			}
		})
	}
}

// mergingStation adds the station recheck, which lists read_pr and merge_pr, to f's factory.
func mergingStation(f fixture) {
	stations := &f.runner.Definition.Current().Factories[0].Stations
	*stations = append(*stations, factory.Station{
		Name: "recheck", Prompt: "Review and merge.", Tools: []factory.Tool{{Name: "read_pr"}, {Name: "merge_pr"}},
		Next: to("implement"),
	})
}

// endedDone stores runID as done at now with no reviewed head.
func endedDone(t *testing.T, f fixture, runID int64, outcome string) {
	t.Helper()
	done, err := run.NewEntry(factory.KindDone, map[string]string{}, now)
	if err != nil {
		t.Fatal(err)
	}
	finish := factory.Finish{Summary: "Ended.", Short: "ended", Outcome: outcome}
	if _, _, err := f.store.EndRunWithEntry(t.Context(), runID, done, factory.RunDone, "", finish, now); err != nil {
		t.Fatalf("end run %d: %v", runID, err)
	}
}

func TestMergePR_MergesWhenAMainLineRunAtAMergingStationEndedAfterThePass(t *testing.T) {
	t.Parallel()

	// Given PR #5 reviewed at its head abc, then a main-line run at a station listing read_pr and merge_pr that
	// ended with no reviewed head, as a run held for its checks does
	gh := &mergeGitHub{pull: mergePull(branch, "open", false), files: map[string]string{"main": mergesWithoutReview}}
	f := mergePRFixture(t, gh, "acme/widgets")
	reviewedAt(t, f, "abc")
	mergingStation(f)
	setStation(t, f, "recheck")
	issue, err := run.NewEntry(factory.KindIssue, factory.IssueData{Title: "Label the button"}, now)
	if err != nil {
		t.Fatal(err)
	}
	heldID, _, err := f.store.StartRun(t.Context(), "G", 1, now.Add(-time.Minute), issue)
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	endedDone(t, f, heldID, "")
	setStation(t, f, "implement")

	// When the agent calls merge_pr
	answer := callMergePR(t, f, 5, "{}")

	// Then GitHub got one squash merge pinned to abc
	if diff := cmp.Diff([]map[string]string{{"merge_method": "squash", "sha": "abc"}}, gh.mergesAsked()); diff != "" {
		t.Errorf("merges asked (-want +got):\n%s", diff)
	}
	if answer.IsError {
		t.Errorf("answer = %+v, want a merge", answer)
	}
}

func TestMergePR_RefusesWhenASpawnedReviewAtAMergingStationAskedForChangesAfterThePass(t *testing.T) {
	t.Parallel()

	// Given PR #5 reviewed at its head abc, then a spawned run at recheck, a station listing read_pr and merge_pr,
	// that asked for changes, and an exit to end that requires review and recheck passed
	gh := &mergeGitHub{pull: mergePull(branch, "open", false), files: map[string]string{"main": mergesWithoutReview}}
	f := mergePRFixture(t, gh, "acme/widgets")
	f.runner.Definition.Current().Factories[0].Stations[0].Next.Requires[""].Passed = []string{"review", "recheck"}
	reviewedAt(t, f, "abc")
	mergingStation(f)
	issue, err := run.NewEntry(factory.KindIssue, factory.IssueData{Title: "Label the button"}, now)
	if err != nil {
		t.Fatal(err)
	}
	parentID, _, err := f.store.StartRun(t.Context(), "G", 1, now.Add(-time.Minute), issue)
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	spawnID, _, err := f.store.SpawnRun(t.Context(), parentID, "recheck", "Review round 2", "Review the PR.", now)
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	if err := f.store.StartQueuedSpawn(t.Context(), spawnID, now); err != nil {
		t.Fatalf("start spawn: %v", err)
	}
	endedDone(t, f, spawnID, "changes")

	// When the agent calls merge_pr
	answer := callMergePR(t, f, 5, "{}")

	// Then it is refused as recheck did not pass, and no merge was asked of GitHub
	want := "recheck did not pass in its latest review; it cannot merge. Do not work around this."
	if !answer.IsError || answer.Text != want {
		t.Errorf("answer = %+v, want the error %q", answer, want)
	}
	if len(gh.mergesAsked()) != 0 {
		t.Errorf("merges asked = %v, want none", gh.mergesAsked())
	}
}
