package run_test

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/run"
)

// skipFixture is a fixture whose station builds through sub-issues and may skip them.
func skipFixture(t *testing.T, gh *subIssuesGitHub) fixture {
	t.Helper()
	f := buildFixture(t, gh, "")
	f.runner.Definition.Current().Factories[0].Stations[0].Tools = []definition.Tool{
		{Name: "Edit"}, {Name: "Bash"}, {Name: "list_subissues"}, {Name: "start_subissue"}, {Name: "skip_subissue"},
	}
	return f
}

// skipCall is a script line calling tool with args, writing its answer to dir/name.
func skipCall(dir, name, tool, args string) string {
	return "tool " + tool + " '" + args + "' '" + filepath.Join(dir, name) + "'"
}

func skipArgs(n int, reason string) string {
	raw, _ := json.Marshal(map[string]any{"number": n, "reason": reason})
	return string(raw)
}

// skipSubissueRun runs G-1 with a claude that runs lines, each from skipCall.
func skipSubissueRun(t *testing.T, f fixture, lines ...string) {
	t.Helper()
	fakeClaude(t, f.runner, strings.Join(lines, "\n"))
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
}

func TestSkipSubissue_CommentsWithTheMarkerThenClosesAsNotPlanned(t *testing.T) {
	t.Parallel()

	// Given issue #7 with open sub-issues #8 and #9
	gh := newSubIssuesGitHub("Add the label", "Style the button")
	f := skipFixture(t, gh)
	dir := t.TempDir()

	// When the agent skips #8 as covered by #9, then lists the sub-issues and starts #8
	skipSubissueRun(t, f,
		skipCall(dir, "skip", "skip_subissue", skipArgs(8, "covered by #9")),
		skipCall(dir, "list", "list_subissues", "{}"),
		skipCall(dir, "start", "start_subissue", `{"number":8}`))

	// Then GitHub gets the marked comment on #8, then a PATCH closing it as not planned
	if answer := readToolAnswer(t, filepath.Join(dir, "skip")); answer.IsError {
		t.Fatalf("skip_subissue = %+v, want it accepted", answer)
	}
	writes := gh.writes()
	if len(writes) != 2 || writes[0].Method != http.MethodPost || writes[0].Path != "/repos/acme/widgets/issues/8/comments" ||
		writes[1].Method != http.MethodPatch || writes[1].Path != "/repos/acme/widgets/issues/8" {
		t.Fatalf("writes = %+v, want a POST to #8's comments then a PATCH of #8", writes)
	}
	var comment map[string]string
	if err := json.Unmarshal([]byte(writes[0].Body), &comment); err != nil {
		t.Fatal(err)
	}
	if want := "Skipped: covered by #9\n\n<!-- schematicx kind=skip ref=G-1 -->"; comment["body"] != want {
		t.Errorf("comment = %q, want %q", comment["body"], want)
	}
	var patch map[string]string
	if err := json.Unmarshal([]byte(writes[1].Body), &patch); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(map[string]string{"state": "closed", "state_reason": "not_planned"}, patch); diff != "" {
		t.Errorf("patch (-want +got):\n%s", diff)
	}
	// And list_subissues shows #8 skipped, and start_subissue refuses it
	list := readToolAnswer(t, filepath.Join(dir, "list"))
	if !strings.Contains(list.Content[0].Text, "#8 [skipped] Add the label") {
		t.Errorf("list_subissues = %q, want #8 [skipped]", list.Content[0].Text)
	}
	if start := readToolAnswer(t, filepath.Join(dir, "start")); !start.IsError {
		t.Errorf("start_subissue = %+v, want a refusal", start)
	}
}

func TestSkipSubissue_StoresASkippedSubissueEntry(t *testing.T) {
	t.Parallel()

	// Given issue #7 with open sub-issue #8
	f := skipFixture(t, newSubIssuesGitHub("Add the label"))
	dir := t.TempDir()

	// When the agent skips #8
	skipSubissueRun(t, f, skipCall(dir, "skip", "skip_subissue", skipArgs(8, "not needed")))

	// Then the run holds one skipped subissue entry for #8
	at := now.UTC().Format("2006-01-02T15:04:05Z07:00")
	want := []run.SubissueData{{Action: "skipped", Number: 8, Title: "Add the label", At: at}}
	if diff := cmp.Diff(want, subissueEntries(t, f)); diff != "" {
		t.Errorf("subissue entries (-want +got):\n%s", diff)
	}
}

