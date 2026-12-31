package oversight_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/oversight"
	"github.com/schematicx/schematicx/internal/sqlite"
)

type stepsPage struct {
	Status string `json:"status"`
	Total  int    `json:"total"`
	Steps  []struct {
		ID   int64           `json:"id"`
		Kind string          `json:"kind"`
		Data json.RawMessage `json:"data"`
		Text string          `json:"text"`
		Cut  int             `json:"cut"`
		Read string          `json:"read"`
	} `json:"steps"`
	Before int64  `json:"before"`
	Older  string `json:"older"`
	Note   string `json:"note"`
}

type stepPart struct {
	ID      int64  `json:"id"`
	Length  int    `json:"length"`
	From    int    `json:"from"`
	Text    string `json:"text"`
	Next    int    `json:"next"`
	Version string `json:"version"`
}

func readRunTools(s oversight.Store) oversight.ToolSet {
	return oversight.New(s, gizmo, nil, &engine.Engine{}, time.Now).For("My laptop", []string{"read_run"})
}

func callReadRun(t *testing.T, s oversight.Store, args string) string {
	t.Helper()
	result, err := readRunTools(s).Call(t.Context(), "read_run", json.RawMessage(args))
	if err != nil || result.IsError {
		t.Fatalf("read_run %s = %+v, %v", args, result, err)
	}
	return result.Text
}

func decodeAnswer(t *testing.T, text string, into any) {
	t.Helper()
	if err := json.Unmarshal([]byte(text), into); err != nil {
		t.Fatalf("decode %s: %v", text, err)
	}
}

func addMessage(t *testing.T, s *sqlite.Store, runID int64, text string) {
	t.Helper()
	if _, err := s.AddRunEntry(t.Context(), runID, newEntry(t, factory.KindMessage, factory.MessageData{Text: text})); err != nil {
		t.Fatalf("add %q: %v", text, err)
	}
}

func messageText(t *testing.T, data json.RawMessage) string {
	t.Helper()
	var m factory.MessageData
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("decode message %s: %v", data, err)
	}
	return m.Text
}

func TestReadRun_PagesBackThroughEveryStepOnceWhileNewStepsAreAdded(t *testing.T) {
	// Given G-1 whose build 1 runs with 300 messages, every other one too long to show whole
	s, runs := startedRuns(t, 1)
	want := []string{"Building"}
	for i := 2; i <= 300; i++ {
		label := fmt.Sprintf("step %d", i)
		want = append(want, label)
		if i%2 == 0 {
			label += strings.Repeat(".", 3000)
		}
		addMessage(t, s, runs[0], label)
	}

	// When paging back with steps and before, adding a message between calls, until no older steps are left
	var seen []int64
	var got []string
	var pages int
	args := `{"ref":"G-1","station":"build","number":1,"steps":{}}`
	for {
		var page stepsPage
		decodeAnswer(t, callReadRun(t, s, args), &page)
		pages++
		var ids []int64
		var texts []string
		shown := 0
		for _, st := range page.Steps {
			ids = append(ids, st.ID)
			text := strings.TrimPrefix(st.Text, `{"text":"`)
			if st.Data != nil {
				text = messageText(t, st.Data)
			}
			label, _, _ := strings.Cut(text, ".")
			texts = append(texts, label)
			shown += len([]rune(string(st.Data))) + len([]rune(st.Text))
		}
		// Then each page is in the order the steps happened and within the character budget
		if !slices.IsSorted(ids) || shown > 20000 || len(page.Steps) > 20 || page.Note == "" {
			t.Fatalf("page %d: ids %v, %d characters, %d steps, note %q", pages, ids, shown, len(page.Steps), page.Note)
		}
		seen = append(ids, seen...)
		got = append(texts, got...)
		if page.Before == 0 {
			break
		}
		addMessage(t, s, runs[0], fmt.Sprintf("new %d", pages))
		args = fmt.Sprintf(`{"ref":"G-1","station":"build","number":1,"steps":{"before":%d}}`, page.Before)
	}

	// Then it got every step of the run before the first call exactly once, back to the first
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("steps (-want +got):\n%s", diff)
	}
	if !slices.IsSorted(seen) || len(slices.Compact(slices.Clone(seen))) != len(seen) {
		t.Errorf("ids %v are not each once in order", seen)
	}
}

