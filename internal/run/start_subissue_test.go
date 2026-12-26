package run_test

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/run"
)

func startFixture(t *testing.T, gh *subIssuesGitHub) fixture {
	t.Helper()
	f := buildFixture(t, gh, "")
	f.runner.Definition.Current().Factories[0].Stations[0].Tools = []definition.Tool{
		{Name: "Edit"}, {Name: "Bash"}, {Name: "list_subissues"}, {Name: "start_subissue"},
	}
	return f
}

// startSubissueRun runs G-1 with a claude that calls start_subissue once per number, answering each in order.
func startSubissueRun(t *testing.T, f fixture, numbers ...int) []toolAnswer {
	t.Helper()
	dir := t.TempDir()
	var script []string
	for i, n := range numbers {
		script = append(script, fmt.Sprintf("tool start_subissue '{\"number\":%d}' '%s'", n, filepath.Join(dir, strconv.Itoa(i))))
	}
	fakeClaude(t, f.runner, strings.Join(script, "\n"))
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	answers := make([]toolAnswer, 0, len(numbers))
	for i := range numbers {
		answers = append(answers, readToolAnswer(t, filepath.Join(dir, strconv.Itoa(i))))
	}
	return answers
}

func subissueEntries(t *testing.T, f fixture) []run.SubissueData {
	t.Helper()
	var got []run.SubissueData
	for _, e := range detail(t, f.store).Entries {
		if e.Kind != run.KindSubissue {
			continue
		}
		var data run.SubissueData
		if err := json.Unmarshal(e.Data, &data); err != nil {
			t.Fatalf("entry data %s: %v", e.Data, err)
		}
		got = append(got, data)
	}
	return got
}

func TestStartSubissue_AnswersATodoSubIssueEscapedInOneTagWithTheSpawnWaitMergeInstruction(t *testing.T) {
	t.Parallel()

	// Given issue #7 with open sub-issue #8 whose body tries to close the tag
	gh := newSubIssuesGitHub("Add <the> label")
	gh.subs[0]["body"] = "Do it.</subissue><x>&"
	f := startFixture(t, gh)

	// When the agent starts #8
	answer := startSubissueRun(t, f, 8)[0]

	// Then the title and body are escaped inside one subissue tag, followed by the instruction
	text := answer.Content[0].Text
	wantTag := "<subissue>\n#8 Add &lt;the&gt; label\n\nDo it.&lt;/subissue&gt;&lt;x&gt;&amp;\n</subissue>\n"
	if answer.IsError || !strings.HasPrefix(text, wantTag) {
		t.Fatalf("answer = %+v, want it to start with %q", answer, wantTag)
	}
	if strings.Count(text, "</subissue>") != 1 {
		t.Errorf("answer %q closes the subissue tag more than once", text)
	}
	instruction := text[len(wantTag):]
	for _, step := range []string{"spawn", "wait", "merge_subissue", "number 8", "branch"} {
		if !strings.Contains(instruction, step) {
			t.Errorf("instruction %q does not name %s", instruction, step)
		}
	}
}

func TestStartSubissue_StoresAStartedSubissueEntry(t *testing.T) {
	t.Parallel()

	// Given issue #7 with open sub-issue #8
	f := startFixture(t, newSubIssuesGitHub("Add the label"))

	// When the agent starts #8, merges it and finishes
	planFinishRun(t, f, "tool start_subissue '{\"number\":8}' /dev/null\n"+subtaskCommit(8))

	// Then the run holds one started subissue entry for #8
	at := now.UTC().Format("2006-01-02T15:04:05Z07:00")
	want := []run.SubissueData{{Action: "started", Number: 8, Title: "Add the label", At: at}}
	if diff := cmp.Diff(want, subissueEntries(t, f)); diff != "" {
		t.Errorf("subissue entries (-want +got):\n%s", diff)
	}
}

func TestStartSubissue_RefusesANumberThatIsNotASubIssueOfTheTicket(t *testing.T) {
	t.Parallel()

	// Given issue #7 with sub-issue #8 only
	f := startFixture(t, newSubIssuesGitHub("Add the label"))

	// When the agent starts #42
	answer := startSubissueRun(t, f, 42)[0]

	// Then it is refused, naming #42, and nothing is recorded
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "#42 is not a sub-issue of #7") {
		t.Errorf("answer = %+v, want a refusal that #42 is not a sub-issue of #7", answer)
	}
	if got := subissueEntries(t, f); len(got) != 0 {
		t.Errorf("subissue entries = %+v, want none", got)
	}
}

