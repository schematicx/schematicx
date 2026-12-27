package run_test

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/config"
)

// serveOther adds acme/other to the repos f's factory serves.
func serveOther(t *testing.T, f fixture) {
	t.Helper()
	f.runner.Repos = append(f.runner.Repos, config.Repo{Path: t.TempDir(), GitHub: "acme/other"})
}

// inOther moves gh's first sub-issue, #8, to acme/other.
func inOther(gh *subIssuesGitHub) {
	gh.subs[0]["repository_url"] = "https://api.github.com/repos/acme/other"
}

// writePaths is the method and path of each write gh got.
func writePaths(gh *subIssuesGitHub) []string {
	var got []string
	for _, w := range gh.writes() {
		got = append(got, w.Method+" "+w.Path)
	}
	return got
}

// labelsOn8 is the label calls labels recorded for issue #8 of any repo.
func labelsOn8(labels *fakeLabeler) []string {
	var got []string
	for _, call := range labels.recorded() {
		if strings.HasSuffix(call, "#8") {
			got = append(got, call)
		}
	}
	return got
}

func TestSkipSubissue_RefusesASubIssueInARepoTheFactoryDoesNotServeWithoutWriting(t *testing.T) {
	t.Parallel()

	// Given issue #7 with open sub-issue #8 that lives in acme/other, which the factory doesn't serve
	gh := newSubIssuesGitHub("Add the label")
	inOther(gh)
	f := skipFixture(t, gh)
	dir := t.TempDir()

	// When the agent skips #8
	skipSubissueRun(t, f, skipCall(dir, "skip", "skip_subissue", skipArgs(8, "not needed")))

	// Then it is refused naming acme/other, and GitHub gets no write
	answer := readToolAnswer(t, filepath.Join(dir, "skip"))
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "acme/other, a repo this factory doesn't serve") {
		t.Errorf("skip_subissue = %+v, want a refusal naming acme/other as not served", answer)
	}
	if writes := writePaths(gh); len(writes) != 0 {
		t.Errorf("writes = %v, want none", writes)
	}
}

func TestSkipSubissue_CommentsOnAndClosesASubIssueInAnotherServedRepoInItsOwnRepo(t *testing.T) {
	t.Parallel()

	// Given issue #7 with open sub-issue #8 that lives in acme/other, which the factory serves too
	gh := newSubIssuesGitHub("Add the label")
	inOther(gh)
	f := skipFixture(t, gh)
	serveOther(t, f)
	dir := t.TempDir()

	// When the agent skips #8
	skipSubissueRun(t, f, skipCall(dir, "skip", "skip_subissue", skipArgs(8, "not needed")))

	// Then it is accepted, and the comment and the close go to acme/other#8
	if answer := readToolAnswer(t, filepath.Join(dir, "skip")); answer.IsError {
		t.Errorf("skip_subissue = %+v, want it accepted", answer)
	}
	want := []string{
		http.MethodPost + " /repos/acme/other/issues/8/comments",
		http.MethodPatch + " /repos/acme/other/issues/8",
	}
	if diff := cmp.Diff(want, writePaths(gh)); diff != "" {
		t.Errorf("writes (-want +got):\n%s", diff)
	}
}

func TestStartSubissue_RefusesASubIssueInARepoTheFactoryDoesNotServe(t *testing.T) {
	t.Parallel()

	// Given issue #7 with open sub-issue #8 that lives in acme/other, which the factory doesn't serve
	gh := newSubIssuesGitHub("Add the label")
	inOther(gh)
	f := skipFixture(t, gh)
	dir := t.TempDir()

	// When the agent starts #8
	skipSubissueRun(t, f, skipCall(dir, "start", "start_subissue", `{"number":8}`))

	// Then it is refused naming acme/other, so no implementer is spawned for work merge_subissue would refuse
	answer := readToolAnswer(t, filepath.Join(dir, "start"))
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "acme/other, a repo this factory doesn't serve") {
		t.Errorf("start_subissue = %+v, want a refusal naming acme/other as not served", answer)
	}
}

