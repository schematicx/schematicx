package run_test

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/definition"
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

const otherRepoRefusal = "refuses acme/other#8: it lives in another repo than #7"

// servedCases runs test once with acme/other unserved and once served by the factory.
func servedCases(t *testing.T, test func(t *testing.T, served bool)) {
	t.Helper()
	for _, served := range []bool{false, true} {
		t.Run(map[bool]string{false: "unserved", true: "served"}[served], func(t *testing.T) {
			t.Parallel()
			test(t, served)
		})
	}
}

func TestSkipSubissue_RefusesASubIssueInAnotherRepoWithoutWriting(t *testing.T) {
	t.Parallel()
	servedCases(t, func(t *testing.T, served bool) {
		// Given issue #7 with open sub-issue #8 that lives in acme/other
		gh := newSubIssuesGitHub("Add the label")
		inOther(gh)
		f := skipFixture(t, gh)
		if served {
			serveOther(t, f)
		}
		dir := t.TempDir()

		// When the agent skips #8
		skipSubissueRun(t, f, skipCall(dir, "skip", "skip_subissue", skipArgs(8, "not needed")))

		// Then it is refused naming acme/other#8, and GitHub gets no write
		answer := readToolAnswer(t, filepath.Join(dir, "skip"))
		if !answer.IsError || !strings.Contains(answer.Content[0].Text, otherRepoRefusal) {
			t.Errorf("skip_subissue = %+v, want a refusal containing %q", answer, otherRepoRefusal)
		}
		if writes := writePaths(gh); len(writes) != 0 {
			t.Errorf("writes = %v, want none", writes)
		}
	})
}

func TestStartSubissue_RefusesASubIssueInAnotherRepo(t *testing.T) {
	t.Parallel()
	servedCases(t, func(t *testing.T, served bool) {
		// Given issue #7 with open sub-issue #8 that lives in acme/other
		gh := newSubIssuesGitHub("Add the label")
		inOther(gh)
		f := skipFixture(t, gh)
		if served {
			serveOther(t, f)
		}
		dir := t.TempDir()

		// When the agent starts #8
		skipSubissueRun(t, f, skipCall(dir, "start", "start_subissue", `{"number":8}`))

		// Then it is refused naming acme/other#8, so no implementer is spawned for work merge_subissue would refuse
		answer := readToolAnswer(t, filepath.Join(dir, "start"))
		if !answer.IsError || !strings.Contains(answer.Content[0].Text, otherRepoRefusal) {
			t.Errorf("start_subissue = %+v, want a refusal containing %q", answer, otherRepoRefusal)
		}
	})
}

