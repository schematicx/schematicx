package run_test

import (
	"database/sql"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/run"
)

func mergeFixture(t *testing.T, gh *subIssuesGitHub) (fixture, *fakeLabeler) {
	t.Helper()
	f := newFixture(t, "")
	withStations(t, f,
		definition.Station{
			Name: "build", Next: to(run.End), Spawns: []string{"implement"},
			Tools: []definition.Tool{{Name: "Edit"}, {Name: "Bash"}, {Name: "merge_subissue"}},
		},
		definition.Station{Name: "implement", Next: to(run.End), Tools: writingTools},
	)
	server := httptest.NewServer(gh)
	t.Cleanup(server.Close)
	f.runner.SubIssues = &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t")}
	labels := &fakeLabeler{}
	f.runner.Labels = labels
	gitIn(t, f.clone, "config", "user.name", "test")
	gitIn(t, f.clone, "config", "user.email", "test@example.com")
	return f, labels
}

// mergeArgs is merge_subissue's arguments for sub-issue n on branch.
func mergeArgs(n int, branch string) string {
	return fmt.Sprintf(`{"number":%d,"branch":"%s"}`, n, branch)
}

// mergeClaude puts a claude first on PATH. Build, started fresh, spawns an implement agent and waits; resumed, it calls
// merge_subissue once per args, answer i in dir/merge-i, and finishes. Implement runs implement in its worktree and
// finishes.
func mergeClaude(t *testing.T, runner *run.Runner, dir, implement string, args ...string) {
	t.Helper()
	var merges []string
	for i, a := range args {
		merges = append(merges, "tool merge_subissue '"+a+"' '"+filepath.Join(dir, "merge-"+strconv.Itoa(i))+"'")
	}
	spawningClaude(t, runner, `if [ -z "$resume" ]; then
tool spawn '`+implementSpawnArgs+`'
tool wait '{}'
else
`+strings.Join(merges, "\n")+`
finish_ok
fi`, implement+"\nfinish_ok")
}

// labelsOf is the label calls labels recorded for sub-issue n of acme/widgets.
func labelsOf(labels *fakeLabeler, n int) []string {
	var got []string
	for _, call := range labels.recorded() {
		if strings.HasSuffix(call, "acme/widgets#"+strconv.Itoa(n)) {
			got = append(got, call)
		}
	}
	return got
}

// mergesOn is the merge commits of G-1's branch in f's clone.
func mergesOn(t *testing.T, f fixture) []string {
	t.Helper()
	return strings.Fields(gitIn(t, f.clone, "rev-list", "--merges", "refs/heads/"+branch))
}

func TestMergeSubissue_CommitsTheSpawnsLeftoverWorkAndMergesItsBranchWithoutFastForward(t *testing.T) {
	t.Parallel()

	// Given issue #7 with open sub-issue #8, a build agent that spawns implement, waits and merges its branch for #8,
	// and an implement agent that ends leaving label.txt uncommitted
	f, labels := mergeFixture(t, newSubIssuesGitHub("Add the label"))
	dir := t.TempDir()
	mergeClaude(t, f.runner, dir, "echo Save > label.txt", mergeArgs(8, implementBranch))

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then G-1's branch ends in a merge of the implement branch carrying Subtask: #8, holding label.txt, the implement
	// branch holds the leftover work in a commit carrying Subtask: #8, #8 got the done label and a merged entry is stored
	answer := readToolAnswer(t, filepath.Join(dir, "merge-0"))
	if answer.IsError || !strings.Contains(answer.Content[0].Text, "#8 Add the label is done") {
		t.Errorf("answer = %+v, want that #8 is done", answer)
	}
	parents := strings.Fields(gitIn(t, f.clone, "log", "-1", "--format=%P", "refs/heads/"+branch))
	implementHead := strings.TrimSpace(gitIn(t, f.clone, "rev-parse", "refs/heads/"+implementBranch))
	if len(parents) != 2 || parents[1] != implementHead {
		t.Errorf("head of %s has parents %v, want a merge of %s at %s", branch, parents, implementBranch, implementHead)
	}
	for _, ref := range []string{branch, implementBranch} {
		if trailer := strings.TrimSpace(gitIn(t, f.clone, "log", "-1",
			"--format=%(trailers:key=Subtask,valueonly)", "refs/heads/"+ref)); trailer != "#8" {
			t.Errorf("head of %s has Subtask %q, want #8", ref, trailer)
		}
	}
	if content := gitIn(t, f.clone, "show", "refs/heads/"+branch+":label.txt"); content != "Save\n" {
		t.Errorf("label.txt on %s = %q, want Save", branch, content)
	}
	if diff := cmp.Diff([]string{"add factory:subissue-done to acme/widgets#8"}, labelsOf(labels, 8)); diff != "" {
		t.Errorf("labels of #8 (-want +got):\n%s", diff)
	}
	at := now.UTC().Format("2006-01-02T15:04:05Z07:00")
	want := []run.SubissueData{{Action: "merged", Number: 8, Title: "Add the label", At: at}}
	if diff := cmp.Diff(want, subissueEntries(t, f)); diff != "" {
		t.Errorf("subissue entries (-want +got):\n%s", diff)
	}
}