func TestSkipSubissue_RefusesAnEmptyReasonOrANumberNotASubIssueWithoutWritingToGitHub(t *testing.T) {
	t.Parallel()

	for name, args := range map[string]string{
		"empty reason":     skipArgs(8, "  "),
		"missing reason":   `{"number":8}`,
		"not a sub-issue":  skipArgs(42, "not needed"),
		"no number at all": `{"reason":"not needed"}`,
	} {
		t.Run(name, func(t *testing.T) {
			// Given issue #7 with open sub-issue #8
			gh := newSubIssuesGitHub("Add the label")
			f := skipFixture(t, gh)
			dir := t.TempDir()

			// When the agent calls skip_subissue with the arguments
			skipSubissueRun(t, f, skipCall(dir, "skip", "skip_subissue", args))

			// Then it is refused and GitHub gets no comment or PATCH
			if answer := readToolAnswer(t, filepath.Join(dir, "skip")); !answer.IsError {
				t.Errorf("skip_subissue = %+v, want a refusal", answer)
			}
			if writes := gh.writes(); len(writes) != 0 {
				t.Errorf("writes = %+v, want none", writes)
			}
		})
	}
}

func TestSkipSubissue_RefusesAMergedSubIssue(t *testing.T) {
	t.Parallel()

	// Given issue #7 with sub-issue #8 labelled factory:subissue-done
	gh := newSubIssuesGitHub("Add the label")
	labelled(gh.subs[0], "factory:subissue-done")
	f := skipFixture(t, gh)
	dir := t.TempDir()

	// When the agent skips #8
	skipSubissueRun(t, f, skipCall(dir, "skip", "skip_subissue", skipArgs(8, "not needed")))

	// Then it is refused as merged and GitHub gets nothing
	if answer := readToolAnswer(t, filepath.Join(dir, "skip")); !answer.IsError ||
		!strings.Contains(answer.Content[0].Text, "merged") {
		t.Errorf("skip_subissue = %+v, want a refusal that #8 is merged", answer)
	}
	if writes := gh.writes(); len(writes) != 0 {
		t.Errorf("writes = %+v, want none", writes)
	}
}

func TestSkipSubissue_AnswersASecondSkipAsSkippedWithoutWritingAgain(t *testing.T) {
	t.Parallel()

	// Given issue #7 with open sub-issue #8
	gh := newSubIssuesGitHub("Add the label")
	f := skipFixture(t, gh)
	dir := t.TempDir()

	// When the agent skips #8 twice, as a retry would
	skipSubissueRun(t, f,
		skipCall(dir, "first", "skip_subissue", skipArgs(8, "not needed")),
		skipCall(dir, "second", "skip_subissue", skipArgs(8, "not needed")))

	// Then the second answer says it is skipped, not as an error, and GitHub got one comment and one PATCH
	second := readToolAnswer(t, filepath.Join(dir, "second"))
	if second.IsError || !strings.Contains(second.Content[0].Text, "#8 is already skipped") {
		t.Errorf("second skip_subissue = %+v, want that #8 is already skipped", second)
	}
	if writes := gh.writes(); len(writes) != 2 {
		t.Errorf("writes = %+v, want one comment and one PATCH", writes)
	}
}

func TestSkipSubissue_AnswersThatAWorkItemWithoutAnIssueHasNone(t *testing.T) {
	t.Parallel()

	// Given a work item whose issue number is 0
	gh := newSubIssuesGitHub("Add the label")
	f := skipFixture(t, gh)
	db, err := sql.Open("sqlite", f.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), `UPDATE work_items SET issue_number = 0`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	dir := t.TempDir()

	// When the agent skips #8
	skipSubissueRun(t, f, skipCall(dir, "skip", "skip_subissue", skipArgs(8, "not needed")))

	// Then it answers that the work item has no GitHub issue
	if answer := readToolAnswer(t, filepath.Join(dir, "skip")); !answer.IsError ||
		answer.Content[0].Text != "This work item has no GitHub issue." {
		t.Errorf("skip_subissue = %+v, want This work item has no GitHub issue.", answer)
	}
}
