package engine_test

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/ticket/trackertest"
)

func startFixture(t *testing.T, gh *subIssuesGitHub) fixture {
	t.Helper()
	f := buildFixture(t, gh, "")
	f.engine.Definition.Current().Factories[0].Stations[0].Tools = []factory.Tool{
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
	fakeClaude(t, f.engine, strings.Join(script, "\n"))
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	answers := make([]toolAnswer, 0, len(numbers))
	for i := range numbers {
		answers = append(answers, readToolAnswer(t, filepath.Join(dir, strconv.Itoa(i))))
	}
	return answers
}

func subissueEntries(t *testing.T, f fixture) []factory.SubissueData {
	t.Helper()
	var got []factory.SubissueData
	for _, e := range detail(t, f.store).Entries {
		if e.Kind != factory.KindSubissue {
			continue
		}
		var data factory.SubissueData
		if err := json.Unmarshal(e.Data, &data); err != nil {
			t.Fatalf("entry data %s: %v", e.Data, err)
		}
		got = append(got, data)
	}
	return got
}

func TestStartSubissue_AnswersATodoSubIssueEscapedInOneTagWithTheSpawnWithSubissueWaitMergeInstruction(t *testing.T) {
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
	for _, step := range []string{"spawn", "subissue 8", "wait", "merge_subissue", "number 8", "branch"} {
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
	want := []factory.SubissueData{{Action: "started", Number: 8, Title: "Add the label", At: at}}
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

	// Given a work item without a ticket
	f := startFixture(t, newSubIssuesGitHub("Add the label"))
	db, err := sql.Open("sqlite", rawDSN(f.dbPath))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), `UPDATE work_items SET ticket_id = NULL`); err != nil {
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
	if r := detail(t, f.store).Run; r == nil || r.Status != factory.RunDone {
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

func TestStartSubissue_RefusesATaskBlockedByATodoSubIssueNamingIt(t *testing.T) {
	t.Parallel()

	// Given #9 blocked by #8 and #10, which are both todo
	gh := newSubIssuesGitHub("Add the label", "Style the button", "Test the button")
	gh.block(9, 1008, 1010)
	f := startFixture(t, gh)

	// When the agent starts #9
	answer := startSubissueRun(t, f, 9)[0]

	// Then it is refused, naming both blockers, and nothing is recorded
	want := "#9 is blocked by #8, #10: start it once each is merged or skipped."
	if !answer.IsError || answer.Content[0].Text != want {
		t.Errorf("answer = %+v, want the refusal %q", answer, want)
	}
	if got := subissueEntries(t, f); len(got) != 0 {
		t.Errorf("subissue entries = %+v, want none", got)
	}
}

func TestStartSubissue_RefusesATaskWhoseBlockerIsClosedInTheListButOpenInItsBlockers(t *testing.T) {
	t.Parallel()

	// Given #9 blocked by #8, which the sub-issues list shows closed and its blockers, read later, open again
	gh := newSubIssuesGitHub("Add the label", "Style the button")
	gh.subs[0]["state"] = "closed"
	gh.blockerStates = map[string]string{"1008": "open"}
	gh.block(9, 1008)
	f := startFixture(t, gh)

	// When the agent starts #9
	answer := startSubissueRun(t, f, 9)[0]

	// Then it is refused, naming #8
	want := "#9 is blocked by #8: start it once each is merged or skipped."
	if !answer.IsError || answer.Content[0].Text != want {
		t.Errorf("answer = %+v, want the refusal %q", answer, want)
	}
}

func TestStartSubissue_StartsATaskWhoseBlockersAreAllMergedOrSkipped(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		given func(gh *subIssuesGitHub)
		// commit is a script line that commits to the work item's branch before the start.
		commit string
	}{
		{"labelled done", func(gh *subIssuesGitHub) { labelled(gh.subs[0], "factory:subissue-done") }, ""},
		{"merged by a Subtask trailer", func(*subIssuesGitHub) {}, subtaskCommit(8)},
		{"skipped", func(gh *subIssuesGitHub) { gh.subs[0]["state"] = "closed" }, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given #9 blocked by #8, which is merged or skipped as the case says
			gh := newSubIssuesGitHub("Add the label", "Style the button")
			tt.given(gh)
			gh.block(9, 1008)
			f := startFixture(t, gh)

			// When the agent starts #9
			planFinishRun(t, f, tt.commit+"\ntool start_subissue '{\"number\":9}' /dev/null\n"+subtaskCommit(9))

			// Then #9 is started
			got := subissueEntries(t, f)
			if len(got) != 1 || got[0].Action != factory.SubissueStarted || got[0].Number != 9 {
				t.Errorf("subissue entries = %+v, want one started entry for #9", got)
			}
		})
	}
}

func TestStartSubissue_RefusesATaskBlockedByAnOpenIssueInAnotherRepoNamingItsKey(t *testing.T) {
	t.Parallel()

	// Given #8 blocked by acme/other#5, which is open and not a sub-issue of #7
	gh := newSubIssuesGitHub("Add the label")
	gh.others["5005"] = map[string]any{
		"number": 5, "id": 5005, "title": "Elsewhere", "state": "open",
		"repository_url": "https://api.github.com/repos/acme/other",
	}
	gh.block(8, 5005)
	f := startFixture(t, gh)

	// When the agent starts #8
	answer := startSubissueRun(t, f, 8)[0]

	// Then it is refused, naming acme/other#5 by its key, and nothing is recorded
	want := "#8 is blocked by acme/other#5: start it once each is merged or skipped."
	if !answer.IsError || answer.Content[0].Text != want {
		t.Errorf("answer = %+v, want the refusal %q", answer, want)
	}
	if got := subissueEntries(t, f); len(got) != 0 {
		t.Errorf("subissue entries = %+v, want none", got)
	}
}

func TestStartSubissue_StartsATaskWhenGitHubCannotListItsBlockers(t *testing.T) {
	t.Parallel()

	// Given #8 and a GitHub answering 500 to every blocked_by read
	gh := newSubIssuesGitHub("Add the label")
	gh.failBlockers = true
	f := startFixture(t, gh)

	// When the agent starts #8, merges it and finishes
	out := filepath.Join(t.TempDir(), "start")
	planFinishRun(t, f, "tool start_subissue '{\"number\":8}' '"+out+"'\n"+subtaskCommit(8))

	// Then #8 is started and the answer says its blockers could not be checked
	answer := readToolAnswer(t, out)
	text := answer.Content[0].Text
	if answer.IsError || !strings.HasPrefix(text, "<subissue>\n#8 Add the label") ||
		!strings.Contains(text, "could not check the blockers of #8") {
		t.Errorf("answer = %+v, want #8's text and a note that its blockers could not be checked", answer)
	}
	if got := subissueEntries(t, f); len(got) != 1 || got[0].Number != 8 {
		t.Errorf("subissue entries = %+v, want one started entry for #8", got)
	}
}

func TestStartSubissue_StartsATaskWhenTheTrackerCannotReadBlockers(t *testing.T) {
	t.Parallel()

	// Given G-1's ticket acme/widgets#7 with todo sub-task #8 in a tracker that keeps no blockers
	f := newFixture(t, "")
	f.engine.Definition.Current().Factories[0].Stations[0].Tools = []factory.Tool{{Name: "start_subissue"}}
	tracker := &trackertest.Memory{}
	if err := tracker.Put(factory.Ticket{Key: "acme/widgets#7", Title: "Label the button", State: factory.ToDo}, nil); err != nil {
		t.Fatal(err)
	}
	sub := factory.Ticket{Key: "acme/widgets#8", Title: "Add the label", State: factory.ToDo}
	if err := tracker.PutSubTask("acme/widgets#7", sub); err != nil {
		t.Fatal(err)
	}
	f.engine.Tickets = tracker

	// When the agent starts #8
	answer := startSubissueRun(t, f, 8)[0]

	// Then #8 is started and the answer says its blockers could not be checked
	text := answer.Content[0].Text
	if answer.IsError || !strings.HasPrefix(text, "<subissue>\n#8 Add the label") ||
		!strings.Contains(text, "could not check the blockers of #8") {
		t.Errorf("answer = %+v, want #8's text and a note that its blockers could not be checked", answer)
	}
}