func TestMergeSubissue_RefusesABranchNoSpawnOfTheAgentHas(t *testing.T) {
	t.Parallel()

	// Given issue #7 with open sub-issue #8 and a clone holding another work item's branch
	f, labels := mergeFixture(t, newSubIssuesGitHub("Add the label"))
	other := "schematicx/G-2-other-work"
	gitIn(t, f.clone, "branch", other)
	out := filepath.Join(t.TempDir(), "merge")

	// When the build agent merges that branch for #8
	fakeClaude(t, f.runner, "tool merge_subissue '"+mergeArgs(8, other)+"' '"+out+"'")
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then it is refused as a branch it did not spawn, and nothing is merged, labelled or recorded
	answer := readToolAnswer(t, out)
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "a branch you did not spawn") {
		t.Errorf("answer = %+v, want a refusal of a branch you did not spawn", answer)
	}
	if merges := mergesOn(t, f); len(merges) != 0 {
		t.Errorf("merges on %s = %v, want none", branch, merges)
	}
	if got := labelsOf(labels, 8); len(got) != 0 {
		t.Errorf("labels of #8 = %v, want none", got)
	}
	if got := subissueEntries(t, f); len(got) != 0 {
		t.Errorf("subissue entries = %+v, want none", got)
	}
}

func TestMergeSubissue_RefusesTheBranchOfASpawnStillRunning(t *testing.T) {
	t.Parallel()

	// Given issue #7 with open sub-issue #8, a build agent that spawns implement and merges its branch before waiting,
	// and an implement agent that changes label.txt only once the merge was answered
	f, labels := mergeFixture(t, newSubIssuesGitHub("Add the label"))
	dir := t.TempDir()
	proceed := filepath.Join(dir, "proceed")
	if out, err := exec.CommandContext(t.Context(), "mkfifo", proceed).CombinedOutput(); err != nil {
		t.Fatalf("mkfifo: %v\n%s", err, out)
	}
	out := filepath.Join(dir, "merge")
	spawningClaude(t, f.runner, `if [ -z "$resume" ]; then
tool spawn '`+implementSpawnArgs+`'
tool merge_subissue '`+mergeArgs(8, implementBranch)+`' '`+out+`'
echo go > '`+proceed+`'
tool wait '{}'
else
finish_ok
fi`, "cat '"+proceed+"' > /dev/null\necho Save > label.txt\nfinish_ok")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the merge is refused as the spawn still runs, and nothing is merged, labelled or recorded
	answer := readToolAnswer(t, out)
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "still running") {
		t.Errorf("answer = %+v, want a refusal that the spawn is still running", answer)
	}
	if merges := mergesOn(t, f); len(merges) != 0 {
		t.Errorf("merges on %s = %v, want none", branch, merges)
	}
	if got := labelsOf(labels, 8); len(got) != 0 {
		t.Errorf("labels of #8 = %v, want none", got)
	}
	if got := subissueEntries(t, f); len(got) != 0 {
		t.Errorf("subissue entries = %+v, want none", got)
	}
}