func TestReadRun_AnswersAsBeforeWithoutStepsOrStep(t *testing.T) {
	at := statusAt.Add(time.Hour)
	for _, tc := range []struct {
		name string
		end  func(t *testing.T, s *sqlite.Store, runID int64)
		want string
	}{
		{
			name: "done",
			end: func(t *testing.T, s *sqlite.Store, runID int64) {
				last := newEntry(t, factory.KindDone, factory.EndData{At: at.Format(time.RFC3339), Text: "built"})
				if _, _, err := s.EndRunWithEntry(t.Context(), runID, last, factory.RunDone, "",
					factory.Finish{Summary: "Built it.", Short: "built", Outcome: "ready"}, at); err != nil {
					t.Fatalf("end run: %v", err)
				}
			},
			want: `{"ref":"G-1","station":"build","number":1,"status":"done","startedAt":"2026-12-24T09:00:00Z",` +
				`"endedAt":"2026-12-24T10:00:00Z","summary":"Built it.","outcome":"ready"}`,
		},
		{
			name: "failed",
			end:  func(t *testing.T, s *sqlite.Store, runID int64) { failRun(t, s, runID, at) },
			want: `{"ref":"G-1","station":"build","number":1,"status":"failed","startedAt":"2026-12-24T09:00:00Z",` +
				`"endedAt":"2026-12-24T10:00:00Z","failureReason":"tests failed"}`,
		},
		{
			name: "waiting",
			end:  askThePerson,
			want: `{"ref":"G-1","station":"build","number":1,"status":"waiting","startedAt":"2026-12-24T09:00:00Z",` +
				`"question":"Which label?"}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given G-1 whose build 1 ended so, after a few messages
			s, runs := startedRuns(t, 1)
			addMessage(t, s, runs[0], "Looking.")
			tc.end(t, s, runs[0])

			// When calling read_run without steps or step
			got := callReadRun(t, s, `{"ref":"G-1","station":"build","number":1}`)

			// Then it answers the run's fields only, as it always has
			if got != tc.want {
				t.Errorf("read_run =\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}

func TestReadRun_CutsALongStepInAPageAndReadsItToItsEndInParts(t *testing.T) {
	// Given G-1 whose build 1 wrote a message of 120000 characters
	s, runs := startedRuns(t, 1)
	long := strings.Repeat("0123456789", 12000)
	addMessage(t, s, runs[0], long)

	// When reading the steps
	var page stepsPage
	decodeAnswer(t, callReadRun(t, s, `{"ref":"G-1","station":"build","number":1,"steps":{}}`), &page)

	// Then the long step shows its first 2000 characters, how many were cut, and that step reads it in full
	st := page.Steps[len(page.Steps)-1]
	whole := `{"text":"` + long + `"}`
	if st.Data != nil || st.Text != whole[:2000] || st.Cut != len(whole)-2000 ||
		!strings.Contains(st.Read, fmt.Sprintf("step %d", st.ID)) {
		t.Fatalf("step = id %d, data %d, text %d, cut %d, read %q; want 2000 shown and %d cut", st.ID, len(st.Data),
			len(st.Text), st.Cut, st.Read, len(whole)-2000)
	}

	// When reading that step with step and each next from
	var read strings.Builder
	from, version := 0, ""
	for parts := 0; ; parts++ {
		var part stepPart
		args := fmt.Sprintf(`{"ref":"G-1","station":"build","number":1,"step":%d,"from":%d}`, st.ID, from)
		if version != "" {
			args = fmt.Sprintf(`{"ref":"G-1","station":"build","number":1,"step":%d,"from":%d,"version":%q}`, st.ID,
				from, version)
		}
		decodeAnswer(t, callReadRun(t, s, args), &part)
		version = part.Version
		if part.From != from || len([]rune(part.Text)) > 50000 || part.Length != len(whole) || parts > 3 {
			t.Fatalf("part from %d = from %d, %d characters of %d", from, part.From, len(part.Text), part.Length)
		}
		read.WriteString(part.Text)
		if part.Next == 0 {
			break
		}
		from = part.Next
	}

	// Then the parts together are the step's data in full
	if got := messageText(t, json.RawMessage(read.String())); got != long {
		t.Errorf("read %d characters, want the message of %d", len(got), len(long))
	}
}

func TestReadRun_RefusesStepInputsThatCannotBeAnswered(t *testing.T) {
	// Given G-1 whose first build run failed and whose second runs
	s, runs := startedRuns(t, 1)
	failRun(t, s, runs[0], statusAt)
	var firstRun stepsPage
	decodeAnswer(t, callReadRun(t, s, `{"ref":"G-1","station":"build","number":1,"steps":{}}`), &firstRun)
	if _, _, err := s.StartRun(t.Context(), "G", 1, statusAt,
		newEntry(t, factory.KindMessage, factory.MessageData{Text: "Again."})); err != nil {
		t.Fatalf("start second run: %v", err)
	}
	var latest stepsPage
	decodeAnswer(t, callReadRun(t, s, `{"ref":"G-1","station":"build","number":1,"steps":{}}`), &latest)
	if latest.Total != 1 {
		t.Fatalf("latest run has %d steps, want 1", latest.Total)
	}
	otherRun := firstRun.Steps[0].ID
	own := latest.Steps[0].ID
	for _, tc := range []struct{ name, inputs string }{
		{name: "a step of another run", inputs: fmt.Sprintf(`"step":%d`, otherRun)},
		{name: "a step id of no step", inputs: `"step":999999`},
		{name: "from without a step id", inputs: `"from":0`},
		{name: "a version without a step id", inputs: `"version":"abc"`},
		{name: "a step id of 0", inputs: `"step":0`},
		{name: "steps and step together", inputs: fmt.Sprintf(`"steps":{},"step":%d`, own)},
		{name: "a negative from", inputs: fmt.Sprintf(`"step":%d,"from":-1`, own)},
		{name: "a from past the step's end", inputs: fmt.Sprintf(`"step":%d,"from":100000`, own)},
		{name: "before a step of another run", inputs: fmt.Sprintf(`"steps":{"before":%d}`, otherRun)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// When calling read_run with those inputs
			result, err := readRunTools(s).Call(t.Context(), "read_run",
				json.RawMessage(`{"ref":"G-1","station":"build","number":1,`+tc.inputs+`}`))

			// Then it answers a tool error
			if err != nil || !result.IsError {
				t.Errorf("read_run = %+v, %v; want a tool error", result, err)
			}
		})
	}
}

func TestReadRun_ReadsTheStepsOfARunningRun(t *testing.T) {
	// Given G-1 whose build 1 runs and wrote two messages
	s, runs := startedRuns(t, 1)
	addMessage(t, s, runs[0], "Reading the code.")
	addMessage(t, s, runs[0], "Writing the test.")

	// When reading its steps
	var page stepsPage
	decodeAnswer(t, callReadRun(t, s, `{"ref":"G-1","station":"build","number":1,"steps":{}}`), &page)

	// Then it answers the running run's three messages in order
	var got []string
	for _, st := range page.Steps {
		got = append(got, messageText(t, st.Data))
	}
	want := []string{"Building.", "Reading the code.", "Writing the test."}
	if diff := cmp.Diff(want, got); diff != "" || page.Status != "running" || page.Total != 3 {
		t.Errorf("status %q, total %d, steps (-want +got):\n%s", page.Status, page.Total, diff)
	}
}

func TestReadRun_ReadsTheStepsOfASpawnedAgentsRun(t *testing.T) {
	// Given G-1 whose build spawned two reviews, the first of which wrote a message
	s, review, _ := buildWithTwoReviews(t)
	addMessage(t, s, review, "The API looks right.")

	// When reading review 1's steps
	var page stepsPage
	decodeAnswer(t, callReadRun(t, s, `{"ref":"G-1","station":"review","number":1,"steps":{}}`), &page)

	// Then the last step is the spawned review's message
	if len(page.Steps) == 0 || messageText(t, page.Steps[len(page.Steps)-1].Data) != "The API looks right." {
		t.Errorf("steps = %+v, want the review's message last", page.Steps)
	}
}

func TestReadRun_ReadsACommandsAnswerCutInTheStepsToItsEndWithStepAndFrom(t *testing.T) {
	// Given G-1 whose build 1 ran a command that answered 3000 lines
	s, runs := startedRuns(t, 1)
	var answer strings.Builder
	for i := range 3000 {
		fmt.Fprintf(&answer, "ok  internal/pkg%04d\n", i)
	}
	call := factory.ToolCall{
		Name: "Bash", Arg: "go test ./...", Detail: "ok  internal/pkg0000", State: factory.ToolOK,
		Input: `{"command":"go test ./..."}`, Output: answer.String(),
	}
	entry := newEntry(t, factory.KindTools, factory.ToolsData{Tools: []factory.ToolCall{call}})
	if _, err := s.AddRunEntry(t.Context(), runs[0], entry); err != nil {
		t.Fatal(err)
	}

	// When reading the steps, then the cut step from its start and from each next part on until its end
	var page stepsPage
	decodeAnswer(t, callReadRun(t, s, `{"ref":"G-1","station":"build","number":1,"steps":{}}`), &page)
	last := page.Steps[len(page.Steps)-1]
	var text strings.Builder
	args := fmt.Sprintf(`{"ref":"G-1","station":"build","number":1,"step":%d}`, last.ID)
	for parts := 0; ; parts++ {
		var part stepPart
		decodeAnswer(t, callReadRun(t, s, args), &part)
		text.WriteString(part.Text)
		if part.Next == 0 || parts > 10 {
			break
		}
		args = fmt.Sprintf(`{"ref":"G-1","station":"build","number":1,"step":%d,"from":%d}`, last.ID, part.Next)
	}

	// Then the page cuts the step, and its parts put together hold the call with its whole input and answer
	if last.Kind != factory.KindTools || last.Cut == 0 || last.Read == "" {
		t.Errorf("last step = %s cut %d read %q, want the tools step cut with how to read it", last.Kind, last.Cut,
			last.Read)
	}
	var read factory.ToolsData
	if err := json.Unmarshal([]byte(text.String()), &read); err != nil {
		t.Fatalf("decode the step's parts: %v", err)
	}
	if diff := cmp.Diff([]factory.ToolCall{call}, read.Tools); diff != "" {
		t.Errorf("tools read in full (-want +got):\n%s", diff)
	}
}

func TestReadRun_RefusesTheNextPartOfAStepThatChangedSinceThePartBefore(t *testing.T) {
	// Given G-1 whose build 1 started a command of 80000 characters, waiting for its answer, and the first part of
	// that step read
	s, runs := startedRuns(t, 1)
	command := strings.Repeat("echo 0123456789; ", 80000/17)
	started := newEntry(t, factory.KindTools, factory.ToolsData{Tools: []factory.ToolCall{{
		Name: "Bash", Arg: "echo", State: factory.ToolOK, ID: "t1", Input: command, Waiting: true,
	}}})
	if _, err := s.AddRunEntry(t.Context(), runs[0], started); err != nil {
		t.Fatal(err)
	}
	var page stepsPage
	decodeAnswer(t, callReadRun(t, s, `{"ref":"G-1","station":"build","number":1,"steps":{}}`), &page)
	id := page.Steps[len(page.Steps)-1].ID
	var first stepPart
	decodeAnswer(t, callReadRun(t, s, fmt.Sprintf(`{"ref":"G-1","station":"build","number":1,"step":%d}`, id)), &first)
	if first.Next == 0 || first.Version == "" {
		t.Fatalf("first part = next %d, version %q; want a next part and a version", first.Next, first.Version)
	}

	// When the command gets its answer, and then the next part is read with the first part's version
	answered := newEntry(t, factory.KindAnswer, factory.AnswerData{ID: "t1", State: factory.ToolOK, Output: "0123456789"})
	if _, err := s.AddRunEntry(t.Context(), runs[0], answered); err != nil {
		t.Fatal(err)
	}
	result, err := readRunTools(s).Call(t.Context(), "read_run", json.RawMessage(fmt.Sprintf(
		`{"ref":"G-1","station":"build","number":1,"step":%d,"from":%d,"version":%q}`, id, first.Next, first.Version)))

	// Then it answers a tool error that says to read the step again from its start
	if err != nil || !result.IsError || !strings.Contains(result.Text, "again") {
		t.Errorf("read_run = %+v, %v; want a tool error saying to read the step again", result, err)
	}
}

// addStartedCommand stores a command of runID that has no answer yet.
func addStartedCommand(t *testing.T, s *sqlite.Store, runID int64) {
	t.Helper()
	started := newEntry(t, factory.KindTools, factory.ToolsData{Tools: []factory.ToolCall{{
		Name: "Bash", Arg: "go test ./...", State: factory.ToolOK, ID: "t1", Input: "go test ./...", Waiting: true,
	}}})
	if _, err := s.AddRunEntry(t.Context(), runID, started); err != nil {
		t.Fatal(err)
	}
}

func parkRun(t *testing.T, s *sqlite.Store, runID int64) {
	t.Helper()
	question := newEntry(t, factory.KindQuestion, factory.QuestionData{Text: "Which label?"})
	if _, _, err := s.ParkRun(t.Context(), runID, question, "Which label?"); err != nil {
		t.Fatal(err)
	}
}

func endRun(status factory.Status) func(*testing.T, *sqlite.Store, int64) {
	return func(t *testing.T, s *sqlite.Store, runID int64) {
		t.Helper()
		if _, err := s.EndRun(t.Context(), runID, status, "", statusAt); err != nil {
			t.Fatal(err)
		}
	}
}

func TestReadRun_ShowsACallWithoutAnAnswerAsRunningOnlyWhileItsRunIs(t *testing.T) {
	unanswered := factory.ToolCall{
		Name: "Bash", Arg: "go test ./...", Detail: "no answer recorded", State: "unanswered", ID: "t1",
		Input: "go test ./...",
	}
	running := factory.ToolCall{Name: "Bash", Arg: "go test ./...", State: "running", ID: "t1", Input: "go test ./..."}
	for _, tc := range []struct {
		status string
		move   func(t *testing.T, s *sqlite.Store, runID int64)
		want   factory.ToolCall
	}{
		{status: "running", move: func(*testing.T, *sqlite.Store, int64) {}, want: running},
		{status: "waiting", move: parkRun, want: unanswered},
		{status: "done", move: endRun(factory.RunDone), want: unanswered},
		{status: "failed", move: endRun(factory.RunFailed), want: unanswered},
	} {
		t.Run(tc.status, func(t *testing.T) {
			// Given G-1 whose build 1 started a command that got no answer, and whose run then has the status
			s, runs := startedRuns(t, 1)
			addStartedCommand(t, s, runs[0])
			tc.move(t, s, runs[0])

			// When reading its steps, and the command's step in full
			var page stepsPage
			decodeAnswer(t, callReadRun(t, s, `{"ref":"G-1","station":"build","number":1,"steps":{}}`), &page)
			var paged, full factory.ToolsData
			var id int64
			for _, st := range page.Steps {
				if st.Kind == factory.KindTools {
					id = st.ID
					decodeAnswer(t, string(st.Data), &paged)
				}
			}
			var part stepPart
			decodeAnswer(t, callReadRun(t, s, fmt.Sprintf(`{"ref":"G-1","station":"build","number":1,"step":%d}`, id)), &part)
			decodeAnswer(t, part.Text, &full)

			// Then both show the call as the run's status says
			if page.Status != tc.status {
				t.Fatalf("status = %s, want %s", page.Status, tc.status)
			}
			want := factory.ToolsData{Tools: []factory.ToolCall{tc.want}}
			if diff := cmp.Diff(want, paged); diff != "" {
				t.Errorf("call in the page (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(want, full); diff != "" {
				t.Errorf("call in full (-want +got):\n%s", diff)
			}
		})
	}
}

// changingStore calls change once, right after the first read of an agent's run or steps.
type changingStore struct {
	*sqlite.Store
	change func()
}

func (s *changingStore) changed() {
	if s.change != nil {
		s.change()
		s.change = nil
	}
}

func (s *changingStore) LatestAgentRun(ctx context.Context, letter string, number int, station string, agentNumber int) (
	factory.Run, error,
) {
	defer s.changed()
	return s.Store.LatestAgentRun(ctx, letter, number, station, agentNumber)
}

func (s *changingStore) AgentRunSteps(ctx context.Context, letter string, number int, station string, agentNumber int,
	before int64, limit int,
) (sqlite.RunSteps, error) {
	defer s.changed()
	return s.Store.AgentRunSteps(ctx, letter, number, station, agentNumber, before, limit)
}

func TestReadRun_ShowsTheStatusAndTheStepsOfOneMomentWhenTheRunParksMeanwhile(t *testing.T) {
	// Given G-1 whose build 1 runs a command, and parks on a question once the store has been read
	s, runs := startedRuns(t, 1)
	addStartedCommand(t, s, runs[0])
	store := &changingStore{Store: s, change: func() { parkRun(t, s, runs[0]) }}

	// When reading its steps
	var page stepsPage
	decodeAnswer(t, callReadRun(t, store, `{"ref":"G-1","station":"build","number":1,"steps":{}}`), &page)

	// Then the running status comes with the steps from before the question
	var kinds []string
	for _, st := range page.Steps {
		kinds = append(kinds, st.Kind)
	}
	if diff := cmp.Diff([]string{factory.KindMessage, factory.KindTools}, kinds); diff != "" || page.Status != "running" {
		t.Errorf("status = %s, steps (-want +got):\n%s", page.Status, diff)
	}
}

func TestReadRun_AnswersAStepsCallWithItsFullInputAndAnswer(t *testing.T) {
	// Given G-1 whose build 1 ran a command with an input and an answer
	s, runs := startedRuns(t, 1)
	call := factory.ToolCall{
		Name: "Bash", Arg: "go test ./...", Detail: "ok  internal/a", State: factory.ToolOK, ID: "t1",
		Input: `{"command":"go test ./..."}`, Output: "ok  internal/a\nok  internal/b\n",
	}
	entry := newEntry(t, factory.KindTools, factory.ToolsData{Tools: []factory.ToolCall{call}})
	if _, err := s.AddRunEntry(t.Context(), runs[0], entry); err != nil {
		t.Fatal(err)
	}

	// When reading the run's steps
	var page stepsPage
	decodeAnswer(t, callReadRun(t, s, `{"ref":"G-1","station":"build","number":1,"steps":{}}`), &page)

	// Then the command's step holds the call with its whole input and answer
	var read factory.ToolsData
	for _, st := range page.Steps {
		if st.Kind != factory.KindTools {
			continue
		}
		if err := json.Unmarshal(st.Data, &read); err != nil {
			t.Fatalf("decode step %s: %v", st.Data, err)
		}
	}
	if diff := cmp.Diff([]factory.ToolCall{call}, read.Tools); diff != "" {
		t.Errorf("tools (-want +got):\n%s", diff)
	}
}
