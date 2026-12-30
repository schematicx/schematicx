package engine_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/runner"
)

func mergeFixture(t *testing.T, gh *subIssuesGitHub) (fixture, *fakeLabeler) {
	t.Helper()
	f := newFixture(t, "")
	withStations(t, f,
		factory.Station{
			Name: "build", Next: to(factory.End), Spawns: []string{"implement"},
			Tools: []factory.Tool{{Name: "Edit"}, {Name: "Bash"}, {Name: "merge_subissue"}},
		},
		factory.Station{Name: "implement", Next: to(factory.End), Tools: writingTools},
	)
	labels := &fakeLabeler{}
	labelWith(t, f, labels, gh)
	gitIn(t, f.personClone, "config", "user.name", "test")
	gitIn(t, f.personClone, "config", "user.email", "test@example.com")
	return f, labels
}

// mergeArgs is merge_subissue's arguments for sub-issue n on branch.
func mergeArgs(n int, branch string) string {
	return fmt.Sprintf(`{"number":%d,"branch":"%s"}`, n, branch)
}

// mergeClaude puts a claude first on PATH. Build, started fresh, spawns an implement agent and waits; resumed, it calls
// merge_subissue once per args, answer i in dir/merge-i, and finishes. Implement runs implement in its worktree and
// finishes.
func mergeClaude(t *testing.T, eng *engine.Engine, dir, implement string, args ...string) {
	t.Helper()
	spawningClaude(t, eng, `if [ -z "$resume" ]; then
tool spawn '`+implementSpawnArgs+`'
tool wait '{}'
else
`+mergeCommands(dir, args)+`
finish_ok
fi`, implement+"\nfinish_ok")
}