func TestMergeSubissue_AnswersAMergedSubIssueMergedAgainAsMergedWithoutASecondCommit(t *testing.T) {
	t.Parallel()

	// Given issue #7 with open sub-issue #8, a build agent that merges its implement spawn's branch for #8 twice
	f, _ := mergeFixture(t, newSubIssuesGitHub("Add the label"))
	dir := t.TempDir()
	mergeClaude(t, f.runner, dir, "echo Save > label.txt", mergeArgs(8, implementBranch), mergeArgs(8, implementBranch))

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the second merge answers that #8 is already merged, and the branch holds one merge and one merged entry
	answer := readToolAnswer(t, filepath.Join(dir, "merge-1"))
	if answer.IsError || !strings.Contains(answer.Content[0].Text, "#8 is already merged") {
		t.Errorf("second answer = %+v, want that #8 is already merged", answer)
	}
	if merges := mergesOn(t, f); len(merges) != 1 {
		t.Errorf("merges on %s = %v, want one", branch, merges)
	}
	if got := subissueEntries(t, f); len(got) != 1 || got[0].Action != "merged" {
		t.Errorf("subissue entries = %+v, want one merged", got)
	}
}

func TestMergeSubissue_AbortsAConflictingMergeLeavingTheWorktreeAsItWas(t *testing.T) {
	t.Parallel()

	// Given issue #7 with open sub-issue #8, an implement agent that leaves label.txt as Save, and a build agent that
	// commits label.txt as Store, leaves notes.txt untracked and notes HEAD and status before and after merging #8
	f, labels := mergeFixture(t, newSubIssuesGitHub("Add the label"))
	dir := t.TempDir()
	state := func(name string) string {
		return "{ git rev-parse HEAD; git status --porcelain; } > '" + filepath.Join(dir, name) + "'"
	}
	resumed := "echo Store > label.txt\ngit add label.txt\ngit commit --quiet -m store\necho note > notes.txt\n" +
		state("before")
	spawningClaude(t, f.runner, `if [ -z "$resume" ]; then
tool spawn '`+implementSpawnArgs+`'
tool wait '{}'
else
`+resumed+`
tool merge_subissue '`+mergeArgs(8, implementBranch)+`' '`+filepath.Join(dir, "merge")+`'
`+state("after")+`
finish_ok
fi`, "echo Save > label.txt\nfinish_ok")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the answer is an error with git's conflict text, HEAD and status are as before, no label is added and a
	// failed entry is stored
	answer := readToolAnswer(t, filepath.Join(dir, "merge"))
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "CONFLICT") {
		t.Errorf("answer = %+v, want an error with git's conflict text", answer)
	}
	if before, after := readNote(t, dir, "before"), readNote(t, dir, "after"); before != after {
		t.Errorf("worktree after the merge = %q, want as before %q", after, before)
	}
	if got := labelsOf(labels, 8); len(got) != 0 {
		t.Errorf("labels of #8 = %v, want none", got)
	}
	at := now.UTC().Format("2006-01-02T15:04:05Z07:00")
	want := []run.SubissueData{{Action: "failed", Number: 8, Title: "Add the label", At: at}}
	if diff := cmp.Diff(want, subissueEntries(t, f)); diff != "" {
		t.Errorf("subissue entries (-want +got):\n%s", diff)
	}
}

func TestMergeSubissue_AnswersThatAWorkItemWithoutAnIssueHasNone(t *testing.T) {
	t.Parallel()

	// Given a work item whose issue number is 0
	f, _ := mergeFixture(t, newSubIssuesGitHub("Add the label"))
	db, err := sql.Open("sqlite", f.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), `UPDATE work_items SET issue_number = 0`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	out := filepath.Join(t.TempDir(), "merge")

	// When the agent merges #8
	fakeClaude(t, f.runner, "tool merge_subissue '"+mergeArgs(8, implementBranch)+"' '"+out+"'")
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then it answers that the work item has no GitHub issue
	answer := readToolAnswer(t, out)
	if !answer.IsError || answer.Content[0].Text != "This work item has no GitHub issue." {
		t.Errorf("answer = %+v, want This work item has no GitHub issue.", answer)
	}
}

