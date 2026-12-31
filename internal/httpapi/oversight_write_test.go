package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/engine/fakeclaude"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/ticket"
)

// fakeTickets answers every ticket read with tk, or with err, and sets no state.
type fakeTickets struct {
	tk  factory.Ticket
	err error
}

func (g fakeTickets) Read(context.Context, string) (factory.Ticket, error) { return g.tk, g.err }

func (fakeTickets) SetState(context.Context, string, ticket.StateChange) error {
	return ticket.ErrUnsupported
}

// failFirstClaudeRecording sets the engine's claude to one that fails its first call and finishes every later one, and returns
// the file each call writes its prompt to.
func failFirstClaudeRecording(t *testing.T, eng *engine.Engine) (promptFile string) {
	t.Helper()
	stream, err := filepath.Abs(filepath.Join("..", "engine", "testdata", "success.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	calls, promptFile := filepath.Join(dir, "calls"), filepath.Join(dir, "prompt")
	script := "#!/bin/sh\n" + fakeclaude.Header(t) + "echo call >> '" + calls + "'\n" +
		"printf '%s' \"$prompt\" > '" + promptFile + "'\n" +
		"if [ \"$(wc -l < '" + calls + "')\" -eq 1 ]; then echo 'first call fails' >&2; exit 1; fi\n" +
		"finish_ok\ncat '" + stream + "'\n"
	workOf(t, eng).ClaudeCommand = filepath.Join(t.TempDir(), "claude")
	fakeclaude.WriteExecutable(t, workOf(t, eng).ClaudeCommand, script)
	return promptFile
}

// newFailedRunServer serves gizmo's G-1, whose first run has failed, through an engine whose claude records its prompt.
func newFailedRunServer(t *testing.T) (c oauthClient, eng *engine.Engine, promptFile string) {
	t.Helper()
	workItems := testWorkItems
	workItems.Definition = definition.Fixed(factory.Definition{Factories: []factory.Factory{
		{Key: "gizmo", Name: "Gizmo", Letter: "G"},
	}})
	f := newServerWith(t, workItems)
	eng, _ = newStreamEngine(t, f)
	promptFile = failFirstClaudeRecording(t, eng)
	if err := eng.RunOnce(t.Context()); err != nil {
		t.Fatalf("first RunOnce: %v", err)
	}
	return oauthClient{t: t, f: f, session: sessionCookie(t, f.server)}, eng, promptFile
}

func historyOfG1(t *testing.T, f fixture) []factory.HistoryEntry {
	t.Helper()
	history, err := f.store.WorkItemHistory(t.Context(), "G", 1)
	if err != nil {
		t.Fatalf("history of G-1: %v", err)
	}
	return history
}

func latestRunStatus(t *testing.T, f fixture) factory.Status {
	t.Helper()
	runs, err := f.store.Runs(t.Context(), "G", 1)
	if err != nil || len(runs) == 0 {
		t.Fatalf("runs of G-1 = %v, %v", runs, err)
	}
	return runs[len(runs)-1].Status
}

func TestRetryTool_RecordsOneHistoryEntryWithTheConnectionsNameAndReason(t *testing.T) {
	t.Parallel()

	// Given G-1 whose run failed, and a connection named "My laptop" given retry
	c, _, _ := newFailedRunServer(t)
	token := c.connectWith([]string{"retry"})

	// When it retries G-1 with the reason "PR #307 is merged"
	result := c.callWith(token, "retry", `{"ref":"G-1","reason":"PR #307 is merged"}`)

	// Then a run is queued, and G-1's history holds one entry naming the connection, retried and the reason
	if result.IsError {
		t.Fatalf("retry = error %q", result.Content[0].Text)
	}
	if status := latestRunStatus(t, c.f); status != factory.RunQueued {
		t.Errorf("latest run is %s, want queued", status)
	}
	history := historyOfG1(t, c.f)
	want := []factory.HistoryEntry{{At: start, Connection: "My laptop", Action: "retried", Reason: "PR #307 is merged"}}
	if diff := cmp.Diff(want, history, cmpopts.IgnoreFields(factory.HistoryEntry{}, "Detail")); diff != "" {
		t.Fatalf("history (-want +got):\n%s", diff)
	}
	if text, wantText := history[0].Text(), "via My laptop: retried — PR #307 is merged"; text != wantText {
		t.Errorf("Text = %q, want %q", text, wantText)
	}
}

func TestRetryTool_GivesTheNoteToTheNextRunsAgent(t *testing.T) {
	t.Parallel()

	// Given G-1 whose run failed, and a connection given retry
	c, eng, promptFile := newFailedRunServer(t)
	token := c.connectWith([]string{"retry"})

	// When it retries G-1 with a note and the engine starts the new run
	result := c.callWith(token, "retry",
		`{"ref":"G-1","note":"Rebase onto main first.","reason":"PR #307 is merged"}`)
	if result.IsError {
		t.Fatalf("retry = error %q", result.Content[0].Text)
	}
	if err := eng.RunOnce(t.Context()); err != nil {
		t.Fatalf("second RunOnce: %v", err)
	}

	// Then the new run's prompt holds the note
	prompt, err := os.ReadFile(promptFile)
	if err != nil {
		t.Fatal(err)
	}
	if want := "A person's note on this retry: Rebase onto main first."; !strings.Contains(string(prompt), want) {
		t.Errorf("prompt %q does not hold %q", prompt, want)
	}
}

func TestRetryTool_RefusesAWorkItemThatHasNotFailedAndRecordsNothing(t *testing.T) {
	t.Parallel()

	// Given G-1 with a running run, and a connection given retry
	c := newOAuthServer(t)
	startActivityRun(t, c.f, "G", start)
	token := c.connectWith([]string{"retry"})

	// When it retries G-1
	result := c.callWith(token, "retry", `{"ref":"G-1","reason":"It looks stuck"}`)

	// Then the call answers a tool error saying the run is running, and G-1 has no history
	if !result.IsError || !strings.Contains(result.Content[0].Text, "running") {
		t.Errorf("retry = %+v, want a tool error naming the running run", result)
	}
	if history := historyOfG1(t, c.f); len(history) != 0 {
		t.Errorf("history = %+v, want none", history)
	}
}

func TestWriteTools_RefuseACallWithoutAReasonAndRecordNothing(t *testing.T) {
	t.Parallel()
	for name, args := range map[string]string{
		"retry without reason":           `{"ref":"G-1"}`,
		"retry with a blank reason":      `{"ref":"G-1","reason":"  "}`,
		"refresh_issue without a reason": `{"ref":"G-1"}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Given G-1 whose run failed, its issue edited on GitHub, and a connection given retry and refresh_issue
			c := newOAuthServer(t)
			failActivityRun(t, c.f, "G", start)
			c.f.engine.Tickets = fakeTickets{tk: factory.Ticket{Title: "Label the save button", Text: "Use Save."}}
			token := c.connectWith([]string{"retry", "refresh_issue"})
			tool, _, _ := strings.Cut(name, " ")

			// When it calls the tool without a reason
			result := c.callWith(token, tool, args)

			// Then the call answers a tool error asking for a reason, nothing changed, and G-1 has no history
			if !result.IsError || !strings.Contains(result.Content[0].Text, "reason") {
				t.Errorf("%s = %+v, want a tool error asking for a reason", tool, result)
			}
			if status := latestRunStatus(t, c.f); status != factory.RunFailed {
				t.Errorf("latest run is %s, want still failed", status)
			}
			w, err := c.f.store.WorkItem(t.Context(), "G", 1)
			if err != nil || w.Title != "Label the button" {
				t.Errorf("G-1 = %+v, %v; want its title unchanged", w, err)
			}
			if history := historyOfG1(t, c.f); len(history) != 0 {
				t.Errorf("history = %+v, want none", history)
			}
		})
	}
}

func TestRefreshIssueTool_StoresTheEditedIssueTextAndRecordsIt(t *testing.T) {
	t.Parallel()

	// Given G-1 whose issue was edited on GitHub, and a connection named "My laptop" given refresh_issue
	c := newOAuthServer(t)
	c.f.engine.Tickets = fakeTickets{tk: factory.Ticket{Title: "Label the save button", Text: "Use Save."}}
	token := c.connectWith([]string{"refresh_issue"})

	// When it refreshes G-1's issue
	result := c.callWith(token, "refresh_issue", `{"ref":"G-1","reason":"The issue was edited"}`)

	// Then it answers that the text changed, G-1 holds the new title and body, and its history records the refresh
	var answer struct {
		Changed bool `json:"changed"`
	}
	answerOf(t, "refresh_issue", result, &answer)
	if !answer.Changed {
		t.Errorf("changed = false, want true")
	}
	w, err := c.f.store.WorkItem(t.Context(), "G", 1)
	if err != nil {
		t.Fatal(err)
	}
	if got := (factory.IssueText{Title: w.Title, Body: w.Body}); got != (factory.IssueText{
		Title: "Label the save button", Body: "Use Save.",
	}) {
		t.Errorf("G-1's issue text = %+v, want the edited one", got)
	}
	var texts []string
	for _, h := range historyOfG1(t, c.f) {
		texts = append(texts, h.Text())
	}
	if diff := cmp.Diff([]string{"via My laptop: refreshed issue — The issue was edited"}, texts); diff != "" {
		t.Errorf("history (-want +got):\n%s", diff)
	}
}

func TestRefreshIssueTool_AnswersAToolErrorWhenGitHubFailsAndRecordsNothing(t *testing.T) {
	t.Parallel()

	// Given G-1 and a GitHub that fails, and a connection given refresh_issue
	c := newOAuthServer(t)
	c.f.engine.Tickets = fakeTickets{err: errors.New("GitHub answered 502")}
	token := c.connectWith([]string{"refresh_issue"})

	// When it refreshes G-1's issue
	result := c.callWith(token, "refresh_issue", `{"ref":"G-1","reason":"The issue was edited"}`)

	// Then the call answers a tool error with GitHub's failure, and G-1 has no history
	if !result.IsError || !strings.Contains(result.Content[0].Text, "502") {
		t.Errorf("refresh_issue = %+v, want a tool error with GitHub's failure", result)
	}
	if history := historyOfG1(t, c.f); len(history) != 0 {
		t.Errorf("history = %+v, want none", history)
	}
}

func TestReadTools_RecordNoHistory(t *testing.T) {
	t.Parallel()

	// Given G-1 and a connection given get_work_item
	c := newOAuthServer(t)
	token := c.connectWith([]string{"get_work_item"})

	// When it reads G-1
	result := c.callWith(token, "get_work_item", `{"ref":"G-1"}`)

	// Then the read answers, and G-1 has no history
	if result.IsError {
		t.Fatalf("get_work_item = error %q", result.Content[0].Text)
	}
	if history := historyOfG1(t, c.f); len(history) != 0 {
		t.Errorf("history = %+v, want none", history)
	}
}

func TestGetWorkItemTool_AnswersTheWorkItemsHistory(t *testing.T) {
	t.Parallel()

	// Given G-1 retried by the connection "My laptop", which is also given get_work_item
	c, _, _ := newFailedRunServer(t)
	token := c.connectWith([]string{"retry", "get_work_item"})
	result := c.callWith(token, "retry", `{"ref":"G-1","note":"Rebase.","reason":"PR #307 is merged"}`)
	if result.IsError {
		t.Fatalf("retry = error %q", result.Content[0].Text)
	}

	// When it reads G-1
	var answer struct {
		History []struct {
			At         string          `json:"at"`
			Connection string          `json:"connection"`
			Action     string          `json:"action"`
			Reason     string          `json:"reason"`
			Detail     json.RawMessage `json:"detail"`
			Text       string          `json:"text"`
		} `json:"history"`
	}
	answerOf(t, "get_work_item", c.callWith(token, "get_work_item", `{"ref":"G-1"}`), &answer)

	// Then its history holds the retry with its note
	if len(answer.History) != 1 {
		t.Fatalf("history = %+v, want one entry", answer.History)
	}
	h := answer.History[0]
	if h.Text != "via My laptop: retried — PR #307 is merged" || string(h.Detail) != `{"note":"Rebase."}` {
		t.Errorf("history entry = %+v, want the retry with its note", h)
	}
}

func (fakeTickets) Newest(context.Context, string) (string, error) { return "", nil }

func (fakeTickets) CreateSubTask(context.Context, string, ticket.NewSubTask) (factory.Ticket, error) {
	return factory.Ticket{}, ticket.ErrUnsupported
}

func (fakeTickets) SubTasks(context.Context, string) ([]factory.Ticket, error) { return nil, nil }
func (fakeTickets) Blockers(context.Context, string) ([]factory.Ticket, error) { return nil, nil }

func (fakeTickets) LinkSubTask(context.Context, string, string, []string) error { return nil }

func (fakeTickets) AddLabel(context.Context, string, string) error { return ticket.ErrUnsupported }

func (fakeTickets) List(context.Context, string, ticket.ListQuery) ([]factory.Ticket, error) {
	return nil, ticket.ErrUnsupported
}

func (fakeTickets) Comment(context.Context, string, string) error { return nil }