func TestMergeSubissue_RefusesASubIssueInAnotherRepoWithoutMergingOrLabelling(t *testing.T) {
	t.Parallel()
	servedCases(t, func(t *testing.T, served bool) {
		// Given issue #7 with open sub-issue #8 that lives in acme/other, and a build agent that merges its implement
		// spawn's branch for #8
		gh := newSubIssuesGitHub("Add the label")
		inOther(gh)
		f, labels := mergeFixture(t, gh)
		if served {
			serveOther(t, f)
		}
		dir := t.TempDir()
		mergeClaude(t, f.runner, dir, "echo Save > label.txt", mergeArgs(8, implementBranch))

		// When the runner runs once
		if err := f.runner.RunOnce(t.Context()); err != nil {
			t.Fatalf("RunOnce: %v", err)
		}

		// Then the merge is refused naming acme/other#8, and nothing is merged, labelled or written to GitHub
		answer := readToolAnswer(t, filepath.Join(dir, "merge-0"))
		if !answer.IsError || !strings.Contains(answer.Content[0].Text, otherRepoRefusal) {
			t.Errorf("answer = %+v, want a refusal containing %q", answer, otherRepoRefusal)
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

func TestSubissueTools_RefuseASubIssueInAnotherServedRepoWithTheNumberOfAMergedOne(t *testing.T) {
	t.Parallel()

	// Given issue #7 whose merged sub-issue #8 was unlinked, its Subtask: #8 trailer left on the branch, and whose only
	// sub-issue now is an open acme/other#8, in a repo the factory serves
	gh := newSubIssuesGitHub("Add the label")
	inOther(gh)
	f := skipFixture(t, gh)
	serveOther(t, f)
	f.runner.Definition.Current().Factories[0].Stations[0].Tools = append(
		f.runner.Definition.Current().Factories[0].Stations[0].Tools, definition.Tool{Name: "merge_subissue"})
	dir := t.TempDir()

	// When the agent lists the sub-issues, then starts, merges and skips #8
	skipSubissueRun(t, f, subtaskCommit(8),
		skipCall(dir, "list", "list_subissues", "{}"),
		skipCall(dir, "start", "start_subissue", `{"number":8}`),
		skipCall(dir, "merge", "merge_subissue", mergeArgs(8, implementBranch)),
		skipCall(dir, "skip", "skip_subissue", skipArgs(8, "not needed")))

	// Then acme/other#8 is listed as todo, each tool is refused naming it, and GitHub gets no write
	if list := readToolAnswer(t, filepath.Join(dir, "list")); list.Content[0].Text != "acme/other#8 [todo] Add the label" {
		t.Errorf("list_subissues = %+v, want acme/other#8 todo", list)
	}
	for _, name := range []string{"start", "merge", "skip"} {
		answer := readToolAnswer(t, filepath.Join(dir, name))
		if !answer.IsError || !strings.Contains(answer.Content[0].Text, otherRepoRefusal) {
			t.Errorf("%s = %+v, want a refusal containing %q", name, answer, otherRepoRefusal)
		}
	}
	if writes := writePaths(gh); len(writes) != 0 {
		t.Errorf("writes = %v, want none", writes)
	}
}

func TestFinish_IsRefusedAtABuildStationNamingAnOpenSubIssueInAnotherRepo(t *testing.T) {
	t.Parallel()
	servedCases(t, func(t *testing.T, served bool) {
		// Given issue #7 whose only sub-issue, #8, is open in acme/other
		gh := newSubIssuesGitHub("Add the label")
		inOther(gh)
		f := startFixture(t, gh)
		if served {
			serveOther(t, f)
		}

		// When the agent calls finish
		answer := planFinishRun(t, f, "")

		// Then finish is refused, naming acme/other#8 and that a person must close or unlink it
		want := "Open sub-issues in another repo than #7: acme/other#8. No tool writes there: a person must " +
			"close each or unlink it from #7 before finish."
		if !answer.IsError || answer.Content[0].Text != want {
			t.Errorf("finish = %+v, want the refusal %q", answer, want)
		}
	})
}

func TestFinish_IsRefusedForAnOpenSubIssueInAnotherServedRepoWithTheNumberOfAMergedOne(t *testing.T) {
	t.Parallel()

	// Given issue #7 whose merged sub-issue #8 was unlinked, its Subtask: #8 trailer left on the branch, and whose only
	// sub-issue now is an open acme/other#8, in a repo the factory serves
	gh := newSubIssuesGitHub("Add the label")
	inOther(gh)
	f := startFixture(t, gh)
	serveOther(t, f)

	// When the agent calls finish
	answer := planFinishRun(t, f, subtaskCommit(8))

	// Then finish is refused, naming acme/other#8 as open in another repo
	want := "Open sub-issues in another repo than #7: acme/other#8. No tool writes there: a person must " +
		"close each or unlink it from #7 before finish."
	if !answer.IsError || answer.Content[0].Text != want {
		t.Errorf("finish = %+v, want the refusal %q", answer, want)
	}
}

func TestCreateSubissue_RefusesABlockerInAnotherRepoWithoutFiling(t *testing.T) {
	t.Parallel()

	// Given issue #7 whose only sub-issue, #8, is open in acme/other
	gh := newSubIssuesGitHub("Add the label")
	inOther(gh)
	f := planFixture(t, gh)

	// When the agent files a task blocked by #8
	answers := createSubissueRun(t, f, subissueArgs("New task", 8))

	// Then it is refused naming acme/other#8, and nothing is filed
	if !answers[0].IsError || !strings.Contains(answers[0].Content[0].Text, otherRepoRefusal) {
		t.Errorf("create_subissue = %+v, want a refusal containing %q", answers[0], otherRepoRefusal)
	}
	if posts := gh.posts(); len(posts) != 0 {
		t.Errorf("POSTs = %v, want none", posts)
	}
}

func TestCreateSubissue_FilesATaskWhoseTitleOnlyASubIssueInAnotherRepoHas(t *testing.T) {
	t.Parallel()

	// Given issue #7 whose only sub-issue, #8 Add the label, is in acme/other
	gh := newSubIssuesGitHub("Add the label")
	inOther(gh)
	f := planFixture(t, gh)

	// When the agent files a task titled Add the label
	answers := createSubissueRun(t, f, subissueArgs("Add the label"))

	// Then it is filed in the ticket's own repo
	if answers[0].IsError || !strings.Contains(answers[0].Content[0].Text, "#20") {
		t.Errorf("create_subissue = %+v, want #20 filed", answers[0])
	}
}

func TestCreateSubissue_FilesThe12thTaskBesideAClosedSubIssueInAnotherRepo(t *testing.T) {
	t.Parallel()

	// Given issue #7 with 11 sub-issues in its own repo and a closed #8 in acme/other
	titles := make([]string, 0, 12)
	for i := range 12 {
		titles = append(titles, fmt.Sprint("Task ", i))
	}
	gh := newSubIssuesGitHub(titles...)
	inOther(gh)
	gh.subs[0]["state"] = "closed"
	f := planFixture(t, gh)

	// When the agent files a 12th task
	answers := createSubissueRun(t, f, subissueArgs("One more"))

	// Then it is filed
	if answers[0].IsError || !strings.Contains(answers[0].Content[0].Text, "#20") {
		t.Errorf("create_subissue = %+v, want #20 filed", answers[0])
	}
}

func TestFinish_IsRefusedAtAPlanStationWhoseOnlySubIssueIsAClosedOneInAnotherRepo(t *testing.T) {
	t.Parallel()

	// Given a plan station on issue #7 whose only sub-issue, #8, is closed in acme/other
	gh := newSubIssuesGitHub("Add the label")
	inOther(gh)
	gh.subs[0]["state"] = "closed"
	f := planFixture(t, gh)

	// When the agent calls finish without creating one
	answer := planFinishRun(t, f, "")

	// Then finish is refused, telling the agent to call create_subissue
	want := "this station needs at least one sub-issue before finish: call create_subissue"
	if !answer.IsError || answer.Content[0].Text != want {
		t.Errorf("finish = %+v, want the refusal %q", answer, want)
	}
}
