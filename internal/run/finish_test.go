package run_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/httpapi"
	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/run/fakeclaude"
	"github.com/schematicx/schematicx/internal/store"
)

func TestMain(m *testing.M) {
	fakeclaude.Main()
	os.Exit(m.Run())
}

// fakeClaudeHeader opens a fake claude's script with the shell functions fakeclaude.Header defines.
func fakeClaudeHeader(t *testing.T) string {
	t.Helper()
	return fakeclaude.Header(t)
}

// serveMCP serves runner's MCP endpoints with the real router and points runner's Listen at it.
func serveMCP(t *testing.T, s *store.Store, runner *run.Runner) {
	t.Helper()
	server := httptest.NewUnstartedServer(nil)
	runner.Listen = server.Listener.Addr().String()
	server.Config.Handler = httpapi.New(slog.New(slog.NewTextHandler(io.Discard, nil)), s, &run.Events{},
		runner.Listen, 30, func() time.Time { return now }, httpapi.WorkItems{}, runner, runner)
	server.Start()
	t.Cleanup(server.Close)
}

type toolAnswer struct {
	Content []struct {
		Text string `json:"text"`
	} `json:"content"`
	IsError bool `json:"isError"`
}

// readToolAnswer reads the result of the JSON-RPC answer the fake claude wrote to path.
func readToolAnswer(t *testing.T, path string) toolAnswer {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the fake claude wrote no answer: %v", err)
	}
	var answer struct {
		Result toolAnswer `json:"result"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil || len(answer.Result.Content) != 1 {
		t.Fatalf("answer %s: %v, want one content item", raw, err)
	}
	return answer.Result
}

func doneTexts(t *testing.T, d store.WorkItemDetail) []string {
	t.Helper()
	var texts []string
	for _, e := range entriesOfKind(t, d, run.KindDone) {
		texts = append(texts, e["text"])
	}
	return texts
}

func TestRunOnce_EndsTheRunDoneWithWhatTheAgentHandedInThroughFinish(t *testing.T) {
	// Given a claude that calls finish with a summary ending in its own Next line, then prints the successful stream
	f := newFixture(t, "")
	fakeClaudeStream(t, "success.jsonl",
		`finish '{"summary":"Labelled the save button.\nNext: review it","short":"labelled the button"}'`)

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run is done holding the summary with the factory's Next line in place of the agent's, the short phrase
	// and the exit station, and its done entry's text is that summary
	d := detail(t, f.store)
	summary := "Labelled the save button.\nNext: **Review**"
	want := run.Finish{Summary: summary, Short: "labelled the button", Next: "review"}
	if diff := cmp.Diff(want, d.Run.Finish); d.Run.Status != run.Done || diff != "" {
		t.Fatalf("run %+v; finish (-want +got):\n%s", d.Run, diff)
	}
	if diff := cmp.Diff([]string{summary}, doneTexts(t, d)); diff != "" {
		t.Errorf("done entry texts (-want +got):\n%s", diff)
	}
}

func TestRunOnce_KeepsASummaryLineThatOnlyContainsNextAndAddsTheNextLine(t *testing.T) {
	// Given a claude that calls finish with a summary whose last line has "Next:" inside it
	f := newFixture(t, "")
	fakeClaudeStream(t, "success.jsonl",
		`finish '{"summary":"Updated Next: the button now works","short":"labelled the button"}'`)

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the summary keeps that line whole and ends in the factory's Next line
	d := detail(t, f.store)
	want := "Updated Next: the button now works\nNext: **Review**"
	if d.Run == nil || d.Run.Finish.Summary != want {
		t.Errorf("run = %+v, want summary %q", d.Run, want)
	}
}

func TestFinish_RefusesWithAnErrorResultThatLeavesTheRunRunning(t *testing.T) {
	tests := []struct {
		name string
		args string
		want string
	}{
		{
			name: "AnOutcomeAtAStationWithOneExit",
			args: `{"outcome":"approved","summary":"Labelled it.","short":"labelled it"}`,
			want: "implement has one exit, review, so finish takes no outcome",
		},
		{name: "ABlankSummary", args: `{"summary":"   ","short":"labelled it"}`, want: "summary must say"},
		{name: "AMissingShort", args: `{"summary":"Labelled it."}`, want: "short must be a lower-case phrase"},
		{name: "AShortWithANewline", args: `{"summary":"Labelled it.","short":"labelled\nit"}`, want: "one line"},
		{
			name: "AShortOf41Characters",
			args: `{"summary":"Labelled it.","short":"` + strings.Repeat("a", 41) + `"}`,
			want: "short is 41 characters",
		},
		{name: "AShortWithMarkup", args: `{"summary":"Labelled it.","short":"labelled **it**"}`, want: "plain text"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a claude that calls finish with the case's arguments, then finishes properly
			f := newFixture(t, "")
			out := filepath.Join(t.TempDir(), "answer")
			fakeClaudeStream(t, "success.jsonl", "finish '"+tt.args+"' '"+out+"'\nfinish_ok")

			// When the runner runs once
			if err := f.runner.RunOnce(t.Context()); err != nil {
				t.Fatalf("RunOnce: %v", err)
			}

			// Then the first call answered an error saying what to fix, and the run went on to end done
			answer := readToolAnswer(t, out)
			if !answer.IsError || !strings.Contains(answer.Content[0].Text, tt.want) {
				t.Errorf("answer = %+v, want isError containing %q", answer, tt.want)
			}
			if d := detail(t, f.store); d.Run.Status != run.Done || d.Run.Finish.Short != "labelled the button" {
				t.Errorf("run = %+v, want done by the later finish", d.Run)
			}
		})
	}
}

func TestFinish_AcceptsAShortOf40Characters(t *testing.T) {
	// Given a claude that calls finish with a short of 40 characters
	f := newFixture(t, "")
	short := strings.Repeat("a", 40)
	fakeClaudeStream(t, "success.jsonl", `finish '{"summary":"Labelled it.","short":"`+short+`"}'`)

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run is done with that short
	if d := detail(t, f.store); d.Run.Status != run.Done || d.Run.Finish.Short != short {
		t.Errorf("run = %+v, want done with the 40-character short", d.Run)
	}
}

func TestFinish_AToolCallAfterASuccessfulFinishAnswersThatTheRunHasEnded(t *testing.T) {
	// Given a claude that calls finish, then calls it again with another short
	f := newFixture(t, "")
	out := filepath.Join(t.TempDir(), "answer")
	fakeClaude(t, "finish_ok\nfinish '"+`{"summary":"Again.","short":"again"}`+"' '"+out+"'")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the second call answered an error saying the run has ended, and the run keeps the first finish
	answer := readToolAnswer(t, out)
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "the run has ended") {
		t.Errorf("answer = %+v, want isError saying the run has ended", answer)
	}
	if d := detail(t, f.store); d.Run.Status != run.Done || d.Run.Finish.Short != "labelled the button" {
		t.Errorf("run = %+v, want done with the first finish", d.Run)
	}
}

func TestFinish_TheTokenOfAnEndedRunAnswers404(t *testing.T) {
	// Given a claude that notes its MCP config and calls finish, run to its end
	f := newFixture(t, "")
	configFile := filepath.Join(t.TempDir(), "mcp-config")
	fakeClaude(t, `printf '%s' "$mcp_config" > '`+configFile+`'`)
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	config, err := os.ReadFile(configFile)
	if err != nil {
		t.Fatal(err)
	}

	// When calling tools/list at the run's MCP endpoint
	url := mcpServerURL(t, []string{"--mcp-config", string(config)})
	resp, err := fakeclaude.Post(t.Context(), url, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	// Then it answers 404
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("status = %d, want 404", resp.StatusCode)
	}
}

func TestRunOnce_FailsTheRunWhenClaudeEndsAfterAResultWithoutCallingFinish(t *testing.T) {
	// Given a claude that prints the successful stream and exits 0 without calling finish
	f := newFixture(t, "")
	fakeClaudeStream(t, "success.jsonl", "")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run is failed saying the agent ended its turn without calling finish
	want := "the agent ended its turn without calling finish"
	if d := detail(t, f.store); d.Run.Status != run.Failed || d.Run.FailureReason != want {
		t.Errorf("run = %+v, want failed with %q", d.Run, want)
	}
}

func TestRunOnce_StopsAClaudeThatHangsAfterFinishAndEndsTheRunDone(t *testing.T) {
	// Given a finish grace of 100ms and a claude that calls finish, prints the successful stream and then hangs
	f := newFixture(t, "")
	f.runner.FinishGrace = 100 * time.Millisecond
	fakeClaudeScript(t, "finish_ok\ncat '"+testdataPath(t, "success.jsonl")+"'\nexec sleep 30")

	// When the runner runs once
	done := make(chan error, 1)
	go func() { done <- f.runner.RunOnce(t.Context()) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("RunOnce: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the run is still running 5s after finish with a grace of 100ms")
	}

	// Then the run is done
	if d := detail(t, f.store); d.Run.Status != run.Done {
		t.Errorf("run = %+v, want done", d.Run)
	}
}

func TestRunOnce_GivesClaudeAHowToFinishSectionNamingTheNextStation(t *testing.T) {
	// Given a station whose next is review, and a claude that records how it was run
	f := newFixture(t, "")
	called := recordClaude(t)

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the prompt ends in a How to finish section that names no outcome and the station Review
	prompt := flagValue(t, called().args, "-p")
	_, section, ok := strings.Cut(prompt, "\n\n## How to finish\n\n")
	if !ok || !strings.Contains(section, "It takes no outcome: your work goes on to **Review**.") {
		t.Errorf("prompt = %q, want a How to finish section naming Review", prompt)
	}
}

// withOutcomes makes f's implement station lead to merge on approve and back to implement on rework.
func withOutcomes(f fixture) {
	f.runner.Definition.Factories[0].Stations[0].Next = definition.Next{
		Outcomes: map[string]string{"rework": "implement", "approve": "merge"},
	}
}

const approveFinish = `finish '{"outcome":"approve","summary":"Looked it over.","short":"approved it"}'`

func TestFinish_MatchesAnOutcomeIgnoringCaseQuotesBackticksAndTrailingPunctuation(t *testing.T) {
	for _, outcome := range []string{`Approve`, `\"approve\"`, "`approve`", `approve.`} {
		t.Run(outcome, func(t *testing.T) {
			// Given a station with outcomes and a claude that finishes with the case's spelling of approve
			f := newFixture(t, "")
			withOutcomes(f)
			fakeClaudeStream(t, "success.jsonl",
				`finish '{"outcome":"`+outcome+`","summary":"Looked it over.","short":"approved it"}'`)

			// When the runner runs once
			if err := f.runner.RunOnce(t.Context()); err != nil {
				t.Fatalf("RunOnce: %v", err)
			}

			// Then the run is done with the outcome approve as the definition writes it, leading to merge
			d := detail(t, f.store)
			if d.Run.Status != run.Done || d.Run.Finish.Outcome != "approve" || d.Run.Finish.Next != "merge" {
				t.Errorf("run = %+v, want done with outcome approve leading to merge", d.Run)
			}
		})
	}
}

