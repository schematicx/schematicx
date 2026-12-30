package engine_test

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
)

// Recreates the handoff cases of AgentRunsTest of the old engine at 723c29a5.

// promptedClaude puts a claude on PATH whose nth start runs the nth script, then prints the recorded successful
// stream. It returns a reader of the -p prompt of each start.
func promptedClaude(t *testing.T, eng *engine.Engine, scripts ...string) func() []string {
	t.Helper()
	out := t.TempDir()
	var cases strings.Builder
	for i, s := range scripts {
		cases.WriteString(strconv.Itoa(i+1) + ")\n" + s + "\n;;\n")
	}
	fakeClaudeScript(t, eng, `n=$(( $(ls '`+out+`' | wc -l) + 1 ))
prompt=; prev=
for a in "$@"; do [ "$prev" = -p ] && prompt=$a; prev=$a; done
printf '%s' "$prompt" > '`+out+`/'$n
case $n in
`+cases.String()+`esac
cat '`+testdataPath(t, "success.jsonl")+`'`)
	return func() []string {
		t.Helper()
		files, err := os.ReadDir(out)
		if err != nil {
			t.Fatal(err)
		}
		prompts := make([]string, len(files))
		for i := range files {
			raw, err := os.ReadFile(filepath.Join(out, strconv.Itoa(i+1)))
			if err != nil {
				t.Fatal(err)
			}
			prompts[i] = string(raw)
		}
		return prompts
	}
}

type storedEntry struct {
	Kind string
	Data json.RawMessage
}

// entriesByRun reads the entries of each of G-1's runs, oldest run first, from SQL, as the store reads back only the
// latest run's.
func entriesByRun(t *testing.T, f fixture) [][]storedEntry {
	t.Helper()
	db, err := sql.Open("sqlite", rawDSN(f.dbPath))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	rows, err := db.QueryContext(t.Context(), `SELECT run_entries.run_id, run_entries.kind, run_entries.data
FROM run_entries JOIN runs ON runs.id = run_entries.run_id JOIN work_items ON work_items.id = runs.work_item_id
WHERE work_items.number = 1 ORDER BY run_entries.run_id, run_entries.seq`)
	if err != nil {
		t.Fatalf("read entries: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var runs [][]storedEntry
	last := int64(-1)
	for rows.Next() {
		var runID int64
		var kind, data string
		if err := rows.Scan(&runID, &kind, &data); err != nil {
			t.Fatalf("scan entry: %v", err)
		}
		e := storedEntry{Kind: kind, Data: json.RawMessage(data)}
		if runID != last {
			runs = append(runs, nil)
			last = runID
		}
		runs[len(runs)-1] = append(runs[len(runs)-1], e)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read entries: %v", err)
	}
	return runs
}

func kinds(entries []storedEntry) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Kind)
	}
	return out
}

// handoffOf is the data of the handoff entry among entries, failing the test when there is none.
func handoffOf(t *testing.T, entries []storedEntry) factory.HandoffData {
	t.Helper()
	for _, e := range entries {
		if e.Kind != factory.KindHandoff {
			continue
		}
		var data factory.HandoffData
		if err := json.Unmarshal(e.Data, &data); err != nil {
			t.Fatalf("handoff entry %s: %v", e.Data, err)
		}
		return data
	}
	t.Fatalf("entries %v hold no handoff", kinds(entries))
	return factory.HandoffData{}
}

// handoffBlock is the <handoff> block of prompt, or "" when it has none.
func handoffBlock(prompt string) string {
	start := strings.Index(prompt, "<handoff>")
	end := strings.Index(prompt, "</handoff>")
	if start < 0 || end < start {
		return ""
	}
	return prompt[start : end+len("</handoff>")]
}