// mergeCommands is one merge_subissue call per args, answer i in dir/merge-i, a line each.
func mergeCommands(dir string, args []string) string {
	merges := make([]string, len(args))
	for i, a := range args {
		merges[i] = "tool merge_subissue '" + a + "' '" + filepath.Join(dir, "merge-"+strconv.Itoa(i)) + "'"
	}
	return strings.Join(merges, "\n")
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
	mergeClaude(t, f.engine, dir, "echo Save > label.txt", mergeArgs(8, implementBranch))

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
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
	want := []factory.SubissueData{{Action: "merged", Number: 8, Title: "Add the label", At: at}}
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
	fakeClaude(t, f.engine, "tool merge_subissue '"+mergeArgs(8, other)+"' '"+out+"'")
	if err := f.engine.RunOnce(t.Context()); err != nil {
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
	spawningClaude(t, f.engine, `if [ -z "$resume" ]; then
tool spawn '`+implementSpawnArgs+`'
tool merge_subissue '`+mergeArgs(8, implementBranch)+`' '`+out+`'
echo go > '`+proceed+`'
tool wait '{}'
else
finish_ok
fi`, "cat '"+proceed+"' > /dev/null\necho Save > label.txt\nfinish_ok")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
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
	mergeClaude(t, f.engine, dir, "echo Save > label.txt", mergeArgs(8, implementBranch), mergeArgs(8, implementBranch))

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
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
	spawningClaude(t, f.engine, `if [ -z "$resume" ]; then
tool spawn '`+implementSpawnArgs+`'
tool wait '{}'
else
`+resumed+`
tool merge_subissue '`+mergeArgs(8, implementBranch)+`' '`+filepath.Join(dir, "merge")+`'
`+state("after")+`
finish_ok
fi`, "echo Save > label.txt\nfinish_ok")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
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
	want := []factory.SubissueData{{Action: "failed", Number: 8, Title: "Add the label", At: at}}
	if diff := cmp.Diff(want, subissueEntries(t, f)); diff != "" {
		t.Errorf("subissue entries (-want +got):\n%s", diff)
	}
}

func TestMergeSubissue_AnswersThatAWorkItemWithoutAnIssueHasNone(t *testing.T) {
	t.Parallel()

	// Given a work item without a ticket
	f, _ := mergeFixture(t, newSubIssuesGitHub("Add the label"))
	db, err := sql.Open("sqlite", rawDSN(f.dbPath))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), `UPDATE work_items SET ticket_id = NULL`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	out := filepath.Join(t.TempDir(), "merge")

	// When the agent merges #8
	fakeClaude(t, f.engine, "tool merge_subissue '"+mergeArgs(8, implementBranch)+"' '"+out+"'")
	if err := f.engine.RunOnce(t.Context()); err != nil {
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
	mergeClaude(t, f.engine, dir, "echo Save > label.txt", mergeArgs(8, implementBranch))

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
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
	mergeClaude(t, f.engine, dir, "echo Save > label.txt", mergeArgs(8, implementBranch), mergeArgs(9, implementBranch))

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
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
	mergeClaude(t, f.engine, dir, "echo Save > label.txt\npwd > '"+checkout+"'\necho broken > \"$(git rev-parse --git-dir)/index\"",
		mergeArgs(8, implementBranch))

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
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

const secondImplementBranch = "schematicx/G-1-spawn-implement-2"

// subissueSpawnArgs is spawn's arguments for an implement agent that builds sub-issue n.
func subissueSpawnArgs(n int) string {
	return fmt.Sprintf(`{"station":"implement","title":"Build #%d","message":"Build #%d.","subissue":%d}`, n, n, n)
}

// twoSpawnsClaude puts a claude first on PATH. Build, started fresh, spawns implement for #8, then for #9, and waits;
// resumed, it calls merge_subissue once per args, answer i in dir/merge-i, and finishes. Implement writes
// built-<n>.txt for the sub-issue its message names, so the two branches never conflict, and finishes.
func twoSpawnsClaude(t *testing.T, eng *engine.Engine, dir string, args ...string) {
	t.Helper()
	spawningClaude(t, eng, `if [ -z "$resume" ]; then
tool spawn '`+subissueSpawnArgs(8)+`'
tool spawn '`+subissueSpawnArgs(9)+`'
tool wait '{}'
else
`+mergeCommands(dir, args)+`
finish_ok
fi`, implementBySubissue)
}

const implementBySubissue = `case "$prompt" in
*'Build #8.'*) echo 8 > built-8.txt ;;
*) echo 9 > built-9.txt ;;
esac
finish_ok`

func TestMergeSubissue_RefusesASpawnsBranchUnderAnotherSubIssuesNumberLeavingAllAsItWas(t *testing.T) {
	t.Parallel()

	// Given issue #7 with open sub-issues #8 and #9, and a build agent that spawns implement for each and merges #8's
	// branch as #9
	f, labels := mergeFixture(t, newSubIssuesGitHub("Add the label", "Style the button"))
	dir := t.TempDir()
	twoSpawnsClaude(t, f.engine, dir, mergeArgs(9, implementBranch))
	start := strings.TrimSpace(gitIn(t, f.clone, "rev-parse", "HEAD"))

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the merge is refused naming #8, and G-1's branch, the labels and the subissue entries are as they were
	answer := readToolAnswer(t, filepath.Join(dir, "merge-0"))
	want := implementBranch + " was built for #8, not #9; merge it with number 8."
	if !answer.IsError || answer.Content[0].Text != want {
		t.Errorf("answer = %+v, want the error %q", answer, want)
	}
	if head := strings.TrimSpace(gitIn(t, f.clone, "rev-parse", "refs/heads/"+branch)); head != start {
		t.Errorf("head of %s = %s, want %s as it started", branch, head, start)
	}
	if got := append(labelsOf(labels, 8), labelsOf(labels, 9)...); len(got) != 0 {
		t.Errorf("labels of #8 and #9 = %v, want none", got)
	}
	if got := subissueEntries(t, f); len(got) != 0 {
		t.Errorf("subissue entries = %+v, want none", got)
	}
}

func TestMergeSubissue_RefusesASpawnsBranchUnderAnotherSubIssuesNumberThatIsAlreadyMergedWithoutLabelling(t *testing.T) {
	t.Parallel()

	// Given issue #7 with open sub-issues #8 and #9 that carries no done label, and a build agent that spawns implement
	// for each, merges #9's branch as #9, then #8's branch as #9
	f, labels := mergeFixture(t, newSubIssuesGitHub("Add the label", "Style the button"))
	dir := t.TempDir()
	twoSpawnsClaude(t, f.engine, dir, mergeArgs(9, secondImplementBranch), mergeArgs(9, implementBranch))

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the second merge is refused naming #8, and #9 got only the done label of its own merge
	answer := readToolAnswer(t, filepath.Join(dir, "merge-1"))
	want := implementBranch + " was built for #8, not #9; merge it with number 8."
	if !answer.IsError || answer.Content[0].Text != want {
		t.Errorf("answer = %+v, want the error %q", answer, want)
	}
	wantLabels := []string{"add factory:subissue-done to acme/widgets#9"}
	if diff := cmp.Diff(wantLabels, append(labelsOf(labels, 8), labelsOf(labels, 9)...)); diff != "" {
		t.Errorf("labels of #8 and #9 (-want +got):\n%s", diff)
	}
}

func TestMergeSubissue_RefusesARunningSpawnsBranchUnderAnotherSubIssuesNumberThatIsAlreadyMergedWithoutLabelling(
	t *testing.T,
) {
	t.Parallel()

	// Given issue #7 with open sub-issues #8 and #9 that carries no done label, and a build agent that spawns implement
	// for #9 and merges its branch as #9, then spawns implement for #8 and merges that branch as #9 while it still runs
	f, labels := mergeFixture(t, newSubIssuesGitHub("Add the label", "Style the button"))
	dir := t.TempDir()
	proceed := filepath.Join(dir, "proceed")
	if out, err := exec.CommandContext(t.Context(), "mkfifo", proceed).CombinedOutput(); err != nil {
		t.Fatalf("mkfifo: %v\n%s", err, out)
	}
	second := filepath.Join(dir, "second")
	spawningClaude(t, f.engine, `if [ -z "$resume" ]; then
tool spawn '`+subissueSpawnArgs(9)+`'
tool wait '{}'
elif [ ! -e '`+second+`' ]; then
touch '`+second+`'
tool merge_subissue '`+mergeArgs(9, implementBranch)+`' '`+filepath.Join(dir, "merge-0")+`'
tool spawn '`+subissueSpawnArgs(8)+`'
tool merge_subissue '`+mergeArgs(9, secondImplementBranch)+`' '`+filepath.Join(dir, "merge-1")+`'
echo go > '`+proceed+`'
tool wait '{}'
else
finish_ok
fi`, `case "$prompt" in
*'Build #8.'*) cat '`+proceed+`' > /dev/null; echo 8 > built-8.txt ;;
*) echo 9 > built-9.txt ;;
esac
finish_ok`)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the second merge is refused naming #8, and #9 got only the done label of its own merge
	answer := readToolAnswer(t, filepath.Join(dir, "merge-1"))
	want := secondImplementBranch + " was built for #8, not #9; merge it with number 8."
	if !answer.IsError || answer.Content[0].Text != want {
		t.Errorf("answer = %+v, want the error %q", answer, want)
	}
	wantLabels := []string{"add factory:subissue-done to acme/widgets#9"}
	if diff := cmp.Diff(wantLabels, append(labelsOf(labels, 8), labelsOf(labels, 9)...)); diff != "" {
		t.Errorf("labels of #8 and #9 (-want +got):\n%s", diff)
	}
}

func TestMergeSubissue_MergesEachSpawnByItsOwnNumberAfterARefusedMismatch(t *testing.T) {
	t.Parallel()

	// Given issue #7 with open sub-issues #8 and #9, and a build agent that spawns implement for each, merges #8's
	// branch as #9, then #8's as #8 and #9's as #9
	f, labels := mergeFixture(t, newSubIssuesGitHub("Add the label", "Style the button"))
	dir := t.TempDir()
	twoSpawnsClaude(t, f.engine, dir,
		mergeArgs(9, implementBranch), mergeArgs(8, implementBranch), mergeArgs(9, secondImplementBranch))

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the mismatch is refused, both right merges succeed, and each sub-issue got one done label and one entry
	if answer := readToolAnswer(t, filepath.Join(dir, "merge-0")); !answer.IsError {
		t.Errorf("first answer = %+v, want a refusal", answer)
	}
	for i, n := range []int{8, 9} {
		answer := readToolAnswer(t, filepath.Join(dir, "merge-"+strconv.Itoa(i+1)))
		if answer.IsError || !strings.Contains(answer.Content[0].Text, fmt.Sprintf("#%d", n)+" ") {
			t.Errorf("answer for #%d = %+v, want that it is done", n, answer)
		}
		want := []string{fmt.Sprintf("add factory:subissue-done to acme/widgets#%d", n)}
		if diff := cmp.Diff(want, labelsOf(labels, n)); diff != "" {
			t.Errorf("labels of #%d (-want +got):\n%s", n, diff)
		}
	}
	at := now.UTC().Format("2006-01-02T15:04:05Z07:00")
	want := []factory.SubissueData{
		{Action: "merged", Number: 8, Title: "Add the label", At: at},
		{Action: "merged", Number: 9, Title: "Style the button", At: at},
	}
	if diff := cmp.Diff(want, subissueEntries(t, f)); diff != "" {
		t.Errorf("subissue entries (-want +got):\n%s", diff)
	}
}

func TestMergeSubissue_HonoursTheSubIssueASpawnWasMadeForAfterARestart(t *testing.T) {
	t.Parallel()

	// Given issue #7 with open sub-issues #8 and #9, a build agent that spawned implement for each, waited and then
	// asked the person, and a restarted engine; resumed by the reply, the agent merges #8's branch as #9, then as #8
	f, labels := mergeFixture(t, newSubIssuesGitHub("Add the label", "Style the button"))
	withAskPerson(f)
	dir := t.TempDir()
	spawningClaude(t, f.engine, `case "$prompt" in
*'Merge them.'*)
tool merge_subissue '`+mergeArgs(9, implementBranch)+`' '`+filepath.Join(dir, "merge-0")+`'
tool merge_subissue '`+mergeArgs(8, implementBranch)+`' '`+filepath.Join(dir, "merge-1")+`'
finish_ok ;;
*'Every agent you spawned'*) tool ask_person '{"question":"Merge now?"}' ;;
*)
tool spawn '`+subissueSpawnArgs(8)+`'
tool spawn '`+subissueSpawnArgs(9)+`'
tool wait '{}' ;;
esac`, implementBySubissue)
	parkG1(t, f)
	restarted := restartedEngine(t, f)
	restarted.Tickets, restarted.Labels = f.engine.Tickets, f.engine.Labels
	if err := restarted.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	// When the person replies through the restarted engine and it runs once
	if err := restarted.Reply(t.Context(), "G", 1, "build", 1, "Merge them.", nil); err != nil {
		t.Fatalf("Reply: %v", err)
	}
	if err := restarted.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then merging as #9 is refused naming #8, and merging as #8 succeeds with only #8 labelled
	answer := readToolAnswer(t, filepath.Join(dir, "merge-0"))
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "was built for #8, not #9") {
		t.Errorf("first answer = %+v, want a refusal naming #8", answer)
	}
	if answer := readToolAnswer(t, filepath.Join(dir, "merge-1")); answer.IsError {
		t.Errorf("second answer = %+v, want #8 merged", answer)
	}
	want := []string{"add factory:subissue-done to acme/widgets#8"}
	if diff := cmp.Diff(want, append(labelsOf(labels, 8), labelsOf(labels, 9)...)); diff != "" {
		t.Errorf("labels of #8 and #9 (-want +got):\n%s", diff)
	}
}

func TestMergeSubissue_MergesASpawnMadeWithoutASubissueUnderTheNumberGiven(t *testing.T) {
	t.Parallel()

	// Given issue #7 with open sub-issues #8 and #9, and a build agent that spawns implement without a subissue and
	// merges its branch for #9
	f, labels := mergeFixture(t, newSubIssuesGitHub("Add the label", "Style the button"))
	dir := t.TempDir()
	mergeClaude(t, f.engine, dir, "echo Save > label.txt", mergeArgs(9, implementBranch))

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then #9 is merged and labelled done
	if answer := readToolAnswer(t, filepath.Join(dir, "merge-0")); answer.IsError {
		t.Errorf("answer = %+v, want #9 merged", answer)
	}
	want := []string{"add factory:subissue-done to acme/widgets#9"}
	if diff := cmp.Diff(want, labelsOf(labels, 9)); diff != "" {
		t.Errorf("labels of #9 (-want +got):\n%s", diff)
	}
}

func TestMergeSubissue_IsAnsweredWhileTheBuildTurnHoldsTheRunnersOnlyPlace(t *testing.T) {
	t.Parallel()

	// Given a runner of one place, issue #7 with open sub-issue #8, and a build agent that spawns implement, waits and,
	// resumed in the only place, merges its branch for #8
	f, _ := mergeFixture(t, newSubIssuesGitHub("Add the label"))
	f.setPlaces(t, 1)
	dir := t.TempDir()
	mergeClaude(t, f.engine, dir, "echo Save > label.txt", mergeArgs(8, implementBranch))

	// When the engine runs once, within a minute
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	if err := f.engine.RunOnce(ctx); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the merge is answered as merged
	answer := readToolAnswer(t, filepath.Join(dir, "merge-0"))
	if answer.IsError || !strings.HasPrefix(answer.Content[0].Text, "Merged ") {
		t.Errorf("answer = %+v, want Merged …", answer)
	}
}

func TestMergeSubissue_AnswersAnUnknownOutcomeWhenTheMergesAnswerIsLostAndAlreadyMergedWhenCalledAgain(t *testing.T) {
	t.Parallel()

	// Given issue #7 with open sub-issue #8, a runner that loses every merge's answer, actions answered within 5 s, and
	// a build agent that merges its implement spawn's branch for #8 twice
	f, _ := mergeFixture(t, newSubIssuesGitHub("Add the label"))
	f.engine.ActionLimit = 5 * time.Second
	gate := newGatedActions(f.engine)
	gate.drop = func(req runner.ActionRequest, _ int) bool { return req.Kind == runner.ActionMergeSpawn }
	f.stopJobs()
	f.stopJobs = runJobsThrough(t, f.engine, config.DefaultMaxWorking, gate)
	dir := t.TempDir()
	mergeClaude(t, f.engine, dir, "echo Save > label.txt", mergeArgs(8, implementBranch), mergeArgs(8, implementBranch))

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the first merge answers that its outcome is unknown, the second that #8 is already merged, the runner
	// merged once, and the branch holds the spawn's merge once
	first := readToolAnswer(t, filepath.Join(dir, "merge-0"))
	if !first.IsError || !strings.Contains(first.Content[0].Text, "outcome is unknown") {
		t.Errorf("first answer = %+v, want that the outcome is unknown", first)
	}
	second := readToolAnswer(t, filepath.Join(dir, "merge-1"))
	if second.IsError || !strings.Contains(second.Content[0].Text, "#8 is already merged") {
		t.Errorf("second answer = %+v, want that #8 is already merged", second)
	}
	if n := gate.takes(runner.ActionMergeSpawn); n != 1 {
		t.Errorf("the runner merged %d times, want once", n)
	}
	count := strings.TrimSpace(gitIn(t, f.clone, "rev-list", "--count", "--merges", "refs/heads/"+branch))
	if count != "1" {
		t.Errorf("merges on %s = %s, want 1", branch, count)
	}
}

func TestMergeSubissue_RecordsTheSubIssueAsMergedWhenCalledAgainAfterTheMergesAnswerWasLost(t *testing.T) {
	t.Parallel()

	// Given issue #7 with open sub-issue #8, a runner that loses every merge's answer, actions answered within 5 s, and
	// a build agent that merges its implement spawn's branch for #8 twice
	f, _ := mergeFixture(t, newSubIssuesGitHub("Add the label"))
	f.engine.ActionLimit = 5 * time.Second
	gate := newGatedActions(f.engine)
	gate.drop = func(req runner.ActionRequest, _ int) bool { return req.Kind == runner.ActionMergeSpawn }
	f.stopJobs()
	f.stopJobs = runJobsThrough(t, f.engine, config.DefaultMaxWorking, gate)
	dir := t.TempDir()
	mergeClaude(t, f.engine, dir, "echo Save > label.txt", mergeArgs(8, implementBranch), mergeArgs(8, implementBranch))

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run records #8 as merged once
	if got := subissueEntries(t, f); len(got) != 1 || got[0].Action != "merged" || got[0].Number != 8 {
		t.Errorf("subissue entries = %+v, want #8 merged once", got)
	}
}

func TestMergeSubissue_RemovesTheSpawnsWorktreeAtALaterTryWithoutMergingAgainWhenItsRemovalFailed(t *testing.T) {
	t.Parallel()

	// Given issue #7 with open sub-issue #8, an implement agent that leaves work uncommitted in its worktree and locks
	// it, so its removal fails, and a build agent that merges its branch for #8
	f, _ := mergeFixture(t, newSubIssuesGitHub("Add the label"))
	clock := &testClock{at: now}
	f.engine.Now = clock.now
	dir := t.TempDir()
	mergeClaude(t, f.engine, dir, `echo Save > label.txt && git worktree lock "$PWD"`, mergeArgs(8, implementBranch))
	runOnce(t, f.engine)
	if answer := readToolAnswer(t, filepath.Join(dir, "merge-0")); answer.IsError {
		t.Fatalf("answer = %+v, want #8 merged", answer)
	}
	left := cleanupsLeft(t, f)
	if len(left) != 1 || left[0].Kind != factory.CleanupRemove || left[0].SpawnRunID == 0 {
		t.Fatalf("clean-ups after the merge = %+v, want the spawn's worktree's removal", left)
	}
	spawnWorktree := filepath.Join(f.home, "checkouts", "G-1-spawn-"+strconv.FormatInt(left[0].SpawnRunID, 10))

	// When the worktree is unlocked, the engine's clock moves past the next try and the engine wakes
	gitIn(t, f.clone, "worktree", "unlock", spawnWorktree)
	clock.set(now.Add(engine.MaxCleanupRetry + time.Second))
	runOnce(t, f.engine)

	// Then the spawn's worktree is gone, no clean-up is left and the branch holds the spawn's merge once
	assertGone(t, spawnWorktree)
	if left := cleanupsLeft(t, f); len(left) != 0 {
		t.Errorf("clean-ups = %+v, want none", left)
	}
	if merges := mergesOn(t, f); len(merges) != 1 {
		t.Errorf("merges on %s = %v, want one", branch, merges)
	}
}

func TestMergeSubissue_RemovesTheSpawnsWorktreeAtALaterTryWhenItsRemovalFailedAndTheMergesAnswerWasLost(t *testing.T) {
	t.Parallel()

	// Given issue #7 with open sub-issue #8, an implement agent that leaves work uncommitted in its worktree and locks
	// it, so its removal fails, a runner that loses every merge's answer, actions answered within 5 s, and a build
	// agent that merges its branch for #8 twice
	f, _ := mergeFixture(t, newSubIssuesGitHub("Add the label"))
	clock := &testClock{at: now}
	f.engine.Now = clock.now
	f.engine.ActionLimit = 5 * time.Second
	gate := newGatedActions(f.engine)
	gate.drop = func(req runner.ActionRequest, _ int) bool { return req.Kind == runner.ActionMergeSpawn }
	f.stopJobs()
	f.stopJobs = runJobsThrough(t, f.engine, config.DefaultMaxWorking, gate)
	dir := t.TempDir()
	mergeClaude(t, f.engine, dir, `echo Save > label.txt && git worktree lock "$PWD"`,
		mergeArgs(8, implementBranch), mergeArgs(8, implementBranch))
	runOnce(t, f.engine)
	if answer := readToolAnswer(t, filepath.Join(dir, "merge-1")); answer.IsError {
		t.Fatalf("second answer = %+v, want #8 already merged", answer)
	}
	left, err := filepath.Glob(filepath.Join(f.home, "checkouts", "G-1-spawn-*"))
	if err != nil || len(left) != 1 {
		t.Fatalf("spawn worktrees after the merges = %v, %v, want the one left", left, err)
	}
	spawnWorktree := left[0]

	// When the worktree is unlocked, the engine's clock moves past the next try and the engine wakes
	gitIn(t, f.clone, "worktree", "unlock", spawnWorktree)
	clock.set(now.Add(engine.MaxCleanupRetry + time.Second))
	runOnce(t, f.engine)

	// Then the spawn's worktree is gone and the branch holds the spawn's merge once
	assertGone(t, spawnWorktree)
	if merges := mergesOn(t, f); len(merges) != 1 {
		t.Errorf("merges on %s = %v, want one", branch, merges)
	}
}

func TestRunOnce_EndsPromptlyWhenTheEngineStopsDuringAWritingSpawnWhoseRunnerNoLongerAnswers(t *testing.T) {
	t.Parallel()

	// Given issue #7 with open sub-issue #8, actions answered within 2 minutes, a runner that answers no check of a
	// worktree for changes, as one that stopped taking actions, and an implement agent that signals once it runs
	f, _ := mergeFixture(t, newSubIssuesGitHub("Add the label"))
	f.engine.ActionLimit = 2 * time.Minute
	gate := newGatedActions(f.engine)
	gate.drop = func(req runner.ActionRequest, _ int) bool { return req.Kind == runner.ActionHasChanges }
	f.stopJobs()
	f.stopJobs = runJobsThrough(t, f.engine, config.DefaultMaxWorking, gate)
	dir := t.TempDir()
	started := filepath.Join(dir, "started")
	if out, err := exec.CommandContext(t.Context(), "mkfifo", started).CombinedOutput(); err != nil {
		t.Fatalf("mkfifo: %v\n%s", err, out)
	}
	mergeClaude(t, f.engine, dir, "echo Save > label.txt\necho go > '"+started+"'\nsleep 60")

	// When the engine runs once and is stopped once the implement agent runs
	ctx, cancel := context.WithCancel(t.Context())
	ran := make(chan error, 1)
	go func() { ran <- f.engine.RunOnce(ctx) }()
	if _, err := os.ReadFile(started); err != nil {
		t.Fatalf("read %s: %v", started, err)
	}
	cancel()

	// Then the run ends within 30 s
	select {
	case err := <-ran:
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Errorf("RunOnce: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("RunOnce did not end within 30 s of the stop")
	}
}

func TestMergeSubissue_MergesASpawnWhenASecondRunnerHasAFreePlaceButNotTheWorkItemsFolders(t *testing.T) {
	t.Parallel()

	// Given two runners of one place each with homes of their own, issue #7 with open sub-issue #8, and a build agent
	// that spawns implement, waits and merges its branch for #8
	f, _ := mergeFixture(t, newSubIssuesGitHub("Add the label"))
	f.setPlaces(t, 1)
	dir := t.TempDir()
	mergeClaude(t, f.engine, dir, "echo Save > label.txt", mergeArgs(8, implementBranch))
	second := localWork(t.TempDir(), f.engine.Logger, f.engine.Now,
		f.gateway.clone("Acme/Widgets", f.origin, f.personClone))
	second.ClaudeCommand = workOf(t, f.engine).ClaudeCommand
	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	jobs := &announcing{Jobs: f.engine, announced: make(chan struct{})}
	done := make(chan error, 1)
	go func() {
		done <- (&runner.Local{Jobs: jobs, Work: second, Holder: "a-second", Places: 1, Logger: f.engine.Logger}).Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("run the second runner's jobs: %v", err)
		}
	})
	receive(t, jobs.announced, "announcement of the second runner")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the merge is answered as merged
	answer := readToolAnswer(t, filepath.Join(dir, "merge-0"))
	if answer.IsError || !strings.HasPrefix(answer.Content[0].Text, "Merged ") {
		t.Errorf("answer = %+v, want Merged …", answer)
	}
}