func TestMergeSubissue_RefusesASubIssueInARepoTheFactoryDoesNotServeWithoutMergingOrLabelling(t *testing.T) {
	t.Parallel()

	// Given issue #7 with open sub-issue #8 that lives in acme/other, which the factory doesn't serve, and a build
	// agent that merges its implement spawn's branch for #8
	gh := newSubIssuesGitHub("Add the label")
	inOther(gh)
	f, labels := mergeFixture(t, gh)
	dir := t.TempDir()
	mergeClaude(t, f.runner, dir, "echo Save > label.txt", mergeArgs(8, implementBranch))

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the merge is refused naming acme/other, and nothing is merged, labelled or written to GitHub
	answer := readToolAnswer(t, filepath.Join(dir, "merge-0"))
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "acme/other, a repo this factory doesn't serve") {
		t.Errorf("answer = %+v, want a refusal naming acme/other as not served", answer)
	}
	if merges := mergesOn(t, f); len(merges) != 0 {
		t.Errorf("merges on %s = %v, want none", branch, merges)
	}
	if got := labelsOn8(labels); len(got) != 0 {
		t.Errorf("label calls on #8 = %v, want none", got)
	}
	if writes := writePaths(gh); len(writes) != 0 {
		t.Errorf("writes = %v, want none", writes)
	}
}

func TestMergeSubissue_LabelsASubIssueInAnotherServedRepoInItsOwnRepo(t *testing.T) {
	t.Parallel()

	// Given issue #7 with open sub-issue #8 that lives in acme/other, which the factory serves too, and a build agent
	// that merges its implement spawn's branch for #8
	gh := newSubIssuesGitHub("Add the label")
	inOther(gh)
	f, labels := mergeFixture(t, gh)
	serveOther(t, f)
	dir := t.TempDir()
	mergeClaude(t, f.runner, dir, "echo Save > label.txt", mergeArgs(8, implementBranch))

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the merge is accepted and the done label goes to acme/other#8 only
	if answer := readToolAnswer(t, filepath.Join(dir, "merge-0")); answer.IsError {
		t.Errorf("answer = %+v, want it accepted", answer)
	}
	if diff := cmp.Diff([]string{"add factory:subissue-done to acme/other#8"}, labelsOn8(labels)); diff != "" {
		t.Errorf("label calls on #8 (-want +got):\n%s", diff)
	}
}

// withTwinOf8 lists an open #8 of acme/other beside gh's #8 of acme/widgets, first when otherFirst.
func withTwinOf8(gh *subIssuesGitHub, otherFirst bool) {
	twin := map[string]any{
		"number": 8, "id": 2008, "title": "Add the other label", "state": "open",
		"repository_url": "https://api.github.com/repos/acme/other",
	}
	if otherFirst {
		gh.subs = append([]map[string]any{twin}, gh.subs...)
		return
	}
	gh.subs = append(gh.subs, twin)
}

const twinRefusal = "#8 names several sub-issues of #7: "

func TestSkipSubissue_RefusesANumberThatSubIssuesInTwoServedReposShareWithoutWriting(t *testing.T) {
	t.Parallel()
	for _, otherFirst := range []bool{false, true} {
		t.Run(map[bool]string{false: "widgets first", true: "other first"}[otherFirst], func(t *testing.T) {
			t.Parallel()

			// Given issue #7 with open sub-issues acme/widgets#8 and acme/other#8, both in repos the factory serves
			gh := newSubIssuesGitHub("Add the label")
			withTwinOf8(gh, otherFirst)
			f := skipFixture(t, gh)
			serveOther(t, f)
			dir := t.TempDir()

			// When the agent skips #8
			skipSubissueRun(t, f, skipCall(dir, "skip", "skip_subissue", skipArgs(8, "not needed")))

			// Then it is refused naming both, and GitHub gets no write
			answer := readToolAnswer(t, filepath.Join(dir, "skip"))
			text := answer.Content[0].Text
			if !answer.IsError || !strings.Contains(text, twinRefusal) ||
				!strings.Contains(text, "acme/widgets#8") || !strings.Contains(text, "acme/other#8") {
				t.Errorf("skip_subissue = %+v, want a refusal naming acme/widgets#8 and acme/other#8", answer)
			}
			if writes := writePaths(gh); len(writes) != 0 {
				t.Errorf("writes = %v, want none", writes)
			}
		})
	}
}