func TestRunOnce_HandsTheNextStationsAgentThePreviousAgentsSummaryInItsPromptAndAHandoffEntry(t *testing.T) {
	t.Parallel()

	// Given G-1 at a of a factory a → b → c → end, and a claude that finishes at every station
	f := newFixture(t, "")
	withStations(t, f, station("a", to("b")), station("b", to("c")), station("c", to(factory.End)))
	prompts := promptedClaude(t, f.engine, "finish_ok", "finish_ok", "finish_ok")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then b's agent got a handoff block with a's summary between the issue and How to finish, and b's run opens with
	// the issue, then a handoff from A naming A's agent
	block := handoffBlock(prompts()[1])
	if !strings.Contains(block, "The button gets the label Save.") {
		t.Errorf("b's handoff block = %q, want it to hold a's summary", block)
	}
	if p := prompts()[1]; strings.Index(p, "# Label the button") > strings.Index(p, "<handoff>") ||
		strings.Index(p, "</handoff>") > strings.Index(p, "## How to finish") {
		t.Errorf("b's prompt = %q, want the handoff block between the issue and How to finish", p)
	}
	runs := entriesByRun(t, f)
	if got := kinds(runs[1])[:2]; !cmp.Equal(got, []string{factory.KindIssue, factory.KindHandoff}) {
		t.Errorf("b's first entries = %v, want issue then handoff", got)
	}
	want := factory.HandoffData{
		From: "A", At: "2026-12-16T09:00:00Z", Text: "The button gets the label Save.\nNext: **B**",
		Earlier: []string{"A (1): labelled the button"},
	}
	if diff := cmp.Diff(want, handoffOf(t, runs[1])); diff != "" {
		t.Errorf("b's handoff (-want +got):\n%s", diff)
	}
}

func TestRunOnce_GivesTheFirstStationsAgentNoHandoff(t *testing.T) {
	t.Parallel()

	// Given G-1 at the first station with no run, and a claude that records how it was run
	f := newFixture(t, "")
	called := recordClaude(t, f.engine)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then its prompt has no handoff block and its run no handoff entry
	if prompt := flagValue(t, called().args, "-p"); strings.Contains(prompt, "<handoff>") {
		t.Errorf("prompt = %q, want no handoff block", prompt)
	}
	if got := entriesOfKind(t, detail(t, f.store), factory.KindHandoff); len(got) != 0 {
		t.Errorf("handoff entries = %v, want none", got)
	}
}

func TestRunOnce_HandsAnAgentSentBackTheSendersOutcomeAndALinePerEarlierAgent(t *testing.T) {
	t.Parallel()

	// Given G-1 at build of a factory build → review, whose review sends it back to build on changes, and a claude
	// that asks for changes once and then passes
	f := newFixture(t, "")
	withStations(t, f, station("build", to("review")),
		station("review", factory.Next{Outcomes: map[string]string{"pass": "merge", "changes": "build"}}),
		station("merge", to(factory.End)))
	prompts := promptedClaude(t, f.engine, "finish_ok", finishWith("changes"), "finish_ok", finishWith("pass"), "finish_ok")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then build's agent 2 got a handoff from Review with the outcome changes and a line for Build 1 and Review 1, in
	// its entry and its prompt
	want := factory.HandoffData{
		From: "Review", At: "2026-12-16T09:00:00Z", Text: "Did it.\nNext: **Build**", Outcome: "changes",
		Earlier: []string{"Build (1): labelled the button", "Review (1): did it"},
	}
	if diff := cmp.Diff(want, handoffOf(t, entriesByRun(t, f)[2])); diff != "" {
		t.Errorf("build 2's handoff (-want +got):\n%s", diff)
	}
	block := handoffBlock(prompts()[2])
	for _, part := range []string{
		"Review", "changes", "Did it.", "Agents on this work item so far, in start order:",
		"Build (1): labelled the button", "Review (1): did it",
	} {
		if !strings.Contains(block, part) {
			t.Errorf("build 2's handoff block = %q, want it to hold %q", block, part)
		}
	}
}

func TestRetry_StartsTheRetriedRunWithTheSameHandoffAsTheFailedRun(t *testing.T) {
	t.Parallel()

	// Given G-1 that went from a to b, whose agent at b failed, retried
	f := newFixture(t, "")
	withStations(t, f, station("a", to("b")), station("b", to(factory.End)))
	prompts := promptedClaude(t, f.engine, "finish_ok", "exit 1", "finish_ok")
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if err := f.engine.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}

	// When the engine runs the retry
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the retried run's handoff entry and prompt block are the failed run's
	runs := entriesByRun(t, f)
	if len(runs) != 3 {
		t.Fatalf("G-1 has %d runs, want 3", len(runs))
	}
	failed, retried := handoffOf(t, runs[1]), handoffOf(t, runs[2])
	if diff := cmp.Diff(failed, retried); diff != "" {
		t.Errorf("retried run's handoff (-failed +retried):\n%s", diff)
	}
	if p := prompts(); handoffBlock(p[1]) == "" || handoffBlock(p[1]) != handoffBlock(p[2]) {
		t.Errorf("handoff blocks %q and %q, want the same", handoffBlock(p[1]), handoffBlock(p[2]))
	}
}