func TestMergeSubissue_RefusesASkippedSubIssueWithoutMergingOrLabelling(t *testing.T) {
	t.Parallel()

	// Given issue #7 with sub-issue #8 closed without the done label, and a build agent that merges its implement
	// spawn's branch for #8
	gh := newSubIssuesGitHub("Add the label")
	gh.subs[0]["state"] = "closed"
	f, labels := mergeFixture(t, gh)
	dir := t.TempDir()
	mergeClaude(t, f.runner, dir, "echo Save > label.txt", mergeArgs(8, implementBranch))

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the merge is refused as #8 was skipped, and nothing is merged or labelled
	answer := readToolAnswer(t, filepath.Join(dir, "merge-0"))
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "#8 was skipped") {
		t.Errorf("answer = %+v, want a refusal that #8 was skipped", answer)
	}
	if merges := mergesOn(t, f); len(merges) != 0 {
		t.Errorf("merges on %s = %v, want none", branch, merges)
	}
	if got := labelsOf(labels, 8); len(got) != 0 {
		t.Errorf("labels of #8 = %v, want none", got)
	}
}

func TestMergeSubissue_RefusesABranchAlreadyMergedForAnotherSubIssue(t *testing.T) {
	t.Parallel()

	// Given issue #7 with open sub-issues #8 and #9, and a build agent that merges its one implement spawn's branch for
	// #8, then the same branch for #9
	f, labels := mergeFixture(t, newSubIssuesGitHub("Add the label", "Style the button"))
	dir := t.TempDir()
	mergeClaude(t, f.runner, dir, "echo Save > label.txt", mergeArgs(8, implementBranch), mergeArgs(9, implementBranch))

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the merge for #9 is refused as the branch holds nothing new, and #9 gets no merge, trailer or label
	answer := readToolAnswer(t, filepath.Join(dir, "merge-1"))
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "nothing that is not already") {
		t.Errorf("answer = %+v, want a refusal that the branch holds nothing new", answer)
	}
	if merges := mergesOn(t, f); len(merges) != 1 {
		t.Errorf("merges on %s = %v, want only #8's", branch, merges)
	}
	if trailers := gitIn(t, f.clone, "log", "--format=%(trailers:key=Subtask,valueonly)",
		"refs/heads/"+branch); strings.Contains(trailers, "#9") {
		t.Errorf("trailers on %s = %q, want none for #9", branch, trailers)
	}
	if got := labelsOf(labels, 9); len(got) != 0 {
		t.Errorf("labels of #9 = %v, want none", got)
	}
}

func TestMergeSubissue_KeepsTheSpawnsUncommittedWorkWhenGitCannotReadItsCheckout(t *testing.T) {
	t.Parallel()

	// Given issue #7 with open sub-issue #8, an implement agent that leaves label.txt uncommitted and a corrupt index
	// so git status fails in its checkout, and a build agent that merges its branch for #8
	f, labels := mergeFixture(t, newSubIssuesGitHub("Add the label"))
	dir := t.TempDir()
	checkout := filepath.Join(dir, "checkout")
	mergeClaude(t, f.runner, dir, "echo Save > label.txt\npwd > '"+checkout+"'\necho broken > \"$(git rev-parse --git-dir)/index\"",
		mergeArgs(8, implementBranch))

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the merge is refused, nothing is merged or labelled, and the spawn's label.txt is still in its checkout
	answer := readToolAnswer(t, filepath.Join(dir, "merge-0"))
	if !answer.IsError {
		t.Errorf("answer = %+v, want an error", answer)
	}
	if merges := mergesOn(t, f); len(merges) != 0 {
		t.Errorf("merges on %s = %v, want none", branch, merges)
	}
	if got := labelsOf(labels, 8); len(got) != 0 {
		t.Errorf("labels of #8 = %v, want none", got)
	}
	if content, err := os.ReadFile(filepath.Join(readNote(t, dir, "checkout"), "label.txt")); err != nil ||
		string(content) != "Save\n" {
		t.Errorf("label.txt in the spawn's checkout = %q, %v; want Save kept", content, err)
	}
}
