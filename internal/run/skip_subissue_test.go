package run_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/ticket"
	"github.com/schematicx/schematicx/internal/ticket/trackertest"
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

	// Given a work item without a ticket
	gh := newSubIssuesGitHub("Add the label")
	f := skipFixture(t, gh)
	db, err := sql.Open("sqlite", f.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), `UPDATE work_items SET ticket_id = NULL`); err != nil {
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

// refusingTracker is the memory tracker, except that it refuses the next refuseComments comments and refuseStates
// state changes.
type refusingTracker struct {
	*trackertest.Memory
	mu                           sync.Mutex
	refuseComments, refuseStates int
}

func (tr *refusingTracker) Comment(ctx context.Context, key, markdown string) error {
	tr.mu.Lock()
	refuse := tr.refuseComments > 0
	tr.refuseComments--
	tr.mu.Unlock()
	if refuse {
		return errors.New("comment refused")
	}
	return tr.Memory.Comment(ctx, key, markdown)
}

func (tr *refusingTracker) SetState(ctx context.Context, key string, change ticket.StateChange) error {
	tr.mu.Lock()
	refuse := tr.refuseStates > 0
	tr.refuseStates--
	tr.mu.Unlock()
	if refuse {
		return errors.New("state refused")
	}
	return tr.Memory.SetState(ctx, key, change)
}

// memorySkipFixture is skipFixture with its tickets in tr: acme/widgets#7 with the open sub-task #8.
func memorySkipFixture(t *testing.T, tr *refusingTracker) fixture {
	t.Helper()
	f := skipFixture(t, newSubIssuesGitHub())
	tr.Memory = &trackertest.Memory{}
	if err := tr.Put(ticket.Ticket{Key: "acme/widgets#7", Title: "Label the button", State: ticket.ToDo}, nil); err != nil {
		t.Fatal(err)
	}
	if err := tr.PutSubTask("acme/widgets#7",
		ticket.Ticket{Key: "acme/widgets#8", Title: "Add the label", State: ticket.ToDo}); err != nil {
		t.Fatal(err)
	}
	f.runner.Tickets = tr
	return f
}

func TestSkipSubissue_ARetryAfterClosingFailedDoesNotCommentAgain(t *testing.T) {
	// Given acme/widgets#7 with open sub-task #8 in a tracker that refuses the first state change
	tracker := &refusingTracker{refuseStates: 1}
	f := memorySkipFixture(t, tracker)
	dir := t.TempDir()

	// When the agent skips #8, which fails at closing it, then skips it again
	skipSubissueRun(t, f,
		skipCall(dir, "first", "skip_subissue", skipArgs(8, "not needed")),
		skipCall(dir, "second", "skip_subissue", skipArgs(8, "not needed")))

	// Then the second skip is accepted, and #8 got exactly one comment and is done
	if first := readToolAnswer(t, filepath.Join(dir, "first")); !first.IsError {
		t.Fatalf("first skip_subissue = %+v, want it refused at closing", first)
	}
	if second := readToolAnswer(t, filepath.Join(dir, "second")); second.IsError {
		t.Errorf("second skip_subissue = %+v, want it accepted", second)
	}
	want := []string{"Skipped: not needed\n\n<!-- schematicx kind=skip ref=G-1 -->"}
	if diff := cmp.Diff(want, tracker.Comments("acme/widgets#8")); diff != "" {
		t.Errorf("comments on #8 (-want +got):\n%s", diff)
	}
	if got, err := tracker.Read(t.Context(), "acme/widgets#8"); err != nil || got.State != ticket.Done {
		t.Errorf("Read #8 = %+v, %v; want it done", got, err)
	}
}

func TestSkipSubissue_ACommentTheTrackerRefusedIsPostedByTheNextSkip(t *testing.T) {
	// Given acme/widgets#7 with open sub-task #8 in a tracker that refuses the first comment
	tracker := &refusingTracker{refuseComments: 1}
	f := memorySkipFixture(t, tracker)
	dir := t.TempDir()

	// When the agent skips #8, whose comment is refused, then skips it again
	skipSubissueRun(t, f,
		skipCall(dir, "first", "skip_subissue", skipArgs(8, "not needed")),
		skipCall(dir, "second", "skip_subissue", skipArgs(8, "not needed")))

	// Then the first skip is refused, the second accepted, and #8 got the comment once
	if first := readToolAnswer(t, filepath.Join(dir, "first")); !first.IsError ||
		!strings.Contains(first.Content[0].Text, "Could not comment on #8") {
		t.Fatalf("first skip_subissue = %+v, want it refused at commenting", first)
	}
	if second := readToolAnswer(t, filepath.Join(dir, "second")); second.IsError {
		t.Errorf("second skip_subissue = %+v, want it accepted", second)
	}
	want := []string{"Skipped: not needed\n\n<!-- schematicx kind=skip ref=G-1 -->"}
	if diff := cmp.Diff(want, tracker.Comments("acme/widgets#8")); diff != "" {
		t.Errorf("comments on #8 (-want +got):\n%s", diff)
	}
}

func TestSkipSubissue_ASkipAfterAPersonReopenedTheSubIssuePostsItsNewReason(t *testing.T) {
	// Given acme/widgets#7 with open sub-task #8, which the agent of a failed run skipped with reason A and a person
	// then reopened
	tracker := &refusingTracker{}
	f := memorySkipFixture(t, tracker)
	dir := t.TempDir()
	skipSubissueRun(t, f, skipCall(dir, "first", "skip_subissue", skipArgs(8, "covered by #9")), "exit 1")
	if err := tracker.SetState(t.Context(), "acme/widgets#8", ticket.StateChange{State: ticket.ToDo}); err != nil {
		t.Fatal(err)
	}

	// When G-1 is retried and its agent skips #8 again with reason B
	if err := f.runner.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	skipSubissueRun(t, f, skipCall(dir, "second", "skip_subissue", skipArgs(8, "no longer wanted")))

	// Then both skips are accepted, and #8 has both reasons as comments
	for _, name := range []string{"first", "second"} {
		if answer := readToolAnswer(t, filepath.Join(dir, name)); answer.IsError {
			t.Errorf("%s skip_subissue = %+v, want it accepted", name, answer)
		}
	}
	want := []string{
		"Skipped: covered by #9\n\n<!-- schematicx kind=skip ref=G-1 -->",
		"Skipped: no longer wanted\n\n<!-- schematicx kind=skip ref=G-1 -->",
	}
	if diff := cmp.Diff(want, tracker.Comments("acme/widgets#8")); diff != "" {
		t.Errorf("comments on #8 (-want +got):\n%s", diff)
	}
}

func TestSkipSubissue_ASkipAfterAPersonReopenedTheSubIssuePostsTheSameReasonAgain(t *testing.T) {
	// Given acme/widgets#7 with open sub-task #8, which the agent of a failed run skipped and a person then reopened
	tracker := &refusingTracker{}
	f := memorySkipFixture(t, tracker)
	dir := t.TempDir()
	skipSubissueRun(t, f, skipCall(dir, "first", "skip_subissue", skipArgs(8, "covered by #9")), "exit 1")
	if err := tracker.SetState(t.Context(), "acme/widgets#8", ticket.StateChange{State: ticket.ToDo}); err != nil {
		t.Fatal(err)
	}

	// When G-1 is retried and its agent skips #8 again with the same reason
	if err := f.runner.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	skipSubissueRun(t, f, skipCall(dir, "second", "skip_subissue", skipArgs(8, "covered by #9")))

	// Then #8 has the reason once for each skip
	want := []string{
		"Skipped: covered by #9\n\n<!-- schematicx kind=skip ref=G-1 -->",
		"Skipped: covered by #9\n\n<!-- schematicx kind=skip ref=G-1 -->",
	}
	if diff := cmp.Diff(want, tracker.Comments("acme/widgets#8")); diff != "" {
		t.Errorf("comments on #8 (-want +got):\n%s", diff)
	}
}

// lookupGatedStore is the run store, except that it counts the lookups of posted ticket comments, closing second once
// the second has read the store.
type lookupGatedStore struct {
	run.Store
	mu      sync.Mutex
	lookups int
	second  chan struct{}
}

func (s *lookupGatedStore) TicketCommentPosted(ctx context.Context, runID int64, key, kind, markdown string) (
	bool, error,
) {
	posted, err := s.Store.TicketCommentPosted(ctx, runID, key, kind, markdown)
	s.mu.Lock()
	s.lookups++
	if s.lookups == 2 {
		close(s.second)
	}
	s.mu.Unlock()
	return posted, err
}

// overlapTracker is the memory tracker, except that a comment waits for overlap to close, or for a second at most when
// nothing overlaps it.
type overlapTracker struct {
	*trackertest.Memory
	overlap chan struct{}
}

func (tr *overlapTracker) Comment(ctx context.Context, key, markdown string) error {
	select {
	case <-tr.overlap:
	case <-time.After(time.Second):
	case <-ctx.Done():
		return ctx.Err()
	}
	return tr.Memory.Comment(ctx, key, markdown)
}

func TestSkipSubissue_TwoOverlappingSkipsWithTheSameReasonCommentOnce(t *testing.T) {
	// Given acme/widgets#7 with open sub-task #8, in a tracker whose comment waits for a second skip to look up the
	// comments posted
	f := skipFixture(t, newSubIssuesGitHub())
	gate := &lookupGatedStore{Store: f.runner.Store, second: make(chan struct{})}
	f.runner.Store = gate
	tracker := &overlapTracker{Memory: &trackertest.Memory{}, overlap: gate.second}
	if err := tracker.Put(ticket.Ticket{Key: "acme/widgets#7", Title: "Label the button", State: ticket.ToDo},
		nil); err != nil {
		t.Fatal(err)
	}
	if err := tracker.PutSubTask("acme/widgets#7",
		ticket.Ticket{Key: "acme/widgets#8", Title: "Add the label", State: ticket.ToDo}); err != nil {
		t.Fatal(err)
	}
	f.runner.Tickets = tracker
	dir := t.TempDir()

	// When the agent skips #8 twice at once with the same reason
	skipSubissueRun(t, f,
		skipCall(dir, "first", "skip_subissue", skipArgs(8, "not needed"))+" &",
		skipCall(dir, "second", "skip_subissue", skipArgs(8, "not needed"))+" &",
		"wait")

	// Then #8 got the comment once
	want := []string{"Skipped: not needed\n\n<!-- schematicx kind=skip ref=G-1 -->"}
	if diff := cmp.Diff(want, tracker.Comments("acme/widgets#8")); diff != "" {
		t.Errorf("comments on #8 (-want +got):\n%s", diff)
	}
}