func TestFinish_ARunWithAValidOutcomeEndsDoneHoldingTheOutcomeAndItsExitStation(t *testing.T) {
	// Given a station with outcomes and a claude that finishes with the outcome approve
	f := newFixture(t, "")
	withOutcomes(f)
	fakeClaudeStream(t, "success.jsonl", approveFinish)

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run is done holding approve, its exit station merge and a summary naming Merge as next
	d := detail(t, f.store)
	want := run.Finish{Summary: "Looked it over.\nNext: **Merge**", Short: "approved it", Outcome: "approve", Next: "merge"}
	if diff := cmp.Diff(want, d.Run.Finish); d.Run.Status != run.Done || diff != "" {
		t.Errorf("run %+v; finish (-want +got):\n%s", d.Run, diff)
	}
}

func TestFinish_RefusesAnInvalidOutcomeListingEveryOutcomeAndTheTriesLeft(t *testing.T) {
	tests := []struct {
		name string
		args string
	}{
		{name: "Missing", args: `{"summary":"Looked it over.","short":"approved it"}`},
		{name: "Unknown", args: `{"outcome":"ship","summary":"Looked it over.","short":"approved it"}`},
		{name: "AWordStartingLikeOne", args: `{"outcome":"approved","summary":"Looked it over.","short":"approved it"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a station with outcomes and a claude that finishes twice with the case's arguments, then validly
			f := newFixture(t, "")
			withOutcomes(f)
			dir := t.TempDir()
			first, second := filepath.Join(dir, "first"), filepath.Join(dir, "second")
			fakeClaudeStream(t, "success.jsonl",
				"finish '"+tt.args+"' '"+first+"'\nfinish '"+tt.args+"' '"+second+"'\n"+approveFinish)

			// When the runner runs once
			if err := f.runner.RunOnce(t.Context()); err != nil {
				t.Fatalf("RunOnce: %v", err)
			}

			// Then both calls answered an error listing every outcome with its station and the tries left, and the
			// run went on to end done by the valid finish
			outcomes := "- `approve`: the ticket goes to **Merge**.\n- `rework`: the ticket goes to **Implement**."
			for path, left := range map[string]string{first: "2 tries left", second: "1 try left"} {
				answer := readToolAnswer(t, path)
				text := answer.Content[0].Text
				if !answer.IsError || !strings.Contains(text, outcomes) || !strings.Contains(text, left) {
					t.Errorf("answer = %+v, want isError listing the outcomes and %q", answer, left)
				}
			}
			if d := detail(t, f.store); d.Run.Status != run.Done || d.Run.Finish.Outcome != "approve" {
				t.Errorf("run = %+v, want done by the valid finish", d.Run)
			}
		})
	}
}

func TestFinish_TheThirdInvalidOutcomeFailsTheRunWithNoValidOutcome(t *testing.T) {
	// Given a station with outcomes, a subscriber to G-1, and a claude that finishes three times with an unknown outcome
	f := newFixture(t, "")
	withOutcomes(f)
	f.runner.Events = &run.Events{}
	events, unsubscribe := f.runner.Events.Subscribe("G-1")
	defer unsubscribe()
	third := filepath.Join(t.TempDir(), "third")
	wrong := `finish '{"outcome":"ship","summary":"Looked it over.","short":"approved it"}'`
	fakeClaudeStream(t, "success.jsonl", wrong+"\n"+wrong+"\n"+wrong+" '"+third+"'")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the third call answered an error telling the agent to stop, the run is failed with "no valid outcome", and
	// a failed entry and the failed status were published
	answer := readToolAnswer(t, third)
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "Stop now") {
		t.Errorf("answer = %+v, want isError telling the agent to stop", answer)
	}
	if d := detail(t, f.store); d.Run.Status != run.Failed || d.Run.FailureReason != "no valid outcome" {
		t.Errorf("run = %+v, want failed with no valid outcome", d.Run)
	}
	var failedEntry, failedStatus bool
	for !failedStatus {
		e := <-events
		failedEntry = failedEntry || (e.Entry != nil && e.Entry.Kind == run.KindFailed)
		failedStatus = e.Entry == nil && e.Status == run.Failed
	}
	if !failedEntry {
		t.Error("no failed entry was published before the failed status")
	}
}

func TestRunOnce_GivesAStationWithOutcomesAHowToFinishSectionListingEachOutcomeAndItsStation(t *testing.T) {
	// Given a station with outcomes approve and rework, and a claude that records how it was run
	f := newFixture(t, "")
	withOutcomes(f)
	starts := countingClaude(t, "cat '"+testdataPath(t, "success.jsonl")+"'", "")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the first prompt's How to finish section lists each outcome with the station it leads to
	prompt := flagValue(t, starts()[0].args, "-p")
	_, section, ok := strings.Cut(prompt, "\n\n## How to finish\n\n")
	want := "- `approve`: the ticket goes to **Merge**.\n- `rework`: the ticket goes to **Implement**."
	if !ok || !strings.Contains(section, want) {
		t.Errorf("prompt = %q, want a How to finish section containing %q", prompt, want)
	}
}