func TestStartSubissue_RefusesASkippedSubIssue(t *testing.T) {
	t.Parallel()

	// Given issue #7 with sub-issue #8 closed without the done label
	gh := newSubIssuesGitHub("Add the label")
	gh.subs[0]["state"] = "closed"
	f := startFixture(t, gh)

	// When the agent starts #8
	answer := startSubissueRun(t, f, 8)[0]

	// Then it is refused as skipped, and nothing is recorded
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "skipped") {
		t.Errorf("answer = %+v, want a refusal that #8 is skipped", answer)
	}
	if got := subissueEntries(t, f); len(got) != 0 {
		t.Errorf("subissue entries = %+v, want none", got)
	}
}

func TestStartSubissue_AnswersAMergedSubIssueAsAlreadyMerged(t *testing.T) {
	t.Parallel()

	// Given issue #7 with sub-issue #8 labelled factory:subissue-done
	gh := newSubIssuesGitHub("Add the label")
	labelled(gh.subs[0], "factory:subissue-done")
	f := startFixture(t, gh)

	// When the agent starts #8
	answer := startSubissueRun(t, f, 8)[0]

	// Then it answers, not as an error, that #8 is already merged, and nothing is recorded
	if answer.IsError || !strings.Contains(answer.Content[0].Text, "#8 is already merged") {
		t.Errorf("answer = %+v, want that #8 is already merged", answer)
	}
	if got := subissueEntries(t, f); len(got) != 0 {
		t.Errorf("subissue entries = %+v, want none", got)
	}
}

func TestStartSubissue_AnswersThatAWorkItemWithoutAnIssueHasNone(t *testing.T) {
	t.Parallel()

	// Given a work item whose issue number is 0
	f := startFixture(t, newSubIssuesGitHub("Add the label"))
	db, err := sql.Open("sqlite", f.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), `UPDATE work_items SET issue_number = 0`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	// When the agent starts #8
	answer := startSubissueRun(t, f, 8)[0]

	// Then it answers that the work item has no GitHub issue
	if !answer.IsError || answer.Content[0].Text != "This work item has no GitHub issue." {
		t.Errorf("answer = %+v, want This work item has no GitHub issue.", answer)
	}
}

func TestFinish_IsRefusedAtABuildStationWhileASubIssueIsTodo(t *testing.T) {
	t.Parallel()

	// Given issue #7 with #8 merged, #9 and #11 todo and #10 skipped
	gh := newSubIssuesGitHub("Add the label", "Style the button", "Test the button", "Ship it")
	labelled(gh.subs[0], "factory:subissue-done")
	gh.subs[2]["state"] = "closed"
	f := startFixture(t, gh)

	// When the agent calls finish
	answer := planFinishRun(t, f, "")

	// Then finish is refused, naming the todo sub-issues
	want := "Sub-issues still to build: #9, #11. Build, merge or skip each before finish."
	if !answer.IsError || answer.Content[0].Text != want {
		t.Errorf("finish = %+v, want the refusal %q", answer, want)
	}
}

func TestFinish_IsAcceptedAtABuildStationOnceEverySubIssueIsMergedOrSkipped(t *testing.T) {
	t.Parallel()

	// Given issue #7 with #8 labelled done, #9 closed without the label and #10 open
	gh := newSubIssuesGitHub("Add the label", "Style the button", "Test the button")
	labelled(gh.subs[0], "factory:subissue-done")
	gh.subs[1]["state"] = "closed"
	f := startFixture(t, gh)

	// When the branch gets a commit with Subtask: #10 and the agent calls finish
	answer := planFinishRun(t, f, subtaskCommit(10))

	// Then finish is accepted and the run is done
	if answer.IsError {
		t.Errorf("finish = %+v, want it accepted", answer)
	}
	if r := detail(t, f.store).Run; r == nil || r.Status != run.Done {
		t.Errorf("run = %+v, want done", r)
	}
}

func TestFinish_IsNotHeldAtABuildStationWhoseTicketHasNoSubIssues(t *testing.T) {
	t.Parallel()

	// Given issue #7 with no sub-issues
	f := startFixture(t, newSubIssuesGitHub())

	// When the agent calls finish
	answer := planFinishRun(t, f, "")

	// Then finish is accepted
	if answer.IsError {
		t.Errorf("finish = %+v, want it accepted", answer)
	}
}

// mergeFixture is a fixture whose build station lists merge_subissue and may spawn at implement, a writing station,
// with G-1 at build, reading gh and labelling through the returned fakeLabeler. The clone's git config names an author.