func TestMergeSubissue_RefusesANumberThatSubIssuesInTwoServedReposShareWithoutMergingOrLabelling(t *testing.T) {
	t.Parallel()
	for _, otherFirst := range []bool{false, true} {
		t.Run(map[bool]string{false: "widgets first", true: "other first"}[otherFirst], func(t *testing.T) {
			t.Parallel()

			// Given issue #7 with open sub-issues acme/widgets#8 and acme/other#8, both in repos the factory serves,
			// and a build agent that merges its implement spawn's branch for #8
			gh := newSubIssuesGitHub("Add the label")
			withTwinOf8(gh, otherFirst)
			f, labels := mergeFixture(t, gh)
			serveOther(t, f)
			dir := t.TempDir()
			mergeClaude(t, f.runner, dir, "echo Save > label.txt", mergeArgs(8, implementBranch))

			// When the runner runs once
			if err := f.runner.RunOnce(t.Context()); err != nil {
				t.Fatalf("RunOnce: %v", err)
			}

			// Then the merge is refused naming the shared number, and nothing is merged, labelled or written
			answer := readToolAnswer(t, filepath.Join(dir, "merge-0"))
			if !answer.IsError || !strings.Contains(answer.Content[0].Text, twinRefusal) {
				t.Errorf("answer = %+v, want a refusal starting %q", answer, twinRefusal)
			}
			if merges := mergesOn(t, f); len(merges) != 0 {
				t.Errorf("merges on %s = %v, want none", branch, merges)
			}
			if got := labelsOn8(labels); len(got) != 0 {
				t.Errorf("label calls on #8 = %v, want none", got)
			}
			if writes := writePaths(gh); len(writes) != 0 {
				t.Errorf("writes = %v, want none", writes)
			}
		})
	}
}

func TestFinish_IsRefusedAtABuildStationNamingAnOpenSubIssueInARepoTheFactoryDoesNotServe(t *testing.T) {
	t.Parallel()

	// Given issue #7 whose only sub-issue, #8, is open in acme/other, which the factory doesn't serve
	gh := newSubIssuesGitHub("Add the label")
	inOther(gh)
	f := startFixture(t, gh)

	// When the agent calls finish
	answer := planFinishRun(t, f, "")

	// Then finish is refused, naming acme/other#8 and that a person must close or unlink it
	want := "Open sub-issues in a repo this factory doesn't serve: acme/other#8. No tool writes there: a person must " +
		"close each or unlink it from #7 before finish."
	if !answer.IsError || answer.Content[0].Text != want {
		t.Errorf("finish = %+v, want the refusal %q", answer, want)
	}
}

func TestCreateSubissue_RefusesABlockerNumberThatSubIssuesInTwoReposShareWithoutFiling(t *testing.T) {
	t.Parallel()

	// Given issue #7 with open sub-issues acme/widgets#8 and acme/other#8
	gh := newSubIssuesGitHub("Add the label")
	withTwinOf8(gh, true)
	f := planFixture(t, gh)

	// When the agent files a task blocked by #8
	answers := createSubissueRun(t, f, subissueArgs("New task", 8))

	// Then it is refused naming both, and nothing is filed
	text := answers[0].Content[0].Text
	if !answers[0].IsError || !strings.Contains(text, twinRefusal) ||
		!strings.Contains(text, "acme/widgets#8") || !strings.Contains(text, "acme/other#8") {
		t.Errorf("create_subissue = %+v, want a refusal naming acme/widgets#8 and acme/other#8", answers[0])
	}
	if posts := gh.posts(); len(posts) != 0 {
		t.Errorf("POSTs = %v, want none", posts)
	}
}
