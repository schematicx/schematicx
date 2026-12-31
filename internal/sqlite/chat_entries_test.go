package sqlite

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
)

// maxToolText is agentcli.MaxToolText, the most of a call's input or answer a tools entry keeps.
const maxToolText = 64 << 10

func toolsEntry(tb testing.TB, calls ...factory.ToolCall) factory.Entry {
	tb.Helper()
	e, err := factory.NewEntry(factory.KindTools, factory.ToolsData{Tools: calls}, admitted)
	if err != nil {
		tb.Fatal(err)
	}
	return e
}

func entryBytes(entries []factory.Entry) int {
	n := 0
	for _, e := range entries {
		n += len(e.Data)
	}
	return n
}

// runOfBigCommands stores G-1 with a run of n tools entries, each one answered call with a full input and answer.
func runOfBigCommands(b *testing.B, n int) *Store {
	b.Helper()
	s := openMigrated(b)
	if _, err := s.InsertWorkItem(b.Context(), newWorkItem("g", "acme/widgets", 7, admitted)); err != nil {
		b.Fatalf("insert work item: %v", err)
	}
	call := factory.ToolCall{
		Name: "Bash", Arg: "go test ./...", State: factory.ToolOK, ID: "toolu_1",
		Input: strings.Repeat("i", maxToolText), Output: strings.Repeat("o", maxToolText),
	}
	runID, _, err := s.StartRun(b.Context(), "g", 1, admitted, toolsEntry(b, call))
	if err != nil {
		b.Fatalf("start run: %v", err)
	}
	for range n - 1 {
		if _, err := s.AddRunEntry(b.Context(), runID, toolsEntry(b, call)); err != nil {
			b.Fatalf("add tools entry: %v", err)
		}
	}
	return s
}

func BenchmarkChatEntries(b *testing.B) {
	s := runOfBigCommands(b, 500)
	b.Run("WorkItemDetail", func(b *testing.B) {
		read := 0
		for b.Loop() {
			d, err := s.WorkItemDetail(b.Context(), "g", 1)
			if err != nil {
				b.Fatal(err)
			}
			read = entryBytes(d.Entries)
		}
		b.ReportMetric(float64(read), "B/read")
	})
	b.Run("AgentRun", func(b *testing.B) {
		read := 0
		for b.Loop() {
			a, err := s.AgentRun(b.Context(), "g", 1, "implement", 1)
			if err != nil {
				b.Fatal(err)
			}
			read = entryBytes(a.Entries)
		}
		b.ReportMetric(float64(read), "B/read")
	})
}

var (
	answeredCall = factory.ToolCall{
		Name: "Bash", Arg: "go test ./...", Detail: "ok", State: factory.ToolOK, ID: "toolu_1",
		Input: `{"command":"go test ./..."}`, InputCut: 3, Output: "ok\tall", OutputCut: 5,
	}
	waitingCall = factory.ToolCall{
		Name: "Read", Arg: "main.go", ID: "toolu_2", Input: `{"file_path":"main.go"}`, InputCut: 7, Waiting: true,
	}
)

// runWithChat stores G-1 with a run of a message, a tools entry of an answered and a waiting call, and a report.
func runWithChat(t *testing.T) (*Store, []factory.Entry) {
	t.Helper()
	s := openRunStore(t)
	report, err := factory.NewEntry(factory.KindReport, factory.MessageData{Text: "half way"}, admitted)
	if err != nil {
		t.Fatal(err)
	}
	stored := []factory.Entry{messageEntry(t, "start"), toolsEntry(t, answeredCall, waitingCall), report}
	if _, _, err := s.StartRun(t.Context(), "g", 1, admitted, stored[0], stored[1:]...); err != nil {
		t.Fatalf("start run: %v", err)
	}
	return s, stored
}

func toolsOf(t *testing.T, e factory.Entry) []factory.ToolCall {
	t.Helper()
	var d factory.ToolsData
	if err := json.Unmarshal(e.Data, &d); err != nil {
		t.Fatalf("tools entry %s: %v", e.Data, err)
	}
	return d.Tools
}

// withoutTexts is calls with their inputs and answers left out.
func withoutTexts(calls ...factory.ToolCall) []factory.ToolCall {
	out := make([]factory.ToolCall, 0, len(calls))
	for _, c := range calls {
		c.Input, c.Output = "", ""
		out = append(out, c)
	}
	return out
}

func checkChatEntries(t *testing.T, got, stored []factory.Entry) {
	t.Helper()
	if len(got) != len(stored) {
		t.Fatalf("got %d entries, want %d", len(got), len(stored))
	}
	if diff := cmp.Diff(withoutTexts(answeredCall, waitingCall), toolsOf(t, got[1])); diff != "" {
		t.Errorf("tools (-want +got):\n%s", diff)
	}
	for _, i := range []int{0, 2} {
		if got[i].Kind != stored[i].Kind || string(got[i].Data) != string(stored[i].Data) {
			t.Errorf("entry %d = %s %s, want %s %s", i, got[i].Kind, got[i].Data, stored[i].Kind, stored[i].Data)
		}
	}
}

func TestWorkItemDetail_LeavesOutTheCallsInputsAndAnswers(t *testing.T) {
	// Given a run with a message, a tools entry of an answered and a waiting call with inputs and answers, and a report
	s, stored := runWithChat(t)

	// When reading the work item
	d, err := s.WorkItemDetail(t.Context(), "g", 1)
	if err != nil {
		t.Fatal(err)
	}

	// Then the calls keep every field but their inputs and answers, and the other entries are as stored
	checkChatEntries(t, d.Entries, stored)
}

func TestAgentRun_LeavesOutTheCallsInputsAndAnswers(t *testing.T) {
	// Given a run with a message, a tools entry of an answered and a waiting call with inputs and answers, and a report
	s, stored := runWithChat(t)

	// When reading the agent's run
	a, err := s.AgentRun(t.Context(), "g", 1, "implement", 1)
	if err != nil {
		t.Fatal(err)
	}

	// Then the calls keep every field but their inputs and answers, and the other entries are as stored
	checkChatEntries(t, a.Entries, stored)
}

func TestAgentRun_KeepsAToolsEntryWithNoCalls(t *testing.T) {
	// Given a run whose only entry is a tools entry with an empty list of calls
	s := openRunStore(t)
	if _, _, err := s.StartRun(t.Context(), "g", 1, admitted, toolsEntry(t, []factory.ToolCall{}...)); err != nil {
		t.Fatalf("start run: %v", err)
	}

	// When reading the agent's run
	a, err := s.AgentRun(t.Context(), "g", 1, "implement", 1)
	if err != nil {
		t.Fatal(err)
	}

	// Then the entry still has an empty list of calls
	if len(a.Entries) != 1 || string(a.Entries[0].Data) != `{"tools":[]}` {
		t.Errorf("entries = %v, want one tools entry {\"tools\":[]}", a.Entries)
	}
}

func TestAgentRun_KeepsAToolsEntryWithoutAList(t *testing.T) {
	// Given a run whose only entry is a tools entry whose calls are null
	s := openRunStore(t)
	if _, _, err := s.StartRun(t.Context(), "g", 1, admitted, toolsEntry(t)); err != nil {
		t.Fatalf("start run: %v", err)
	}

	// When reading the agent's run
	a, err := s.AgentRun(t.Context(), "g", 1, "implement", 1)
	if err != nil {
		t.Fatal(err)
	}

	// Then the entry still has no calls
	if len(a.Entries) != 1 || len(toolsOf(t, a.Entries[0])) != 0 {
		t.Errorf("entries = %v, want one tools entry without calls", a.Entries)
	}
}
